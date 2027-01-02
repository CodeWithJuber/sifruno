package alerts

// Alerts by email: up to MaxRecipients addresses, told through the account
// of internal/outmail. It works beside the webhook with the same rules on
// when a message goes out, and keeps its own record in email.json, so a
// panel from before it reads alerts.json as it always did.
//
// Each address is sent its own message and keeps its own record of what it
// was told, so one that is refused is neither lost nor a reason to tell the
// others twice. What did not reach an address:
//   - the account or the server failed, or the address was refused for now:
//     tried again after 5 minutes, then 10, 20, 40 and then every hour, so a
//     wrong password is not sent to the mail service every 5 minutes for
//     days;
//   - the address was refused for good: not tried again for the same change;
//   - the message was handed over and never answered for: sent once more,
//     because an alert that never came is worse than one that came twice,
//     and then taken as told, because a server that is slow every time would
//     otherwise deliver a copy at every try, without end.
// A save here or of the account tries what is left at the next check.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"sifruno/internal/outmail"
	"sifruno/internal/securestate"
)

// MaxRecipients is the most addresses alerts go to by email.
const MaxRecipients = 5

const (
	emailFileName = "email.json"
	maxRetryWait  = time.Hour
)

// EmailDelivery is the outcome of the last alert sent to an address.
type EmailDelivery struct {
	At        time.Time `json:"at"`
	Delivered bool      `json:"delivered"`
	// Unknown: handed over and never answered for, so it may have arrived.
	Unknown   bool   `json:"unknown"`
	Reason    string `json:"reason"`
	Technical string `json:"technical"`
}

// EmailReader is one address alerts go to. Its lists hold no Detail (brief).
type EmailReader struct {
	Address string `json:"address"`
	// Reported is what needed attention when the address was last told.
	Reported []Finding `json:"reported"`
	// Last is how the last alert to it went, and Account the revision of the
	// account it was sent through. Failures counts the tries in a row, up to
	// that one, that are to be made again.
	Last     *EmailDelivery `json:"last"`
	Account  uint64         `json:"account"`
	Failures int            `json:"failures"`
	// Refused are the changes the server would never take to this address.
	Refused []Finding `json:"refused"`
	// Unanswered are the changes that were handed over once without an answer.
	Unanswered []Finding `json:"unanswered"`
}

// EmailRecord is everything kept about alerts by email.
type EmailRecord struct {
	Enabled  bool          `json:"enabled"`
	Revision uint64        `json:"revision"`
	Readers  []EmailReader `json:"readers"`
}

// Addresses are the readers' addresses, in the admin's order.
func (r EmailRecord) Addresses() []string {
	list := make([]string, len(r.Readers))
	for i, reader := range r.Readers {
		list[i] = reader.Address
	}
	return list
}

// reader is the reader with the address, or nil.
func (r EmailRecord) reader(address string) *EmailReader {
	for i := range r.Readers {
		if strings.EqualFold(r.Readers[i].Address, address) {
			return &r.Readers[i]
		}
	}
	return nil
}

type emailFile struct {
	Version int `json:"version"`
	EmailRecord
	emailFileV1
}

// emailFileV1 is what version 1 of the file kept in place of Readers: one
// state for all the addresses together.
type emailFileV1 struct {
	Recipients    []string       `json:"recipients,omitempty"`
	Reported      []Finding      `json:"reported,omitempty"`
	LastDelivery  *EmailDelivery `json:"last_delivery,omitempty"`
	Failures      int            `json:"failures,omitempty"`
	FailedAccount uint64         `json:"failed_account,omitempty"`
}

var (
	// ErrRecipients: the addresses are not ones alerts can go to.
	ErrRecipients = fmt.Errorf("enter at most %d different email addresses, such as admin@example.com", MaxRecipients)
	// ErrNoRecipients: alerts by email cannot be on with no address.
	ErrNoRecipients = errors.New("alerts: on with no address")
)

// EmailStore keeps the record in one 0600 file in the alerts folder.
type EmailStore struct {
	dir string
	mu  sync.Mutex
}

// OpenEmail opens the record in the alerts folder.
func OpenEmail(dir string) (*EmailStore, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	return &EmailStore{dir: dir}, nil
}

// Path is the record's file, for an admin's Technical details.
func (s *EmailStore) Path() string { return filepath.Join(s.dir, emailFileName) }

// Read returns the record; a missing file is off with no address.
func (s *EmailStore) Read() (EmailRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read()
}

func validRecipients(list []string) bool {
	seen := map[string]bool{}
	for _, a := range list {
		key := strings.ToLower(a)
		if !outmail.ValidAddress(a) || seen[key] {
			return false
		}
		seen[key] = true
	}
	return len(list) <= MaxRecipients
}

// SaveSettings sets on/off and the addresses, if expected is the saved
// revision. An address that stays keeps what it was told, and what is left
// for it is tried at the next check; a new one has been told nothing.
func (s *EmailStore) SaveSettings(enabled bool, recipients []string, expected uint64) (EmailRecord, error) {
	if !validRecipients(recipients) {
		return EmailRecord{}, ErrRecipients
	}
	if enabled && len(recipients) == 0 {
		return EmailRecord{}, ErrNoRecipients
	}
	return s.update(func(r *EmailRecord) error {
		if r.Revision != expected {
			return ErrStale
		}
		readers := make([]EmailReader, len(recipients))
		for i, address := range recipients {
			if known := r.reader(address); known != nil {
				readers[i] = *known
			}
			readers[i].Address, readers[i].Failures, readers[i].Refused = address, 0, nil
		}
		r.Enabled, r.Readers = enabled, readers
		r.Revision++
		return nil
	})
}

func (s *EmailStore) update(change func(*EmailRecord) error) (EmailRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.read()
	if err != nil {
		return EmailRecord{}, err
	}
	before := r
	if err := change(&r); err != nil {
		return before, err
	}
	raw, err := json.Marshal(emailFile{Version: 2, EmailRecord: r})
	if err != nil {
		return EmailRecord{}, err
	}
	if len(raw) >= maxFileBytes {
		return before, fmt.Errorf("alerts: record exceeds %d bytes; previous record kept", maxFileBytes)
	}
	return r, s.write(append(raw, '\n'))
}

func (s *EmailStore) read() (EmailRecord, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return EmailRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return EmailRecord{}, nil
	}
	if err != nil {
		return EmailRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return EmailRecord{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	var v emailFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	bad := len(raw) > maxFileBytes || d.Decode(&v) != nil || d.More()
	if v.Version == 1 {
		for _, address := range v.Recipients {
			v.Readers = append(v.Readers, EmailReader{Address: address, Reported: v.Reported, Last: v.LastDelivery, Account: v.FailedAccount, Failures: v.emailFileV1.Failures})
		}
	}
	if bad || v.Version != 1 && v.Version != 2 || !validRecipients(v.Addresses()) {
		return EmailRecord{}, fmt.Errorf("%w: not a record the panel wrote", ErrUnreadable)
	}
	return v.EmailRecord, nil
}

// write replaces the file atomically, as Store.write does.
func (s *EmailStore) write(raw []byte) error { return replaceFile(s.dir, s.Path(), raw) }

// replaceFile writes a new 0600 file in dir, synced, and renames it over path.
func replaceFile(dir, path string, raw []byte) error {
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := path + ".tmp-" + hex.EncodeToString(suffix)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(raw)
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
	syncDir(dir)
	return nil
}

// Mailer sends email (outmail.Mailer; a test gives its own).
type Mailer interface {
	Account() (revision uint64, set bool, err error)
	Send(ctx context.Context, m outmail.Message) outmail.Result
}

// UseEmail adds alerts by email. Call it before Run.
func (e *Evaluator) UseEmail(store *EmailStore, mailer Mailer) { e.email, e.mailer = store, mailer }

// Email is where alerts by email are kept; nil when the panel has none.
func (e *Evaluator) Email() *EmailStore { return e.email }

// EmailOn reports whether an alert would be sent by email now.
func (e *Evaluator) EmailOn() bool {
	if e.email == nil {
		return false
	}
	r, err := e.email.Read()
	if err != nil || !r.Enabled || len(r.Readers) == 0 {
		return false
	}
	_, set, err := e.mailer.Account()
	return err == nil && set
}

// RetryWait is how long after the n-th failure in a row the next try waits.
func RetryWait(n int) time.Duration {
	wait := Interval
	for ; n > 1 && wait < maxRetryWait; n-- {
		wait *= 2
	}
	return min(wait, maxRetryWait)
}

// brief is the findings without their long words: up to five addresses keep
// lists of their own in one file, and a message about something that is over
// names only its title.
func brief(list []Finding) []Finding {
	short := slices.Clone(list)
	for i := range short {
		short[i].Detail = ""
	}
	return short
}

// within reports whether every change is in list, as the same occurrence: a
// finding that cleared and came back is another one.
func within(changes, list []Finding) bool {
	since := make(map[string]time.Time, len(list))
	for _, f := range list {
		since[f.Key] = f.Since
	}
	for _, f := range changes {
		if t, ok := since[f.Key]; !ok || !t.Equal(f.Since) {
			return false
		}
	}
	return true
}

// refuses reports whether the server would not take these changes to the
// address, through the account as it is saved now.
func (r *EmailReader) refuses(changes []Finding, account uint64) bool {
	return r.Account == account && len(r.Refused) > 0 && within(changes, r.Refused)
}

// waits reports whether the next try is not due yet. A last try that is
// ahead of the clock (the clock was set back since) says nothing about how
// long ago it was, so the next one is due. A minute's grace: the checks'
// timer is not exact.
func (r *EmailReader) waits(now time.Time, account uint64) bool {
	if r.Failures == 0 || r.Last == nil || r.Account != account {
		return false
	}
	since := now.Sub(r.Last.At)
	return since >= 0 && since < RetryWait(r.Failures)-time.Minute
}

// tried keeps what telling the address of changes came to.
func (r *EmailReader) tried(result outmail.Result, at time.Time, account uint64, current, changes []Finding) {
	unknown := result.Kind == outmail.KindUnknown
	r.Last = &EmailDelivery{At: at, Delivered: result.Delivered, Unknown: unknown, Reason: result.Reason, Technical: result.Technical}
	r.Account = account
	switch {
	case result.Delivered, unknown && within(changes, r.Unanswered):
		r.Reported, r.Failures, r.Refused, r.Unanswered = brief(current), 0, nil, nil
	case result.Kind == outmail.KindRecipient && !result.ForNow:
		r.Refused, r.Failures = brief(changes), 0
	case unknown:
		r.Unanswered = brief(changes)
		r.Failures++
	default:
		r.Failures++
	}
}

// tellEmail sends each address what changed since it was last told.
func (e *Evaluator) tellEmail(ctx context.Context, current []Finding) {
	if e.email == nil {
		return
	}
	saved, err := e.email.Read()
	if err != nil {
		e.log("alerts: the record of alerts by email could not be read, so none was sent: " + err.Error())
		return
	}
	type letter struct {
		reader          EmailReader
		added, resolved []Finding
	}
	var due []letter
	for _, r := range saved.Readers {
		if added, resolved := difference(current, r.Reported); len(added)+len(resolved) > 0 {
			due = append(due, letter{r, added, resolved})
		}
	}
	if !saved.Enabled || len(due) == 0 {
		return
	}
	account, set, err := e.mailer.Account()
	if err != nil {
		e.log("alerts: the email account could not be read, so no alert was emailed: " + err.Error())
		return
	}
	if !set {
		return
	}
	at := e.now().UTC()
	due = slices.DeleteFunc(due, func(l letter) bool {
		return l.reader.waits(at, account) || l.reader.refuses(slices.Concat(l.added, l.resolved), account)
	})
	for len(due) > 0 && ctx.Err() == nil {
		result := e.mailer.Send(ctx, emailMessage(e.server, due[0].reader.Address, due[0].added, due[0].resolved))
		if ctx.Err() != nil && !result.Delivered && result.Kind != outmail.KindUnknown {
			return // the panel stops, which says nothing of the server: the next start sends it
		}
		if !result.Delivered {
			e.log("alerts: email: " + result.Reason)
		}
		// What fails before the address is named fails for the others too:
		// a wrong password is not sent once for each of them.
		tried := due[:1]
		if result.Account {
			tried = due
		}
		due = due[len(tried):]
		if _, err := e.email.update(func(r *EmailRecord) error {
			for _, l := range tried {
				reader := r.reader(l.reader.Address)
				if reader == nil {
					continue
				}
				reader.tried(result, at, account, current, slices.Concat(l.added, l.resolved))
				// Saved again while this was being sent: what is left is
				// tried at the next check.
				if r.Revision != saved.Revision {
					reader.Failures, reader.Refused = 0, nil
				}
			}
			return nil
		}); err != nil {
			e.log("alerts: the email's result could not be saved: " + err.Error())
			return
		}
	}
}

// What the panel does by itself about an address that was not told.
const (
	NextAgain   = "again"   // it is tried again
	NextRefused = "refused" // the server refused it for good, so it is not
)

// EmailNext says it for each of the record's readers: NextAgain, NextRefused,
// or "" when nothing is left to tell it or no alert is emailed at all.
func (e *Evaluator) EmailNext(r EmailRecord) []string {
	next := make([]string, len(r.Readers))
	found, err := e.store.Read()
	account, set, accountErr := e.mailer.Account()
	if err != nil || accountErr != nil || !set || !r.Enabled {
		return next
	}
	for i, reader := range r.Readers {
		changes := slices.Concat(difference(found.Current, reader.Reported))
		switch {
		case len(changes) == 0 || reader.Last == nil || reader.Last.Delivered:
		case reader.refuses(changes, account):
			next[i] = NextRefused
		default:
			next[i] = NextAgain
		}
	}
	return next
}

// emailMessage is newMessage as an email: its first line is the subject, and
// each new finding's words follow. The findings hold no secret.
func emailMessage(server, to string, added, resolved []Finding) outmail.Message {
	text := newMessage(server, added, resolved).Text
	subject, _, _ := strings.Cut(text, "\n")
	if len(subject) > 200 {
		subject = "Sifruno alert"
	}
	var b strings.Builder
	b.WriteString(text + "\n")
	for i, f := range added {
		if i == maxListed {
			break
		}
		fmt.Fprintf(&b, "\n%s\n%s\n", f.Title, f.Detail)
	}
	return outmail.Message{To: to, Subject: subject, Text: b.String()}
}
