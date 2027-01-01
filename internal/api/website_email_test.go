package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/activitylog"
	"sifruno/internal/hostaccounts"
)

// emailBroker adds the broker's email and DNS operations to the sites fake:
// one mail domain and one zone, err the answer of the next email operation
// when set, setErr that of the setFail'th record write (from 1), calls each
// one asked, without a password.
type emailBroker struct {
	*dnsBroker
	email   hostaccounts.EmailDomain
	err     error
	setErr  error
	setFail int
	sets    int
	asked   []string
	// One mailbox's settings, and what came to change them
	// (website_email_settings_test.go).
	settings hostaccounts.MailboxSettings
	replies  []hostaccounts.ReplyInput
	spam     []hostaccounts.SpamInput
}

func (b *emailBroker) reply(call string) (hostaccounts.EmailDomain, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, call)
	if b.err != nil {
		return hostaccounts.EmailDomain{}, b.err
	}
	return b.email, nil
}

func (b *emailBroker) Email(_ context.Context, id string) (hostaccounts.EmailDomain, error) {
	return b.reply("read " + id)
}
func (b *emailBroker) EnableEmail(_ context.Context, id string, in hostaccounts.EnableEmailInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("enable %s rev=%d allowance=%d actor=%s", id, in.ExpectedRevision, in.AllowanceMB, actor))
}
func (b *emailBroker) SetEmailAllowance(_ context.Context, id string, in hostaccounts.EmailAllowanceInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("allowance %s rev=%d allowance=%d actor=%s", id, in.ExpectedRevision, in.AllowanceMB, actor))
}
func (b *emailBroker) DisableEmail(_ context.Context, id string, in hostaccounts.DisableEmailInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("disable %s rev=%d domain=%s actor=%s", id, in.ExpectedRevision, in.Domain, actor))
}
func (b *emailBroker) CreateMailbox(_ context.Context, id string, in hostaccounts.CreateMailboxInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("create %s rev=%d name=%s quota=%d password=%d actor=%s", id, in.ExpectedRevision, in.Name, in.QuotaMB, len(in.Password), actor))
}
func (b *emailBroker) SetMailboxPassword(_ context.Context, id string, in hostaccounts.MailboxPasswordInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("password %s rev=%d name=%s password=%d actor=%s", id, in.ExpectedRevision, in.Name, len(in.Password), actor))
}
func (b *emailBroker) SetMailboxQuota(_ context.Context, id string, in hostaccounts.MailboxQuotaInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("quota %s rev=%d name=%s quota=%d actor=%s", id, in.ExpectedRevision, in.Name, in.QuotaMB, actor))
}
func (b *emailBroker) DeleteMailbox(_ context.Context, id string, in hostaccounts.DeleteMailboxInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("delete %s rev=%d version=%s name=%s actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.Name, actor))
}
func (b *emailBroker) SetForwarder(_ context.Context, id string, in hostaccounts.ForwarderInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("forwarder-set %s rev=%d version=%s name=%s new=%v to=%s actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.Name, in.New, in.To, actor))
}
func (b *emailBroker) DeleteForwarder(_ context.Context, id string, in hostaccounts.DeleteForwarderInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("forwarder-delete %s rev=%d version=%s name=%s actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.Name, actor))
}
func (b *emailBroker) SetCatchAll(_ context.Context, id string, in hostaccounts.CatchAllInput, actor string) (hostaccounts.EmailDomain, error) {
	return b.reply(fmt.Sprintf("catch-all %s rev=%d version=%s name=%q actor=%s", id, in.ExpectedRevision, in.ExpectedVersion, in.Name, actor))
}

// SetDNSRecords changes the fake zone as the broker would, so that the next
// write must name the next serial.
func (b *emailBroker) SetDNSRecords(ctx context.Context, id string, in hostaccounts.DNSRecordsInput, actor string) (hostaccounts.DNSZone, error) {
	if _, err := b.dnsBroker.SetDNSRecords(ctx, id, in, actor); err != nil {
		return hostaccounts.DNSZone{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sets++
	if b.sets == b.setFail {
		return hostaccounts.DNSZone{}, b.setErr
	}
	if in.ExpectedSerial != b.zone.Serial {
		return hostaccounts.DNSZone{}, hostaccounts.ErrConflict
	}
	b.zone.Serial++
	sets := slices.DeleteFunc(slices.Clone(b.zone.RecordSets), func(s hostaccounts.DNSRecordSet) bool { return s.Name == in.Name && s.Type == in.Type })
	b.zone.RecordSets = append(sets, hostaccounts.DNSRecordSet{Name: in.Name, Type: in.Type, TTL: in.TTL, Values: in.Values})
	return b.zone, nil
}

const (
	testDKIM  = "v=DKIM1; k=ed25519; h=sha256; p=abc"
	testSPF   = "v=spf1 mx -all"
	testDMARC = "v=DMARC1; p=quarantine"
)

func emailRecords() []hostaccounts.DNSRecordSet {
	one := func(name, typ, value string) hostaccounts.DNSRecordSet {
		return hostaccounts.DNSRecordSet{Name: name, Type: typ, TTL: 3600, Values: []string{value}}
	}
	return []hostaccounts.DNSRecordSet{one("@", "MX", "10 mail.host.test"), one("@", "TXT", testSPF), one("sel._domainkey", "TXT", testDKIM), one("_dmarc", "TXT", testDMARC)}
}

func emailFixture(t *testing.T) (siteFixture, *emailBroker, Website) {
	t.Helper()
	return emailFixtureWith(t, nil)
}

// emailFixtureWith is emailFixture with a record of changes.
func emailFixtureWith(t *testing.T, activity *activitylog.Store) (siteFixture, *emailBroker, Website) {
	t.Helper()
	return emailFixtureOptions(t, activity, nil)
}

// emailFixtureOptions is emailFixtureWith with the panel's options changed by
// edit, when it is set.
func emailFixtureOptions(t *testing.T, activity *activitylog.Store, edit func(*Options)) (siteFixture, *emailBroker, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	b := &emailBroker{
		dnsBroker: &dnsBroker{sitesBroker: broker, zone: hostaccounts.DNSZone{Available: true, Domain: "example.com", Hosted: true, Serial: 7, RecordSets: []hostaccounts.DNSRecordSet{}, Recent: []hostaccounts.DNSEvent{}}},
		email: hostaccounts.EmailDomain{Available: true, Domain: "example.com", Hosted: true, MailHost: "mail.host.test", AllowanceMB: 2048,
			Mailboxes: []hostaccounts.Mailbox{{Name: "info", QuotaMB: 1024, UsedBytes: 5}}, Records: emailRecords(), Recent: []hostaccounts.EmailEvent{}},
	}
	o := Options{Operator: f.manager, Accounts: b, Wizard: runner, ServerAddress: "203.0.113.10", Activity: activity, AllowedOrigins: []string{"http://127.0.0.1:8080"}}
	if edit != nil {
		edit(&o)
	}
	f.handler = New(o)
	return f, b, site
}

func readEmail(t *testing.T, w *httptest.ResponseRecorder) WebsiteEmail {
	t.Helper()
	var got WebsiteEmail
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return got
}

func states(records []WebsiteEmailRecord) string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.State
	}
	return strings.Join(out, ",")
}

func TestWebsiteEmailReadComparesTheZone(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, _ := websiteSignIn(t, f)
	read := func() WebsiteEmail {
		return readEmail(t, websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, ""))
	}
	b.zone.RecordSets = []hostaccounts.DNSRecordSet{
		{Name: "@", Type: "MX", TTL: 300, Values: []string{"5 MAIL.host.test"}},
		{Name: "@", Type: "TXT", TTL: 300, Values: []string{"site-verification=1", "v=spf1 include:_spf.example.net ~all"}},
		{Name: "sel._domainkey", Type: "TXT", TTL: 300, Values: []string{"v=DKIM1; p=old"}},
	}
	b.email.Forwarders, b.email.CatchAll = []hostaccounts.Forwarder{{Name: "sales", To: []string{"anna@example.net", "bob@b.test"}, Lost: []string{"bob@b.test"}}}, "info@example.com"
	b.email.Missing, b.email.Version = []hostaccounts.MissingAddress{{Address: "shop@example.com"}}, "v1"
	b.email.MissingMore = 12
	got := read()
	if len(got.Forwarders) != 1 || got.Forwarders[0].Name != "sales" || !slices.Equal(got.Forwarders[0].To, []string{"anna@example.net", "bob@b.test"}) ||
		!slices.Equal(got.Forwarders[0].Lost, []string{"bob@b.test"}) || len(got.Missing) != 1 || got.Missing[0].Address != "shop@example.com" || got.MissingMore != 12 || got.Version != "v1" || got.CatchAll != "info@example.com" || got.ForwardersOff {
		t.Fatalf("%+v", got)
	}
	if !got.Available || !got.Hosted || !got.Live || got.Revision != site.Revision || got.DNS != (WebsiteEmailDNS{State: "hosted", Serial: 7}) || states(got.Records) != "ok,different,different,missing" {
		t.Fatalf("%+v", got)
	}
	spf := got.Records[1]
	if !slices.Equal(spf.Current, []string{"v=spf1 include:_spf.example.net ~all"}) || !slices.Equal(spf.After, []string{"v=spf1 include:_spf.example.net mx ~all"}) {
		t.Fatalf("%+v", spf)
	}
	// This server hosts no zone for the domain, and a DNS read that fails:
	// the page still answers, with nothing to compare.
	b.zone = hostaccounts.DNSZone{Available: true, Domain: "example.com"}
	if got = read(); got.DNS.State != "elsewhere" || states(got.Records) != "unknown,unknown,unknown,unknown" || got.Records[0].After != nil {
		t.Fatalf("%+v", got)
	}
	b.dnsBroker.err = hostaccounts.ErrUnavailable
	if got = read(); got.DNS.State != "unread" || states(got.Records) != "unknown,unknown,unknown,unknown" || len(got.Mailboxes) != 1 {
		t.Fatalf("%+v", got)
	}
	// No mail server: said, not an error.
	b.dnsBroker.err, b.err = nil, hostaccounts.ErrEmailOff
	if got = read(); got.Available || got.Hosted || got.Domain != "example.com" || got.Mailboxes == nil || got.Forwarders == nil || got.Records == nil || got.Recent == nil {
		t.Fatalf("%+v", got)
	}
	b.err = hostaccounts.ErrUnavailable
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, ""); w.Code != 503 || !strings.Contains(w.Body.String(), "The mail server did not answer") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// The Email page links to webmail only where it runs, the website's email is
// hosted here, and no website on this server has the mail host's name.
func TestWebsiteEmailWebmailURL(t *testing.T) {
	webmail := func(on bool, host string, panel ...string) func(*Options) {
		return func(o *Options) { o.Webmail, o.MailHost, o.PanelHosts = on, host, panel }
	}
	cases := []struct {
		name  string
		edit  func(*Options)
		setup func(*emailBroker)
		want  string
	}{
		{"webmail is not installed", webmail(false, "mail.host.test"), nil, ""},
		{"no mail host", webmail(true, ""), nil, ""},
		{"runs at the mail host", webmail(true, "Mail.Host.Test"), nil, "https://mail.host.test/"},
		{"Stalwart has another name", webmail(true, "mail2.host.test"), nil, ""},
		{"email is not hosted here", webmail(true, "mail.host.test"), func(b *emailBroker) { b.email.Hosted = false }, ""},
		{"a website has the name", webmail(true, "mail.host.test"), func(b *emailBroker) {
			b.accounts = append(b.accounts, hostaccounts.Account{ID: strings.Repeat("c", 32), Domain: "mail.host.test", State: "active"})
		}, ""},
		{"an alias has the name with www.", webmail(true, "mail.host.test"), func(b *emailBroker) {
			b.accounts[0].SiteDomains = &hostaccounts.SiteDomainsSummary{Aliases: []string{"www.mail.host.test"}}
		}, ""},
		{"the panel has the name", webmail(true, "mail.host.test", "mail.host.test"), nil, ""},
	}
	for _, c := range cases {
		f, b, site := emailFixtureOptions(t, nil, c.edit)
		if c.setup != nil {
			c.setup(b)
		}
		cookie, _ := websiteSignIn(t, f)
		w := websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, "")
		got := readEmail(t, w)
		if got.WebmailURL != c.want || (c.want == "") == strings.Contains(w.Body.String(), `"webmail_url"`) {
			t.Errorf("%s: webmail_url %q, want %q", c.name, got.WebmailURL, c.want)
		}
	}
}

type listFails struct{ hostaccounts.Service }

func (listFails) List(context.Context) ([]hostaccounts.Account, error) {
	return nil, hostaccounts.ErrUnavailable
}

// While the panel cannot tell whose the name is, it shows no link.
func TestWebsiteEmailWebmailURLWithoutTheList(t *testing.T) {
	o := Options{Webmail: true, MailHost: "mail.host.test", Accounts: listFails{}}
	if got := webmailURL(context.Background(), o, hostaccounts.EmailDomain{Hosted: true, MailHost: "mail.host.test"}); got != "" {
		t.Fatal(got)
	}
}

func TestEmailDNSPlan(t *testing.T) {
	for there, want := range map[string]string{
		"v=spf1 mx -all":                          "",
		"V=SPF1 +MX include:a.test ~all":          "",
		"v=spf1 -all":                             "v=spf1 mx -all",
		"v=spf1 include:a.test ?all":              "v=spf1 include:a.test mx ?all",
		"v=spf1 -mx ip4:192.0.2.1 ~all":           "v=spf1 ip4:192.0.2.1 mx ~all",
		"v=spf1 include:a.test redirect=b.test":   "v=spf1 include:a.test mx redirect=b.test",
		"v=spf1 include:a.test":                   "v=spf1 include:a.test mx",
		"v=spf1 a ip4:192.0.2.1 exp=why.%{d} all": "v=spf1 a ip4:192.0.2.1 mx exp=why.%{d} all",
		// No receiver reads a mechanism after all.
		"v=spf1 -all mx": "v=spf1 mx -all",
	} {
		merged, same := spfMerge(there, testSPF)
		if want == "" && (!same || merged != there) || want != "" && (same || merged != want) {
			t.Errorf("%q: %q %v, want %q", there, merged, same, want)
		}
	}
	set := func(name, typ string, values ...string) hostaccounts.DNSRecordSet {
		return hostaccounts.DNSRecordSet{Name: name, Type: typ, TTL: 60, Values: values}
	}
	// The other values at the domain are written back beside the new SPF.
	_, kept := emailDNSPlan(emailRecords(), []hostaccounts.DNSRecordSet{set("@", "TXT", "site-verification=1", "v=spf1 -all")})
	if i := slices.IndexFunc(kept, func(s emailDNSSet) bool { return s.name == "@" && s.typ == "TXT" }); i < 0 || !slices.Equal(kept[i].values, []string{"site-verification=1", "v=spf1 mx -all"}) {
		t.Fatalf("%+v", kept)
	}
	// An empty zone: everything is written, MX last.
	records, write := emailDNSPlan(emailRecords(), nil)
	if states(records) != "missing,missing,missing,missing" || len(write) != 4 || write[3].typ != "MX" || write[0].ttl != emailDefaultTTL {
		t.Fatalf("%+v %+v", records, write)
	}
	// A CNAME, two SPF records and another DMARC policy are left alone.
	records, write = emailDNSPlan(emailRecords(), []hostaccounts.DNSRecordSet{
		set("@", "MX", "10 a.test", "20 mail.host.test"), set("@", "TXT", "v=spf1 -all", "v=spf1 ~all"),
		set("sel._domainkey", "CNAME", "key.example.net"), set("_dmarc", "TXT", "v=DMARC1; p=none"),
	})
	if states(records) != "different,different,different,ok" || len(write) != 1 || write[0].typ != "MX" || !slices.Equal(write[0].values, []string{"10 mail.host.test"}) || write[0].ttl != 60 ||
		records[1].Blocked != emailBlockedTwoSPF || records[2].Blocked != emailBlockedCNAME {
		t.Fatalf("%+v %+v", records, write)
	}
}

// A record that already asks for all the lookups a receiver makes is left as
// it is, and so is a domain whose DMARC policy another service keeps.
func TestEmailDNSPlanLeavesAlone(t *testing.T) {
	for value, want := range map[string]int{
		"v=spf1 -all": 0, "v=spf1 a mx:a.test ptr include:b.test exists:%{i}.c.test ip4:192.0.2.1 ip6:2001:db8::1 -all": 5,
		"v=spf1 a/24 redirect=d.test": 2, "v=spf1 mx ~all include:e.test redirect=d.test": 1, "v=spf1 exp=f.test ?include:g.test": 1,
	} {
		if got := spfLookups(value); got != want {
			t.Errorf("%q: %d lookups, want %d", value, got, want)
		}
	}
	includes := func(n int) string {
		value := "v=spf1"
		for i := range n {
			value += fmt.Sprintf(" include:s%d.test", i)
		}
		return value + " ~all"
	}
	full := hostaccounts.DNSRecordSet{Name: "@", Type: "TXT", TTL: 60, Values: []string{includes(10)}}
	dmarc := hostaccounts.DNSRecordSet{Name: "_dmarc", Type: "CNAME", TTL: 60, Values: []string{"_dmarc.service.test"}}
	records, write := emailDNSPlan(emailRecords(), []hostaccounts.DNSRecordSet{full, dmarc})
	if states(records) != "missing,different,missing,unknown" || records[1].Blocked != emailBlockedFullSPF ||
		records[3].Blocked != emailDMARCElsewhere || !slices.Equal(records[3].Current, dmarc.Values) || len(write) != 2 {
		t.Fatalf("%+v %+v", records, write)
	}
	full.Values = []string{includes(9)}
	if records, _ = emailDNSPlan(emailRecords(), []hostaccounts.DNSRecordSet{full}); records[1].Blocked != "" {
		t.Fatalf("%+v", records)
	}
}

func TestWebsiteEmailDNSWritesOneSetAtATime(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path, body := sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision)
	if w := websiteRequest(f.handler, "POST", path, fmt.Sprintf(`{"expected_revision":%d,"expected_serial":6}`, site.Revision), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), dnsStale) {
		t.Fatalf("stale: %d %s", w.Code, w.Body.String())
	}
	if len(b.calls) != 1 {
		t.Fatalf("a stale page wrote: %q", b.calls)
	}
	b.calls = nil
	got := readEmail(t, websiteRequest(f.handler, "POST", path, body, cookie, csrf))
	if states(got.Records) != "ok,ok,ok,ok" || got.DNS.Serial != 11 || len(got.Written) != 4 {
		t.Fatalf("%+v", got)
	}
	want := []string{
		"read " + site.AccountID,
		fmt.Sprintf("set %s rev=%d serial=7 @ TXT ttl=3600 v=spf1 mx -all actor=local-operator", site.AccountID, site.Revision),
		fmt.Sprintf("set %s rev=%d serial=8 sel._domainkey TXT ttl=3600 %s actor=local-operator", site.AccountID, site.Revision, testDKIM),
		fmt.Sprintf("set %s rev=%d serial=9 _dmarc TXT ttl=3600 %s actor=local-operator", site.AccountID, site.Revision, testDMARC),
		fmt.Sprintf("set %s rev=%d serial=10 @ MX ttl=3600 10 mail.host.test actor=local-operator", site.AccountID, site.Revision),
	}
	if !slices.Equal(b.calls, want) {
		t.Fatalf("%q", b.calls)
	}
}

// A write that fails midway says what was written, what stopped and why, and
// what was not tried.
func TestWebsiteEmailDNSSaysWhatWasWritten(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.setFail, b.setErr = 2, hostaccounts.ErrUnavailable
	w := websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf)
	for _, say := range []string{"Written: TXT of example.com.", "Stopped at TXT of sel._domainkey.example.com: the DNS server did not confirm it", "Not tried: TXT of _dmarc.example.com, MX of example.com."} {
		if w.Code != 503 || !strings.Contains(w.Body.String(), say) {
			t.Fatalf("%d %s, want %q", w.Code, w.Body.String(), say)
		}
	}
	b.sets, b.setFail, b.setErr, b.zone.RecordSets, b.zone.Serial = 0, 1, hostaccounts.ErrDNSNameKept, nil, 7
	w = websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "No email record was written. Stopped at TXT of example.com: your host keeps that name.") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	// A zone elsewhere, or not read, is not written.
	b.calls, b.zone = nil, hostaccounts.DNSZone{Available: true, Domain: "example.com"}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "does not host this website's DNS zone") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	b.dnsBroker.err = hostaccounts.ErrUnavailable
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf); w.Code != 503 || !strings.Contains(w.Body.String(), emailDNSUnread[:30]) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if len(b.calls) != 2 {
		t.Fatalf("%q", b.calls)
	}
}

func TestWebsiteEmailForACustomer(t *testing.T) {
	f, b, site := emailFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	b.email.Recent = []hostaccounts.EmailEvent{
		{Sequence: 1, Action: "enabled", Actor: "local-operator"}, {Sequence: 2, Action: "mailbox_created", Actor: "customer:alice"}, {Sequence: 3, Action: "mailbox_deleted", Actor: "customer:bob"},
	}
	got := readEmail(t, websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, ""))
	if got.Recent[0].Actor != "host" || got.Recent[1].Actor != "you" || got.Recent[2].Actor != "customer" || b.email.Recent[2].Actor != "customer:bob" {
		t.Fatalf("%+v", got.Recent)
	}
	for _, action := range []string{"enable", "allowance", "disable"} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), `{"expected_revision":1}`, cookie, csrf); w.Code != 403 {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("a", 32)+"/email", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("another website: %d %s", w.Code, w.Body.String())
	}
	// Its forwarders and catch-all are the customer's to change.
	b.asked = nil
	for action, body := range map[string]string{"forwarders": `"name":"sales","to":["anna@example.net"]`, "forwarders/change": `"name":"sales","to":["anna@example.net"]`, "forwarders/delete": `"name":"sales"`, "catch-all": `"name":"info"`} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), fmt.Sprintf(`{"expected_revision":%d,%s}`, site.Revision, body), cookie, csrf); w.Code != 200 || !strings.HasSuffix(b.asked[len(b.asked)-1], "actor=customer:alice") {
			t.Fatalf("%s: %d %s %q", action, w.Code, w.Body.String(), b.asked)
		}
		if w := websiteRequest(f.handler, "POST", "/api/v1/websites/sites/"+strings.Repeat("a", 32)+"/email/"+action, `{"expected_revision":1,`+body+`}`, cookie, csrf); w.Code != 404 || len(b.asked) > 4 {
			t.Fatalf("%s of another website: %d %s", action, w.Code, w.Body.String())
		}
	}
	// The customer's DNS write goes to the broker as a customer's.
	b.calls = nil
	readEmail(t, websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, site.Revision), cookie, csrf))
	if len(b.calls) != 5 || !strings.Contains(b.calls[1], "customer=true") || !strings.Contains(b.calls[1], "addr=203.0.113.10 actor=customer:alice") {
		t.Fatalf("%q", b.calls)
	}
	// A customer whose website has no email sees it as off even when the
	// mail server does not answer.
	b.email = hostaccounts.EmailDomain{Available: true, Domain: "example.com", Unanswered: true}
	if got := readEmail(t, websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, "")); got.Hosted {
		t.Fatalf("%+v", got)
	}
	if w := websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, adminCookie, ""); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteEmailChangesGoToTheBroker(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	rev := site.Revision
	for action, body := range map[string]string{
		"enable":             fmt.Sprintf(`{"expected_revision":%d,"allowance_mb":2048}`, rev),
		"allowance":          fmt.Sprintf(`{"expected_revision":%d,"allowance_mb":4096}`, rev),
		"disable":            fmt.Sprintf(`{"expected_revision":%d,"domain":"example.com"}`, rev),
		"mailboxes":          fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":"correct horse","quota_mb":512}`, rev),
		"mailboxes/password": fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":"battery staple"}`, rev),
		"mailboxes/quota":    fmt.Sprintf(`{"expected_revision":%d,"name":"info","quota_mb":1024}`, rev),
		"mailboxes/delete":   fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"info"}`, rev),
		"forwarders":         fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":["info@example.com","anna@example.net"]}`, rev),
		"forwarders/change":  fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"sales","to":[ "info@example.com" ]}`, rev),
		"forwarders/delete":  fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"sales"}`, rev),
		"catch-all":          fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":""}`, rev),
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
	}
	slices.Sort(b.asked)
	id := site.AccountID
	want := []string{
		fmt.Sprintf("allowance %s rev=%d allowance=4096 actor=local-operator", id, rev),
		fmt.Sprintf("catch-all %s rev=%d version=v1 name=\"\" actor=local-operator", id, rev),
		fmt.Sprintf("create %s rev=%d name=info quota=512 password=13 actor=local-operator", id, rev),
		fmt.Sprintf("delete %s rev=%d version=v1 name=info actor=local-operator", id, rev),
		fmt.Sprintf("disable %s rev=%d domain=example.com actor=local-operator", id, rev),
		fmt.Sprintf("enable %s rev=%d allowance=2048 actor=local-operator", id, rev),
		fmt.Sprintf("forwarder-delete %s rev=%d version=v1 name=sales actor=local-operator", id, rev),
		fmt.Sprintf("forwarder-set %s rev=%d version= name=sales new=true to=[info@example.com anna@example.net] actor=local-operator", id, rev),
		fmt.Sprintf("forwarder-set %s rev=%d version=v1 name=sales new=false to=[info@example.com] actor=local-operator", id, rev),
		fmt.Sprintf("password %s rev=%d name=info password=14 actor=local-operator", id, rev),
		fmt.Sprintf("quota %s rev=%d name=info quota=1024 actor=local-operator", id, rev),
	}
	if !slices.Equal(b.asked, want) {
		t.Fatalf("%q", b.asked)
	}
	// Nothing reaches the broker: a domain not typed, a stale page, a token,
	// another field, a number too large, addresses that are no list of texts.
	b.asked = nil
	for name, c := range map[string]struct {
		action, body string
		code         int
	}{
		"domain":   {"disable", fmt.Sprintf(`{"expected_revision":%d,"domain":"example.org"}`, rev), 422},
		"stale":    {"mailboxes/delete", fmt.Sprintf(`{"expected_revision":%d,"name":"info"}`, rev+1), 409},
		"field":    {"mailboxes/delete", fmt.Sprintf(`{"expected_revision":%d,"name":"info","account_id":"x"}`, rev), 422},
		"overflow": {"mailboxes/quota", fmt.Sprintf(`{"expected_revision":%d,"name":"info","quota_mb":4294967296}`, rev), 422},
		"one text": {"forwarders", fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":"anna@example.net"}`, rev), 422},
		"mixed":    {"forwarders", fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":["anna@example.net",null]}`, rev), 422},
		"nested":   {"forwarders/change", fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":[["anna@example.net"]]}`, rev), 422},
		"no text":  {"mailboxes/delete", fmt.Sprintf(`{"expected_revision":%d,"expected_version":7,"name":"info"}`, rev), 422},
		"version":  {"forwarders", fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"sales","to":["anna@example.net"]}`, rev), 422},
		"a new":    {"forwarders/change", fmt.Sprintf(`{"expected_revision":%d,"name":"sales","new":true,"to":["anna@example.net"]}`, rev), 422},
	} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+c.action), c.body, cookie, csrf); w.Code != c.code {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080"+sitePath(site, "email"), nil)
	r.Header.Set("Authorization", "Bearer anything")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 || len(b.asked) != 0 {
		t.Fatalf("token: %d %s %q", w.Code, w.Body.String(), b.asked)
	}
}

// A suspended website's email is read only, but the admin can turn it off,
// so that the website can be deleted, and can stop what goes on: a forwarder
// and the catch-all.
func TestWebsiteEmailOfASuspendedWebsite(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	b.sitesBroker.mu.Lock()
	b.sitesBroker.accounts[0].State = "suspended"
	rev := b.sitesBroker.accounts[0].Revision
	b.sitesBroker.mu.Unlock()
	if got := readEmail(t, websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, cookie, "")); got.Live {
		t.Fatalf("%+v", got)
	}
	for _, action := range []string{"enable", "allowance", "mailboxes", "mailboxes/password", "mailboxes/quota", "mailboxes/delete", "forwarders", "forwarders/change"} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), fmt.Sprintf(`{"expected_revision":%d}`, rev), cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "suspended") {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body.String())
		}
	}
	remove, off, choose := fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"sales"}`, rev), fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":""}`, rev), fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"info"}`, rev)
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/catch-all"), choose, cookie, csrf); w.Code != 409 || !strings.Contains(w.Body.String(), "suspended") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	customer, customerCSRF := customerSession(t, f, cookie, csrf, "alice", loopback(f), site.AccountID)
	b.asked = nil
	for action, body := range map[string]string{"forwarders/delete": remove, "catch-all": off} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), body, customer, customerCSRF); w.Code != 409 || !strings.Contains(w.Body.String(), "suspended") || len(b.asked) != 0 {
			t.Fatalf("a customer's %s: %d %s %q", action, w.Code, w.Body.String(), b.asked)
		}
	}
	for action, body := range map[string]string{"forwarders/delete": remove, "catch-all": off} {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), body, cookie, csrf); w.Code != 200 {
			t.Fatalf("the admin's %s: %d %s", action, w.Code, w.Body.String())
		}
	}
	if len(b.asked) != 2 {
		t.Fatalf("%q", b.asked)
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/dns"), fmt.Sprintf(`{"expected_revision":%d,"expected_serial":7}`, rev), cookie, csrf); w.Code != 409 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/disable"), fmt.Sprintf(`{"expected_revision":%d,"domain":"example.com"}`, rev), cookie, csrf); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestWebsiteEmailRefusalsSayWhatToDo(t *testing.T) {
	f, b, site := emailFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	create := fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":"correct horse","quota_mb":512}`, site.Revision)
	seen := map[string]bool{}
	refused := func(err error, address string) error {
		return &hostaccounts.ForwardAddressError{Err: err, Address: address}
	}
	for _, c := range []struct {
		action string
		err    error
		code   int
		says   string
	}{
		{"mailboxes", hostaccounts.ErrEmailOff, 409, emailOff},
		{"mailboxes", hostaccounts.ErrEmailNotHosted, 409, emailNotHosted},
		{"enable", hostaccounts.ErrEmailDomainTaken, 409, emailDomainTaken},
		{"mailboxes", hostaccounts.ErrMailboxTaken, 409, emailMailboxTaken},
		{"mailboxes", hostaccounts.ErrWebmailData, 503, emailWebmailData},
		{"mailboxes/delete", hostaccounts.ErrMailboxNotFound, 409, emailNoMailbox},
		{"mailboxes", hostaccounts.ErrMailboxLimit, 409, emailMailboxLimit},
		{"mailboxes", hostaccounts.ErrEmailAllowance, 409, emailOverNew},
		{"mailboxes/quota", hostaccounts.ErrEmailAllowance, 409, emailOverSize},
		{"allowance", hostaccounts.ErrEmailAllowance, 409, emailOverAllowance},
		{"mailboxes", hostaccounts.ErrMailboxPasswordWeak, 422, emailWeakPassword},
		{"mailboxes", hostaccounts.ErrInvalid, 422, emailBadMailbox},
		{"forwarders", hostaccounts.ErrForwarderTaken, 409, emailNameForwards},
		{"forwarders/delete", hostaccounts.ErrForwarderNotFound, 409, emailNoForwarder},
		{"forwarders", hostaccounts.ErrForwarderLimit, 409, emailForwarderMax},
		{"forwarders", hostaccounts.ErrForwarderNamed, 409, emailForwarderIn},
		{"forwarders", hostaccounts.ErrForwardTo, 422, "A forwarder on this server leads to a mailbox here or to an address outside. One of the addresses is no mailbox here, so nothing was saved. Check its spelling, or enter another address."},
		{"forwarders", refused(hostaccounts.ErrForwardTo, "bob@b.test"), 422, "A forwarder on this server leads to a mailbox here or to an address outside. bob@b.test is no mailbox here, so nothing was saved. Check its spelling, or enter another address."},
		{"forwarders/change", refused(hostaccounts.ErrForwardToForwarder, "team@example.com"), 422, "team@example.com is a forwarder itself, and one forwarder cannot lead to another, so nothing was saved. Enter the addresses that it goes to."},
		{"forwarders", refused(hostaccounts.ErrForwardRefused, "anna@mail.con"), 422, "The mail server does not take anna@mail.con, so nothing was saved. Look for a typing error, first of all after the last dot, such as .con for .com."},
		{"forwarders", hostaccounts.ErrForwardRefused, 422, "The mail server does not take one of the addresses, so nothing was saved. Look for a typing error, first of all after the last dot, such as .con for .com."},
		{"forwarders/change", hostaccounts.ErrEmailStale, 409, emailChanged},
		{"forwarders/change", hostaccounts.ErrInvalid, 422, emailBadForwarder},
		{"forwarders", hostaccounts.ErrForwardersOff, 409, emailForwardersOff},
		{"mailboxes", hostaccounts.ErrConflict, 409, emailStale},
		{"mailboxes", hostaccounts.ErrNotFound, 409, emailGone},
		{"mailboxes", hostaccounts.ErrRecovery, 503, websiteRecovery},
		{"mailboxes", hostaccounts.ErrUnavailable, 503, emailNotConfirmed},
	} {
		b.err = c.err
		body := create
		switch c.action {
		case "enable", "allowance":
			body = fmt.Sprintf(`{"expected_revision":%d,"allowance_mb":2048}`, site.Revision)
		case "forwarders":
			body = fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":["anna@example.net"]}`, site.Revision)
		case "forwarders/change":
			body = fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"sales","to":["anna@example.net"]}`, site.Revision)
		case "mailboxes/delete", "forwarders/delete":
			body = fmt.Sprintf(`{"expected_revision":%d,"expected_version":"v1","name":"info"}`, site.Revision)
		case "mailboxes/quota":
			body = fmt.Sprintf(`{"expected_revision":%d,"name":"info","quota_mb":512}`, site.Revision)
		}
		w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+c.action), body, cookie, csrf)
		var problem struct {
			Detail string `json:"detail"`
		}
		if w.Code != c.code || json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Detail != c.says {
			t.Errorf("%s %v: %d %s", c.action, c.err, w.Code, w.Body.String())
		}
		if seen[c.says] {
			t.Errorf("%v: the sentence is another refusal's too", c.err)
		}
		seen[c.says] = true
	}
}

// Which websites' forwarders lead to an address is for the admin's own
// session: a customer learns that there is one to a mailbox, and nothing about
// the missing addresses.
func TestWebsiteEmailNamesOtherWebsitesToTheAdminOnly(t *testing.T) {
	f, b, site := emailFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	by := &hostaccounts.NamedBy{Domains: []string{"neighbour.test", "other.test"}, More: 3}
	b.email.Mailboxes = []hostaccounts.Mailbox{{Name: "info", QuotaMB: 1024, NamedBy: by}, {Name: "own", QuotaMB: 50}}
	b.email.Missing = []hostaccounts.MissingAddress{{Address: "shop@example.com", NamedBy: by}}
	b.email.MissingMore = 4
	body := fmt.Sprintf(`{"expected_revision":%d,"name":"own"}`, site.Revision)
	for _, who := range []string{"admin", "customer"} {
		as, token := adminCookie, adminCSRF
		if who == "customer" {
			as, token = cookie, csrf
		}
		read, changed := websiteRequest(f.handler, "GET", sitePath(site, "email"), nil, as, ""), websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/delete"), body, as, token)
		for _, w := range []*httptest.ResponseRecorder{read, changed} {
			got := readEmail(t, w)
			if got.Mailboxes[0].NamedBy == nil || got.Mailboxes[1].NamedBy != nil || len(got.Missing) != 1 || got.MissingMore != 4 {
				t.Fatalf("%s: %+v", who, got)
			}
			if named := strings.Contains(w.Body.String(), "neighbour.test"); named != (who == "admin") {
				t.Fatalf("%s: %s", who, w.Body.String())
			}
			if who == "customer" && (got.Mailboxes[0].NamedBy.More != 0 || got.Missing[0].NamedBy != nil) {
				t.Fatalf("%+v", got)
			}
		}
	}
	if b.email.Mailboxes[0].NamedBy != by || b.email.Missing[0].NamedBy != by {
		t.Fatal("the broker's answer was changed")
	}
	body = fmt.Sprintf(`{"expected_revision":%d,"name":"sales","to":["anna@example.net"]}`, site.Revision)
	const why = " mail on to this address, and one forwarder cannot lead to another, so nothing was made. Make a mailbox with this name, or choose another name."
	for _, c := range []struct {
		by    *hostaccounts.NamedBy
		admin string
	}{
		{&hostaccounts.NamedBy{Domains: []string{"neighbour.test"}}, "A forwarder of neighbour.test already passes" + why},
		{&hostaccounts.NamedBy{Domains: []string{"a.test", "neighbour.test"}}, "Forwarders of a.test and neighbour.test already pass" + why},
		{by, "Forwarders of neighbour.test, other.test and 3 more websites already pass" + why},
		{nil, emailForwarderIn},
	} {
		b.err = &hostaccounts.ForwarderNamedError{By: c.by}
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/forwarders"), body, adminCookie, adminCSRF); w.Code != 409 || problemDetail(t, w) != c.admin {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/forwarders"), body, cookie, csrf); w.Code != 409 || problemDetail(t, w) != emailForwarderIn || strings.Contains(w.Body.String(), "neighbour") {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}

func TestWebsiteEmailLimitsACustomersChanges(t *testing.T) {
	f, _, site := emailFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	dnsChangeNow = func() time.Time { return now }
	t.Cleanup(func() { dnsChangeNow = time.Now })
	body := fmt.Sprintf(`{"expected_revision":%d,"name":"info"}`, site.Revision)
	for i := range dnsChangeCount {
		if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/delete"), body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/delete"), body, cookie, csrf)
	if w.Code != 429 || w.Header().Get("Retry-After") != "600" || !strings.Contains(w.Body.String(), emailTooMany) {
		t.Fatalf("%d %s %v", w.Code, w.Body.String(), w.Header())
	}
	if w := websiteRequest(f.handler, "POST", sitePath(site, "email/mailboxes/delete"), body, adminCookie, adminCSRF); w.Code != 200 {
		t.Fatalf("an admin is not counted: %d %s", w.Code, w.Body.String())
	}
}

// A mailbox's password is in no answer, error, log line or activity entry,
// whether the change works, the broker refuses it, or the body is wrong.
func TestWebsiteEmailKeepsPasswordsOut(t *testing.T) {
	dir := filepath.Join(realTempDir(t), "activity")
	store := openActivity(t, dir)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old); log.SetOutput(os.Stderr) })
	f, b, site := emailFixtureWith(t, store)
	cookie, csrf := websiteSignIn(t, f)
	const secret = "Sup3r-Secret-Passw0rd!"
	var answers strings.Builder
	post := func(action, body string) int {
		w := websiteRequest(f.handler, "POST", sitePath(site, "email/"+action), body, cookie, csrf)
		answers.WriteString(w.Body.String())
		for _, values := range w.Header() {
			answers.WriteString(strings.Join(values, " "))
		}
		return w.Code
	}
	good := fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":%q,"quota_mb":512}`, site.Revision, secret)
	if code := post("mailboxes", good); code != http.StatusOK {
		t.Fatal(code, answers.String())
	}
	post("mailboxes/password", fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":%q}`, site.Revision, secret))
	for _, refusal := range []error{hostaccounts.ErrMailboxPasswordWeak, hostaccounts.ErrInvalid, hostaccounts.ErrUnavailable, hostaccounts.ErrMailboxTaken} {
		b.err = refusal
		post("mailboxes", good)
	}
	for _, body := range []string{
		fmt.Sprintf(`{"expected_revision":99999999999999999999,"name":"info","password":%q,"quota_mb":512}`, secret),
		fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":%q,"quota_mb":"512"}`, site.Revision, secret),
		fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":%q,"quota_mb":99999999999}`, site.Revision, secret),
		fmt.Sprintf(`{"expected_revision":%d,"name":"info","Password":%q}`, site.Revision, secret),
		fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":[%q]}`, site.Revision, secret),
		fmt.Sprintf(`{"expected_revision":%d,"name":"info","password":%q`, site.Revision, secret),
		fmt.Sprintf(`{"expected_revision":%d,"password":%q,"password":%q}`, site.Revision, secret, secret),
		fmt.Sprintf(`{"password":%q,"name":"%s"}`, secret, strings.Repeat("a", 5000)),
	} {
		if code := post("mailboxes", body); code < 400 {
			t.Fatalf("%d for %s", code, body)
		}
	}
	store.Sync()
	entries := ""
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, err := os.ReadFile(path)
			entries += string(data)
			return err
		}
		return err
	})
	if err != nil || !strings.Contains(entries, "create-website-mailbox") {
		t.Fatalf("the activity record was not written: %v %q", err, entries)
	}
	for where, text := range map[string]string{"an answer": answers.String(), "the log": logged.String(), "the activity record": entries, "a broker call": strings.Join(b.asked, "\n")} {
		if strings.Contains(text, "Sup3r") {
			t.Errorf("the password is in %s: %s", where, text)
		}
	}
}
