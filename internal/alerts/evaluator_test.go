package alerts

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder is a Deliverer that keeps what it was asked to send and
// answers fail when set.
type recorder struct {
	mu   sync.Mutex
	sent []Message
	to   []string
	fail bool
}

func (r *recorder) Send(_ context.Context, address string, m Message) Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent, r.to = append(r.sent, m), append(r.to, address)
	if r.fail {
		return Result{Status: 500, Reason: "Not delivered: the receiver answered HTTP 500."}
	}
	return Result{Delivered: true, Status: 200, Reason: "Delivered: the receiver answered HTTP 200."}
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}

func (r *recorder) last() Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sent[len(r.sent)-1]
}

func evaluator(t *testing.T, s *Store, m *fakeMonitor, d Deliverer, clock *time.Time) *Evaluator {
	t.Helper()
	e := NewEvaluator(s, []Check{DiskCheck{Monitor: m}}, d, "host1", nil)
	e.now = func() time.Time { return *clock }
	return e
}

func TestEvaluatorSendsOnChangeOnly(t *testing.T) {
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	clock := now
	m, d := &fakeMonitor{percent: 40}, &recorder{}
	e := evaluator(t, s, m, d, &clock)
	ctx := t.Context()

	e.RunOnce(ctx)
	if d.count() != 0 {
		t.Fatal("sent with nothing to say")
	}
	if r, _ := s.Read(); len(r.Current) != 0 || !r.CheckedAt.Equal(now) {
		t.Fatalf("checked: %+v", r)
	}

	m.percent, clock = 91, now.Add(5*time.Minute)
	e.RunOnce(ctx)
	if d.count() != 1 || len(d.last().New) != 1 || d.last().New[0].Key != "disk:disk-1" || len(d.last().Resolved) != 0 || d.to[0] != secretHook {
		t.Fatalf("new: %d %+v", d.count(), d.sent)
	}
	first := d.last().New[0].Since

	m.percent, clock = 93, now.Add(10*time.Minute)
	e.RunOnce(ctx)
	if d.count() != 1 {
		t.Fatal("the same finding was sent again")
	}
	if r, _ := s.Read(); len(r.Current) != 1 || !r.Current[0].Since.Equal(first) || r.Current[0].Title != "Volume 1 is 93% full" {
		t.Fatalf("since kept, title fresh: %+v", r.Current)
	}

	// A restart: a new evaluator on the same store sends nothing new.
	e2 := evaluator(t, s, m, d, &clock)
	e2.RunOnce(ctx)
	if d.count() != 1 {
		t.Fatal("a restart sent the same finding again")
	}

	m.percent = 40
	e2.RunOnce(ctx)
	if d.count() != 2 || len(d.last().Resolved) != 1 || len(d.last().New) != 0 || !strings.Contains(d.last().Text, "no longer needs attention") {
		t.Fatalf("resolved: %+v", d.last())
	}
	if r, _ := s.Read(); r.LastDelivery == nil || !r.LastDelivery.Delivered || r.LastDelivery.Test || len(r.Reported) != 0 {
		t.Fatalf("record: %+v", r)
	}
}

func TestEvaluatorRetriesAFailedDelivery(t *testing.T) {
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	clock := now
	m, d := &fakeMonitor{percent: 95}, &recorder{fail: true}
	e := evaluator(t, s, m, d, &clock)
	e.RunOnce(t.Context())
	r, _ := s.Read()
	if d.count() != 1 || r.LastDelivery == nil || r.LastDelivery.Delivered || r.LastDelivery.Status != 500 || len(r.Reported) != 0 {
		t.Fatalf("failed: %+v", r)
	}
	d.fail = false
	e.RunOnce(t.Context())
	if r, _ = s.Read(); d.count() != 2 || len(d.last().New) != 1 || !r.LastDelivery.Delivered || len(r.Reported) != 1 {
		t.Fatalf("retried: %d %+v", d.count(), r)
	}
	e.RunOnce(t.Context())
	if d.count() != 2 {
		t.Fatal("sent again after it was delivered")
	}
}

// Off, or no address: the findings are kept for Settings and nothing is
// sent; turning alerts on sends what needs attention then.
func TestEvaluatorOffSendsNothing(t *testing.T) {
	s := openStore(t)
	clock := now
	m, d := &fakeMonitor{percent: 95}, &recorder{}
	e := evaluator(t, s, m, d, &clock)
	e.RunOnce(t.Context())
	if _, err := s.SaveSettings(false, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	e.RunOnce(t.Context())
	if r, _ := s.Read(); d.count() != 0 || len(r.Current) != 1 {
		t.Fatalf("off: %d %+v", d.count(), r)
	}
	if _, err := s.SaveSettings(true, nil, 1); err != nil {
		t.Fatal(err)
	}
	e.RunOnce(t.Context())
	if d.count() != 1 {
		t.Fatal("turned on: not sent")
	}
}

// A check whose source fails keeps its earlier finding: unknown is not
// fine, so nothing is sent as resolved.
func TestEvaluatorKeepsFindingsOfAFailingSource(t *testing.T) {
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	clock := now
	sites := &fakeWebsites{sites: []Website{{ID: "a1", Domain: "shop.example.com", CertificateEnds: now.Add(24 * time.Hour)}}}
	m, d := &fakeMonitor{percent: 95}, &recorder{}
	var lines []string
	e := NewEvaluator(s, []Check{DiskCheck{Monitor: m}, CertificateCheck{Websites: sites}}, d, "host1", func(l string) { lines = append(lines, l) })
	e.now = func() time.Time { return clock }
	e.RunOnce(t.Context())
	if d.count() != 1 || len(d.last().New) != 2 {
		t.Fatalf("two: %+v", d.sent)
	}
	m.percent, sites.err = -1, errors.New("the account service did not answer")
	e.RunOnce(t.Context())
	if r, _ := s.Read(); d.count() != 1 || len(r.Current) != 2 {
		t.Fatalf("kept: %d %+v", d.count(), r.Current)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "certificate check") {
		t.Fatalf("log: %q", lines)
	}
}

func TestSendTest(t *testing.T) {
	s := openStore(t)
	clock := now
	d := &recorder{}
	e := evaluator(t, s, &fakeMonitor{}, d, &clock)
	if _, err := e.SendTest(t.Context()); !errors.Is(err, ErrNoWebhook) {
		t.Fatalf("no address: %v", err)
	}
	if _, err := s.SaveSettings(false, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	got, err := e.SendTest(t.Context())
	if err != nil || !got.Delivered || !got.Test || d.count() != 1 || !strings.HasPrefix(d.last().Text, "Test alert") {
		t.Fatalf("%+v %v", got, err)
	}
	if r, _ := s.Read(); r.LastDelivery == nil || !r.LastDelivery.Test {
		t.Fatalf("not kept: %+v", r)
	}
}

// Run stops with its context.
func TestRunStops(t *testing.T) {
	s := openStore(t)
	e := NewEvaluator(s, nil, &recorder{}, "h", nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// A changed address is a receiver that has been told nothing: the next run
// tells it everything that needs attention now. Saving the same address
// again, or only on/off, does not send what was already delivered.
func TestEvaluatorTellsANewAddressWhatNeedsAttention(t *testing.T) {
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	clock := now
	m, d := &fakeMonitor{percent: 95}, &recorder{}
	e := evaluator(t, s, m, d, &clock)
	e.RunOnce(t.Context())
	if d.count() != 1 || d.to[0] != secretHook {
		t.Fatalf("first: %d %v", d.count(), d.to)
	}
	// The same address saved again, then alerts off and on: nothing more.
	if _, err := s.SaveSettings(true, ptr(secretHook), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(false, nil, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(true, nil, 3); err != nil {
		t.Fatal(err)
	}
	e.RunOnce(t.Context())
	if d.count() != 1 {
		t.Fatalf("the same receiver was told again: %d", d.count())
	}
	// Another address: it gets the finding that is still there.
	const other = "https://chat.example.test/hooks/SYNTHETIC-OTHER"
	r, err := s.SaveSettings(true, ptr(other), 4)
	if err != nil || len(r.Reported) != 0 {
		t.Fatalf("replace: %+v %v", r, err)
	}
	e.RunOnce(t.Context())
	if d.count() != 2 || d.to[1] != other || len(d.last().New) != 1 || d.last().New[0].Key != "disk:disk-1" || len(d.last().Resolved) != 0 {
		t.Fatalf("new address: %d %v %+v", d.count(), d.to, d.last())
	}
	// Removed and set again: told again, once.
	if _, err := s.SaveSettings(true, ptr(""), 5); err != nil {
		t.Fatal(err)
	}
	e.RunOnce(t.Context())
	if _, err := s.SaveSettings(true, ptr(other), 6); err != nil {
		t.Fatal(err)
	}
	e.RunOnce(t.Context())
	e.RunOnce(t.Context())
	if d.count() != 3 || d.to[2] != other || len(d.last().New) != 1 {
		t.Fatalf("set again: %d %v", d.count(), d.to)
	}
}
