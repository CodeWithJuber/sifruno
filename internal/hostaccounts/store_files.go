package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"sifruno/internal/sitefiles"
)

// fileReady looks the account up under the broker lock and counts the run
// against the account's maxFileRuns; release gives the place back. The
// helper itself runs outside the lock.
//
// A file operation changes no record and touches nothing outside the
// tenant's home, so only this account must have no unfinished operation of
// its own (an account mid-delete runs nothing); another account's does not
// stop it, as for backups. What only root controls (the account's user,
// group, home object and ownership marker) is checked again here, so the
// helper starts only with the UID that belongs to this account now.
//
// Suspended: reads (list, read, download) are allowed, so an operator can
// look at a suspended site and take its files; changes are refused, so a
// suspension stays a freeze until the site is resumed. Changes (an
// extract, a compress and a copy among them, fileWrites) are also refused while a
// WordPress install or a restore writes into the home.
func (s *store) fileReady(ctx context.Context, id string, write bool) (record, func(), error) {
	r, err := s.homeReady(ctx, id, write, func(record) error {
		if s.fileRuns[id] >= maxFileRuns {
			return ErrConflict
		}
		if s.fileRuns == nil {
			s.fileRuns = map[string]int{}
		}
		s.fileRuns[id]++
		return nil
	})
	if err != nil {
		return record{}, nil, err
	}
	return r, func() {
		s.mu.Lock()
		if s.fileRuns[id]--; s.fileRuns[id] <= 0 {
			delete(s.fileRuns, id)
		}
		s.mu.Unlock()
	}, nil
}

// homeReady is what fileReady and openTerminal both check before a program
// runs as the account's user. claim runs last, still under the broker lock,
// and takes the program's place or refuses it.
func (s *store) homeReady(ctx context.Context, id string, write bool, claim func(record) error) (record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.web == nil {
		return record{}, ErrUnavailable
	}
	if ctx.Err() != nil || s.healthy() != nil {
		return record{}, ErrUnavailable
	}
	if err := s.refreshed(ctx); err != nil {
		return record{}, err
	}
	items, err := s.records()
	if err != nil {
		return record{}, err
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		if r.Pending != nil || r.Account.State == "recovery_required" {
			return record{}, recovery("files", r, "the account's unfinished operation", errHoldsEveryChange)
		}
		switch {
		case r.Account.State != "active" && r.Account.State != "suspended":
			return record{}, ErrConflict
		case write && (r.Account.State != "active" || s.installing[id]):
			return record{}, ErrConflict
		}
		if s.native.VerifyAccountIdentity(r) != nil {
			return record{}, ErrConflict
		}
		if err := claim(r); err != nil {
			return record{}, err
		}
		return r, nil
	}
	return record{}, ErrNotFound
}

// errFileStream stops a run whose answer was refused or whose reader went
// away.
var errFileStream = errors.New("file helper stream stopped")

// runFile runs one request through the helper and checks its answer.
// For write and upload, body holds exactly req.Size bytes. For read and
// download, sink is called with the checked answer and gets the file's
// bytes, exactly answer.File.Size of them; a sink that fails stops the
// helper. The answer comes from a process with the tenant's rights, so it
// is bounded and checked (sitefiles.ParseAnswer) before anything of it is
// used, and a helper that writes more than it promised is a failure.
//
// An extract on a live site that may have put folders in place asks the
// .htaccess watcher for a restart: it puts folders in place by renaming
// them, and the watcher does not see a .htaccess that comes in inside a
// folder (htaccess_watch_linux.go), so the restart checks the site's access
// rules again, as after the site starts using another public_html. That is
// every extract whose helper ran, however it ended, except a refusal the
// broker read whole: one that succeeded, one that failed for a reason the
// helper did not name (a new folder can be in place by then), one whose
// helper ended badly after its answer, and one whose helper gave no answer
// the broker could read (ended by its time limit or the memory limit while
// it put folders in place, or after that and before its answer). A refusal
// comes before anything is put in place and asks for none. The wakes are
// coalesced: the watcher restarts at most once per window, however many
// extracts ask. A copy asks too, whenever its helper ran, refusals
// included: it puts folders in place by renaming them as well, and a copy
// refused after placing some removes them again, which the broker cannot
// tell from a refusal that came first. A compress puts one new file in
// place and no folder, so it asks for none. A deploy from Git makes folders
// with their files at once: it asks when it put files in place, or stopped
// while it did. A put back from the trash moves a folder in with its files,
// so it asks too, as an extract does.
func (s *store) runFile(ctx context.Context, id, actor string, req sitefiles.Request, body io.Reader, sink func(sitefiles.Answer) (io.Writer, error)) (sitefiles.Answer, error) {
	if ctx == nil {
		return sitefiles.Answer{}, ErrInvalid
	}
	if snapshotReentry(ctx, s) {
		return sitefiles.Answer{}, ErrConflict
	}
	if !validFileCall(id, actor, req) || sitefiles.Sends(req.Op) != (body != nil) || sitefiles.Streams(req.Op) != (sink != nil) {
		return sitefiles.Answer{}, ErrInvalid
	}
	r, release, err := s.fileReady(ctx, id, fileWrites(req.Op))
	if err != nil {
		return sitefiles.Answer{}, err
	}
	defer release()
	// The trash's old items go while the file manager works on a website
	// that may be changed: a suspended one stays as it is.
	req.Sweep = s.sweeps(r, req.Op)
	return s.askHelper(ctx, r, req, body, sink)
}

// sweeps reports whether a run of op also removes the old items of the
// trash (sitefiles.Request.Sweep).
func (s *store) sweeps(r record, op string) bool {
	switch op {
	case sitefiles.OpList, sitefiles.OpDelete, sitefiles.OpTrash, sitefiles.OpTrashList:
	default:
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return r.Account.State == "active" && !s.installing[r.Account.ID]
}

// helperDeadlineKey carries a time every file helper run under the context
// ends by, however long its operation may take otherwise (withHelperDeadline).
type helperDeadlineKey struct{}

// withHelperDeadline makes every file helper run under ctx end by t at the
// latest. A run goes on when ctx is cancelled, so that a step never stops
// half way because its caller went away; this is the bound it keeps, for a
// caller that holds a lock while it runs (malware.go).
func withHelperDeadline(ctx context.Context, t time.Time) context.Context {
	if d, ok := helperDeadline(ctx); ok && d.Before(t) {
		t = d
	}
	return context.WithValue(ctx, helperDeadlineKey{}, t)
}

func helperDeadline(ctx context.Context) (time.Time, bool) {
	t, ok := ctx.Value(helperDeadlineKey{}).(time.Time)
	return t, ok
}

// askHelper is runFile for an account the caller has checked and holds.
func (s *store) askHelper(ctx context.Context, r record, req sitefiles.Request, body io.Reader, sink func(sitefiles.Answer) (io.Writer, error)) (sitefiles.Answer, error) {
	line, err := sitefiles.EncodeLine(req)
	if err != nil {
		return sitefiles.Answer{}, ErrInvalid
	}
	input := io.Reader(bytes.NewReader(line))
	if body != nil {
		input = io.MultiReader(input, io.LimitReader(body, req.Size))
	}
	// Set before the helper starts; cleared by a refusal read whole. Every
	// return below has waited for the helper, so the wake comes after it.
	wake := (req.Op == sitefiles.OpExtract || req.Op == sitefiles.OpCopy || req.Op == sitefiles.OpGitDeploy || req.Op == sitefiles.OpTrashRestore) && r.Web.enabled() && s.htaccessWake != nil
	defer func() {
		if wake {
			s.htaccessWake()
		}
	}()
	end := time.Now().Add(fileLimit(req.Op))
	if d, ok := helperDeadline(ctx); ok && d.Before(end) {
		end = d
	}
	run, cancel := context.WithDeadline(context.WithoutCancel(ctx), end)
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		e := s.native.RunFiles(run, r, input, pw)
		pw.CloseWithError(io.EOF)
		done <- e
	}()
	// stop ends the helper and waits for it, so nothing outlives the call.
	stop := func() {
		cancel()
		pr.CloseWithError(errFileStream)
		<-done
	}
	out := bufio.NewReaderSize(pr, 64<<10)
	answerLine, err := sitefiles.ReadLine(out, sitefiles.MaxAnswerLine)
	if err != nil {
		stop()
		return sitefiles.Answer{}, ErrUnavailable
	}
	a, err := sitefiles.ParseAnswer(req, answerLine)
	if err != nil {
		stop()
		return sitefiles.Answer{}, ErrUnavailable
	}
	if a.Error != "" && a.Error != sitefiles.ErrFailed && a.Error != sitefiles.ErrGitHalf && req.Op != sitefiles.OpCopy {
		wake = false
	}
	if req.Op == sitefiles.OpGitDeploy && a.Error == "" && !a.Git.Run.Placed {
		wake = false
	}
	if a.Error != "" {
		// A refusal stands even if the helper then ended badly: an upload it
		// refused before reading the bytes ends when the bytes cannot be
		// sent.
		stop()
		return sitefiles.Answer{}, &FileError{Code: a.Error, Detail: a.Detail}
	}
	if sink != nil {
		w, err := sink(a)
		if err != nil {
			stop()
			return sitefiles.Answer{}, err
		}
		if _, err := io.CopyN(w, out, a.File.Size); err != nil {
			stop()
			return sitefiles.Answer{}, ErrUnavailable
		}
	}
	if _, err := out.ReadByte(); !errors.Is(err, io.EOF) {
		stop()
		return sitefiles.Answer{}, ErrUnavailable
	}
	if err := <-done; err != nil {
		return sitefiles.Answer{}, ErrUnavailable
	}
	return a, nil
}
