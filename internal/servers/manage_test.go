package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testSite = "0123456789abcdef0123456789abcdef"

func managedAt(address string) Managed {
	return Managed{View: View{Address: address}, Token: manageTestToken}
}

func TestManageSendsOnlyItsFixedRequests(t *testing.T) {
	var asked []string
	site := `{"account_id":"` + testSite + `","domain":"example.com","state":"suspended","revision":4,"suspension":{"reason":"Invoice\n1042"},"suspension_warning":"Look <b>there</b>"}`
	job := `{"job":{"id":"` + testSite + `","domain":"example.com","state":"succeeded","steps":[{"title":"Turn on HTTPS","state":"new","message":"m"}],"result":{"url":"https://example.com/","admin_url":"javascript:1","account_id":"../x"}}}`
	c, at := panel(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		if r.Header.Get("Authorization") != "Bearer "+manageTestToken || r.Header.Get("Cookie") != "" {
			t.Errorf("headers: %v", r.Header)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/wordpress"):
			w.WriteHeader(202)
			_, _ = w.Write([]byte(job))
		case strings.Contains(r.URL.Path, "/jobs/"):
			_, _ = w.Write([]byte(job))
		case strings.HasSuffix(r.URL.Path, "/sites"):
			_, _ = fmt.Fprintf(w, `{"sites":[{"domain":"<img>"},%s]}`, site)
		default:
			_, _ = w.Write([]byte(site))
		}
	})
	ctx, m := context.Background(), managedAt(at)
	if got, r := c.ReadSite(ctx, m, testSite); r != nil || got.Revision != 4 || got.Reason != "Invoice 1042" {
		t.Errorf("read: %+v %+v", got, r)
	}
	if got, warning, r := c.SetSiteState(ctx, m, testSite, "suspended", "Invoice 1042", 3); r != nil || got.State != "suspended" || warning != "Look <b>there</b>" {
		t.Errorf("state: %+v %q %+v", got, warning, r)
	}
	if _, _, r := c.SetSiteState(ctx, m, testSite, "suspended", "", 3); r != nil {
		t.Errorf("state, no reason: %+v", r)
	}
	if got, r := c.FindSite(ctx, m, "example.com"); r != nil || got == nil || got.ID != testSite {
		t.Errorf("find: %+v %+v", got, r)
	}
	if got, r := c.FindSite(ctx, m, "other.example.com"); r != nil || got != nil {
		t.Errorf("find another: %+v %+v", got, r)
	}
	if got, r := c.CreateWordPress(ctx, m, NewWordPress{Domain: "example.com", Title: "T", AdminUser: "u", AdminEmail: "e@example.com", Password: "p", PHPVersion: "8.3"}); r != nil || got.ID != testSite {
		t.Errorf("create: %+v %+v", got, r)
	}
	if got, r := c.ReadJob(ctx, m, testSite); r != nil || got.State != "succeeded" || !got.HTTPS || got.Made != "" || got.Steps[0].State != "pending" {
		t.Errorf("job: %+v %+v", got, r)
	}
	want := []string{
		"GET /api/v1/websites/sites/" + testSite + " ",
		"POST /api/v1/websites/sites/" + testSite + `/state {"expected_revision":3,"reason":"Invoice 1042","state":"suspended"}`,
		"POST /api/v1/websites/sites/" + testSite + `/state {"expected_revision":3,"state":"suspended"}`,
		"GET /api/v1/websites/sites ", "GET /api/v1/websites/sites ",
		`POST /api/v1/websites/wordpress {"admin_email":"e@example.com","admin_password":"p","admin_user":"u","domain":"example.com","php_version":"8.3","title":"T"}`,
		"GET /api/v1/websites/jobs/" + testSite + " ",
	}
	if strings.Join(asked, "\n") != strings.Join(want, "\n") {
		t.Errorf("asked:\n%s", strings.Join(asked, "\n"))
	}

	// A value that is not one of its kind is never sent.
	asked = nil
	for _, id := range []string{"", "../look", testSite + "/delete", strings.ToUpper(testSite), testSite + "?x=1"} {
		_, a := c.ReadSite(ctx, m, id)
		_, _, b := c.SetSiteState(ctx, m, id, "active", "", 1)
		_, d := c.ReadJob(ctx, m, id)
		if a == nil || b == nil || d == nil || b.Unknown {
			t.Errorf("%q was sent", id)
		}
	}
	for _, domain := range []string{"", "example", "EXAMPLE.com", "example.com/x", "a b.example.com"} {
		_, a := c.FindSite(ctx, m, domain)
		_, b := c.CreateWordPress(ctx, m, NewWordPress{Domain: domain})
		if a == nil || b == nil || b.Unknown {
			t.Errorf("%q was sent", domain)
		}
	}
	if _, _, r := c.SetSiteState(ctx, m, testSite, "deleted", "", 1); r == nil {
		t.Error("another state was sent")
	}
	if len(asked) != 0 {
		t.Errorf("sent: %v", asked)
	}
}

// panelError is an error answer as a panel writes it.
func panelError(status int, detail string) string {
	body, _ := json.Marshal(map[string]any{"title": http.StatusText(status), "status": status, "detail": detail})
	return string(body)
}

// That server's own failure: what it says is shown. A new website is then not
// being made; whether a website was changed stays not known.
func TestAPanelsOwnFailureIsHeard(t *testing.T) {
	const words = "The database server is not answering, so no website was started."
	for name, c := range map[string]struct {
		status                 int
		body                   string
		create, change, looked string // the kind of refusal
		said                   bool
	}{
		"its own 503":         {503, panelError(503, words), "refused", "unknown", "failed", true},
		"its own 500":         {500, panelError(500, words), "unknown", "unknown", "failed", true},
		"a 503 in front":      {503, "<html>", "unknown", "unknown", "answer", false},
		"another JSON":        {503, `{"detail":"` + words + `"}`, "unknown", "unknown", "answer", false},
		"another's title":     {503, `{"title":"Error 1200","status":503,"detail":"` + words + `"}`, "unknown", "unknown", "answer", false},
		"another status":      {502, panelError(503, words), "unknown", "unknown", "answer", false},
		"a token in its text": {503, panelError(503, manageTestToken), "refused", "unknown", "failed", false},
	} {
		client, at := panel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		ctx, m := context.Background(), managedAt(at)
		_, create := client.CreateWordPress(ctx, m, NewWordPress{Domain: "example.com"})
		_, _, change := client.SetSiteState(ctx, m, testSite, "suspended", "", 1)
		_, looked := client.ReadSite(ctx, m, testSite)
		_, card := client.Ask(ctx, at, manageTestToken)
		if create.Kind != c.create || create.Unknown != (c.create == "unknown") || change.Kind != c.change || looked.Kind != c.looked || card.Kind != c.looked {
			t.Errorf("%s: %+v %+v %+v %+v", name, create, change, looked, card)
		}
		// What is in front may soon let the panel answer again.
		if looked.Later != (c.looked == "answer") || create.Later || change.Later {
			t.Errorf("%s: later %v %v %v", name, looked.Later, create.Later, change.Later)
		}
		for what, why := range map[string]string{"create": create.Why, "change": change.Why, "read": looked.Why, "card": card.Why} {
			if strings.Contains(why, "It said: “"+words+"”") != c.said || strings.Contains(why, "sfr_") || strings.Contains(why, "did not arrive") {
				t.Errorf("%s, %s: %q", name, what, why)
			}
		}
	}
}

func TestBoundedWords(t *testing.T) {
	for in, want := range map[string]string{
		"می\u200cخواهم":          "می\u200cخواهم",
		"क्\u200dष":              "क्\u200dष",
		"a\u202eb\u2066c\u200bd": "abcd",
		"\u200c \u200d":          "",
		"s\u200cf\u202er_abc":    "",
		"one\ntwo":               "one two",
	} {
		if got := bounded(in, 40); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// What counts as not done, and what as not known.
func TestManageKnowsWhatItDoesNotKnow(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	cut := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	half := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "500")
		_, _ = w.Write([]byte(`{"account_id":`))
	}
	for name, c := range map[string]struct {
		handler http.HandlerFunc
		kind    string
		unknown bool
		why     string
	}{
		"revoked":         {answer(401, `{"error":"invalid_token"}`), "token", false, ""},
		"scope":           {answer(403, `{"error":"token_scope"}`), "access", false, ""},
		"busy":            {answer(429, ""), "busy", false, ""},
		"no such website": {answer(404, ""), "missing", false, ""},
		"refused":         {answer(409, `{"detail":"Example is\nbusy"}`), "refused", false, "It said: “Example is busy”"},
		"token echoed":    {answer(409, `{"detail":"`+manageTestToken+`"}`), "refused", false, "It gave no reason."},
		"redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/api/v1/websites/sites", http.StatusTemporaryRedirect)
		}, "redirect", false, ""},
		"no answer there": {answer(503, `{"detail":"The server did not answer"}`), "unknown", true, ""},
		"web server":      {answer(504, "<html>"), "unknown", true, ""},
		"not JSON":        {answer(200, "<html>"), "unknown", true, ""},
		"another website": {answer(200, `{"account_id":"`+strings.Repeat("f", 32)+`","domain":"example.com","state":"suspended"}`), "unknown", true, ""},
		"too large":       {answer(200, strings.Repeat(" ", maxSiteBytes+1)), "unknown", true, ""},
		"cut off":         {cut, "unknown", true, "That server got the request, and its answer did not arrive."},
		"half an answer":  {half, "unknown", true, ""},
	} {
		var asked atomic.Int32
		client, at := panel(t, func(w http.ResponseWriter, r *http.Request) { asked.Add(1); c.handler(w, r) })
		_, _, r := client.SetSiteState(context.Background(), managedAt(at), testSite, "suspended", "", 1)
		if r == nil || r.Kind != c.kind || r.Unknown != c.unknown || c.why != "" && r.Why != c.why || r.What == "" {
			t.Errorf("%s: %+v", name, r)
			continue
		}
		if strings.Contains(r.What+r.Why+r.Next+r.Technical, "sfr_") {
			t.Errorf("%s: the token is in the answer", name)
		}
		if asked.Load() != 1 {
			t.Errorf("%s: asked %d times", name, asked.Load())
		}
		// A read is never "not known": it changed nothing.
		if _, r := client.ReadSite(context.Background(), managedAt(at), testSite); r == nil || r.Unknown {
			t.Errorf("%s, a read: %+v", name, r)
		}
	}

	// Nothing answers there: nothing was sent.
	if _, _, r := (&Client{}).SetSiteState(context.Background(), managedAt("https://127.0.0.1:1"), testSite, "suspended", "", 1); r == nil || r.Unknown || r.Kind != "blocked" {
		t.Errorf("blocked: %+v", r)
	}
	if _, _, r := (&Client{TestLoopback: true}).SetSiteState(context.Background(), managedAt("https://127.0.0.1:1"), testSite, "suspended", "", 1); r == nil || r.Unknown || r.Kind != "unreachable" {
		t.Errorf("unreachable: %+v", r)
	}
	// It got the request and is silent.
	held := make(chan struct{})
	client, at := panel(t, func(http.ResponseWriter, *http.Request) { <-held })
	t.Cleanup(func() { close(held) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, r := client.CreateWordPress(ctx, managedAt(at), NewWordPress{Domain: "example.com"}); r == nil || !r.Unknown {
		t.Errorf("silent: %+v", r)
	}
}

func TestRefusedFieldAndFailedJob(t *testing.T) {
	c, at := panel(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"detail":"No","errors":[{"location":"body.elsewhere"},{"location":"body.php_version"}]}`))
			return
		}
		steps := strings.TrimSuffix(strings.Repeat(`{"title":"`+strings.Repeat("x", 200)+`","state":"done","message":""},`, 40), ",")
		_, _ = fmt.Fprintf(w, `{"job":{"id":"%s","domain":"example.com","state":"failed","steps":[%s],"error":{"what":"","why":"w","next":"n","technical":"%s"}}}`, testSite, steps, strings.Repeat("t", 5000))
	})
	if _, r := c.CreateWordPress(context.Background(), managedAt(at), NewWordPress{Domain: "example.com"}); r == nil || r.Field != "php_version" || r.Unknown {
		t.Errorf("%+v", r)
	}
	job, r := c.ReadJob(context.Background(), managedAt(at), testSite)
	if r != nil || len(job.Steps) != 20 || len([]rune(job.Steps[0].Title)) != 81 || job.Failure == nil || job.Failure.What != "The website was not made" || len(job.Failure.Technical) > 1100 {
		t.Errorf("%+v %+v", job, r)
	}
}

// A panel from before "offers" reads a newer server's answer as it did: it
// takes the fields it knows. This is that release's Look and its check.
func TestOlderPanelReadsANewerServer(t *testing.T) {
	type oldLook struct {
		Name          string     `json:"name"`
		Version       string     `json:"version"`
		Update        string     `json:"update"`
		Disk          *LookSpace `json:"disk,omitempty"`
		Memory        *LookSpace `json:"memory,omitempty"`
		WebsitesKnown bool       `json:"websites_known"`
		WebsiteCount  int        `json:"website_count"`
		Websites      []LookSite `json:"websites"`
	}
	body, err := json.Marshal(Look{Name: "web2", Version: "v1", Update: UpdateNone, Offers: &LookOffers{Websites: OfferOn, Email: OfferOff, DNS: OfferStopped}, WebsitesKnown: true, Websites: []LookSite{}})
	if err != nil {
		t.Fatal(err)
	}
	var old oldLook
	if err := json.Unmarshal(body, &old); err != nil || old.Name != "web2" || old.Websites == nil {
		t.Fatalf("%+v %v", old, err)
	}

	// And this one reads an older server: what it offers is not known.
	look, ok := checked([]byte(goodReading))
	if !ok || look.Offers != nil {
		t.Fatalf("%+v", look)
	}
	look, ok = checked([]byte(strings.Replace(goodReading, `"websites_known"`, `"offers":{"websites":"on","email":"sometimes"},"websites_known"`, 1)))
	if !ok || look.Offers == nil || *look.Offers != (LookOffers{Websites: OfferOn, Email: OfferUnknown, DNS: OfferUnknown}) {
		t.Fatalf("%+v", look)
	}
}
