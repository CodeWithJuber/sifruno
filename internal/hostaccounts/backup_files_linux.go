//go:build linux

package hostaccounts

import (
	"context"
	"os"
	"path"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// ListFiles asks restic for one folder of the account's own snapshot. It
// reads only what is in the snapshot's home, never the site's files.
func (e *resticEngine) ListFiles(ctx context.Context, t BackupTarget, r record, in BackupFilesInput) (BackupFiles, error) {
	if e.prepare() != nil || e.tools() != nil {
		return BackupFiles{}, ErrUnavailable
	}
	if _, err := e.snapshotFor(ctx, t, r, in.Snapshot); err != nil {
		return BackupFiles{}, err
	}
	folder := folderNodes{dir: path.Join(r.Account.Home, in.Path), out: BackupFiles{Path: in.Path, Entries: []BackupFile{}}}
	if err := e.nodes(ctx, t, folder.add, "ls", "--json", in.Snapshot, folder.dir); err != nil {
		return BackupFiles{}, err
	}
	if folder.kind != "folder" {
		return BackupFiles{}, notInBackup("folder")
	}
	return folder.out, nil
}

// nodes runs restic ls with these arguments and hands every entry it
// lists to each.
func (e *resticEngine) nodes(ctx context.Context, t BackupTarget, each func(lsNode), args ...string) error {
	lines := &nodeLines{each: each}
	out, code, err := e.restic(ctx, t, knownHosts, backupTimeout, lines, args...)
	lines.end()
	if err != nil || code != 0 {
		return backupFailed("repository", out)
	}
	if lines.bad {
		return &BackupError{Step: "repository", Detail: "restic's file list could not be read"}
	}
	return nil
}

func notInBackup(what string) error {
	return &BackupError{Step: "snapshot", Detail: "That " + what + " is not in this backup. Open the backup's files again and choose it from the list."}
}

// RestoreFile restores one file or folder the way Restore does a whole
// home: restic writes it into a fresh root-owned staging folder outside
// every home, the folder is then opened to the site's group only, and the
// copy into the site runs as the site user. Root opens nothing in the
// home.
func (e *resticEngine) RestoreFile(ctx context.Context, t BackupTarget, r record, in RestoreFileInput, place func(kind string) error, l backupLeftover) (RestoreFileResult, error) {
	none := RestoreFileResult{}
	if e.prepare() != nil || e.tools() != nil || r.Account.UID <= 0 || r.Account.GID <= 0 {
		return none, ErrUnavailable
	}
	if _, err := e.snapshotFor(ctx, t, r, in.Snapshot); err != nil {
		return none, err
	}
	from := path.Join(r.Account.Home, in.Path)
	folder, name := path.Dir(from), path.Base(from)
	tree := treeNodes{at: from}
	if err := e.nodes(ctx, t, tree.add, "ls", "--json", "--recursive", in.Snapshot, from); err != nil {
		return none, err
	}
	if tree.kind != "file" && tree.kind != "folder" {
		return none, notInBackup("file or folder")
	}
	avail, total, block, err := e.space(e.stage)
	if err != nil {
		return none, ErrUnavailable
	}
	if err := spaceForRestore(restoreNeed(tree.size, tree.count, block), avail, total); err != nil {
		return none, err
	}
	stage, err := e.newStage(l.Op)
	if err != nil {
		return none, err
	}
	defer stage.Close()
	staged := filepath.Join(e.stage, l.Op, "files")
	out, code, err := e.restic(ctx, t, knownHosts, backupTimeout, nil, append(restoreArgs(in.Snapshot+":"+folder, staged, false), "--include", includeOnly(name))...)
	if err != nil || code != 0 {
		return none, backupFailed("restore", out)
	}
	to := name
	if in.CopyAs != "" {
		to = in.CopyAs
	}
	if err := e.shareStaged(stage, staged, name, to, tree.kind, r.Account.GID); err != nil {
		return none, err
	}
	if err := place(tree.kind); err != nil {
		return none, err
	}
	out, code, err = e.run(ctx, backupCommand{path: cpPath, args: copyArgs(staged+"/"+to, folder+"/"+to), env: siteEnv(r), dir: r.Account.Home, uid: r.Account.UID, gid: r.Account.GID, limit: backupTimeout})
	if err != nil || code != 0 {
		return none, backupFailed("copy", out)
	}
	if out, err := e.stagedModes(ctx, stage, r, folder); err != nil {
		return none, &BackupError{Step: "copy", Detail: "The files were restored, but some kept a group read bit the backup did not have. " + backupDetail(out)}
	}
	return RestoreFileResult{Snapshot: in.Snapshot, Path: in.Path, CopyAs: in.CopyAs, Type: tree.kind, Files: tree.count, Bytes: tree.size}, nil
}

// shareStaged checks that restic staged what its list said, gives it the
// name it gets in the site, and opens the staging folder to the site's
// group, as Restore does (groupStaged). Only a folder of the site named
// public_html has its mode set by the broker, and none is restored here.
func (e *resticEngine) shareStaged(stage *os.File, staged, name, to, kind string, gid int) error {
	files, err := openDirectoryAt(int(stage.Fd()), "files")
	if err != nil {
		return ErrUnavailable
	}
	defer files.Close()
	info, err := os.Lstat(staged + "/" + name)
	if err != nil || info.IsDir() != (kind == "folder") || !info.IsDir() && !info.Mode().IsRegular() {
		return &BackupError{Step: "restore", Detail: "restic did not restore the " + kind + " its own list has"}
	}
	if to != name && unix.Renameat2(int(files.Fd()), name, int(files.Fd()), to, unix.RENAME_NOREPLACE) != nil {
		return ErrUnavailable
	}
	if e.groupStaged(stage, staged, gid, "") != nil || files.Chmod(0750) != nil || e.chown(stage, e.owner, gid) != nil || stage.Chmod(0750) != nil {
		return ErrUnavailable
	}
	return nil
}
