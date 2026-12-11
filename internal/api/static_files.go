package api

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// hashedCache is for the files under assets/: Vite names each after a hash
// of its content, so a new build has new names and a browser may keep these
// for a year without asking again. index.html names them and keeps the
// handler's no-store, because it also carries this server's meta tag.
const hashedCache = "public, max-age=31536000, immutable"

// textTypes are the text formats in a built panel and the Content-Type each
// goes out with. Only these are compressed: images and fonts are compressed
// already, and gzip would only make them bigger.
//
// The type is set here, not looked up, because Go's mime package lets the
// host's own mime.types override its built-in table. AlmaLinux 9's
// /etc/mime.types (from mailcap, which httpd installs) says
// application/javascript for .js, so the same panel sent its scripts with a
// different type on each server. These are Go's built-in values;
// text/javascript is the type RFC 9239 names for scripts.
var textTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".svg":  "image/svg+xml",
	".json": "application/json",
}

// staticFiles serves the panel's own built files (Options.UI). On Slow 3G
// the uncompressed scripts took most of a first paint, so text files go out
// gzip-compressed when the browser accepts it, from one copy made on the
// first request rather than on every one.
type staticFiles struct {
	fsys fs.FS
	mu   sync.Mutex
	gz   map[string]*gzipCopy
}

// gzipCopy is one version of a file, compressed once. A file replaced in
// place (another size or time) gets a new copy.
type gzipCopy struct {
	once    sync.Once
	size    int64
	modTime time.Time
	data    []byte // nil when gzip would not make the file smaller
	failed  bool
}

func newStaticFiles(fsys fs.FS) *staticFiles {
	return &staticFiles{fsys: fsys, gz: map[string]*gzipCopy{}}
}

// serve answers a GET or HEAD for name, a path in fsys that info describes.
func (s *staticFiles) serve(w http.ResponseWriter, r *http.Request, name string, info fs.FileInfo) {
	if !info.Mode().IsRegular() {
		s.plain(w, r, name)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", hashedCache)
	}
	ctype, text := textTypes[strings.ToLower(path.Ext(name))]
	if !text {
		s.plain(w, r, name)
		return
	}
	// ServeContent and FileServer keep a Content-Type already set, and drop
	// it from a 304.
	w.Header().Set("Content-Type", ctype)
	w.Header().Add("Vary", "Accept-Encoding")
	// A range counts bytes of the file as it is on disk, so a Range request
	// gets the plain file, which http.FileServer cuts correctly.
	if r.Header.Get("Range") != "" || !acceptsGzip(r.Header.Values("Accept-Encoding")) {
		s.plain(w, r, name)
		return
	}
	data := s.compressed(name, info)
	if data == nil {
		s.plain(w, r, name)
		return
	}
	// ServeContent answers HEAD and If-Modified-Since, and sets the length
	// of the gzip bytes.
	http.ServeContent(gzipEncoded{w}, r, name, info.ModTime(), bytes.NewReader(data))
}

func (s *staticFiles) plain(w http.ResponseWriter, r *http.Request, name string) {
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + name
	http.FileServer(http.FS(s.fsys)).ServeHTTP(w, r2)
}

// compressed returns the gzip bytes of this version of name, or nil to send
// the file plain.
func (s *staticFiles) compressed(name string, info fs.FileInfo) []byte {
	s.mu.Lock()
	c := s.gz[name]
	if c == nil || c.size != info.Size() || !c.modTime.Equal(info.ModTime()) {
		c = &gzipCopy{size: info.Size(), modTime: info.ModTime()}
		s.gz[name] = c
	}
	s.mu.Unlock()
	c.once.Do(func() { c.data, c.failed = gzipFile(s.fsys, name, c.size) })
	if c.failed {
		// Not kept, so the next request tries again.
		s.mu.Lock()
		if s.gz[name] == c {
			delete(s.gz, name)
		}
		s.mu.Unlock()
	}
	return c.data
}

// gzipFile compresses name at the best level, as it is done once. It
// reports failed when the file could not be read whole at the size its
// Stat gave, as while a new build is copied over it.
func gzipFile(fsys fs.FS, name string, size int64) (data []byte, failed bool) {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil || int64(len(raw)) != size {
		return nil, true
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, true
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, true
	}
	if err := zw.Close(); err != nil {
		return nil, true
	}
	if buf.Len() >= len(raw) {
		return nil, false
	}
	return buf.Bytes(), false
}

// gzipEncoded marks ServeContent's 200 as gzip. Setting Content-Encoding
// only then lets ServeContent set Content-Length (it leaves it out once
// Content-Encoding is set), and keeps it off a 304 or 412, which has no body.
type gzipEncoded struct{ http.ResponseWriter }

func (g gzipEncoded) WriteHeader(code int) {
	if code == http.StatusOK {
		g.Header().Set("Content-Encoding", "gzip")
	}
	g.ResponseWriter.WriteHeader(code)
}

// acceptsGzip reports whether Accept-Encoding allows gzip: named (or as
// x-gzip) with a q-value above zero, or covered by "*" when it is not named.
// A q-value that does not parse counts as zero.
func acceptsGzip(values []string) bool {
	star := false
	for _, v := range values {
		for _, item := range strings.Split(v, ",") {
			coding, params, _ := strings.Cut(item, ";")
			q := 1.0
			for _, p := range strings.Split(params, ";") {
				key, value, ok := strings.Cut(p, "=")
				if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
					continue
				}
				f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil {
					f = 0
				}
				q = f
			}
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip", "x-gzip":
				return q > 0
			case "*":
				star = q > 0
			}
		}
	}
	return star
}
