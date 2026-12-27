package siteterminal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"sifruno/internal/securestate"
)

// fileName is the setting's file in the hub's folder; maxFileBytes bounds
// what a read takes from it.
const (
	fileName     = "setting.json"
	maxFileBytes = 1 << 10
)

// Setting is the switch as saved, with the revision a save must name.
// Revision 0 is one that was never saved: off.
type Setting struct {
	On       bool
	Revision uint64
}

// file is the setting on disk.
type file struct {
	Version  int    `json:"version"`
	Revision uint64 `json:"revision"`
	On       bool   `json:"on"`
}

var (
	// ErrStale: the setting was saved by someone else after the revision the
	// save named; nothing was changed.
	ErrStale = errors.New("siteterminal: the setting changed since it was read")
	// ErrUnreadable: the file is there but is not one this package wrote. No
	// terminal opens while it is so, and a save does not replace it.
	ErrUnreadable = errors.New("siteterminal: the saved setting could not be read")
)

// Path is the setting's file, for an admin's Technical details.
func (h *Hub) Path() string { return filepath.Join(h.dir, fileName) }

// read is the setting as saved now. Called with mu held.
func (h *Hub) read() (Setting, error) {
	path := h.Path()
	if err := securestate.CheckPath(path); err != nil {
		return Setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Setting{}, nil
	}
	if err != nil {
		return Setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return Setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return Setting{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v file
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return Setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return Setting{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Revision == 0 {
		return Setting{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Revision)
	}
	return Setting{On: v.On, Revision: v.Revision}, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/phplimits does. Called
// with mu held.
func (h *Hub) write(s Setting) error {
	raw, err := json.MarshalIndent(file{Version: 1, Revision: s.Revision, On: s.On}, "", "  ")
	if err != nil {
		return err
	}
	path := h.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(h.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = f.Chmod(0600)
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(h.dir)
	return nil
}

// syncDir makes the rename durable where the platform allows it.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
