// Package panelstate packs the panel's own state (its sign-ins, customers,
// settings, alerts, activity and static websites) into one file, for the
// copy the broker puts into the backup storage (hostaccounts.BackupServer).
// The panel does this itself, as its own user: the broker then reads that
// one file and never walks a folder the panel can change.
package panelstate

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"sifruno/internal/hostaccounts"
)

// Websites holds the static websites and their trail still while they are
// copied (sites.Store).
type Websites interface {
	Hold(do func(database io.WriterTo) error) error
}

const (
	// minFree is the least free disk a copy starts with: it may take
	// hostaccounts.MaxPanelCopyBytes, and as much stays free.
	minFree = 2 * hostaccounts.MaxPanelCopyBytes
	// wholeFile is the most of one file held in memory. A smaller file is
	// read whole, so one that is written meanwhile still gives a whole
	// record; a larger one is only ever replaced, never written over.
	wholeFile = 8 << 20

	unfinished = hostaccounts.PanelCopyName + ".new"
)

// left names what a copy leaves out. The open sign-ins stay behind, so one
// that was ended since does not come back with a restored copy; phpMyAdmin's
// hold only its temporary database users.
var left = map[string]bool{
	hostaccounts.PanelCopyName: true,
	unfinished:                 true,
	"operator/sessions.json":   true,
	"whmapi-sessions.json":     true,
	"phpmyadmin":               true,
	// Each account's CPU and memory, and its disk use and traffic by day:
	// large together, and of accounts a new server does not have.
	"resource-use": true,
	"usage-days":   true,
	// Events that wait to be sent are this server's: another one that gets
	// the copy would tell of them again, days later.
	"webhooks/queue.json":         true,
	"webhooks/queue.damaged.json": true,
	// Written from a transaction instead (sites.Store.Hold).
	"sites/sites.db": true,
}

// State is the panel's state folder.
type State struct {
	dir      string
	websites Websites
	free     func(dir string) (uint64, error)
}

func New(dir string, websites Websites) *State {
	return &State{dir: dir, websites: websites, free: freeBytes}
}

// Pack writes the state into hostaccounts.PanelCopyName in its own folder
// (0600), replacing one that is there. Each store replaces its files by
// rename, and the static websites and their trail are held still, so every
// file in it is whole.
func (s *State) Pack() error {
	free, err := s.free(s.dir)
	if err != nil {
		return err
	}
	if free < minFree {
		return &hostaccounts.BackupError{Step: "space", Detail: "The copy needs 2 GiB of disk free on the server while it is made. Free up disk space on the server, then try again."}
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Remove(unfinished); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(unfinished, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	out := tar.NewWriter(&limited{w: f, left: hostaccounts.MaxPanelCopyBytes})
	if err = add(out, root, ".", false); err == nil {
		err = s.websites.Hold(func(database io.WriterTo) error {
			for _, name := range []string{"sites", "trail"} {
				if err := add(out, root, name, true); err != nil {
					return err
				}
			}
			var db bytes.Buffer
			if _, err := database.WriteTo(&db); err != nil {
				return err
			}
			return addFile(out, "sites/sites.db", int64(db.Len()), 0600, &db)
		})
	}
	if err == nil {
		err = out.Close()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Rename(unfinished, hostaccounts.PanelCopyName)
	}
	if err != nil {
		_ = root.Remove(unfinished)
	}
	return err
}

// Remove takes the packed file away, and one a stopped panel left half
// written.
func (s *State) Remove() error {
	var failed error
	for _, name := range []string{hostaccounts.PanelCopyName, unfinished} {
		if err := os.Remove(s.dir + "/" + name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = err
		}
	}
	return failed
}

// temporary says whether a file is a lock or one a store is about to rename
// into place. The marker is neither: a store does not open a folder that has
// files and no marker (securestate.Dir).
func temporary(name string) bool {
	return name != ".sifruno-state" && (strings.HasSuffix(name, ".lock") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".tmp") || strings.Contains(name, ".tmp-") || strings.HasSuffix(name, ".new"))
}

// add packs name and everything below it: folders and regular files only.
// held is for sites and trail, below which nothing changes meanwhile, so
// nothing there is temporary but the lock itself; without it both are left
// for later.
func add(out *tar.Writer, root *os.Root, name string, held bool) error {
	return fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
		switch {
		case !held && errors.Is(err, fs.ErrNotExist):
			return nil // replaced or removed since its folder was read
		case err != nil:
			return err
		case p == ".":
			return nil
		case d.IsDir() && (left[p] || !held && (p == "sites" || p == "trail")):
			return fs.SkipDir
		case left[p], held && p == "trail/writer.lock", !held && !d.IsDir() && temporary(path.Base(p)):
			return nil
		case d.IsDir():
			info, err := d.Info()
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) && !held {
					return fs.SkipDir
				}
				return err
			}
			return out.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: p + "/", Mode: int64(info.Mode().Perm()), Format: tar.FormatPAX})
		case !d.Type().IsRegular():
			return nil
		}
		f, err := root.Open(p)
		if errors.Is(err, fs.ErrNotExist) && !held {
			return nil
		}
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		start, err := io.ReadAll(io.LimitReader(f, wholeFile+1))
		if err != nil {
			return err
		}
		size := int64(len(start))
		if size > wholeFile {
			size = max(size, info.Size())
		}
		return addFile(out, p, size, int64(info.Mode().Perm()), io.MultiReader(bytes.NewReader(start), f))
	})
}

func addFile(out *tar.Writer, name string, size, mode int64, content io.Reader) error {
	if err := out.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: mode, Format: tar.FormatPAX}); err != nil {
		return err
	}
	_, err := io.CopyN(out, content, size)
	return err
}

// limited fails the write that would go past left bytes.
type limited struct {
	w    io.Writer
	left int64
}

var errTooLarge = errors.New("the panel's state is larger than the 1 GiB a copy takes")

func (l *limited) Write(p []byte) (int, error) {
	if int64(len(p)) > l.left {
		return 0, errTooLarge
	}
	n, err := l.w.Write(p)
	l.left -= int64(n)
	return n, err
}
