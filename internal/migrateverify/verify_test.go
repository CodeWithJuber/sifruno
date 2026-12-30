package migrateverify

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const htmlType = "text/html; charset=utf-8"

var fastTuning = tuning{concurrency: 2, delay: time.Millisecond, requestTimeout: 10 * time.Second, maxBody: 2 << 20}

// page is one canned response. "{host}" in body or location is replaced with
// the request Host so fixtures can refer to their own origin.
type page struct {
	status   int
	ctype    string
	body     string
	location string
	header   map[string]string
}

type site map[string]page

func (s site) clone() site {
	c := site{}
	for k, v := range s {
		c[k] = v
	}
	return c
}

type hit struct {
	method, uri, host, ua, sni string
	auth, cookie               bool
}

type recorder struct {
	mu   sync.Mutex
	hits []hit
}

func (r *recorder) add(h hit) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits = append(r.hits, h)
}

func (r *recorder) list() []hit {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hit(nil), r.hits...)
}

func handler(s site, rec *recorder) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rec != nil {
			h := hit{method: r.Method, uri: r.URL.RequestURI(), host: r.Host, ua: r.UserAgent(), auth: r.Header.Get("Authorization") != "", cookie: r.Header.Get("Cookie") != ""}
			if r.TLS != nil {
				h.sni = r.TLS.ServerName
			}
			rec.add(h)
		}
		p, ok := s[r.URL.RequestURI()]
		if !ok {
			p = page{status: http.StatusNotFound, ctype: htmlType, body: "<title>Not found</title>missing"}
		}
		for k, v := range p.header {
			w.Header().Set(k, v)
		}
		if p.ctype != "" {
			w.Header().Set("Content-Type", p.ctype)
		}
		if p.location != "" {
			w.Header().Set("Location", strings.ReplaceAll(p.location, "{host}", r.Host))
		}
		if p.status == 0 {
			p.status = http.StatusOK
		}
		w.WriteHeader(p.status)
		_, _ = io.WriteString(w, strings.ReplaceAll(p.body, "{host}", r.Host))
	})
}

func serve(t *testing.T, s site, rec *recorder) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler(s, rec))
	t.Cleanup(srv.Close)
	return srv
}

func htmlPage(title string, links ...string) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><title>" + title + "</title></head><body>")
	for _, l := range links {
		b.WriteString(`<a href="` + l + `">link</a>`)
	}
	b.WriteString("</body></html>")
	return b.String()
}

func baseSite() site {
	return site{
		"/":         {ctype: htmlType, body: htmlPage("Home", "/about/", "/contact/")},
		"/about/":   {ctype: htmlType, body: htmlPage("About us", "/")},
		"/contact/": {ctype: htmlType, body: htmlPage("Contact", "/")},
	}
}

func verify(t *testing.T, opts Options) Report {
	t.Helper()
	r, err := run(context.Background(), opts, fastTuning)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func pageByPath(t *testing.T, r Report, path string) PageResult {
	t.Helper()
	for _, p := range r.Pages {
		if p.Path == path {
			return p
		}
	}
	t.Fatalf("page %s not in report: %+v", path, paths(r))
	return PageResult{}
}

func paths(r Report) []string {
	out := []string{}
	for _, p := range r.Pages {
		out = append(out, p.Path)
	}
	return out
}

func TestIdenticalSitesOpenTheGate(t *testing.T) {
	oldRec, newRec := &recorder{}, &recorder{}
	oldSrv, newSrv := serve(t, baseSite(), oldRec), serve(t, baseSite(), newRec)
	// Run uses the production politeness settings on this small site.
	r, err := Run(context.Background(), Options{Old: oldSrv.URL, New: newSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if !r.CutoverAllowed || r.Verdict != "CUTOVER ALLOWED: every compared page and closed URL matches the old site" {
		t.Fatalf("gate closed for identical sites: %s\n%s", r.Verdict, r.Text())
	}
	if got := paths(r); !reflect.DeepEqual(got, []string{"/", "/about/", "/contact/"}) {
		t.Fatalf("pages %v", got)
	}
	if r.Counts.PagesCompared != 3 || r.Counts.PagesPass != 3 || r.PageLimit != DefaultPageLimit || r.SchemaVersion != SchemaVersion {
		t.Fatalf("counts %+v limit %d", r.Counts, r.PageLimit)
	}
	if r.Pages[0].Source != "root" || r.Pages[1].Source != "link" || r.Pages[1].Old.Title != "About us" {
		t.Fatalf("page details %+v", r.Pages[:2])
	}
	for _, h := range append(oldRec.list(), newRec.list()...) {
		if h.method != http.MethodGet || h.ua != UserAgent || h.auth || h.cookie {
			t.Fatalf("unexpected request %+v", h)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema_version", "scope", "started_at", "finished_at", "old_origin", "new_origin", "insecure_new_tls", "page_limit", "accepted_warnings", "cutover_allowed", "verdict", "counts", "warnings", "pages", "probes"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("report JSON lacks %q: %s", key, raw)
		}
	}
	if fields["old_origin"] != oldSrv.URL || fields["new_origin"] != newSrv.URL {
		t.Fatalf("origins %v %v", fields["old_origin"], fields["new_origin"])
	}
}

func TestNewServerErrorFailsThePage(t *testing.T) {
	broken := baseSite()
	broken["/about/"] = page{status: http.StatusInternalServerError, ctype: htmlType, body: "<title>Error</title>"}
	r := verify(t, Options{Old: serve(t, baseSite(), nil).URL, New: serve(t, broken, nil).URL})
	p := pageByPath(t, r, "/about/")
	if p.Result != Fail || p.Reason != "status 200 → 500" {
		t.Fatalf("page %+v", p)
	}
	if r.CutoverAllowed || r.Verdict != "CUTOVER LOCKED: 1 failed check(s)" {
		t.Fatalf("verdict %q", r.Verdict)
	}
}

func TestTitleDifferenceFailsAfterWhitespaceNormalisation(t *testing.T) {
	changed := baseSite()
	changed["/about/"] = page{ctype: htmlType, body: htmlPage("\n  About \t us  ", "/")}
	changed["/contact/"] = page{ctype: htmlType, body: htmlPage("Kontakt", "/")}
	r := verify(t, Options{Old: serve(t, baseSite(), nil).URL, New: serve(t, changed, nil).URL})
	if p := pageByPath(t, r, "/about/"); p.Result != Pass {
		t.Fatalf("whitespace-only title change failed: %+v", p)
	}
	p := pageByPath(t, r, "/contact/")
	if p.Result != Fail || !strings.Contains(p.Reason, "title differs") || r.CutoverAllowed {
		t.Fatalf("title change not caught: %+v", p)
	}
}

func padded(title string, size int) string {
	body := htmlPage(title)
	return body + "<!--" + strings.Repeat("x", size-len(body)-7) + "-->"
}

func TestWarningsLockTheGateUntilAccepted(t *testing.T) {
	old := baseSite()
	old["/"] = page{ctype: htmlType, body: htmlPage("Home", "/about/", "/contact/", "/big/")}
	old["/big/"] = page{ctype: htmlType, body: padded("Big", 20480)}
	drift := old.clone()
	drift["/big/"] = page{ctype: htmlType, body: padded("Big", 20480+3072)}
	oldURL, newURL := serve(t, old, nil).URL, serve(t, drift, nil).URL

	r := verify(t, Options{Old: oldURL, New: newURL})
	p := pageByPath(t, r, "/big/")
	if p.Result != Warn || p.Reason != "size 20480 → 23552 bytes (+15%)" {
		t.Fatalf("size drift %+v", p)
	}
	if r.CutoverAllowed || r.AcceptedWarnings || r.Verdict != "CUTOVER LOCKED: 1 warning(s) to review; rerun with --accept-warnings once a person has checked them" {
		t.Fatalf("warning did not lock the gate: %q", r.Verdict)
	}

	r = verify(t, Options{Old: oldURL, New: newURL, AcceptWarnings: true})
	if !r.CutoverAllowed || !r.AcceptedWarnings || !strings.HasPrefix(r.Verdict, "CUTOVER ALLOWED WITH 1 ACCEPTED WARNING(S): ") {
		t.Fatalf("accepted warning: %v %q", r.CutoverAllowed, r.Verdict)
	}
	raw, err := json.Marshal(r)
	if err != nil || !strings.Contains(string(raw), `"accepted_warnings":true`) {
		t.Fatalf("acceptance not recorded: %v %s", err, raw)
	}

	failing := drift.clone()
	failing["/contact/"] = page{status: http.StatusNotFound, ctype: htmlType, body: "gone"}
	r = verify(t, Options{Old: oldURL, New: serve(t, failing, nil).URL, AcceptWarnings: true})
	if r.CutoverAllowed || r.Verdict != "CUTOVER LOCKED: 1 failed check(s)" {
		t.Fatalf("failure passed with accepted warnings: %q", r.Verdict)
	}
}

func TestSizeTolerance(t *testing.T) {
	tol := sizeTolerance{percent: DefaultSizeTolerancePercent, floor: DefaultSizeToleranceBytes}
	cases := []struct {
		old, new int64
		want     Result
	}{
		{0, 0, Pass},
		{0, 1, Fail},
		{1229, 512, Fail}, // a 1.2 KiB page replaced by a 0.5 KiB one
		{1229, 1229 + 307, Pass},
		{1229, 1229 + 308, Fail}, // small pages have no warning band
		{4000, 4900, Pass},
		{4000, 5100, Fail},
		{8192, 8192 + 2048, Pass},
		{8192, 8192 + 2049, Fail},
		{20480, 20480 + 2048, Pass},
		{20480, 20480 - 2048, Pass},
		{20480, 20480 + 4096, Warn},
		{20480, 20480 - 5120, Warn},
		{20480, 20480 + 5121, Fail},
		{100000, 110000, Pass},
		{100000, 110001, Warn},
		{100000, 125000, Warn},
		{100000, 125001, Fail},
		{100000, 0, Fail},
	}
	for _, c := range cases {
		if got := compareSize(c.old, c.new, tol); got != c.want {
			t.Errorf("compareSize(%d, %d) = %s, want %s", c.old, c.new, got, c.want)
		}
	}
	huge := Response{Status: 200, ContentType: "text/html", Bytes: 2 << 20, Truncated: true}
	if result, _, reason := judgePage(huge, huge, tol); result != Warn || !strings.Contains(reason, "read limit") {
		t.Fatalf("truncated body: %s %s", result, reason)
	}
}

func TestTruncatedBodyIsAWarning(t *testing.T) {
	big := site{"/": {ctype: htmlType, body: padded("Home", 4096)}}
	tune := fastTuning
	tune.maxBody = 1024
	r, err := run(context.Background(), Options{Old: serve(t, big, nil).URL, New: serve(t, big, nil).URL}, tune)
	if err != nil {
		t.Fatal(err)
	}
	p := pageByPath(t, r, "/")
	if p.Result != Warn || !p.Old.Truncated || p.Old.Bytes != 1024 || p.Old.Title != "Home" || r.CutoverAllowed {
		t.Fatalf("truncated page %+v", p)
	}
}

func TestRedirectsCompareAcrossOrigins(t *testing.T) {
	old := site{
		"/":        {ctype: htmlType, body: htmlPage("Home", "/go", "/moved", "/away", "/secure")},
		"/go":      {status: http.StatusMovedPermanently, location: "http://{host}/target/"},
		"/moved":   {status: http.StatusFound, location: "/x"},
		"/away":    {status: http.StatusMovedPermanently, location: "https://elsewhere.example/"},
		"/secure":  {status: http.StatusMovedPermanently, location: "/secure/"},
		"/target/": {ctype: htmlType, body: htmlPage("Target")},
		"/secure/": {ctype: htmlType, body: htmlPage("Secure")},
	}
	copied := old.clone()
	copied["/go"] = page{status: http.StatusMovedPermanently, location: "/target/"}
	copied["/moved"] = page{status: http.StatusFound, location: "/y"}
	copied["/secure"] = page{status: http.StatusFound, location: "/secure/"}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, copied, nil).URL})
	if p := pageByPath(t, r, "/go"); p.Result != Pass || p.Old.Location != "/target/" || p.New.Location != "/target/" {
		t.Fatalf("own-host redirect did not compare equal: %+v", p)
	}
	if p := pageByPath(t, r, "/moved"); p.Result != Fail || p.Reason != "redirect /x → /y" {
		t.Fatalf("redirect change not caught: %+v", p)
	}
	if p := pageByPath(t, r, "/away"); p.Result != Pass || p.Old.Location != "https://elsewhere.example/" {
		t.Fatalf("external redirect %+v", p)
	}
	if p := pageByPath(t, r, "/secure"); p.Result != Fail || p.Reason != "status 301 → 302" {
		t.Fatalf("redirect status change %+v", p)
	}
	if p := pageByPath(t, r, "/target/"); p.Source != "redirect" || p.Result != Pass {
		t.Fatalf("redirect target not compared: %+v", p)
	}
}

func TestLocationNormalisation(t *testing.T) {
	oldOrigin, _ := parseOrigin("old", "https://example.com")
	newOrigin, _ := parseOrigin("new", "http://203.0.113.7:8080")
	cases := map[string]string{
		"https://example.com/b?x=1":         "/b?x=1",
		"http://203.0.113.7:8080/b":         "/b",
		"http://example.com/b":              "http://(site)/b",
		"https://EXAMPLE.com:443/b#top":     "/b#top",
		"https://user:pw@other.example/b":   "https://other.example/b",
		"https://example.com:8443/b":        "https://example.com:8443/b",
		"https://www.example.com/":          "https://www.example.com/",
		"http://203.0.113.7:8080":           "/",
		"https://203.0.113.7:8080/insecure": "https://203.0.113.7:8080/insecure",
	}
	for raw, want := range cases {
		loc, err := oldOrigin.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := normaliseLocation(loc, oldOrigin, newOrigin); got != want {
			t.Errorf("normaliseLocation(%s) = %s, want %s", raw, got, want)
		}
	}
}

func TestSitemapDiscovery(t *testing.T) {
	old := site{
		"/":                  {ctype: htmlType, body: htmlPage("Home")},
		"/sitemap.xml":       {status: http.StatusMovedPermanently, location: "/sitemap_index.xml"},
		"/sitemap_index.xml": {ctype: "application/xml", body: `<?xml version="1.0" encoding="UTF-8"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><sitemap><loc>http://{host}/sitemap-pages.xml</loc></sitemap><sitemap><loc>https://cdn.example/sitemap-x.xml</loc></sitemap></sitemapindex>`},
		"/sitemap-pages.xml": {ctype: "text/xml", body: "\xef\xbb\xbf" + `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc> http://{host}/hidden/ </loc></url><url><loc>https://other.example/nope/</loc></url><url><loc>http://{host}/logo.png</loc></url></urlset>`},
		"/wp-sitemap.xml":    {ctype: "application/xml", body: `<?xml version="1.0"?><urlset><url><loc>http://{host}/wp-page/</loc></url><url><loc>http://{host}/hidden/</loc></url></urlset>`},
		"/hidden/":           {ctype: htmlType, body: htmlPage("Hidden")},
		"/wp-page/":          {ctype: htmlType, body: htmlPage("WP page")},
	}
	newRec := &recorder{}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, old.clone(), newRec).URL})
	if got := paths(r); !reflect.DeepEqual(got, []string{"/", "/hidden/", "/wp-page/"}) {
		t.Fatalf("sitemap pages %v", got)
	}
	if r.Pages[1].Source != "sitemap" || r.Pages[2].Source != "sitemap" || len(r.Warnings) != 0 || !r.CutoverAllowed {
		t.Fatalf("sitemap report %+v %v %s", r.Pages, r.Warnings, r.Verdict)
	}
	for _, h := range newRec.list() {
		if strings.Contains(h.uri, "sitemap") {
			t.Fatalf("discovery touched the new site: %s", h.uri)
		}
	}
}

func TestBrokenSitemapIsAWarning(t *testing.T) {
	old := site{
		"/":               {ctype: htmlType, body: htmlPage("Home")},
		"/sitemap.xml":    {ctype: htmlType, body: "<!doctype html><title>Soft 404</title>"},
		"/wp-sitemap.xml": {ctype: "application/xml", body: `<?xml version="1.0"?><urlset><url><loc>`},
	}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, old.clone(), nil).URL})
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "/wp-sitemap.xml is not valid sitemap XML") || r.CutoverAllowed {
		t.Fatalf("warnings %v verdict %q", r.Warnings, r.Verdict)
	}
}

func TestPageLimitIsRespected(t *testing.T) {
	old := site{}
	links := []string{}
	for i := 1; i <= 30; i++ {
		p := "/p" + string(rune('a'+i%26)) + strings.Repeat("x", i) + "/"
		links = append(links, p)
		old[p] = page{ctype: htmlType, body: htmlPage("Page", "/deep"+p)}
	}
	old["/"] = page{ctype: htmlType, body: htmlPage("Home", links...)}
	oldRec, newRec := &recorder{}, &recorder{}
	r := verify(t, Options{Old: serve(t, old, oldRec).URL, New: serve(t, old.clone(), newRec).URL, PageLimit: 5})
	if len(r.Pages) != 5 || r.PageLimit != 5 {
		t.Fatalf("pages %d", len(r.Pages))
	}
	pageHits := 0
	for _, h := range oldRec.list() {
		if !strings.Contains(h.uri, "sitemap") {
			pageHits++
		}
	}
	if pageHits != 5 || len(newRec.list()) != 5 {
		t.Fatalf("requests beyond the limit: old %d new %d", pageHits, len(newRec.list()))
	}
	// Identical copies, but most of the 61-page site went uncompared: a warning, so
	// the gate stays closed until a person accepts it.
	if r.CutoverAllowed || !hasWarning(r, "page limit (5) was reached") {
		t.Fatalf("a crawl cut short by the limit left the gate open: %v %q", r.CutoverAllowed, r.Warnings)
	}
	small := verify(t, Options{Old: serve(t, old, &recorder{}).URL, New: serve(t, old.clone(), &recorder{}).URL, PageLimit: MaxPageLimit})
	if hasWarning(small, "page limit") || !small.CutoverAllowed {
		t.Fatalf("a crawl that ran out of pages before the limit was warned about: %q", small.Warnings)
	}
}

func hasWarning(r Report, fragment string) bool {
	for _, w := range r.Warnings {
		if strings.Contains(w, fragment) {
			return true
		}
	}
	return false
}

func TestDiscoveryOrderAndFilters(t *testing.T) {
	home := `<!doctype html><html><head><title>Home</title></head><body>
<a href="/list?page=1">1</a><a href="/list?page=2">2</a><a href="/list?page=3">3</a>
<a href="/img/logo.PNG">logo</a><a href="/doc#part">doc</a><a href="/doc">doc again</a>
<a rel="external nofollow" href="/nofollow/">no</a><a href="mailto:a@example.com">mail</a>
<a href="https://other.example/x">other</a><a href="http://user:pw@{host}/creds/">creds</a>
</body></html>`
	old := site{
		"/":            {ctype: htmlType, body: home},
		"/sitemap.xml": {ctype: "application/xml", body: `<urlset><url><loc>http://{host}/s1/</loc></url><url><loc>http://{host}/s2/</loc></url></urlset>`},
	}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, old.clone(), nil).URL, Paths: []string{"/extra/", "/"}})
	want := []string{"/", "/extra/", "/list?page=1", "/s1/", "/list?page=2", "/s2/", "/doc"}
	if got := paths(r); !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	sources := []string{}
	for _, p := range r.Pages {
		sources = append(sources, p.Source)
	}
	if !reflect.DeepEqual(sources, []string{"root", "path", "link", "sitemap", "link", "sitemap", "link"}) {
		t.Fatalf("sources %v", sources)
	}
}

func TestParseHTML(t *testing.T) {
	page, err := parseOrigin("old", "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	page = page.JoinPath("/blog/post/")
	doc := `<html><head><base href="/root/"><title> Fish &amp;  Chips </title></head><body>
<svg><title>icon</title></svg><a href="next">n</a><a href=" /abs ">a</a><a rel="NoFollow" href="/skip">s</a></body></html>`
	title, links := parseHTML([]byte(doc), page, true)
	if title != "Fish & Chips" {
		t.Fatalf("title %q", title)
	}
	got := []string{}
	for _, l := range links {
		got = append(got, l.String())
	}
	if !reflect.DeepEqual(got, []string{"https://example.com/root/next", "https://example.com/abs"}) {
		t.Fatalf("links %v", got)
	}
	if title, _ = parseHTML([]byte(`<svg><title>icon</title></svg><p>no head`), page, false); title != "" {
		t.Fatalf("svg title used as page title: %q", title)
	}
}

func TestProbesNewOpenIsCriticalAndListedFirst(t *testing.T) {
	old := baseSite()
	old["/private/"] = page{status: http.StatusUnauthorized, ctype: htmlType, body: "auth", header: map[string]string{"WWW-Authenticate": `Basic realm="Private"`}}
	old["/wp-config.php"] = page{status: http.StatusForbidden, ctype: htmlType, body: "denied"}
	old["/open.php"] = page{ctype: htmlType, body: "open"}
	copied := old.clone()
	copied["/private/"] = page{ctype: htmlType, body: htmlPage("Private files")}
	copied["/about/"] = page{status: http.StatusInternalServerError, ctype: htmlType, body: "error"}
	r := verify(t, Options{
		Old: serve(t, old, nil).URL, New: serve(t, copied, nil).URL,
		Probes: []Probe{{Path: "/wp-config.php", Kind: ProbeDeny}, {Path: "/open.php", Kind: ProbeDeny}, {Path: "/private/", Kind: ProbeAuth}, {Path: "/wp-config.php", Kind: ProbeDeny}},
	})
	if len(r.Probes) != 3 {
		t.Fatalf("duplicate probe not merged: %+v", r.Probes)
	}
	byPath := map[string]ProbeResult{}
	for _, p := range r.Probes {
		byPath[p.Path] = p
	}
	if p := byPath["/private/"]; p.Code != CodeNewOpen || !p.Critical || p.Result != Fail || p.OldStatus != 401 || p.NewStatus != 200 || p.OldAuthScheme != "basic" {
		t.Fatalf("new_open probe %+v", p)
	}
	if p := byPath["/wp-config.php"]; p.Code != CodeOK || p.Result != Pass || p.OldStatus != 403 || p.NewStatus != 403 {
		t.Fatalf("deny probe %+v", p)
	}
	if p := byPath["/open.php"]; p.Code != CodeOldNotClosed || p.Result != Fail || p.Critical {
		t.Fatalf("old_not_closed probe %+v", p)
	}
	if r.CutoverAllowed || r.Counts.Critical != 1 || r.Counts.ProbesFail != 2 || r.Counts.ProbesPass != 1 {
		t.Fatalf("gate %v counts %+v", r.CutoverAllowed, r.Counts)
	}
	lines := strings.Split(r.Text(), "\n")
	if !strings.HasPrefix(lines[0], "CRITICAL closed URL /private/ (auth) new_open: ") {
		t.Fatalf("new_open not listed first:\n%s", r.Text())
	}
	if lines[1] != "CUTOVER LOCKED: 3 failed check(s)" || !strings.HasPrefix(lines[2], "FAIL ") {
		t.Fatalf("text order:\n%s", r.Text())
	}
}

func TestProbeClassification(t *testing.T) {
	resp := func(status int, scheme string) Response { return Response{Status: status, AuthScheme: scheme} }
	cases := []struct {
		kind     ProbeKind
		old, new Response
		code     ProbeCode
		critical bool
	}{
		{ProbeAuth, resp(401, "basic"), resp(401, "basic"), CodeOK, false},
		{ProbeAuth, resp(401, "basic"), resp(302, ""), CodeNewOpen, true},
		{ProbeAuth, resp(403, ""), resp(200, ""), CodeNewOpen, true},
		{ProbeAuth, resp(403, ""), resp(403, ""), CodeOldUnexpectedStatus, false},
		{ProbeDeny, resp(404, ""), resp(404, ""), CodeOldUnexpectedStatus, false},
		{ProbeDeny, resp(301, ""), resp(301, ""), CodeOldNotClosed, false},
		{ProbeDeny, resp(403, ""), resp(404, ""), CodeNewDiffers, false},
		{ProbeAuth, resp(401, "basic"), resp(403, ""), CodeNewDiffers, false},
		{ProbeAuth, resp(401, "basic"), resp(401, "digest"), CodeAuthSchemeDiffers, false},
		{ProbeDeny, resp(403, ""), Response{Error: "connection refused"}, CodeRequestFailed, false},
		{ProbeAllow, resp(200, ""), resp(200, ""), CodeOK, false},
		{ProbeAllow, resp(200, ""), resp(403, ""), CodeNewDiffers, false},
		{ProbeAllow, resp(403, ""), resp(403, ""), CodeOldUnexpectedStatus, false},
		{ProbeAllow, resp(404, ""), resp(200, ""), CodeOldUnexpectedStatus, false},
	}
	for _, c := range cases {
		got := judgeProbe(Probe{Path: "/x", Kind: c.kind}, c.old, c.new)
		wantResult := Fail
		if c.code == CodeOK {
			wantResult = Pass
		}
		if got.Code != c.code || got.Critical != c.critical || got.Result != wantResult {
			t.Errorf("%s old %d new %d: got %s critical=%v %s", c.kind, c.old.Status, c.new.Status, got.Code, got.Critical, got.Result)
		}
	}
}

// lobby is closed to one address and office open to that one only, as
// the migration proof's staff site has them; the old server sees this
// server as 203.0.113.5, the copy sees it as 127.0.0.1.
var (
	lobby  = Probe{Path: "/lobby/", Kind: ProbeHosts, Hosts: HostsExcept, Networks: []string{"127.0.0.2/32"}}
	office = Probe{Path: "/office/", Kind: ProbeHosts, Hosts: HostsOnly, Networks: []string{"127.0.0.2/32"}}
)

func addressListSites() (old, copied site) {
	old = baseSite()
	old["/lobby/"] = page{ctype: htmlType, body: htmlPage("Lobby")}
	old["/office/"] = page{status: http.StatusForbidden, ctype: htmlType, body: "forbidden"}
	return old, old.clone()
}

// TestAddressListFoldersFollowTheirRule: each site must answer what the
// folder's rule gives the address that site sees verify come from. The
// statuses come from the rule, so a copy that closes an open folder, or
// opens a closed one, keeps the gate closed, and so does an old site that
// does not answer as its own rule says.
func TestAddressListFoldersFollowTheirRule(t *testing.T) {
	old, copied := addressListSites()
	opts := Options{Old: serve(t, old, nil).URL, New: serve(t, copied, nil).URL, Probes: []Probe{lobby, office}, OldClient: "203.0.113.5", NewClient: "127.0.0.1"}
	r := verify(t, opts)
	if !r.CutoverAllowed || r.Counts.ProbesPass != 2 || r.OldClient != "203.0.113.5" || r.NewClient != "127.0.0.1" {
		t.Fatalf("a copy that keeps both rules: %s %+v", r.Verdict, r.Probes)
	}
	for _, p := range r.Probes {
		if p.Message != "" {
			t.Errorf("a passing probe carries a message: %+v", p)
		}
	}
	if p := r.Probes[0]; p.ExpectedStatus != 200 || p.ExpectedNewStatus != 200 || p.Code != CodeOK {
		t.Fatalf("lobby %+v", p)
	}
	if p := r.Probes[1]; p.ExpectedStatus != 403 || p.ExpectedNewStatus != 403 || p.Code != CodeOK {
		t.Fatalf("office %+v", p)
	}

	// The copy closes /lobby/ to an address its rule lets in.
	copied["/lobby/"] = page{status: http.StatusForbidden, ctype: htmlType, body: "forbidden"}
	opts.New = serve(t, copied, nil).URL
	r = verify(t, opts)
	p := r.Probes[0]
	if r.CutoverAllowed || p.Code != CodeNewDiffers || p.Critical || p.NewStatus != 403 {
		t.Fatalf("a copy closing /lobby/: %s %+v", r.Verdict, p)
	}
	if !strings.HasPrefix(p.Message, "/lobby/ is closed to some addresses. The copy answered 403 (closed) to this server, where its rule gives 200 (open).") || !strings.HasSuffix(p.Message, ", then accept.") {
		t.Fatalf("message %q", p.Message)
	}
	if !strings.Contains(p.Reason, "127.0.0.1") || !strings.Contains(p.Reason, "127.0.0.2/32") {
		t.Fatalf("technical reason %q", p.Reason)
	}

	// The copy opens /office/ to an address its rule keeps out: critical.
	copied["/lobby/"] = old["/lobby/"]
	copied["/office/"] = page{ctype: htmlType, body: htmlPage("Office")}
	opts.New = serve(t, copied, nil).URL
	r = verify(t, opts)
	if p = r.Probes[1]; r.CutoverAllowed || p.Code != CodeNewOpen || !p.Critical || !strings.HasPrefix(r.Text(), "CRITICAL closed URL /office/ (hosts) new_open: ") {
		t.Fatalf("a copy opening /office/: %+v\n%s", p, r.Text())
	}

	// The old site answers otherwise than its rule gives this server: the
	// comparison proves nothing, so it fails.
	copied["/office/"] = old["/office/"]
	old["/lobby/"] = page{status: http.StatusForbidden, ctype: htmlType, body: "forbidden"}
	opts.Old, opts.New = serve(t, old, nil).URL, serve(t, copied, nil).URL
	r = verify(t, opts)
	if p = r.Probes[0]; r.CutoverAllowed || p.Code != CodeOldUnexpectedStatus || !strings.Contains(p.Message, "Check /lobby/ from an address it allows, then accept.") {
		t.Fatalf("an old site against its rule: %+v", p)
	}
}

// TestAddressListFoldersNeedBothAddresses: without the address the old
// server sees, or a single valid one, nothing can be expected of it and the
// gate stays closed, whatever both sites answer.
func TestAddressListFoldersNeedBothAddresses(t *testing.T) {
	old, copied := addressListSites()
	oldURL, newURL := serve(t, old, nil).URL, serve(t, copied, nil).URL
	for _, clients := range [][2]string{{"", "127.0.0.1"}, {"203.0.113.5 198.51.100.7", "127.0.0.1"}, {"::ffff:203.0.113.5", "127.0.0.1"}, {"fe80::1%eth0", "127.0.0.1"}, {"203.0.113.0/24", "127.0.0.1"}, {"203.0.113.5", ""}} {
		r := verify(t, Options{Old: oldURL, New: newURL, Probes: []Probe{lobby}, OldClient: clients[0], NewClient: clients[1]})
		p := r.Probes[0]
		if r.CutoverAllowed || p.Result != Fail || p.Code != CodeClientUnknown {
			t.Fatalf("clients %q: %s %+v", clients, r.Verdict, p)
		}
		if !strings.HasPrefix(p.Message, "/lobby/ is closed to some addresses. ") || !strings.HasSuffix(p.Message, ", then accept.") {
			t.Fatalf("message %q", p.Message)
		}
	}
}

func TestHostsStatusComesFromTheRule(t *testing.T) {
	inside, outside := netip.MustParseAddr("192.0.2.7"), netip.MustParseAddr("198.51.100.7")
	v6 := netip.MustParseAddr("2001:db8::7")
	list := []string{"192.0.2.0/24", "2001:db8::/32"}
	cases := []struct {
		p      Probe
		client netip.Addr
		want   int
	}{
		{Probe{Hosts: HostsOnly, Networks: list}, inside, 200},
		{Probe{Hosts: HostsOnly, Networks: list}, outside, 403},
		{Probe{Hosts: HostsOnly, Networks: list}, v6, 200},
		{Probe{Hosts: HostsOnly, Networks: list, Realm: true}, inside, 401},
		{Probe{Hosts: HostsOnly, Networks: list, Realm: true}, outside, 403},
		{Probe{Hosts: HostsExcept, Networks: list}, inside, 403},
		{Probe{Hosts: HostsExcept, Networks: list}, outside, 200},
		{Probe{Hosts: HostsExcept, Networks: list, Realm: true}, outside, 401},
		{Probe{Hosts: HostsExcept, Networks: []string{"192.0.2.0/24"}}, v6, 200},
	}
	for _, c := range cases {
		if got := hostsStatus(c.p, c.client); got != c.want {
			t.Errorf("%s %v realm=%v for %s: %d, want %d", c.p.Hosts, c.p.Networks, c.p.Realm, c.client, got, c.want)
		}
	}
}

func TestClosedCrawledPageOpenOnNewIsCritical(t *testing.T) {
	old := baseSite()
	old["/"] = page{ctype: htmlType, body: htmlPage("Home", "/members/")}
	old["/members/"] = page{status: http.StatusForbidden, ctype: htmlType, body: "forbidden"}
	copied := old.clone()
	copied["/members/"] = page{ctype: htmlType, body: htmlPage("Members")}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, copied, nil).URL})
	p := pageByPath(t, r, "/members/")
	if p.Result != Fail || !p.Critical || r.CutoverAllowed {
		t.Fatalf("closed page %+v", p)
	}
	if !strings.HasPrefix(r.Text(), "CRITICAL page /members/: closed on the old site (403) but open on the new site (200)\n") {
		t.Fatalf("critical page not first:\n%s", r.Text())
	}
}

func TestConnectToOverrideSendsSiteHost(t *testing.T) {
	newRec := &recorder{}
	newSrv := serve(t, baseSite(), newRec)
	addr := newSrv.Listener.Addr().String()
	r := verify(t, Options{Old: serve(t, baseSite(), nil).URL, New: "http://shop.example.test", NewConnect: addr})
	if !r.CutoverAllowed || r.NewConnect != addr || r.NewOrigin != "http://shop.example.test" {
		t.Fatalf("connect-to run: %s %+v", r.Verdict, r.Pages)
	}
	hits := newRec.list()
	if len(hits) != 3 {
		t.Fatalf("new hits %+v", hits)
	}
	for _, h := range hits {
		if h.host != "shop.example.test" {
			t.Fatalf("Host header %q", h.host)
		}
	}
	if !strings.Contains(r.Text(), "New site: http://shop.example.test connecting to "+addr) {
		t.Fatalf("text:\n%s", r.Text())
	}
}

func TestConnectToTLSVerifiesTheSiteHostname(t *testing.T) {
	newRec := &recorder{}
	newSrv := httptest.NewUnstartedServer(handler(baseSite(), newRec))
	newSrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	newSrv.StartTLS()
	t.Cleanup(newSrv.Close)
	addr := newSrv.Listener.Addr().String()
	oldURL := serve(t, baseSite(), nil).URL
	roots := x509.NewCertPool()
	roots.AddCert(newSrv.Certificate())
	trusted := fastTuning
	trusted.roots = roots

	// The test certificate is issued for example.com.
	r, err := run(context.Background(), Options{Old: oldURL, New: "https://example.com", NewConnect: addr}, trusted)
	if err != nil {
		t.Fatal(err)
	}
	if !r.CutoverAllowed || len(r.Warnings) != 0 {
		t.Fatalf("verified TLS run: %s\n%s", r.Verdict, r.Text())
	}
	for _, h := range newRec.list() {
		if h.sni != "example.com" || h.host != "example.com" {
			t.Fatalf("SNI %q Host %q", h.sni, h.host)
		}
	}

	r, err = run(context.Background(), Options{Old: oldURL, New: "https://wrong.example", NewConnect: addr}, trusted)
	if err != nil {
		t.Fatal(err)
	}
	if r.CutoverAllowed || !strings.Contains(r.Pages[0].Reason, "new site request failed") || !strings.Contains(r.Pages[0].Reason, "certificate") {
		t.Fatalf("hostname mismatch accepted: %+v", r.Pages[0])
	}

	r = verify(t, Options{Old: oldURL, New: "https://example.com", NewConnect: addr})
	if r.CutoverAllowed || !strings.Contains(r.Pages[0].Reason, "certificate") {
		t.Fatalf("untrusted certificate accepted by default: %+v", r.Pages[0])
	}

	r = verify(t, Options{Old: oldURL, New: "https://example.com", NewConnect: addr, InsecureNewTLS: true})
	if !r.InsecureNewTLS || len(r.Warnings) != 1 || r.Warnings[0] != insecureNewTLSWarning || r.Counts.PagesPass != 3 || r.CutoverAllowed {
		t.Fatalf("insecure TLS run: %v %s %+v", r.Warnings, r.Verdict, r.Counts)
	}
	if !strings.Contains(r.Text(), "WARN "+insecureNewTLSWarning) {
		t.Fatalf("insecure TLS warning line missing:\n%s", r.Text())
	}
	r = verify(t, Options{Old: oldURL, New: "https://example.com", NewConnect: addr, InsecureNewTLS: true, AcceptWarnings: true})
	if !r.CutoverAllowed {
		t.Fatalf("accepted insecure TLS warning: %s", r.Verdict)
	}
}

func TestCancellationStopsTheRun(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	hang := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	oldSrv := httptest.NewServer(hang)
	defer oldSrv.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		cancel()
	}()
	began := time.Now()
	r, err := run(ctx, Options{Old: oldSrv.URL, New: serve(t, baseSite(), nil).URL}, fastTuning)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled run returned %v", err)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if r.Verdict != "" || r.Pages != nil {
		t.Fatalf("cancelled run returned a report: %+v", r)
	}
}

func TestCredentialURLsAreRejected(t *testing.T) {
	secret := "hidden-value-7"
	for _, opts := range []Options{
		{Old: "http://user:" + secret + "@127.0.0.1:1", New: "http://127.0.0.1:2"},
		{Old: "http://127.0.0.1:1", New: "https://admin:" + secret + "@example.com"},
		{Old: "http://user:" + secret + "@[bad", New: "http://127.0.0.1:2"},
	} {
		_, err := Run(context.Background(), opts)
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("credential URL: %v", err)
		}
	}
	_, err := Run(context.Background(), Options{Old: "http://user:" + secret + "@127.0.0.1:1", New: "http://127.0.0.1:2"})
	if !strings.Contains(err.Error(), "must not contain credentials") {
		t.Fatalf("unclear credential error: %v", err)
	}
}

func TestOptionValidation(t *testing.T) {
	cases := map[string]Options{
		"same origin without connect": {Old: "https://example.com", New: "https://EXAMPLE.com:443/"},
		"origin with path":            {Old: "https://example.com/blog", New: "https://new.example"},
		"origin with query":           {Old: "https://example.com", New: "https://new.example?x=1"},
		"ftp origin":                  {Old: "ftp://example.com", New: "https://new.example"},
		"page limit too high":         {Old: "https://example.com", New: "https://new.example", PageLimit: MaxPageLimit + 1},
		"negative page limit":         {Old: "https://example.com", New: "https://new.example", PageLimit: -1},
		"paths do not fit":            {Old: "https://example.com", New: "https://new.example", PageLimit: 2, Paths: []string{"/a", "/b"}},
		"relative path":               {Old: "https://example.com", New: "https://new.example", Paths: []string{"a"}},
		"protocol-relative path":      {Old: "https://example.com", New: "https://new.example", Paths: []string{"//evil.example/"}},
		"bad probe kind":              {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x", Kind: "open"}}},
		"conflicting probe kinds":     {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x", Kind: ProbeAuth}, {Path: "/x", Kind: ProbeDeny}}},
		"probe with fragment":         {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x#y", Kind: ProbeAuth}}},
		"hosts probe without a list":  {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeHosts, Hosts: HostsOnly}}},
		"hosts probe without a kind":  {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeHosts, Networks: []string{"192.0.2.0/24"}}}},
		"hosts probe with host bits":  {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeHosts, Hosts: HostsOnly, Networks: []string{"192.0.2.1/24"}}}},
		"hosts probe with a name":     {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeHosts, Hosts: HostsOnly, Networks: []string{"office.example"}}}},
		"deny probe with a list":      {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeDeny, Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}}}},
		"auth probe with a realm":     {Old: "https://example.com", New: "https://new.example", Probes: []Probe{{Path: "/x/", Kind: ProbeAuth, Realm: true}}},
		"bad connect":                 {Old: "https://example.com", New: "https://example.com", NewConnect: "203.0.113.5"},
		"tolerance too wide":          {Old: "https://example.com", New: "https://new.example", SizeTolerancePercent: 30},
	}
	for name, opts := range cases {
		if _, err := opts.validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	cfg, err := Options{Old: "https://example.com", New: "https://example.com", NewConnect: "[2001:db8::1]:443", PageLimit: 2, Paths: []string{"/a", "/a", "/"}}.validate()
	if err != nil || cfg.newConnect != "[2001:db8::1]:443" || !reflect.DeepEqual(cfg.paths, []string{"/a"}) || cfg.tolerance != (sizeTolerance{10, 2048}) {
		t.Fatalf("valid options rejected: %v %+v", err, cfg)
	}
}

// The checks below were written for the first version of this package and
// ported to the current one; each pins a behaviour the gate relies on.

func TestContentTypeDifferenceFails(t *testing.T) {
	old := baseSite()
	old["/about/"] = page{ctype: "application/json; charset=utf-8", body: `{"ok":true}`}
	copied := old.clone()
	copied["/about/"] = page{ctype: "text/plain", body: `{"ok":true}`}
	// A charset parameter alone is not a media type change.
	copied["/contact/"] = page{ctype: "text/html", body: htmlPage("Contact", "/")}
	r := verify(t, Options{Old: serve(t, old, nil).URL, New: serve(t, copied, nil).URL})
	if p := pageByPath(t, r, "/about/"); p.Result != Fail || p.Reason != "content type application/json → text/plain" {
		t.Fatalf("media type change was not a failure: %+v", p)
	}
	if p := pageByPath(t, r, "/contact/"); p.Result != Pass {
		t.Fatalf("charset-only change failed: %+v", p)
	}
}

func TestUnreachableNewCopyFails(t *testing.T) {
	// Start the old site first so it cannot reuse the closed port.
	old := serve(t, baseSite(), nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	// A copy nothing answers for is a failing report, not an error: the
	// operator sees which side failed.
	r := verify(t, Options{Old: old.URL, New: closed, Probes: []Probe{{Path: "/about/", Kind: ProbeDeny}}})
	if r.CutoverAllowed || r.Counts.PagesFail != 3 || r.Counts.PagesPass != 0 || r.Counts.PagesCompared != 0 || r.Verdict != "CUTOVER LOCKED: 4 failed check(s)" {
		t.Fatalf("unreachable copy did not fail every check: %s %+v", r.Verdict, r.Counts)
	}
	if home := pageByPath(t, r, "/"); !strings.HasPrefix(home.Reason, "new site request failed: ") || home.New.Error == "" || home.New.Status != 0 {
		t.Fatalf("request failure is not explained: %+v", home)
	}
	if p := r.Probes[0]; p.Code != CodeRequestFailed || p.Result != Fail || p.Critical {
		t.Fatalf("probe against an unreachable copy: %+v", p)
	}
}

// A copy that never answers, or stops in the middle of a page, fails that
// page within the request timeout instead of holding the run.
func TestSlowResponseIsAFailureNotAHang(t *testing.T) {
	release := make(chan struct{})
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/about/" {
			w.Header().Set("Content-Type", htmlType)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "<!doctype html><html><head><title>About us</title>")
			w.(http.Flusher).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	// Cleanups run last first: the handlers are released before Close waits for them.
	t.Cleanup(stalled.Close)
	t.Cleanup(func() { close(release) })
	tune := fastTuning
	tune.requestTimeout = 300 * time.Millisecond
	began := time.Now()
	r, err := run(context.Background(), Options{Old: serve(t, baseSite(), nil).URL, New: stalled.URL}, tune)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("a stalled copy held the run for %s", elapsed)
	}
	if r.CutoverAllowed || r.Counts.PagesFail != 3 {
		t.Fatalf("stalled copy did not fail every page: %s %+v", r.Verdict, r.Counts)
	}
	if home := pageByPath(t, r, "/"); !strings.HasPrefix(home.Reason, "new site request failed: ") {
		t.Fatalf("no answer is not a failure: %+v", home)
	}
	if about := pageByPath(t, r, "/about/"); !strings.HasPrefix(about.Reason, "new site request failed: reading body: ") || about.New.Status != http.StatusOK {
		t.Fatalf("a body that stops is not a failure: %+v", about)
	}
	// Too slow is not different: the counts say so, whatever Go calls it.
	if r.Counts.PagesTimedOut != 3 {
		t.Fatalf("slow pages are not named as slow: %+v %+v", r.Counts, r.Pages)
	}
}

// A site that does not work, or that answers something else, is not a slow one.
func TestOnlyALateAnswerCountsAsTimedOut(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	r, err := run(context.Background(), Options{Old: serve(t, baseSite(), nil).URL, New: url, Probes: []Probe{{Path: "/backup.sql", Kind: ProbeDeny}}}, fastTuning)
	if err != nil {
		t.Fatal(err)
	}
	if r.Counts.PagesFail == 0 || r.Counts.ProbesFail != 1 || r.Counts.PagesTimedOut != 0 || r.Counts.ProbesTimedOut != 0 {
		t.Fatalf("a refused connection: %s %+v", r.Verdict, r.Counts)
	}
	late := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(late.Close)
	tune := fastTuning
	tune.requestTimeout = 200 * time.Millisecond
	closed := baseSite()
	closed["/backup.sql"] = page{status: http.StatusForbidden}
	r, err = run(context.Background(), Options{Old: serve(t, closed, nil).URL, New: late.URL, Probes: []Probe{{Path: "/backup.sql", Kind: ProbeDeny}}}, tune)
	if err != nil {
		t.Fatal(err)
	}
	if r.Counts.ProbesFail != 1 || r.Counts.ProbesTimedOut != 1 || r.CutoverAllowed {
		t.Fatalf("a closed URL that did not answer: %s %+v %+v", r.Verdict, r.Counts, r.Probes)
	}
}

// One side that is late says nothing against the other. Another failure, an
// error or a wrong answer of the side that did answer, or an answer that
// differs before the late body, is known, and is not called slow.
func TestLateIsCountedOnlyWhenNothingElseIsKnown(t *testing.T) {
	html := func(status int) Response { return Response{Status: status, ContentType: "text/html"} }
	ok, none, gone := html(200), Response{Error: "timeout", TimedOut: true}, Response{Error: "connection refused"}
	body := func(r Response) Response { r.Error, r.TimedOut = "reading body: timeout", true; return r }
	for _, c := range []struct {
		was, now Response
		want     bool
	}{{ok, none, true}, {none, ok, true}, {none, none, true}, {ok, body(ok), true}, {none, gone, false}, {gone, none, false}, {ok, gone, false}, {ok, ok, false},
		{ok, body(html(500)), false}, {none, html(500), false}, {none, html(404), false}, {html(404), none, true}, {ok, body(Response{Status: 200, ContentType: "text/plain"}), false}} {
		if got := latePage(c.was, c.now); got != c.want {
			t.Errorf("page %+v beside %+v: %v", c.was, c.now, got)
		}
	}
	for _, c := range []struct {
		was, now Response
		want     bool
	}{{none, html(403), true}, {html(403), none, true}, {none, none, true}, {none, ok, false}, {ok, none, false}, {none, gone, false}} {
		if r := judgeProbe(Probe{Path: "/backup.sql", Kind: ProbeDeny}, c.was, c.now); r.Result != Fail || r.TimedOut != c.want {
			t.Errorf("closed URL %+v beside %+v: %+v", c.was, c.now, r)
		}
	}
	// What the copy did answer is in the line.
	if r := judgeProbe(Probe{Path: "/backup.sql", Kind: ProbeDeny}, none, ok); !strings.HasSuffix(r.Reason, "(the new site answered 200)") {
		t.Errorf("a file the copy serves: %q", r.Reason)
	}
	office := netip.MustParseAddr("192.0.2.7")
	hosts := Probe{Path: "/office/", Kind: ProbeHosts, Hosts: HostsOnly, Networks: []string{"192.0.2.0/24"}}
	if r := judgeHosts(hosts, ok, none, office, office); r.Result != Fail || !r.TimedOut {
		t.Errorf("a folder open to some addresses that did not answer: %+v", r)
	}
	if r := judgeHosts(hosts, none, ok, office, netip.MustParseAddr("127.0.0.1")); r.TimedOut {
		t.Errorf("a folder the copy opens to all: %+v", r)
	}
	// A firewall that drops this server's packets is not a slow page.
	if timedOut(&net.OpError{Op: "dial", Err: context.DeadlineExceeded}) || !timedOut(&net.OpError{Op: "read", Err: context.DeadlineExceeded}) {
		t.Error("no connection is called slow, or a late answer is not")
	}
}

// A probe needs only the status and headers, so a copy that wrongly serves a
// protected file does not have it downloaded.
func TestProbesLeaveTheProtectedBodyUnread(t *testing.T) {
	leftEarly := make(chan bool, 2)
	dump := func() http.Handler {
		pages := handler(baseSite(), nil)
		chunk := strings.Repeat("INSERT INTO users VALUES ('admin', 'hash');\n", 1024)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/backup.sql" {
				pages.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/sql")
			w.WriteHeader(http.StatusOK)
			// About 45 MB if read to the end.
			for range 1000 {
				if _, err := io.WriteString(w, chunk); err != nil {
					leftEarly <- true
					return
				}
				w.(http.Flusher).Flush()
			}
			leftEarly <- false
		})
	}
	oldSrv, newSrv := httptest.NewServer(dump()), httptest.NewServer(dump())
	t.Cleanup(oldSrv.Close)
	t.Cleanup(newSrv.Close)
	r := verify(t, Options{Old: oldSrv.URL, New: newSrv.URL, Probes: []Probe{{Path: "/backup.sql", Kind: ProbeDeny}}})
	if p := r.Probes[0]; p.Code != CodeOldNotClosed || p.OldStatus != 200 || p.NewStatus != 200 {
		t.Fatalf("probe status was not read from the headers: %+v", p)
	}
	for range 2 {
		select {
		case early := <-leftEarly:
			if !early {
				t.Fatal("a probe read a protected body to the end")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a probe is still reading a protected body")
		}
	}
}

// Request starts to one host are at least the delay apart, so a comparison
// does not hammer the old server.
func TestRequestsToOneHostArePaced(t *testing.T) {
	const delay = 30 * time.Millisecond
	var mu sync.Mutex
	starts := map[string][]time.Time{}
	timed := func(name string) *httptest.Server {
		pages := handler(baseSite(), nil)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			starts[name] = append(starts[name], time.Now())
			mu.Unlock()
			pages.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	oldSrv, newSrv := timed("old"), timed("new")
	tune := fastTuning
	tune.delay = delay
	begin := time.Now()
	if _, err := run(context.Background(), Options{Old: oldSrv.URL, New: newSrv.URL}, tune); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	// Two sitemap lookups and three pages on the old site, three pages on the copy.
	if len(starts["old"]) != 5 || len(starts["new"]) != 3 {
		t.Fatalf("requests: old %d, new %d", len(starts["old"]), len(starts["new"]))
	}
	// A start is only ever delayed past its slot, never early, so the sorted
	// arrivals bound the pacing from below and a loaded machine cannot break
	// the bound. The gap between two arrivals can shrink when the earlier one
	// is held up, so it is not asserted.
	for name, times := range starts {
		slices.SortFunc(times, time.Time.Compare)
		for i, at := range times {
			if earliest := begin.Add(time.Duration(i) * delay); at.Before(earliest) {
				t.Fatalf("%s: request %d arrived %s after the run began, before the %s that a %s delay allows", name, i+1, at.Sub(begin), earliest.Sub(begin), delay)
			}
		}
	}
}

// A page title is quoted in its reason, so an escape sequence in it cannot
// reach the terminal that prints the text report, nor split its lines, which
// the panel reads one by one.
func TestTitleEscapesStayQuotedInTheText(t *testing.T) {
	copied := baseSite()
	copied["/about/"] = page{ctype: htmlType, body: htmlPage("About\x1b[2J\x1b[31m us\rCUTOVER ALLOWED", "/")}
	r := verify(t, Options{Old: serve(t, baseSite(), nil).URL, New: serve(t, copied, nil).URL})
	if p := pageByPath(t, r, "/about/"); p.Result != Fail {
		t.Fatalf("title change was not a failure: %+v", p)
	}
	text := r.Text()
	if strings.ContainsFunc(text, func(c rune) bool { return c != '\n' && (c < 0x20 || c == 0x7f) }) {
		t.Fatalf("a control character from a page title reached the text report: %q", text)
	}
	if !strings.Contains(text, `FAIL page /about/: title differs: "About us" → "About\x1b[2J\x1b[31m us CUTOVER ALLOWED"`) || strings.Count("\n"+text, "\nCUTOVER") != 1 {
		t.Fatalf("text report:\n%s", text)
	}
}

// A home page that redirects where verify does not follow leaves the
// site's pages uncompared, so the gate must not open on that redirect
// alone: a person checks the address and accepts the warning.
func TestHomeRedirectVerifyDoesNotFollowIsAWarning(t *testing.T) {
	old := site{"/": {status: http.StatusMovedPermanently, location: "https://www.elsewhere.example/start?from=old#top"}}
	opts := Options{Old: serve(t, old, nil).URL, New: serve(t, old.clone(), nil).URL}
	r := verify(t, opts)
	if len(r.Pages) != 1 || r.Pages[0].Result != Pass {
		t.Fatalf("matching redirects did not compare equal: %+v", r.Pages)
	}
	const want = "the old site's home page redirects to https://www.elsewhere.example/start?from=old#top, which verify does not follow, so the pages there were not compared"
	if r.CutoverAllowed || r.Counts.Warnings != 1 || !hasWarning(r, want) {
		t.Fatalf("an off-site home redirect opened the gate: %s %v", r.Verdict, r.Warnings)
	}
	if !strings.Contains(r.Text(), "\nWARN "+want+"\n") {
		t.Fatalf("text report:\n%s", r.Text())
	}
	opts.AcceptWarnings = true
	if r = verify(t, opts); !r.CutoverAllowed {
		t.Fatalf("an accepted home redirect warning kept the gate locked: %s", r.Verdict)
	}

	// A home page that redirects within the site is followed and compared.
	inside := site{"/": {status: http.StatusFound, location: "/en/"}, "/en/": {ctype: htmlType, body: htmlPage("Home")}}
	r = verify(t, Options{Old: serve(t, inside, nil).URL, New: serve(t, inside.clone(), nil).URL})
	if !r.CutoverAllowed || len(r.Warnings) != 0 || !reflect.DeepEqual(paths(r), []string{"/", "/en/"}) {
		t.Fatalf("a home redirect within the site: %s %v %v", r.Verdict, r.Warnings, paths(r))
	}
}

func TestHomeRedirectTargets(t *testing.T) {
	origin := mustParse(t, "http://example.com")
	for location, leaves := range map[string]bool{
		"http://example.com/en/":        false,
		"http://EXAMPLE.com:80/":        false,
		"https://example.com/":          true, // the other scheme is not requested
		"https://www.example.com/":      true,
		"http://example.com:8080/":      true,
		"http://user:pw@other.example/": true,
	} {
		got := homeRedirectNotFollowed(mustParse(t, location), origin)
		if (got != nil) != leaves {
			t.Errorf("%s: not followed %v, want %v", location, got != nil, leaves)
		}
		if got != nil && got.User != nil {
			t.Errorf("%s: credentials kept in %s", location, got)
		}
	}
	if homeRedirectNotFollowed(nil, origin) != nil {
		t.Error("a home page that does not redirect was reported")
	}
}

func mustParse(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// namedSites starts one server answering http and one answering https,
// each serving sites keyed "scheme://host" by the request's scheme and
// Host, as one server with name-based virtual hosts does. An unknown name
// answers 421. It returns both addresses and the https certificate, which
// names example.com and *.example.com.
func namedSites(t *testing.T, sites map[string]site, rec *recorder) (string, string, *x509.Certificate) {
	t.Helper()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "http://"
		if r.TLS != nil {
			scheme = "https://"
		}
		s, ok := sites[scheme+strings.ToLower(r.Host)]
		if !ok {
			w.WriteHeader(http.StatusMisdirectedRequest)
			return
		}
		handler(s, rec).ServeHTTP(w, r)
	})
	plain := httptest.NewServer(h)
	t.Cleanup(plain.Close)
	secure := httptest.NewUnstartedServer(h)
	secure.Config.ErrorLog = log.New(io.Discard, "", 0)
	secure.StartTLS()
	t.Cleanup(secure.Close)
	return plain.Listener.Addr().String(), secure.Listener.Addr().String(), secure.Certificate()
}

// twinTuning serves old and copy by name: example.com and www.example.com
// on ports 80 and 443 reach the old server, copy.test on 80 and 443 the
// copy, which a run reaches with NewConnect "copy.test:80" or ":443".
func twinTuning(t *testing.T, old, copy map[string]site) (tuning, *recorder, *recorder) {
	t.Helper()
	oldRec, newRec := &recorder{}, &recorder{}
	oldPlain, oldTLS, cert := namedSites(t, old, oldRec)
	newPlain, newTLS, _ := namedSites(t, copy, newRec)
	tune := fastTuning
	tune.roots = x509.NewCertPool()
	tune.roots.AddCert(cert)
	tune.hosts = map[string]string{
		"example.com:80": oldPlain, "www.example.com:80": oldPlain,
		"example.com:443": oldTLS, "www.example.com:443": oldTLS,
		"copy.test:80": newPlain, "copy.test:443": newTLS,
	}
	return tune, oldRec, newRec
}

func cloneSites(sites map[string]site) map[string]site {
	c := map[string]site{}
	for k, s := range sites {
		c[k] = s.clone()
	}
	return c
}

func runTuned(t *testing.T, opts Options, tune tuning) Report {
	t.Helper()
	r, err := run(context.Background(), opts, tune)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func moved(to string) site {
	return site{"/": {status: http.StatusMovedPermanently, location: to}}
}

// hosts lists "scheme://host" for each request a side received, in order,
// without repeats.
func hosts(rec *recorder) []string {
	out := []string{}
	for _, h := range rec.list() {
		u := "http://" + h.host
		if h.sni != "" {
			u = "https://" + h.host
		}
		if len(out) == 0 || out[len(out)-1] != u {
			out = append(out, u)
		}
	}
	return out
}

func TestHomeRedirectToTheSameSiteIsFollowedOnce(t *testing.T) {
	for _, tc := range []struct {
		name, old, to, connect    string
		followed, followedConnect string
	}{
		{"bare to www", "http://example.com", "http://www.example.com/", "copy.test:80", "http://www.example.com", "copy.test:80"},
		{"www to bare over https", "https://www.example.com", "https://example.com/", "copy.test:443", "https://example.com", "copy.test:443"},
		{"http to https", "http://example.com", "https://example.com/", "copy.test:80", "https://example.com", "copy.test:443"},
		{"http to https on www", "http://example.com", "https://www.example.com/", "copy.test:80", "https://www.example.com", "copy.test:443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := map[string]site{tc.old: moved(tc.to), tc.followed: baseSite()}
			tune, oldRec, newRec := twinTuning(t, old, cloneSites(old))
			r := runTuned(t, Options{Old: tc.old, New: tc.old, NewConnect: tc.connect}, tune)
			if !r.CutoverAllowed || len(r.Warnings) != 0 {
				t.Fatalf("a followed home redirect: %s %v\n%s", r.Verdict, r.Warnings, r.Text())
			}
			if r.OldOrigin != tc.old || r.NewOrigin != tc.old || r.NewConnect != tc.connect || r.FollowedOrigin != tc.followed || r.FollowedConnect != tc.followedConnect {
				t.Fatalf("origins: old %s new %s via %s, followed %s via %s", r.OldOrigin, r.NewOrigin, r.NewConnect, r.FollowedOrigin, r.FollowedConnect)
			}
			want := []string{tc.old + "/", "/", "/about/", "/contact/"}
			if !reflect.DeepEqual(paths(r), want) {
				t.Fatalf("pages %v, want %v", paths(r), want)
			}
			// The requested home page is compared too: the copy must send
			// visitors where the old site does.
			if home := r.Pages[0]; home.Source != "followed" || home.Result != Pass || home.Old.Status != http.StatusMovedPermanently || home.New.Location != home.Old.Location {
				t.Fatalf("requested home page: %+v", home)
			}
			// One hop: the old site is asked once at the requested name, and
			// the copy answers under the followed name through the
			// followed connect address.
			for name, rec := range map[string]*recorder{"old": oldRec, "copy": newRec} {
				if got := hosts(rec); !reflect.DeepEqual(got, []string{tc.old, tc.followed}) {
					t.Fatalf("%s site was asked at %v", name, got)
				}
			}
			for _, h := range newRec.list()[1:] {
				if want := strings.TrimPrefix(strings.TrimPrefix(tc.followed, "https://"), "http://"); h.host != want || (h.sni != "" && h.sni != want) {
					t.Fatalf("copy request Host %q SNI %q, want %s", h.host, h.sni, want)
				}
			}
			text := r.Text()
			if !strings.Contains(text, "\nCompared at: "+tc.followed+", where the old site's home page redirects") {
				t.Fatalf("text report:\n%s", text)
			}
			if tc.followedConnect != tc.connect && !strings.Contains(text, "new site connecting to "+tc.followedConnect) {
				t.Fatalf("followed connect address missing:\n%s", text)
			}
		})
	}
}

func TestFollowedHomeRedirectStillComparesTheCopy(t *testing.T) {
	old := map[string]site{"http://example.com": moved("https://www.example.com/"), "https://www.example.com": baseSite()}

	// A copy that does not send http visitors to https.
	copy := cloneSites(old)
	copy["http://example.com"] = baseSite()
	tune, _, _ := twinTuning(t, old, copy)
	r := runTuned(t, Options{Old: "http://example.com", New: "http://example.com", NewConnect: "copy.test:80"}, tune)
	if home := r.Pages[0]; r.CutoverAllowed || home.Result != Fail || !strings.Contains(home.Reason, "status 301 → 200") {
		t.Fatalf("a copy that does not redirect: %s %+v", r.Verdict, home)
	}
	if r.Counts.PagesPass != 3 {
		t.Fatalf("pages at the followed origin: %+v", r.Counts)
	}

	// A copy that does not answer for www.example.com.
	copy = cloneSites(old)
	delete(copy, "https://www.example.com")
	tune, _, _ = twinTuning(t, old, copy)
	r = runTuned(t, Options{Old: "http://example.com", New: "http://example.com", NewConnect: "copy.test:80"}, tune)
	if r.CutoverAllowed || pageByPath(t, r, "/").Result != Fail || !strings.Contains(pageByPath(t, r, "/").Reason, "status 200 → 421") {
		t.Fatalf("a copy without the www name: %s\n%s", r.Verdict, r.Text())
	}

	// A copy that does not answer https, as one whose certificate was not
	// copied may not: following to https compares it there and fails.
	tune, _, _ = twinTuning(t, old, cloneSites(old))
	tune.hosts["copy.test:443"] = tune.hosts["copy.test:80"]
	r = runTuned(t, Options{Old: "http://example.com", New: "http://example.com", NewConnect: "copy.test:80"}, tune)
	if home := pageByPath(t, r, "/"); r.CutoverAllowed || r.FollowedConnect != "copy.test:443" || home.Result != Fail || !strings.Contains(home.Reason, "new site request failed") {
		t.Fatalf("a copy without https: %s\n%s", r.Verdict, r.Text())
	}
}

func TestHomeRedirectIsNotFollowedTwice(t *testing.T) {
	old := map[string]site{
		"http://example.com":      moved("https://example.com/"),
		"https://example.com":     moved("https://www.example.com/"),
		"https://www.example.com": baseSite(),
	}
	tune, oldRec, _ := twinTuning(t, old, cloneSites(old))
	r := runTuned(t, Options{Old: "http://example.com", New: "http://example.com", NewConnect: "copy.test:80"}, tune)
	const want = "the old site's home page redirects a second time, from https://example.com/ to https://www.example.com/; verify follows one redirect, so the pages there were not compared"
	if r.CutoverAllowed || r.Counts.Warnings != 1 || !hasWarning(r, want) || r.FollowedOrigin != "https://example.com" {
		t.Fatalf("a second home redirect: %s %v followed %q", r.Verdict, r.Warnings, r.FollowedOrigin)
	}
	for _, h := range oldRec.list() {
		if h.host == "www.example.com" {
			t.Fatalf("verify followed a second redirect: %+v", h)
		}
	}
}

func TestHomeRedirectsVerifyDoesNotFollow(t *testing.T) {
	for _, tc := range []struct{ name, old, to, connect string }{
		{"another host", "http://example.com", "http://shop.example.net/", "copy.test:80"},
		{"https to http", "https://example.com", "http://example.com/", "copy.test:443"},
		{"https to http on www", "https://example.com", "http://www.example.com/", "copy.test:443"},
		{"another port", "http://example.com", "http://www.example.com:8080/", "copy.test:80"},
		{"https with the copy off port 80", "http://example.com", "https://example.com/", "copy.test:8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := map[string]site{tc.old: moved(tc.to)}
			tune, oldRec, _ := twinTuning(t, old, cloneSites(old))
			tune.hosts["copy.test:8080"] = tune.hosts["copy.test:80"]
			r := runTuned(t, Options{Old: tc.old, New: tc.old, NewConnect: tc.connect}, tune)
			if r.CutoverAllowed || r.FollowedOrigin != "" || !hasWarning(r, "which verify does not follow") {
				t.Fatalf("%s: %s followed %q %v", tc.to, r.Verdict, r.FollowedOrigin, r.Warnings)
			}
			if got := hosts(oldRec); !reflect.DeepEqual(got, []string{tc.old}) {
				t.Fatalf("old site asked at %v", got)
			}
		})
	}
}

func TestFollowTarget(t *testing.T) {
	for _, tc := range []struct {
		origin, location, connect string
		followed, followedConnect string
	}{
		{"http://example.com", "http://www.example.com/", "127.0.0.1:80", "http://www.example.com", "127.0.0.1:80"},
		{"http://www.example.com", "http://example.com/shop/?a=1#top", "127.0.0.1:80", "http://example.com", "127.0.0.1:80"},
		{"http://example.com", "http://WWW.Example.com:80/", "127.0.0.1:80", "http://www.example.com", "127.0.0.1:80"},
		{"http://example.com:8080", "http://www.example.com:8080/", "127.0.0.1:8080", "http://www.example.com:8080", "127.0.0.1:8080"},
		{"http://example.com", "https://example.com/", "127.0.0.1:80", "https://example.com", "127.0.0.1:443"},
		{"http://example.com", "https://www.example.com:443/", "[::1]:80", "https://www.example.com", "[::1]:443"},
		{"http://example.com", "https://example.com/", "copy.test:80", "https://example.com", "copy.test:443"},
		{"http://[::1]", "https://[::1]/", "[::1]:80", "https://[::1]", "[::1]:443"},
		{"http://[::1]:8080", "http://[::1]:8080/", "[::1]:8080", "", ""},
		// Not followed.
		{"http://example.com", "http://example.com/en/", "127.0.0.1:80", "", ""},
		{"http://example.com", "http://example.com:8080/", "127.0.0.1:80", "", ""},
		{"http://example.com", "http://www.example.com:8080/", "127.0.0.1:80", "", ""},
		{"http://example.com", "http://shop.example.com/", "127.0.0.1:80", "", ""},
		{"http://example.com", "http://www.www.example.com/", "127.0.0.1:80", "", ""},
		{"http://www.example.com", "http://www.www.example.com/", "127.0.0.1:80", "", ""},
		{"http://example.com", "http://user@www.example.com/", "127.0.0.1:80", "", ""},
		{"https://example.com", "http://example.com/", "127.0.0.1:443", "", ""},
		{"https://example.com", "http://www.example.com/", "127.0.0.1:443", "", ""},
		{"http://example.com", "https://example.com/", "127.0.0.1:8080", "", ""},
		{"http://example.com:8080", "https://example.com/", "127.0.0.1:8080", "", ""},
		{"http://example.com", "https://example.com:8443/", "127.0.0.1:80", "", ""},
		{"http://example.com", "ftp://www.example.com/", "127.0.0.1:80", "", ""},
		{"http://203.0.113.5", "http://www.203.0.113.5/", "127.0.0.1:80", "", ""},
		{"http://www.com", "http://com/", "127.0.0.1:80", "", ""},
	} {
		got, connect, ok := followTarget(mustParse(t, tc.location), mustParse(t, tc.origin), tc.connect)
		if ok != (tc.followed != "") {
			t.Errorf("%s from %s via %s: followed %v", tc.location, tc.origin, tc.connect, ok)
			continue
		}
		if ok && (got.String() != tc.followed || connect != tc.followedConnect) {
			t.Errorf("%s from %s via %s: %s via %s, want %s via %s", tc.location, tc.origin, tc.connect, got, connect, tc.followed, tc.followedConnect)
		}
	}
	if _, _, ok := followTarget(nil, mustParse(t, "http://example.com"), "127.0.0.1:80"); ok {
		t.Error("a home page that does not redirect was followed")
	}
}
