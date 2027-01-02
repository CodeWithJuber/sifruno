// Package statuspage is the page that says, to anyone who opens it, whether
// this server's services work now and what the admin has written about a
// problem or planned maintenance. It is off until an admin turns it on.
//
// A visitor costs the server nothing: Run looks at the services on a
// schedule, and Public answers from memory. The looking takes the panel's own
// cached list of services (internal/serverinfo), which Server health shows
// as well, and one request to this machine's own web server. The Panel helper
// has no part in it.
package statuspage

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxText is the longest text of a message or an update, in letters
	// (Unicode code points); the panel's field counts the same way.
	MaxText = 1000
	// MaxAhead is how far ahead maintenance may end: a year, and the day a
	// leap year adds.
	MaxAhead = 366 * 24 * time.Hour
	// KeptFor is how long a message stays on the page after it was closed,
	// or after its maintenance ended.
	KeptFor = 7 * 24 * time.Hour
	// MaxOpen and MaxTexts bound the page: messages that are not closed, and
	// the texts of one message, its first one included. MaxClosed is how many
	// closed ones stay; the oldest go first.
	MaxOpen   = 5
	MaxTexts  = 10
	MaxClosed = 10
)

// The kinds of message.
const (
	KindProblem     = "problem"
	KindMaintenance = "maintenance"
)

// The states of a message. Maintenance that has reached its end is over by
// itself, so a page nobody looks after does not go on announcing it.
const (
	StateOpen    = "open"    // a problem that is not closed
	StatePlanned = "planned" // maintenance that has not begun
	StateNow     = "now"     // maintenance between its start and end
	StateOver    = "over"    // maintenance past its end, not closed
	StateClosed  = "closed"  // closed by an admin
)

// Text is one thing the admin wrote, and when.
type Text struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// Message is a problem or planned maintenance: what was written first, and
// every update after it, oldest first.
type Message struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Starts and Ends are maintenance's own; zero for a problem.
	Starts   time.Time `json:"starts,omitzero"`
	Ends     time.Time `json:"ends,omitzero"`
	Texts    []Text    `json:"texts"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
}

// State is what the message is at now.
func (m Message) State(now time.Time) string {
	switch {
	case !m.ClosedAt.IsZero():
		return StateClosed
	case m.Kind != KindMaintenance:
		return StateOpen
	case now.Before(m.Starts):
		return StatePlanned
	case now.Before(m.Ends):
		return StateNow
	}
	return StateOver
}

// finished is when the message stopped being news; false while it is.
func (m Message) finished(now time.Time) (time.Time, bool) {
	switch m.State(now) {
	case StateClosed:
		return m.ClosedAt, true
	case StateOver:
		return m.Ends, true
	}
	return time.Time{}, false
}

// shown reports whether the page still has the message at now.
func (m Message) shown(now time.Time) bool {
	at, done := m.finished(now)
	return !done || now.Before(at.Add(KeptFor))
}

// Record is what the panel keeps: the switch and the messages, oldest first.
// Revision 0 is a record that was never saved; each save raises it and names
// the one it saw.
type Record struct {
	Enabled  bool      `json:"enabled"`
	Messages []Message `json:"messages"`
	Revision uint64    `json:"revision"`
}

// FieldError is something the page cannot keep: the field, and why, in words
// a person reads.
type FieldError struct {
	Field string // text, kind, starts or ends
	Why   string
}

func (e *FieldError) Error() string { return e.Why }

var (
	// ErrStale: the record was saved by another admin after the revision the
	// change named; nothing was changed.
	ErrStale = errors.New("statuspage: the status page changed since it was read")
	// ErrNotFound: there is no message with that id any more.
	ErrNotFound = errors.New("statuspage: no such message")
	// ErrClosed: the message is closed, so it takes no more updates.
	ErrClosed = errors.New("statuspage: the message is closed")
	// ErrUnreadable: the file is there but is not a record this package
	// wrote. The page is then off, and no change replaces the file.
	ErrUnreadable = errors.New("statuspage: the saved status page could not be read")
)

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// Clean trims a text and checks it, as customernotice.Clean does for the
// notice to customers: valid text, lines and tabs but no other control
// character, at most MaxText letters. The panel's status-page.ts has the same
// rules and words. An empty result means nothing was written. It is kept and
// sent as text, never as markup.
func Clean(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", &FieldError{"text", "The message is not valid text."}
	}
	text = strings.TrimSpace(lineBreaks.Replace(text))
	if !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) }) {
		return "", nil
	}
	if strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return "", &FieldError{"text", "The message has a hidden control character. Write it again without it."}
	}
	if n := utf8.RuneCountInString(text); n > MaxText {
		return "", &FieldError{"text", fmt.Sprintf("The message is %d letters long; it can be at most %d. Shorten it.", n, MaxText)}
	}
	return text, nil
}

func written(text string) (string, error) {
	text, err := Clean(text)
	if err == nil && text == "" {
		err = &FieldError{"text", "Nothing was written. Write what customers should know."}
	}
	return text, err
}

// checkTimes checks maintenance's start and end at now.
func checkTimes(starts, ends, now time.Time) error {
	switch {
	case starts.IsZero():
		return &FieldError{"starts", "Maintenance needs the time it starts. Choose one."}
	case ends.IsZero():
		return &FieldError{"ends", "Maintenance needs the time it ends. Choose one; you can change it with an update."}
	case !ends.After(starts):
		return &FieldError{"ends", "The maintenance would end before it starts. Choose a later end."}
	case !ends.After(now):
		return &FieldError{"ends", "The time the maintenance ends has passed already. Choose a later one."}
	case ends.After(now.Add(MaxAhead)):
		return &FieldError{"ends", "The maintenance would end more than a year from now. Choose an earlier time."}
	}
	return nil
}

// add, update, closeMessage and remove make one change to the record. The
// caller holds the lock and saves the result.

func (r *Record) add(id, kind, text string, starts, ends, now time.Time) error {
	text, err := written(text)
	if err != nil {
		return err
	}
	starts, ends = second(starts), second(ends)
	switch kind {
	case KindProblem:
		if !starts.IsZero() || !ends.IsZero() {
			return &FieldError{"kind", "Only maintenance has a start and an end. Choose Planned maintenance, or leave the times out."}
		}
	case KindMaintenance:
		if err := checkTimes(starts, ends, now); err != nil {
			return err
		}
	default:
		return &FieldError{"kind", "Choose whether the message is about a problem or planned maintenance."}
	}
	open := 0
	for _, m := range r.Messages {
		if _, done := m.finished(now); !done {
			open++
		}
	}
	if open >= MaxOpen {
		return &FieldError{"text", fmt.Sprintf("The page has %d messages that are not closed, which is the most it can have. Close one first.", MaxOpen)}
	}
	r.Messages = append(r.Messages, Message{ID: id, Kind: kind, Starts: starts, Ends: ends, Texts: []Text{{At: second(now), Text: text}}})
	return nil
}

// find is the message with the id while it takes changes.
func (r *Record) find(id string, now time.Time) (*Message, error) {
	for i := range r.Messages {
		if r.Messages[i].ID == id && r.Messages[i].shown(now) {
			if !r.Messages[i].ClosedAt.IsZero() {
				return nil, ErrClosed
			}
			return &r.Messages[i], nil
		}
	}
	return nil, ErrNotFound
}

// update adds a text, and gives maintenance another end when ends is set.
func (r *Record) update(id, text string, ends, now time.Time) error {
	m, err := r.find(id, now)
	if err != nil {
		return err
	}
	if text, err = written(text); err != nil {
		return err
	}
	if len(m.Texts) >= MaxTexts {
		return &FieldError{"text", fmt.Sprintf("This message has %d texts, which is the most it can have. Close it and write a new one.", MaxTexts)}
	}
	if ends = second(ends); !ends.IsZero() && !ends.Equal(m.Ends) {
		if m.Kind != KindMaintenance {
			return &FieldError{"ends", "Only maintenance has an end. Leave the time out."}
		}
		if err := checkTimes(m.Starts, ends, now); err != nil {
			return err
		}
		m.Ends = ends
	}
	m.Texts = append(m.Texts, Text{At: second(now), Text: text})
	return nil
}

// closeMessage closes the message, with a last text when there is one.
func (r *Record) closeMessage(id, text string, now time.Time) error {
	m, err := r.find(id, now)
	if err != nil {
		return err
	}
	if text, err = Clean(text); err != nil {
		return err
	}
	if text != "" {
		// A last word always fits: closing must not need a shorter history.
		m.Texts = append(m.Texts, Text{At: second(now), Text: text})
	}
	m.ClosedAt = second(now)
	return nil
}

// remove takes the message off the page, closed or not: for a text that
// should never have been there.
func (r *Record) remove(id string) error {
	for i, m := range r.Messages {
		if m.ID == id {
			r.Messages = append(r.Messages[:i:i], r.Messages[i+1:]...)
			return nil
		}
	}
	return ErrNotFound
}

// tidy drops what the page no longer shows, and the oldest finished messages
// beyond MaxClosed.
func (r *Record) tidy(now time.Time) {
	kept, done := make([]Message, 0, len(r.Messages)), 0
	for _, m := range r.Messages {
		if m.shown(now) {
			kept = append(kept, m)
			if _, finished := m.finished(now); finished {
				done++
			}
		}
	}
	for done > MaxClosed {
		oldest := -1
		var at time.Time
		for i, m := range kept {
			if t, finished := m.finished(now); finished && (oldest < 0 || t.Before(at)) {
				oldest, at = i, t
			}
		}
		kept = append(kept[:oldest], kept[oldest+1:]...)
		done--
	}
	r.Messages = kept
}

// valid reports why a record read from disk is not one this package saves.
func (r *Record) valid() error {
	if r.Revision == 0 {
		return errors.New("revision 0")
	}
	seen := map[string]bool{}
	for _, m := range r.Messages {
		if m.ID == "" || seen[m.ID] || len(m.Texts) == 0 || len(m.Texts) > MaxTexts+1 {
			return errors.New("a message that is not one this panel saves")
		}
		seen[m.ID] = true
		if maintenance := m.Kind == KindMaintenance; (!maintenance && m.Kind != KindProblem) || maintenance != m.Ends.After(m.Starts) {
			return errors.New("a message of a kind or with times this panel does not save")
		}
		for _, t := range m.Texts {
			if clean, err := Clean(t.Text); err != nil || clean != t.Text || clean == "" {
				return errors.New("a text that is not one this panel saves")
			}
		}
	}
	return nil
}

func second(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }
