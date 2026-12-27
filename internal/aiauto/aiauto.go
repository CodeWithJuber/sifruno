// Package aiauto keeps which websites' PHP limits AI help may raise by
// itself, and holds it to its bounds. An admin turns it on for one website at a
// time; it is off everywhere else. The work itself (reading the log, asking the
// service, the change) is internal/api's (ai_help_auto.go), on the panel's one
// timer, the alerts'. Everything that must hold through a restart is here, in
// one private JSON file: what an admin agreed to, which log lines were seen,
// how often the service was asked, and a change that was begun.
//
// Two rules carry the rest. A step is written down before it is taken, so a
// panel that stops in the middle has used up its turn and never takes the same
// step again. And whatever is not understood does nothing: a file that is
// damaged turns it off for every website.
package aiauto

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"sifruno/internal/securestate"
)

// The bounds. A stranger who can write into a website's log can use them up
// and no more.
const (
	Day = 24 * time.Hour
	// AsksPerSite and AsksPerServer are requests to the service in a day,
	// answered or not.
	AsksPerSite   = 3
	AsksPerServer = 20
	// ChangesPerServer is changes in a day on the whole server; a website has
	// one a day.
	ChangesPerServer = 5
	// RaisesPerLimit is how often one limit is raised after an admin turned
	// it on. A website that still hits it then has another problem.
	RaisesPerLimit = 3
	// MaxSites is how many websites may have it on.
	MaxSites = 200

	// keptChanges holds every raise of one turn: Raises counts them.
	keptChanges  = 15
	fileName     = "websites.json"
	maxFileBytes = 4 << 20
	maxText      = 253
)

// Why it stopped for a website. Each lasts until an admin turns it on again.
const (
	StopOff      = "ai-help-off"     // AI help was turned off, or its settings could not be read
	StopService  = "service-changed" // the AI help settings were saved again
	StopHand     = "by-hand"         // a person changed the website's PHP settings
	StopAdmin    = "admin-gone"      // the admin who turned it on was removed, or has no sign-in now
	StopStillHit = "still-hit"       // the same limit was hit again after RaisesPerLimit raises
	StopDown     = "home-down"       // the home page answered before a change and not after it
)

// What came of the last new lines that say PHP hit a limit.
const (
	ResultRaised      = "raised"
	ResultWaiting     = "waiting"      // the website had its change of the day
	ResultCeiling     = "ceiling"      // no limit that was hit may go higher
	ResultAsked       = "asked-enough" // the website's or the server's requests of the day
	ResultServer      = "server-full"  // the server's changes of the day
	ResultHour        = "hour-full"    // the server's requests of the hour, the button's among them
	ResultNoAnswer    = "not-answered"
	ResultNothing     = "nothing-usable" // no suggestion that may be made
	ResultNotChanged  = "not-changed"    // the account service did not make the change
	ResultInterrupted = "interrupted"    // the panel stopped in between
)

var (
	stops   = []string{StopOff, StopService, StopHand, StopAdmin, StopStillHit, StopDown}
	results = []string{ResultRaised, ResultWaiting, ResultCeiling, ResultAsked, ResultServer, ResultHour, ResultNoAnswer, ResultNothing, ResultNotChanged, ResultInterrupted}
)

// Agreement is what an admin turned on: for which service, up to what.
type Agreement struct {
	Domain string `json:"domain"`
	// By is the admin's name, "" for a session opened with the access key.
	By string `json:"by,omitempty"`
	// Service and Revision are the AI help settings the admin agreed to: the
	// host the lines go to, and the settings' revision.
	Service  string `json:"service"`
	Revision uint64 `json:"revision"`
	// Ceilings are the highest value of each limit that may be raised. One
	// that is not named is left alone.
	Ceilings map[string]string `json:"ceilings"`
}

// Change is one limit AI help raised.
type Change struct {
	Setting string `json:"setting"`
	From    string `json:"from"`
	To      string `json:"to"`
	// Before is what was set on the website's page, "" when From came from a
	// move or from PHP's defaults: what Put it back sets again.
	Before string `json:"before,omitempty"`
	// Set is the whole set that is sent for it, by name: what the website's
	// page has once the change is made. It is kept until then.
	Set map[string]string `json:"set,omitempty"`
	// Memory is the memory_limit that was saved, when that was above the
	// website's memory. No set with such a value is taken any more, so Set has
	// the website's memory instead.
	Memory string `json:"memory,omitempty"`
	// Revision is the hosting account's before the change.
	Revision uint64    `json:"revision"`
	At       time.Time `json:"at"`
	// Turn is the Site's when the change was begun.
	Turn uint64 `json:"turn"`
	// Undone says that a person has set the limit to something else since.
	Undone bool `json:"undone,omitempty"`
	// Told says that Activity has its line.
	Told bool `json:"told,omitempty"`
}

// Stop is why and when it stopped by itself, and for StopStillHit which limit.
type Stop struct {
	Why     string    `json:"why"`
	Setting string    `json:"setting,omitempty"`
	At      time.Time `json:"at"`
}

// Last is what came of the last lines that say PHP hit a limit.
type Last struct {
	Result string    `json:"result"`
	At     time.Time `json:"at"`
}

// Site is one website, as it is kept. A website that is off is kept while it
// has changes to tell or requests that count.
type Site struct {
	Agreement
	On bool `json:"on"`
	// Turn counts the times it was turned on: work that began under one turn
	// ends with it.
	Turn  uint64    `json:"turn"`
	Since time.Time `json:"since"`
	// Panel is what is set on the website's page, as this package left it:
	// anything else there is a person's change.
	Panel map[string]string `json:"panel"`
	Seen  []string          `json:"seen"`
	// Paused counts every line up to the next look as seen: the website was
	// suspended.
	Paused bool `json:"paused,omitempty"`
	// Asked are the requests of the last day; Tried is when the last change
	// was begun, whatever became of it.
	Asked   []time.Time `json:"asked,omitempty"`
	Tried   time.Time   `json:"tried,omitzero"`
	Pending *Change     `json:"pending,omitempty"`
	Changes []Change    `json:"changes,omitempty"`
	Stopped *Stop       `json:"stopped,omitempty"`
	Last    *Last       `json:"last,omitempty"`
}

// Raises is how often a limit was raised since it was turned on: by the turn
// and not by the time, which a clock that is put back would make earlier.
func (s Site) Raises(setting string) int {
	n := 0
	for _, c := range s.Changes {
		if c.Setting == setting && c.Turn == s.Turn {
			n++
		}
	}
	return n
}

func (s Site) clone() Site {
	s.Ceilings, s.Panel = maps.Clone(s.Ceilings), maps.Clone(s.Panel)
	s.Seen, s.Asked, s.Changes = slices.Clone(s.Seen), slices.Clone(s.Asked), slices.Clone(s.Changes)
	if s.Pending != nil {
		s.Pending = new(*s.Pending)
		s.Pending.Set = maps.Clone(s.Pending.Set)
	}
	if s.Stopped != nil {
		s.Stopped = new(*s.Stopped)
	}
	if s.Last != nil {
		s.Last = new(*s.Last)
	}
	return s
}

type file struct {
	Version  int             `json:"version"`
	Websites map[string]Site `json:"websites"`
}

var (
	// ErrUnreadable: the file is there but is not one this package wrote.
	ErrUnreadable = errors.New("aiauto: the saved list of websites could not be read")
	// ErrFull: MaxSites websites have it on.
	ErrFull = errors.New("aiauto: no room for another website")
	// ErrEnded: it is off, or was turned on again since the work began.
	ErrEnded = errors.New("aiauto: not on any more")
	// ErrBegun: a change is not finished, or was made in between.
	ErrBegun = errors.New("aiauto: a change is not finished")
)

// Bound is a refusal because a bound is reached; it is one of the results.
type Bound string

func (b Bound) Error() string { return "aiauto: " + string(b) }

var (
	accountID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	seenLine  = regexp.MustCompile(`^[a-f0-9]{16}$`)
	settings  = append(slices.Clone(Limits), "upload_max_filesize")
)

// Store is the list, in memory and in its file.
type Store struct {
	dir   string
	now   func() time.Time
	mu    sync.Mutex
	sites map[string]Site
	dirty bool
}

// Open makes or opens the private folder and reads the list. now is the
// clock, nil for the server's.
func Open(dir string, now func() time.Time) (*Store, error) {
	dir, err := securestate.Dir(dir)
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	s := &Store{dir: dir, now: now}
	if s.sites, err = s.read(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) clock() time.Time { return s.now().UTC().Truncate(time.Second) }

// Get is a website's entry, if it has one.
func (s *Store) Get(id string) (Site, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sites[id]
	return e.clone(), ok
}

// All is every entry, by hosting account id.
func (s *Store) All() map[string]Site {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Site, len(s.sites))
	for id, e := range s.sites {
		out[id] = e.clone()
	}
	return out
}

// change edits one website's entry and writes the list, or leaves both as they
// were. An entry that edit leaves empty is dropped.
func (s *Store) change(id string, edit func(e *Site) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, had := s.sites[id]
	e := before.clone()
	if err := edit(&e); err != nil {
		return err
	}
	s.sites[id] = e
	if err := s.write(); err != nil {
		if had {
			s.sites[id] = before
		} else {
			delete(s.sites, id)
		}
		return err
	}
	return nil
}

// TurnOn turns it on for a website, or on again with another agreement. panel
// is what is set on its page, and lines its log as it is: they are old, so
// nothing that happened before the admin agreed is ever sent. What counts
// against the day's bounds stays.
//
// was is the entry from before panel was read. A change that was begun since,
// or is not finished, may not be in panel, and would then be taken for a
// person's at the next look: ErrBegun.
func (s *Store) TurnOn(id string, a Agreement, was Site, panel map[string]string, lines []string) error {
	if !accountID.MatchString(id) {
		return errors.New("aiauto: not a website")
	}
	return s.change(id, func(e *Site) error {
		if was.Pending != nil || e.Pending != nil || !e.Tried.Equal(was.Tried) {
			return ErrBegun
		}
		on := 0
		for other, site := range s.sites {
			if site.On && other != id {
				on++
			}
		}
		if on >= MaxSites {
			return ErrFull
		}
		e.Agreement, e.On, e.Stopped, e.Last, e.Paused = a, true, nil, nil, false
		e.Turn++
		e.Since = s.clock()
		e.Panel = maps.Clone(panel)
		_, e.Seen = fresh(lines, nil)
		return e.check()
	})
}

// TurnOff turns it off. A change that is being made is still finished and told.
func (s *Store) TurnOff(id string) error {
	if _, ok := s.Get(id); !ok {
		return nil
	}
	return s.change(id, func(e *Site) error {
		e.On, e.Stopped, e.Last, e.Seen = false, nil, nil, nil
		return nil
	})
}

// Stop turns it off for a website and keeps why, if it is still in the turn
// that found the reason. It reports whether it did.
func (s *Store) Stop(id string, turn uint64, why, setting string) bool {
	err := s.change(id, func(e *Site) error {
		if !e.On || e.Turn != turn {
			return ErrEnded
		}
		e.stop(why, setting, s.clock())
		return nil
	})
	return err == nil
}

func (e *Site) stop(why, setting string, at time.Time) {
	e.On, e.Seen, e.Last = false, nil, nil
	e.Stopped = &Stop{Why: why, Setting: setting, At: at}
}

// undone reports whether the newest raise of a limit is undone.
func (e *Site) undone(setting string) bool {
	for _, c := range slices.Backward(e.Changes) {
		if c.Setting == setting {
			return c.Undone
		}
	}
	return false
}

// Hand says that a person changed the website's PHP settings to panel: it
// stops there, and a limit that no longer has the value AI help gave it is not
// told as raised any more. When that was the raise the home page went down
// with, it is undone, and there is nothing left to warn of.
func (s *Store) Hand(id string, panel map[string]string) (stopped bool) {
	e, ok := s.Get(id)
	if !ok || !e.On && len(e.Changes) == 0 {
		return false
	}
	err := s.change(id, func(e *Site) error {
		if stopped = e.On; stopped {
			e.stop(StopHand, "", s.clock())
		}
		e.Panel = maps.Clone(panel)
		for i, c := range e.Changes {
			e.Changes[i].Undone = c.Undone || panel[c.Setting] != c.To
		}
		if e.Stopped != nil && e.Stopped.Why == StopDown && e.undone(e.Stopped.Setting) {
			e.Stopped = nil
		}
		return nil
	})
	return stopped && err == nil
}

// Drop forgets a website that was deleted.
func (s *Store) Drop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sites[id]
	if !ok {
		return nil
	}
	delete(s.sites, id)
	if err := s.write(); err != nil {
		s.sites[id] = e
		return err
	}
	return nil
}

// Pause lets everything the log has by the next look count as seen.
func (s *Store) Pause(id string) {
	if e, ok := s.Get(id); !ok || !e.On || e.Paused {
		return
	}
	_ = s.change(id, func(e *Site) error { e.Paused = e.On; return nil })
}

// Look takes a website's domain as it is now and the end of its log, and
// answers the lines in it that are new. They are not new a second time. What
// was seen is written with the next step or by Flush: a panel that stops
// before then has done nothing with them.
func (s *Store) Look(id string, turn uint64, domain string, lines []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sites[id]
	if !ok || !e.On || e.Turn != turn {
		return nil
	}
	after, seen := fresh(lines, e.Seen)
	if len(after) == 0 && !e.Paused && e.Domain == domain {
		return nil
	}
	if e.Paused {
		after = nil
	}
	e.Domain, e.Seen, e.Paused = domain, seen, false
	s.sites[id], s.dirty = e, true
	return after
}

// Result keeps what came of new lines that say PHP hit a limit.
func (s *Store) Result(id string, turn uint64, result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.sites[id]; ok && e.On && e.Turn == turn {
		e.Last = &Last{Result: result, At: s.clock()}
		s.sites[id], s.dirty = e, true
	}
}

// Flush writes what Look and Result left.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	return s.write()
}

// inDay reports whether t counts against the day that ends at at. One a little
// in the future counts too: a clock that was put back gives nobody more. One
// further off was written by a clock that was wrong, and is not waited for.
func inDay(t, at time.Time) bool {
	d := at.Sub(t)
	return !t.IsZero() && d < Day && d > -Day
}

func recent(times []time.Time, at time.Time) int {
	n := 0
	for _, t := range times {
		if inDay(t, at) {
			n++
		}
	}
	return n
}

// mayChange is nil when a website may be changed now, else the Bound that is
// reached.
func (s *Store) mayChange(e Site, at time.Time) error {
	if e.Pending != nil {
		return ErrBegun
	}
	if inDay(e.Tried, at) {
		return Bound(ResultWaiting)
	}
	changes := 0
	for _, other := range s.sites {
		if inDay(other.Tried, at) {
			changes++
		}
	}
	if changes >= ChangesPerServer {
		return Bound(ResultServer)
	}
	return nil
}

// Ask takes one of the day's requests, before it is sent. A Bound when there
// is none, or when nothing could be changed whatever the answer.
func (s *Store) Ask(id string, turn uint64) error {
	return s.change(id, func(e *Site) error {
		if !e.On || e.Turn != turn {
			return ErrEnded
		}
		at := s.clock()
		if err := s.mayChange(*e, at); err != nil {
			return err
		}
		asks := 0
		for _, other := range s.sites {
			asks += recent(other.Asked, at)
		}
		e.Asked = slices.DeleteFunc(e.Asked, func(t time.Time) bool { return !inDay(t, at) })
		if len(e.Asked) >= AsksPerSite || asks >= AsksPerServer {
			return Bound(ResultAsked)
		}
		e.Asked = append(e.Asked, at)
		return nil
	})
}

// Begin writes a change down before it is made, and takes the website's change
// of the day. Only Done and Failed end it: nothing begins it again.
func (s *Store) Begin(id string, turn uint64, c Change) error {
	return s.change(id, func(e *Site) error {
		if !e.On || e.Turn != turn {
			return ErrEnded
		}
		at := s.clock()
		if err := s.mayChange(*e, at); err != nil {
			return err
		}
		c.At, c.Turn, c.Undone, c.Told = at, e.Turn, false, false
		e.Pending, e.Tried = &c, at
		return e.check()
	})
}

// Done says that the change that was begun is made. It answers it, and false
// when there was none to end.
func (s *Store) Done(id string) (Change, bool) {
	var done Change
	err := s.change(id, func(e *Site) error {
		if e.Pending == nil {
			return ErrEnded
		}
		done = *e.Pending
		e.Panel, done.Set, e.Pending = done.Set, nil, nil
		e.Changes = append(e.Changes, done)
		e.Changes = e.Changes[max(len(e.Changes)-keptChanges, 0):]
		if e.On {
			e.Last = &Last{Result: ResultRaised, At: s.clock()}
		}
		return nil
	})
	return done, err == nil
}

// Told says that Activity has a line for each change that is made.
func (s *Store) Told(id string) error {
	return s.change(id, func(e *Site) error {
		for i := range e.Changes {
			e.Changes[i].Told = true
		}
		return nil
	})
}

// Failed says that the change that was begun is not made and will not be. The
// website's change of the day is used up all the same.
func (s *Store) Failed(id, result string) {
	_ = s.change(id, func(e *Site) error {
		if e.Pending == nil {
			return ErrEnded
		}
		e.Pending = nil
		if e.On {
			e.Last = &Last{Result: result, At: s.clock()}
		}
		return nil
	})
}

// Path is the file, for a message that has to name it.
func (s *Store) Path() string { return filepath.Join(s.dir, fileName) }

// validSet is a set of the website's page, by name.
func validSet(set map[string]string) bool {
	for name, value := range set {
		if !slices.Contains(settings, name) || amount(value) == "" {
			return false
		}
	}
	return true
}

func validChange(c Change) bool {
	return slices.Contains(Limits, c.Setting) && amount(c.From) != "" && amount(c.To) != "" && (c.Before == "" || amount(c.Before) != "") && (c.Memory == "" || amount(c.Memory) != "") && c.Revision != 0 && c.Turn != 0 && !c.At.IsZero()
}

// check is the shape every entry has, on its way in and out of the file.
func (e Site) check() error {
	bad := func(what string) error { return errors.New("aiauto: not a valid " + what) }
	text := func(v string) bool {
		return len(v) <= maxText && !strings.ContainsFunc(v, func(r rune) bool { return r < ' ' })
	}
	switch {
	case e.Turn == 0 || e.Since.IsZero() || !text(e.Domain) || !text(e.By) || !text(e.Service) || e.Service == "":
		return bad("agreement")
	case len(e.Seen) > maxSeen || slices.ContainsFunc(e.Seen, func(d string) bool { return !seenLine.MatchString(d) }):
		return bad("line")
	case len(e.Asked) > AsksPerSite || slices.ContainsFunc(e.Asked, time.Time.IsZero):
		return bad("request")
	case len(e.Changes) > keptChanges || slices.ContainsFunc(e.Changes, func(c Change) bool { return !validChange(c) }):
		return bad("change")
	case e.Pending != nil && (!validChange(*e.Pending) || !validSet(e.Pending.Set) || e.Pending.Set[e.Pending.Setting] != e.Pending.To):
		return bad("change")
	case !validSet(e.Panel):
		return bad("setting")
	case e.Stopped != nil && (e.On || !slices.Contains(stops, e.Stopped.Why) || e.Stopped.Setting != "" && !slices.Contains(Limits, e.Stopped.Setting) || e.Stopped.At.IsZero()):
		return bad("reason")
	case e.Last != nil && (!slices.Contains(results, e.Last.Result) || e.Last.At.IsZero()):
		return bad("result")
	}
	for name, value := range e.Ceilings {
		if !slices.Contains(Limits, name) || amount(value) == "" {
			return bad("ceiling")
		}
	}
	return nil
}

func (s *Store) read() (map[string]Site, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Site{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() || v.Version != 1 || v.Websites == nil {
		return nil, fmt.Errorf("%w: version %d", ErrUnreadable, v.Version)
	}
	for id, e := range v.Websites {
		if !accountID.MatchString(id) {
			return nil, fmt.Errorf("%w: %q is not a website", ErrUnreadable, id)
		}
		if err := e.check(); err != nil {
			return nil, fmt.Errorf("%w: the entry of %s: %v", ErrUnreadable, id, err)
		}
	}
	return v.Websites, nil
}

// write replaces the file atomically, as internal/gitauto does. It leaves out
// what no longer says anything: off, nothing to tell and nothing that counts.
func (s *Store) write() error {
	at := s.clock()
	for id, e := range s.sites {
		if !e.On && e.Stopped == nil && e.Pending == nil && len(e.Changes) == 0 && recent(e.Asked, at) == 0 && !inDay(e.Tried, at) {
			delete(s.sites, id)
		}
	}
	raw, err := json.Marshal(file{Version: 1, Websites: s.sites})
	if err != nil {
		return err
	}
	if len(raw) >= maxFileBytes {
		return errors.New("aiauto: the list is too long to keep")
	}
	raw = append(raw, '\n')
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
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
	s.dirty = false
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
