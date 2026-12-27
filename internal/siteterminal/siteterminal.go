// Package siteterminal holds the terminals that admins have open in the panel:
// who opened each, on which website, and when it must end. The shell itself is
// the root broker's (internal/hostaccounts, terminal.go); the browser's side
// is internal/api/website_terminal.go.
//
// A terminal belongs to the session that opened it and lives as long as the
// one stream that shows it. It ends with that session, after Idle without a
// key pressed, when an admin turns terminals off, and when the page goes away.
// What is typed and shown passes through and is kept nowhere: no error, log or
// record of this package holds any of it.
package siteterminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"regexp"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
	"sifruno/internal/securestate"
	"sifruno/internal/termwire"
)

const (
	// Idle is how long a terminal stays open without a key pressed, and
	// Warning how long before its end the page is told.
	Idle    = 15 * time.Minute
	Warning = time.Minute
	// PerSignIn is how many terminals one sign-in may have open. A browser
	// has six connections to a server that speaks HTTP/1.1, as the panel does,
	// and the stream of a terminal takes one of them for good: with six open
	// the panel could not load a page, or even type into one of them.
	PerSignIn = 4
	// MaxTyped is the most that one Input types.
	MaxTyped = 16 << 10

	// attach is how long the page has to ask for the stream.
	attach = 10 * time.Second
	// alive is how often a quiet stream says that it is there.
	alive = 20 * time.Second
	// tick is how often a terminal is looked at: whether its session is still
	// signed in, and whether its time is up.
	tick = time.Second
)

// Why a terminal ended, beside the broker's own reasons (hostaccounts).
const (
	// SwitchedOff: an admin turned terminals off in Settings.
	SwitchedOff = "switched_off"
	// SignedOut: the session that opened it ended, or began to view the panel
	// as a customer.
	SignedOut = "signed_out"
	// IdleTooLong: no key was pressed for Idle.
	IdleTooLong = "idle"
	// Closed: its page asked for the end. Left: the page went away.
	Closed = "closed"
	Left   = "left"
	// Lost: the connection to the root broker broke.
	Lost = "lost"
)

// Reasons are all the words a terminal can end with, for the record of changes.
var Reasons = []string{
	hostaccounts.TerminalExited, hostaccounts.TerminalNotStarted, hostaccounts.TerminalSuspended, hostaccounts.TerminalDeleted, hostaccounts.TerminalTime, hostaccounts.TerminalStopping,
	SwitchedOff, SignedOut, IdleTooLong, Closed, Left, Lost,
}

var (
	// ErrOff: terminals are turned off.
	ErrOff = errors.New("siteterminal: terminals are turned off")
	// ErrMany: this sign-in has PerSignIn open.
	ErrMany = errors.New("siteterminal: this sign-in has too many terminals open")
	// ErrStopping: the panel stops.
	ErrStopping = errors.New("siteterminal: the panel is stopping")
	// ErrNone: no such terminal is open, or it is another session's.
	ErrNone = errors.New("siteterminal: no such terminal")
	// ErrShown: its stream is already read.
	ErrShown = errors.New("siteterminal: the terminal is shown elsewhere")
	// ErrOrder: an Input is not the one after the last.
	ErrOrder = errors.New("siteterminal: input out of order")
	// ErrInput: an Input that no page sends.
	ErrInput = errors.New("siteterminal: input not understood")
)

// Opened says who opened a terminal where.
type Opened struct {
	AccountID string
	Domain    string
	By        operator.Principal
}

// Config is what a hub works with.
type Config struct {
	// Dir is the hub's folder in the panel's state.
	Dir string
	// Terminals opens a shell.
	Terminals hostaccounts.TerminalService
	// Live reports whether an admin's session may still act
	// (operator.Manager.AdminSessionLives).
	Live func(session string) bool
	// Ended is told once how each terminal that had opened ended.
	Ended func(o Opened, reason string)
}

// Hub is the open terminals and the switch.
type Hub struct {
	dir       string
	terminals hostaccounts.TerminalService
	live      func(string) bool
	ended     func(Opened, string)

	mu       sync.Mutex
	open     map[string]*terminal
	stopping bool

	// For tests.
	now                 func() time.Time
	tick, attach, alive time.Duration
	idle, warning       time.Duration
}

// Open makes or opens the hub's private folder (0700). Terminals are off until
// an admin turns them on.
func Open(c Config) (*Hub, error) {
	dir, err := securestate.Dir(c.Dir)
	if err != nil {
		return nil, err
	}
	if c.Terminals == nil || c.Live == nil {
		return nil, errors.New("siteterminal: not set up")
	}
	if c.Ended == nil {
		c.Ended = func(Opened, string) {}
	}
	return &Hub{dir: dir, terminals: c.Terminals, live: c.Live, ended: c.Ended, open: map[string]*terminal{},
		now: time.Now, tick: tick, attach: attach, alive: alive, idle: Idle, warning: Warning}, nil
}

// Setting is the switch as saved, and how many terminals are open now.
func (h *Hub) Setting() (Setting, int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, err := h.read()
	return s, len(h.open), err
}

// Save turns terminals on or off when expected is the saved revision. Off ends
// every open terminal, one that is just being opened too: it has its place in
// the list before the switch is asked.
func (h *Hub) Save(on bool, expected uint64) (Setting, error) {
	h.mu.Lock()
	saved, err := h.read()
	if err == nil && saved.Revision != expected {
		err = ErrStale
	}
	if err == nil {
		next := Setting{On: on, Revision: saved.Revision + 1}
		if err = h.write(next); err == nil {
			saved = next
		}
	}
	h.mu.Unlock()
	if err == nil && !on {
		h.endAll(SwitchedOff)
	}
	return saved, err
}

// Stop ends every terminal and opens no more: the panel stops.
func (h *Hub) Stop() {
	h.mu.Lock()
	h.stopping = true
	h.mu.Unlock()
	h.endAll(hostaccounts.TerminalStopping)
}

func (h *Hub) endAll(reason string) {
	h.mu.Lock()
	all := make([]*terminal, 0, len(h.open))
	for _, t := range h.open {
		all = append(all, t)
	}
	h.mu.Unlock()
	for _, t := range all {
		t.end(termwire.End{Reason: reason, Status: termwire.NoStatus})
	}
}

// EndedEarly is a terminal that had to end while it was being opened.
type EndedEarly struct{ Reason string }

func (e *EndedEarly) Error() string {
	return "siteterminal: ended while it was being opened: " + e.Reason
}

// Open starts a shell on o's website and gives its ID, which is good for the
// session that asked and no other. Refusals of the broker come back as they
// are (hostaccounts).
func (h *Hub) Open(ctx context.Context, o Opened, size hostaccounts.TerminalInput) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	t := &terminal{hub: h, id: hex.EncodeToString(raw[:]), opened: o, shown: make(chan []byte), over: make(chan struct{}), wake: make(chan struct{}, 1)}
	h.mu.Lock()
	mine := 0
	for _, other := range h.open {
		if other.opened.By.Session == o.By.Session {
			mine++
		}
	}
	saved, err := h.read()
	switch {
	case o.By.Session == "":
		err = ErrNone
	case h.stopping:
		err = ErrStopping
	case err != nil:
	case !saved.On:
		err = ErrOff
	case mine >= PerSignIn:
		err = ErrMany
	}
	if err == nil {
		h.open[t.id] = t
	}
	h.mu.Unlock()
	if err != nil {
		return "", err
	}
	shell, err := h.terminals.OpenTerminal(ctx, o.AccountID, size, o.By.Actor)
	if err != nil {
		h.drop(t.id)
		return "", err
	}
	if reason := t.start(shell); reason != "" {
		h.drop(t.id)
		return "", &EndedEarly{reason}
	}
	return t.id, nil
}

func (h *Hub) drop(id string) {
	h.mu.Lock()
	delete(h.open, id)
	h.mu.Unlock()
}

// Ref names a terminal and the session that asks for it. One that is another
// session's, or on another website, is one that does not exist.
type Ref struct{ ID, AccountID, Session string }

func (h *Hub) find(ref Ref) (*terminal, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.open[ref.ID]
	if t == nil || ref.Session == "" || t.opened.By.Session != ref.Session || t.opened.AccountID != ref.AccountID {
		return nil, ErrNone
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.started || t.done {
		return nil, ErrNone
	}
	return t, nil
}

// Stream gives send the terminal's frames (internal/termwire: Shown, Dropped,
// Quiet, Alive, and Ended as the last) until it ends, and ends the terminal
// when send fails or ctx is done. An error means that send was not called. What
// send gets is good until it returns; while it does not, nothing more is read
// from the shell.
func (h *Hub) Stream(ctx context.Context, ref Ref, send func([]byte) error) error {
	t, err := h.find(ref)
	if err != nil {
		return err
	}
	t.mu.Lock()
	taken := t.attached
	t.attached = true
	t.mu.Unlock()
	if taken {
		return ErrShown
	}
	t.stream(ctx, send)
	return nil
}

// Input is what a page types, and its size when that changed. Pages number
// them from 1; the one after the last is taken, the last again is a repeat
// whose answer was lost, and typed once.
type Input struct {
	Sequence uint64
	Data     []byte
	// Pressed says that a person typed or pasted something of Data; the rest
	// is what the page answers a program by itself.
	Pressed bool
	// Resume says that the page saw a Dropped frame and sends nothing more
	// from before it. Data comes after that.
	Resume bool
	// Columns and Rows are the new size, or 0.
	Columns, Rows int
}

// Type types in a terminal.
func (h *Hub) Type(ref Ref, in Input) error {
	t, err := h.find(ref)
	if err != nil {
		return err
	}
	if in.Sequence == 0 || len(in.Data) > MaxTyped || ((in.Columns != 0 || in.Rows != 0) && !termwire.ValidSize(in.Columns, in.Rows)) {
		return ErrInput
	}
	return t.typed(in)
}

// Close ends a terminal because its page asked.
func (h *Hub) Close(ref Ref) error {
	t, err := h.find(ref)
	if err != nil {
		return err
	}
	t.end(termwire.End{Reason: Closed, Status: termwire.NoStatus})
	return nil
}

type terminal struct {
	hub    *Hub
	id     string
	opened Opened
	shell  hostaccounts.Terminal // set once, by start
	// shown hands a frame from pump to stream. It holds none, so what the
	// shell prints waits in the shell.
	shown chan []byte
	// over is closed at the end; wake says that quiet changed.
	over chan struct{}
	wake chan struct{}

	mu       sync.Mutex
	started  bool
	attached bool
	done     bool
	why      termwire.End
	begun    time.Time
	pressed  time.Time
	quiet    int // the seconds left that the page was told of; 0: none

	typing   sync.Mutex // one Input at a time, in order
	sequence uint64
}

// start takes the shell. It gives a reason when the terminal had to end
// meanwhile; the shell is closed then.
func (t *terminal) start(shell hostaccounts.Terminal) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		shell.Close()
		return t.why.Reason
	}
	t.shell, t.started = shell, true
	t.begun = t.hub.now()
	t.pressed = t.begun
	go t.pump()
	go t.watch()
	return ""
}

// end ends the terminal once: the first reason is the one that counts.
func (t *terminal) end(why termwire.End) {
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done, t.why = true, why
	started, shell := t.started, t.shell
	close(t.over)
	t.mu.Unlock()
	if !started {
		return
	}
	shell.Close()
	t.hub.drop(t.id)
	t.hub.ended(t.opened, why.Reason)
}

// pump reads the shell. It has two frames: the reader is done with the one
// before when it asks for the next.
func (t *terminal) pump() {
	var frames [2][]byte
	for i := 0; ; i ^= 1 {
		content, end, err := t.shell.Next()
		kind := byte(termwire.Shown)
		if errors.Is(err, hostaccounts.ErrTerminalDropped) {
			kind, content, err = termwire.Dropped, nil, nil
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				end = termwire.End{Reason: Lost, Status: termwire.NoStatus}
			}
			t.end(end)
			return
		}
		if frames[i], err = termwire.Append(frames[i][:0], kind, content); err != nil {
			t.end(termwire.End{Reason: Lost, Status: termwire.NoStatus})
			return
		}
		select {
		case t.shown <- frames[i]:
		case <-t.over:
			return
		}
	}
}

// watch ends a terminal whose time is up.
func (t *terminal) watch() {
	ticker := time.NewTicker(t.hub.tick)
	defer ticker.Stop()
	for {
		select {
		case <-t.over:
			return
		case <-ticker.C:
		}
		if !t.hub.live(t.opened.By.Session) {
			t.end(termwire.End{Reason: SignedOut, Status: termwire.NoStatus})
			return
		}
		now := t.hub.now()
		t.mu.Lock()
		left := t.hub.idle - now.Sub(t.pressed)
		late := !t.attached && now.Sub(t.begun) >= t.hub.attach
		warned := false
		if left > 0 && left <= t.hub.warning && t.quiet == 0 {
			t.quiet, warned = max(1, int(left/time.Second)), true
		}
		t.mu.Unlock()
		switch {
		case late:
			t.end(termwire.End{Reason: Left, Status: termwire.NoStatus})
		case left <= 0:
			t.end(termwire.End{Reason: IdleTooLong, Status: termwire.NoStatus})
		case warned:
			t.wakeStream()
		}
	}
}

func (t *terminal) wakeStream() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *terminal) stream(ctx context.Context, send func([]byte) error) {
	// The first frame tells the page at once that the stream is there.
	quiet, frame := 0, []byte{termwire.Alive, 0, 0}
	ticker := time.NewTicker(t.hub.alive)
	defer ticker.Stop()
	for {
		if frame != nil && send(frame) != nil {
			break
		}
		frame = nil
		select {
		case <-ctx.Done():
			t.end(termwire.End{Reason: Left, Status: termwire.NoStatus})
			return
		case <-t.over:
			t.mu.Lock()
			why := t.why
			t.mu.Unlock()
			if frame, err := termwire.Append(nil, termwire.Ended, termwire.EncodeEnd(why)); err == nil {
				_ = send(frame)
			}
			return
		case frame = <-t.shown:
		case <-ticker.C:
			frame = []byte{termwire.Alive, 0, 0}
		case <-t.wake:
			t.mu.Lock()
			now := t.quiet
			t.mu.Unlock()
			if now != quiet {
				quiet = now
				frame, _ = termwire.Append(nil, termwire.Quiet, []byte{byte(now >> 8), byte(now)})
			}
		}
	}
	t.end(termwire.End{Reason: Left, Status: termwire.NoStatus})
}

// answers are what a terminal says by itself when a program asks it something:
// its kind, the cursor's place, its state, its colours, whether it has the
// focus. They are typed like keys, and a program could ask for ever, so they do
// not count as a key pressed. The page says so itself (Input.Pressed), and
// knows better, for it cuts long input anywhere; this is the second check.
var answers = regexp.MustCompile(`^(?:\x1b\[[?>=]?[0-9;]*(?:[cRnt]|\$y)|\x1b\[[IO]|\x1b[\]P][^\x07\x1b]*(?:\x07|\x1b\\))+$`)

func (t *terminal) typed(in Input) error {
	t.typing.Lock()
	defer t.typing.Unlock()
	select {
	case <-t.over:
		return ErrNone
	default:
	}
	switch in.Sequence {
	case t.sequence:
		return nil
	case t.sequence + 1:
	default:
		return ErrOrder
	}
	t.sequence = in.Sequence
	if in.Pressed && len(in.Data) > 0 && !answers.Match(in.Data) {
		t.mu.Lock()
		t.pressed = t.hub.now()
		warned := t.quiet != 0
		t.quiet = 0
		t.mu.Unlock()
		if warned {
			t.wakeStream()
		}
	}
	var err error
	if in.Columns != 0 {
		err = t.shell.Resize(in.Columns, in.Rows)
	}
	if err == nil && in.Resume {
		err = t.shell.Resume()
	}
	if err == nil && len(in.Data) > 0 {
		err = t.shell.Type(in.Data)
	}
	if err != nil {
		// The broker's end of it says why, when it still can: pump has it.
		select {
		case <-t.over:
		case <-time.After(time.Second):
			t.end(termwire.End{Reason: Lost, Status: termwire.NoStatus})
		}
		return ErrNone
	}
	return nil
}
