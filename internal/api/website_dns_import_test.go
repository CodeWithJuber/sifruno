package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/migrateverify"
	"sifruno/internal/wizard"
	"sifruno/internal/zonefile"
)

const importText1 = "$TTL 14400\n@ IN SOA ns1.old.test. root.old.test. 1 2 3 4 5\n@ A 198.51.100.7\nwww CNAME @\n@ MX 0 @\nblog A 198.51.100.7\n@ TXT \"v=spf1 a mx ~all\"\n"

// importFixture is a zone as enabling it makes it, on a server without a
// mail server, whose broker writes into the fake zone.
func importFixture(t *testing.T) (siteFixture, *emailBroker, Website) {
	t.Helper()
	f, b, site := emailFixture(t)
	b.err = hostaccounts.ErrEmailOff
	b.zone.RecordSets = newZone().zone
	return f, b, site
}

// importBody takes from text what the preview p of it offered.
func importBody(p WebsiteDNSImportPreview, text string, take ...string) map[string]any {
	rows := []map[string]string{}
	for _, one := range take {
		name, typ, _ := strings.Cut(one, " ")
		rows = append(rows, map[string]string{"name": name, "type": typ})
	}
	return map[string]any{"expected_revision": p.Revision, "expected_serial": p.Serial, "expected_plan": p.Plan, "text": text, "take": rows}
}

func previewImport(t *testing.T, f siteFixture, site Website, text string, cookie *http.Cookie, csrf string) WebsiteDNSImportPreview {
	t.Helper()
	w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import/preview"), map[string]any{"expected_revision": site.Revision, "text": text}, cookie, csrf)
	var got WebsiteDNSImportPreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

// The preview changes nothing; the write then writes what it offered, one
// set at a time with the serial of the write before, and MX last.
func TestWebsiteDNSImport(t *testing.T) {
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	got := previewImport(t, f, site, importText1, cookie, csrf)
	if want := strings.Join([]string{
		"[ ] @ SOA left_out ; " + importSOA, "[ ] @ A left_out ; " + importWebsite, "[ ] www CNAME left_out ; " + importWebsite, "[x] @ MX new 0 mail.example.com; " + importMX,
		"[x] blog A new 198.51.100.7; " + importOldServer, "[x] @ TXT new v=spf1 ip4:198.51.100.7 a mx ~all; " + importSPF, "[x] mail A new 198.51.100.7; " + importMXName,
	}, "\n"); rowsOf(got.Records) != want {
		t.Fatalf("%s", rowsOf(got.Records))
	}
	if got.Serial != 7 || got.Revision != site.Revision || got.Domain != "example.com" || got.HasMX || got.TTLLimited {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(b.calls, []string{"read " + site.AccountID}) {
		t.Fatalf("%q", b.calls)
	}
	b.calls = nil
	w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, importText1, "@ MX", "@ TXT", "mail A", "mail A"), cookie, csrf)
	var zone WebsiteDNS
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &zone) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	set := func(serial int, rest string) string {
		return fmt.Sprintf("set %s rev=%d serial=%d %s actor=local-operator", site.AccountID, site.Revision, serial, rest)
	}
	if want := []string{"read " + site.AccountID, set(7, "@ TXT ttl=14400 v=spf1 ip4:198.51.100.7 a mx ~all"), set(8, "mail A ttl=3600 198.51.100.7"), set(9, "@ MX ttl=14400 0 mail.example.com")}; !slices.Equal(b.calls, want) {
		t.Fatalf("got %q\nwant %q", b.calls, want)
	}
	if zone.Serial != 10 || len(zone.RecordSets) != 7 {
		t.Fatalf("%+v", zone)
	}
	// Once more: all of it is there, so nothing of it can be taken.
	again := previewImport(t, f, site, importText1, cookie, csrf)
	if !again.HasMX || again.Serial != 10 {
		t.Fatalf("%+v", again)
	}
	for _, r := range again.Records {
		if r.Name != "blog" && (r.Take || len(r.After) > 0) {
			t.Errorf("%+v", r)
		}
	}
}

// The write judges the text itself: what the preview would not offer now is
// refused whole, before anything is written.
func TestWebsiteDNSImportTrustsNoPreview(t *testing.T) {
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	many := ""
	var all []string
	for i := range 500 {
		many += fmt.Sprintf("r%d A 192.0.2.1\n", i)
		all = append(all, fmt.Sprintf("r%d A", i))
	}
	seen := previewImport(t, f, site, importText1, cookie, csrf)
	older, unread := seen, seen
	older.Serial, unread.Serial = 6, 0
	for name, c := range map[string]struct {
		body any
		code int
		says string
	}{
		"a row left out":              {importBody(seen, importText1, "blog A", "@ A"), 422, dnsImportMoved},
		"a row not in the file":       {importBody(seen, importText1, "other A"), 422, dnsImportMoved},
		"nothing ticked":              {importBody(seen, importText1), 422, dnsImportNoneTaken},
		"mail to a name with nothing": {importBody(seen, importText1, "@ MX", "@ TXT"), 422, "The record MX of example.com sends mail to mail.example.com, which would have no address in the zone, so nothing was changed. Tick the record that gives mail.example.com its address too"},
		"too much for one zone":       {importBody(previewImport(t, f, site, many, cookie, csrf), many, all...), 422, dnsImportFull},
		"an older zone":               {importBody(older, importText1, "blog A"), 409, dnsStale},
		"no serial":                   {importBody(unread, importText1, "blog A"), 422, dnsNoSerial},
		"an older website":            {map[string]any{"expected_revision": site.Revision + 1, "expected_serial": 7, "text": importText1, "take": []any{}}, 409, websiteStale},
		"a file with an error":        {importBody(seen, "blog A 192.0.2.1\nnot a record", "blog A"), 422, `Line 2 of this text is not a DNS record, near "record", so nothing was read. Correct or remove that line, then try again.`},
		"take that is no list":        {map[string]any{"expected_revision": site.Revision, "expected_serial": 7, "text": importText1, "take": "blog"}, 422, "take must be a list"},
		"take of numbers":             {map[string]any{"expected_revision": site.Revision, "expected_serial": 7, "text": importText1, "take": []any{map[string]any{"name": 1}}}, 422, "take must be a list"},
		"another field":               {map[string]any{"expected_revision": site.Revision, "customer": false}, 422, "a field this form does not use"},
		"a serial too large":          {map[string]any{"expected_revision": site.Revision, "expected_serial": 1 << 33, "text": importText1, "take": []any{}}, 422, "32 bits"},
		"a body too large":            {importBody(seen, strings.Repeat("x", 1<<20), "blog A"), 413, "larger than 1 MiB"},
	} {
		b.calls = nil
		w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), c.body, cookie, csrf)
		if w.Code != c.code || !strings.Contains(decodedDetail(w.Body.Bytes()), c.says) {
			t.Errorf("%s: %d %.400s", name, w.Code, w.Body.String())
		}
		if slices.ContainsFunc(b.calls, func(call string) bool { return strings.HasPrefix(call, "set ") }) {
			t.Errorf("%s: written: %q", name, b.calls)
		}
	}
	// The site's own csrf and origin rules hold here as on the other routes.
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(seen, importText1, "blog A"), cookie, ""); w.Code != 403 {
		t.Errorf("without a CSRF token: %d", w.Code)
	}
}

// What the panel would write can change while the zone and the website do
// not, as when email is turned on: what the person saw is what is written,
// or nothing is.
func TestWebsiteDNSImportRefusesAPlanNobodySaw(t *testing.T) {
	const text = "@ A 198.51.100.7\n@ TXT \"v=spf1 a mx ~all\"\n@ TXT keep=1\n"
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	seen := previewImport(t, f, site, text, cookie, csrf)
	if again := previewImport(t, f, site, text, cookie, csrf); again.Plan != seen.Plan || len(seen.Plan) != 64 {
		t.Fatalf("%q, then %q", seen.Plan, again.Plan)
	}
	refused := func(what string, p WebsiteDNSImportPreview, text string) {
		t.Helper()
		b.calls = nil
		w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(p, text, "@ TXT"), cookie, csrf)
		if w.Code != 422 || decodedDetail(w.Body.Bytes()) != dnsImportMoved || slices.ContainsFunc(b.calls, func(call string) bool { return strings.HasPrefix(call, "set ") }) {
			t.Errorf("%s: %d %s %q", what, w.Code, w.Body.String(), b.calls)
		}
	}
	unnamed := seen
	unnamed.Plan = ""
	refused("no plan", unnamed, text)
	refused("the plan of another text", seen, text+"@ TXT more=1\n")
	b.err = nil // email is turned on; the zone and the website stay as they are
	now := previewImport(t, f, site, text, cookie, csrf)
	if now.Serial != seen.Serial || now.Revision != seen.Revision || now.Plan == seen.Plan {
		t.Fatalf("%+v\n%+v", seen, now)
	}
	refused("the plan from before", seen, text)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(now, text, "@ TXT"), cookie, csrf); w.Code != 200 || !strings.Contains(b.calls[len(b.calls)-1], " @ TXT ttl=3600 keep=1 ") {
		t.Errorf("the plan of now: %d %s %q", w.Code, w.Body.String(), b.calls)
	}
}

// decodedDetail is a problem's words, or the raw answer when it has none.
func decodedDetail(raw []byte) string {
	var p struct{ Detail, Message string }
	if json.Unmarshal(raw, &p) == nil && p.Detail+p.Message != "" {
		return p.Detail + p.Message
	}
	return string(raw)
}

func TestWebsiteDNSImportSaysWhatIsWrongWithAText(t *testing.T) {
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	for text, want := range map[string]string{
		"":                             dnsImportNoText,
		"; only words":                 dnsImportEmpty,
		"$GENERATE 1-9 h$ A 192.0.2.1": dnsImportDirective,
		strings.Repeat("; 7\n", zonefile.MaxBytes/4) + ";": dnsImportTooLarge,
		strings.Repeat("a A 192.0.2.1\n", 2001):            dnsImportTooMany,
		"other.test. IN SOA a.test. b.test. 1 2 3 4 5":     dnsImportOtherZone("other.test", "example.com"),
		"a A 1.2.3": dnsImportSyntax(&zonefile.SyntaxError{Line: 1, Near: "1.2.3"}),
	} {
		w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import/preview"), map[string]any{"expected_revision": site.Revision, "text": text}, cookie, csrf)
		if w.Code != 422 || decodedDetail(w.Body.Bytes()) != want {
			t.Errorf("%.30q: %d %s", text, w.Code, w.Body.String())
		}
	}
	if len(b.calls) != 0 {
		t.Errorf("%q", b.calls)
	}
}

// A write that fails half way names what was written, where it stopped and
// what is left.
func TestWebsiteDNSImportStopsAndSaysWhere(t *testing.T) {
	text := "a A 192.0.2.1\nb A 192.0.2.1\nc A 192.0.2.1\n"
	for err, why := range map[error]string{
		hostaccounts.ErrConflict: "the DNS zone changed meanwhile", hostaccounts.ErrDNSZoneTaken: "another website on this server uses that name", hostaccounts.ErrInvalid: "the server refused the record",
		hostaccounts.ErrUnavailable: "the DNS server did not confirm it, so the panel cannot tell whether it was written",
	} {
		f, b, site := importFixture(t)
		cookie, csrf := websiteSignIn(t, f)
		b.setFail, b.setErr = 2, err
		w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(previewImport(t, f, site, text, cookie, csrf), text, "a A", "b A", "c A"), cookie, csrf)
		want := "Not every record was written. Stopped at A of b.example.com: " + why + ". Reload the page to see the records as they are now, then try again. Written: A of a.example.com. Not tried: A of c.example.com."
		if w.Code < 409 || decodedDetail(w.Body.Bytes()) != want {
			t.Errorf("%v: %d %s", err, w.Code, w.Body.String())
		}
	}
}

// The page shows 900 characters of an answer (web/src/lib): why it stopped
// and what to do next must be among them however many records there are, and
// a list that is cut must say so.
func TestDNSWriteFailedFitsThePage(t *testing.T) {
	const page = 900
	names := []string{"mail", "webmail", "autoconfig", "autodiscover", "_dmarc", "default._domainkey", "google._domainkey", "selector1._domainkey", "_autodiscover._tcp", "staging", strings.Repeat("k", 32) + "._domainkey.news"}
	for _, domain := range []string{"example.com", "client-website-example.com", strings.Repeat("a", 60) + ".example.com"} {
		for total := 1; total <= 60; total++ {
			var sets []emailDNSSet
			for i := range total {
				sets = append(sets, emailDNSSet{name: names[i%len(names)], typ: "CNAME"})
			}
			for written := range total {
				got := dnsWriteFailed(hostaccounts.ErrUnavailable, "email record", domain, sets[:written], sets[written:]).Error()
				stop, next := strings.Index(got, "Stopped at "+emailSetName(domain, sets[written])+": the DNS server did not confirm it, so the panel cannot tell whether it was written."), strings.Index(got, "Reload the page to see the records as they are now, then try again.")
				if len(got) > page || stop < 0 || next < stop {
					t.Fatalf("%s, %d of %d written: %d characters: %s", domain, written, total, len(got), got)
				}
				for label, n := range map[string]int{"Written: ": written, "Not tried: ": total - written - 1} {
					_, list, there := strings.Cut(got[next:], label)
					list, _, _ = strings.Cut(list, ". ")
					list, more, _ := strings.Cut(strings.TrimSuffix(list, "."), " and ")
					rest, _ := strconv.Atoi(strings.TrimSuffix(more, " more"))
					if there != (n > 0) || there && len(strings.Split(list, ", "))+rest != n {
						t.Fatalf("%s, %d of %d written: %s%q and %q", domain, written, total, label, list, more)
					}
				}
			}
		}
	}
}

func TestWebsiteDNSImportNeedsALiveHostedZone(t *testing.T) {
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	seen := previewImport(t, f, site, importText1, cookie, csrf)
	ask := func(path string) (int, string) {
		w := websiteRequest(f.handler, "POST", sitePath(site, path), importBody(seen, importText1, "blog A"), cookie, csrf)
		if path == "dns/import/preview" {
			w = websiteRequest(f.handler, "POST", sitePath(site, path), map[string]any{"expected_revision": site.Revision, "text": importText1}, cookie, csrf)
		}
		return w.Code, w.Body.String()
	}
	both := func(what string, code int, says string) {
		t.Helper()
		for _, path := range []string{"dns/import/preview", "dns/import"} {
			if got, body := ask(path); got != code || !strings.Contains(body, says) {
				t.Errorf("%s, %s: %d %s", what, path, got, body)
			}
		}
	}
	b.err = hostaccounts.ErrUnavailable
	both("the mail server does not answer", 503, dnsImportNoMail)
	b.err = hostaccounts.ErrEmailOff
	b.zone.Hosted = false
	both("no zone here", 409, dnsGone)
	b.zone.Hosted, b.dnsBroker.err = true, hostaccounts.ErrDNSOff
	both("no DNS here", 409, dnsOff)
	b.dnsBroker.err = hostaccounts.ErrUnavailable
	both("PowerDNS does not answer", 503, dnsNoAnswer)
	b.dnsBroker.err = nil
	for i := range b.sitesBroker.accounts {
		b.sitesBroker.accounts[i].State = "suspended"
	}
	both("a suspended website", 409, dnsRecordsNotLive)
}

func TestWebsiteDNSImportWhereEmailIsHosted(t *testing.T) {
	f, b, site := importFixture(t)
	b.err = nil // emailFixture's domain with email on
	cookie, csrf := websiteSignIn(t, f)
	got := previewImport(t, f, site, "@ MX 5 mx.example.net.\nsel._domainkey TXT \"v=DKIM1; p=old\"", cookie, csrf)
	if !got.HasMX || rowsOf(got.Records) != "[ ] @ MX new 5 mx.example.net; "+importMXHosted+"\n[ ] sel._domainkey TXT left_out ; "+importDKIMHosted {
		t.Fatalf("%t %s", got.HasMX, rowsOf(got.Records))
	}
}

// What an MX record is written to must have an address then, and not one of
// this server, which takes no mail here, unless the preview said that.
func TestDNSImportNoHost(t *testing.T) {
	facts := newZone(dnsSet("a", "A", "192.0.2.1"), dnsSet("six", "AAAA", "2001:db8::1"), dnsSet("*.w", "A", "192.0.2.1"), dnsSet("t.w", "TXT", "x"), dnsSet("*.here", "CNAME", "Example.com"),
		dnsSet("mail", "CNAME", "example.com"), dnsSet("own", "A", "203.0.113.10"), dnsSet("far", "CNAME", "mx.example.net"), dnsSet("near", "CNAME", "a.example.com"), dnsSet("lost", "CNAME", "b.example.com"),
		dnsSet("r1", "CNAME", "r2.example.com"), dnsSet("r2", "CNAME", "r1.example.com"))
	noAddress, leadsHere := "would have no address in the zone", "would lead to this server"
	for host, want := range map[string]string{"a.example.com": "", "A.example.com": "", "six.example.com": "", "x.w.example.com": "", "y.x.w.example.com": "", "mx.example.net": "", "far.example.com": "", "near.example.com": "",
		"t.w.example.com": noAddress, "w.example.com": noAddress, "b.example.com": noAddress, "lost.example.com": noAddress, "r1.example.com": noAddress,
		"example.com": leadsHere, "www.example.com": leadsHere, "own.example.com": leadsHere, "mail.example.com": leadsHere, "x.here.example.com": leadsHere} {
		write := []emailDNSSet{{"@", "MX", 300, []string{"5 " + host}}}
		if got := dnsImportNoHost(facts, facts.zone, nil, write); (got == "") != (want == "") || !strings.Contains(got, want) || got != "" && !strings.Contains(got, "MX of example.com sends mail to "+host) {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
		if want != leadsHere {
			continue
		}
		if got := dnsImportNoHost(facts, facts.zone, []WebsiteDNSImportRecord{{Name: "@", Type: "MX", Note: importMXHere}}, write); got != "" {
			t.Errorf("%s, and the preview said so: %q", host, got)
		}
		hosted := facts
		hosted.hosted = true
		if got := dnsImportNoHost(hosted, facts.zone, nil, write); got != "" {
			t.Errorf("%s, where this server takes the mail: %q", host, got)
		}
	}
}

// The zone's own mail name leads here, whatever address the file has for
// it: mail that is to stay on the old server gets another name, and is not
// written without that name's address.
func TestWebsiteDNSImportKeepsMailOffTheZonesOwnMailName(t *testing.T) {
	const text = "@ A 198.51.100.7\nmail A 198.51.100.7\n@ MX 0 mail.example.com.\n"
	f, b, site := importFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.zone.RecordSets = newZone(dnsSet("mail", "CNAME", "example.com")).zone
	got := previewImport(t, f, site, text, cookie, csrf)
	w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, text, "@ MX"), cookie, csrf)
	if w.Code != 422 || !strings.Contains(decodedDetail(w.Body.Bytes()), "sends mail to oldmail.example.com, which would have no address in the zone") {
		t.Errorf("the MX record alone: %d %s", w.Code, w.Body.String())
	}
	b.calls = nil
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, text, "@ MX", "oldmail A"), cookie, csrf); w.Code != 200 || len(b.calls) != 3 ||
		!strings.Contains(b.calls[1], " oldmail A ttl=3600 198.51.100.7 ") || !strings.Contains(b.calls[2], " @ MX ttl=3600 0 oldmail.example.com ") {
		t.Errorf("both: %d %q", w.Code, b.calls)
	}

	// A wildcard that leads here answers for a name that is not ticked.
	f, b, site = importFixture(t)
	cookie, csrf = websiteSignIn(t, f)
	b.zone.RecordSets = newZone(dnsSet("*", "A", "203.0.113.10")).zone
	got = previewImport(t, f, site, text, cookie, csrf)
	b.calls = nil
	w = websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, text, "@ MX"), cookie, csrf)
	if w.Code != 422 || !strings.Contains(decodedDetail(w.Body.Bytes()), "sends mail to mail.example.com, which would lead to this server") || len(b.calls) != 1 {
		t.Errorf("a wildcard: %d %s %q", w.Code, w.Body.String(), b.calls)
	}

	// What the preview said about it may be ticked all the same.
	f, b, site = importFixture(t)
	cookie, csrf = websiteSignIn(t, f)
	b.zone.RecordSets = newZone(dnsSet("mail", "CNAME", "example.com")).zone
	got = previewImport(t, f, site, "@ MX 0 mail.example.com.\n", cookie, csrf)
	if rowsOf(got.Records) != "[ ] @ MX new 0 mail.example.com; "+importMXHere {
		t.Fatalf("%s", rowsOf(got.Records))
	}
	if w = websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, "@ MX 0 mail.example.com.\n", "@ MX"), cookie, csrf); w.Code != 200 {
		t.Errorf("ticked on purpose: %d %s", w.Code, w.Body.String())
	}
}

// The largest text, all of it in rows that need every rule, is judged fast.
func TestDNSImportOfTheLargestFileIsQuick(t *testing.T) {
	var text strings.Builder
	text.WriteString("@ A 198.51.100.7\n")
	for i := range zonefile.MaxRecords - 1 {
		fmt.Fprintf(&text, "n%d.a.b.c CNAME @\n", i)
	}
	facts := newZone()
	for i := range 495 {
		facts.zone = append(facts.zone, dnsSet(fmt.Sprintf("z%d.a.b", i), "CNAME", "www.example.com"))
	}
	facts.customer, facts.keep.Server, facts.others = true, []string{"ns1.example.com", "panel.example.com"}, []string{"x.example.com"}
	began := time.Now()
	rows := planOf(t, text.String(), facts)
	if took := time.Since(began); took > 3*time.Second || len(rows) != zonefile.MaxRecords {
		t.Errorf("%d rows in %v", len(rows), took)
	} else {
		t.Logf("%d rows in %v", len(rows), took)
	}
}

// A customer imports into its own website's zone only, as it changes one
// record: nothing the host keeps, each write marked as a customer's, and
// within the same limit, where an import counts as one change.
func TestWebsiteDNSImportForACustomer(t *testing.T) {
	f, b, site := importFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	b.zone.RecordSets[1].Values = []string{"ns1.example.com", "ns2.host.test"}
	text := importText1 + "ns1 A 198.51.100.7\n* A 198.51.100.7\n"
	got := previewImport(t, f, site, text, cookie, csrf)
	rows := rowsOf(got.Records)
	for _, want := range []string{"[ ] @ A left_out ; " + importWebsite, "[ ] ns1 A left_out ; " + importKept, "[ ] * A left_out ; " + importKeptAnswer, "[x] blog A new 198.51.100.7;", "[x] mail A new 198.51.100.7;"} {
		if !strings.Contains(rows, want) {
			t.Errorf("no %q in\n%s", want, rows)
		}
	}
	b.calls = nil
	for _, kept := range []string{"ns1 A", "* A", "@ A", "@ NS"} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, text, "blog A", kept), cookie, csrf); w.Code != 422 || !strings.Contains(w.Body.String(), dnsImportMoved) {
			t.Errorf("%s: %d %s", kept, w.Code, w.Body.String())
		}
	}
	if slices.ContainsFunc(b.calls, func(call string) bool { return strings.HasPrefix(call, "set ") }) {
		t.Fatalf("%q", b.calls)
	}
	b.calls = nil
	if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(got, text, "blog A", "mail A"), cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if len(b.calls) != 3 || !strings.HasSuffix(b.calls[1], " customer=true panel= ns= addr=203.0.113.10 actor=customer:alice") || !strings.HasSuffix(b.calls[2], " customer=true panel= ns= addr=203.0.113.10 actor=customer:alice") {
		t.Fatalf("%q", b.calls)
	}
	// Two sets were one change; the count of the records route goes on.
	for i := range dnsChangeCount - 1 {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "dns/records"), map[string]any{"expected_revision": site.Revision, "expected_serial": b.zone.Serial, "name": "x", "type": "TXT", "ttl": 300, "values": []string{fmt.Sprint(i)}}, cookie, csrf); w.Code != 200 {
			t.Fatalf("change %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := websiteRequest(f.handler, "POST", sitePath(site, "dns/import"), importBody(previewImport(t, f, site, "new A 192.0.2.1", cookie, csrf), "new A 192.0.2.1", "new A"), cookie, csrf)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), dnsTooManyChanges) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"dns/import/preview", "dns/import"} {
		other := "/api/v1/websites/sites/" + strings.Repeat("a", 32) + "/" + path
		if w := websiteRequest(f.handler, "POST", other, importBody(got, "a A 192.0.2.1", "a A"), cookie, csrf); w.Code != 404 {
			t.Errorf("another website, %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

// movedFixture is a website moved from cPanel whose zone this server hosts,
// with the zone file its old server had.
func movedFixture(t *testing.T, zone string) (siteFixture, *emailBroker, Website, string) {
	t.Helper()
	f := websiteFixture(t)
	store, err := wizard.OpenStore(filepath.Join(realTempDir(t), "wizard"))
	if err != nil {
		t.Fatal(err)
	}
	accounts := &sitesBroker{}
	runner := wizard.New(accounts, wizardDatabaseSpy{}, store, nil)
	runner.EnableMigrations(wizard.MigrationOptions{Broker: &migrationSpy{pinned: true, zone: zone}, Databases: hashSpy{}, Connect: "127.0.0.1:80", Address: "203.0.113.10",
		Verify: func(context.Context, migrateverify.Options) (migrateverify.Report, error) {
			return migrateverify.Report{CutoverAllowed: true}, nil
		}})
	job, err := runner.StartMigration(context.Background(), wizard.MigrationInput{Source: testSourceID, Username: "shopone"}, "local-operator")
	if err != nil {
		t.Fatal(err)
	}
	runner.Wait()
	job, _ = runner.Get(job.ID)
	if job.State != wizard.StateSucceeded {
		t.Fatalf("%+v", job.Error)
	}
	b := &emailBroker{err: hostaccounts.ErrEmailOff, dnsBroker: &dnsBroker{sitesBroker: accounts,
		zone: hostaccounts.DNSZone{Available: true, Domain: job.Domain, Hosted: true, Serial: 7, RecordSets: newZone().zone, Recent: []hostaccounts.DNSEvent{}}}}
	f.handler = New(Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	return f, b, website(accounts.accounts[0], job, nil), job.CreatedAt
}

func readOldZone(t *testing.T, f siteFixture, site Website, cookie *http.Cookie) (WebsiteDNS, WebsiteDNSOldZone) {
	t.Helper()
	var zone WebsiteDNS
	var old WebsiteDNSOldZone
	for path, into := range map[string]any{"dns": &zone, "dns/import/old": &old} {
		if w := websiteRequest(f.handler, "GET", sitePath(site, path), nil, cookie, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), into) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	return zone, old
}

// The zone file a move kept is offered with the zone and goes through the
// same preview; a website without one has none to read.
func TestWebsiteDNSOldZone(t *testing.T) {
	f, b, site, at := movedFixture(t, importText1)
	cookie, csrf := websiteSignIn(t, f)
	zone, old := readOldZone(t, f, site, cookie)
	if zone.OldRecords != at || old != (WebsiteDNSOldZone{AccountID: site.AccountID, Domain: site.Domain, ReadAt: at, Text: importText1}) {
		t.Fatalf("%q %+v", zone.OldRecords, old)
	}
	if got := previewImport(t, f, site, old.Text, cookie, csrf); len(got.Records) != 7 {
		t.Fatalf("%s", rowsOf(got.Records))
	}
	if slices.ContainsFunc(b.calls, func(call string) bool { return strings.HasPrefix(call, "set ") }) {
		t.Fatalf("a record was written: %q", b.calls)
	}

	f, _, site, _ = movedFixture(t, "")
	cookie, _ = websiteSignIn(t, f)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns/import/old"), nil, cookie, ""); w.Code != 404 || !strings.Contains(decodedDetail(w.Body.Bytes()), dnsOldNone) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns"), nil, cookie, ""); w.Code != 200 || strings.Contains(w.Body.String(), "old_records") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// A customer reads the old zone of its own website only, as it reads the
// zone: another website's is not there for it, kept or not.
func TestWebsiteDNSOldZoneForACustomer(t *testing.T) {
	f, b, site, at := movedFixture(t, importText1)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	zone, old := readOldZone(t, f, site, cookie)
	if zone.OldRecords != at || old.Text != importText1 {
		t.Fatalf("%q %+v", zone.OldRecords, old)
	}
	if got := previewImport(t, f, site, old.Text, cookie, csrf); len(got.Records) != 7 {
		t.Fatalf("%s", rowsOf(got.Records))
	}
	second := b.accounts[0]
	second.ID, second.Username, second.Domain = strings.Repeat("a", 32), "second", "second.example.test"
	b.accounts = append(b.accounts, second)
	other, _ := customerSession(t, f, adminCookie, adminCSRF, "bob", loopback(f), second.ID)
	if w := websiteRequest(f.handler, "GET", sitePath(site, "dns/import/old"), nil, other, ""); w.Code != 404 || strings.Contains(w.Body.String(), "198.51.100.7") || strings.Contains(w.Body.String(), dnsOldNone) {
		t.Fatalf("another customer: %d %s", w.Code, w.Body.String())
	}
}
