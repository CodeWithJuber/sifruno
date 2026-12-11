package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

const immutable = "public, max-age=31536000, immutable"

// countingFS counts the opens of each file, so a test can see that a file is
// compressed once and not on every request. Stat is not counted.
type countingFS struct {
	fstest.MapFS
	mu    sync.Mutex
	opens map[string]int
}

func (c *countingFS) Open(name string) (fs.File, error) {
	c.mu.Lock()
	c.opens[name]++
	c.mu.Unlock()
	return c.MapFS.Open(name)
}

func (c *countingFS) ReadFile(name string) ([]byte, error) {
	c.mu.Lock()
	c.opens[name]++
	c.mu.Unlock()
	return c.MapFS.ReadFile(name)
}

func (c *countingFS) Stat(name string) (fs.FileInfo, error) { return fs.Stat(c.MapFS, name) }

func (c *countingFS) count(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.opens[name]
}

// A built panel in miniature: a hashed script and stylesheet under assets/,
// an image that is already compressed, and a logo outside assets/.
func staticFS() (*countingFS, []byte, []byte) {
	script := bytes.Repeat([]byte("export function render(){return document.createElement('div')}\n"), 200)
	style := bytes.Repeat([]byte(".card{border:1px solid var(--border)}\n"), 200)
	logo := bytes.Repeat([]byte(`<path d="M0 0h24v24H0z"/>`), 100)
	when := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	return &countingFS{opens: map[string]int{}, MapFS: fstest.MapFS{
		"index.html":                  {Data: []byte("<html><head><title>Sifruno</title></head><body></body></html>"), ModTime: when},
		"assets/index-AbC123.js":      {Data: script, ModTime: when},
		"assets/index-DeF456.css":     {Data: style, ModTime: when},
		"assets/photo-GhI789.png":     {Data: bytes.Repeat([]byte{0x89, 'P', 'N', 'G'}, 400), ModTime: when},
		"brand/logos/sifruno.svg":     {Data: logo, ModTime: when},
		"brand/fonts/inter-400.woff2": {Data: bytes.Repeat([]byte{1, 2, 3}, 400), ModTime: when},
	}}, script, style
}

func staticRequest(h http.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8080"+path, nil)
	r.Host = "127.0.0.1:8080"
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("body is not gzip: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip body does not decompress: %v", err)
	}
	return out
}

func varies(w *httptest.ResponseRecorder) bool {
	for _, v := range w.Header().Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "Accept-Encoding") {
				return true
			}
		}
	}
	return false
}

func TestStaticGzipWhenAccepted(t *testing.T) {
	ui, script, style := staticFS()
	h := New(Options{UI: ui})
	for path, want := range map[string][]byte{"/assets/index-AbC123.js": script, "/assets/index-DeF456.css": style} {
		w := staticRequest(h, http.MethodGet, path, "Accept-Encoding", "br, gzip, deflate")
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" || !varies(w) {
			t.Fatalf("%s: code %d, encoding %q, vary %q", path, w.Code, w.Header().Get("Content-Encoding"), w.Header().Values("Vary"))
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) || w.Body.Len() >= len(want)/4 {
			t.Fatalf("%s: Content-Length %q for %d gzip bytes of %d", path, w.Header().Get("Content-Length"), w.Body.Len(), len(want))
		}
		if !bytes.Equal(gunzip(t, w.Body.Bytes()), want) {
			t.Fatalf("%s: gzip body is not the file", path)
		}
		if w.Header().Get("Cache-Control") != immutable {
			t.Fatalf("%s: Cache-Control %q", path, w.Header().Get("Cache-Control"))
		}
	}
	js := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", "gzip")
	if ct := js.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("script served as %q", ct)
	}
	css := staticRequest(h, http.MethodGet, "/assets/index-DeF456.css", "Accept-Encoding", "gzip")
	if ct := css.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("stylesheet served as %q", ct)
	}
	// An SVG outside assets/ is compressed too, but its name has no hash, so
	// it keeps the panel's no-store.
	svg := staticRequest(h, http.MethodGet, "/brand/logos/sifruno.svg", "Accept-Encoding", "gzip")
	if svg.Header().Get("Content-Encoding") != "gzip" || svg.Header().Get("Cache-Control") != "no-store" || !varies(svg) {
		t.Fatalf("logo: encoding %q, Cache-Control %q", svg.Header().Get("Content-Encoding"), svg.Header().Get("Cache-Control"))
	}
}

// The host's mime.types must not change the panel's types. AlmaLinux 9's
// /etc/mime.types (mailcap 2.1.49) says application/javascript for js, and
// Go's mime package takes the host's types over its own; this sets the same
// line, and one for svg, for the test, and puts the old ones back.
func TestStaticTypesDoNotFollowTheHostsMimeTypes(t *testing.T) {
	for ext, host := range map[string]string{".js": "application/javascript", ".svg": "image/svg"} {
		before := mime.TypeByExtension(ext)
		if err := mime.AddExtensionType(ext, host); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { mime.AddExtensionType(ext, before) })
		if got := mime.TypeByExtension(ext); got != host {
			t.Fatalf("%s: the host's type did not take: %q", ext, got)
		}
	}
	ui, _, _ := staticFS()
	h := New(Options{UI: ui})
	for _, c := range []struct {
		path, want string
		headers    []string
	}{
		{"/assets/index-AbC123.js", "text/javascript; charset=utf-8", []string{"Accept-Encoding", "gzip"}},
		{"/assets/index-AbC123.js", "text/javascript; charset=utf-8", nil},
		{"/assets/index-AbC123.js", "text/javascript; charset=utf-8", []string{"Accept-Encoding", "gzip", "Range", "bytes=0-9"}},
		{"/assets/index-DeF456.css", "text/css; charset=utf-8", []string{"Accept-Encoding", "gzip"}},
		{"/assets/index-DeF456.css", "text/css; charset=utf-8", nil},
		{"/brand/logos/sifruno.svg", "image/svg+xml", []string{"Accept-Encoding", "gzip"}},
	} {
		w := staticRequest(h, http.MethodGet, c.path, c.headers...)
		if w.Code != http.StatusOK && w.Code != http.StatusPartialContent {
			t.Fatalf("%s %v: code %d", c.path, c.headers, w.Code)
		}
		if got := w.Header().Get("Content-Type"); got != c.want {
			t.Fatalf("%s %v: Content-Type %q, want %q", c.path, c.headers, got, c.want)
		}
	}
	// A 304 has no body, so no type.
	when := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Format(http.TimeFormat)
	w := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", "gzip", "If-Modified-Since", when)
	if w.Code != http.StatusNotModified || w.Header().Get("Content-Type") != "" {
		t.Fatalf("304: code %d, Content-Type %q", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestStaticPlainWhenGzipNotAccepted(t *testing.T) {
	ui, script, _ := staticFS()
	h := New(Options{UI: ui})
	for _, accept := range []string{"", "identity", "gzip;q=0", "br", "deflate, gzip; q=0.0"} {
		w := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", accept)
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), script) {
			t.Fatalf("Accept-Encoding %q: code %d, encoding %q, %d bytes", accept, w.Code, w.Header().Get("Content-Encoding"), w.Body.Len())
		}
		if !varies(w) || w.Header().Get("Cache-Control") != immutable || w.Header().Get("Content-Length") != strconv.Itoa(len(script)) {
			t.Fatalf("Accept-Encoding %q: vary %q, Cache-Control %q, length %q", accept, w.Header().Values("Vary"), w.Header().Get("Cache-Control"), w.Header().Get("Content-Length"))
		}
	}
	for _, accept := range []string{"*", "GZIP", "x-gzip", "gzip;q=0.5"} {
		w := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", accept)
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Accept-Encoding %q: served plain", accept)
		}
	}
	// Already compressed formats are sent as they are.
	for _, path := range []string{"/assets/photo-GhI789.png", "/brand/fonts/inter-400.woff2"} {
		w := staticRequest(h, http.MethodGet, path, "Accept-Encoding", "gzip")
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s: code %d, encoding %q", path, w.Code, w.Header().Get("Content-Encoding"))
		}
	}
	if png := staticRequest(h, http.MethodGet, "/assets/photo-GhI789.png"); png.Header().Get("Cache-Control") != immutable {
		t.Fatalf("hashed image: Cache-Control %q", png.Header().Get("Cache-Control"))
	}
}

func TestStaticHeadMatchesGet(t *testing.T) {
	ui, script, _ := staticFS()
	h := New(Options{UI: ui})
	for _, accept := range []string{"gzip", ""} {
		get := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", accept)
		head := staticRequest(h, http.MethodHead, "/assets/index-AbC123.js", "Accept-Encoding", accept)
		if head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Fatalf("HEAD (%q): code %d, %d body bytes", accept, head.Code, head.Body.Len())
		}
		for _, k := range []string{"Content-Encoding", "Content-Length", "Content-Type", "Cache-Control", "Vary", "Last-Modified"} {
			if head.Header().Get(k) != get.Header().Get(k) {
				t.Fatalf("HEAD (%q) %s %q, GET %q", accept, k, head.Header().Get(k), get.Header().Get(k))
			}
		}
	}
	head := staticRequest(h, http.MethodHead, "/assets/index-AbC123.js")
	if head.Header().Get("Content-Length") != strconv.Itoa(len(script)) {
		t.Fatalf("plain HEAD length %q", head.Header().Get("Content-Length"))
	}
}

func TestStaticRangeServesThePlainFile(t *testing.T) {
	ui, script, _ := staticFS()
	h := New(Options{UI: ui})
	w := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", "gzip", "Range", "bytes=10-19")
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("range: code %d, encoding %q", w.Code, w.Header().Get("Content-Encoding"))
	}
	if !bytes.Equal(w.Body.Bytes(), script[10:20]) || w.Header().Get("Content-Range") != "bytes 10-19/"+strconv.Itoa(len(script)) {
		t.Fatalf("range: body %q, Content-Range %q", w.Body.String(), w.Header().Get("Content-Range"))
	}
	if !varies(w) || w.Header().Get("Cache-Control") != immutable {
		t.Fatalf("range: vary %q, Cache-Control %q", w.Header().Values("Vary"), w.Header().Get("Cache-Control"))
	}
}

func TestStaticIndexKeepsRevalidating(t *testing.T) {
	ui, _, _ := staticFS()
	port := uint16(8086)
	h := New(Options{UI: ui, SitePreviewPort: &port})
	for _, path := range []string{"/", "/index.html", "/websites", "/websites/sites/7/files"} {
		w := staticRequest(h, http.MethodGet, path, "Accept-Encoding", "gzip")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `<meta name="sifruno-sites-port" content="8086">`) {
			t.Fatalf("%s: code %d, body %q", path, w.Code, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s: Cache-Control %q, encoding %q", path, w.Header().Get("Cache-Control"), w.Header().Get("Content-Encoding"))
		}
	}
	// API answers are not part of this: no gzip, still no-store.
	api := staticRequest(h, http.MethodGet, "/api/v1/nothing-here", "Accept-Encoding", "gzip")
	if api.Header().Get("Content-Encoding") != "" || api.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("API: encoding %q, Cache-Control %q", api.Header().Get("Content-Encoding"), api.Header().Get("Cache-Control"))
	}
}

func TestStaticMissingFile(t *testing.T) {
	ui, _, _ := staticFS()
	h := New(Options{UI: ui})
	for _, path := range []string{"/assets/index-Gone99.js", "/brand/logos/gone.svg", "/assets/index-AbC123.js/x", "/assets", "/assets/.hidden.js"} {
		w := staticRequest(h, http.MethodGet, path, "Accept-Encoding", "gzip")
		if w.Code != http.StatusNotFound && w.Code != http.StatusMovedPermanently {
			t.Fatalf("%s: code %d", path, w.Code)
		}
		if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Cache-Control") == immutable {
			t.Fatalf("%s: encoding %q, Cache-Control %q", path, w.Header().Get("Content-Encoding"), w.Header().Get("Cache-Control"))
		}
	}
}

func TestStaticCompressesOnceAndFollowsChanges(t *testing.T) {
	ui, script, _ := staticFS()
	h := New(Options{UI: ui})
	const name = "assets/index-AbC123.js"
	for i := 0; i < 5; i++ {
		if w := staticRequest(h, http.MethodGet, "/"+name, "Accept-Encoding", "gzip"); !bytes.Equal(gunzip(t, w.Body.Bytes()), script) {
			t.Fatal("gzip body is not the file")
		}
	}
	if n := ui.count(name); n != 1 {
		t.Fatalf("five gzip requests opened the file %d times, want 1", n)
	}
	// A conditional request for the same version answers 304 with no body.
	since := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Format(http.TimeFormat)
	if w := staticRequest(h, http.MethodGet, "/"+name, "Accept-Encoding", "gzip", "If-Modified-Since", since); w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("conditional: code %d, %d bytes, encoding %q", w.Code, w.Body.Len(), w.Header().Get("Content-Encoding"))
	}
	// A file replaced in place (same name, new time) is compressed again.
	changed := append(bytes.Repeat([]byte("// v2\n"), 300), script...)
	ui.MapFS[name] = &fstest.MapFile{Data: changed, ModTime: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}
	if w := staticRequest(h, http.MethodGet, "/"+name, "Accept-Encoding", "gzip"); !bytes.Equal(gunzip(t, w.Body.Bytes()), changed) {
		t.Fatal("a changed file was served from the old gzip copy")
	}
	if n := ui.count(name); n != 2 {
		t.Fatalf("the changed file was opened %d times in all, want 2", n)
	}
}

func TestStaticGzipConcurrentFirstRequests(t *testing.T) {
	ui, script, _ := staticFS()
	h := New(Options{UI: ui})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := staticRequest(h, http.MethodGet, "/assets/index-AbC123.js", "Accept-Encoding", "gzip")
			zr, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Error(err)
				return
			}
			if got, _ := io.ReadAll(zr); !bytes.Equal(got, script) {
				t.Error("gzip body is not the file")
			}
		}()
	}
	wg.Wait()
	if n := ui.count("assets/index-AbC123.js"); n != 1 {
		t.Fatalf("16 first requests opened the file %d times, want 1", n)
	}
}
