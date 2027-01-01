package statuspage

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sifruno/internal/serverinfo"
)

// services is a list of services a test changes, and counts who reads it.
type services struct {
	mu    sync.Mutex
	list  serverinfo.Services
	reads atomic.Int64
}

func (s *services) Services() serverinfo.Services {
	s.reads.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list
}

func (s *services) set(states map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = serverinfo.Services{Manager: "systemd"}
	s.list.Available = true
	for name, status := range states {
		s.list.Items = append(s.list.Items, serverinfo.Service{Name: name, Status: status})
	}
}

func running() map[string]string {
	return map[string]string{"lshttpd.service": "running", "mariadb.service": "running", "stalwart.service": "running", "pdns.service": "running", "sifruno-broker.service": "running"}
}

type rig struct {
	*Page
	services *services
	now      time.Time
	answers  bool
	asked    int
	dir      string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{services: &services{}, now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), answers: true, dir: filepath.Join(root, "status-page")}
	r.services.set(running())
	r.open(t)
	return r
}

func (r *rig) open(t *testing.T) {
	t.Helper()
	page, err := Open(Config{Dir: r.dir, Groups: Offered(true, true, true, true), Monitor: r.services, WebAnswers: func(context.Context) bool { r.asked++; return r.answers }, Now: func() time.Time { return r.now }})
	if err != nil {
		t.Fatal(err)
	}
	r.Page = page
}

func (r *rig) revision(t *testing.T) uint64 {
	t.Helper()
	_, _, revision, err := r.Admin()
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func (r *rig) turn(t *testing.T, on bool) {
	t.Helper()
	if err := r.SetEnabled(on, r.revision(t)); err != nil {
		t.Fatal(err)
	}
}

// states is each group's state, in order.
func (r *rig) states(t *testing.T) string {
	t.Helper()
	view, on := r.Public()
	if !on {
		return "off"
	}
	var out []string
	for _, g := range view.Groups {
		out = append(out, g.ID+"="+g.State)
	}
	return strings.Join(out, " ")
}

func (r *rig) group(t *testing.T, id string) GroupState {
	t.Helper()
	view, _ := r.Public()
	for _, g := range view.Groups {
		if g.ID == id {
			return g
		}
	}
	t.Fatalf("no group %s", id)
	return GroupState{}
}

const allWork = "websites=works email=works databases=works dns=works panel=works"
const noneKnown = "websites=unknown email=unknown databases=unknown dns=unknown panel=unknown"

func TestOffReadsNothingAndShowsNothing(t *testing.T) {
	r := newRig(t)
	for range 3 {
		r.Look(t.Context())
	}
	if _, on := r.Public(); on || r.services.reads.Load() != 0 || r.asked != 0 {
		t.Fatalf("off: on %v, %d reads, %d asked", on, r.services.reads.Load(), r.asked)
	}
	r.turn(t, true)
	if got := r.states(t); got != noneKnown {
		t.Fatalf("before the first look: %s", got)
	}
	r.Look(t.Context())
	if got := r.states(t); got != allWork {
		t.Fatalf("after it: %s", got)
	}
	r.turn(t, false)
	if got := r.states(t); got != "off" {
		t.Fatal(got)
	}
	// What was read before it was turned off does not come back with it.
	r.turn(t, true)
	if got := r.states(t); got != noneKnown {
		t.Fatalf("on again: %s", got)
	}
}

func TestVisitorsCauseNoReading(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	r.Look(t.Context())
	before := r.services.reads.Load()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			for range 100 {
				r.Public()
			}
		})
	}
	wg.Wait()
	if now := r.services.reads.Load(); now != before || r.asked != 1 {
		t.Fatalf("5000 visits made %d readings, asked the web server %d times", now-before, r.asked)
	}
}

func TestStates(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*rig)
		want   string
	}{
		{"the mail server stopped", func(r *rig) {
			s := running()
			s["stalwart.service"] = "stopped"
			r.services.set(s)
		}, strings.Replace(allWork, "email=works", "email=problem", 1)},
		{"one of two names of the web server runs", func(r *rig) {
			s := running()
			s["lsws.service"] = "stopped"
			r.services.set(s)
		}, allWork},
		{"the Panel helper stopped", func(r *rig) {
			s := running()
			s["sifruno-broker.service"] = "stopped"
			r.services.set(s)
		}, strings.Replace(allWork, "panel=works", "panel=problem", 1)},
		{"a service that is not in the list", func(r *rig) {
			s := running()
			delete(s, "pdns.service")
			r.services.set(s)
		}, strings.Replace(allWork, "dns=works", "dns=unknown", 1)},
		{"a word the panel does not know", func(r *rig) {
			s := running()
			s["mariadb.service"] = "unknown"
			r.services.set(s)
		}, strings.Replace(allWork, "databases=works", "databases=unknown", 1)},
		{"the web server runs but does not answer", func(r *rig) { r.answers = false }, strings.Replace(allWork, "websites=works", "websites=unknown", 1)},
		{"the list is old or could not be read", func(r *rig) { r.services.list.Available = false }, noneKnown},
		{"another service manager", func(r *rig) { r.services.list.Manager = "launchd" }, noneKnown},
	} {
		r := newRig(t)
		r.turn(t, true)
		c.change(r)
		r.Look(t.Context())
		if got := r.states(t); got != c.want {
			t.Errorf("%s: %s", c.name, got)
		}
	}
}

// A reading that is not renewed stops counting: the page never goes on
// saying that something works.
func TestOldReadingIsNotKnown(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	r.Look(t.Context())
	r.now = r.now.Add(readingLasts - time.Second)
	if got := r.states(t); got != allWork {
		t.Fatalf("still fresh: %s", got)
	}
	r.now = r.now.Add(time.Second)
	view, _ := r.Public()
	if got := r.states(t); got != noneKnown || view.CheckedAt.IsZero() {
		t.Fatalf("old: %s, checked %v", got, view.CheckedAt)
	}
	r.now = r.now.Add(-time.Hour) // the clock was set back
	if got := r.states(t); got != noneKnown {
		t.Fatalf("a reading from the future: %s", got)
	}
}

func TestSince(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	look := func(status string) GroupState {
		t.Helper()
		s := running()
		s["stalwart.service"] = status
		r.services.set(s)
		r.now = r.now.Add(time.Minute)
		r.Look(t.Context())
		return r.group(t, GroupEmail)
	}
	if got := look("running"); got.State != StateWorks || !got.Since.IsZero() {
		t.Fatalf("working at the first look: %+v", got)
	}
	stopped := look("stopped")
	if stopped.State != StateProblem || !stopped.Since.Equal(r.now) {
		t.Fatalf("stopped: %+v", stopped)
	}
	if got := look("stopped"); got != stopped {
		t.Fatalf("still stopped: %+v", got)
	}
	if got := look("unknown"); got.State != StateUnknown || !got.Since.Equal(r.now) {
		t.Fatalf("not known: %+v", got)
	}
	if got := look("stopped"); got != stopped {
		t.Fatalf("a missed reading made the problem a new one: %+v", got)
	}
	if got := look("running"); got.State != StateWorks || !got.Since.Equal(r.now) {
		t.Fatalf("started: %+v", got)
	}
	// Starting is not known at first, and a problem when it does not end.
	if got := look("pending"); got.State != StateUnknown {
		t.Fatalf("starting: %+v", got)
	}
	look("pending")
	if got := look("pending"); got.State != StateProblem {
		t.Fatalf("starting for two minutes: %+v", got)
	}
	if got := look("running"); got.State != StateWorks {
		t.Fatalf("started at last: %+v", got)
	}
}

// A web server that hangs: every website is down, though its service runs.
func TestWebServerThatStaysSilent(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	r.answers = false
	websites := func() string {
		r.Look(t.Context())
		view, _ := r.Public()
		return view.Groups[0].State
	}
	if got := websites(); got != StateUnknown {
		t.Fatalf("at first: %s", got)
	}
	r.now = r.now.Add(startingLasts - time.Second)
	if got := websites(); got != StateUnknown {
		t.Fatalf("before two minutes: %s", got)
	}
	r.now = r.now.Add(time.Second)
	if got := websites(); got != StateProblem {
		t.Fatalf("after two minutes: %s", got)
	}
	r.answers = true
	if got := websites(); got != StateWorks {
		t.Fatalf("it answers again: %s", got)
	}
}

func TestOffered(t *testing.T) {
	ids := func(groups []Group) string {
		var out []string
		for _, g := range groups {
			out = append(out, g.ID)
		}
		return strings.Join(out, " ")
	}
	if got := ids(Offered(true, false, false, true)); got != "websites databases panel" {
		t.Error(got)
	}
	if got := ids(Offered(false, false, false, false)); got != "panel" {
		t.Error(got)
	}
	for _, g := range Offered(true, true, true, true) {
		if len(g.Units) == 0 {
			t.Errorf("%s stands on no service", g.ID)
		}
	}
	// Without a helper the panel works, as it answered.
	if got := unitState(Offered(false, false, false, false)[0].Units, serverinfo.Services{}); got != StateWorks {
		t.Error(got)
	}
}

func TestRunLooksAtOnceWhenTurnedOn(t *testing.T) {
	r := newRig(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	r.turn(t, true)
	deadline := time.Now().Add(10 * time.Second)
	for r.states(t) != allWork {
		if time.Now().After(deadline) {
			t.Fatalf("not looked at: %s", r.states(t))
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	<-done
}

// A look that was still waiting when the page was turned off adds nothing.
func TestLookThatOutlivesTheSwitch(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	r.config.WebAnswers = func(context.Context) bool {
		r.turn(t, false)
		r.turn(t, true)
		return true
	}
	r.Look(t.Context())
	if got := r.states(t); got != noneKnown {
		t.Fatal(got)
	}
}

func TestAnswers(t *testing.T) {
	var host, path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, path = r.Host, r.URL.Path
		w.WriteHeader(404)
	}))
	address := server.Listener.Addr().String()
	if !Answers(address)(t.Context()) || host != "status-page.invalid" || path != "/" {
		t.Fatalf("an error page is an answer; asked %s %s", host, path)
	}
	server.Close()
	if Answers(address)(t.Context()) {
		t.Fatal("a closed port answered")
	}
	// A server that accepts and says nothing.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if Answers(silent.Addr().String())(ctx) {
		t.Fatal("silence is an answer")
	}
}

func TestMessages(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	at := func(d time.Duration) time.Time { return r.now.Add(d) }
	write := func(kind, text string, starts, ends time.Time) {
		t.Helper()
		if err := r.Write(kind, text, starts, ends, r.revision(t)); err != nil {
			t.Fatal(err)
		}
	}
	admin := func() []ViewMessage { view, _, _, _ := r.Admin(); return view.Messages }

	write(KindProblem, " Email is slow.\r\nWe are on it. ", time.Time{}, time.Time{})
	r.now = at(time.Minute)
	write(KindMaintenance, "New disks.", at(time.Hour), at(2*time.Hour))
	view, _ := r.Public()
	if len(view.Messages) != 2 || view.Messages[0].State != StatePlanned || view.Messages[1].State != StateOpen || view.Messages[1].Texts[0].Text != "Email is slow.\nWe are on it." {
		t.Fatalf("written: %+v", view.Messages)
	}
	for _, m := range view.Messages {
		if m.ID != "" {
			t.Fatal("a visitor gets an id")
		}
	}
	works, problem := admin()[0].ID, admin()[1].ID
	if works == "" || problem == "" || works == problem {
		t.Fatalf("ids %q %q", works, problem)
	}

	// An update goes under the first text, and can move the end.
	if err := r.Update(works, "It takes longer.", at(3*time.Hour), r.revision(t)); err != nil {
		t.Fatal(err)
	}
	if m := admin()[0]; len(m.Texts) != 2 || !m.Ends.Equal(at(3*time.Hour)) {
		t.Fatalf("updated: %+v", m)
	}
	r.now = at(150 * time.Minute)
	if m := admin()[0]; m.State != StateNow {
		t.Fatalf("during: %+v", m)
	}
	// Past its end it is over by itself, and under what is still open.
	r.now = at(time.Hour)
	if got := admin(); got[0].ID != problem || got[1].State != StateOver {
		t.Fatalf("over: %+v", got)
	}
	// A later end brings it back.
	if err := r.Update(works, "Not done yet.", at(time.Hour), r.revision(t)); err != nil {
		t.Fatal(err)
	}
	if got := admin(); got[0].State != StateNow {
		t.Fatalf("back: %+v", got)
	}

	if err := r.Close(problem, "Fixed.", r.revision(t)); err != nil {
		t.Fatal(err)
	}
	closed := admin()[1]
	if closed.State != StateClosed || !closed.ClosedAt.Equal(r.now) || len(closed.Texts) != 2 {
		t.Fatalf("closed: %+v", closed)
	}
	for name, err := range map[string]error{"update": r.Update(problem, "More", time.Time{}, r.revision(t)), "close": r.Close(problem, "", r.revision(t))} {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%s a closed one: %v", name, err)
		}
	}
	// It stays for KeptFor, and then it is gone, for an admin too.
	r.now = closed.ClosedAt.Add(KeptFor - time.Second)
	if got := len(admin()); got != 2 {
		t.Fatalf("before KeptFor: %d messages", got)
	}
	r.now = closed.ClosedAt.Add(KeptFor)
	for _, m := range admin() {
		if m.ID == problem {
			t.Fatal("still there after KeptFor")
		}
	}
	// Removing takes one away at once, and a change drops the old from disk.
	if err := r.Remove(works, r.revision(t)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.Path())
	if err != nil || strings.Contains(string(raw), "New disks") || strings.Contains(string(raw), "Email is slow") {
		t.Fatalf("on disk: %s %v", raw, err)
	}
	if err := r.Remove(works, r.revision(t)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removed twice: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	r := newRig(t)
	if err := r.Write(KindMaintenance, "New disks.", r.now.Add(time.Hour), r.now.Add(2*time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	if err := r.Write(KindProblem, "Slow.", time.Time{}, time.Time{}, 1); err != nil {
		t.Fatal(err)
	}
	view, _, _, _ := r.Admin()
	problem, works := view.Messages[0].ID, view.Messages[1].ID
	hour := func(n int) time.Time { return r.now.Add(time.Duration(n) * time.Hour) }
	none := time.Time{}
	before, err := os.ReadFile(r.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		err   error
		field string
		why   string
	}{
		{"nothing written", r.Write(KindProblem, " \n\u200b", none, none, 2), "text", "Nothing was written."},
		{"1001 letters", r.Write(KindProblem, strings.Repeat("a", 1001), none, none, 2), "text", "The message is 1001 letters long; it can be at most 1000."},
		{"a control character", r.Write(KindProblem, "a\x07", none, none, 2), "text", "hidden control character"},
		{"not UTF-8", r.Write(KindProblem, "a\xff", none, none, 2), "text", "not valid text"},
		{"no kind", r.Write("", "a", none, none, 2), "kind", "Choose whether"},
		{"a problem with an end", r.Write(KindProblem, "a", none, hour(1), 2), "kind", "Only maintenance"},
		{"no start", r.Write(KindMaintenance, "a", none, hour(1), 2), "starts", "needs the time it starts"},
		{"no end", r.Write(KindMaintenance, "a", hour(1), none, 2), "ends", "needs the time it ends"},
		{"an end before the start", r.Write(KindMaintenance, "a", hour(2), hour(1), 2), "ends", "before it starts"},
		{"an end that passed", r.Write(KindMaintenance, "a", hour(-2), hour(-1), 2), "ends", "has passed already"},
		{"an end in two years", r.Write(KindMaintenance, "a", hour(1), hour(2*366*24), 2), "ends", "more than a year"},
		{"an update with no text", r.Update(works, "", none, 2), "text", "Nothing was written."},
		{"an update that ends before the start", r.Update(works, "a", r.now.Add(time.Minute), 2), "ends", "before it starts"},
		{"an end for a problem", r.Update(problem, "a", hour(1), 2), "ends", "Only maintenance"},
		{"a last text that is too long", r.Close(problem, strings.Repeat("a", 1001), 2), "text", "1001 letters"},
	} {
		var field *FieldError
		if !errors.As(c.err, &field) || field.Field != c.field || !strings.Contains(field.Why, c.why) {
			t.Errorf("%s: %v", c.name, c.err)
		}
	}
	for name, err := range map[string]error{"switch": r.SetEnabled(true, 1), "write": r.Write(KindProblem, "a", none, none, 1), "update": r.Update(problem, "a", none, 1), "close": r.Close(problem, "", 1), "remove": r.Remove(problem, 1)} {
		if !errors.Is(err, ErrStale) {
			t.Errorf("%s over a newer record: %v", name, err)
		}
	}
	for name, err := range map[string]error{"update": r.Update("no-such", "a", none, 2), "close": r.Close("no-such", "", 2), "remove": r.Remove("no-such", 2)} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s nothing: %v", name, err)
		}
	}
	if after, err := os.ReadFile(r.Path()); err != nil || string(after) != string(before) {
		t.Fatalf("a refusal changed the record: %s %v", after, err)
	}
}

func TestLimits(t *testing.T) {
	r := newRig(t)
	none := time.Time{}
	for range MaxOpen {
		if err := r.Write(KindProblem, strings.Repeat("😀", MaxText), none, none, r.revision(t)); err != nil {
			t.Fatal(err)
		}
	}
	var field *FieldError
	if err := r.Write(KindProblem, "One more", none, none, r.revision(t)); !errors.As(err, &field) || !strings.Contains(field.Why, "Close one first") {
		t.Fatalf("one too many: %v", err)
	}
	view, _, _, _ := r.Admin()
	id := view.Messages[0].ID
	for range MaxTexts - 1 {
		if err := r.Update(id, strings.Repeat("<", MaxText), none, r.revision(t)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Update(id, "One more", none, r.revision(t)); !errors.As(err, &field) || !strings.Contains(field.Why, "Close it and write a new one") {
		t.Fatalf("one text too many: %v", err)
	}
	if err := r.Close(id, "A last word always fits.", r.revision(t)); err != nil {
		t.Fatal(err)
	}
	// Only so many closed ones stay, the newest.
	for range MaxClosed + 3 {
		r.now = r.now.Add(time.Minute)
		if err := r.Write(KindProblem, "Short", none, none, r.revision(t)); err != nil {
			t.Fatal(err)
		}
		view, _, _, _ := r.Admin()
		if err := r.Close(view.Messages[0].ID, "", r.revision(t)); err != nil {
			t.Fatal(err)
		}
	}
	view, _, _, _ = r.Admin()
	if len(view.Messages) != MaxOpen-1+MaxClosed {
		t.Fatalf("%d messages kept", len(view.Messages))
	}
	for _, m := range view.Messages {
		if m.ID == id {
			t.Fatal("the oldest closed one stayed")
		}
	}
	// The largest record is read back.
	before := r.revision(t)
	r.open(t)
	if got := r.revision(t); got != before {
		t.Fatalf("read back revision %d, want %d", got, before)
	}
}

func TestRecordOutlivesARestart(t *testing.T) {
	r := newRig(t)
	r.turn(t, true)
	if err := r.Write(KindMaintenance, "New disks.", r.now.Add(time.Hour), r.now.Add(2*time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	want, _ := r.Public()
	r.open(t)
	got, on := r.Public()
	if !on || len(got.Messages) != 1 || got.Messages[0].Texts[0] != want.Messages[0].Texts[0] || !got.Messages[0].Ends.Equal(want.Messages[0].Ends) || r.states(t) != noneKnown {
		t.Fatalf("after a restart: %v %+v", on, got)
	}
	info, err := os.Stat(r.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("the file: %v %v", info, err)
	}
}

// A damaged file is an error for the admin and no page for a visitor, never
// an empty record a save would replace it with.
func TestUnreadableRecord(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":        "{",
		"another version": `{"version":2,"page":{"enabled":true,"messages":[],"revision":1}}`,
		"an unknown key":  `{"version":1,"page":{"enabled":true,"messages":[],"revision":1,"html":""}}`,
		"revision 0":      `{"version":1,"page":{"enabled":true,"messages":[],"revision":0}}`,
		"two values":      `{"version":1,"page":{"enabled":true,"messages":[],"revision":1}} {}`,
		"a strange kind":  `{"version":1,"page":{"enabled":true,"messages":[{"id":"a","kind":"x","texts":[{"at":"2027-01-01T10:00:00Z","text":"a"}]}],"revision":1}}`,
		"a strange text":  `{"version":1,"page":{"enabled":true,"messages":[{"id":"a","kind":"problem","texts":[{"at":"2027-01-01T10:00:00Z","text":"a\u0007"}]}],"revision":1}}`,
	} {
		r := newRig(t)
		if err := os.WriteFile(r.Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		r.open(t)
		if _, on := r.Public(); on {
			t.Errorf("%s: the page is on", name)
		}
		if _, _, _, err := r.Admin(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
		if err := r.SetEnabled(true, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: a change: %v", name, err)
		}
		if now, err := os.ReadFile(r.Path()); err != nil || string(now) != raw {
			t.Errorf("%s: the file was changed: %s %v", name, now, err)
		}
		// Moved out of the way, the panel goes on without a restart.
		if err := os.Remove(r.Path()); err != nil {
			t.Fatal(err)
		}
		r.turn(t, true)
	}
}
