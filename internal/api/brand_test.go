package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/brand"
	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
)

type person struct {
	cookie *http.Cookie
	csrf   string
}

// brandRig is a panel with everyone a brand concerns: an admin, a reseller
// (agency) with a person it added and a customer (bakery), and a customer of
// the admin's (cafe).
type brandRig struct {
	activityFixture
	brands                              *brand.Store
	contacts                            *hostcontact.Store
	admin, agency, helper, bakery, cafe person
}

func newBrandRig(t *testing.T) brandRig {
	t.Helper()
	a := newActivityFixture(t)
	dir := realTempDir(t)
	brands, err := brand.Open(filepath.Join(dir, "brand"))
	if err != nil {
		t.Fatal(err)
	}
	contacts, err := hostcontact.Open(filepath.Join(dir, "host-contact"))
	if err != nil {
		t.Fatal(err)
	}
	a.options.Brands, a.options.HostContact = brands, contacts
	a.handler = New(a.options)
	r := brandRig{activityFixture: a, brands: brands, contacts: contacts}
	r.admin.cookie, r.admin.csrf = websiteSignIn(t, a.siteFixture)
	sign := func(name string) (p person) {
		p.cookie, p.csrf = customerSession(t, a.siteFixture, r.admin.cookie, r.admin.csrf, name, loopback(a.siteFixture), a.site.AccountID)
		return p
	}
	r.agency, r.cafe = sign("agency"), sign("cafe")
	r.must(t, r.admin, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 5})
	link := func(raw string) (p person) {
		var made struct {
			SetupLink string `json:"setup_link"`
		}
		if json.Unmarshal([]byte(raw), &made) != nil || made.SetupLink == "" {
			t.Fatal("no setup link")
		}
		p.cookie, p.csrf = setUpFromLink(t, r.handler, made.SetupLink)
		return p
	}
	r.bakery = link(r.must(t, r.agency, "POST", "/api/v1/session/my-customers", map[string]any{"username": "bakery", "websites": []string{a.site.AccountID}}))
	r.helper = link(r.must(t, r.admin, "POST", "/api/v1/session/customers/agency/people", map[string]any{"username": "agency.helper", "name": ""}))
	return r
}

func (r brandRig) ask(p person, method, path string, body any) *httptest.ResponseRecorder {
	return websiteRequest(r.handler, method, path, body, p.cookie, p.csrf)
}

func (r brandRig) must(t *testing.T, p person, method, path string, body any) string {
	t.Helper()
	w := r.ask(p, method, path, body)
	if w.Code != 200 {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// sees is the brand a page gets, "" for the sign-in page.
func (r brandRig) sees(t *testing.T, p person) Brand {
	t.Helper()
	path := brandPath
	if p.cookie == nil {
		path = signInBrandPath
	}
	var b Brand
	if err := json.Unmarshal([]byte(r.must(t, p, "GET", path, nil)), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func logoBase64(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewNRGBA(image.Rect(0, 0, 200, 50))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}

func brandSave(name, support string, revision any) map[string]any {
	return map[string]any{"name": name, "support": support, "accent": "", "expected_revision": revision}
}

func TestWhoSeesWhichBrand(t *testing.T) {
	r := newBrandRig(t)
	nobody := person{}
	views := func(what string, want map[string]string) {
		t.Helper()
		for who, p := range map[string]person{"admin": r.admin, "agency": r.agency, "helper": r.helper, "bakery": r.bakery, "cafe": r.cafe, "nobody": nobody} {
			if got := r.sees(t, p); got.Name != want[who] {
				t.Errorf("%s: %s sees %q, want %q", what, who, got.Name, want[who])
			}
		}
	}
	views("nothing set", map[string]string{})

	logo := logoBase64(t)
	save := brandSave("Server Hosting", "https://server.example.test/help", 0)
	save["logo"], save["accent"] = logo, "#E8590C"
	r.must(t, r.admin, "POST", serverBrandPath, save)
	wantEntry(t, r.newest(t), "local-operator", false, "save-server-brand", nil, 200)
	views("the server's", map[string]string{"agency": "Server Hosting", "helper": "Server Hosting", "bakery": "Server Hosting", "cafe": "Server Hosting", "nobody": "Server Hosting"})
	if got := r.sees(t, r.cafe); got.Logo == "" || got.Accent != "#e8590c" || got.Support != "https://server.example.test/help" {
		t.Fatalf("cafe sees %+v", got)
	}

	r.must(t, r.agency, "POST", myBrandPath, brandSave("Agency Web", "mailto:hi@agency.example.test", 0))
	if e := r.newest(t); e.Actor != "customer:agency" || e.Operation != "save-my-brand" || e.Status != 200 {
		t.Fatalf("recorded as %+v", e)
	}
	both := map[string]string{"agency": "Agency Web", "helper": "Agency Web", "bakery": "Agency Web", "cafe": "Server Hosting", "nobody": "Server Hosting"}
	views("both", both)
	// Nothing of the server's is mixed into the reseller's.
	if got := r.sees(t, r.bakery); got.Logo != "" || got.Accent != "" {
		t.Fatalf("bakery sees %+v", got)
	}

	// An admin viewing as a customer sees what it sees, and gets Sifruno back.
	r.must(t, r.admin, "POST", "/api/v1/session/view-as", map[string]string{"username": "bakery"})
	if got := r.sees(t, r.admin); got.Name != "Agency Web" {
		t.Fatalf("viewing as bakery: %q", got.Name)
	}
	r.must(t, r.admin, "POST", "/api/v1/session/view-as/end", map[string]string{})

	// A save without a logo keeps it, and one press takes everything away.
	var saved SavedBrand
	if err := json.Unmarshal([]byte(r.must(t, r.admin, "POST", serverBrandPath, brandSave("Server Two", "", 1))), &saved); err != nil || saved.Logo == "" || saved.Revision != 2 {
		t.Fatalf("%+v %v", saved.Revision, err)
	}
	r.must(t, r.agency, "POST", myBrandPath+resetPath, map[string]any{"expected_revision": 1})
	if e := r.newest(t); e.Operation != "reset-my-brand" {
		t.Fatalf("recorded as %+v", e)
	}
	views("the reseller's taken away", map[string]string{"agency": "Server Two", "helper": "Server Two", "bakery": "Server Two", "cafe": "Server Two", "nobody": "Server Two"})
	r.must(t, r.admin, "POST", serverBrandPath+resetPath, map[string]any{"expected_revision": 2})
	wantEntry(t, r.newest(t), "local-operator", false, "reset-server-brand", nil, 200)
	views("both taken away", map[string]string{})
	if got := r.sees(t, r.cafe); got != (Brand{}) {
		t.Fatalf("left behind: %+v", got)
	}
}

// A reseller's customer never learns of the host behind its reseller: not from
// the brand, the host's contact, or an answer that fails.
func TestAResellersCustomerNeverLearnsOfTheHost(t *testing.T) {
	r := newBrandRig(t)
	if _, err := r.contacts.Save(hostcontact.Contact{Name: "Host Ltd", Email: "ask@host.example.test", Phone: "+1 555 010 0100", URL: "https://host.example.test"}, 0); err != nil {
		t.Fatal(err)
	}
	r.must(t, r.admin, "POST", serverBrandPath, brandSave("Host Brand", "https://host.example.test/help", 0))
	contact := func(p person) HostContact {
		t.Helper()
		return readHostContact(t, r.ask(p, "GET", hostContactPath, nil))
	}
	merged := HostContact{Name: "Host Brand", Email: "ask@host.example.test", Phone: "+1 555 010 0100", URL: "https://host.example.test/help", Revision: 1}
	for who, p := range map[string]person{"bakery": r.bakery, "cafe": r.cafe, "agency": r.agency} {
		if got := contact(p); got != merged {
			t.Fatalf("%s, no reseller's brand: %+v", who, got)
		}
	}
	// The admin edits what is saved, not what the brand puts over it.
	if got := contact(r.admin); got.Name != "Host Ltd" || got.URL != "https://host.example.test" {
		t.Fatalf("the admin reads %+v", got)
	}

	r.must(t, r.agency, "POST", myBrandPath, brandSave("Agency Web", "mailto:hi@agency.example.test", 0))
	if got := contact(r.bakery); got != (HostContact{Name: "Agency Web", Email: "hi@agency.example.test"}) {
		t.Fatalf("the reseller's customer reads %+v", got)
	}
	for who, p := range map[string]person{"cafe": r.cafe, "agency": r.agency, "helper": r.helper} {
		if got := contact(p); got != merged {
			t.Fatalf("%s: %+v", who, got)
		}
	}

	// A damaged brand is an error without a name, a file or the server's brand.
	path := r.brands.Path(brandOwnerOf(r, "agency"))
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{brandPath, hostContactPath} {
		w := r.ask(r.bakery, "GET", url, nil)
		if body := strings.ToLower(w.Body.String()); w.Code != 503 || strings.Contains(body, "host brand") || strings.Contains(body, "host ltd") || strings.Contains(body, "agency") || strings.Contains(body, "reseller") || strings.Contains(body, filepath.Dir(path)) {
			t.Fatalf("%s: %d %s", url, w.Code, body)
		}
	}
	// The reseller is told what to do, without a path on the server; nothing
	// it sends replaces the file.
	for _, w := range []*httptest.ResponseRecorder{r.ask(r.agency, "GET", myBrandPath, nil), r.ask(r.agency, "POST", myBrandPath, brandSave("New", "", 0))} {
		if w.Code != 503 || !strings.Contains(problemDetail(t, w), "Tell your host") || strings.Contains(w.Body.String(), filepath.Dir(path)) {
			t.Fatalf("the reseller: %d %s", w.Code, w.Body.String())
		}
	}
	if got := r.sees(t, r.cafe); got.Name != "Host Brand" {
		t.Fatalf("cafe sees %q", got.Name)
	}

	// The server's own damaged file: a customer and the sign-in page get no
	// path, the admin does.
	serverFile := r.brands.Path(brand.Owner{})
	if err := os.WriteFile(serverFile, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*httptest.ResponseRecorder{r.ask(r.cafe, "GET", brandPath, nil), r.ask(person{}, "GET", signInBrandPath, nil)} {
		if w.Code != 503 || strings.Contains(w.Body.String(), serverFile) {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	if w := r.ask(r.admin, "GET", serverBrandPath, nil); w.Code != 503 || !strings.Contains(w.Body.String(), serverFile) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func brandOwnerOf(r brandRig, login string) brand.Owner {
	o := r.manager.BrandOwner(login)
	return brand.Owner{Reseller: o.Reseller, Since: o.Since}
}

func TestWhoMayChangeWhichBrand(t *testing.T) {
	r := newBrandRig(t)
	r.must(t, r.admin, "POST", serverBrandPath, brandSave("Server", "", 0))
	r.must(t, r.agency, "POST", myBrandPath, brandSave("Agency", "", 0))
	token := createToken(t, r.handler, r.admin.cookie, r.admin.csrf, "Billing").Token
	remote := operator.Remote(r.handler, []string{"panel.example.test"})
	body := func(path string) any {
		if strings.HasSuffix(path, resetPath) {
			return map[string]any{"expected_revision": 1}
		}
		return brandSave("Taken over", "", 1)
	}
	type route struct{ method, path string }
	server := []route{{"GET", serverBrandPath}, {"POST", serverBrandPath}, {"POST", serverBrandPath + resetPath}}
	mine := []route{{"GET", myBrandPath}, {"POST", myBrandPath}, {"POST", myBrandPath + resetPath}}
	refused := func(what string, p person, routes []route, says string) {
		t.Helper()
		for _, x := range routes {
			var b any
			if x.method == "POST" {
				b = body(x.path)
			}
			w := r.ask(p, x.method, x.path, b)
			if w.Code != 403 || !strings.Contains(w.Body.String(), says) || strings.Contains(w.Body.String(), `"name"`) {
				t.Errorf("%s, %s %s: %d %s", what, x.method, x.path, w.Code, w.Body.String())
			}
		}
	}
	for who, p := range map[string]person{"a reseller": r.agency, "a reseller's person": r.helper, "a reseller's customer": r.bakery, "a customer": r.cafe} {
		refused(who, p, server, "customer_not_allowed")
	}
	refused("a customer", r.cafe, mine, "no customers of its own")
	refused("a reseller's customer", r.bakery, mine, "no customers of its own")
	refused("a reseller's person", r.helper, mine, "Only the login that added you")
	refused("an admin", r.admin, mine, "belongs to a reseller's own login")

	// Viewing as the reseller: the admin reads its brand and changes none.
	r.must(t, r.admin, "POST", "/api/v1/session/view-as", map[string]string{"username": "agency"})
	if got := r.must(t, r.admin, "GET", myBrandPath, nil); !strings.Contains(got, `"Agency"`) {
		t.Fatal(got)
	}
	refused("viewing as the reseller", r.admin, mine[1:], "only the reseller changes its own brand")
	refused("viewing as the reseller", r.admin, server, "customer_not_allowed")
	r.must(t, r.admin, "POST", "/api/v1/session/view-as/end", map[string]string{})

	for _, x := range append(append([]route{{"GET", brandPath}}, server...), mine...) {
		var b any
		if x.method == "POST" {
			b = body(x.path)
		}
		if w := r.ask(person{}, x.method, x.path, b); w.Code != 401 || problem(w) != "unauthorized" {
			t.Errorf("no session, %s %s: %d %s", x.method, x.path, w.Code, w.Body.String())
		}
		if w := remoteRequest(remote, x.method, x.path, b, nil, ""); w.Code != 401 {
			t.Errorf("no session over HTTPS, %s %s: %d %s", x.method, x.path, w.Code, w.Body.String())
		}
		if w := clientRequest(r.handler, false, x.method, x.path, token, b); w.Code != 403 || problem(w) != "token_not_allowed" {
			t.Errorf("a token, %s %s: %d %s", x.method, x.path, w.Code, w.Body.String())
		}
		if x.method != "POST" {
			continue
		}
		p := r.admin
		if strings.HasPrefix(x.path, myBrandPath) {
			p = r.agency
		}
		if w := websiteRequest(r.handler, "POST", x.path, b, p.cookie, ""); w.Code != 403 || problem(w) != "csrf_invalid" {
			t.Errorf("no CSRF, %s: %d %s", x.path, w.Code, w.Body.String())
		}
		raw, _ := json.Marshal(b)
		q := httptest.NewRequest("POST", "http://127.0.0.1:8080"+x.path, bytes.NewReader(raw))
		q.RemoteAddr, q.Header["Origin"], q.Header["Content-Type"], q.Header["X-Csrf-Token"] = "127.0.0.1:14000", []string{"http://evil.example"}, []string{"application/json"}, []string{p.csrf}
		q.AddCookie(p.cookie)
		w := httptest.NewRecorder()
		r.handler.ServeHTTP(w, q)
		if w.Code != 403 || problem(w) != "origin_not_allowed" {
			t.Errorf("another origin, %s: %d %s", x.path, w.Code, w.Body.String())
		}
		if w := r.ask(p, "PUT", x.path, b); w.Code != 405 {
			t.Errorf("PUT %s: %d", x.path, w.Code)
		}
	}
	// The sign-in page's route answers anyone, and only reads.
	if w := remoteRequest(remote, "GET", signInBrandPath, nil, nil, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"Server"`) {
		t.Fatalf("sign-in over HTTPS: %d %s", w.Code, w.Body.String())
	}
	if w := r.ask(r.admin, "POST", signInBrandPath, brandSave("x", "", 1)); w.Code != 405 {
		t.Fatalf("POST to the sign-in brand: %d", w.Code)
	}
	// Whoever is signed in, it is the server's.
	if got := r.must(t, r.bakery, "GET", signInBrandPath, nil); !strings.Contains(got, `"Server"`) {
		t.Fatal(got)
	}

	// The reseller whose grant ended has no brand of its own to change.
	r.must(t, r.agency, "POST", "/api/v1/session/my-customers/bakery/delete", map[string]any{})
	r.must(t, r.admin, "POST", "/api/v1/session/customers/agency/reseller", map[string]int{"customers": 0})
	refused("no reseller any more", r.agency, mine, "no customers of its own")
	if got := r.sees(t, r.agency); got.Name != "Server" {
		t.Fatalf("it sees %q", got.Name)
	}

	if s, err := r.brands.Read(brand.Owner{}); err != nil || s.Name != "Server" || s.Revision != 1 {
		t.Fatalf("the server's brand changed: %+v %v", s, err)
	}
}

func TestBrandFieldsAreChecked(t *testing.T) {
	r := newBrandRig(t)
	svg := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	with := func(key string, value any) map[string]any {
		b := brandSave("North", "", 0)
		b[key] = value
		return b
	}
	for what, c := range map[string]struct {
		body   any
		status int
		says   string
	}{
		"no name":              {with("name", ""), 422, "Enter the name customers see."},
		"a javascript link":    {with("support", "javascript:alert(1)"), 422, "https:// or http://"},
		"a colour too light":   {with("accent", "#ffee00"), 422, "too light"},
		"a colour too dark":    {with("accent", "#101010"), 422, "too dark"},
		"an SVG":               {with("logo", svg), 422, "not a PNG"},
		"a logo not in base64": {with("logo", "data:image/png;base64,AAAA"), 422, "did not arrive whole"},
		"null for the logo":    {with("logo", nil), 422, "logo must be text"},
		"no revision":          {map[string]any{"name": "North"}, 422, "did not say which saved brand"},
		"an old revision":      {with("expected_revision", 7), 409, "Someone saved the brand after"},
		"an unknown key":       {with("html", "<b>"), 422, "a field this form does not use"},
		"far too large":        {with("logo", strings.Repeat("A", maxBrandBody)), 413, "200 KB"},
	} {
		w := r.ask(r.admin, "POST", serverBrandPath, c.body)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.says) {
			t.Errorf("%s: %d %s", what, w.Code, w.Body.String())
		}
	}
	if s, err := r.brands.Read(brand.Owner{}); err != nil || s.Revision != 0 {
		t.Fatalf("something was saved: %+v %v", s, err)
	}
	// A panel without the store shows Sifruno and says why it saves nothing.
	o := r.options
	o.Brands = nil
	r.handler = New(o)
	for _, p := range []person{r.cafe, {}} {
		if got := r.sees(t, p); got != (Brand{}) {
			t.Fatalf("%+v", got)
		}
	}
	if w := r.ask(r.admin, "POST", serverBrandPath, brandSave("North", "", 0)); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestSetupLinkSubjectNamesTheBrand(t *testing.T) {
	r := newBrandRig(t)
	subject := func(login string) string { return setupLinkSubject(r.options, operator.WaitingLink{Username: login}) }
	if got := subject("bakery"); got != "Set up your website panel login" {
		t.Fatal(got)
	}
	r.must(t, r.admin, "POST", serverBrandPath, brandSave("Server Hosting", "", 0))
	r.must(t, r.agency, "POST", myBrandPath, brandSave("Agency Web", "", 0))
	for login, want := range map[string]string{"cafe": "Set up your Server Hosting login", "bakery": "Set up your Agency Web login"} {
		if got := subject(login); got != want {
			t.Errorf("%s: %q", login, got)
		}
	}
}
