package resetmail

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

const (
	fileName     = "password.json"
	maxFileBytes = 1 << 10
)

var (
	// ErrStale: another admin saved after the revision the save named;
	// nothing was changed.
	ErrStale = errors.New("resetmail: the setting changed since it was read")
	// ErrUnreadable: the file is there but is not one this package wrote. No
	// link is sent while it is so, and a save does not replace it.
	ErrUnreadable = errors.New("resetmail: the saved setting could not be read")
)

// setting is the switch; revision 0 is one that was never saved: off.
type setting struct {
	Version  int    `json:"version"`
	Enabled  bool   `json:"enabled"`
	Revision uint64 `json:"revision"`
}

// Path is the setting's file, for an admin's Technical details.
func (s *Sender) Path() string { return filepath.Join(s.dir, fileName) }

// read is the setting as saved now. Called with s.mu held.
func (s *Sender) read() (setting, error) {
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return setting{}, nil
	}
	if err != nil {
		return setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if len(raw) > maxFileBytes {
		return setting{}, fmt.Errorf("%w: larger than %d bytes", ErrUnreadable, maxFileBytes)
	}
	var v setting
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&v); err != nil {
		return setting{}, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if d.More() {
		return setting{}, fmt.Errorf("%w: more than one JSON value", ErrUnreadable)
	}
	if v.Version != 1 || v.Revision == 0 {
		return setting{}, fmt.Errorf("%w: version %d, revision %d", ErrUnreadable, v.Version, v.Revision)
	}
	return v, nil
}

// write replaces the file atomically: a new 0600 file in the same folder,
// synced, then renamed over the old one, as internal/cronmail does. Called
// with s.mu held.
func (s *Sender) write(v setting) error {
	v.Version = 1
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	path := s.Path()
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, fileName+".tmp-"+hex.EncodeToString(suffix))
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
	if runtime.GOOS != "windows" { // the rename is durable once the folder is synced
		if d, err := os.Open(s.dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
