package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"strings"
	"time"

	"sifruno/internal/sitefiles"
)

// Listing a backup's folder runs restic twice as root, over the network, and
// a customer starts one with each folder it opens.
const (
	// maxBackupFileLists is how many run at once, for the whole server. Of
	// one account only one runs at a time.
	maxBackupFileLists = 3
	// backupFileListWait is how long one waits for its turn before it is
	// refused (ErrBackupListBusy): long enough for the one before it to end
	// when its reader has just left it for the next folder.
	backupFileListWait = 10 * time.Second
)

// fileListTurn waits for the account's turn, then for one of the server's,
// so that the listings of one website wait for each other and not in the
// places of other websites. release gives both back.
func (s *store) fileListTurn(ctx context.Context, id string) (release func(), err error) {
	wait, cancel := context.WithTimeout(ctx, backupFileListWait)
	defer cancel()
	refused := func() error {
		if ctx.Err() != nil {
			return ErrUnavailable // the reader has gone
		}
		return ErrBackupListBusy
	}
	mine := make(chan struct{})
	for {
		s.fileListMu.Lock()
		running, busy := s.fileListOf[id]
		if !busy {
			s.fileListOf[id] = mine
		}
		s.fileListMu.Unlock()
		if !busy {
			break
		}
		select {
		case <-running:
		case <-wait.Done():
			return nil, refused()
		}
	}
	done := func() {
		s.fileListMu.Lock()
		delete(s.fileListOf, id)
		s.fileListMu.Unlock()
		close(mine)
	}
	select {
	case s.fileLists <- struct{}{}:
		return func() { <-s.fileLists; done() }, nil
	case <-wait.Done():
		done()
		return nil, refused()
	}
}

// listBackupFiles lists a folder of one of the account's snapshots. Like
// listBackups it does not wait for a running backup. It ends with ctx, the
// reader's request: nobody is there for the answer after that.
func (s *store) listBackupFiles(ctx context.Context, id string, in BackupFilesInput) (BackupFiles, error) {
	if ctx == nil || !validBackupFiles(in) {
		return BackupFiles{}, ErrInvalid
	}
	r, _, err := s.backupReady(ctx, id)
	if err != nil {
		return BackupFiles{}, err
	}
	t, err := s.configuredTarget()
	if err != nil {
		return BackupFiles{}, err
	}
	release, err := s.fileListTurn(ctx, id)
	if err != nil {
		return BackupFiles{}, err
	}
	defer release()
	work, cancel := context.WithTimeout(ctx, backupListTimeout)
	defer cancel()
	return s.backup.ListFiles(work, t, r, in)
}

// restoreBackupFile restores one file or folder of the account's own
// snapshot. The account is busy meanwhile, as in a whole restore.
func (s *store) restoreBackupFile(ctx context.Context, id string, in RestoreFileInput, actor string) (RestoreFileResult, error) {
	none := RestoreFileResult{}
	if ctx == nil || !validRestoreFile(in, actor) {
		return none, ErrInvalid
	}
	r, _, _, err := s.beginRestore(ctx, id, RestoreInput{ExpectedRevision: in.ExpectedRevision})
	if err != nil {
		return none, err
	}
	defer s.endInstall(id)
	release, err := s.takeBackupLock(ctx, "")
	if err != nil {
		return none, err
	}
	defer release()
	work, cancel := backupContext(ctx, backupTimeout)
	defer cancel()
	t, err := s.configuredTarget()
	if err != nil {
		return none, err
	}
	if err = s.cleanBackupLeftovers(work); err != nil {
		return none, err
	}
	op, err := randomID()
	if err != nil {
		return none, err
	}
	l := backupLeftover{Op: op}
	if err = s.recordLeftover(l); err != nil {
		return none, err
	}
	defer s.finishLeftover(l)
	// A .htaccess that arrives with a folder is one the web server's
	// watcher may not see, as after an extract (runFile): ask it to read
	// the site's rules again, however the copy ended.
	if r.Web.enabled() && s.htaccessWake != nil {
		defer s.htaccessWake()
	}
	place := s.placeFor(work, r, in, l.Op)
	// A copy beside it is a new file, which no app has open.
	if folder, _, _ := strings.Cut(in.Path, "/"); folder == containerData && in.CopyAs == "" {
		stop, start := s.appAside(ctx, r)
		defer start()
		take := place.take
		place.take = func(kind string) error {
			if err := take(kind); err != nil || stop == nil {
				return err
			}
			return stop()
		}
	}
	return s.backup.RestoreFile(work, t, r, in, place, l)
}

// itemPlace is the site's side of a restore of one file or folder, done by
// the site's own file helper as the site user: root opens nothing in the
// home. A copy goes in under hidden, a name of this restore's own that
// nothing else has, and gets the name asked for once it is whole. So a copy
// never writes over a file that was there, and one that stopped part way
// never stands under that name.
type itemPlace struct {
	// take refuses, before the site changes, what cannot go there, and for
	// a copy makes an empty file or folder as hidden.
	take func(kind string) error
	// hidden is the copy's first name, in the folder it goes in.
	hidden string
	// name gives the finished copy its name, never over one that is there.
	name func() error
	// drop removes what this restore has under hidden. It is asked only
	// after take made it.
	drop func() error
}

// placeFor is the itemPlace of one restore; op is the restore's own ID.
func (s *store) placeFor(ctx context.Context, r record, in RestoreFileInput, op string) itemPlace {
	ask := func(req sitefiles.Request, body io.Reader) (sitefiles.Answer, error) {
		a, err := s.askHelper(ctx, r, req, body, nil)
		return a, placeError(err)
	}
	folder := path.Dir(in.Path)
	if folder == "." {
		folder = ""
	}
	hidden := ".sifruno-" + op + ".tmp"
	unfinished := besidePath(in.Path, hidden)
	return itemPlace{
		hidden: hidden,
		take: func(kind string) error {
			if _, ok := sitefiles.SplitPath(unfinished); in.CopyAs != "" && !ok {
				return &BackupError{Step: "place", Detail: "The folder it was in has too long a path for a copy, so nothing was restored. Restore it where it was instead."}
			}
			a, err := ask(sitefiles.Request{Op: sitefiles.OpList, Path: folder}, nil)
			if err != nil {
				return err
			}
			if err := placeTaken(a.Entries, in, kind); err != nil || in.CopyAs == "" {
				return err
			}
			first, body := sitefiles.Request{Op: sitefiles.OpWrite, Path: unfinished}, io.Reader(bytes.NewReader(nil))
			if kind == "folder" {
				first.Op, body = sitefiles.OpMkdir, nil
			}
			_, err = ask(first, body)
			return err
		},
		name: func() error {
			_, err := ask(sitefiles.Request{Op: sitefiles.OpRename, Path: unfinished, To: besidePath(in.Path, in.CopyAs)}, nil)
			return err
		},
		drop: func() error {
			_, err := s.askHelper(ctx, r, sitefiles.Request{Op: sitefiles.OpDelete, Path: unfinished}, nil, nil)
			var refused *FileError
			if errors.As(err, &refused) && refused.Code == sitefiles.ErrNotFound {
				return nil // the copy stopped with nothing there
			}
			return err
		},
	}
}

const copyNameTaken = "The website already has a file or folder with the copy's name, so nothing was restored. Choose another name, then try again."

// placeTaken refuses what is restored when a name the folder has now is in
// its way.
func placeTaken(now []sitefiles.Entry, in RestoreFileInput, kind string) error {
	want := path.Base(in.Path)
	if in.CopyAs != "" {
		want = in.CopyAs
	}
	for _, e := range now {
		if e.Name != want {
			continue
		}
		if in.CopyAs != "" {
			return &BackupError{Step: "place", Detail: copyNameTaken}
		}
		// A file takes the place of a link of its name; a folder is only
		// ever filled where there is a folder or nothing.
		if kind == "file" && (e.Type == "file" || e.Type == "link") || kind == e.Type {
			return nil
		}
		return &BackupError{Step: "place", Detail: "The website has something else under that name now, which a " + kind + " cannot replace, so nothing was restored. Restore it as a copy, or rename what is there under Files, then try again."}
	}
	return nil
}

// placeError says a file helper's refusal in words the panel shows.
func placeError(err error) error {
	var refused *FileError
	if err == nil || !errors.As(err, &refused) {
		return err
	}
	switch refused.Code {
	case sitefiles.ErrExists:
		return &BackupError{Step: "place", Detail: copyNameTaken}
	case sitefiles.ErrNotFound, sitefiles.ErrNotAFolder, sitefiles.ErrIsLink:
		return &BackupError{Step: "place", Detail: "The folder it was in is not on the website any more, so nothing was restored. Restore that folder instead, or make it again under Files, then try again."}
	case sitefiles.ErrQuota, sitefiles.ErrNoSpace:
		return &BackupError{Step: "place", Detail: "The website has no disk space left, so nothing was restored. Delete files it does not need, then try again."}
	case sitefiles.ErrUnsupported:
		return &BackupError{Step: "place", Detail: "The website's disk cannot take a copy without the risk of replacing a file, so nothing was restored. Restore it where it was instead."}
	}
	return &BackupError{Step: "place", Detail: "The website's folder could not be changed (" + refused.Code + "), so nothing was restored. Check the folder's permissions under Files, then try again."}
}
