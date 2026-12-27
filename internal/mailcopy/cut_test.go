package mailcopy

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// twelve fills an old mailbox with twelve messages in two folders.
func twelve(o *oldBox) (want map[string][]string) {
	for n := 1; n <= 7; n++ {
		o.put(fmt.Sprintf("cur/%d.a:2,S", n), body(n))
	}
	for n := 8; n <= 12; n++ {
		o.put(fmt.Sprintf(".Sent/cur/%d.a:2,S", n), body(n))
	}
	return map[string][]string{"INBOX": bodies(1, 2, 3, 4, 5, 6, 7), "Sent Items": bodies(8, 9, 10, 11, 12)}
}

func (s *imapServer) wantAll(want map[string][]string) {
	s.Helper()
	got := s.all()
	for name, bodies := range want {
		if !slices.Equal(got[name], bodies) {
			s.Errorf("%s holds %d messages, want %d: %q", name, len(got[name]), len(bodies), got[name])
		}
	}
	if len(got) != len(want) {
		s.Errorf("mail in %d folders, want %d", len(got), len(want))
	}
}

// The program loses its broker, as in a restart of the broker, at every
// step of a batch. The next run brings each message exactly once.
func TestACutAtAnyStepLosesAndDoublesNothing(t *testing.T) {
	for _, event := range []string{"before intent", "intent", "kept", "answered"} {
		for nth := 1; nth <= 2; nth++ {
			t.Run(fmt.Sprintf("%s %d", event, nth), func(t *testing.T) {
				s, o := newServer(t), newOldBox(t)
				b := newBroker(t, s.server)
				want := twelve(o)
				seen := 0
				b.kill = func(e string) bool {
					if e == event {
						seen++
					}
					return e == event && seen == nth
				}
				if _, err := b.copy(o); !errors.Is(err, errKilled) {
					t.Fatalf("the first run ended with %v", err)
				}
				if a := b.mustCopy(o); a.Doubtful != 0 {
					t.Errorf("second run = %+v", a)
				}
				s.wantAll(want)
				if a := b.mustCopy(o); a.Copied != 0 {
					t.Errorf("third run = %+v", a)
				}
			})
		}
	}
}

// killAt takes the broker away in a hook of the server. The program sees that
// a moment later, and could have asked the server and told the broker what
// arrived by then. So the server says nothing more until the program is over.
func (b *broker) killAt(s *imapServer) {
	s.quiet = b.over
	b.killIn()
}

// The server's side of a cut: the connection breaks while a batch is under
// way, or after it was stored and before the answer. The program goes on by
// itself, or its broker goes: at the cut, or once it has noted what arrived
// and before the program hears that.
func TestACutInTheMiddleOfABatch(t *testing.T) {
	for _, c := range []struct {
		name string
		cut  func(*imapServer, func())
	}{
		{"in the first message", func(s *imapServer, end func()) {
			s.cutAfter = func(n int) int {
				if n != 1 {
					return 0
				}
				end()
				return 10
			}
		}},
		{"in the third message", func(s *imapServer, end func()) {
			s.cutAfter = func(n int) int {
				if n != 1 {
					return 0
				}
				end()
				return 2*len(crlf(body(1))) + 5
			}
		}},
		{"stored, and no answer", func(s *imapServer, end func()) {
			s.append = func(n int, _ *folder, batch []mail) (int, string) {
				if n != 1 {
					return len(batch), ""
				}
				end()
				return len(batch), "cut"
			}
		}},
		{"complete, not stored, and no answer", func(s *imapServer, end func()) {
			s.append = func(n int, _ *folder, batch []mail) (int, string) {
				if n != 1 {
					return len(batch), ""
				}
				end()
				return 0, "cut"
			}
		}},
		{"stored in part, and no answer", func(s *imapServer, end func()) {
			s.append = func(n int, _ *folder, batch []mail) (int, string) {
				if n != 1 {
					return len(batch), ""
				}
				end()
				return 3, "cut"
			}
		}},
	} {
		for _, kill := range []string{"never", "at the cut", "when it is noted"} {
			t.Run(fmt.Sprintf("%s, kill %s", c.name, kill), func(t *testing.T) {
				s, o := newServer(t), newOldBox(t)
				b := newBroker(t, s.server)
				want := twelve(o)
				c.cut(s, func() {
					if kill == "at the cut" {
						b.killAt(s)
					}
				})
				if kill == "when it is noted" {
					b.kill = func(event string) bool {
						if event == "answered" {
							b.kill = nil
							b.killIn()
						}
						return false
					}
				}
				a, err := b.copy(o)
				if (kill == "never") != (err == nil) || a.Unanswered != (kill == "at the cut") || a.Unanswered != (b.read("intent") != nil) {
					t.Fatalf("first run = %+v, %v", a, err)
				}
				if a := b.mustCopy(o); a.Doubtful != 0 {
					t.Errorf("second run = %+v", a)
				}
				s.wantAll(want)
			})
		}
	}
}

// Mail that arrives while a batch is unanswered makes the counts unclear.
// Then the batch is sent again: twice is allowed, and said; never is not.
func TestMailThatArrivesAtTheSameMomentLosesNothing(t *testing.T) {
	arriving := mail{body: "Subject: just came\r\n\r\nby port 25\r\n"}
	for _, c := range []struct {
		name     string
		messages int
		append   func(*folder, []mail) int
		doubles  bool
	}{
		// The design's rule, UIDNEXT higher by exactly the batch, would take
		// this one for copied and lose it.
		{"one message, not stored, and one arrives", 1, func(f *folder, _ []mail) int { f.store(arriving); return 0 }, false},
		{"one message, stored, and one arrives after it", 1, func(f *folder, m []mail) int { f.store(m...); f.store(arriving); return 0 }, true},
		{"one message, stored, and one arrives before it", 1, func(f *folder, m []mail) int { f.store(arriving); return 1 }, true},
		{"five messages, none stored, and five arrive", 5, func(f *folder, _ []mail) int {
			f.store(arriving, arriving, arriving, arriving, arriving)
			return 0
		}, false},
		{"five messages, stored, and one is deleted here", 5, func(f *folder, m []mail) int { f.store(m...); f.mail = f.mail[1:]; return 0 }, true},
		{"five messages, two stored, and one arrives", 5, func(f *folder, m []mail) int { f.store(arriving); return 2 }, true},
	} {
		for _, kill := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, kill %v", c.name, kill), func(t *testing.T) {
				s, o := newServer(t), newOldBox(t)
				b := newBroker(t, s.server)
				for n := 1; n <= c.messages; n++ {
					o.put(fmt.Sprintf("cur/%d.a:2,S", n), body(n))
				}
				s.append = func(n int, f *folder, batch []mail) (int, string) {
					if n != 1 {
						return len(batch), ""
					}
					if kill {
						b.killAt(s)
					}
					return c.append(f, batch), "cut"
				}
				first, err := b.copy(o)
				if kill != (err != nil) {
					t.Fatalf("first run = %+v, %v", first, err)
				}
				second := b.mustCopy(o)
				if first.Doubtful+second.Doubtful != c.messages {
					t.Errorf("doubtful: %d and %d", first.Doubtful, second.Doubtful)
				}
				got := s.all()["INBOX"]
				for n := 1; n <= c.messages; n++ {
					if !slices.Contains(got, crlf(body(n))) {
						t.Errorf("message %d is lost", n)
					}
				}
				if doubles := len(got) > len(slices.Compact(slices.DeleteFunc(slices.Clone(got), func(m string) bool { return m == arriving.body })))+countOf(got, arriving.body); doubles != c.doubles {
					t.Errorf("doubles: %v, want %v", doubles, c.doubles)
				}
			})
		}
	}
}

func countOf(all []string, one string) (n int) {
	for _, s := range all {
		if s == one {
			n++
		}
	}
	return n
}

// The folder of an unanswered batch was deleted or made anew: what was in
// it went with it.
func TestTheFolderOfAnUnansweredBatchIsGone(t *testing.T) {
	for _, again := range []bool{false, true} {
		s, o := newServer(t), newOldBox(t)
		b := newBroker(t, s.server)
		o.put(".Work/cur/1.a:2,S", body(1))
		s.append = func(n int, _ *folder, batch []mail) (int, string) {
			if n == 1 {
				b.killAt(s)
				return 1, "cut"
			}
			return len(batch), ""
		}
		if _, err := b.copy(o); err == nil {
			t.Fatal("the program was not killed")
		}
		s.mu.Lock()
		delete(s.folders, "work")
		if again {
			f := s.make("Work")
			f.validity, f.next = 99, 2
			f.mail = []mail{{uid: 1, body: crlf(body(1))}}
		}
		s.mu.Unlock()
		if a := b.mustCopy(o); a.Copied != 1 || a.Doubtful != 0 {
			t.Errorf("made anew %v: second run = %+v", again, a)
		}
	}
}

// The power fails while the kept list is written: a part of a record, or a
// piece of zeros, costs at most a double.
func TestATornKeptList(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	twelve(o)
	b.mustCopy(o)
	kept := b.read(KeptFile)
	b.write(KeptFile, kept[:len(kept)-5])
	if a := b.mustCopy(o); a.Copied != 1 {
		t.Errorf("after a torn record: %+v", a)
	}
	if len(b.read(KeptFile)) != len(kept) {
		t.Errorf("the kept list has %d bytes, want %d", len(b.read(KeptFile)), len(kept))
	}
	if n := s.count(); n != 13 {
		t.Errorf("%d messages here, want one double", n)
	}
	b.write(KeptFile, append(b.read(KeptFile), make([]byte, 100)...))
	if a := b.mustCopy(o); a.Copied != 0 {
		t.Errorf("after zeros: %+v", a)
	}
}

func TestStopEndsTheCopyBetweenBatches(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	want := twelve(o)
	s.append = func(_ int, _ *folder, batch []mail) (int, string) { b.stop = true; return len(batch), "" }
	a, err := b.copy(o)
	var stop *Stop
	if !errors.As(err, &stop) || stop.Reason != Asked || a.Unanswered {
		t.Fatalf("stopped with %+v, %v", a, err)
	}
	if s.appends != 1 {
		t.Errorf("%d batches were sent", s.appends)
	}
	b.stop, s.append = false, nil
	b.mustCopy(o)
	s.wantAll(want)
}
