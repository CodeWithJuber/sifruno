package webhooks

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"sifruno/internal/webpost"
)

const secretHook = "https://hooks.example.com/services/SYNTHETIC-PATH?key=SYNTHETIC-KEY"

// The vector of the specification's own libraries
// (standard-webhooks/standard-webhooks, libraries/go/webhook_test.go,
// TestWebhookSign).
func TestSignatureVector(t *testing.T) {
	got, err := sign("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, []byte(`{"test": 2432232314}`))
	if err != nil || got != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Fatalf("%s, %v", got, err)
	}
}

func TestSecrets(t *testing.T) {
	a, b := newSecret(), newSecret()
	key, err := secretKey(a)
	if a == b || err != nil || len(key) != 32 || !strings.HasPrefix(a, "whsec_") {
		t.Fatalf("%d bytes, %v", len(key), err)
	}
	for _, bad := range []string{"", "whsec_", "whsec_c2hvcnQ=", strings.TrimPrefix(a, "whsec_"), "whsec_***"} {
		if _, err := secretKey(bad); err == nil || bad != "" && strings.Contains(err.Error(), bad) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// call is one request a receiver got.
type call struct {
	address string
	header  http.Header
	body    string
	at      time.Time
}

// receivers stand in for every address: answer says what a request gets.
type receivers struct {
	mu     sync.Mutex
	calls  []call
	answer func(ctx context.Context, address string) webpost.Result
}

func (r *receivers) post(ctx context.Context, address string, h http.Header, body []byte) webpost.Result {
	r.mu.Lock()
	r.calls = append(r.calls, call{address, h, string(body), time.Now()})
	answer := r.answer
	r.mu.Unlock()
	return answer(ctx, address)
}

func (r *receivers) got() []call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func (r *receivers) set(f func(context.Context, string) webpost.Result) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = f
}

func ok(context.Context, string) webpost.Result {
	return webpost.Result{Delivered: true, Status: 200, Reason: "Delivered: the receiver answered HTTP 200."}
}
func down(context.Context, string) webpost.Result {
	return webpost.Result{Status: 500, Reason: "Not delivered: the receiver answered HTTP 500."}
}

func open(t *testing.T, dir string, r *receivers) *Service {
	t.Helper()
	s, warning, err := Open(dir, Options{})
	if err != nil || warning != nil {
		t.Fatal(err, warning)
	}
	s.post = r.post
	return s
}

func stateDir(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "webhooks")
}

// add is an address that wants every event.
func add(t *testing.T, s *Service, name, address string) (id, secret string) {
	t.Helper()
	before, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	v, secret, err := s.Add(name, address, Events, true, before.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return v.Endpoints[len(v.Endpoints)-1].ID, secret
}

func view(t *testing.T, s *Service) View {
	t.Helper()
	v, err := s.View()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// running runs the service until the returned func is called, which waits for
// its end as the panel does.
func running(s *Service) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	return func() { cancel(); <-done }
}

var suspended = Event{Type: WebsiteSuspended, Data: Data{Website: &Website{ID: "acct-1", Domain: "example.com"}, Customers: []string{"acme"}, By: ByAdmin}}

// What arrives over a real TLS connection is what the specification asks for.
func TestMessageOnTheWire(t *testing.T) {
	type request struct {
		header http.Header
		body   []byte
	}
	got := make(chan request, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got <- request{r.Header, raw}
	}))
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	s, _, err := Open(stateDir(t), Options{Client: webpost.Client(webpost.Options{AllowLoopback: true, Roots: roots})})
	if err != nil {
		t.Fatal(err)
	}
	_, secret := add(t, s, "Billing", srv.URL+"/hook")
	stop := running(s)
	s.Record(suspended)
	r := <-got
	for range 500 {
		if view(t, s).Deliveries[0].Delivered {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	id, stamp := r.header.Get("webhook-id"), r.header.Get("webhook-timestamp")
	var at int64
	fmt.Sscan(stamp, &at)
	want, _ := sign(secret, id, at, r.body)
	if r.header.Get("webhook-signature") != want || !strings.HasPrefix(id, "msg_") || time.Since(time.Unix(at, 0)) > time.Minute {
		t.Fatalf("%v", r.header)
	}
	if r.header.Get("Content-Type") != "application/json" || r.header.Get("User-Agent") != "Sifruno-webhooks" {
		t.Fatalf("%v", r.header)
	}
	var m struct {
		Type, Timestamp string
		Data            map[string]any
	}
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, m.Timestamp); err != nil || m.Type != "website.suspended" || fmt.Sprint(m.Data) != "map[by:admin customers:[acme] website:map[domain:example.com id:acct-1]]" {
		t.Fatalf("%s", r.body)
	}
	if v := view(t, s); len(v.Deliveries) != 1 || !v.Deliveries[0].Delivered || v.Deliveries[0].Subject != "example.com" || !v.Deliveries[0].Next.IsZero() {
		t.Fatalf("%+v", v.Deliveries)
	}
}

// The panel's own sender does not reach the server itself.
func TestLoopbackIsRefused(t *testing.T) {
	s, _, err := Open(stateDir(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := add(t, s, "Billing", "https://127.0.0.1:1/SYNTHETIC")
	v, delivered, err := s.SendTest(t.Context(), id)
	if err != nil || delivered || !strings.Contains(v.Deliveries[0].Reason, "reserved network address") || strings.Contains(v.Deliveries[0].Reason, "SYNTHETIC") {
		t.Fatalf("%+v %v", v.Deliveries, err)
	}
}

func TestRetriesThenGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{answer: down}
		s := open(t, stateDir(t), r)
		_, secret := add(t, s, "Billing", secretHook)
		stop := running(s)
		defer stop()
		s.Record(suspended)
		time.Sleep(time.Second)
		if v := view(t, s); len(v.Deliveries) != 1 || v.Deliveries[0].Tries != 1 || v.Deliveries[0].Next.IsZero() || v.Endpoints[0].Waiting != 1 {
			t.Fatalf("%+v", v)
		}
		time.Sleep(48 * time.Hour)
		calls := r.got()
		if len(calls) != 6 {
			t.Fatalf("%d tries", len(calls))
		}
		for i, c := range calls {
			if c.header.Get("webhook-id") != calls[0].header.Get("webhook-id") || c.body != calls[0].body {
				t.Fatalf("try %d is another message", i+1)
			}
			want, _ := sign(secret, c.header.Get("webhook-id"), c.at.Unix(), []byte(c.body))
			if c.header.Get("webhook-signature") != want {
				t.Fatalf("try %d is not signed for its own time", i+1)
			}
			if i == 0 {
				continue
			}
			if waited, about := c.at.Sub(calls[i-1].at), delays[i-1]; waited < about || waited > about+about/10+time.Second {
				t.Fatalf("try %d came after %v, not about %v", i+1, waited, about)
			}
		}
		v := view(t, s)
		if d := v.Deliveries[0]; d.Delivered || d.Tries != 6 || !d.Next.IsZero() || d.Status != 500 || v.Endpoints[0].Waiting != 0 {
			t.Fatalf("%+v", d)
		}
		// Two days of failures: the page can say so, and the address stays on.
		if e := v.Endpoints[0]; !e.On || time.Since(e.FailingSince) < 47*time.Hour {
			t.Fatalf("%+v", e)
		}
		r.set(ok)
		s.Record(suspended)
		time.Sleep(time.Second)
		if e := view(t, s).Endpoints[0]; !e.FailingSince.IsZero() {
			t.Fatalf("%+v", e)
		}
	})
}

// A receiver that never answers holds up its own events only, and one failed
// event does not hold up the next for the same address.
func TestSlowReceiverHoldsUpNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{}
		r.answer = func(ctx context.Context, address string) webpost.Result {
			if address != secretHook {
				return ok(ctx, address)
			}
			time.Sleep(webpost.Timeout)
			return webpost.Result{Reason: "Not delivered: the receiver did not answer within 10 seconds."}
		}
		s := open(t, stateDir(t), r)
		slow, _ := add(t, s, "Slow", secretHook)
		quick, _ := add(t, s, "Quick", "https://quick.example.com/hook")
		stop := running(s)
		defer stop()
		for range 20 {
			s.Record(suspended)
		}
		time.Sleep(time.Second)
		count := map[string]int{}
		for _, d := range view(t, s).Deliveries {
			if d.Delivered {
				count[d.EndpointID]++
			}
		}
		if count[quick] != 20 || count[slow] != 0 {
			t.Fatalf("%v", count)
		}
		time.Sleep(time.Minute)
		ids := map[string]bool{}
		for _, c := range r.got() {
			if c.address == secretHook {
				ids[c.header.Get("webhook-id")] = true
			}
		}
		if len(ids) < 5 {
			t.Fatalf("only %d events were tried in a minute", len(ids))
		}
	})
}

func TestFullQueueDropsTheOldest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := open(t, stateDir(t), &receivers{answer: ok})
		full, _ := add(t, s, "Full", secretHook)
		if _, _, err := s.Add("Other", "https://other.example.com/hook", []string{BackupFailed}, true, 1); err != nil {
			t.Fatal(err)
		}
		for i := range MaxWaiting + 3 {
			e := suspended
			e.Data.Website = &Website{ID: "acct", Domain: fmt.Sprintf("site%d.example.com", i)}
			s.Record(e)
		}
		v := view(t, s)
		if e := v.Endpoints[0]; e.Waiting != MaxWaiting || e.Dropped != 3 || e.DroppedAt.IsZero() {
			t.Fatalf("%+v", e)
		}
		if e := v.Endpoints[1]; e.Waiting != 0 || e.Dropped != 0 {
			t.Fatalf("%+v", e)
		}
		if got := s.queue.Waiting[0].Subject; got != "site3.example.com" {
			t.Fatalf("the oldest that waits is %s", got)
		}
		if len(v.Deliveries) != Kept || v.Deliveries[0].Subject != fmt.Sprintf("site%d.example.com", MaxWaiting+2) {
			t.Fatalf("%d, %+v", len(v.Deliveries), v.Deliveries[0])
		}
		stop := running(s)
		defer stop()
		time.Sleep(time.Second)
		s.mu.Lock()
		finished := slices.Clone(s.queue.Finished)
		s.mu.Unlock()
		if len(finished) != Kept || finished[0].Body != "" {
			t.Fatalf("%d kept", len(finished))
		}
		// A save of the same address does not hide what was dropped; a new
		// address starts the count again.
		if v, _ = s.Change(full, "Full", nil, Events, true, 2); v.Endpoints[0].Dropped != 3 {
			t.Fatalf("%+v", v.Endpoints[0])
		}
		other := secretHook + "2"
		if v, _ = s.Change(full, "Full", &other, Events, true, 3); v.Endpoints[0].Dropped != 0 {
			t.Fatalf("%+v", v.Endpoints[0])
		}
	})
}

func TestQueueSurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, r := stateDir(t), &receivers{answer: down}
		s := open(t, dir, r)
		id, _ := add(t, s, "Billing", secretHook)
		gone, _ := add(t, s, "Gone", "https://gone.example.com/hook")
		stop := running(s)
		s.Record(suspended)
		time.Sleep(time.Second)
		// Stopped in the middle of a request: that try does not count.
		r.set(func(ctx context.Context, _ string) webpost.Result {
			<-ctx.Done()
			return webpost.Result{Reason: "Not delivered: the connection to the receiver failed."}
		})
		s.Record(Event{Type: BackupFailed, Data: Data{Website: &Website{ID: "acct-2", Domain: "example.net"}, By: ByAutomatic}})
		time.Sleep(time.Second)
		stop()
		first := r.got()[0].header.Get("webhook-id")

		r.set(ok)
		s = open(t, dir, r)
		v := view(t, s)
		if v.Endpoints[0].Waiting != 2 || v.Deliveries[0].Tries != 0 || v.Endpoints[0].FailingSince.IsZero() {
			t.Fatalf("%+v", v)
		}
		// The panel was killed between the two files: what waits for an address
		// that is gone is not kept.
		raw, err := os.ReadFile(s.Path())
		if err != nil {
			t.Fatal(err)
		}
		var set settings
		if err := json.Unmarshal(raw, &set); err != nil {
			t.Fatal(err)
		}
		set.Endpoints = set.Endpoints[:1]
		raw, _ = json.Marshal(set)
		if err := os.WriteFile(s.Path(), raw, 0600); err != nil {
			t.Fatal(err)
		}
		s = open(t, dir, r)
		if s.queue.find(gone, first) >= 0 || s.queue.find(id, first) < 0 {
			t.Fatalf("%+v", s.queue.Waiting)
		}
		stop = running(s)
		defer stop()
		time.Sleep(2 * time.Minute)
		ids := []string{}
		for _, d := range view(t, s).Deliveries {
			if d.Delivered {
				ids = append(ids, d.ID)
			}
		}
		if len(ids) != 2 || !slices.Contains(ids, first) {
			t.Fatalf("%v, want %s among them", ids, first)
		}
	})
}

// What the panel's other parts tell of while it stops is written down by
// Close, after Run has ended.
func TestCloseKeepsWhatCameAfterRun(t *testing.T) {
	dir, r := stateDir(t), &receivers{answer: ok}
	s := open(t, dir, r)
	add(t, s, "Billing", secretHook)
	running(s)()
	s.Record(suspended)
	s.Close()
	if v := view(t, open(t, dir, r)); v.Endpoints[0].Waiting != 1 {
		t.Fatalf("%+v", v)
	}
}

// Recording works in memory only: it takes no time while a request and a
// change of the settings are under way.
func TestRecordDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{answer: func(context.Context, string) webpost.Result { time.Sleep(10 * time.Second); return ok(nil, "") }}
		s := open(t, stateDir(t), r)
		add(t, s, "Billing", secretHook)
		stop := running(s)
		defer stop()
		s.Record(suspended)
		time.Sleep(time.Second)
		s.saving.Lock()
		defer s.saving.Unlock()
		before := time.Now()
		s.Record(suspended)
		if took := time.Since(before); took != 0 {
			t.Fatalf("waited %v", took)
		}
	})
	var none *Service
	none.Record(suspended)
	if none.Wanted(WebsiteSuspended) {
		t.Fatal("a panel without the folder wants an event")
	}
}

func TestOnlyTickedEventsOfAddressesThatAreOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{answer: ok}
		s := open(t, stateDir(t), r)
		v, _, err := s.Add(" Chat ", secretHook, []string{RestoreFailed, BackupFailed, BackupFailed}, true, 0)
		if err != nil || v.Endpoints[0].Name != "Chat" || !slices.Equal(v.Endpoints[0].Events, []string{BackupFailed, RestoreFailed}) {
			t.Fatalf("%+v %v", v, err)
		}
		id := v.Endpoints[0].ID
		s.Record(suspended)
		if s.Wanted(WebsiteSuspended) || !s.Wanted(WebsiteSuspended, BackupFailed) || len(s.queue.Waiting) != 0 {
			t.Fatal("an event that is not ticked was queued")
		}
		s.Record(Event{Type: BackupFailed, Data: Data{Website: &Website{Domain: "example.com"}}})
		// Turned off: what waits goes, and nothing comes in.
		if v, err = s.Change(id, "Chat", nil, Events, false, 1); err != nil || v.Endpoints[0].Waiting != 0 || v.Endpoints[0].On || s.Wanted(Events...) {
			t.Fatalf("%+v %v", v, err)
		}
		// A test goes to an address that is off too.
		if _, delivered, err := s.SendTest(t.Context(), id); err != nil || !delivered || !strings.Contains(r.got()[0].body, `"data":{"test":true}`) || !strings.Contains(r.got()[0].body, `"type":"webhook.test"`) {
			t.Fatalf("%v %v %+v", delivered, err, r.got())
		}
	})
}

// A new address gets what waits at once; the answer of the old one does not
// count against it.
func TestChangedAddressGetsWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{}
		r.answer = func(ctx context.Context, address string) webpost.Result {
			if address != secretHook {
				return ok(ctx, address)
			}
			time.Sleep(5 * time.Second)
			return down(ctx, address)
		}
		s := open(t, stateDir(t), r)
		id, _ := add(t, s, "Billing", secretHook)
		stop := running(s)
		defer stop()
		s.Record(suspended)
		time.Sleep(time.Second)
		address := "https://new.example.com/hook"
		if _, err := s.Change(id, "Billing", &address, Events, true, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		v := view(t, s)
		if d := v.Deliveries[0]; !d.Delivered || d.Tries != 1 || !v.Endpoints[0].FailingSince.IsZero() || v.Endpoints[0].Host != "new.example.com" {
			t.Fatalf("%+v %+v", d, v.Endpoints[0])
		}
	})
}

func TestReplacedSecretSignsForADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &receivers{answer: ok}
		s := open(t, stateDir(t), r)
		id, old := add(t, s, "Billing", secretHook)
		v, secret, err := s.ReplaceSecret(id, 1)
		if err != nil || secret == old || v.Endpoints[0].OldSecretUntil.IsZero() {
			t.Fatalf("%+v %v", v, err)
		}
		signatures := func() []string {
			if _, _, err := s.SendTest(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			calls := r.got()
			return strings.Split(calls[len(calls)-1].header.Get("webhook-signature"), " ")
		}
		both := signatures()
		c := r.got()[0]
		first, _ := sign(secret, c.header.Get("webhook-id"), c.at.Unix(), []byte(c.body))
		second, _ := sign(old, c.header.Get("webhook-id"), c.at.Unix(), []byte(c.body))
		if !slices.Equal(both, []string{first, second}) {
			t.Fatalf("%v", both)
		}
		time.Sleep(OldSecretFor)
		if one := signatures(); len(one) != 1 || !view(t, s).Endpoints[0].OldSecretUntil.IsZero() {
			t.Fatalf("%v", one)
		}
	})
}

// A new secret that was lost is replaced again: the program still has the one
// from before both, which signs for its whole day.
func TestSecretReplacedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, dir := &receivers{answer: ok}, stateDir(t)
		s := open(t, dir, r)
		id, a := add(t, s, "Billing", secretHook)
		signedWith := func(want ...string) {
			t.Helper()
			s = open(t, dir, r) // and as it is saved
			if _, _, err := s.SendTest(t.Context(), id); err != nil {
				t.Fatal(err)
			}
			calls := r.got()
			c, signatures := calls[len(calls)-1], []string{}
			for _, secret := range want {
				one, _ := sign(secret, c.header.Get("webhook-id"), c.at.Unix(), []byte(c.body))
				signatures = append(signatures, one)
			}
			if got := c.header.Get("webhook-signature"); got != strings.Join(signatures, " ") {
				t.Fatalf("%s, want %d of %v", got, len(want), signatures)
			}
		}
		_, b, _ := s.ReplaceSecret(id, 1)
		end := view(t, s).Endpoints[0].OldSecretUntil
		time.Sleep(time.Hour)
		_, c, _ := s.ReplaceSecret(id, 2)
		signedWith(c, b, a)
		if until := view(t, s).Endpoints[0].OldSecretUntil; !until.Equal(end) {
			t.Fatalf("%s, want the end of the first, %s", until, end)
		}
		time.Sleep(OldSecretFor - time.Hour)
		signedWith(c, b)
		time.Sleep(time.Hour)
		signedWith(c)
		for range maxOldSecrets + 2 {
			if _, _, err := s.ReplaceSecret(id, view(t, s).Revision); err != nil {
				t.Fatal(err)
			}
		}
		if n := len(s.set.Endpoints[0].Old); n != maxOldSecrets {
			t.Fatalf("%d old secrets are kept", n)
		}
	})
}

// Damaged settings that are put right while the panel runs: what waits is due.
func TestSettingsPutRight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, dir := &receivers{answer: ok}, stateDir(t)
		s := open(t, dir, r)
		add(t, s, "Billing", secretHook)
		s.Record(suspended)
		s.Close()
		good, err := os.ReadFile(s.Path())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.Path(), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		s = open(t, dir, r)
		stop := running(s)
		defer stop()
		time.Sleep(time.Minute)
		if _, err := s.View(); !errors.Is(err, ErrUnreadable) || len(r.got()) != 0 {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.Path(), good, 0600); err != nil {
			t.Fatal(err)
		}
		view(t, s)
		time.Sleep(time.Second)
		if v := view(t, s); len(r.got()) != 1 || v.Endpoints[0].Waiting != 0 {
			t.Fatalf("%+v", v)
		}
	})
}

func TestSettingsRefusals(t *testing.T) {
	s := open(t, stateDir(t), &receivers{answer: ok})
	for name, c := range map[string]struct {
		name, address string
		events        []string
		revision      uint64
		want          error
	}{
		"no name":       {" ", secretHook, Events, 0, ErrName},
		"long name":     {strings.Repeat("a", MaxName+1), secretHook, Events, 0, ErrName},
		"line break":    {"a\nb", secretHook, Events, 0, ErrName},
		"http":          {"a", "http://hooks.example.com/x", Events, 0, ErrAddress},
		"long host":     {"a", "https://" + strings.Repeat("a.", 130) + "example/x", Events, 0, ErrAddress},
		"password":      {"a", "https://user:pw@hooks.example.com/x", Events, 0, ErrAddress},
		"nothing":       {"a", secretHook, nil, 0, ErrEvents},
		"unknown event": {"a", secretHook, []string{BackupFailed, "website.exploded"}, 0, ErrEvents},
		"test event":    {"a", secretHook, []string{testEvent}, 0, ErrEvents},
		"stale":         {"a", secretHook, Events, 7, ErrStale},
	} {
		if _, secret, err := s.Add(c.name, c.address, c.events, true, c.revision); !errors.Is(err, c.want) || secret != "" || strings.Contains(err.Error(), "SYNTHETIC") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for i := range MaxEndpoints {
		if _, _, err := s.Add(fmt.Sprint("n", i), secretHook, Events, true, uint64(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Add("sixth", secretHook, Events, true, MaxEndpoints); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	if _, err := s.Remove("wh_0000000000000000", MaxEndpoints); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	v, err := s.Remove(view(t, s).Endpoints[0].ID, MaxEndpoints)
	if err != nil || len(v.Endpoints) != MaxEndpoints-1 || v.Revision != MaxEndpoints+1 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestPrivateFilesAndDamage(t *testing.T) {
	dir := stateDir(t)
	s := open(t, dir, &receivers{answer: ok})
	_, secret := add(t, s, "Billing", secretHook)
	s.Record(suspended)
	s.writeDown()
	for _, name := range []string{settingsName, queueName} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v %v", name, info, err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, queueName))
	if strings.Contains(string(raw), "SYNTHETIC") || strings.Contains(string(raw), strings.TrimPrefix(secret, secretPrefix)) {
		t.Fatal("the queue holds the address or the secret")
	}
	if v := fmt.Sprintf("%+v", view(t, s)); strings.Contains(v, "SYNTHETIC") || strings.Contains(v, secret) {
		t.Fatal(v)
	}

	// A damaged queue is put aside, and the panel goes on.
	if err := os.WriteFile(filepath.Join(dir, queueName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s, warning, err := Open(dir, Options{})
	if err != nil || warning == nil || len(s.queue.Waiting) != 0 || !s.Wanted(WebsiteSuspended) {
		t.Fatal(err, warning)
	}
	if _, err := os.Stat(filepath.Join(dir, damagedName)); err != nil {
		t.Fatal(err)
	}

	// Damaged settings are kept as they are, and say so without their text.
	damaged := []byte(`{"version":1,"revision":1,"endpoints":[{"id":"wh_0123456789abcdef","name":"a","address":"https://SYNTHETIC:x@example.com","events":[],"on":true,"secret":"` + secret + `","secret_at":"2027-01-01T00:00:00Z"}]}`)
	if err := os.WriteFile(s.Path(), damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if s, _, err = Open(dir, Options{}); err != nil {
		t.Fatal(err)
	}
	s.Record(suspended)
	if _, err := s.View(); !errors.Is(err, ErrUnreadable) || strings.Contains(err.Error(), "SYNTHETIC") || strings.Contains(err.Error(), secret) {
		t.Fatal(err)
	}
	if _, _, err := s.Add("a", secretHook, Events, true, 1); !errors.Is(err, ErrUnreadable) {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(s.Path()); string(now) != string(damaged) {
		t.Fatal("the damaged file was replaced")
	}
	// Moved away, it works again without a restart.
	if err := os.Rename(s.Path(), s.Path()+".old"); err != nil {
		t.Fatal(err)
	}
	if v := view(t, s); v.Revision != 0 || len(v.Endpoints) != 0 {
		t.Fatalf("%+v", v)
	}
}

// A disk that is full does not stop the sending; the page can say so, and the
// file is written when that works again.
func TestQueueThatCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := stateDir(t)
		s := open(t, dir, &receivers{answer: down})
		add(t, s, "Billing", secretHook)
		blocked := filepath.Join(dir, queueName)
		if err := os.Mkdir(blocked, 0700); err != nil {
			t.Fatal(err)
		}
		stop := running(s)
		defer stop()
		s.Record(suspended)
		time.Sleep(time.Second)
		if v := view(t, s); v.Unsaved == nil || v.Deliveries[0].Tries != 1 {
			t.Fatalf("%+v", v)
		}
		if err := os.Remove(blocked); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		if info, err := os.Stat(blocked); view(t, s).Unsaved != nil || err != nil || info.IsDir() {
			t.Fatal("the queue was not written again", err)
		}
	})
}
