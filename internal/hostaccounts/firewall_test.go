package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// fakeFirewall stands in for the server's side of the firewall.
type fakeFirewall struct {
	waf       *olsweb.WAF
	missing   bool
	log       []byte
	truncated bool
}

func (f *fakeFirewall) SetFirewall(w *olsweb.WAF) { f.waf = w }
func (f *fakeFirewall) FirewallReady() error {
	if f.missing {
		return ErrFirewallMissing
	}
	return nil
}
func (f *fakeFirewall) FirewallLog() ([]byte, bool, error) { return f.log, f.truncated, nil }

func firewallStore(t *testing.T) (*store, *fakeNative, *fakeFirewall) {
	t.Helper()
	s, f := webStore(t)
	fw := &fakeFirewall{}
	s.firewall = fw
	return s, f, fw
}

func recorded(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/waf/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ruleIDs(v FirewallEvent) []int {
	out := []int{}
	for _, r := range v.Rules {
		out = append(out, r.ID)
	}
	return out
}

// The samples are lines of the audit log the lab wrote
// (docs/proofs/security-waf-lab): OpenLiteSpeed 1.9.6's ModSecurity module
// with CRS 4.32.0, in Block and in Detect only.
func TestFirewallEventsFromRecordedBlockLog(t *testing.T) {
	got := firewallEvents(recorded(t, "audit-block.jsonl"), false, time.UTC, func(FirewallEvent) bool { return true })
	if len(got.Items) != 5 || got.More {
		t.Fatalf("events %d more=%t", len(got.Items), got.More)
	}
	want := []struct {
		host, method, uri string
		rules             []int
	}{
		{"plain.test", "POST", "/wp-login.php", []int{941100, 941110, 941160, 949110}},
		{"rulesoff.test", "GET", "/app/?q=%3Cscript%3Ealert(1)%3C/script%3E", []int{941390, 949110}},
		{"plain.test", "POST", "/app/login", []int{942100, 949110}},
		{"rulesoff.test", "GET", "/app/?id=1%20UNION%20SELECT%20username,password%20FROM%20users--", []int{942190, 942270, 942360, 949110}},
		{"plain.test", "GET", "/app/?id=1%27%20OR%20%271%27%3D%271", []int{942100, 949110}},
	}
	for i, w := range want {
		v := got.Items[i]
		if v.Host != w.host || v.Method != w.method || v.URI != w.uri || v.Status != 403 || v.Detected || v.Address != "127.0.0.1" || !slices.Equal(ruleIDs(v), w.rules) || v.ID == "" {
			t.Errorf("event %d: %+v", i, v)
		}
		if i > 0 && v.At.After(got.Items[i-1].At) {
			t.Errorf("event %d is newer than the one before it", i)
		}
	}
	sqli := got.Items[2].Rules[0]
	if sqli.Message != "SQL Injection Attack Detected via libinjection" || !strings.Contains(sqli.Data, "ARGS:user") {
		t.Errorf("the SQL injection in a form body: %+v", sqli)
	}
	if !validFirewallEvents(got) {
		t.Error("the client would refuse these events")
	}
}

func TestFirewallEventsFromRecordedDetectLog(t *testing.T) {
	got := firewallEvents(recorded(t, "audit-detect.jsonl"), false, time.UTC, func(FirewallEvent) bool { return true })
	if len(got.Items) != 3 {
		t.Fatalf("events %d", len(got.Items))
	}
	for _, v := range got.Items {
		if !v.Detected || v.Status != 200 {
			t.Errorf("Detect only refused a request: %+v", v)
		}
	}
	at := got.Items[2].At
	if at.Year() != 2027 || at.Location() != time.UTC {
		t.Errorf("time %v", at)
	}
}

func TestFirewallEventsForOneWebsite(t *testing.T) {
	r := record{Account: Account{Domain: "plain.test"}}
	hosts := siteHosts(r)
	got := firewallEvents(recorded(t, "audit-block.jsonl"), false, time.UTC, func(v FirewallEvent) bool { return hosts[v.Host] })
	if len(got.Items) != 3 || slices.ContainsFunc(got.Items, func(v FirewallEvent) bool { return v.Host != "plain.test" }) {
		t.Fatalf("one website's events: %+v", got.Items)
	}
	if !hosts["www.plain.test"] || hosts["rulesoff.test"] {
		t.Fatalf("hosts %v", hosts)
	}
}

func TestFirewallEventsSkipWhatIsNotAnEvent(t *testing.T) {
	lines := recorded(t, "audit-block.jsonl")
	first := lines[:strings.IndexByte(string(lines), '\n')+1]
	var entry map[string]any
	if err := json.Unmarshal(first, &entry); err != nil {
		t.Fatal(err)
	}
	entry["transaction"].(map[string]any)["messages"] = []any{}
	none, _ := json.Marshal(entry)
	entry["transaction"].(map[string]any)["client_ip"] = "not an address"
	noAddress, _ := json.Marshal(entry)
	log := string(first[len(first)/2:]) + "not json\n" + string(none) + "\n" + string(noAddress) + "\n" + "{}\n" + string(first) + "{\"transaction\":"
	// A read that began mid-file starts with a partial line; a last line
	// being written is not whole yet either.
	got := firewallEvents([]byte(log), true, time.UTC, func(FirewallEvent) bool { return true })
	if len(got.Items) != 1 || !got.More || got.Items[0].Rules[0].ID != 942100 {
		t.Fatalf("got %+v", got)
	}
}

func TestFirewallEventsAreBounded(t *testing.T) {
	first := string(recorded(t, "audit-block.jsonl"))
	first = first[:strings.IndexByte(first, '\n')+1]
	got := firewallEvents([]byte(strings.Repeat(first, maxFirewallEvents+5)), false, time.UTC, func(FirewallEvent) bool { return true })
	if len(got.Items) != maxFirewallEvents || !got.More {
		t.Fatalf("%d more=%t", len(got.Items), got.More)
	}
	long := strings.Replace(first, "/app/?id=", "/app/?id="+strings.Repeat("%27", 400), 1)
	got = firewallEvents([]byte(long), false, time.UTC, func(FirewallEvent) bool { return true })
	if len(got.Items) != 1 || len(got.Items[0].URI) > maxFirewallURI || !strings.HasSuffix(got.Items[0].URI, "…") {
		t.Fatalf("a long address: %+v", got.Items)
	}
}

func TestFirewallInputChecks(t *testing.T) {
	on, off := true, false
	good := SiteFirewallInput{Off: &off, RulesOff: []int{942100, 920420}, WordPress: &on, ExpectedRevision: 1, Reason: "x"}
	if !validSiteFirewallInput(good, "test operator") {
		t.Fatal("good input refused")
	}
	many := make([]int, olsweb.MaxWAFRulesOff+1)
	for i := range many {
		many[i] = 942000 + i
	}
	for name, ids := range map[string][]int{
		"the anomaly score rule": {949110},
		"a rule of no range":     {1},
		"negative":               {-942100},
		"the WordPress plugin":   {olsweb.WAFWordPressRule},
		"twice":                  {942100, 942100},
		"too many":               many,
		"nil":                    nil,
	} {
		in := good
		in.RulesOff = ids
		if validSiteFirewallInput(in, "test operator") {
			t.Errorf("%s accepted", name)
		}
	}
	for name, in := range map[string]SiteFirewallInput{
		"no off":       {RulesOff: []int{}, WordPress: &on, ExpectedRevision: 1, Reason: "x"},
		"no wordpress": {Off: &off, RulesOff: []int{}, ExpectedRevision: 1, Reason: "x"},
		"no revision":  {Off: &off, RulesOff: []int{}, WordPress: &on, Reason: "x"},
		"no reason":    {Off: &off, RulesOff: []int{}, WordPress: &on, ExpectedRevision: 1},
	} {
		if validSiteFirewallInput(in, "test operator") {
			t.Errorf("%s accepted", name)
		}
	}
	server := FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 1, Reason: "x", WordPressSites: []string{strings.Repeat("a", 32)}}
	if !validFirewallInput(server, "test operator") {
		t.Fatal("good server input refused")
	}
	for name, change := range map[string]func(*FirewallInput){
		"mode":         func(in *FirewallInput) { in.Mode = "On" },
		"no switch":    func(in *FirewallInput) { in.Enabled = nil },
		"a site id":    func(in *FirewallInput) { in.WordPressSites = []string{"../x"} },
		"no revision":  func(in *FirewallInput) { in.ExpectedRevision = 0 },
		"a long cause": func(in *FirewallInput) { in.Reason = strings.Repeat("x", 201) },
	} {
		in := server
		change(&in)
		if validFirewallInput(in, "test operator") {
			t.Errorf("server %s accepted", name)
		}
	}
}

func TestFirewallOffWithoutWAF(t *testing.T) {
	s, _ := webStore(t)
	on := true
	ctx := context.Background()
	got, err := s.getFirewall(ctx)
	if err != nil || got.Offered || got.Enabled || got.Revision != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrFirewallOff) {
		t.Fatalf("turned on without --waf: %v", err)
	}
	live := liveFixture(t, s)
	if _, err := s.getSiteFirewall(ctx, live.Account.ID); !errors.Is(err, ErrFirewallOff) {
		t.Fatalf("site read: %v", err)
	}
	if _, err := s.firewallEventsFor(ctx, ""); !errors.Is(err, ErrFirewallOff) {
		t.Fatalf("events: %v", err)
	}
}

func TestFirewallServerSetting(t *testing.T) {
	s, f, fw := firewallStore(t)
	ctx := context.Background()
	wp := liveFixture(t, s)
	on, off := true, false
	fw.missing = true
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrFirewallMissing) {
		t.Fatalf("turned on without its files: %v", err)
	}
	fw.missing = false
	got, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 1, Reason: "x", WordPressSites: []string{wp.Account.ID, strings.Repeat("b", 32)}}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Mode != "block" || got.Revision != 2 || !got.Ready || !got.Offered || got.RuleSet != FirewallRuleSet {
		t.Fatalf("%+v", got)
	}
	if fw.waf == nil || fw.waf.Mode != "block" {
		t.Fatalf("render setting %+v", fw.waf)
	}
	if w := siteOf(t, f.sites, wp.Account.ID).WAF; !w.WordPress || w.Off {
		t.Fatalf("the WordPress site's setting: %+v", w)
	}
	if _, had := s.fwSites[strings.Repeat("b", 32)]; had {
		t.Fatal("a website the broker does not know got a setting")
	}
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &off, Mode: "block", ExpectedRevision: 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale revision: %v", err)
	}
	// The web server's test refuses Detect only here: nothing changes.
	f.failure = "sites-reject"
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "detect", ExpectedRevision: 2, Reason: "x"}, "test operator"); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected: %v", err)
	}
	f.failure = ""
	if got, _ := s.getFirewall(ctx); got.Mode != "block" || got.Revision != 2 || fw.waf.Mode != "block" || s.fwApplying {
		t.Fatalf("after a rejected change: %+v %+v applying=%t", got, fw.waf, s.fwApplying)
	}
	// What the bucket holds is what a new start reads.
	s.fwServer, s.fwSites = firewallState{}, nil
	if err := s.readFirewall(); err != nil {
		t.Fatal(err)
	}
	if s.fwServer.Mode != "block" || !s.fwServer.Enabled || !s.fwSites[wp.Account.ID].WordPress {
		t.Fatalf("kept %+v %+v", s.fwServer, s.fwSites)
	}
	got, err = s.setFirewall(ctx, FirewallInput{Enabled: &off, Mode: "block", ExpectedRevision: 2, Reason: "x"}, "test operator")
	if err != nil || got.Enabled || fw.waf != nil {
		t.Fatalf("turned off: %+v %v %+v", got, err, fw.waf)
	}
}

func TestFirewallWebsiteSetting(t *testing.T) {
	s, f, _ := firewallStore(t)
	ctx := context.Background()
	live := liveFixture(t, s)
	id := live.Account.ID
	on, off := true, false
	now, err := s.getSiteFirewall(ctx, id)
	if err != nil || now.Revision != 1 || now.Off || len(now.RulesOff) != 0 || now.WordPress {
		t.Fatalf("default %+v %v", now, err)
	}
	got, err := s.setSiteFirewall(ctx, id, SiteFirewallInput{Off: &off, RulesOff: []int{942100, 920420}, WordPress: &on, ExpectedRevision: 1, Reason: "x"}, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != 2 || !slices.Equal(got.RulesOff, []int{920420, 942100}) || !got.WordPress {
		t.Fatalf("%+v", got)
	}
	if w := siteOf(t, f.sites, id).WAF; !slices.Equal(w.RulesOff, []int{920420, 942100}) || !w.WordPress || w.Off {
		t.Fatalf("rendered %+v", w)
	}
	if _, err := s.setSiteFirewall(ctx, id, SiteFirewallInput{Off: &on, RulesOff: []int{}, WordPress: &on, ExpectedRevision: 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	f.failure = "sites-reject"
	if _, err := s.setSiteFirewall(ctx, id, SiteFirewallInput{Off: &on, RulesOff: []int{}, WordPress: &on, ExpectedRevision: 2, Reason: "x"}, "test operator"); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected: %v", err)
	}
	f.failure = ""
	if now, _ := s.getSiteFirewall(ctx, id); now.Off || now.Revision != 2 {
		t.Fatalf("after a rejected change: %+v", now)
	}
	if _, err := s.setSiteFirewall(ctx, strings.Repeat("c", 32), SiteFirewallInput{Off: &on, RulesOff: []int{}, WordPress: &on, ExpectedRevision: 1, Reason: "x"}, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown website: %v", err)
	}
}

func TestFirewallMarksANewWordPress(t *testing.T) {
	s, f, _ := firewallStore(t)
	live := liveFixture(t, s)
	s.markFirewallWordPress(context.Background(), live.Account.ID)
	if w := siteOf(t, f.sites, live.Account.ID).WAF; !w.WordPress {
		t.Fatalf("a new WordPress site: %+v", w)
	}
	if now := s.siteFirewallOf(live.Account.ID); now.Revision != 2 || !now.WordPress {
		t.Fatalf("%+v", now)
	}
}

// A broker stopped after writing a change and before the config was in
// force finishes it at start, or undoes it when the test refuses it.
func TestFirewallChangeFinishesAtStart(t *testing.T) {
	for _, refused := range []bool{false, true} {
		s, f, fw := firewallStore(t)
		_ = liveFixture(t, s)
		next := firewallState{Enabled: true, Mode: "block", Revision: 2}
		undo := firewallUndo{Server: firewallState{Mode: "detect", Revision: 1}, Sites: map[string]SiteFirewall{}}
		if err := s.saveFirewall(next, nil, &undo); err != nil {
			t.Fatal(err)
		}
		s.fwServer, s.fwApplying = next, true
		if refused {
			f.failure = "sites-reject"
		}
		err := s.finishFirewallAtStart(context.Background())
		if refused {
			// The old settings go back; rendering them is refused too here.
			if !errors.Is(err, ErrWebRejected) || s.fwServer.Enabled || fw.waf != nil || s.fwApplying {
				t.Fatalf("refused: %v %+v %+v", err, s.fwServer, fw.waf)
			}
		} else if err != nil || !s.fwServer.Enabled || s.fwApplying {
			t.Fatalf("finished: %v %+v", err, s.fwServer)
		}
		var marker []byte
		_ = s.db.View(func(tx *bolt.Tx) error {
			marker = tx.Bucket(firewallBucket).Get([]byte(firewallApplyingKey))
			return nil
		})
		if marker != nil {
			t.Fatalf("refused=%t: the note stayed", refused)
		}
	}
}

func TestFirewallHTTP(t *testing.T) {
	s, _, fw := firewallStore(t)
	live := liveFixture(t, s)
	fw.log = recorded(t, "audit-block.jsonl")
	call := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, out := call("GET", "/v1/firewall", ""); code != 200 || !strings.Contains(out, `"offered":true`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := call("GET", "/v1/firewall/events", ""); code != 200 || strings.Count(out, `"host"`) != 5 {
		t.Fatalf("%d %s", code, out)
	}
	site := "/v1/accounts/" + live.Account.ID + "/firewall"
	wrap := func(input string) string { return `{"input":` + input + `,"actor":"test operator"}` }
	for name, input := range map[string]string{
		"a rule as text":   `{"off":false,"rules_off":["942100"],"wordpress":false,"expected_revision":1,"reason":"x"}`,
		"a rule of no set": `{"off":false,"rules_off":[949110],"wordpress":false,"expected_revision":1,"reason":"x"}`,
		"a rule as float":  `{"off":false,"rules_off":[942100.5],"wordpress":false,"expected_revision":1,"reason":"x"}`,
		"an unknown key":   `{"off":false,"rules_off":[],"wordpress":false,"expected_revision":1,"reason":"x","file":"/etc/passwd"}`,
		"no switch":        `{"rules_off":[],"wordpress":false,"expected_revision":1,"reason":"x"}`,
	} {
		if code, out := call("POST", site, wrap(input)); code != 400 || !strings.Contains(out, `"invalid"`) {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	if code, out := call("POST", site, wrap(`{"off":true,"rules_off":[],"wordpress":false,"expected_revision":1,"reason":"x"}`)); code != 200 || !strings.Contains(out, `"off":true`) || !strings.Contains(out, `"revision":2`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := call("GET", site+"/events", ""); code != 200 || strings.Count(out, `"host"`) != 0 {
		t.Fatalf("another website's events: %d %s", code, out)
	}
	if code, _ := call("DELETE", site, ""); code != 404 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := call("GET", "/v1/accounts/"+live.Account.ID+"/firewall/../firewall", ""); code == 200 {
		t.Fatal("a dotted path answered")
	}
}
