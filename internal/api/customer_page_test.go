package api

import (
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// A username may have dots, and its page opens from its address all the
// same; anything else with a dot that is no file stays a 404.
func TestACustomersPageOpensWithADotInTheUsername(t *testing.T) {
	h := New(Options{UI: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html><head></head></html>")}}})
	for path, want := range map[string]int{
		"/customers/logins/bakery":     200,
		"/customers/logins/bakery.co":  200,
		"/customers/logins/bakery.ali": 200,
		"/customers/logins/.git":       404,
		"/customers/logins/a/b.js":     404,
		"/customers/plans":             200,
		"/customers/app.js":            404,
		"/assets/app.js":               404,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://127.0.0.1:8080"+path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
