//go:build linux

package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"sifruno/internal/api"
	"sifruno/internal/operator"
)

const (
	siteA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	siteB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// customerPanel is the real panel API with its own logins; only its list of
// websites, which needs a server, is given.
type customerPanel struct {
	t     *testing.T
	state string
	base  string
	op    *operator.Manager
}

func newCustomerPanel(t *testing.T) *customerPanel {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	op, err := operator.Open(filepath.Join(state, "operator"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	panel := api.New(api.Options{Operator: op, AllowedOrigins: []string{base}})
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path == "GET /api/v1/websites/sites" {
			_ = json.NewEncoder(w).Encode(map[string]any{"sites": []api.Website{
				{AccountID: siteA, Domain: "a.example.com", Aliases: []api.WebsiteDomain{{Name: "www.a.example.com"}}},
				{AccountID: siteB, Domain: "b.example.com"}}})
			return
		}
		panel.ServeHTTP(w, r)
	})
	server.Start()
	t.Cleanup(server.Close)
	return &customerPanel{t: t, state: state, base: base, op: op}
}

func (p *customerPanel) run(args ...string) (string, error) {
	var out, errs bytes.Buffer
	err := run(append([]string{"--state", p.state, "--panel-url", p.base, "customers"}, args...), &out, &errs)
	if errs.Len() > 0 {
		p.t.Errorf("%v said on the side: %s", args, errs.String())
	}
	return out.String(), err
}

func (p *customerPanel) works(words string, args ...string) string {
	p.t.Helper()
	out, err := p.run(args...)
	if err != nil || !strings.Contains(out, words) {
		p.t.Fatalf("%v: %q %v, want %q", args, out, err, words)
	}
	return out
}

func (p *customerPanel) refused(words string, args ...string) {
	p.t.Helper()
	if out, err := p.run(args...); err == nil || !strings.Contains(err.Error(), words) || out != "" {
		p.t.Fatalf("%v: %q %v, want a refusal with %q", args, out, err, words)
	}
}

// post sends what the setup page sends, without a session.
func (p *customerPanel) post(path string, body, into any) int {
	p.t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, p.base+path, bytes.NewReader(raw))
	req.Header.Set("Origin", p.base)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	_ = json.NewDecoder(resp.Body).Decode(into)
	return resp.StatusCode
}

// addPerson adds a person to a customer, as the panel's page does.
func (p *customerPanel) addPerson(customer, person string) {
	p.t.Helper()
	c, done, err := openPanel(p.state, p.base, "")
	if err != nil {
		p.t.Fatal(err)
	}
	defer done()
	if err = c.customerCall(customer, "people", "", map[string]any{"username": person, "name": ""}, &struct{}{}); err != nil {
		p.t.Fatal(err)
	}
}

var linkInOutput = regexp.MustCompile(`/setup#([A-Za-z0-9_-]{43})`)

// setUp opens the link of out as its customer does.
func (p *customerPanel) setUp(out string) {
	p.t.Helper()
	token := linkInOutput.FindStringSubmatch(out)
	if token == nil {
		p.t.Fatalf("no setup link in %q", out)
	}
	var begun struct {
		Secret string `json:"secret"`
	}
	if status := p.post("/api/v1/session/customer-setup/begin", map[string]string{"token": token[1]}, &begun); status != 200 {
		p.t.Fatal("begin", status)
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(begun.Secret)
	if err != nil {
		p.t.Fatal(err)
	}
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, time.Now().Unix()/30)
	sum := mac.Sum(nil)
	at := sum[len(sum)-1] & 15
	code := fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[at:at+4])&0x7fffffff%1000000)
	var answer map[string]any
	if status := p.post("/api/v1/session/customer-setup/finish", map[string]string{"token": token[1], "password": testSecret, "totp_code": code}, &answer); status != 200 {
		p.t.Fatal("finish", status, answer)
	}
}

func TestCustomers(t *testing.T) {
	p := newCustomerPanel(t)
	p.works("There are no customers", "list")
	p.refused("No website has the domain c.example.com", "add", "--username", "anna", "--website", "a.example.com,c.example.com")
	p.refused("another domain of the website a.example.com", "add", "--username", "anna", "--website", "www.a.example.com")
	p.refused("Choose a username", "add", "--username", "An", "--website", "a.example.com")

	out := p.works("The login anna was made. It opens a.example.com.", "add", "--username", "anna", "--website", "a.example.com", "--name", "Anna Example", "--email", "anna@example.com")
	if !strings.Contains(out, "Put the address your customers open the panel at in front of it") {
		t.Fatal("a link without an address must say what to put in front:", out)
	}
	p.refused("already signs in with this username", "add", "--username", "anna", "--website", "a.example.com")
	p.works("waits for setup until", "list")

	// Until the login is set up a new link takes nothing away; the old one stops.
	old := linkInOutput.FindStringSubmatch(out)[1]
	p.op.SetPublicAddress("https://panel.example.com:2083")
	out = p.works("anna has a new setup link", "link", "--username", "anna")
	if !strings.Contains(out, "  https://panel.example.com:2083/setup#") || strings.Contains(out, "in front of it") {
		t.Fatal(out)
	}
	if status := p.post("/api/v1/session/customer-setup/begin", map[string]string{"token": old}, &struct{}{}); status != 404 {
		t.Fatal("the first link still opens:", status)
	}
	p.setUp(out)
	list := p.works("anna", "list")
	if !regexp.MustCompile(`(?m)^anna +works +Anna Example +anna@example\.com +- +a\.example\.com$`).MatchString(list) {
		t.Fatal(list)
	}

	// Now it would: the username is asked for twice.
	p.refused("Give --confirm", "link", "--username", "anna")
	p.refused("Give --confirm", "link", "--username", "anna", "--confirm", "ann")
	p.works(" works ", "list")
	out = p.works(`"setup_link": "https://panel.example.com:2083/setup#`, "link", "--username", "anna", "--confirm", "anna", "--json")
	var made operator.CustomerSetupLink
	if err := json.Unmarshal([]byte(out), &made); err != nil || made.Setup != "pending" || made.Username != "anna" {
		t.Fatal(out, err)
	}
	p.works("waits for setup", "list")
}

func TestCustomersChanges(t *testing.T) {
	p := newCustomerPanel(t)
	p.works("anna was made", "add", "--username", "anna", "--website", "a.example.com", "--name", "Anna Example", "--email", "anna@example.com")

	// Its websites: the whole list is sent, so what is not named stays.
	p.works("anna now opens a.example.com, b.example.com.", "websites", "--username", "anna", "--add", "b.example.com, a.example.com")
	p.works("has that already", "websites", "--username", "anna", "--add", "b.example.com")
	p.works("anna now opens b.example.com.", "websites", "--username", "anna", "--remove", "a.example.com")
	p.refused("does not have the website a.example.com", "websites", "--username", "anna", "--remove", "a.example.com")
	p.refused("both in --add and in --remove", "websites", "--username", "anna", "--add", "b.example.com", "--remove", "b.example.com")
	p.refused("Choose at least one website", "websites", "--username", "anna", "--remove", "b.example.com")

	// Who it is: what is left out stays, what is empty goes.
	p.works("name Anna B, email anna@example.com", "edit", "--username", "anna", "--name", "Anna B")
	p.works("name Anna B, email -", "edit", "--username", "anna", "--email", "")
	p.refused("Enter one email address", "edit", "--username", "anna", "--email", "anna")

	p.works("The login anna is on already", "on", "--username", "anna")
	p.works("it cannot sign in", "off", "--username", "anna")
	p.works("turned off", "list")
	p.works("opens only once it is on: panelctl customers on --username anna", "link", "--username", "anna")
	p.works("is on again", "on", "--username", "anna")

	p.refused("cannot be undone", "delete", "--username", "anna")
	p.refused("No customer has the username bob", "delete", "--username", "bob", "--confirm", "bob")
	p.works("The login anna was removed. Its websites stay", "delete", "--username", "anna", "--confirm", "anna")
	p.works("There are no customers", "list")
}

// A person whom a customer added is on the list, and only what an admin may
// do with it is done.
func TestCustomersPeopleAndResellers(t *testing.T) {
	p := newPanelStub(t)
	p.on("GET /api/v1/websites/sites", listBody())
	p.on("GET /api/v1/session/customers", ok(operator.CustomerLoginList{Capacity: 500, Items: []operator.CustomerLogin{
		{Username: "agency", Setup: "done", Websites: []string{testSiteID, siteB}, Reseller: &operator.ResellerGrant{Customers: 5}, People: []operator.CustomerPerson{{Username: "max\x1b[2J", Setup: "done"}}},
		{Username: "shop", Setup: "expired", Websites: []string{testSiteID}, Under: "agency"}}}))
	stub := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(append([]string{"--state", p.state, "--panel-url", p.server.URL, "customers"}, args...), &out, &out)
		return out.String(), err
	}
	out, err := stub("list")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`(?m)^agency +works +- +- +is a reseller +shop\.example\.com, 1 deleted$`,
		`(?m)^max \[2J +works +- +- +customer agency +the customer's$`,
		`(?m)^shop +setup link too old +- +- +reseller agency +shop\.example\.com$`,
	} {
		if !regexp.MustCompile(line).MatchString(out) {
			t.Errorf("no line %s in\n%s", line, out)
		}
	}
	for _, args := range [][]string{{"edit", "--username", "max\x1b[2J", "--name", "Max"}, {"websites", "--username", "max\x1b[2J", "--add", "shop.example.com"}} {
		if _, err = stub(args...); err == nil || !strings.Contains(err.Error(), "whom the customer agency added") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("%v: %v", args, err)
		}
	}
	// Off is said with what it does not do.
	p.on("POST /api/v1/session/customers/agency/state", ok(operator.CustomerLogin{Username: "agency", Disabled: true}))
	p.on("POST /api/v1/session/customers/shop/state", ok(operator.CustomerLogin{Username: "shop", Disabled: true}))
	if out, err = stub("off", "--username", "agency"); err != nil || !strings.Contains(out, "and so were the people it added") || !strings.Contains(out, "customers are not changed: shop.") {
		t.Error(out, err)
	}
	if out, err = stub("off", "--username", "shop"); err != nil || !strings.Contains(out, "Its reseller, agency, can turn it on again too.") {
		t.Error(out, err)
	}
	if _, err = stub("delete", "--username", "agency"); err == nil || !strings.Contains(err.Error(), "with those of the people it added: max") {
		t.Error(err)
	}

	// An answer that got lost says that the change may have been made.
	p.on("POST /api/v1/session/customers/shop/setup-link", stubAnswer{drop: true})
	if _, err = stub("link", "--username", "shop"); err == nil || !strings.Contains(err.Error(), "may or may not have been made") {
		t.Error(err)
	}
	p.on("POST /api/v1/session/customers/shop/setup-link", ok(map[string]any{"username": "shop", "setup_link": "javascript:alert(1)"}))
	if out, err = stub("link", "--username", "shop"); err == nil || strings.Contains(out+err.Error(), "javascript") {
		t.Error(out, err)
	}

	// Without the websites the logins are listed all the same.
	p.on("GET /api/v1/websites/sites", problem(503, "The account service did not answer."))
	if out, err = stub("list"); err != nil || !strings.Contains(out, "only their number is shown") || !regexp.MustCompile(`(?m)^agency .* 2$`).MatchString(out) {
		t.Error(out, err)
	}
}

// A person cannot sign in while its customer is turned off, whatever its own
// login says, and nothing here may say that it can.
func TestCustomersPersonOfOneThatIsOff(t *testing.T) {
	p := newCustomerPanel(t)
	p.works("bakery was made", "add", "--username", "bakery", "--website", "a.example.com")
	p.addPerson("bakery", "bakery.ali")
	out := p.works("bakery.ali has a new setup link", "link", "--username", "bakery.ali")
	if strings.Contains(out, "turned off") {
		t.Fatal(out)
	}
	p.setUp(out)
	p.works("bakery.ali  works", "list")
	p.works("so were the people it added", "off", "--username", "bakery")
	p.works("bakery.ali  its customer is turned off", "list")
	p.works("Nothing was changed. The customer bakery, whom it belongs to, is turned off", "on", "--username", "bakery.ali")
	out = p.works("its setup link does not open", "link", "--username", "bakery.ali", "--confirm", "bakery.ali")
	link := linkInOutput.FindStringSubmatch(out)[1]
	begin := func() int {
		return p.post("/api/v1/session/customer-setup/begin", map[string]string{"token": link}, &struct{}{})
	}
	if status := begin(); status != 404 {
		t.Fatal("the link opens while the customer is off:", status)
	}
	p.works("bakery is on again", "on", "--username", "bakery")
	if status := begin(); status != 200 {
		t.Fatal("the link does not open with the customer on:", status)
	}
}

func TestCustomersRefusedBeforeAnyRequest(t *testing.T) {
	p := newPanelStub(t)
	for _, c := range []struct {
		words string
		args  []string
	}{
		{"usage: panelctl customers", nil},
		{"usage: panelctl customers", []string{"remove", "--username", "anna"}},
		{"option or word it does not take", []string{"list", "anna"}},
		{"option or word it does not take", []string{"off", "--username", "anna", "--force"}},
		{"requires --username", []string{"off"}},
		{"add requires --website", []string{"add", "--username", "anna"}},
		{"edit requires --name", []string{"edit", "--username", "anna"}},
		{"websites requires --add or --remove", []string{"websites", "--username", "anna"}},
	} {
		var out bytes.Buffer
		err := run(append([]string{"--state", p.state, "--panel-url", p.server.URL, "customers"}, c.args...), &out, &out)
		if err == nil || !strings.Contains(err.Error(), c.words) || out.Len() != 0 {
			t.Errorf("%v: %v %q", c.args, err, out.String())
		}
	}
	if len(p.calls) != 0 {
		t.Error("the panel was asked:", p.calls)
	}
}
