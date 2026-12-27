package hostaccounts

import (
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// containerFiles is the folder <state>/apps, root's, 0700, with two
// kinds of files, root's, 0600: <account id>.json, the record of an app, and
// <account id>.env-<n>, the values of its environment. Each change of an app
// writes a file with the next number, so the app that ran before can go on
// with its own values when the new one does not work.
type containerFiles struct{ state string }

// Not "containers": SELinux's policy gives a new folder of that name below
// /var/lib the label of Podman's own files.
const containersFolder = "apps"

func (f containerFiles) folder() (*os.File, error) {
	state, err := openRootDir(f.state)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer state.Close()
	if err := unix.Mkdirat(int(state.Fd()), containersFolder, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, ErrUnavailable
	}
	dir, err := openDirectoryAt(int(state.Fd()), containersFolder)
	if err != nil {
		return nil, ErrUnavailable
	}
	if uid, _, mode, err := ownerOfHandle(dir); err != nil || uid != 0 || mode != 0o700 {
		dir.Close()
		return nil, ErrUnavailable
	}
	return dir, nil
}

func envName(id string, n uint64) string { return id + ".env-" + strconv.FormatUint(n, 10) }

func (f containerFiles) EnvFile(id string, n uint64) string {
	return f.state + "/" + containersFolder + "/" + envName(id, n)
}

func (f containerFiles) SaveEnv(id string, n uint64, values map[string]string) error {
	dir, err := f.folder()
	if err != nil || !idPattern.MatchString(id) {
		return ErrUnavailable
	}
	defer dir.Close()
	if saveIn(dir, envName(id, n), envFile(values)) != nil {
		return ErrUnavailable
	}
	return nil
}

func (f containerFiles) Env(id string, n uint64) (map[string]string, error) {
	dir, err := f.folder()
	if err != nil || !idPattern.MatchString(id) {
		return nil, ErrUnavailable
	}
	defer dir.Close()
	raw, _, found, err := readAt(dir, envName(id, n))
	if err != nil || !found {
		return nil, ErrUnavailable
	}
	return readEnvFile(raw), nil
}

// KeepEnv removes every file of values the account has but number n, and with
// n 0 its record too.
func (f containerFiles) KeepEnv(id string, n uint64) error {
	dir, err := f.folder()
	if err != nil || !idPattern.MatchString(id) {
		return ErrUnavailable
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil && !errors.Is(err, io.EOF) {
		return ErrUnavailable
	}
	remove := func(name string) error {
		if err := unix.Unlinkat(int(dir.Fd()), name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
			return ErrUnavailable
		}
		return nil
	}
	for _, name := range names {
		if strings.HasPrefix(name, id+".") && name != id+".json" && name != envName(id, n) {
			if err := remove(name); err != nil {
				return err
			}
		}
	}
	// The record last: while there is one, the broker's next start knows
	// that there is something to remove.
	if n == 0 {
		if err := errors.Join(dir.Sync(), remove(id+".json")); err != nil {
			return ErrUnavailable
		}
	}
	if dir.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}
