package aiauto

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const site = "0123456789abcdef0123456789abcdef"

func siteN(n int) string { return fmt.Sprintf("%032x", n) }

type clock struct{ at time.Time }

func (c *clock) now() time.Time       { return c.at }
func (c *clock) wait(d time.Duration) { c.at = c.at.Add(d) }
func newClock() *clock                { return &clock{time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)} }
func agreement(domain string) Agreement {
	return Agreement{Domain: domain, By: "amina", Service: "api.example.test", Revision: 3, Ceilings: map[string]string{"memory_limit": "512M"}}
}
func raise(from, to string) Change {
	return Change{Setting: "memory_limit", From: from, To: to, Set: map[string]string{"memory_limit": to}, Revision: 7}
}
func open(t *testing.T, dir string, c *clock) *Store {
	t.Helper()
	s, err := Open(dir, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func folder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "ai-auto")
}

func on(t *testing.T, s *Store, id string, lines ...string) uint64 {
	t.Helper()
	e, _ := s.Get(id)
	if err := s.TurnOn(id, agreement("example.com"), e, nil, lines); err != nil {
		t.Fatal(err)
	}
	e, _ = s.Get(id)
	return e.Turn
}

// The lines are what PHP 8.3 wrote when it was made to run into each limit.
func TestHits(t *testing.T) {
	now := map[string]string{"memory_limit": "32M", "post_max_size": "1M", "max_execution_time": "30", "max_input_time": "60", "max_input_vars": "1000", "upload_max_filesize": "1M"}
	const prefix = "2026-12-27 10:00:00.123456 [NOTICE] [1234] [T0] [203.0.113.7:50000#u1:lsapi] [STDERR] "
	for name, c := range map[string]struct{ line, want string }{
		"memory":                  {prefix + "PHP Fatal error:  Allowed memory size of 33554432 bytes exhausted (tried to allocate 23072768 bytes) in /home/a/public_html/mem.php on line 1", "memory_limit"},
		"memory, no prefix":       {"PHP Fatal error:  Allowed memory size of 33554432 bytes exhausted (tried to allocate 1 bytes) in /x on line 1", "memory_limit"},
		"run time":                {prefix + "PHP Fatal error:  Maximum execution time of 30 seconds exceeded in /x on line 1", "max_execution_time"},
		"input time":              {prefix + "PHP Fatal error:  Maximum execution time of 60 seconds exceeded in Unknown on line 0", "max_input_time"},
		"form fields":             {prefix + "PHP Warning:  PHP Request Startup: Input variables exceeded 1000. To increase the limit change max_input_vars in php.ini. in Unknown on line 0", "max_input_vars"},
		"form fields, 7.4":        {prefix + "PHP Warning:  Unknown: Input variables exceeded 1000. To increase the limit change max_input_vars in php.ini. in Unknown on line 0", "max_input_vars"},
		"form post":               {prefix + "PHP Warning:  PHP Request Startup: POST Content-Length of 2097154 bytes exceeds the limit of 1048576 bytes in Unknown on line 0", "post_max_size"},
		"form post, 7.4":          {prefix + "PHP Warning:  POST Content-Length of 2097154 bytes exceeds the limit of 1048576 bytes in Unknown on line 0", "post_max_size"},
		"another number":          {prefix + "PHP Fatal error:  Allowed memory size of 268435456 bytes exhausted (tried to allocate 1 bytes) in /x on line 1", ""},
		"another run time":        {prefix + "PHP Fatal error:  Maximum execution time of 5 seconds exceeded in /x on line 1", ""},
		"a number too long":       {prefix + "PHP Fatal error:  Allowed memory size of 9999999999999999999999 bytes exhausted", ""},
		"in somebody's text":      {prefix + "PHP Warning:  Undefined array key \"PHP Fatal error:  Allowed memory size of 33554432 bytes exhausted\" in /x on line 1", ""},
		"a second mark in text":   {prefix + "said: [STDERR] PHP Fatal error:  Allowed memory size of 33554432 bytes exhausted", ""},
		"the program's own words": {prefix + "Allowed memory size of 33554432 bytes exhausted", ""},
		"memory of the server":    {prefix + "PHP Fatal error:  Out of memory (allocated 33554432) (tried to allocate 1 bytes) in /x on line 1", ""},
		"an upload":               {prefix + "PHP Warning:  The uploaded file exceeds the upload_max_filesize directive in php.ini", ""},
		"nothing":                 {"", ""},
	} {
		got := ""
		for _, h := range Hits([]string{c.line}, now) {
			got += h.Setting
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// With both times the same, PHP's line does not say which: the run time.
	both := map[string]string{"max_execution_time": "60", "max_input_time": "60"}
	if got := Hits([]string{"PHP Fatal error:  Maximum execution time of 60 seconds exceeded"}, both); len(got) != 1 || got[0].Setting != "max_execution_time" {
		t.Errorf("both times the same: %v", got)
	}
	// A limit that is not known, or is no limit, is never hit.
	memory := prefix + "PHP Fatal error:  Allowed memory size of 33554432 bytes exhausted"
	for _, value := range []string{"", "-1", "0", "32MB", "33554433"} {
		if got := Hits([]string{memory}, map[string]string{"memory_limit": value}); len(got) != 0 {
			t.Errorf("%q: %v", value, got)
		}
	}
	for setting, value := range map[string]string{"memory_limit": "32M", "max_execution_time": "30", "max_input_vars": "1000"} {
		kind := "PHP Fatal error:  "
		if setting == "max_input_vars" {
			kind = "PHP Warning:  Unknown: "
		}
		if got := Hits([]string{kind + Said(setting, value) + "."}, now); len(got) != 1 || got[0].Setting != setting {
			t.Errorf("%s: what the panel says the log said is not what the log says: %q", setting, Said(setting, value))
		}
	}
}

func lines(from, to int) []string {
	out := []string{}
	for i := from; i < to; i++ {
		out = append(out, fmt.Sprintf("line %d", i))
	}
	return out
}

func TestNewLines(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site, lines(0, 3)...)
	look := func(tail []string) string {
		t.Helper()
		return strings.Join(s.Look(site, turn, "example.com", tail), ",")
	}
	want := func(name, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: %q, want %q", name, got, want)
		}
	}
	want("what was there when it was turned on", look(lines(0, 3)), "")
	want("two more", look(lines(0, 5)), "line 3,line 4")
	want("the same again", look(lines(0, 5)), "")
	want("the end moved on", look(lines(2, 6)), "line 5")
	// The panel starts again: what was seen is still seen.
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	s = open(t, dir, c)
	want("after a restart", look(lines(2, 6)), "")
	want("after a restart, one more", look(lines(2, 7)), "line 6")
	// Rotated: no log for a moment, then a new one.
	want("no log", look(nil), "")
	want("the log is back as it was", look(lines(2, 7)), "")
	want("a new log", look([]string{"new 0", "new 1"}), "new 0,new 1")
	want("the new log again", look([]string{"new 0", "new 1", "new 2"}), "new 2")
	want("the old log in its place again", look(lines(2, 7)), "")
	want("the old log goes on", look(lines(2, 8)), "line 7")
	want("and on", look(lines(2, 9)), "line 8")
	// More lines than one look reads: all of it is newer.
	if got := s.Look(site, turn, "example.com", lines(1000, 1200)); len(got) != 200 {
		t.Fatalf("a flood: %d", len(got))
	}
	want("the flood again", look(lines(1000, 1200)), "")
	// A line with no time of its own, such as the end of a stack trace, says
	// the same each time: it hides nothing before it.
	again := slices.Concat(lines(1100, 1200), []string{"hit", "#0 {main}"})
	want("a line that will repeat", look(again), "hit,#0 {main}")
	again = append(again, "hit", "#0 {main}")
	want("the same two again", look(again), "hit,#0 {main}")
	want("and no third time", look(again), "")
	want("one repeated at the end", look(append(again, "other", "line 1199")), "other,line 1199")
	same := slices.Repeat([]string{"x"}, 200)
	if got := s.Look(site, turn, "example.com", same); len(got) != 200 {
		t.Fatalf("a new log of one line: %d", len(got))
	}
	want("the same line only, over all that is read", look(same), "")
	if e, _ := s.Get(site); len(e.Seen) > maxSeen {
		t.Fatalf("%d lines remembered", len(e.Seen))
	}
	// Turned on again: the log as it is then is old, and the old turn is over.
	next := on(t, s, site, "a", "b")
	if got := s.Look(site, turn, "example.com", []string{"a", "b", "c"}); got != nil {
		t.Fatalf("a look of the turn before: %v", got)
	}
	turn = next
	want("turned on again", look([]string{"a", "b", "c"}), "c")
	// Suspended: what was written until it is looked at again is old.
	s.Pause(site)
	want("while suspended", look([]string{"a", "b", "c", "d", "e"}), "")
	want("after it", look([]string{"a", "b", "c", "d", "e", "f"}), "f")
}

func TestOneChangeADay(t *testing.T) {
	c := newClock()
	s := open(t, folder(t), c)
	turn := on(t, s, site)
	bound := func(name string, err error, want Bound) {
		t.Helper()
		if want == "" && err != nil || want != "" && !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %q", name, err, want)
		}
	}
	bound("ask", s.Ask(site, turn), "")
	bound("begin", s.Begin(site, turn, raise("128M", "256M")), "")
	if err := s.Ask(site, turn); !errors.Is(err, ErrBegun) {
		t.Fatalf("asked while a change is not finished: %v", err)
	}
	if err := s.Begin(site, turn, raise("128M", "256M")); !errors.Is(err, ErrBegun) {
		t.Fatalf("begun twice: %v", err)
	}
	if done, ok := s.Done(site); !ok || done.To != "256M" || !done.At.Equal(c.at) {
		t.Fatalf("%+v %v", done, ok)
	}
	if _, ok := s.Done(site); ok {
		t.Fatal("done twice")
	}
	bound("a second change", s.Begin(site, turn, raise("256M", "384M")), ResultWaiting)
	bound("a second request", s.Ask(site, turn), ResultWaiting)
	// Off and on again wins nothing.
	if err := s.TurnOff(site); err != nil {
		t.Fatal(err)
	}
	if err := s.Begin(site, turn, raise("256M", "384M")); !errors.Is(err, ErrEnded) {
		t.Fatalf("begun while off: %v", err)
	}
	turn = on(t, s, site)
	bound("after off and on", s.Ask(site, turn), ResultWaiting)
	c.wait(Day - time.Second)
	bound("a second too early", s.Ask(site, turn), ResultWaiting)
	c.wait(time.Second)
	bound("a day later", s.Ask(site, turn), "")
	// The three requests of a day, without an answer that could be used.
	c.wait(Day)
	for range AsksPerSite {
		bound("ask", s.Ask(site, turn), "")
	}
	bound("one more", s.Ask(site, turn), ResultAsked)
	c.wait(-time.Hour)
	bound("the clock was put back", s.Ask(site, turn), ResultAsked)
	c.wait(time.Hour + Day)
	bound("the day after", s.Ask(site, turn), "")
	// A change that failed used up the day too.
	bound("begin", s.Begin(site, turn, raise("256M", "384M")), "")
	s.Failed(site, ResultNotChanged)
	bound("after one that failed", s.Begin(site, turn, raise("256M", "384M")), ResultWaiting)
	if e, _ := s.Get(site); e.Last == nil || e.Last.Result != ResultNotChanged || e.Pending != nil || len(e.Changes) != 1 {
		t.Fatalf("%+v", e)
	}
}

// A clock that ran far ahead does not hold a website up for years, and never
// makes a file the panel cannot read.
func TestAWrongClock(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site)
	c.wait(10000 * time.Hour)
	for range AsksPerSite {
		if err := s.Ask(site, turn); err != nil {
			t.Fatal(err)
		}
	}
	c.wait(-10000 * time.Hour)
	for range AsksPerSite {
		if err := s.Ask(site, turn); err != nil {
			t.Fatal(err)
		}
	}
	open(t, dir, c)
}

func TestTheServersBounds(t *testing.T) {
	c := newClock()
	s := open(t, folder(t), c)
	turns := map[int]uint64{}
	for n := range 12 {
		turns[n] = on(t, s, siteN(n))
	}
	for n := range ChangesPerServer {
		if err := errors.Join(s.Ask(siteN(n), turns[n]), s.Begin(siteN(n), turns[n], raise("128M", "256M"))); err != nil {
			t.Fatal(err)
		}
		s.Done(siteN(n))
	}
	if err := s.Ask(siteN(9), turns[9]); !errors.Is(err, Bound(ResultServer)) {
		t.Fatalf("the sixth change of the day: %v", err)
	}
	c.wait(Day)
	asked := 0
	for range AsksPerSite {
		for n := range 12 {
			if s.Ask(siteN(n), turns[n]) == nil {
				asked++
			}
		}
	}
	if asked != AsksPerServer {
		t.Fatalf("%d requests in a day", asked)
	}
	// The request that was the server's last of the day may still lead to its
	// change.
	if err := s.Begin(siteN(0), turns[0], raise("256M", "384M")); err != nil {
		t.Fatal(err)
	}
}

// The panel stops between writing a change down and hearing that it is made.
func TestAChangeSurvivesARestart(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site, lines(0, 2)...)
	if got := s.Look(site, turn, "example.com", lines(0, 4)); len(got) != 2 {
		t.Fatal(got)
	}
	if err := s.Ask(site, turn); err != nil {
		t.Fatal(err)
	}
	// It stops while the service is asked: the lines are used up.
	s = open(t, dir, c)
	if got := s.Look(site, turn, "example.com", lines(0, 4)); got != nil {
		t.Fatalf("the same lines again: %v", got)
	}
	if err := s.Begin(site, turn, raise("128M", "256M")); err != nil {
		t.Fatal(err)
	}
	// It stops while the account service is asked.
	s = open(t, dir, c)
	e, _ := s.Get(site)
	if e.Pending == nil || e.Pending.To != "256M" || !e.Tried.Equal(c.at) {
		t.Fatalf("%+v", e)
	}
	c.wait(3 * Day)
	if err := s.Begin(site, turn, raise("128M", "256M")); !errors.Is(err, ErrBegun) {
		t.Fatalf("begun again: %v", err)
	}
	if _, ok := s.Done(site); !ok {
		t.Fatal("not done")
	}
	s = open(t, dir, c)
	if e, _ = s.Get(site); e.Pending != nil || len(e.Changes) != 1 || e.Panel["memory_limit"] != "256M" || e.Last.Result != ResultRaised {
		t.Fatalf("%+v", e)
	}
}

func TestStops(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site)
	for n := range RaisesPerLimit {
		if err := s.Begin(site, turn, raise("128M", fmt.Sprint(200+n)+"M")); err != nil {
			t.Fatal(err)
		}
		s.Done(site)
		c.wait(Day)
	}
	e, _ := s.Get(site)
	if e.Raises("memory_limit") != RaisesPerLimit || e.Raises("max_input_vars") != 0 {
		t.Fatalf("%+v", e.Changes)
	}
	if s.Stop(site, turn+1, StopStillHit, "memory_limit") {
		t.Fatal("stopped by another turn")
	}
	if !s.Stop(site, turn, StopStillHit, "memory_limit") || s.Stop(site, turn, StopDown, "") {
		t.Fatal("not stopped once")
	}
	if err := s.Ask(site, turn); !errors.Is(err, ErrEnded) {
		t.Fatalf("asked after it stopped: %v", err)
	}
	if s.Look(site, turn, "example.com", []string{"x"}) != nil {
		t.Fatal("looked after it stopped")
	}
	s = open(t, dir, c)
	if e, _ = s.Get(site); e.On || e.Stopped == nil || e.Stopped.Why != StopStillHit || e.Stopped.Setting != "memory_limit" {
		t.Fatalf("%+v", e)
	}
	// On again: a person has looked, so the three are counted anew.
	c.wait(time.Second)
	on(t, s, site)
	if e, _ = s.Get(site); e.Stopped != nil || e.Raises("memory_limit") != 0 || len(e.Changes) != RaisesPerLimit {
		t.Fatalf("%+v", e)
	}
	// A person's change stops it, and a limit it put back is no longer told.
	if !s.Hand(site, map[string]string{"memory_limit": "128M"}) {
		t.Fatal("not stopped by hand")
	}
	if e, _ = s.Get(site); e.On || e.Stopped.Why != StopHand || !e.Changes[0].Undone || !e.Changes[2].Undone {
		t.Fatalf("%+v", e)
	}
	if s.Hand(siteN(5), nil) {
		t.Fatal("a website that never had it")
	}
	if err := s.Drop(site); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(site); ok {
		t.Fatal("still there")
	}
}

// The home page went down with the second raise of a limit. Putting back that
// one is enough: the value it goes back to is the first raise's.
func TestTheRaiseThatTookTheHomePageDown(t *testing.T) {
	for _, first := range []map[string]string{nil, {"memory_limit": "256M", "max_input_vars": "2000"}} {
		c := newClock()
		s := open(t, folder(t), c)
		turn := on(t, s, site)
		for _, change := range []Change{raise("128M", "192M"), raise("192M", "256M")} {
			if err := s.Begin(site, turn, change); err != nil {
				t.Fatal(err)
			}
			s.Done(site)
			c.wait(Day)
		}
		if !s.Stop(site, turn, StopDown, "memory_limit") {
			t.Fatal("not stopped")
		}
		if first != nil {
			s.Hand(site, first)
		}
		if e, _ := s.Get(site); e.Stopped == nil {
			t.Fatal("another setting ended the warning")
		}
		s.Hand(site, map[string]string{"memory_limit": "192M"})
		if e, _ := s.Get(site); e.On || e.Stopped != nil {
			t.Fatalf("still warned of after %v: %+v", first, e.Stopped)
		}
	}
}

// However the clock is set, and however many other limits were raised in
// between, no limit gets a fourth raise in one turn.
func TestThreeRaisesOfOneLimit(t *testing.T) {
	c := newClock()
	s := open(t, folder(t), c)
	turn := on(t, s, site)
	c.wait(-30 * Day)
	for _, setting := range Limits {
		for n := range RaisesPerLimit {
			change := raise("100", fmt.Sprint(200+n))
			change.Setting, change.Set = setting, map[string]string{setting: change.To}
			if err := s.Begin(site, turn, change); err != nil {
				t.Fatal(err)
			}
			s.Done(site)
			c.wait(Day)
		}
	}
	e, _ := s.Get(site)
	for _, setting := range Limits {
		if n := e.Raises(setting); n != RaisesPerLimit {
			t.Errorf("%s was raised %d times and %d are counted", setting, RaisesPerLimit, n)
		}
	}
	// Turned on again in the same second, they are counted anew.
	on(t, s, site)
	if e, _ = s.Get(site); e.Raises("memory_limit") != 0 {
		t.Fatalf("%+v", e.Changes)
	}
}

// Turned on again from settings that were read before or during a raise.
func TestTurnOnBesideAChange(t *testing.T) {
	c := newClock()
	s := open(t, folder(t), c)
	turn := on(t, s, site)
	before, _ := s.Get(site)
	refused := func(name string, was Site) {
		t.Helper()
		if err := s.TurnOn(site, agreement("example.com"), was, nil, nil); !errors.Is(err, ErrBegun) {
			t.Fatalf("%s: %v", name, err)
		}
		if e, _ := s.Get(site); e.Turn != turn {
			t.Fatalf("%s: another turn", name)
		}
	}
	if err := s.Begin(site, turn, raise("128M", "256M")); err != nil {
		t.Fatal(err)
	}
	during, _ := s.Get(site)
	refused("read before it, saved during it", before)
	refused("read and saved during it", during)
	s.Done(site)
	refused("read before it, saved after it", before)
	refused("read during it, saved after it", during)
	if e, _ := s.Get(site); e.Panel["memory_limit"] != "256M" {
		t.Fatalf("%+v", e)
	}
	on(t, s, site)
}

func TestTurnOnIsChecked(t *testing.T) {
	c := newClock()
	s := open(t, folder(t), c)
	for name, edit := range map[string]func(a *Agreement){
		"no service":       func(a *Agreement) { a.Service = "" },
		"a version":        func(a *Agreement) { a.Ceilings = map[string]string{"php_version": "8.4"} },
		"an upload":        func(a *Agreement) { a.Ceilings = map[string]string{"upload_max_filesize": "64M"} },
		"no limit":         func(a *Agreement) { a.Ceilings = map[string]string{"memory_limit": "-1"} },
		"a control letter": func(a *Agreement) { a.By = "a\nb" },
		"a very long name": func(a *Agreement) { a.By = strings.Repeat("a", 300) },
	} {
		a := agreement("example.com")
		if edit(&a); s.TurnOn(site, a, Site{}, nil, nil) == nil {
			t.Errorf("%s was kept", name)
		}
		if len(s.All()) != 0 {
			t.Fatalf("%s left an entry", name)
		}
	}
	if s.TurnOn("../../etc/passwd", agreement("x"), Site{}, nil, nil) == nil {
		t.Error("not an id")
	}
	for n := range MaxSites {
		on(t, s, siteN(n))
	}
	if err := s.TurnOn(site, agreement("example.com"), Site{}, nil, nil); !errors.Is(err, ErrFull) {
		t.Fatalf("one too many: %v", err)
	}
	on(t, s, siteN(1)) // one that has it may change it
}

func TestTheFile(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site, "a secret line of the log")
	s.Look(site, turn, "example.com", []string{"another secret line"})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("%v %v", info.Mode(), err)
	}
	good, _ := os.ReadFile(s.Path())
	if strings.Contains(string(good), "secret") {
		t.Fatal("the file holds words of the log")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp-*")); len(left) != 0 {
		t.Fatal(left)
	}
	want := s.All()
	if got := open(t, dir, c).All(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%+v", got, want)
	}
	// Damaged, in part or whole, or of another version: nothing is on.
	for name, raw := range map[string]string{
		"cut":             string(good[:len(good)/2]),
		"empty":           "",
		"not JSON":        "on",
		"a newer version": strings.Replace(string(good), `"version":1`, `"version":2`, 1),
		"another field":   strings.Replace(string(good), `"version":1`, `"version":1,"x":1`, 1),
		"no list":         `{"version":1}`,
		"two lists":       string(good) + string(good),
		"another limit":   strings.Replace(string(good), "memory_limit", "disable_functions", 1),
		"no limit":        strings.Replace(string(good), "512M", "-1", 1),
		"another id":      strings.Replace(string(good), site, "x", 1),
		"no turn":         strings.Replace(string(good), `"turn":1`, `"turn":0`, 1),
		"too long":        string(good) + strings.Repeat(" ", maxFileBytes),
	} {
		if raw == string(good) {
			t.Fatalf("%s changed nothing", name)
		}
		if err := os.WriteFile(s.Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir, c.now); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A disk that refuses the file: the step is not taken.
func TestNothingWithoutTheFile(t *testing.T) {
	dir, c := folder(t), newClock()
	s := open(t, dir, c)
	turn := on(t, s, site)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if s.Ask(site, turn) == nil || s.Begin(site, turn, raise("128M", "256M")) == nil {
		t.Fatal("a step was taken that is not written down")
	}
	if e, _ := s.Get(site); e.Pending != nil || len(e.Asked) != 0 || !e.Tried.IsZero() {
		t.Fatalf("%+v", e)
	}
}
