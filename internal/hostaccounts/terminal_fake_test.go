package hostaccounts

import (
	"context"
	"io"
	"sync"
)

// fakeTerminals makes a fakeShell for every start, or what start says.
type fakeTerminals struct {
	mu      sync.Mutex
	started []*fakeShell
	inputs  []TerminalInput
	fail    error
	// real, when set, starts a real program in place of a fakeShell.
	real func(TerminalInput) (shell, error)
	// gate, when set, holds a start open until it is closed; waiting gets one
	// value when a start waits.
	gate    chan struct{}
	waiting chan struct{}
	stopped int
}

func (f *fakeNative) StartTerminal(ctx context.Context, r record, in TerminalInput) (shell, error) {
	t := &f.terminals
	t.mu.Lock()
	gate, fail, real := t.gate, t.fail, t.real
	t.mu.Unlock()
	if gate != nil {
		t.waiting <- struct{}{}
		<-gate
	}
	if fail != nil {
		return nil, fail
	}
	if real != nil {
		return real(in)
	}
	sh := newFakeShell(r.Account.Username)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.started, t.inputs = append(t.started, sh), append(t.inputs, in)
	return sh, nil
}

func (f *fakeNative) StopTerminals(context.Context) error {
	f.terminals.mu.Lock()
	defer f.terminals.mu.Unlock()
	f.terminals.stopped++
	return nil
}

func (f *fakeTerminals) last() *fakeShell {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.started) == 0 {
		return nil
	}
	return f.started[len(f.started)-1]
}

// fakeShell shows what show is given, echoes what is typed when echo is set,
// and ends when exit or Stop says so.
type fakeShell struct {
	user string
	out  *io.PipeReader
	in   *io.PipeWriter

	mu     sync.Mutex
	typed  []byte
	sizes  [][2]int
	echo   bool
	status int
	stops  int
	rests  int
	failed error // what Rest and Stop answer
	full   error // what Write answers, and takes nothing
	once   sync.Once
	ended  chan struct{}
}

func newFakeShell(user string) *fakeShell {
	r, w := io.Pipe()
	return &fakeShell{user: user, out: r, in: w, ended: make(chan struct{})}
}

func (f *fakeShell) Read(b []byte) (int, error) { return f.out.Read(b) }
func (f *fakeShell) Write(b []byte) (int, error) {
	f.mu.Lock()
	full, echo := f.full, f.echo
	if full == nil {
		f.typed = append(f.typed, b...)
	}
	f.mu.Unlock()
	if full != nil {
		return 0, full
	}
	if echo {
		return f.in.Write(b)
	}
	return len(b), nil
}
func (f *fakeShell) Resize(columns, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sizes = append(f.sizes, [2]int{columns, rows})
	return nil
}
func (f *fakeShell) Ended() <-chan struct{} { return f.ended }
func (f *fakeShell) Status() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

// exit ends the program itself; what it showed can still be read.
func (f *fakeShell) exit(status int) {
	f.once.Do(func() {
		f.mu.Lock()
		f.status = status
		f.mu.Unlock()
		close(f.ended)
	})
}
func (f *fakeShell) Rest() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rests++
	f.in.Close()
	return f.failed
}
func (f *fakeShell) Stop() error {
	f.out.Close()
	f.exit(129)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	return f.failed
}
func (f *fakeShell) seen() (typed string, sizes [][2]int, stops int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.typed), append([][2]int(nil), f.sizes...), f.stops
}
