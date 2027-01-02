// Package customerrequests keeps what customers ask their host for about one
// of their websites: more disk space, more mailboxes, another PHP version or
// something else, and what the host answered. The host is the admin, or the
// reseller of the customer: each has a store of its own, one private JSON file
// in a folder of the panel's state. The Panel helper has no part in it, and an
// answer changes nothing on the website.
package customerrequests

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/securestate"
)

// What a customer can ask for. The list is fixed; the panel's
// customer-requests.ts has the words of each.
const (
	KindDisk  = "disk"
	KindEmail = "email"
	KindPHP   = "php"
	KindOther = "other"
)

// Kinds are all of them, in the order the form shows them.
var Kinds = []string{KindDisk, KindEmail, KindPHP, KindOther}

// The states of a request. StateWithdrawn is the customer's own; such a
// request is in no list, and its text is gone at once. What is left of it
// counts for a day against MaxDay, and tells an admin who answers it what
// happened.
const (
	StateOpen      = "open"
	StateDone      = "done"
	StateDeclined  = "declined"
	StateWithdrawn = "withdrawn"
)

// How the email to the customer about an answer went (Request.Told).
const (
	ToldWaiting = "waiting"
	// toldSending: on its way just now; outside the store it is waiting.
	toldSending = "sending"
	ToldSent    = "sent"
	ToldFailed  = "failed"
	// ToldUnknown: it was handed over, or the panel stopped meanwhile. It is
	// not sent again, so that the customer never gets two.
	ToldUnknown = "unknown"
)

// The limits. Texts and notes are counted in letters (Unicode code points),
// as a person counts them; the panel's fields count the same way.
const (
	MaxText = 1000
	MaxNote = 500
	// MaxOpen is how many open requests one customer has for one website.
	MaxOpen = 3
	// MaxDay is how many requests one customer sends within Day.
	MaxDay = 10
	Day    = 24 * time.Hour
	// Kept is how long an answered request stays, and MaxAnswered how many
	// do at most: the ones answered first go first.
	Kept        = 90 * Day
	MaxAnswered = 500
	// maxAllOpen bounds the open ones of all customers together. Past it a
	// new one is refused; an open one is never dropped to make room.
	maxAllOpen = 1000
	// What one reseller's customers can have open together, and how many
	// answered ones it keeps, so that no reseller fills the file for the
	// others; maxResellersAnswered is of all resellers together.
	maxResellerOpen      = 100
	MaxResellerAnswered  = 100
	maxResellersAnswered = 1000
)

// fileName is the record's file in the store's folder; maxFileBytes bounds
// what a read takes from it: every request the limits allow, each letter of
// four bytes, fits twice.
const (
	fileName     = "requests.json"
	maxFileBytes = 16 << 20
)

// Customer is who a request is from: a customer's own login, and when it was
// made. A login that gets the same username after the first was removed is
// another customer, and never sees what the first one asked.
type Customer struct {
	Username string    `json:"username"`
	Since    time.Time `json:"since"`
}

func (c Customer) same(d Customer) bool { return c.Username == d.Username && c.Since.Equal(d.Since) }

// Request is one request as stored.
type Request struct {
	ID string `json:"id"`
	// Website is the hosting account's id; Domain is its domain when the
	// request was sent, so that a request can still be read after the server
	// was set up again and its websites have new ids.
	Website  string   `json:"website"`
	Domain   string   `json:"domain"`
	Customer Customer `json:"customer"`
	// Host is the reseller the request is for, in the resellers' store only
	// (OpenResellers); the admin's store has none.
	Host Customer `json:"host,omitzero"`
	// By is the login that sent it: the customer's own, or a person's it added.
	By     string    `json:"by"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text,omitempty"`
	State  string    `json:"state"`
	SentAt time.Time `json:"sent_at"`
	// ClosedAt is when it was answered or withdrawn; AnsweredBy the admin's
	// username, empty when the session was opened with the server's access
	// key, which names nobody.
	ClosedAt   time.Time `json:"closed_at,omitzero"`
	AnsweredBy string    `json:"answered_by,omitempty"`
	Note       string    `json:"note,omitempty"`
	// Revision is 1 for a new request and goes up with each change. An answer
	// names the one the admin saw.
	Revision uint64 `json:"revision"`
	// Mailed says that an email to the admins named or counted it.
	Mailed bool `json:"mailed,omitempty"`
	// MailedAt is when an email to the reseller that counted it was last
	// tried. In the admin's store file.LastMail says it for all.
	MailedAt time.Time `json:"mailed_at,omitzero"`
	// Told is how the email to the customer about the answer went, one of the
	// Told words; empty when the admin asked for none. ToldWhy is why it did
	// not go out, or has not yet, in words an admin reads.
	Told    string `json:"told,omitempty"`
	ToldWhy string `json:"told_why,omitempty"`
}

// file is the record on disk. LastMail is when the admins were last written
// to, so a restart does not send a second email within the hour.
type file struct {
	Version  int       `json:"version"`
	LastMail time.Time `json:"last_mail,omitzero"`
	Requests []Request `json:"requests"`
}

// FieldError is a request or an answer the store cannot keep: the field, and
// why, in words a person reads.
type FieldError struct {
	Field string // kind, text, state or note
	Why   string
}

func (e *FieldError) Error() string { return e.Why }

var (
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. It is never read as an empty one, and a change does not replace
	// it.
	ErrUnreadable = errors.New("customerrequests: the saved requests could not be read")
	// ErrNotFound: no such request, or not one of this customer and website.
	ErrNotFound = errors.New("customerrequests: no such request")
	// ErrStale: the request was answered after the revision the answer named.
	ErrStale = errors.New("customerrequests: the request changed since it was read")
	// ErrWithdrawn: the customer took the request back.
	ErrWithdrawn = errors.New("customerrequests: the customer withdrew the request")
	// ErrAnswered: a request that was answered cannot be withdrawn.
	ErrAnswered = errors.New("customerrequests: the request was answered")
	// ErrOpen, ErrDay: the customer's own limits, MaxOpen and MaxDay.
	ErrOpen = errors.New("customerrequests: too many open requests for this website")
	ErrDay  = errors.New("customerrequests: too many requests in a day")
	// ErrFull: no room for another open request of any customer.
	ErrFull = errors.New("customerrequests: no room left")
)

var hexID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Every way a new line is written becomes one line feed, so a text reads the
// same whichever browser it came from.
var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// clean trims a text and checks it: valid text, lines and tabs but no other
// control character, at most limit letters. The panel applies the same rules
// (website-note.ts). It is kept and sent as text, never as markup.
func clean(field, what, text string, limit int) (string, error) {
	if !utf8.ValidString(text) {
		return "", &FieldError{field, what + " is not valid text."}
	}
	text = strings.TrimSpace(lineBreaks.Replace(text))
	// Only letters nobody can see, such as a zero-width space, is no text.
	if !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) }) {
		return "", nil
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", &FieldError{field, what + " has a hidden control character. Write it again without it."}
	}
	if n := utf8.RuneCountInString(text); n > limit {
		return "", &FieldError{field, fmt.Sprintf("%s is %d letters long; it can be at most %d. Shorten it.", what, n, limit)}
	}
	return text, nil
}

// CleanText checks a customer's text for the kind. Only something else needs
// one: the other kinds say what is asked for by themselves.
func CleanText(kind, text string) (string, error) {
	if !slices.Contains(Kinds, kind) {
		return "", &FieldError{"kind", "Choose what you ask for."}
	}
	text, err := clean("text", "The text", text, MaxText)
	if err == nil && text == "" && kind == KindOther {
		return "", &FieldError{"text", "Write what you need."}
	}
	return text, err
}

// CleanNote checks an admin's note to the customer. Empty is no note.
func CleanNote(note string) (string, error) { return clean("note", "The note", note, MaxNote) }

// Store keeps the requests in one file in a private folder. One Store per
// folder: its mutex orders reads and changes within the panel.
type Store struct {
	dir string
	// resellers: every request has a Host, and each host's are its own.
	resellers bool
	mu        sync.Mutex
	// wake tells the email loop (mail.go) that there is a new request, or an
	// answer to email.
	wake chan struct{}
}

// Open makes or opens the store's private folder (0700). The file itself is
// read on each call, so a file that cannot be read does not stop the panel
// from starting.
func Open(dir string) (*Store, error) { return open(dir, false) }

// OpenResellers opens the store for what the customers of resellers ask their
// reseller for. It is a folder of its own: the admin's list has none of them,
// whatever is read from it, and a Sifruno from before them, to which the
// server went back, still reads the admin's file.
func OpenResellers(dir string) (*Store, error) { return open(dir, true) }

func open(dir string, resellers bool) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, resellers: resellers, wake: make(chan struct{}, 1)}, nil
}

// Path is the record's file, for an admin's Technical details.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// All returns every open and answered request, newest first. Withdrawn ones
// are left out.
func (s *Store) All(now time.Time) ([]Request, error) {
	return s.list(now, func(Request) bool { return true })
}

// For returns what the customers of this reseller asked it for, as All does.
func (s *Store) For(host Customer, now time.Time) ([]Request, error) {
	return s.list(now, func(r Request) bool { return r.Host.same(host) })
}

// Of returns this customer's requests about one website, newest first. Nobody
// else's is among them, even when the website is on several customers' lists.
func (s *Store) Of(website string, who Customer, now time.Time) ([]Request, error) {
	return s.list(now, func(r Request) bool { return r.Website == website && r.Customer.same(who) })
}

func (s *Store) list(now time.Time, want func(Request) bool) ([]Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return nil, err
	}
	s.tidy(&v, now)
	out := []Request{}
	for _, r := range v.Requests {
		if r.State != StateWithdrawn && want(r) {
			out = append(out, r.shown())
		}
	}
	// The file has the order they were sent in.
	slices.Reverse(out)
	return out, nil
}

// Send keeps a new request and returns it. ask has the website, its domain,
// the customer, the login, the kind and the text, and in the resellers' store
// the host. The same request again, while the first is open, is the first
// one: two presses never make two.
func (s *Store) Send(ask Request, now time.Time) (Request, error) {
	text, err := CleanText(ask.Kind, ask.Text)
	if err != nil {
		return Request{}, err
	}
	if !hexID.MatchString(ask.Website) || ask.Domain == "" || ask.Customer.Username == "" || ask.By == "" || s.resellers != (ask.Host.Username != "") {
		return Request{}, errors.New("customerrequests: the website, the sender or the host is missing")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return Request{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return Request{}, err
	}
	s.tidy(&v, now)
	here, today, all, hosts := 0, 0, 0, 0
	for _, r := range v.Requests {
		own := r.Customer.same(ask.Customer)
		if r.State == StateOpen {
			all++
			if r.Host.same(ask.Host) {
				hosts++
			}
		}
		if own && r.State == StateOpen && r.Website == ask.Website {
			if r.Kind == ask.Kind && r.Text == text {
				return r, nil
			}
			here++
		}
		// A time ahead of now is a clock that was put back.
		if since := now.Sub(r.SentAt); own && since >= 0 && since < Day {
			today++
		}
	}
	switch {
	case here >= MaxOpen:
		return Request{}, ErrOpen
	case today >= MaxDay:
		return Request{}, ErrDay
	case all >= maxAllOpen, s.resellers && hosts >= maxResellerOpen:
		return Request{}, ErrFull
	}
	r := Request{ID: hex.EncodeToString(id), Website: ask.Website, Domain: ask.Domain, Customer: ask.Customer, Host: ask.Host, By: ask.By,
		Kind: ask.Kind, Text: text, State: StateOpen, SentAt: now.UTC().Truncate(time.Second), Revision: 1}
	v.Requests = append(v.Requests, r)
	if err := s.write(v); err != nil {
		return Request{}, err
	}
	s.wakeMail()
	return r, nil
}

// Withdraw takes back a customer's own open request about the website. Its
// text goes at once. Withdrawing it again changes nothing.
func (s *Store) Withdraw(id, website string, who Customer, now time.Time) error {
	_, err := s.change(id, now, func(r *Request) (bool, error) {
		switch {
		case r.Website != website || !r.Customer.same(who):
			return false, ErrNotFound
		case r.State == StateWithdrawn:
			return false, nil
		case r.State != StateOpen:
			return false, ErrAnswered
		}
		r.State, r.Text = StateWithdrawn, ""
		return true, nil
	})
	return err
}

// Answer marks an open request done or declined, with a note the customer
// reads or none; tell also has the customer emailed that there is an answer
// (mail.go). expected is the revision the admin saw; ErrStale returns the
// request as another admin answered it.
func (s *Store) Answer(id, state, note, by string, tell bool, expected uint64, now time.Time) (Request, error) {
	return s.answer(Customer{}, id, state, note, by, tell, expected, now)
}

// AnswerAs is a reseller's answer, to a request for it only: another
// reseller's is none. The panel emails nobody for it: this server does not
// write to a reseller's customers.
func (s *Store) AnswerAs(host Customer, id, state, note, by string, expected uint64, now time.Time) (Request, error) {
	return s.answer(host, id, state, note, by, false, expected, now)
}

func (s *Store) answer(host Customer, id, state, note, by string, tell bool, expected uint64, now time.Time) (Request, error) {
	if state != StateDone && state != StateDeclined {
		return Request{}, &FieldError{"state", "Choose whether it is done or declined."}
	}
	note, err := CleanNote(note)
	if err != nil {
		return Request{}, err
	}
	answered, err := s.change(id, now, func(r *Request) (bool, error) {
		switch {
		case !r.Host.same(host):
			return false, ErrNotFound
		case r.State == StateWithdrawn:
			return false, ErrWithdrawn
		case r.State == state && r.Note == note && r.AnsweredBy == by && (r.Told != "") == tell && r.Revision == expected+1:
			// The same answer again: the first one's reply was lost on its way.
			return false, nil
		case r.State != StateOpen || r.Revision != expected:
			return false, ErrStale
		}
		r.State, r.Note, r.AnsweredBy = state, note, by
		if tell {
			r.Told = ToldWaiting
		}
		return true, nil
	})
	if err == nil && answered.Told == ToldWaiting {
		s.wakeMail()
	}
	if errors.Is(err, ErrNotFound) {
		return Request{}, err
	}
	return answered.shown(), err
}

// shown is the request for a reader: an email that is on its way is waiting.
func (r Request) shown() Request {
	if r.Told == toldSending {
		r.Told = ToldWaiting
	}
	return r
}

// wakeMail has the email loop look now.
func (s *Store) wakeMail() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// change runs one change of one request and writes it when edit says so.
func (s *Store) change(id string, now time.Time, edit func(*Request) (bool, error)) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return Request{}, err
	}
	s.tidy(&v, now)
	i := slices.IndexFunc(v.Requests, func(r Request) bool { return r.ID == id })
	if i < 0 {
		return Request{}, ErrNotFound
	}
	r := &v.Requests[i]
	changed, err := edit(r)
	if err != nil || !changed {
		return *r, err
	}
	r.ClosedAt = now.UTC().Truncate(time.Second)
	r.Revision++
	out := *r
	s.tidy(&v, now)
	return out, s.write(v)
}

// Forget drops the requests about a website that was deleted.
func (s *Store) Forget(website string) error {
	return s.drop(func(r Request) bool { return r.Website == website })
}

// Keep drops the requests for a reseller that is no longer one of hosts: its
// login was removed, so nobody can read or answer them.
func (s *Store) Keep(is func(host Customer) bool) error {
	return s.drop(func(r Request) bool { return s.resellers && !is(r.Host) })
}

func (s *Store) drop(gone func(Request) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	before := len(v.Requests)
	v.Requests = slices.DeleteFunc(v.Requests, gone)
	if len(v.Requests) == before {
		return nil
	}
	return s.write(v)
}

// tidy drops what is kept no longer: withdrawn requests after a day, answered
// ones after Kept, and the ones answered first past MaxAnswered (of a reseller
// past MaxResellerAnswered). An open request always stays.
func (s *Store) tidy(v *file, now time.Time) {
	v.Requests = slices.DeleteFunc(v.Requests, func(r Request) bool {
		switch r.State {
		case StateOpen:
			return false
		case StateWithdrawn:
			return now.Sub(r.SentAt) >= Day
		}
		return now.Sub(r.ClosedAt) >= Kept
	})
	if !s.resellers {
		v.dropFirst(MaxAnswered, func(Request) bool { return true })
		return
	}
	var hosts []Customer
	for _, r := range v.Requests {
		if !slices.ContainsFunc(hosts, r.Host.same) {
			hosts = append(hosts, r.Host)
		}
	}
	for _, host := range hosts {
		v.dropFirst(MaxResellerAnswered, func(r Request) bool { return r.Host.same(host) })
	}
	v.dropFirst(maxResellersAnswered, func(Request) bool { return true })
}

// dropFirst keeps at most most answered requests of those that count, and
// drops the ones answered first.
func (v *file) dropFirst(most int, counts func(Request) bool) {
	answered := func(r Request) bool { return r.State != StateOpen && r.State != StateWithdrawn && counts(r) }
	var closed []time.Time
	for _, r := range v.Requests {
		if answered(r) {
			closed = append(closed, r.ClosedAt)
		}
	}
	over := len(closed) - most
	if over <= 0 {
		return
	}
	slices.SortFunc(closed, time.Time.Compare)
	last := closed[over-1]
	v.Requests = slices.DeleteFunc(v.Requests, func(r Request) bool {
		if over == 0 || !answered(r) || r.ClosedAt.After(last) {
			return false
		}
		over--
		return true
	})
}

func (s *Store) read() (file, error) {
	bad := func(format string, args ...any) (file, error) {
		return file{}, fmt.Errorf("%s: %w: %s", s.Path(), ErrUnreadable, fmt.Sprintf(format, args...))
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return bad("%v", err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return file{Version: 1}, nil
	}
	if err != nil {
		return bad("%v", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return bad("%v", err)
	}
	if len(raw) > maxFileBytes {
		return bad("larger than %d bytes", maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return bad("%v", err)
	}
	if d.More() {
		return bad("more than one JSON value")
	}
	if v.Version != 1 {
		return bad("version %d", v.Version)
	}
	seen := map[string]bool{}
	for i, r := range v.Requests {
		if !hexID.MatchString(r.ID) || seen[r.ID] || !r.sound() || s.resellers != (r.Host.Username != "") {
			return bad("request %d is not one the panel writes", i+1)
		}
		seen[r.ID] = true
	}
	return v, nil
}

// sound reports whether the request is one this package writes.
func (r Request) sound() bool {
	if !hexID.MatchString(r.Website) || r.Domain == "" || r.Customer.Username == "" || r.By == "" || r.SentAt.IsZero() || r.Revision == 0 {
		return false
	}
	note, err := CleanNote(r.Note)
	if err != nil || note != r.Note {
		return false
	}
	if !slices.Contains([]string{"", ToldWaiting, toldSending, ToldSent, ToldFailed, ToldUnknown}, r.Told) || r.Told != "" && r.State != StateDone && r.State != StateDeclined {
		return false
	}
	if r.State == StateWithdrawn {
		return slices.Contains(Kinds, r.Kind) && r.Text == "" && !r.ClosedAt.IsZero()
	}
	text, err := CleanText(r.Kind, r.Text)
	if err != nil || text != r.Text {
		return false
	}
	return r.State == StateOpen && r.ClosedAt.IsZero() && r.Note == "" || (r.State == StateDone || r.State == StateDeclined) && !r.ClosedAt.IsZero()
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/plans does.
func (s *Store) write(v file) error {
	v.Version = 1
	var raw bytes.Buffer
	e := json.NewEncoder(&raw)
	// The file is never a page: letters such as < stay one byte each.
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return err
	}
	if raw.Len() > maxFileBytes {
		return ErrFull
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, fileName+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw.Bytes())
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(s.dir)
	return nil
}

// syncDir makes the rename durable where the platform allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
