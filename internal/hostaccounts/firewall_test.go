package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// fakeFirewall stands in for the server's side of the firewall: log is
// audit.log and old audit.log.1, with the same marks as the server's.
type fakeFirewall struct {
	waf     *olsweb.WAF
	missing bool
	log     []byte
	old     []byte
	ino     uint64
	reads   int
	rotated int
}

func (f *fakeFirewall) SetFirewall(w *olsweb.WAF) { f.waf = w }
func (f *fakeFirewall) FirewallReady() error {
	if f.missing {
		return ErrFirewallMissing
	}
	return nil
}

func fakeMarked(b []byte, at firewallLogPos) bool {
	return int64(len(b)) >= at.Offset && bytes.HasSuffix(b[:at.Offset], at.Mark)
}

func (f *fakeFirewall) FirewallLogSince(from firewallLogPos, limit int64) ([]byte, firewallLogPos, bool, error) {
	f.reads++
	size := int64(len(f.log))
	same := from.Offset > 0 && from.Ino == f.ino && fakeMarked(f.log, from)
	var out []byte
	skipped := false
	if !same && from.Offset > 0 {
		if fakeMarked(f.old, from) {
			out = append(out, f.old[from.Offset:]...)
		} else {
			skipped = true
		}
	}
	start := int64(0)
	if same {
		start = from.Offset
	}
	if room := limit - int64(len(out)); size-start > room {
		start, skipped = size-room, true
	}
	out = append(out, f.log[start:]...)
	return out, firewallLogPos{Dev: 1, Ino: f.ino, Offset: size, Mark: slices.Clone(f.log[max(size-firewallMark, 0):])}, skipped, nil
}

func (f *fakeFirewall) FirewallLogRotate(firewallLogPos) error {
	f.old, f.log = f.log, nil
	f.rotated++
	return nil
}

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

// newestFirst parses a recorded log as the feed would and answers its
// events newest first.
func newestFirst(t *testing.T, log []byte) []FirewallEvent {
	t.Helper()
	events, rest := parseAuditRecords(log)
	if len(rest) != 0 {
		t.Fatalf("left over: %q", rest)
	}
	slices.Reverse(events)
	return events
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

func TestFirewallCustomersSetting(t *testing.T) {
	s, f, fw := firewallStore(t)
	ctx := context.Background()
	on, off, no, yes := true, false, false, true
	if got, _ := s.getFirewall(ctx); !got.CustomersMayChange {
		t.Fatalf("customers may not change it by default: %+v", got)
	}
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 1, Reason: "x"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	// The customers' setting alone renders nothing: a render here would
	// be refused.
	f.failure = "sites-reject"
	got, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", CustomersMayChange: &no, ExpectedRevision: 2, Reason: "x"}, "test operator")
	f.failure = ""
	if err != nil || got.CustomersMayChange || got.Revision != 3 || !got.Enabled || fw.waf == nil {
		t.Fatalf("locked: %+v %v", got, err)
	}
	// Left out: as it was. Kept across a new start.
	if got, err = s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "detect", ExpectedRevision: 3, Reason: "x"}, "test operator"); err != nil || got.CustomersMayChange || got.Mode != "detect" {
		t.Fatalf("mode: %+v %v", got, err)
	}
	s.fwServer = firewallState{}
	if err := s.readFirewall(); err != nil || !s.fwServer.CustomersLocked {
		t.Fatalf("kept %+v %v", s.fwServer, err)
	}
	// On, with its files gone: the customers' setting and turning it off
	// still change; the mode, which needs the files, does not.
	fw.missing = true
	if got, err = s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "detect", CustomersMayChange: &yes, ExpectedRevision: 4, Reason: "x"}, "test operator"); err != nil || !got.CustomersMayChange || got.Ready {
		t.Fatalf("unlocked while not ready: %+v %v", got, err)
	}
	if _, err := s.setFirewall(ctx, FirewallInput{Enabled: &on, Mode: "block", ExpectedRevision: 5, Reason: "x"}, "test operator"); !errors.Is(err, ErrFirewallMissing) {
		t.Fatalf("mode while not ready: %v", err)
	}
	if got, err = s.setFirewall(ctx, FirewallInput{Enabled: &off, Mode: "detect", ExpectedRevision: 5, Reason: "x"}, "test operator"); err != nil || got.Enabled {
		t.Fatalf("off while not ready: %+v %v", got, err)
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

// OpenLiteSpeed answers a cached page before the firewall sees the request:
// turning the firewall on for a website empties its page cache, and only
// then. A change that is not in force empties nothing; a cache that stays
// leaves the change in force.
func TestFirewallOnEmptiesPageCaches(t *testing.T) {
	s, f, fw := firewallStore(t)
	ctx := context.Background()
	one := liveSite(t, s, createFixtureNamed(t, s, "siteone", "one.test")).ID
	two := liveSite(t, s, createFixtureNamed(t, s, "sitetwo", "two.test")).ID
	own := liveSite(t, s, createFixtureNamed(t, s, "siteown", "own.test")).ID
	_ = createFixtureNamed(t, s, "plainacct", "plain.test") // not live
	server := func(enabled bool, mode string) (Firewall, error) {
		t.Helper()
		now, err := s.getFirewall(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.setFirewall(ctx, FirewallInput{Enabled: &enabled, Mode: mode, ExpectedRevision: now.Revision, Reason: "x"}, "test operator")
	}
	site := func(id string, off bool) error {
		t.Helper()
		now := s.siteFirewallOf(id)
		_, err := s.setSiteFirewall(ctx, id, SiteFirewallInput{Off: &off, RulesOff: []int{}, WordPress: &now.WordPress, ExpectedRevision: now.Revision, Reason: "x"}, "test operator")
		return err
	}
	emptied := func() []string {
		got := slices.Clone(f.cachesEmptied)
		slices.Sort(got)
		f.cachesEmptied = nil
		return got
	}
	// A website's own setting, kept while the server's firewall is off.
	if err := site(own, true); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); len(got) != 0 {
		t.Fatalf("a website's setting while the server's is off: %q", got)
	}
	// A change that is not in force empties nothing.
	for _, failure := range []string{"sites-reject", "sites"} {
		f.failure = failure
		if _, err := server(true, "block"); err == nil {
			t.Fatalf("%s: turned on", failure)
		}
		f.failure = ""
		if got := emptied(); len(got) != 0 {
			t.Fatalf("%s: emptied %q", failure, got)
		}
	}
	// Off to Block: every live website the firewall now checks.
	if _, err := server(true, "block"); err != nil {
		t.Fatal(err)
	}
	want := []string{one, two}
	slices.Sort(want)
	if got := emptied(); !slices.Equal(got, want) {
		t.Fatalf("turned on: %q, want %q", got, want)
	}
	// Block to Detect only checks all the same; off checks nothing.
	if _, err := server(true, "detect"); err != nil {
		t.Fatal(err)
	}
	if err := site(one, true); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); len(got) != 0 {
		t.Fatalf("a mode change or a website turned off: %q", got)
	}
	// Detect only to Block: a page cached while it only logged was not
	// refused, so the websites it checks are emptied; one it does not
	// check is not.
	if _, err := server(true, "block"); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); !slices.Equal(got, []string{two}) {
		t.Fatalf("detect to block: %q", got)
	}
	if _, err := server(true, "detect"); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); len(got) != 0 {
		t.Fatalf("block to detect: %q", got)
	}
	// One website on again: that website only.
	f.failure = "sites-reject"
	if err := site(one, false); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected: %v", err)
	}
	f.failure = ""
	if got := emptied(); len(got) != 0 {
		t.Fatalf("a website's change not in force: %q", got)
	}
	if err := site(one, false); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); !slices.Equal(got, []string{one}) {
		t.Fatalf("a website on again: %q", got)
	}
	// Off empties nothing. A cache that stays is logged; the firewall is on.
	if _, err := server(false, "detect"); err != nil {
		t.Fatal(err)
	}
	if got := emptied(); len(got) != 0 {
		t.Fatalf("turned off: %q", got)
	}
	logged := captureRecoveryLog(t)
	f.failure = "cache-empty"
	got, err := server(true, "block")
	f.failure = ""
	if err != nil || !got.Enabled || fw.waf == nil || fw.waf.Mode != "block" || s.fwApplying {
		t.Fatalf("a cache that stays: %+v %v %+v", got, err, fw.waf)
	}
	for _, id := range []string{one, two} {
		if want := `sifruno broker: firewall: account=` + id + ` step="empty the site's page cache /var/lib/sifruno-lscache/sifruno-u`; !strings.Contains(logged.String(), want) {
			t.Fatalf("log: %q", logged.String())
		}
	}
	if strings.Contains(logged.String(), own) {
		t.Fatalf("a website the firewall does not check: %q", logged.String())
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

// The wizard's install takes minutes, longer than the request's own limit
// (45 seconds, http.go): the exclusions are turned on all the same.
func TestFirewallMarksAWordPressThatOutlastedItsRequest(t *testing.T) {
	s, f, _ := firewallStore(t)
	a := liveSite(t, s, createFixture(t, s))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := make(chan struct{})
	f.wpStarted, f.wpGate = make(chan struct{}, 1), gate
	done := make(chan error, 1)
	go func() {
		_, err := s.installWordPress(ctx, a.ID, wordpressInput(a.Username, a.Revision), "test operator")
		done <- err
	}()
	<-f.wpStarted
	cancel() // the request's limit runs out while WP-CLI works
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if now := s.siteFirewallOf(a.ID); now.Revision != 2 || !now.WordPress {
		t.Fatalf("the website's setting after the install: %+v", now)
	}
	if w := siteOf(t, f.sites, a.ID).WAF; !w.WordPress {
		t.Fatalf("the rendered website: %+v", w)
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
	plain := createFixtureNamed(t, s, "plainacct", "plain.test")
	fw.log = recorded(t, "audit-block.modsec")
	call := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, "http://unix"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, out := call("GET", "/v1/firewall", ""); code != 200 || !strings.Contains(out, `"offered":true`) || !strings.Contains(out, `"customers_may_change":true`) {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := call("POST", "/v1/firewall", `{"input":{"enabled":false,"mode":"detect","customers_may_change":false,"wordpress_sites":[],"expected_revision":1,"reason":"x"},"actor":"test operator"}`); code != 200 || !strings.Contains(out, `"customers_may_change":false`) || !strings.Contains(out, `"revision":2`) {
		t.Fatalf("the customers' setting: %d %s", code, out)
	}
	if code, out := call("GET", "/v1/firewall/events", ""); code != 200 || strings.Count(out, `"host"`) != 36 {
		t.Fatalf("%d %s", code, out)
	}
	// plain.test's events are that website's; another website has none.
	if code, out := call("GET", "/v1/accounts/"+plain.ID+"/firewall/events", ""); code != 200 || strings.Count(out, `"host":"plain.test"`) != 14 || strings.Count(out, `"host"`) != 14 {
		t.Fatalf("plain.test: %d %s", code, out)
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
