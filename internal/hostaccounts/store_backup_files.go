package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"

	"sifruno/internal/sitefiles"
)

// listBackupFiles lists a folder of one of the account's snapshots. Like
// listBackups it does not wait for a running backup.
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
	work, cancel := backupContext(ctx, backupListTimeout)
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
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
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
	return s.backup.RestoreFile(work, t, r, in, func(kind string) error { return s.placeFor(work, r, in, kind) }, l)
}

// placeFor makes sure what is restored can go where it was asked to. The
// site's own file helper looks and makes the new name, as the site user:
// root opens nothing in the home. A copy's name is made here, empty, by an
// operation that fails when the name is taken, so the copy that follows
// never writes over a file that was there.
func (s *store) placeFor(ctx context.Context, r record, in RestoreFileInput, kind string) error {
	if in.CopyAs != "" {
		req, body := sitefiles.Request{Op: sitefiles.OpWrite, Path: besidePath(in.Path, in.CopyAs)}, io.Reader(bytes.NewReader(nil))
		if kind == "folder" {
			req.Op, body = sitefiles.OpMkdir, nil
		}
		_, err := s.askHelper(ctx, r, req, body, nil)
		return placeError(err)
	}
	folder := path.Dir(in.Path)
	if folder == "." {
		folder = ""
	}
	a, err := s.askHelper(ctx, r, sitefiles.Request{Op: sitefiles.OpList, Path: folder}, nil, nil)
	if err != nil {
		return placeError(err)
	}
	for _, now := range a.Entries {
		if now.Name != path.Base(in.Path) {
			continue
		}
		// A file takes the place of a link of its name; a folder is only
		// ever filled where there is a folder or nothing.
		if kind == "file" && (now.Type == "file" || now.Type == "link") || kind == now.Type {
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
		return &BackupError{Step: "place", Detail: "The website already has a file or folder with the copy's name, so nothing was restored. Choose another name, then try again."}
	case sitefiles.ErrNotFound, sitefiles.ErrNotAFolder, sitefiles.ErrIsLink:
		return &BackupError{Step: "place", Detail: "The folder it was in is not on the website any more, so nothing was restored. Restore that folder instead, or make it again under Files, then try again."}
	case sitefiles.ErrQuota:
		return &BackupError{Step: "place", Detail: "The website has no disk space left, so nothing was restored. Delete files it does not need, then try again."}
	}
	return &BackupError{Step: "place", Detail: "The website's folder could not be changed (" + refused.Code + "), so nothing was restored. Check the folder's permissions under Files, then try again."}
}
