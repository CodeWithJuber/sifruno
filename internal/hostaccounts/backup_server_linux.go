//go:build linux

package hostaccounts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
)

// serverID names this server in the storage: the start of its own SSH key's
// hash. It stays while the broker's state does, and a new server has another.
func (e *resticEngine) serverID(dir *os.File) (string, error) {
	key, err := e.publicKey(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8]), nil
}

func stateFailed(detail string) error { return &BackupError{Step: "state", Detail: detail} }

// panelCopy opens the panel's packed state. The panel's user can change
// everything in its folder, so this reads only a regular file of that user's
// with no other name, through no link, and at most MaxPanelCopyBytes; the
// folders above are root's.
func (e *resticEngine) panelCopy(uid uint32) (*os.File, int64, error) {
	folder, err := openRootDir(e.panel)
	if err != nil {
		return nil, 0, stateFailed("The panel's state folder " + e.panel + " could not be opened.")
	}
	defer folder.Close()
	fd, err := unix.Openat(int(folder.Fd()), PanelCopyName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, 0, stateFailed("The panel did not pack its state into " + PanelCopyName + " first.")
	}
	f := os.NewFile(uintptr(fd), PanelCopyName)
	var st unix.Stat_t
	switch {
	case unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != uid || st.Nlink != 1:
		err = stateFailed("The panel's " + PanelCopyName + " is not a file of its own.")
	case st.Size == 0 || st.Size > MaxPanelCopyBytes:
		err = stateFailed("The panel's " + PanelCopyName + " is empty or larger than " + byteSize(MaxPanelCopyBytes) + ".")
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size, nil
}

// newCopyFile makes one private file of a copy and closes it when write is
// done.
func newCopyFile(dir *os.File, name string, write func(io.Writer) error) error {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	err = write(f)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func newCopyDir(parent *os.File, name string) (*os.File, error) {
	if unix.Mkdirat(int(parent.Fd()), name, 0700) != nil {
		return nil, ErrUnavailable
	}
	return openDirectoryAt(int(parent.Fd()), name)
}

// copyBrokerState writes the broker's database and its marker files into
// dir, laid out as in the state folder itself, so --check-state reads it.
func (e *resticEngine) copyBrokerState(dir *os.File, database io.WriterTo) error {
	if err := newCopyFile(dir, "hostaccounts.db", func(w io.Writer) error { _, err := database.WriteTo(w); return err }); err != nil {
		return ErrUnavailable
	}
	state, err := openRootDir(filepath.Dir(e.dir))
	if err != nil {
		return ErrUnavailable
	}
	defer state.Close()
	small := func(from, to *os.File, name string) error {
		b, _, found, err := readAt(from, name)
		if err != nil || !found {
			return err
		}
		return newCopyFile(to, name, func(w io.Writer) error { _, err := w.Write(b); return err })
	}
	for _, name := range []string{".sifruno-state", ".sifruno-hostbroker"} {
		if small(state, dir, name) != nil {
			return ErrUnavailable
		}
	}
	owners, err := openDirectoryAt(int(state.Fd()), "owners")
	if err != nil {
		// No website was made yet.
		if _, e := os.Lstat(filepath.Join(filepath.Dir(e.dir), "owners")); errors.Is(e, os.ErrNotExist) {
			return nil
		}
		return ErrUnavailable
	}
	defer owners.Close()
	names, err := owners.Readdirnames(-1)
	if err != nil {
		return ErrUnavailable
	}
	to, err := newCopyDir(dir, "owners")
	if err != nil {
		return ErrUnavailable
	}
	defer to.Close()
	for _, name := range names {
		if idPattern.MatchString(name) && small(owners, to, name) != nil {
			return ErrUnavailable
		}
	}
	return nil
}

// BackupServer makes the copy in a folder of the broker's own that only root
// can read, hands it to restic, and removes it.
func (e *resticEngine) BackupServer(ctx context.Context, t BackupTarget, state serverState) (ServerCopy, error) {
	dir, err := e.openDir()
	if err != nil {
		return ServerCopy{}, err
	}
	defer dir.Close()
	if e.tools() != nil {
		return ServerCopy{}, ErrUnavailable
	}
	server, err := e.serverID(dir)
	if err != nil {
		return ServerCopy{}, err
	}
	panel, packed, err := e.panelCopy(state.panelUID)
	if err != nil {
		return ServerCopy{}, err
	}
	defer panel.Close()
	if os.RemoveAll(filepath.Join(e.dir, "server")) != nil {
		return ServerCopy{}, ErrUnavailable
	}
	defer os.RemoveAll(filepath.Join(e.dir, "server"))
	parent, err := newCopyDir(dir, "server")
	if err != nil {
		return ServerCopy{}, ErrUnavailable
	}
	defer parent.Close()
	folder, err := newCopyDir(parent, server)
	if err != nil {
		return ServerCopy{}, ErrUnavailable
	}
	defer folder.Close()
	err = state.broker(func(database io.WriterTo, size int64) error {
		room, margin, err := e.room(e.dir)
		if err != nil {
			return err
		}
		if need := uint64(packed) + uint64(size); need >= room {
			return &BackupError{Step: "space", Detail: "The copy needs " + byteSize(need) + " of disk while it is made, and " + byteSize(margin) + " must stay free for the server itself. Free up disk space on the server, then try again."}
		}
		broker, err := newCopyDir(folder, serverCopyBroker)
		if err != nil {
			return ErrUnavailable
		}
		defer broker.Close()
		return e.copyBrokerState(broker, database)
	})
	if err != nil {
		return ServerCopy{}, err
	}
	// The size was read before: a file still being written is no copy.
	err = newCopyFile(folder, serverCopyPanel, func(w io.Writer) error {
		if n, err := io.Copy(w, io.LimitReader(panel, packed+1)); err != nil || n != packed {
			return stateFailed("The panel's " + PanelCopyName + " changed while it was read.")
		}
		return nil
	})
	if err != nil {
		return ServerCopy{}, err
	}
	if err = newCopyFile(folder, serverCopyAccounts, func(w io.Writer) error { _, err := w.Write(append(state.accounts, '\n')); return err }); err != nil {
		return ServerCopy{}, ErrUnavailable
	}
	if err = e.copyInstallOptions(folder); err != nil {
		return ServerCopy{}, err
	}
	made := serverCopyDir(e.dir, server)
	files, size, err := filesIn(made)
	if err != nil {
		return ServerCopy{}, ErrUnavailable
	}
	out, code, err := e.restic(ctx, t, knownHosts, backupTimeout, nil, serverCopyArgs(made)...)
	if err != nil || code != 0 {
		return ServerCopy{}, backupFailed("backup", out)
	}
	summary, ok := parseBackupSummary(out)
	if !ok {
		return ServerCopy{}, backupFailed("backup", out)
	}
	// restic may leave a file out and still succeed. Nobody looks into a copy
	// before the day it is needed, so one that lacks a file has failed.
	if summary.TotalFiles != files || summary.TotalBytes != size {
		return ServerCopy{}, &BackupError{Step: "backup", Detail: "The copy in the storage is not complete: it holds " + strconv.FormatUint(summary.TotalFiles, 10) + " of " + strconv.FormatUint(files, 10) + " files. Try again."}
	}
	return ServerCopy{ID: summary.SnapshotID, Time: summary.BackupStart.UTC(), Files: summary.TotalFiles, Bytes: summary.TotalBytes, ThisServer: true}, nil
}

// filesIn counts the regular files below a folder the broker made, and
// their bytes.
func filesIn(folder string) (files, size uint64, err error) {
	err = filepath.WalkDir(folder, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			files, size = files+1, size+uint64(info.Size())
		}
		return err
	})
	return files, size, err
}

// copyInstallOptions adds the options the installer saved for updates. A
// server installed another way has none.
func (e *resticEngine) copyInstallOptions(folder *os.File) error {
	from, err := os.OpenFile(e.options, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrUnavailable
	}
	defer from.Close()
	info, err := from.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxInstallOptions {
		return ErrUnavailable
	}
	if owner, _, mode, err := ownerOfHandle(from); err != nil || owner != e.owner || mode&0022 != 0 {
		return ErrUnavailable
	}
	if newCopyFile(folder, serverCopyOptions, func(w io.Writer) error {
		_, err := io.Copy(w, io.LimitReader(from, maxInstallOptions))
		return err
	}) != nil {
		return ErrUnavailable
	}
	return nil
}

// serverCopies lists the server copies in the storage as restic does, and
// this server's ID.
func (e *resticEngine) serverCopies(ctx context.Context, t BackupTarget) ([]byte, string, error) {
	dir, err := e.openDir()
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	server, err := e.serverID(dir)
	if err != nil {
		return nil, "", err
	}
	stdout := &boundedBuffer{max: maxOldSnapshotsList}
	out, code, err := e.restic(ctx, t, knownHosts, backupListTimeout, stdout, serverCopiesArgs()...)
	if err != nil || code != 0 {
		return nil, "", backupFailed("snapshot", out)
	}
	return stdout.b, server, nil
}

// fetchServerCopy restores the copy into to, a folder it makes, and removes
// that folder again when it fails.
func (e *resticEngine) fetchServerCopy(ctx context.Context, t BackupTarget, id, to string) error {
	raw, _, err := e.serverCopies(ctx, t)
	if err != nil {
		return err
	}
	source, err := serverCopySource(raw, id)
	if err != nil {
		return err
	}
	if err := os.Mkdir(to, 0700); err != nil {
		return ErrInvalid
	}
	err = e.fits(ctx, t, id, to)
	if err == nil {
		out, code, runErr := e.restic(ctx, t, knownHosts, backupTimeout, nil, restoreArgs(source, to, true)...)
		if runErr != nil || code != 0 {
			err = backupFailed("restore", out)
		} else if info, statErr := os.Lstat(filepath.Join(to, serverCopyPanel)); statErr != nil || !info.Mode().IsRegular() {
			err = &BackupError{Step: "snapshot", Detail: "That copy does not hold the panel's settings. Choose another one."}
		} else {
			err = os.Chmod(to, 0700)
		}
	}
	if err != nil {
		os.RemoveAll(to)
	}
	return err
}

// withServerCopies gives do the storage the stopped broker's state in dir is
// set up with. A broker that runs holds its database, and is refused
// (ErrConflict).
func withServerCopies(dir string, do func(*resticEngine, BackupTarget) error) error {
	path := filepath.Join(dir, "hostaccounts.db")
	if authority(dir) != nil {
		return ErrUnavailable
	}
	if _, err := trustedFile(path, true); err != nil {
		return ErrUnavailable
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, ReadOnly: true})
	if errors.Is(err, bolt.ErrTimeout) {
		return ErrConflict
	}
	if err != nil {
		return ErrUnavailable
	}
	defer db.Close()
	t, err := (&store{db: db}).configuredTarget()
	if err != nil {
		return err
	}
	return do(newResticEngine(dir), t)
}

// ListServerCopies lists the server copies in the storage the broker's
// state in dir is set up with, newest first, while no broker runs on it.
func ListServerCopies(ctx context.Context, dir string) ([]ServerCopy, error) {
	var copies []ServerCopy
	err := withServerCopies(dir, func(e *resticEngine, t BackupTarget) error {
		raw, server, err := e.serverCopies(ctx, t)
		if err == nil {
			copies, err = parseServerCopies(raw, server)
		}
		return err
	})
	return copies, err
}

// FetchServerCopy restores one of them into to, a folder that must not exist
// yet, below folders only root can change. It touches nothing else: what
// goes back into place, and where, is for an admin to do by hand.
func FetchServerCopy(ctx context.Context, dir, id, to string) error {
	if !snapshotIDPattern.MatchString(id) || authority(filepath.Dir(to)) != nil || filepath.Clean(to) != to {
		return ErrInvalid
	}
	return withServerCopies(dir, func(e *resticEngine, t BackupTarget) error { return e.fetchServerCopy(ctx, t, id, to) })
}
