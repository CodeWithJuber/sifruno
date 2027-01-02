package customerrequests

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sifruno/internal/outmail"
)

var (
	agency  = Customer{Username: "agency", Since: now.Add(-200 * Day)}
	agency2 = Customer{Username: "agency", Since: now.Add(-Day)} // the name, given again
	studio  = Customer{Username: "studio", Since: now.Add(-200 * Day)}
)

func openResellers(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenResellers(filepath.Join(root, "reseller-requests"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func askOf(host, who Customer, website, kind, text string) Request {
	r := ask(who, website, kind, text)
	r.Host = host
	return r
}

func TestEachResellerHasItsOwnRequests(t *testing.T) {
	s := openResellers(t)
	r := mustSend(t, s, askOf(agency, alice, siteA, KindDisk, "5 GB"), now)
	other := mustSend(t, s, askOf(studio, bob, siteB, KindPHP, ""), now)
	for _, c := range []struct {
		host Customer
		want string
	}{{agency, r.ID}, {studio, other.ID}, {agency2, ""}, {Customer{}, ""}} {
		got, err := s.For(c.host, now)
		if err != nil || (c.want == "") != (len(got) == 0) || c.want != "" && (len(got) != 1 || got[0].ID != c.want) {
			t.Errorf("%+v reads %+v, %v", c.host, got, err)
		}
	}
	// Nobody but its own reseller answers it, and the refusal tells nothing.
	for _, host := range []Customer{studio, agency2, {}} {
		if got, err := s.AnswerAs(host, r.ID, StateDone, "", "x", 1, now); !errors.Is(err, ErrNotFound) || got.ID != "" {
			t.Errorf("%+v answers: %+v, %v", host, got, err)
		}
	}
	if got, err := s.Answer(r.ID, StateDone, "", "admin", false, 1, now); !errors.Is(err, ErrNotFound) || got.ID != "" {
		t.Errorf("an admin answers: %+v, %v", got, err)
	}
	done, err := s.AnswerAs(agency, r.ID, StateDone, "You have it.", "agency", 1, now)
	if err != nil || done.State != StateDone || done.Told != "" || done.AnsweredBy != "agency" {
		t.Fatalf("answered: %+v, %v", done, err)
	}
	if got, err := s.Of(siteA, alice, now); err != nil || len(got) != 1 || got[0].Note != "You have it." {
		t.Fatalf("the customer reads %+v, %v", got, err)
	}
	// A login that was removed takes what was asked of it along.
	if err := s.Keep(func(host Customer) bool { return host.same(agency) }); err != nil {
		t.Fatal(err)
	}
	if all := mustAll(t, s, now); len(all) != 1 || all[0].ID != r.ID {
		t.Fatalf("after studio was removed: %+v", all)
	}
}

// A request never lands in the other kind of store, and neither reads the
// other's file.
func TestAHostBelongsToTheResellersStore(t *testing.T) {
	admins, resellers := openStore(t), openResellers(t)
	if _, err := admins.Send(askOf(agency, alice, siteA, KindDisk, ""), now); err == nil {
		t.Error("the admins' store took a reseller's request")
	}
	if _, err := resellers.Send(ask(alice, siteA, KindDisk, ""), now); err == nil {
		t.Error("the resellers' store took a request without a host")
	}
	mustSend(t, resellers, askOf(agency, alice, siteA, KindDisk, ""), now)
	admins.dir = resellers.dir
	if _, err := admins.All(now); !errors.Is(err, ErrUnreadable) {
		t.Errorf("the admins' store read a reseller's request: %v", err)
	}
	if err := admins.Keep(func(Customer) bool { return false }); !errors.Is(err, ErrUnreadable) {
		t.Errorf("Keep: %v", err)
	}
}

func TestOneResellerDoesNotFillTheStore(t *testing.T) {
	s := openResellers(t)
	v := file{Version: 1}
	for i := range maxResellerOpen {
		r := askOf(agency, Customer{Username: "c" + fmt.Sprint(i), Since: alice.Since}, siteA, KindDisk, "")
		r.ID, r.State, r.SentAt, r.Revision = fmt.Sprintf("%032x", i), StateOpen, now, 1
		v.Requests = append(v.Requests, r)
	}
	for i := range MaxResellerAnswered + 5 {
		for j, host := range []Customer{agency, studio} {
			if j == 1 && i >= 5 {
				continue
			}
			r := askOf(host, alice, siteA, KindDisk, "")
			r.ID, r.State, r.SentAt, r.ClosedAt, r.Revision = fmt.Sprintf("%032x", 1000+1000*j+i), StateDone, now.Add(-Day), now.Add(-Day).Add(time.Duration(i)*time.Minute), 2
			v.Requests = append(v.Requests, r)
		}
	}
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(askOf(agency, bob, siteA, KindDisk, ""), now); !errors.Is(err, ErrFull) {
		t.Errorf("one more for the agency: %v", err)
	}
	mustSend(t, s, askOf(studio, bob, siteA, KindDisk, ""), now)
	got, err := s.For(agency, now)
	if err != nil || len(got) != maxResellerOpen+MaxResellerAnswered {
		t.Fatalf("the agency has %d, %v", len(got), err)
	}
	for _, r := range got {
		if r.State == StateDone && r.ClosedAt.Before(now.Add(-Day).Add(5*time.Minute)) {
			t.Fatalf("not the ones answered first went: %+v", r)
		}
	}
	if got, err := s.For(studio, now); err != nil || len(got) != 6 {
		t.Fatalf("the studio has %d, %v", len(got), err)
	}
}

func TestTheLargestResellersFileFits(t *testing.T) {
	s := openResellers(t)
	v, long := file{Version: 1}, strings.Repeat("😀", MaxText)
	for i := range maxAllOpen + maxResellersAnswered {
		host := Customer{Username: "reseller" + fmt.Sprint(i/100), Since: now}
		r := askOf(host, alice, siteA, KindOther, long)
		r.ID, r.State, r.SentAt, r.Revision = fmt.Sprintf("%032x", i), StateOpen, now, 1
		if i >= maxAllOpen {
			r.State, r.ClosedAt, r.Note, r.Revision = StateDone, now, strings.Repeat("😀", MaxNote), 2
		}
		v.Requests = append(v.Requests, r)
	}
	if err := s.write(v); err != nil {
		t.Fatal(err)
	}
	if all := mustAll(t, s, now); len(all) != maxAllOpen+maxResellersAnswered {
		t.Fatalf("%d kept", len(all))
	}
}

func TestAResellerIsEmailedOnceAnHour(t *testing.T) {
	s, mailer, at := openResellers(t), &fakeMailer{}, now
	on, there := true, map[string]Reader{"agency": {Name: "The Agency", Address: "agency@example.com", SignsIn: true}, "studio": {}}
	n := &Resellers{Store: s, Mailer: mailer, On: func() bool { return on }, Name: func(string) string { return "Alice Ltd" }, Panel: func() string { return "https://panel.example.com/" },
		Reseller: func(host Customer) (Reader, bool) { r, found := there[host.Username]; return r, found }, Log: func(string) {}, Now: func() time.Time { return at }}
	round := func(after time.Duration, want int) []outmail.Message {
		t.Helper()
		at = now.Add(after)
		mailer.sent = nil
		n.round(context.Background())
		if len(mailer.sent) != want {
			t.Fatalf("after %s: %d emails, want %d: %+v", after, len(mailer.sent), want, mailer.sent)
		}
		return mailer.sent
	}
	round(0, 0)
	mustSend(t, s, askOf(agency, alice, siteA, KindOther, "my private words"), now)
	mustSend(t, s, askOf(studio, bob, siteB, KindDisk, ""), now) // a login without an address
	m := round(0, 1)[0]
	for _, want := range []string{"Hello The Agency,", "Alice Ltd (alice) asks for something else", "example.com", "only request", "https://panel.example.com/requests"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("the email lacks %q:\n%s", want, m.Text)
		}
	}
	if m.To != "agency@example.com" || m.Subject != "Your customer asks for something else: example.com" || strings.Contains(m.Subject+m.Text, "private") || strings.Contains(m.Text, "bob") {
		t.Fatalf("%+v", m)
	}
	round(2*time.Hour, 0) // nothing new
	mustSend(t, s, askOf(agency, alice, siteA, KindDisk, ""), now)
	mailer.fail = true
	round(3*time.Hour, 1)
	mailer.fail = false
	round(3*time.Hour+59*time.Minute, 0) // the failed try counts for the hour
	if text := round(4*time.Hour, 1)[0].Text; !strings.Contains(text, "2 requests wait for your answer.") {
		t.Fatalf("the second email:\n%s", text)
	}
	// Another reseller's hour is its own, and off is off.
	on = false
	there["studio"] = Reader{Address: "studio@example.com"}
	round(4*time.Hour+time.Minute, 0)
	on = true
	if m := round(4*time.Hour+time.Minute, 1)[0]; m.To != "studio@example.com" || !strings.Contains(m.Text, "Hello studio,") || strings.Contains(m.Text, "https://") {
		t.Fatalf("%+v", m)
	}
	// A request that is withdrawn, or whose website is deleted, does not free
	// the hour.
	if err := s.Forget(siteB); err != nil {
		t.Fatal(err)
	}
	mustSend(t, s, askOf(studio, bob, siteA, KindDisk, ""), now)
	round(4*time.Hour+30*time.Minute, 0)
	round(5*time.Hour+2*time.Minute, 1)
	// The studio's login is removed: so is what was asked of it.
	delete(there, "studio")
	round(6*time.Hour, 0)
	if got, err := s.For(studio, at); err != nil || len(got) != 0 {
		t.Fatalf("left behind: %+v, %v", got, err)
	}
}
