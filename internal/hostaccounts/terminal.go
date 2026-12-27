package hostaccounts

import (
	"context"
	"errors"
	"io"
	"time"

	"sifruno/internal/termwire"
)

// A terminal: bash as a live website's own user, in its public_html, on a
// pseudo-terminal of its own. What the caller chooses is the account and the
// size; the program, its environment and the user are fixed (terminal_linux.go).
// The registry and the life of one are in store_terminal.go, the route in
// terminal_http.go.

const (
	// TerminalsPerAccount and TerminalsPerServer are how many may be open at
	// a time.
	TerminalsPerAccount = 2
	TerminalsPerServer  = 6
	// TerminalLife is the longest a terminal stays open.
	TerminalLife = 8 * time.Hour
)

// ErrTerminalLimit: as many terminals are open as may be.
var ErrTerminalLimit = errors.New("too many terminals are open")

// ErrTerminalDropped is no end of a terminal: see Terminal.Next.
var ErrTerminalDropped = errors.New("the program in the terminal did not take what was typed")

// Why a terminal ended, as the broker says it.
const (
	// TerminalExited: the shell ended, by itself or by a signal; the status
	// is with it.
	TerminalExited = "exited"
	// TerminalNotStarted: the shell did not start, such as in a website whose
	// public_html is missing.
	TerminalNotStarted = "not_started"
	// TerminalSuspended, TerminalDeleted: the website's state changed.
	TerminalSuspended = "suspended"
	TerminalDeleted   = "deleted"
	// TerminalTime: it was open for TerminalLife.
	TerminalTime = "time"
	// TerminalStopping: the broker stops or restarts.
	TerminalStopping = "stopping"
	// terminalLeft: the panel ended the connection, so nobody is told.
	terminalLeft = "left"
)

// TerminalInput is a new terminal's size.
type TerminalInput struct {
	Columns int `json:"columns"`
	Rows    int `json:"rows"`
}

// TerminalService opens terminals. The panel's client has it beside Service.
type TerminalService interface {
	// OpenTerminal starts a shell as the account's user. ErrConflict: the
	// account is not one with a live website, or an operation holds it.
	OpenTerminal(ctx context.Context, id string, in TerminalInput, actor string) (Terminal, error)
}

// Terminal is an open terminal as the panel holds it. Close ends it, and so
// does the end of the panel.
type Terminal interface {
	// Next waits for what the terminal shows next, termwire.Max bytes at
	// most, good until the next call. Nothing is read from the shell while
	// nobody asks. After the last of it comes the reason, once, and with it
	// io.EOF.
	//
	// ErrTerminalDropped says that a program did not take what was typed: the
	// rest of it, and what the program had not read, was thrown away. The
	// terminal goes on, and so does Next, but what Type sends is thrown away
	// too until Resume is called: half a paste must not go on in the middle of
	// a line. Any other error is a lost connection.
	Next() ([]byte, termwire.End, error)
	// Type sends what a person typed. Resize tells the shell the new size.
	// Each may be called while another goroutine waits in Next, one at a time.
	Type(p []byte) error
	Resume() error
	Resize(columns, rows int) error
	Close() error
}

// shell is a program that runs on a terminal, as the broker holds it.
type shell interface {
	// Read reads what it shows. After the program and everything it started
	// has ended, an error follows the last of it.
	io.Reader
	// Write types. It gives up on a program that takes nothing for
	// terminalTyping (os.ErrDeadlineExceeded) and then throws away what the
	// program has not read as well, so that the next key reaches it. Once the
	// program has ended nothing is typed (os.ErrClosed).
	io.Writer
	Resize(columns, rows int) error
	// Ended is closed when the program itself has ended; Status is then its
	// exit status, 128 and the signal's number for one a signal ended.
	Ended() <-chan struct{}
	Status() int
	// Rest ends what the program started and left running. Stop hangs up and
	// ends the program too. Both return when nothing of it runs any more, or
	// with an error when that is not sure.
	Rest() error
	Stop() error
}

func validTerminal(id string, in TerminalInput, actor string) bool {
	return idPattern.MatchString(id) && termwire.ValidSize(in.Columns, in.Rows) && validText(actor, 120)
}
