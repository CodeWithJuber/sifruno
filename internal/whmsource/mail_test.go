package whmsource_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/whmsource"
	"sifruno/internal/whmsource/whmtest"
)

// mailServer is a WHM whose account has two mailboxes and, of each kind that
// does not come along by itself, one.
func mailServer(t *testing.T) (*whmtest.Server, *whmsource.Client) {
	t.Helper()
	whm := whmtest.New()
	t.Cleanup(whm.Close)
	whm.Mail = map[string]string{
		"list_pops_with_disk":    `[{"email":"info@shop.example.test","_diskquota":0,"_diskused":"4096","suspended_login":0},{"email":"sales@shop.example.test","_diskquota":0,"_diskused":0,"suspended_login":1}]`,
		"list_forwarders":        `[{"dest":"team@shop.example.test","forward":"person@a.example"}]`,
		"list_default_address":   `[{"domain":"shop.example.test","defaultaddress":"info@shop.example.test"}]`,
		"list_domain_forwarders": `[{"dest":"shop.example.test","forward":"other.example.test"}]`,
		"list_auto_responders":   `[{"email":"info@shop.example.test","subject":"Away"}]`,
		"list_lists":             `[{"list":"news@shop.example.test"}]`,
	}
	return whm, client(t, whm, whmsource.Login{Token: whm.Token})
}

// The same parsers read WHM's answers as those over SSH. Each function gets
// the parameters its reference names.
func TestMailAnswersParseAsOverSSH(t *testing.T) {
	ctx := context.Background()
	whm, c := mailServer(t)
	a, err := c.MailAnswers(ctx, whmtest.Domain, true)
	if err != nil {
		t.Fatal(err)
	}
	if user, home, err := cpsource.ParseOwnerOf(a.Site, whmtest.Domain); err != nil || user != whmtest.User || home != "/home/"+whmtest.User {
		t.Error(user, home, err)
	}
	if boxes, _, err := cpsource.ParseMailboxes(a.Mailboxes); err != nil || len(boxes) != 2 || boxes[0].Name != "info" || boxes[0].UsedBytes != 4096 || !boxes[1].Suspended {
		t.Error(boxes, err)
	}
	if f, err := cpsource.ParseForwarders(a.Forwarders, whmtest.Domain); err != nil || len(f) != 1 || f[0].Name != "team" || !slices.Equal(f[0].To, []string{"person@a.example"}) {
		t.Error(f, err)
	}
	if f, err := cpsource.ParseDefaultAddress(a.DefaultAddress, whmtest.Domain); err != nil || !slices.Equal(f.To, []string{"info@shop.example.test"}) {
		t.Error(f, err)
	}
	if to, err := cpsource.ParseDomainForwarder(a.DomainForwarder, whmtest.Domain); err != nil || to != "other.example.test" {
		t.Error(to, err)
	}
	if names, err := cpsource.ParseAutoresponders(a.Autoresponders, whmtest.Domain); err != nil || !slices.Equal(names, []string{"info"}) {
		t.Error(names, err)
	}
	if names, err := cpsource.ParseMailingLists(a.MailingLists, whmtest.Domain); err != nil || !slices.Equal(names, []string{"news"}) {
		t.Error(names, err)
	}
	const of = "domain=" + whmtest.Domain
	if want := []string{"list_pops_with_disk", "list_forwarders " + of, "list_default_address " + of + "&user=" + whmtest.User, "list_domain_forwarders " + of, "list_auto_responders " + of, "list_lists " + of}; !slices.Equal(whm.MailCallList(), want) {
		t.Errorf("%q", whm.MailCallList())
	}
	// It is asked for nothing else, a private key least of all.
	if a.SSL != nil || a.Accounts != nil || a.PHP != nil || a.Databases != nil || a.DatabaseUsers != nil || !slices.Equal(slices.Compact(whm.CallList()), []string{"domainuserdata", "uapi_cpanel"}) {
		t.Errorf("%+v %q", a, whm.CallList())
	}

	// Bringing mailboxes needs no forwarders.
	whm, c = mailServer(t)
	if a, err = c.MailAnswers(ctx, whmtest.Domain, false); err != nil || a.Mailboxes == nil || a.Forwarders != nil || !slices.Equal(whm.MailCallList(), []string{"list_pops_with_disk"}) {
		t.Errorf("%+v %v %q", a, err, whm.MailCallList())
	}
}

// What cannot be read of the forwarders is left out. Without the domain or the
// mailboxes there is no answer, or one the broker refuses with its own words.
func TestMailAnswersThatFail(t *testing.T) {
	ctx := context.Background()
	for _, function := range []string{"list_forwarders", "list_default_address", "list_domain_forwarders", "list_auto_responders", "list_lists"} {
		whm, c := mailServer(t)
		whm.Failing[function] = "No such function"
		a, err := c.MailAnswers(ctx, whmtest.Domain, true)
		if err != nil {
			t.Fatal(function, err)
		}
		raw, _ := json.Marshal(a)
		var keys map[string]json.RawMessage
		if json.Unmarshal(raw, &keys) != nil || len(keys) != 6 || keys[function] != nil {
			t.Errorf("%s: %s", function, raw)
		}
	}
	// A WHM that is gone is not asked for the rest.
	whm, c := mailServer(t)
	whm.Drops = "list_domain_forwarders"
	if a, err := c.MailAnswers(ctx, whmtest.Domain, true); err != nil || a.DefaultAddress == nil || a.DomainForwarder != nil || len(whm.MailCallList()) != 4 {
		t.Errorf("%v %q", err, whm.MailCallList())
	}
	whm, c = mailServer(t)
	whm.Failing["domainuserdata"] = "The domain is not on this server."
	a, err := c.MailAnswers(ctx, whmtest.Domain, true)
	if err != nil || len(whm.MailCallList()) != 0 {
		t.Fatal(err, whm.MailCallList())
	}
	if _, _, err = cpsource.ParseOwnerOf(a.Site, whmtest.Domain); err != cpsource.ErrNoDomain {
		t.Error(err)
	}
	if got := whmsource.DomainReason(a.Site); got != "The domain is not on this server." {
		t.Errorf("WHM's own reason: %q", got)
	}
	whm, c = mailServer(t)
	whm.Failing["domainuserdata"] = "Access denied"
	if _, err = c.MailAnswers(ctx, whmtest.Domain, true); step(err) != "whm_login" {
		t.Error("the login is no longer good: ", err)
	}
	whm, c = mailServer(t)
	whm.Failing["list_pops_with_disk"] = "No such function for <b>person@a.example</b>"
	var failed *hostaccounts.MigrationError
	if _, err = c.MailAnswers(ctx, whmtest.Domain, true); step(err) != "whm_failed" || !errors.As(err, &failed) || failed.Output != "No such function for (an address)" {
		t.Errorf("%+v", err)
	}
	// UAPI's own refusal is the broker's to explain, as over SSH.
	whm, c = mailServer(t)
	whm.Mail["list_pops_with_disk"] = ""
	a, err = c.MailAnswers(ctx, whmtest.Domain, false)
	if err != nil {
		t.Fatal(err)
	}
	var refused *cpsource.MailError
	if _, _, err = cpsource.ParseMailboxes(a.Mailboxes); !errors.As(err, &refused) {
		t.Error(err)
	}
	for _, domain := range []string{"", "x&api.version=0", "../x"} {
		if _, err = c.MailAnswers(ctx, domain, true); !errors.Is(err, hostaccounts.ErrInvalid) {
			t.Errorf("%q: %v", domain, err)
		}
	}
	whm, c = mailServer(t)
	whm.Close()
	if _, err = c.MailAnswers(ctx, whmtest.Domain, true); step(err) != "whm_unreachable" {
		t.Error(err)
	}
}

// WHM's own reason is one line of a few hundred printable characters without a
// person's address, also where it was cut.
func TestWHMsOwnReason(t *testing.T) {
	long := strings.Repeat("word ", 58)
	for reason, want := range map[string]string{
		"": "", "The user data\n\tcould not\x1b[31m be read\u00e9.": "The user data could not[31m be read.",
		"No owner for info@shop.example.test, <person@a.example>": "No owner for (an address) (an address)",
		long + "person@a.example":                                 strings.TrimSpace(long),
		long + "the person@a.example":                             strings.TrimSpace(long) + " the",
		strings.Repeat("x", 100<<10):                              "",
		long + "@@@@ " + long + "more":                            strings.TrimSpace(long) + " (an address) word",
	} {
		whm, c := mailServer(t)
		whm.Failing["domainuserdata"] = reason
		a, err := c.MailAnswers(context.Background(), whmtest.Domain, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := whmsource.DomainReason(a.Site); got != want {
			t.Errorf("%.80q\ngot  %q\nwant %q", reason, got, want)
		}
	}
	for _, site := range []string{"", "no JSON", `{"metadata":{"result":1,"reason":"OK"}}`, `{"metadata":{"reason":7}}`} {
		if got := whmsource.DomainReason([]byte(site)); got != "" {
			t.Errorf("%s: %q", site, got)
		}
	}
}

// The request to the broker takes no bytes that are not UTF-8 and nothing over
// a command's bound. An error never quotes an answer: it holds addresses.
func TestMailAnswersAreFitToHandOn(t *testing.T) {
	ctx := context.Background()
	whm, c := mailServer(t)
	whm.Mail["list_forwarders"] = "[{\"dest\":\"team@shop.example.test\",\"forward\":\"p\xe9rson@a.example,b@a.example\"}]"
	a, err := c.MailAnswers(ctx, whmtest.Domain, true)
	if err != nil || !json.Valid(a.Forwarders) || strings.Contains(string(a.Forwarders), "\xe9") {
		t.Fatalf("%q %v", a.Forwarders, err)
	}
	if f, err := cpsource.ParseForwarders(a.Forwarders, whmtest.Domain); err != nil || !slices.Contains(f[0].To, "b@a.example") {
		t.Error(f, err)
	}

	// 2 MiB of < are 12 MiB in the request.
	whm.Mail["list_lists"] = `[{"list":"news@shop.example.test","description":"` + strings.Repeat("<", 2<<20) + `"}]`
	if a, err = c.MailAnswers(ctx, whmtest.Domain, true); err != nil || a.MailingLists != nil || a.Autoresponders == nil {
		t.Errorf("%d bytes, %v", len(a.MailingLists), err)
	}
	whm.Mail["list_pops_with_disk"] = whm.Mail["list_lists"]
	if _, err = c.MailAnswers(ctx, whmtest.Domain, true); step(err) != "whm_output" {
		t.Error(err)
	}

	whm.Broken = `<html>person@a.example</html>`
	_, err = c.MailAnswers(ctx, whmtest.Domain, true)
	var failed *hostaccounts.MigrationError
	if !errors.As(err, &failed) || failed.Step != "whm_output" || failed.Output != "" || strings.Contains(failed.Detail, "person") {
		t.Errorf("%+v", err)
	}
}

// Only the connection's own login is used, and none after it was forgotten.
func TestMailAnswersNeedTheLogin(t *testing.T) {
	ctx := context.Background()
	_, c := mailServer(t)
	sessions := whmsource.NewSessions()
	sessions.Put("one", c, "", time.Now().Add(time.Hour))
	if a, err := sessions.MailAnswers(ctx, "one", whmtest.Domain, true); err != nil || a.Mailboxes == nil {
		t.Error(err)
	}
	if _, err := sessions.MailAnswers(ctx, "two", whmtest.Domain, true); step(err) != "whm_session" {
		t.Error(err)
	}
	sessions.Forget("one")
	if _, err := sessions.MailAnswers(ctx, "one", whmtest.Domain, true); step(err) != "whm_session" {
		t.Error(err)
	}
}
