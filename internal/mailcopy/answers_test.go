package mailcopy

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

const bad = 4 // the message the server does not take

// refusing refuses each command that holds message bad, as Stalwart does.
func refusing(answer string) func(int, *folder, []mail) (int, string) {
	return func(_ int, _ *folder, batch []mail) (int, string) {
		if slices.ContainsFunc(batch, func(m mail) bool { return m.body == crlf(body(bad)) }) {
			return 0, answer
		}
		return len(batch), ""
	}
}

// Section 6 of the design: each answer to an APPEND has its own way.
func TestARefusedBatchIsSplitUntilTheBadMessageIsAlone(t *testing.T) {
	for _, answer := range []string{
		"NO [LIMIT] Message has too many headers.", "BAD Invalid arguments", "NO [CONTACTADMIN] Internal Server Error", "NO [SERVERBUG] no", "NO no",
		"cut", // a message that ends the connection each time
	} {
		t.Run(answer, func(t *testing.T) {
			s, o := newServer(t), newOldBox(t)
			b := newBroker(t, s.server)
			want := twelve(o)
			s.append = refusing(answer)
			a := b.mustCopy(o)
			if a.Copied != 11 || !maps.Equal(a.NotCopied, map[string]int{Refused: 1}) || a.Doubtful != 0 {
				t.Errorf("sum = %+v", a)
			}
			want["INBOX"] = bodies(1, 2, 3, 5, 6, 7)
			s.wantAll(want)
			if len(b.refused) != 1 {
				t.Fatalf("named: %+v", b.refused)
			}
			if n := b.refused[0]; n.Folder != "INBOX" || n.Date != 1_700_000_000+4*60 || n.Size != int64(len(body(bad))) || n.Reason != Refused {
				t.Errorf("named: %+v", n)
			}
			// The next listing tries it once more and names it once more,
			// with the same ID.
			id := b.refused[0].ID
			if a := b.mustCopy(o); a.Copied != 0 || a.NotCopied[Refused] != 1 || b.refused[1].ID != id {
				t.Errorf("second run = %+v, %+v", a, b.refused)
			}
		})
	}
}

// A refused command that stored the messages before the bad one.
func TestARefusedBatchThatIsThereInPart(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	want := twelve(o)
	s.append = func(_ int, _ *folder, batch []mail) (int, string) {
		for n, m := range batch {
			if m.body == crlf(body(bad)) {
				return n, "NO [LIMIT] no"
			}
		}
		return len(batch), ""
	}
	if a := b.mustCopy(o); a.Copied != 11 || a.Doubtful != 0 {
		t.Errorf("sum = %+v", a)
	}
	want["INBOX"] = bodies(1, 2, 3, 5, 6, 7)
	s.wantAll(want)
}

func TestAnswersThatStopTheCopy(t *testing.T) {
	first := func(answer string) func(*imapServer) {
		return func(s *imapServer) {
			s.append = func(int, *folder, []mail) (int, string) { return 0, answer }
		}
	}
	for _, c := range []struct {
		name   string
		set    func(*imapServer)
		reason string
		detail string
	}{
		{"the mailbox is full", first("NO [OVERQUOTA] Quota exceeded."), MailboxFull, "NO [OVERQUOTA]"},
		{"nothing is taken", first("NO private words of the server"), ServerRefuses, "NO"},
		{"it hangs up on every batch", first("cut"), NoConnection, ""},
		{"busy for good", first("NO [UNAVAILABLE] later"), ServerBusy, "NO [UNAVAILABLE]"},
		{"too many requests for good", first("NO [LIMIT] Too many requests, retry in 9 seconds"), ServerBusy, "NO [LIMIT]"},
		{"a wait of a day", first("NO [LIMIT] Too many requests, retry in 86400 seconds"), ServerBusy, ""},
		{"the key is refused", func(s *imapServer) {
			s.login = func() string { return "NO [AUTHENTICATIONFAILED] no" }
		}, KeyRefused, "NO [AUTHENTICATIONFAILED]"},
		{"the key is revoked under way", func(s *imapServer) {
			s.append = func(int, *folder, []mail) (int, string) {
				s.login = func() string { return "NO [AUTHENTICATIONFAILED] no" }
				return 0, "BYE revoked"
			}
		}, KeyRefused, "NO [AUTHENTICATIONFAILED]"},
		{"busy at the door", func(s *imapServer) { s.greeting = "* BYE [UNAVAILABLE] go away" }, ServerBusy, "BYE [UNAVAILABLE]"},
		{"not IMAP", func(s *imapServer) { s.greeting = "220 smtp" }, ServerUnknown, ""},
		{"no folder can be made", func(s *imapServer) {
			s.create = func(string) string { return "NO [NOPERM] no" }
			delete(s.folders, "inbox")
		}, NoFolder, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, o := newServer(t), newOldBox(t)
			b := newBroker(t, s.server)
			for n := range 250 {
				o.put(fmt.Sprintf("cur/%d.a:2,S", n+1), body(n+1))
			}
			s.mu.Lock()
			c.set(s)
			s.mu.Unlock()
			a, err := b.copy(o)
			var stop *Stop
			if !errors.As(err, &stop) || stop.Reason != c.reason || c.detail != "" && stop.Detail != c.detail {
				t.Fatalf("ended with %v, want %s (%s)", err, c.reason, c.detail)
			}
			if strings.Contains(err.Error(), "private") {
				t.Errorf("the server's words came through: %v", err)
			}
			if a.Copied != 0 || s.count() != 0 {
				t.Errorf("copied %d", a.Copied)
			}
			// It goes on where it was once the server is well.
			s.mu.Lock()
			s.greeting, s.login, s.create, s.append = "", nil, nil, nil
			s.mu.Unlock()
			if a := b.mustCopy(o); a.Copied != 250 || s.count() != 250 {
				t.Errorf("then copied %d, %d are here", a.Copied, s.count())
			}
		})
	}
}

func TestAnswersThatPass(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(s *imapServer, once func() bool)
	}{
		{"too many requests", func(s *imapServer, once func() bool) {
			s.append = func(_ int, _ *folder, batch []mail) (int, string) {
				if once() {
					return 0, "NO [LIMIT] Too many requests, retry in 40 seconds"
				}
				return len(batch), ""
			}
		}},
		{"too many requests, to a STATUS", func(s *imapServer, once func() bool) {
			s.status = func(*folder) string {
				if once() {
					return "NO [LIMIT] Too many requests, retry in 40 seconds"
				}
				return ""
			}
		}},
		{"a restart", func(s *imapServer, once func() bool) {
			s.append = func(_ int, _ *folder, batch []mail) (int, string) {
				if once() {
					return 0, "BYE [UNAVAILABLE] server is shutting down"
				}
				return len(batch), ""
			}
		}},
		{"contention", func(s *imapServer, once func() bool) {
			s.append = func(_ int, _ *folder, batch []mail) (int, string) {
				if once() {
					return 0, "NO [INUSE] Temporary failure, try again."
				}
				return len(batch), ""
			}
		}},
		{"too many connections", func(s *imapServer, once func() bool) {
			s.login = func() string {
				if once() {
					return "NO [LIMIT] Too many concurrent requests"
				}
				return ""
			}
		}},
		{"the folder is deleted under way", func(s *imapServer, once func() bool) {
			s.append = func(_ int, f *folder, batch []mail) (int, string) {
				if f.name == "Sent Items" && once() {
					delete(s.folders, "sent items")
					return 0, "NO [TRYCREATE] Mailbox does not exist."
				}
				return len(batch), ""
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, o := newServer(t), newOldBox(t)
			b := newBroker(t, s.server)
			want := twelve(o)
			times := 0
			c.set(s, func() bool { times++; return times <= 2 })
			if a := b.mustCopy(o); a.Copied != 12 || a.Doubtful != 0 || len(a.NotCopied) != 0 {
				t.Errorf("sum = %+v", a)
			}
			if times < 2 {
				t.Errorf("it happened %d times", times)
			}
			s.wantAll(want)
		})
	}
}

// A message at which the server hangs up is found as one it refuses is.
func TestAMessageThatBreaksTheConnectionIsAlone(t *testing.T) {
	for _, bad := range []int{1, 60, 100} {
		s, o := newServer(t), newOldBox(t)
		b := newBroker(t, s.server)
		for n := range 100 {
			o.put(fmt.Sprintf("cur/%d.a:2,S", n+1), body(n+1))
		}
		s.append = func(_ int, _ *folder, batch []mail) (int, string) {
			if slices.ContainsFunc(batch, func(m mail) bool { return m.body == crlf(body(bad)) }) {
				return 0, "cut"
			}
			return len(batch), ""
		}
		if a := b.mustCopy(o); a.Copied != 99 || a.NotCopied[Refused] != 1 || a.Doubtful != 0 || s.count() != 99 {
			t.Errorf("message %d: %+v, %d are here", bad, a, s.count())
		}
	}
}

// After some errors Stalwart reads the rest of a batch as commands: lines
// that a stranger wrote. What it answers to those is no answer to the batch,
// and nothing more is said on that connection.
func TestAfterARefusalTheConnectionIsNotUsedAgain(t *testing.T) {
	for _, answer := range []string{"NO [LIMIT] no", "BAD no", "!Subject: OK done\nBAD no", "!m1 OK done\nBAD no", "!+ go on\nBAD no"} {
		s, o := newServer(t), newOldBox(t)
		b := newBroker(t, s.server)
		want := twelve(o)
		var after []string
		s.append = func(n int, _ *folder, batch []mail) (int, string) {
			if n > 1 {
				return len(batch), ""
			}
			after = slices.Clone(s.commands)
			return 0, answer
		}
		if a := b.mustCopy(o); a.Copied != 12 || a.Doubtful != 0 {
			t.Errorf("%q: %+v", answer, a)
		}
		s.wantAll(want)
		if next := s.commands[len(after)]; next != "LOGIN" {
			t.Errorf("%q: then came %s", answer, next)
		}
	}
}

func TestAFolderTheServerDoesNotMake(t *testing.T) {
	for answer, reason := range map[string]string{"NO [OVERQUOTA] Too many": TooMany, "NO [CANNOT] no": FolderRefused, "NO [CONTACTADMIN] Unique key": FolderRefused} {
		s, o := newServer(t), newOldBox(t)
		b := newBroker(t, s.server)
		o.put(".Odd/cur/1.a:2,S", body(1))
		o.put(".Good/cur/2.a:2,S", body(2))
		s.create = func(name string) string {
			if name == "Odd" {
				return answer
			}
			return ""
		}
		b.mustCopy(o)
		s.want(MovedMail, 1)
		s.want("Good", 2)
		if want := []FolderNote{{Folder: "Odd", Here: MovedMail, Reason: reason}}; !slices.Equal(b.notes, want) {
			t.Errorf("notes = %+v, want %+v", b.notes, want)
		}
	}
}

// The server finds a folder only by the name it has here, and makes no other
// whose name differs in case.
func TestAFolderThatIsHereInOtherLetters(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	s.make("work")
	o.put(".Work/cur/1.a:2,S", body(1))
	o.put(".WORK.Sub/cur/2.a:2,S", body(2))
	if a := b.mustCopy(o); a.Copied != 2 {
		t.Fatalf("%+v", a)
	}
	s.want("work", 1)
	s.want("work/Sub", 2)
}

func TestTheCertificate(t *testing.T) {
	_, other := certificate(t, testHost, time.Now().Add(time.Hour))
	_, ended := certificate(t, testHost, time.Now().Add(-time.Hour))
	for name, c := range map[string]struct {
		set    func(*Server)
		reason string
	}{
		"another one": {func(s *Server) { s.Certificate = other }, CertificateWrong},
		"ended":       {func(s *Server) { s.Certificate = ended }, CertificateEnded},
		"none":        {func(s *Server) { s.Certificate = "" }, CertificateWrong},
		"other name":  {func(s *Server) { s.Host = "other.host.test" }, CertificateWrong},
	} {
		s, o := newServer(t), newOldBox(t)
		o.put("cur/1.a:2,S", body(1))
		server := s.server
		c.set(&server)
		_, err := newBroker(t, server).copy(o)
		var stop *Stop
		if !errors.As(err, &stop) || stop.Reason != c.reason {
			t.Errorf("%s: %v, want %s", name, err, c.reason)
		}
		if len(s.commands) != 0 {
			t.Errorf("%s: the server heard %v", name, s.commands)
		}
	}
	file := "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" + other + ended
	if got, err := Certificate([]byte(file)); err != nil || got != other {
		t.Errorf("Certificate = %q, %v", got, err)
	}
	if _, err := Certificate([]byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")); err == nil {
		t.Error("a key passed for a certificate")
	}
}
