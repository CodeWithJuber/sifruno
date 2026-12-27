package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"sifruno/internal/termwire"
)

const (
	// terminalEndTimeout is how long a suspend, a delete or the broker's end
	// waits for a terminal to be gone. They go on without it then: a suspend
	// and a delete end the user's processes themselves.
	terminalEndTimeout = 10 * time.Second
	// terminalSend is how long the panel may take for one frame before the
	// terminal is taken for left. The panel gives a browser less.
	terminalSend = 3 * time.Minute
	// terminalOutput is how long the last of what was shown may take in all
	// once the shell has ended. Another program of the website may have the
	// terminal open for ever, and could go on printing.
	terminalOutput = 3 * time.Second
	// terminalLast is how long the last frame may take.
	terminalLast = 2 * time.Second
)

// terminals are the open terminals of this server. They have a lock of their
// own, which is never held while anything runs or is waited for; the store's
// lock is held to open one's place, and never while it is open.
type terminals struct {
	mu       sync.Mutex
	live     map[*liveTerminal]struct{}
	stopping bool
}

// liveTerminal is one, from its place in the list until nothing of it runs.
type liveTerminal struct {
	account string
	ctx     context.Context // ends with the reason, a terminalStop
	cancel  context.CancelCauseFunc
	life    *time.Timer // TerminalLife
	shell   shell
	ended   chan struct{} // closed when nothing of it runs any more
}

// terminalStop is a reason as the cause that ends a terminal.
type terminalStop string

func (r terminalStop) Error() string { return "the terminal ends: " + string(r) }

// begin takes a place for one more terminal of the account.
func (t *terminals) begin(id string) (*liveTerminal, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping {
		return nil, ErrUnavailable
	}
	mine := 0
	for l := range t.live {
		if l.account == id {
			mine++
		}
	}
	if mine >= TerminalsPerAccount || len(t.live) >= TerminalsPerServer {
		return nil, ErrTerminalLimit
	}
	l := &liveTerminal{account: id, ended: make(chan struct{})}
	l.ctx, l.cancel = context.WithCancelCause(context.Background())
	l.life = time.AfterFunc(TerminalLife, func() { l.cancel(terminalStop(TerminalTime)) })
	if t.live == nil {
		t.live = map[*liveTerminal]struct{}{}
	}
	t.live[l] = struct{}{}
	return l, nil
}

// finish gives the place back.
func (t *terminals) finish(l *liveTerminal) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.live, l)
	l.life.Stop()
	l.cancel(terminalStop(terminalLeft))
	close(l.ended)
}

// end ends the account's terminals, with id "" every one, and waits until
// they are gone or terminalEndTimeout is over. It says whether they are.
func (t *terminals) end(id, reason string) bool {
	t.mu.Lock()
	var all []*liveTerminal
	for l := range t.live {
		if id == "" || l.account == id {
			all = append(all, l)
		}
	}
	t.mu.Unlock()
	return waitTerminals(all, reason)
}

// stop is end for the broker's own end: no terminal begins after it.
func (t *terminals) stop() bool {
	t.mu.Lock()
	t.stopping = true
	t.mu.Unlock()
	return t.end("", TerminalStopping)
}

func waitTerminals(all []*liveTerminal, reason string) bool {
	for _, l := range all {
		l.cancel(terminalStop(reason))
	}
	late := time.After(terminalEndTimeout)
	for _, l := range all {
		select {
		case <-l.ended:
		case <-late:
			logTerminal(l.account, "wait for its end", errors.New("something of it may still run"))
			return false
		}
	}
	return true
}

// openTerminal checks the account under the broker lock, takes a place and
// starts the shell outside the lock. A suspend or a delete that comes in
// between ends l.ctx, and with it a shell that has just started: the place is
// taken before the lock is given back, so neither can miss it.
//
// Only a live website of an active account gets one, with no unfinished
// operation and no WordPress install or restore writing into its home.
func (s *store) openTerminal(ctx context.Context, id string, in TerminalInput, actor string) (*liveTerminal, error) {
	if ctx == nil || !validTerminal(id, in, actor) {
		return nil, ErrInvalid
	}
	if snapshotReentry(ctx, s) {
		return nil, ErrConflict
	}
	var l *liveTerminal
	r, err := s.homeReady(ctx, id, true, func(r record) (err error) {
		if !r.Web.enabled() {
			return ErrConflict
		}
		l, err = s.terminals.begin(id)
		return err
	})
	if err != nil {
		return nil, err
	}
	if l.shell, err = s.native.StartTerminal(l.ctx, r, in); err != nil {
		s.terminals.finish(l)
		return nil, err
	}
	return l, nil
}

// dropTerminal ends one that no connection was made for.
func (s *store) dropTerminal(l *liveTerminal) {
	if err := l.shell.Stop(); err != nil {
		logTerminal(l.account, "end the shell", err)
	}
	s.terminals.finish(l)
}

// serveTerminal joins the shell with the panel's connection until one of them
// ends, or l.ctx does. When it returns, nothing of the terminal runs and its
// place is free. in is what the panel sends, conn the connection itself; it
// is closed at the end.
//
// Nothing is held here but one frame each way: what the panel does not take
// stays in the terminal, and the shell waits to print more.
func (s *store) serveTerminal(l *liveTerminal, conn net.Conn, in io.Reader) {
	defer s.terminals.finish(l)
	defer conn.Close()
	out := &terminalSender{conn: conn}
	var typed bool
	reading, showing := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(reading)
		typed = out.read(l.shell, in)
		// The panel went away, or sent what is not a frame.
		l.cancel(terminalStop(terminalLeft))
	}()
	go func() {
		defer close(showing)
		if out.show(l.shell) != nil {
			l.cancel(terminalStop(terminalLeft))
		}
	}()

	end := termwire.End{Status: termwire.NoStatus}
	select {
	case <-l.shell.Ended():
		// What the shell started ends with it, and the last of what was
		// printed goes out.
		end = termwire.End{Reason: TerminalExited, Status: l.shell.Status()}
		late := time.After(terminalOutput)
		out.last(terminalOutput)
		if l.shell.Rest() == nil {
			select {
			case <-showing:
			case <-late:
			case <-l.ctx.Done():
			}
		}
	case <-l.ctx.Done():
		// A frame on its way gets a moment now, then it is given up.
		out.last(terminalLast)
	}
	var stop terminalStop
	if errors.As(context.Cause(l.ctx), &stop) && (end.Reason == "" || stop != terminalLeft) {
		end = termwire.End{Reason: string(stop), Status: termwire.NoStatus}
	}
	if err := l.shell.Stop(); err != nil {
		logTerminal(l.account, "end the shell", err)
	}
	<-showing
	conn.SetReadDeadline(time.Now())
	<-reading
	if end.Reason == TerminalExited && end.Status >= 125 && end.Status <= 127 && !typed {
		// Nobody typed, so it is a program before bash that says so
		// (terminalRunArgs): the folder is gone, or bash did not start.
		end.Reason = TerminalNotStarted
	}
	if end.Reason != terminalLeft {
		out.end(end)
	}
}

// terminalSender writes the frames to the panel.
type terminalSender struct {
	conn net.Conn

	mu     sync.Mutex
	ending bool
	// cut says that a frame did not go out whole, so nothing may follow it.
	cut bool
}

// send writes one frame. It fails when the panel does not take it in time.
func (t *terminalSender) send(kind byte, content []byte) error {
	frame, err := termwire.Append(make([]byte, 0, len(content)+8), kind, content)
	if err != nil {
		return err
	}
	t.mu.Lock()
	if !t.ending {
		t.conn.SetWriteDeadline(time.Now().Add(terminalSend))
	}
	t.mu.Unlock()
	if _, err = t.conn.Write(frame); err != nil {
		t.mu.Lock()
		t.cut = true
		t.mu.Unlock()
	}
	return err
}

// last gives the frames from here on this long in all.
func (t *terminalSender) last(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ending = true
	t.conn.SetWriteDeadline(time.Now().Add(d))
}

// end sends why the terminal ended, when the panel can still tell.
func (t *terminalSender) end(e termwire.End) {
	t.last(terminalLast)
	t.mu.Lock()
	cut := t.cut
	t.mu.Unlock()
	if !cut {
		_ = t.send(termwire.Ended, termwire.EncodeEnd(e))
	}
}

// show sends what the shell shows until there is no more of it (nil) or the
// panel does not take it.
func (t *terminalSender) show(sh shell) error {
	buf := make([]byte, termwire.Max)
	for {
		n, err := sh.Read(buf)
		if n > 0 {
			if bad := t.send(termwire.Shown, buf[:n]); bad != nil {
				return bad
			}
		}
		if err != nil {
			return nil
		}
	}
}

// read types what the panel sends until it ends or sends something else. It
// says whether anything was typed.
//
// Once a program did not take what was typed, nothing more is typed until the
// panel says that it knows. Before that comes the rest of the same paste, and
// it would go on in the middle of a line and run.
func (t *terminalSender) read(sh shell, in io.Reader) (typed bool) {
	frames, dropping := termwire.NewReader(in, termwire.Typed, termwire.Size, termwire.Resume), false
	for {
		kind, content, err := frames.Next()
		if err != nil {
			return typed
		}
		switch kind {
		case termwire.Typed:
			typed = true
			if dropping {
				continue
			}
			_, err := sh.Write(content)
			dropping = err != nil
			// A program that has ended says so itself.
			if dropping && !errors.Is(err, os.ErrClosed) && t.send(termwire.Dropped, nil) != nil {
				return typed
			}
		case termwire.Resume:
			dropping = false
		case termwire.Size:
			columns, rows, ok := termwire.DecodeSize(content)
			if !ok {
				return typed
			}
			_ = sh.Resize(columns, rows)
		}
	}
}

// logTerminal says in the log what went wrong with a terminal. Nothing that
// was typed or shown is in any error that comes here.
func logTerminal(account, step string, cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: terminal: account=%s step=%q error=%q\n", account, step, cause.Error())
}
