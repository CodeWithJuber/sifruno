// Package resetmail emails a customer the link with which it chooses a new
// password after forgetting the old one, and tells it once the password was
// changed that way. It is off until an admin turns it on, and sends through
// the admin's email account (internal/outmail). Who gets a link, how many and
// what the link opens is internal/operator's to say (password_reset.go).
//
// The link is never logged, kept on disk or shown to an admin. What came of
// the last emails is kept in memory only, for the admin to see why a customer
// got none; the links themselves do not outlive the panel either.
//
// The setting is beside the one of the disk space emails (internal/spacemail),
// so that whatever saves and brings back that folder carries it too.
package resetmail

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"sifruno/internal/hostcontact"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/securestate"
)

const (
	// maxSent is how many of the last emails an admin can look up.
	maxSent   = 20
	logPrefix = "email to a customer about a forgotten password: "
)

// retries are the waits before another try, when the mail server refused for
// now: many refuse a sender they do not know for the first few minutes. The
// link runs for an hour.
var retries = []time.Duration{2 * time.Minute, 6 * time.Minute}

// Mailer sends through the admin's account (*outmail.Mailer).
type Mailer interface {
	Account() (revision uint64, set bool, err error)
	Send(ctx context.Context, m outmail.Message) outmail.Result
}

// Config is what a Sender works with. Contact is the host's support contact.
type Config struct {
	Dir     string
	Mailer  Mailer
	Contact func() hostcontact.Contact
	Log     func(string)
	// Now and Wait are for tests. Wait pauses between two tries.
	Now  func() time.Time
	Wait func(time.Duration)
}

// Sent is how one of the last emails went.
type Sent struct {
	At       time.Time
	Username string
	Address  string
	// Changed: it said that the password was changed; otherwise it brought
	// the link.
	Changed   bool
	Delivered bool
	// Unknown: handed over and never answered for, so it may have arrived.
	Unknown bool
	// Again: refused for now, and the panel tries again by itself.
	Again     bool
	Reason    string
	Technical string
}

// Status is the setting and the last emails, the newest first.
type Status struct {
	Enabled  bool
	Revision uint64
	Sent     []Sent
}

// Sender keeps the setting and sends. Use Open.
type Sender struct {
	Config
	dir string
	// mu orders reads and saves of the file, and guards sent.
	mu   sync.Mutex
	sent []*Sent
}

var _ operator.PasswordResetMail = (*Sender)(nil)

// Open makes or opens the private folder (0700) that keeps the setting. A
// setting that cannot be read does not stop the panel: no link is sent, and
// the admin sees the problem on Settings.
func Open(c Config) (*Sender, error) {
	dir, err := securestate.Dir(c.Dir)
	if err != nil {
		return nil, err
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Wait == nil {
		c.Wait = time.Sleep
	}
	if c.Log == nil {
		c.Log = func(string) {}
	}
	return &Sender{Config: c, dir: dir}, nil
}

func (s *Sender) Status() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return Status{}, err
	}
	out := Status{Enabled: v.Enabled, Revision: v.Revision}
	for i := len(s.sent) - 1; i >= 0; i-- {
		out.Sent = append(out.Sent, *s.sent[i])
	}
	return out, nil
}

// Save turns the emails on or off when expected is the saved revision.
func (s *Sender) Save(enabled bool, expected uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.read()
	if err != nil {
		return err
	}
	if v.Revision != expected {
		return ErrStale
	}
	return s.write(setting{Enabled: enabled, Revision: v.Revision + 1})
}

// Available implements operator.PasswordResetMail. It is read by everyone who
// opens the sign-in page, so it says only yes or no.
func (s *Sender) Available() bool {
	s.mu.Lock()
	v, err := s.read()
	s.mu.Unlock()
	if err != nil || !v.Enabled {
		return false
	}
	_, set, err := s.Mailer.Account()
	return err == nil && set
}

// SendLink implements operator.PasswordResetMail. It waits for the first try;
// later ones go on by themselves, while the link still works.
func (s *Sender) SendLink(r operator.PasswordReset) {
	s.send(r, linkMessage(r, s.Contact()), s.note(r, false), func() bool { return r.Works() && s.Available() })
}

// send tries at once, and after a refusal for now again while wanted says so.
func (s *Sender) send(r operator.PasswordReset, m outmail.Message, entry *Sent, wanted func() bool) {
	if s.try(r, m, entry, len(retries) > 0) {
		return
	}
	go func() {
		for i, wait := range retries {
			s.Wait(wait)
			if !wanted() || s.try(r, m, entry, i < len(retries)-1) {
				s.done(entry)
				return
			}
		}
	}()
}

// SendChanged implements operator.PasswordResetMail. It tells of something
// that has happened, so it is also sent after the links were turned off.
func (s *Sender) SendChanged(r operator.PasswordReset) {
	s.send(r, changedMessage(r, s.Contact()), s.note(r, true), func() bool { return true })
}

// Skipped implements operator.PasswordResetMail.
func (s *Sender) Skipped(username, why string) {
	if username != "" {
		why = username + ": " + why
	}
	s.Log(logPrefix + "no link was sent: " + why)
}

func (s *Sender) note(r operator.PasswordReset, changed bool) *Sent {
	entry := &Sent{At: s.Now().UTC(), Username: r.Username, Address: r.Email, Changed: changed, Reason: "It is being sent."}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, entry)
	if over := len(s.sent) - maxSent; over > 0 {
		s.sent = s.sent[over:]
	}
	return entry
}

// done: nothing more is tried for the entry.
func (s *Sender) done(entry *Sent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry.Again = false
}

// try sends once, notes what came of it, and reports whether that is final.
// more: another try follows a refusal for now.
func (s *Sender) try(r operator.PasswordReset, m outmail.Message, entry *Sent, more bool) bool {
	var result outmail.Result
	if to, err := outmail.PlainAddress(r.Email); err != nil {
		result = outmail.Result{Kind: outmail.KindInput, Reason: "Not sent: the address kept for this customer is not one the panel can send to. Correct it on the customer's page.", Technical: err.Error()}
	} else {
		m.To = to
		ctx, cancel := context.WithTimeout(context.Background(), outmail.SendTimeout)
		result = s.Mailer.Send(ctx, m)
		cancel()
	}
	result.Reason, result.Technical = withoutLink(r, result.Reason), withoutLink(r, result.Technical)
	again := more && !result.Delivered && result.ForNow
	s.mu.Lock()
	entry.At, entry.Delivered, entry.Unknown, entry.Again = s.Now().UTC(), result.Delivered, result.Kind == outmail.KindUnknown, again
	entry.Reason, entry.Technical = result.Reason, result.Technical
	s.mu.Unlock()
	if !result.Delivered {
		s.Log(logPrefix + r.Username + ": " + result.Reason)
	}
	return !again
}

// linkWords is a link's path and secret, as far as a reply quotes them.
var linkWords = regexp.MustCompile(`(?i)(new-password(?:#|%23))[A-Za-z0-9_-]+`)

// withoutLink takes the link's secret out of what a mail server answered: some
// quote the address they refuse, and the admin reads the reply.
func withoutLink(r operator.PasswordReset, text string) string {
	if _, secret, ok := strings.Cut(r.URL, "#"); ok && secret != "" {
		text = strings.ReplaceAll(text, secret, "[removed]")
	}
	return linkWords.ReplaceAllString(text, "${1}[removed]")
}

func greeting(r operator.PasswordReset) string {
	name := strings.TrimSpace(r.Name)
	if name == "" {
		name = r.Username
	}
	return "Hello " + name + ",\n\n"
}

// subject names the host, as far as it has a name.
func subject(what string, host hostcontact.Contact) string {
	if host.Name == "" {
		return what
	}
	return what + " - " + host.Name
}

// ask is where to turn to: the host's name and the ways to reach it.
func ask(host hostcontact.Contact) string {
	who, ways := "whoever gave you your login", []string{}
	if host.Name != "" {
		who = host.Name
	}
	for _, way := range []string{host.Email, host.Phone, host.URL} {
		if way != "" {
			ways = append(ways, way)
		}
	}
	if len(ways) > 0 {
		return who + " (" + strings.Join(ways, ", ") + ")"
	}
	return who
}

func linkMessage(r operator.PasswordReset, host hostcontact.Contact) outmail.Message {
	return outmail.Message{Subject: subject("Choose a new password", host), Text: greeting(r) +
		"Someone asked for a new password for your login to your website panel. Open this link to choose one:\n" + r.URL + "\n\n" +
		"The link works once, and only for one hour. You also need a code from the authenticator app you sign in with.\n\n" +
		"Your username is " + r.Username + ".\n\n" +
		"If the app is not on your phone any more, this link does not help. Ask " + ask(host) + " for a new setup link instead.\n\n" +
		"If you did not ask for this, you need not do anything: your password stays as it is, and the link alone does not let anyone in.\n"}
}

func changedMessage(r operator.PasswordReset, host hostcontact.Contact) outmail.Message {
	return outmail.Message{Subject: subject("Your password was changed", host), Text: greeting(r) +
		"The password of your login " + r.Username + " to your website panel was changed just now, with a link from an email and a code from your authenticator app. Everyone else who was signed in with this login was signed out.\n\n" +
		"Sign in here: " + r.URL + "\n\n" +
		"If this was not you, tell " + ask(host) + " at once and ask for a new setup link: someone can read your email and has your authenticator app.\n"}
}
