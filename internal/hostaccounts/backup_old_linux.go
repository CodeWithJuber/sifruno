//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	"sifruno/internal/sitesource"
)

// oldSnapshots reads every snapshot Sifruno made in the storage.
func (e *resticEngine) oldSnapshots(ctx context.Context, t BackupTarget) ([]byte, error) {
	if e.prepare() != nil {
		return nil, ErrUnavailable
	}
	stdout := &boundedBuffer{max: maxOldSnapshotsList}
	out, code, err := e.restic(ctx, t, knownHosts, backupListTimeout, stdout, oldSnapshotsArgs()...)
	if err != nil || code != 0 {
		return nil, backupFailed("snapshot", out)
	}
	return stdout.b, nil
}

func (e *resticEngine) OldWebsites(ctx context.Context, t BackupTarget, here []string) ([]OldWebsite, error) {
	out, err := e.oldSnapshots(ctx, t)
	if err != nil {
		return nil, err
	}
	return parseOldSnapshots(out, here)
}

// adoptConfig points a former account's staged wp-config.php at the
// database here, while the staging folder is still root's alone. The user
// it names here is the account's own on that database, with every privilege
// on it, the one of the same name first; finishConfig gives that user the
// password the file holds once everything is in place. A file the broker
// cannot read, or that names another database, stays as it is.
func (e *resticEngine) adoptConfig(ctx context.Context, r record, others []string, files *os.File, old *oldBackup) (string, siteConfig, error) {
	for _, folder := range []string{"public_html", ""} {
		dir := files
		if folder != "" {
			d, err := openDirectoryAt(int(files.Fd()), folder)
			if err != nil {
				continue
			}
			defer d.Close()
			dir = d
		}
		data, found, err := readConfig(dir)
		if err != nil {
			return "", siteConfig{}, err
		}
		if !found {
			continue
		}
		c, err := sitesource.ParseWPConfig(data)
		clear(data)
		if err != nil {
			return ConfigUnread, siteConfig{}, nil
		}
		config, ok := oldConfig(c, old)
		if !ok {
			return ConfigUnread, siteConfig{}, nil
		}
		if config.user, config.hash, err = e.databaseUser(ctx, r, others, config.db, c.User); err != nil {
			return "", siteConfig{}, err
		}
		if config.user == "" {
			return "", siteConfig{}, &BackupError{Step: "database", Detail: "The website has no database user that signs in with a password and has every privilege on " + config.db + ", which the backup's WordPress needs. Give one of its database users every privilege on " + config.db + ", then restore again."}
		}
		if err := rewriteStagedWPConfig(dir, config.db, config.user); err != nil {
			return "", siteConfig{}, &BackupError{Step: "restore", Detail: "The backup's wp-config.php could not be pointed at the database here."}
		}
		return ConfigWordPress, config, nil
	}
	return ConfigNone, siteConfig{}, nil
}

// readConfig reads a staged wp-config.php, a plain file of at most 256 KiB;
// one of another kind counts as not there.
func readConfig(dir *os.File) ([]byte, bool, error) {
	const most = 256 << 10
	fd, err := unix.Openat(int(dir.Fd()), "wp-config.php", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), "wp-config.php")
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false, ErrUnavailable
	}
	if !info.Mode().IsRegular() || info.Size() > most {
		return nil, false, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, most))
	if err != nil {
		return nil, false, ErrUnavailable
	}
	return data, true, nil
}

// databaseUser picks the account's own database user with every privilege
// on db that signs in with one password only: the one of this name first.
func (e *resticEngine) databaseUser(ctx context.Context, r record, others []string, db, name string) (user, hash string, err error) {
	out, code, err := e.rootSQL(ctx, exportUsersSQL(r.Account.Username))
	if err != nil || code != 0 {
		return "", "", backupFailed("database", out)
	}
	users, ok := parseExportUsers(out, r.Account.Username, others, []string{db})
	if !ok {
		return "", "", &BackupError{Step: "database", Detail: "The database users of this website could not be read."}
	}
	owners := objectOwners(users, db, objectKinds)
	if i := slices.Index(owners, name); i > 0 {
		owners[0], owners[i] = owners[i], owners[0]
	}
	for _, owner := range owners {
		out, code, err := e.rootSQL(ctx, userSignInSQL(owner))
		if err != nil || code != 0 {
			return "", "", backupFailed("database", out)
		}
		if hash, ok := soleNativeHash(out); ok {
			return owner, hash, nil
		}
	}
	return "", "", nil
}

const restoredBut = "The files and databases were restored, but "

// finishConfig gives the user wp-config.php names the password the file
// holds, by its hash: the website here signs in as it did on the old
// server. The user is the account's own.
func (e *resticEngine) finishConfig(ctx context.Context, c siteConfig) error {
	if !validDatabaseName(c.user) || !nativeHashPattern.MatchString(c.hash) || !nativeHashPattern.MatchString(c.password) {
		return ErrUnavailable
	}
	if c.hash == c.password {
		return nil
	}
	out, code, err := e.rootSQL(ctx, replacePasswordSQL(c.user, c.hash, c.password))
	if err != nil || code != 0 || strings.TrimSpace(string(out)) != changedMark {
		return &BackupError{Step: "config", Detail: restoredBut + "the database user " + c.user + " could not be given the password in the backup's wp-config.php, so the website cannot reach its database. Set that user's password under Databases to the one in wp-config.php."}
	}
	return nil
}
