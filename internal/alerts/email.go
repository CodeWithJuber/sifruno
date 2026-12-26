package alerts

// Alerts by email: up to MaxRecipients addresses, told through the account
// of internal/outmail. It works beside the webhook with the same rules on
// when a message goes out, and keeps its own record in email.json, so a
// panel from before it reads alerts.json as it always did.
//
// A delivery that fails is tried again later: after 5 minutes, then 10, 20,
// 40 and then every hour, so a wrong password is not sent to the mail
// service every 5 minutes for days. A save here or of the account tries at
// the next check.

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

// EmailDelivery is the outcome of the last alert sent by email.
type EmailDelivery struct {
	At        time.Time `json:"at"`
	Delivered bool      `json:"delivered"`
	Reason    string    `json:"reason"`
	Technical string    `json:"technical"`
}

// EmailRecord is everything kept about alerts by email.
type EmailRecord struct {
	Enabled      bool           `json:"enabled"`
	Recipients   []string       `json:"recipients"`
	Revision     uint64         `json:"revision"`
	Reported     []Finding      `json:"reported"`
	LastDelivery *EmailDelivery `json:"last_delivery"`
	// Failures counts the deliveries that failed in a row, and
	// FailedAccount is the account's revision they failed with.
	Failures      int    `json:"failures"`
	FailedAccount uint64 `json:"failed_account"`
}

type emailFile struct {
	Version int `json:"version"`
	EmailRecord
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
// revision. Changed addresses forget what was reported: a new reader has
// been told nothing.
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
		if !slices.Equal(r.Recipients, recipients) {
			r.Reported = nil
		}
		r.Enabled, r.Recipients, r.Failures = enabled, slices.Clone(recipients), 0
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
	raw, err := json.Marshal(emailFile{Version: 1, EmailRecord: r})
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
	if len(raw) > maxFileBytes || d.Decode(&v) != nil || d.More() || v.Version != 1 || !validRecipients(v.Recipients) {
		return EmailRecord{}, fmt.Errorf("%w: not a record the panel wrote", ErrUnreadable)
	}
	return v.EmailRecord, nil
}

// write replaces the file atomically, as Store.write does.
func (s *EmailStore) write(raw []byte) error {
	path := s.Path()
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
	syncDir(s.dir)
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
	if err != nil || !r.Enabled || len(r.Recipients) == 0 {
		return false
	}
	_, set, err := e.mailer.Account()
	return err == nil && set
}

// retryWait is how long after the n-th failure in a row the next try waits.
func retryWait(n int) time.Duration {
	wait := Interval
	for ; n > 1 && wait < maxRetryWait; n-- {
		wait *= 2
	}
	return min(wait, maxRetryWait)
}

// tellEmail sends what changed since the addresses were last told.
func (e *Evaluator) tellEmail(ctx context.Context, current []Finding) {
	if e.email == nil {
		return
	}
	saved, err := e.email.Read()
	if err != nil {
		e.log("alerts: the record of alerts by email could not be read, so none was sent: " + err.Error())
		return
	}
	added, resolved := difference(current, saved.Reported)
	if len(added) == 0 && len(resolved) == 0 || !saved.Enabled || len(saved.Recipients) == 0 {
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
	// A minute's grace: the checks' timer is not exact.
	if saved.Failures > 0 && saved.FailedAccount == account && saved.LastDelivery != nil &&
		e.now().Sub(saved.LastDelivery.At) < retryWait(saved.Failures)-time.Minute {
		return
	}
	result := e.mailer.Send(ctx, emailMessage(e.server, saved.Recipients, added, resolved))
	if !result.Delivered {
		e.log("alerts: email: " + result.Reason)
	}
	if _, err := e.email.update(func(r *EmailRecord) error {
		r.LastDelivery = &EmailDelivery{At: e.now().UTC(), Delivered: result.Delivered, Reason: result.Reason, Technical: result.Technical}
		// Saved again while this was being sent: the new addresses have not
		// been told.
		if r.Revision != saved.Revision {
			return nil
		}
		if result.Delivered {
			r.Reported, r.Failures = current, 0
		} else {
			r.Failures, r.FailedAccount = r.Failures+1, account
		}
		return nil
	}); err != nil {
		e.log("alerts: the email's result could not be saved: " + err.Error())
	}
}

// emailMessage is newMessage as an email: its first line is the subject, and
// each new finding's words follow. The findings hold no secret.
func emailMessage(server string, to []string, added, resolved []Finding) outmail.Message {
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
