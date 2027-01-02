package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// The broker says why an account needs recovery, in one line on its
// standard error, which journald keeps for the broker's unit: every
// operation that journals recovery_required, and every ErrRecovery the
// broker answers, logs the operation, the account's ID and username, the
// step and the class of the error. A line names no path in a tenant's home,
// no file content, key or password: a step is a fixed word, an account ID
// and a username are validated, and an error class is a fixed word, a fixed
// program's exit status or an errno's name.
var (
	recoveryLogMu sync.Mutex
	recoveryLog   io.Writer = os.Stderr
)

// errHoldsEveryChange is the cause logged for a change refused because an
// account's operation is unfinished.
var errHoldsEveryChange = errors.New("an unfinished operation holds up every change")

// HomesError is an ErrRecovery with a cause an admin can put right alone:
// Path is in the homes folder and is no account's home, so the broker does
// not know what the folder holds any more and refuses every operation. An
// admin's own Linux user, made with a home in /home, is enough. Only root can
// put something in that folder, so Path is never a tenant's; the panel shows
// it to admins only.
type HomesError struct{ Path string }

func (e *HomesError) Error() string { return ErrRecovery.Error() }
func (e *HomesError) Unwrap() error { return ErrRecovery }

// maxHomesPath is the longest Path the broker sends and the panel takes.
const maxHomesPath = 1024

// homesError is the HomesError for path, without its Path when that is not
// plain text one can show.
func homesError(path string) error {
	if len(path) > maxHomesPath || !utf8.ValidString(path) || strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) {
		path = ""
	}
	return &HomesError{Path: path}
}

// logRecovery writes the line for operation on r's account; r may be empty
// when the broker's state as a whole is what failed. A step the cause names
// (atStep) follows the caller's.
func logRecovery(operation string, r record, step string, cause error) {
	var inner *stepError
	if errors.As(cause, &inner) {
		if step == "" {
			step = inner.step
		} else {
			step += " / " + inner.step
		}
	}
	account, user := r.Account.ID, r.Account.Username
	if account == "" {
		account = "-"
	}
	if user == "" {
		user = "-"
	}
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: recovery: operation=%s account=%s user=%s step=%q error=%q\n", operation, account, user, step, errorClass(cause))
}

// logConflictOver says that the conflict of r's account ended, so whoever
// reads the recovery line before it knows that it is over.
func logConflictOver(r record) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: recovered: operation=conflict account=%s user=%s: what only root changes is as the broker recorded it again\n", r.Account.ID, r.Account.Username)
}

// logCleanup says that a step after a finished operation failed: the
// operation's answer stands, and what the step should have removed is left
// for the operator. Like a recovery line it names the account's ID, a fixed
// step (which may name a root-owned path built from the ID) and the class of
// the error, nothing a tenant wrote.
func logCleanup(account, step string, cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: cleanup: account=%s step=%q error=%q\n", account, step, errorClass(cause))
}

// logFailure says why a step failed when the answer tells the admin to look
// here: the operation, the account's ID, a fixed step and the class of the
// error, as in a recovery line.
func logFailure(operation, account, step string, cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: %s: account=%s step=%q error=%q\n", operation, account, step, errorClass(cause))
}

// logBusy says that a request ended before it began, for lack of time.
func logBusy(cause error) {
	recoveryLogMu.Lock()
	defer recoveryLogMu.Unlock()
	fmt.Fprintf(recoveryLog, "sifruno broker: busy: a request's time ran out before every account was checked; nothing was changed: error=%q\n", errorClass(cause))
}

// recovery logs why an operation answers ErrRecovery, and answers it.
func recovery(operation string, r record, step string, cause error) error {
	logRecovery(operation, r, step, cause)
	return ErrRecovery
}

// recoveryRequired journals that r's pending operation p needs recovery,
// and logs why. A journal row that cannot be written is logged by
// appendEvent; the caller answers ErrRecovery either way.
func (s *store) recoveryRequired(r record, p pending, step string, cause error) {
	logRecovery(p.Action, r, step, cause)
	_, _ = s.resultEvent(r, p, "recovery_required")
}

// refreshed is refresh for an operation that begins with it. What refresh
// refused is ErrRecovery, logged where it refused. A refresh that ran out of
// time found nothing wrong: most often the request waited for the accounts
// while a longer operation held them. That is ErrBusy, since ErrRecovery would
// send an admin to look for a fault there is not. A check's program that
// failed in another way is logged here and stays ErrRecovery.
func (s *store) refreshed(ctx context.Context) error {
	e := s.refresh(ctx, false)
	if e == nil {
		return nil
	}
	if !errors.Is(e, ErrRecovery) {
		// Nobody waits for the answer of a cancelled request.
		if errors.Is(ctx.Err(), context.Canceled) {
			return ErrBusy
		}
		var command *commandError
		if ctx.Err() != nil || errors.As(e, &command) && command.stopped {
			logBusy(e)
			return ErrBusy
		}
		logRecovery("check", record{}, "check every account", e)
	}
	if homes := (*HomesError)(nil); errors.As(e, &homes) {
		return homes
	}
	return ErrRecovery
}

// errorClass is the fixed description of err the recovery log gives. It
// never prints an error's own text, which may name a tenant's path. The one
// path it does print is what stands in the homes folder itself (HomesError).
func errorClass(err error) string {
	var command *commandError
	var refused *AbandonRefusedError
	var deleteRefusal *DeleteRefusedError
	var errno syscall.Errno
	var homes *HomesError
	switch {
	case err == nil:
		return "none"
	case errors.As(err, &homes) && homes.Path != "":
		return homes.Path + " is no account's home"
	case errors.As(err, &command):
		return command.class()
	case errors.As(err, &refused) && abandonReasonPattern.MatchString(refused.Reason):
		return "refused: " + refused.Reason
	case errors.As(err, &deleteRefusal) && abandonReasonPattern.MatchString(deleteRefusal.Reason):
		return "refused: " + deleteRefusal.Reason
	case errors.Is(err, errHoldsEveryChange):
		return errHoldsEveryChange.Error()
	case errors.Is(err, errAccountBusy):
		return "the account's processes kept running"
	case errors.Is(err, errNothingRemoved):
		return "stopped before anything was removed"
	case errors.Is(err, ErrWebRejected):
		return "the web server's config test failed"
	case errors.Is(err, errLimitsRejected):
		return "the limits could not be applied"
	case errors.Is(err, errFanotifyEvent):
		return errFanotifyEvent.Error()
	case errors.Is(err, ErrRecovery):
		return "differs from what the broker recorded"
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrInvalid):
		return "invalid"
	case errors.Is(err, ErrNotFound):
		return "not found"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	case errors.As(err, &errno):
		return errno.Error()
	default:
		return "unexpected error"
	}
}

// stepError names the step of a native operation that failed, for the
// recovery log. errors.Is and errors.As see the error it wraps.
type stepError struct {
	step string
	err  error
}

func (e *stepError) Error() string { return e.step + ": " + e.err.Error() }
func (e *stepError) Unwrap() error { return e.err }

// atStep names err's step, unless a step inside it already does; nil stays
// nil.
func atStep(step string, err error) error {
	var inner *stepError
	if err == nil || errors.As(err, &inner) {
		return err
	}
	return &stepError{step, err}
}

// commandError is a fixed utility that did not end with status 0. It is an
// unavailable answer: errors.Is(err, ErrUnavailable) holds.
type commandError struct {
	program string // the fixed binary's base name
	status  int    // its exit status; -1 when it did not end by itself
	stopped bool   // its time limit or its operation's context ended it
}

func (e *commandError) Error() string        { return e.class() }
func (e *commandError) Is(target error) bool { return target == ErrUnavailable }
func (e *commandError) class() string {
	switch {
	case e.stopped:
		return e.program + " was stopped at its time limit"
	case e.status >= 0:
		return fmt.Sprintf("%s exited with status %d", e.program, e.status)
	default:
		return e.program + " did not run"
	}
}
