package customerrequests

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	now    = time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	siteA  = strings.Repeat("a", 32)
	siteB  = strings.Repeat("b", 32)
	alice  = Customer{Username: "alice", Since: now.Add(-100 * Day)}
	bob    = Customer{Username: "bob", Since: now.Add(-100 * Day)}
	alice2 = Customer{Username: "alice", Since: now.Add(-Day)}
)

func openStore(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "customer-requests"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ask(who Customer, website, kind, text string) Request {
	return Request{Website: website, Domain: "example.com", Customer: who, By: who.Username, Kind: kind, Text: text}
}

func mustSend(t *testing.T, s *Store, r Request, at time.Time) Request {
	t.Helper()
	got, err := s.Send(r, at)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func mustAll(t *testing.T, s *Store, at time.Time) []Request {
	t.Helper()
	got, err := s.All(at)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The texts' rules; the panel's side is in customer-requests.test.mjs.
func TestTexts(t *testing.T) {
	for _, c := range []struct{ name, kind, in, want, why string }{
		{"a kind alone is enough", KindDisk, " \n", "", ""},
		{"something else needs words", KindOther, " \u200b ", "", "Write what you need."},
		{"no such kind", "money", "x", "", "Choose what you ask for."},
		{"lines from any browser", KindPHP, " One\r\nTwo\u2028Three ", "One\nTwo\nThree", ""},
		{"1000 letters of four bytes", KindOther, strings.Repeat("😀", 1000), strings.Repeat("😀", 1000), ""},
		{"1001 letters", KindOther, strings.Repeat("a", 1001), "", "The text is 1001 letters long; it can be at most 1000. Shorten it."},
		{"a hidden control character", KindOther, "A\x07B", "", "The text has a hidden control character. Write it again without it."},
		{"not UTF-8", KindOther, "A\xffB", "", "The text is not valid text."},
	} {
		got, err := CleanText(c.kind, c.in)
		if got != c.want || (err == nil) != (c.why == "") || (err != nil && err.Error() != c.why) {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
	}
	if _, err := CleanNote(strings.Repeat("a", 501)); err == nil || err.Error() != "The note is 501 letters long; it can be at most 500. Shorten it." {
		t.Errorf("a note of 501 letters: %v", err)
	}
}

func TestSendAnswerAndRead(t *testing.T) {
	s := openStore(t)
	first := mustSend(t, s, ask(alice, siteA, KindDisk, " 5 GB more "), now)
	if first.Text != "5 GB more" || first.State != StateOpen || first.Revision != 1 || len(first.ID) != 32 {
		t.Fatalf("%+v", first)
	}
	second := mustSend(t, s, ask(bob, siteA, KindPHP, ""), now.Add(time.Minute))
	if got := mustAll(t, s, now); len(got) != 2 || got[0].ID != second.ID {
		t.Fatalf("newest first: %+v", got)
	}
	// The same website is on both customers' lists: each sees its own only,
	// and so does a later login with the same username.
	for who, want := range map[Customer]int{alice: 1, bob: 1, alice2: 0} {
		if got, err := s.Of(siteA, who, now); err != nil || len(got) != want {
			t.Errorf("%s since %s sees %+v, %v", who.Username, who.Since, got, err)
		}
	}
	if got, _ := s.Of(siteB, alice, now); len(got) != 0 {
		t.Errorf("another website: %+v", got)
	}

	done, err := s.Answer(first.ID, StateDone, " You have 10 GB now. ", "admin", false, 1, now.Add(time.Hour))
	if err != nil || done.State != StateDone || done.Note != "You have 10 GB now." || done.AnsweredBy != "admin" || done.Revision != 2 || !done.ClosedAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("%+v %v", done, err)
	}
	// A second admin had the page open.
	if seen, err := s.Answer(first.ID, StateDeclined, "No", "other", false, 1, now); !errors.Is(err, ErrStale) || seen.Note != "You have 10 GB now." {
		t.Fatalf("a second answer: %+v %v", seen, err)
	}
	if _, err := s.Answer(second.ID, StateDone, "", "admin", false, 7, now); !errors.Is(err, ErrStale) {
		t.Fatalf("a revision nobody saw: %v", err)
	}
	if _, err := s.Answer(second.ID, StateWithdrawn, "", "admin", false, 1, now); err == nil {
		t.Fatal("an admin withdrew a request")
	}
	if err := s.Withdraw(first.ID, siteA, alice, now); !errors.Is(err, ErrAnswered) {
		t.Fatalf("an answered request was withdrawn: %v", err)
	}
	if info, err := os.Stat(s.Path()); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("%v %v", info, err)
	}
	if info, err := os.Stat(filepath.Dir(s.Path())); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("%v %v", info, err)
	}
}

func TestWithdraw(t *testing.T) {
	s := openStore(t)
	r := mustSend(t, s, ask(alice, siteA, KindOther, "secret words"), now)
	for name, try := range map[string]func() error{
		"another customer":         func() error { return s.Withdraw(r.ID, siteA, bob, now) },
		"a later login, same name": func() error { return s.Withdraw(r.ID, siteA, alice2, now) },
		"another website":          func() error { return s.Withdraw(r.ID, siteB, alice, now) },
		"no such request":          func() error { return s.Withdraw(siteB, siteA, alice, now) },
	} {
		if err := try(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for range 2 { // a second press changes nothing
		if err := s.Withdraw(r.ID, siteA, alice, now); err != nil {
			t.Fatal(err)
		}
	}
	if got := mustAll(t, s, now); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if raw, _ := os.ReadFile(s.Path()); strings.Contains(string(raw), "secret") {
		t.Fatal("the text is still in the file")
	}
	if _, err := s.Answer(r.ID, StateDone, "", "admin", false, 1, now); !errors.Is(err, ErrWithdrawn) {
		t.Fatalf("answered a withdrawn request: %v", err)
	}
	// After a day nothing of it is left.
	mustSend(t, s, ask(bob, siteA, KindDisk, ""), now.Add(Day))
	if raw, _ := os.ReadFile(s.Path()); strings.Contains(string(raw), r.ID) {
		t.Fatal("still in the file after a day")
	}
}

func TestTheSameRequestTwiceIsOne(t *testing.T) {
	s := openStore(t)
	first := mustSend(t, s, ask(alice, siteA, KindDisk, "5 GB"), now)
	if again := mustSend(t, s, ask(alice, siteA, KindDisk, " 5 GB "), now); again.ID != first.ID {
		t.Fatal("a second request was made")
	}
	if other := mustSend(t, s, ask(alice, siteA, KindDisk, "6 GB"), now); other.ID == first.ID {
		t.Fatal("other words are another request")
	}
	// Once it is answered the customer may ask again.
	if _, err := s.Answer(first.ID, StateDone, "", "", false, 1, now); err != nil {
		t.Fatal(err)
	}
	if again := mustSend(t, s, ask(alice, siteA, KindDisk, "5 GB"), now); again.ID == first.ID {
		t.Fatal("the answered request came back")
	}
}

func TestLimits(t *testing.T) {
	s := openStore(t)
	for i := range MaxOpen {
		mustSend(t, s, ask(alice, siteA, KindOther, fmt.Sprint(i)), now)
	}
	if _, err := s.Send(ask(alice, siteA, KindOther, "one more"), now); !errors.Is(err, ErrOpen) {
		t.Fatalf("a fourth open request: %v", err)
	}
	// The limit is this customer's, for this website: nobody else notices.
	mustSend(t, s, ask(bob, siteA, KindDisk, ""), now)
	// Ten in a day, the withdrawn ones among them.
	for i := MaxOpen; i < MaxDay; i++ {
		r := mustSend(t, s, ask(alice, siteB, KindOther, fmt.Sprint(i)), now)
		if err := s.Withdraw(r.ID, siteB, alice, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Send(ask(alice, siteB, KindDisk, ""), now.Add(Day-time.Second)); !errors.Is(err, ErrDay) {
		t.Fatalf("an eleventh in a day: %v", err)
	}
	mustSend(t, s, ask(alice, siteB, KindDisk, ""), now.Add(Day))
}

func TestWhatIsKept(t *testing.T) {
	s := openStore(t)
	var v file
	add := func(n int, state string, closed time.Time) {
		for range n {
			r := ask(Customer{Username: fmt.Sprintf("c%d", len(v.Requests)), Since: now}, siteA, KindDisk, "")
			r.ID, r.State, r.SentAt, r.Revision = fmt.Sprintf("%032x", len(v.Requests)+1), state, now.Add(-200*Day), 1
			if state != StateOpen {
				r.ClosedAt, r.Revision = closed.Add(time.Duration(len(v.Requests))*time.Second), 2
			}
			v.Requests = append(v.Requests, r)
		}
	}
	add(3, StateOpen, time.Time{})
	add(2, StateDone, now.Add(-Kept-time.Hour))
	add(MaxAnswered+5, StateDeclined, now.Add(-Day))
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	got := mustAll(t, s, now)
	if len(got) != 3+MaxAnswered || got[len(got)-3].State != StateOpen {
		t.Fatalf("%d are kept", len(got))
	}
	// 3 open, 2 too old, then the five answered first are gone.
	if oldest := got[len(got)-4]; oldest.ID != fmt.Sprintf("%032x", 11) {
		t.Fatalf("the oldest answer is %s", oldest.ID)
	}

	// A full store refuses a new request and keeps every open one.
	v = file{}
	add(maxAllOpen, StateOpen, time.Time{})
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(ask(alice, siteA, KindDisk, ""), now); !errors.Is(err, ErrFull) {
		t.Fatalf("one past the whole store: %v", err)
	}
	if got := mustAll(t, s, now); len(got) != maxAllOpen {
		t.Fatalf("%d open ones are left", len(got))
	}
}

// The largest record the limits allow is one the store can write and read.
func TestTheLargestFileFits(t *testing.T) {
	s := openStore(t)
	long := strings.Repeat("😀", MaxText)
	var v file
	for i := range maxAllOpen + MaxAnswered {
		r := ask(Customer{Username: strings.Repeat("c", 64), Since: now}, siteA, KindOther, long)
		r.ID, r.State, r.SentAt, r.Revision, r.Domain = fmt.Sprintf("%032x", i+1), StateOpen, now, 1, strings.Repeat("d", 253)
		if i >= maxAllOpen {
			r.State, r.ClosedAt, r.Note = StateDone, now, strings.Repeat("😀", MaxNote)
		}
		v.Requests = append(v.Requests, r)
	}
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	if got := mustAll(t, s, now); len(got) != maxAllOpen+MaxAnswered {
		t.Fatalf("read %d", len(got))
	}
}

func TestForgetAWebsite(t *testing.T) {
	s := openStore(t)
	mustSend(t, s, ask(alice, siteA, KindDisk, ""), now)
	kept := mustSend(t, s, ask(alice, siteB, KindDisk, ""), now)
	if err := s.Forget(siteA); err != nil {
		t.Fatal(err)
	}
	if got := mustAll(t, s, now); len(got) != 1 || got[0].ID != kept.ID {
		t.Fatalf("%+v", got)
	}
}

func TestADamagedFileIsNeverReadAsEmpty(t *testing.T) {
	good := `{"id":"` + siteA + `","website":"` + siteB + `","domain":"example.com","customer":{"username":"alice","since":"2026-01-01T00:00:00Z"},"by":"alice","kind":"disk","state":"open","sent_at":"2027-01-01T00:00:00Z","revision":1}`
	for name, raw := range map[string]string{
		"not JSON":          "{",
		"empty":             "",
		"another version":   `{"version":2,"requests":[]}`,
		"an unknown field":  `{"version":1,"requests":[],"more":1}`,
		"two values":        `{"version":1,"requests":[]}{}`,
		"the same id twice": `{"version":1,"requests":[` + good + `,` + good + `]}`,
		"no such state":     `{"version":1,"requests":[` + strings.Replace(good, `"open"`, `"lost"`, 1) + `]}`,
		"no such kind":      `{"version":1,"requests":[` + strings.Replace(good, `"disk"`, `"money"`, 1) + `]}`,
		"not an id":         `{"version":1,"requests":[` + strings.Replace(good, siteB, "../x", 1) + `]}`,
		"too large":         strings.Repeat(" ", maxFileBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			s := openStore(t)
			if err := os.WriteFile(s.Path(), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			_, readErr := s.All(now)
			_, sendErr := s.Send(ask(alice, siteA, KindDisk, ""), now)
			_, answerErr := s.Answer(siteA, StateDone, "", "", false, 1, now)
			for _, err := range []error{readErr, sendErr, answerErr, s.Withdraw(siteA, siteB, alice, now), s.Forget(siteB)} {
				if !errors.Is(err, ErrUnreadable) {
					t.Errorf("%v", err)
				}
			}
			if after, _ := os.ReadFile(s.Path()); string(after) != raw {
				t.Error("the file was replaced")
			}
		})
	}
	s := openStore(t)
	if err := os.WriteFile(s.Path(), []byte(`{"version":1,"requests":[`+good+`]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := mustAll(t, s, now); len(got) != 1 {
		t.Fatalf("the good one: %+v", got)
	}
}

func TestChangesAtOnce(t *testing.T) {
	s := openStore(t)
	var wg sync.WaitGroup
	run := func(n int, f func(i int)) {
		for i := range n {
			wg.Add(1)
			go func() { defer wg.Done(); f(i) }()
		}
		wg.Wait()
	}
	// Twenty presses of one button are one request.
	run(20, func(int) {
		if _, err := s.Send(ask(alice, siteA, KindDisk, "5 GB"), now); err != nil {
			t.Error(err)
		}
	})
	all := mustAll(t, s, now)
	if len(all) != 1 {
		t.Fatalf("%d requests", len(all))
	}
	// Of twenty admins one answers.
	var mu sync.Mutex
	answered := 0
	run(20, func(i int) {
		_, err := s.Answer(all[0].ID, StateDone, fmt.Sprint(i), "", false, 1, now)
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			answered++
		} else if !errors.Is(err, ErrStale) {
			t.Error(err)
		}
	})
	if answered != 1 {
		t.Fatalf("%d answers", answered)
	}
	// Different requests at once: exactly the limit gets in.
	run(20, func(i int) { _, _ = s.Send(ask(alice, siteA, KindOther, fmt.Sprint(i)), now) })
	if got := mustAll(t, s, now); len(got) != 1+MaxOpen {
		t.Fatalf("%d requests", len(got))
	}
}

// Requests sent while the clock was ahead do not count as today's for as long
// as it was.
func TestADayAfterTheClockWasAhead(t *testing.T) {
	s := openStore(t)
	for range MaxDay {
		r := mustSend(t, s, ask(alice, siteA, KindDisk, ""), now.Add(30*Day))
		if _, err := s.Answer(r.ID, StateDone, "", "admin", false, 1, now.Add(30*Day)); err != nil {
			t.Fatal(err)
		}
	}
	mustSend(t, s, ask(alice, siteA, KindDisk, ""), now)
}
