package hostaccounts

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// The samples are the audit logs the lab wrote (docs/proofs/security-waf-lab):
// OpenLiteSpeed 1.9.6's ModSecurity module with CRS 4.32.0 and
// sifruno-waf.conf, in Block (audit-block), in Detect only (audit-detect),
// and the limits run's last part (audit-limits): a password, a cookie, an
// Authorization and a Proxy-Authorization header, a right-to-left override,
// a path that copies a message's fields, a newline in a value, a secret in
// the query, a broken body and a request with too many matches.

func TestFirewallEventsFromRecordedBlockLog(t *testing.T) {
	got := newestFirst(t, recorded(t, "audit-block.modsec"))
	if len(got) != 36 {
		t.Fatalf("events %d", len(got))
	}
	for i, v := range got {
		if v.Status != 403 || v.Detected || v.Summary || v.Address != "127.0.0.1" || v.ID == "" || v.At.Year() != 2027 || v.At.Location() != time.UTC {
			t.Errorf("event %d: %+v", i, v)
		}
		if i > 0 && v.At.After(got[i-1].At) {
			t.Errorf("event %d is newer than the one before it", i)
		}
	}
	last, first := got[0], got[len(got)-1]
	if last.Host != "plain.test" || last.Method != "POST" || last.URI != "/wp-login.php" || !slices.Equal(ruleIDs(last), []int{941100, 941110, 941160, 949110}) {
		t.Errorf("the newest: %+v", last)
	}
	if first.Host != "plain.test" || first.Method != "GET" || first.URI != "/app/?id=1%27%20OR%20%271%27%3D%271" || !slices.Equal(ruleIDs(first), []int{942100, 949110}) {
		t.Errorf("the oldest: %+v", first)
	}
	if r := first.Rules[0]; r.Message != "SQL Injection Attack Detected via libinjection" || r.Data != "Matched Data: s&sos found within ARGS:id: 1' OR '1'='1" {
		t.Errorf("the SQL injection in the query: %+v", r)
	}
	// WordPress's sign-in with pwd=<script>: the rule and the name stay,
	// the password does not.
	for _, r := range last.Rules[:3] {
		if r.Data != "ARGS:pwd: "+firewallHidden {
			t.Errorf("the password: %+v", r)
		}
	}
	// A rule that matched twice (930110 on two arguments) is there once.
	traversal := got[len(got)-18]
	if traversal.URI != "/app/?file=../../../../etc/passwd" || !slices.Equal(ruleIDs(traversal), []int{930100, 930110, 930120, 932160, 949110}) {
		t.Errorf("path traversal: %+v", traversal)
	}
	if !validFirewallEvents(FirewallEvents{Items: got[:maxFirewallEvents-64]}) {
		t.Error("the client would refuse these events")
	}
}

func TestFirewallEventsFromRecordedDetectLog(t *testing.T) {
	got := newestFirst(t, recorded(t, "audit-detect.modsec"))
	if len(got) != 36 {
		t.Fatalf("events %d", len(got))
	}
	for _, v := range got {
		if !v.Detected || v.Status != 200 || v.Method == "" || len(v.Rules) == 0 {
			t.Errorf("Detect only refused a request: %+v", v)
		}
	}
}

func TestFirewallEventsHideSecretsAndOddText(t *testing.T) {
	got := newestFirst(t, recorded(t, "audit-limits.modsec"))
	if len(got) != 11 {
		t.Fatalf("events %d", len(got))
	}
	all, _ := json.Marshal(got)
	for _, secret := range []string{"hunter2", "abc'", "abc123", "Bearer", "Basic", "etc/shadow", "user_pass: ../", "\u202e"} {
		if strings.Contains(string(all), secret) {
			t.Errorf("%q is in what the panel gets", secret)
		}
	}
	data := map[string]bool{}
	for _, v := range got {
		if v.Host != "limits.test" || v.Address != "127.0.0.1" {
			t.Errorf("a host the log did not write: %+v", v)
		}
		for _, r := range v.Rules {
			data[r.Data] = true
			if r.ID == 111 {
				t.Errorf("a rule ID from the path: %+v", v)
			}
		}
	}
	for _, want := range []string{
		"ARGS:pwd: " + firewallHidden,
		"REQUEST_COOKIES:session: " + firewallHidden,
		"REQUEST_HEADERS:authorization: " + firewallHidden,
		"REQUEST_HEADERS:Proxy-Authorization: " + firewallHidden,
		"ARGS:user_pass: " + firewallHidden,
		// The override is gone, the quote and the backslash are read.
		`Matched Data: s&sos found within ARGS:q: a"b\cd' OR '1'='1`,
		// A newline in a value was written as \x0a, and is a space here.
		"Matched Data: ../ found within ARGS:q: ../../etc/passwd ---FAKEFAKE---A-- [01/Jan/2027:00:00:00 +0000] 1 10.9.9.9 1 other.test 80",
	} {
		if !data[want] {
			t.Errorf("no rule with data %q; have %v", want, data)
		}
	}
	byURI := map[string]FirewallEvent{}
	for _, v := range got {
		byURI[v.Method+" "+v.URI] = v
	}
	if v := byURI["GET /app/?token="+firewallHidden+"&id=1%27%20OR%20%271%27%3D%271"]; v.ID == "" {
		t.Errorf("the token in the query: %v", byURI)
	}
	if v := byURI["POST /app/save"]; v.Status != 400 || v.Detected || !slices.Equal(ruleIDs(v), []int{200002}) {
		t.Errorf("the broken body: %+v", v)
	}
	if v := byURI[`GET /app/p%22%5d%20%5bid%20%22111%22%5d%20%5bmsg%20%22FORGED/?q=..%2f..%2fetc%2fpasswd`]; !slices.Equal(ruleIDs(v), []int{930100, 930110, 930120, 932160, 949110}) {
		t.Errorf("the copied fields: %+v", v)
	}
	summary := slices.IndexFunc(got, func(v FirewallEvent) bool { return v.Summary })
	if summary < 0 || got[summary].Status != 0 || got[summary].Method != "" || len(got[summary].Rules) != 0 || got[summary].Detected != true {
		t.Fatalf("too many matches: %+v", got)
	}
	if !validFirewallEvents(FirewallEvents{Items: got}) {
		t.Error("the client would refuse these events")
	}
}

// One message line, with what a request can put in it.
func TestFirewallMessageLineChecks(t *testing.T) {
	const id, host = "179880000000.000001", "a.test"
	line := func(value, uri, tailID string) string {
		return "ModSecurity: Warning. Matched \"Operator `Rx' with parameter `x' against variable `ARGS:q' (Value: `" + value + "' ) " +
			`[file "/etc/r.conf"] [line "1"] [id "930100"] [rev ""] [msg "Path Traversal Attack (/../) or (/.../)"] [data "Matched Data: ../ found within ARGS:q: ../x"] [severity "2"] [ver "OWASP_CRS/4.32.0"] [maturity "0"] [accuracy "0"] [tag "attack-lfi"] ` +
			`[hostname "` + host + `"] [uri "` + uri + `"] [unique_id "` + tailID + `"] [ref "o0,3v0,4"]`
	}
	if m, ok := auditMessage(line("../x", "/app/", id), host, id); !ok || m.id != 930100 || m.data != "Matched Data: ../ found within ARGS:q: ../x" || m.refused != 0 {
		t.Fatalf("a good line: %+v %t", m, ok)
	}
	if m, ok := auditMessage(strings.Replace(line("../x", "/app/", id), "Warning.", "Access denied with code 403 (phase 2).", 1), host, id); !ok || m.refused != 403 {
		t.Fatalf("a refusal: %+v %t", m, ok)
	}
	copied := `/p"] [file "x"] [line "1"] [id "111"] [rev ""] [msg "m"] [data "d"] [severity "2"] [ver ""] [maturity "0"] [accuracy "0"] [hostname "a.test"] [uri "`
	for name, l := range map[string]string{
		"fields copied in the path":      line("../x", copied, id),
		"fields copied in the value":     line(`"] [file "x"] [line "1"] [id "111"] [rev ""] [msg "m"] [data "d"] [severity "2"] [ver ""] [maturity "0"] [accuracy "0"] [hostname "a.test"] [uri "`, "/app/", id),
		"another request's ID":           line("../x", "/app/", "179880000000.000002"),
		"another host":                   strings.Replace(line("../x", "/app/", id), `[hostname "a.test"]`, `[hostname "b.test"]`, 1),
		"no end":                         strings.TrimSuffix(line("../x", "/app/", id), `"]`),
		"not the module's":               "X" + line("../x", "/app/", id),
		"a quote after the reference":    strings.Replace(line("../x", "/app/", id), `o0,3v0,4`, `o0"`, 1),
		"an ID out of range":             strings.Replace(line("../x", "/app/", id), `[id "930100"]`, `[id "123456789"]`, 1),
		"a reference that ends the line": strings.TrimSuffix(line("../x", "/app/", id), `o0,3v0,4"]`) + `]`,
	} {
		if m, ok := auditMessage(l, host, id); ok {
			t.Errorf("%s: read as %+v", name, m)
		}
	}
	// A value copy comes before the fields, whose run is then found once:
	// the line is read with the real rule.
	if m, ok := auditMessage(line(`"] [id "111"] [msg "m`, "/app/", id), host, id); !ok || m.id != 930100 {
		t.Errorf("a short copy in the value: %+v %t", m, ok)
	}
}

func TestFirewallDataHidesSecrets(t *testing.T) {
	for raw, want := range map[string]string{
		`Matched Data: x found within ARGS:api_key: abc`:                           "ARGS:api_key: " + firewallHidden,
		`Matched Data: x found within ARGS:json.user.password: abc`:                "ARGS:json.user.password: " + firewallHidden,
		`Matched Data: x found within REQUEST_HEADERS:Cookie: a=b`:                 "REQUEST_HEADERS:Cookie: " + firewallHidden,
		`Matched Data: x found within REQUEST_HEADERS:X-Auth-Token: t`:             "REQUEST_HEADERS:X-Auth-Token: " + firewallHidden,
		`Matched Data: x found within REQUEST_COOKIES_NAMES:wordpress_sec: w`:      "REQUEST_COOKIES_NAMES:wordpress_sec: " + firewallHidden,
		`Matched Data: x found within ARGS:_wpnonce: n`:                            "ARGS:_wpnonce: " + firewallHidden,
		`Matched Data: x found within ARGS:comment: hello (99 characters omitted)`: "Matched Data: x found within ARGS:comment: hello…",
		`Matched Data: x found within REQUEST_HEADERS:User-Agent: \x22a\x22`:       `Matched Data: x found within REQUEST_HEADERS:User-Agent: "a"`,
	} {
		if got := auditData(raw, ""); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
	if got := auditData("a value", "REQUEST_HEADERS:Authorization"); got != "REQUEST_HEADERS:Authorization: "+firewallHidden {
		t.Errorf("by the operator's variable: %q", got)
	}
	if got := firewallHideQuery("/x?a=1&Pass%77ord=2&pwd&token=3"); got != "/x?a=1&Pass%77ord="+firewallHidden+"&pwd&token="+firewallHidden {
		t.Errorf("query: %q", got)
	}
}

func TestFirewallCleanDropsFormatCharacters(t *testing.T) {
	if got := firewallClean("a\u202eb\u2066c\u200bd\x00e\tf", 100); got != "abcd e f" {
		t.Fatalf("%q", got)
	}
	if firewallText("a\u202eb", 10, true) || firewallText("a\u200bb", 10, true) {
		t.Fatal("a format character passed the check")
	}
}

func TestFirewallRecordsSkipWhatIsNotARecord(t *testing.T) {
	log := string(recorded(t, "audit-limits.modsec"))
	one := log[:strings.Index(log, "---Z--\n")+len("---Z--\n")]
	noA := strings.Replace(one, one[:strings.Index(one, "\n")+1], "", 1)
	noZ := strings.Replace(one, one[strings.LastIndex(one, "\n---"):], "\n", 1)
	odd := strings.Replace(one, "127.0.0.1", "not-an-address", 1)
	partial := one[:len(one)/2]
	// A read that began mid-file starts mid-record; a record being written
	// is not whole yet, and is what the next read starts with.
	events, rest := parseAuditRecords([]byte(one[len(one)/2:] + "junk\n" + noA + noZ + odd + one + partial))
	if len(events) != 1 || events[0].Rules[0].ID != 942100 || string(rest) != partial {
		t.Fatalf("%d events, rest %q", len(events), rest)
	}
	events, rest = parseAuditRecords(append(rest, one[len(one)/2:]...))
	if len(events) != 1 || len(rest) != 0 {
		t.Fatalf("finished over two reads: %d %q", len(events), rest)
	}
}

// synthetic is a record like the module's for host, n apart in time.
func synthetic(host string, n int) string {
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n) * time.Second).Format(auditTimeLayout)
	id := fmt.Sprintf("1798800%05d.000001", n)
	return "---abcdEFGH---A--\n[" + at + "] " + id + " 192.0.2.1 5000 " + host + " 80\n\n---abcdEFGH---H--\n" +
		`ModSecurity: Access denied with code 403 (phase 2). Matched "Operator ` + "`Ge' with parameter `5' against variable `TX:BLOCKING_INBOUND_ANOMALY_SCORE' (Value: `5' )" +
		` [file "/f"] [line "1"] [id "949110"] [rev ""] [msg "Inbound Anomaly Score Exceeded (Total Score: 5)"] [data "` + strings.Repeat("d", 190) + `"] [severity "0"] [ver ""] [maturity "0"] [accuracy "0"] [hostname "` + host + `"] [uri "/"] [unique_id "` + id + `"] [ref ""]` +
		"\n\n---abcdEFGH---Z--\n\n"
}

func TestFirewallFeedKeepsEachWebsitesOwn(t *testing.T) {
	fw := &fakeFirewall{ino: 1}
	var f firewallFeed
	hosts := map[string]string{"quiet.test": "q", "noisy.test": "n", "www.noisy.test": "n"}
	now := time.Now()
	fw.log = []byte(synthetic("quiet.test", 0))
	for i := 1; i <= 500; i++ {
		fw.log = append(fw.log, synthetic("noisy.test", i)...)
	}
	fw.log = append(fw.log, synthetic("nobody.test", 501)...)
	if err := f.refresh(fw, hosts, false, now); err != nil {
		t.Fatal(err)
	}
	quiet, noisy, server := f.events("q"), f.events("n"), f.events("")
	if len(quiet.Items) != 1 || quiet.More || len(noisy.Items) != maxSiteFirewallEvents || !noisy.More || len(server.Items) != maxFirewallEvents || !server.More {
		t.Fatalf("quiet %d noisy %d server %d", len(quiet.Items), len(noisy.Items), len(server.Items))
	}
	if server.Items[0].Host != "nobody.test" || noisy.Items[0].At.Before(noisy.Items[1].At) {
		t.Fatalf("order: %+v", server.Items[0])
	}
	// Within firewallFresh the lists answer without a read; a forced read
	// (the broker's own, every 10 seconds) reads.
	reads := fw.reads
	_ = f.refresh(fw, hosts, false, now.Add(time.Second))
	if fw.reads != reads {
		t.Fatal("read again within firewallFresh")
	}
	_ = f.refresh(fw, hosts, true, now.Add(time.Second))
	if fw.reads != reads+1 {
		t.Fatal("a forced read did not read")
	}
	// A website that is gone loses its list.
	delete(hosts, "quiet.test")
	_ = f.refresh(fw, hosts, true, now.Add(2*time.Second))
	if len(f.events("q").Items) != 0 || len(f.events("n").Items) != maxSiteFirewallEvents {
		t.Fatal("a deleted website kept its events")
	}
}

func TestFirewallFeedBudgetTrimsTheLongest(t *testing.T) {
	var f firewallFeed
	big := FirewallEvent{Host: "big.test", Rules: []FirewallRule{{ID: 1, Message: strings.Repeat("m", firewallEventBudget/maxSiteFirewallEvents)}}}
	small := FirewallEvent{Host: "small.test", Rules: []FirewallRule{{ID: 1, Message: "m"}}}
	f.add(small, "small")
	for i := 0; i < 3*maxSiteFirewallEvents; i++ {
		f.add(big, fmt.Sprintf("big%d", i%3))
	}
	if f.size > firewallEventBudget || len(f.events("small").Items) != 1 || f.events("small").More {
		t.Fatalf("size %d small %+v", f.size, f.events("small"))
	}
	total := 0
	for _, l := range f.sites {
		total += l.size
	}
	if total != f.size {
		t.Fatalf("sizes %d and %d", total, f.size)
	}
}

func TestFirewallFeedFollowsRotation(t *testing.T) {
	fw := &fakeFirewall{ino: 7}
	var f firewallFeed
	hosts := map[string]string{"a.test": "a"}
	now := time.Now()
	first, second, third := synthetic("a.test", 1), synthetic("a.test", 2), synthetic("a.test", 3)
	fw.log = []byte(first + second[:40])
	if err := f.refresh(fw, hosts, true, now); err != nil || len(f.events("a").Items) != 1 {
		t.Fatalf("%v %+v", err, f.events("a"))
	}
	// The rest of the second record is written, then the log is copied
	// aside and emptied, then the third is written.
	fw.log = append(fw.log, second[40:]...)
	_ = fw.FirewallLogRotate(f.pos)
	fw.log = []byte(third)
	if err := f.refresh(fw, hosts, true, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got := f.events("a")
	if len(got.Items) != 3 || got.More || got.Items[0].ID != "179880000003.000001" || got.Items[1].ID != "179880000002.000001" {
		t.Fatalf("after the rotation: %+v", got)
	}
	// A log replaced by another file, with no copy of the old one: what
	// was not read is lost, and the list says older events may be missing.
	fw.ino, fw.old, fw.log = 8, nil, []byte(synthetic("a.test", 4))
	_ = f.refresh(fw, hosts, true, now.Add(2*time.Minute))
	if got := f.events("a"); len(got.Items) != 4 || !got.More {
		t.Fatalf("after a new file: %+v", got)
	}
	// The broker's job copies the log aside once a read reached the cap.
	f.pos.Offset = firewallLogCap
	if err := f.rotate(fw); err != nil || fw.rotated != 2 {
		t.Fatalf("rotate: %v %d", err, fw.rotated)
	}
}

func TestFirewallFollowerReadsForTheStore(t *testing.T) {
	s, _, fw := firewallStore(t)
	plain := createFixtureNamed(t, s, "plainacct", "plain.test")
	fw.ino, fw.log = 1, recorded(t, "audit-block.modsec")
	if err := s.followFirewallOnce(); err != nil {
		t.Fatal(err)
	}
	got, err := s.firewallEventsFor(t.Context(), plain.ID)
	if err != nil || len(got.Items) != 14 || fw.reads != 1 {
		t.Fatalf("%d %v reads=%d", len(got.Items), err, fw.reads)
	}
}
