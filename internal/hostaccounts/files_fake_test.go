package hostaccounts

import (
	"context"
	"io"
	"os"
	"sync"
	"syscall"

	"sifruno/internal/sitefiles"
)

// fakeFiles models the file helper for the fake: RunFiles runs the real
// helper code (sitefiles.Serve) in the account's home, which the fake makes
// as an ordinary folder of the test user. runs counts every run; when gate
// is set, each run signals started and waits for the gate, so a test can
// hold runs open. reply, when set, is written as the helper's answer in
// place of running it; badEnd makes a run end badly after its answer;
// mute runs the helper but sends none of its answer and ends badly, as a
// helper killed after its work and before its answer.
type fakeFiles struct {
	mu      sync.Mutex
	runs    int
	fail    bool
	started chan string
	gate    chan struct{}
	reply   string
	badEnd  bool
	mute    bool
}

func (f *fakeNative) RunFiles(ctx context.Context, r record, stdin io.Reader, stdout io.Writer) error {
	f.files.mu.Lock()
	f.files.runs++
	fail, started, gate, reply, badEnd, mute := f.files.fail, f.files.started, f.files.gate, f.files.reply, f.files.badEnd, f.files.mute
	f.files.mu.Unlock()
	// The native run needs a deadline, as every site step does.
	if _, ok := ctx.Deadline(); !ok || fail {
		return ErrUnavailable
	}
	if started != nil {
		started <- r.Account.Username
		select {
		case <-gate:
		case <-ctx.Done():
			return ErrUnavailable
		}
	}
	if reply != "" {
		io.Copy(io.Discard, stdin)
		io.WriteString(stdout, reply)
		return nil
	}
	if os.MkdirAll(r.Account.Home, 0o750) != nil {
		return ErrUnavailable
	}
	home, err := os.OpenFile(r.Account.Home, os.O_RDONLY|syscall.O_DIRECTORY, 0)
	if err != nil {
		return ErrUnavailable
	}
	defer home.Close()
	if mute {
		sitefiles.Serve(home, stdin, io.Discard)
		return ErrUnavailable
	}
	if sitefiles.Serve(home, stdin, stdout) != nil || badEnd {
		return ErrUnavailable
	}
	return nil
}

func (f *fakeNative) fileRuns() int {
	f.files.mu.Lock()
	defer f.files.mu.Unlock()
	return f.files.runs
}
