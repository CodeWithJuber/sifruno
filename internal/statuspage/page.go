package statuspage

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
	"runtime"
	"slices"
	"sync"
	"time"

	"sifruno/internal/alerts"
	"sifruno/internal/securestate"
)

// fileName is the record's file in the page's folder; maxFileBytes bounds
// what a read takes from it: every message and text the page can have, with
// letters of six bytes each, as JSON may write them.
const (
	fileName     = "status-page.json"
	maxFileBytes = 2 << 20
)

// Config is what a Page needs.
type Config struct {
	// Dir is its private state folder.
	Dir string
	// Groups is what this server offers (Offered), in the page's order.
	Groups []Group
	// Monitor is the panel's cached list of services.
	Monitor alerts.ServiceMonitor
	// WebAnswers reports whether the web server answers (Answers).
	WebAnswers func(context.Context) bool
	// Now is the clock; nil: time.Now.
	Now func() time.Time
}

// Page is the status page: its record, and the last reading of the services.
// Both are in memory; the record's file is written on each change.
type Page struct {
	config Config
	wake   chan struct{}

	mu      sync.Mutex
	record  Record
	readErr error
	// turn counts how often the page was turned on or off.
	turn     uint64
	readings []reading
	looked   time.Time
}

// Open makes or opens the private folder (0700) and reads the record. One
// that cannot be read does not stop the panel: the page is then off, and an
// admin sees the problem on Settings.
func Open(config Config) (*Page, error) {
	dir, err := securestate.Dir(config.Dir)
	if err != nil {
		return nil, err
	}
	config.Dir = dir
	if config.Now == nil {
		config.Now = time.Now
	}
	p := &Page{config: config, wake: make(chan struct{}, 1), readings: make([]reading, len(config.Groups))}
	p.record, p.readErr = p.read()
	return p, nil
}

// Path is the record's file, for an admin's Technical details.
func (p *Page) Path() string { return filepath.Join(p.config.Dir, fileName) }

// View is the page as a visitor gets it, and nothing else of the server.
type View struct {
	// CheckedAt is when the services were last looked at; zero when they
	// were not yet.
	CheckedAt time.Time     `json:"checked_at,omitzero"`
	Groups    []GroupState  `json:"groups"`
	Messages  []ViewMessage `json:"messages"`
}

// ViewMessage is a message as the page shows it. ID is for an admin alone.
type ViewMessage struct {
	ID       string    `json:"id,omitempty"`
	Kind     string    `json:"kind"`
	State    string    `json:"state"`
	Starts   time.Time `json:"starts,omitzero"`
	Ends     time.Time `json:"ends,omitzero"`
	ClosedAt time.Time `json:"closed_at,omitzero"`
	Texts    []Text    `json:"texts"`
}

// Public is the page for a visitor, from memory; false while it is off.
func (p *Page) Public() (View, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.record.Enabled {
		return View{}, false
	}
	view := p.view()
	for i := range view.Messages {
		view.Messages[i].ID = ""
	}
	return view, true
}

// Admin is the page as Settings shows it, with the ids a change names, the
// switch and the revision. While the page is off it has no groups.
func (p *Page) Admin() (view View, enabled bool, revision uint64, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readErr != nil {
		// Somebody may have moved the damaged file out of the way.
		if p.record, p.readErr = p.read(); p.readErr != nil {
			return View{}, false, 0, p.readErr
		}
		p.turned()
	}
	return p.view(), p.record.Enabled, p.record.Revision, nil
}

// view is the page now. The caller holds the lock.
func (p *Page) view() View {
	now := p.config.Now()
	view := View{Groups: []GroupState{}, Messages: []ViewMessage{}}
	if p.record.Enabled {
		fresh := !p.looked.IsZero() && now.Sub(p.looked) < readingLasts && !p.looked.After(now)
		view.CheckedAt = second(p.looked)
		for i, group := range p.config.Groups {
			state := GroupState{ID: group.ID, State: StateUnknown}
			if fresh {
				state.State = p.readings[i].State
				if !p.readings[i].Since.IsZero() {
					state.Since = second(p.readings[i].Since)
				}
			}
			view.Groups = append(view.Groups, state)
		}
	}
	// Newest first, and what is finished after what is not.
	var finished []ViewMessage
	for _, m := range slices.Backward(p.record.Messages) {
		if !m.shown(now) {
			continue
		}
		shown := ViewMessage{ID: m.ID, Kind: m.Kind, State: m.State(now), Starts: m.Starts, Ends: m.Ends, ClosedAt: m.ClosedAt, Texts: slices.Clone(m.Texts)}
		if _, done := m.finished(now); done {
			finished = append(finished, shown)
		} else {
			view.Messages = append(view.Messages, shown)
		}
	}
	view.Messages = append(view.Messages, finished...)
	return view
}

// SetEnabled turns the page on or off. Off forgets every reading.
func (p *Page) SetEnabled(on bool, expected uint64) error {
	return p.change(expected, func(r *Record, _ time.Time) error { r.Enabled = on; return nil })
}

// Write puts a new message on the page. starts and ends are maintenance's.
func (p *Page) Write(kind, text string, starts, ends time.Time, expected uint64) error {
	return p.change(expected, func(r *Record, now time.Time) error { return r.add(newID(), kind, text, starts, ends, now) })
}

// Update adds a text to a message, and gives maintenance another end when
// ends is set.
func (p *Page) Update(id, text string, ends time.Time, expected uint64) error {
	return p.change(expected, func(r *Record, now time.Time) error { return r.update(id, text, ends, now) })
}

// Close closes a message, with a last text when there is one. The page shows
// it for KeptFor.
func (p *Page) Close(id, text string, expected uint64) error {
	return p.change(expected, func(r *Record, now time.Time) error { return r.closeMessage(id, text, now) })
}

// Remove takes a message off the page at once.
func (p *Page) Remove(id string, expected uint64) error {
	return p.change(expected, func(r *Record, _ time.Time) error { return r.remove(id) })
}

// change makes one change when expected is the saved revision, and saves it.
// Anything that fails leaves the record as it was.
func (p *Page) change(expected uint64, edit func(*Record, time.Time) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readErr != nil {
		return p.readErr
	}
	if p.record.Revision != expected {
		return ErrStale
	}
	now := p.config.Now()
	next := Record{Enabled: p.record.Enabled, Revision: p.record.Revision + 1, Messages: slices.Clone(p.record.Messages)}
	for i := range next.Messages {
		next.Messages[i].Texts = slices.Clone(next.Messages[i].Texts)
	}
	if err := edit(&next, now); err != nil {
		return err
	}
	next.tidy(now)
	if err := p.write(next); err != nil {
		return err
	}
	turned := next.Enabled != p.record.Enabled
	p.record = next
	if turned {
		p.turned()
	}
	return nil
}

// turned forgets the readings and wakes Run. The caller holds the lock.
func (p *Page) turned() {
	p.turn++
	p.looked = time.Time{}
	clear(p.readings)
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func newID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw) // never fails; see crypto/rand
	return hex.EncodeToString(raw)
}

// file is the record on disk.
type file struct {
	Version int    `json:"version"`
	Page    Record `json:"page"`
}

func (p *Page) read() (Record, error) {
	path := p.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, nil
	}
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Record{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Record{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 {
		return Record{}, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	if err := v.Page.valid(); err != nil {
		return Record{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	return v.Page, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/customernotice does.
func (p *Page) write(record Record) error {
	raw, err := json.MarshalIndent(file{Version: 1, Page: record}, "", "  ")
	if err != nil {
		return err
	}
	path := p.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	tmp := path + ".tmp-" + newID()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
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
	syncDir(p.config.Dir)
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
