//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// readObjects reads the definitions of a database's views, triggers,
// routines and events as root, in the order a restore makes them. It
// refuses a database a backup could not bring back whole.
func (e *resticEngine) readObjects(ctx context.Context, db string) ([]databaseObject, error) {
	listed := &boundedBuffer{max: 1 << 20}
	out, code, err := e.rootSQLInto(ctx, listed, rootSQLArgs(), listObjectsSQL(db))
	if err != nil || code != 0 {
		return nil, backupFailed("database", out)
	}
	items, err := parseObjectList(listed.b, db)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	// The client doubles a byte at most, to escape it.
	shown := &boundedBuffer{max: 2 * maxObjectsBytes}
	out, code, err = e.rootSQLInto(ctx, shown, showObjectsArgs(), showObjectsSQL(db, items))
	if shown.full {
		return nil, &BackupError{Step: "database", Detail: "The views, triggers, routines and events in the database " + db + " are larger than " + byteSize(maxObjectsBytes) + " together, the most a backup takes of one database."}
	}
	if err != nil || code != 0 {
		return nil, backupFailed("database", out)
	}
	objects, err := parseObjects(shown.b, db, items)
	if err != nil {
		return nil, err
	}
	return orderObjects(db, objects)
}

// rootSQLInto is rootSQL with the answer in stdout; what it returns is what
// the client said went wrong.
func (e *resticEngine) rootSQLInto(ctx context.Context, stdout io.Writer, args []string, sql string) ([]byte, int, error) {
	return e.run(ctx, backupCommand{path: mariadbPath, args: args, env: []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + e.dir}, dir: e.dir, stdin: strings.NewReader(sql), stdout: stdout, limit: time.Minute})
}

// stagedObject is one database whose objects a restore will make, the
// account's own database user that will own them, and those that file lacks
// because their database's old name could not be changed in them.
type stagedObject struct {
	db, owner, hash string
	file            []byte
	left            []string
}

// stagedObjects reads the staged objects files and picks, for each
// database, the user that makes them. It changes nothing: a database with
// no such user, or a server that lets only an administrator make triggers
// and functions or lacks an event's time zone, is refused here. A backup
// without such a file, made before Sifruno kept them or of tables alone, has
// none to make.
func (e *resticEngine) stagedObjects(ctx context.Context, r record, others []string, stage *os.File, dbs []string, old *oldBackup) ([]stagedObject, error) {
	staged := []stagedObject{}
	for _, db := range dbs {
		file, found, err := readStaged(stage, objectsName(old.name(db)), maxObjectsFile)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		kinds, ok := objectsFileKinds(file)
		if !ok {
			return nil, &BackupError{Step: "objects", Detail: "This version of Sifruno cannot read how the backup keeps the views, triggers, routines and events of the database " + db + ", so nothing was restored. A newer version probably made it: update Sifruno, then restore again."}
		}
		if contains(kinds, "trigger") || contains(kinds, "function") {
			out, code, err := e.rootSQL(ctx, functionPolicySQL)
			if err != nil || code != 0 {
				return nil, backupFailed("objects", out)
			}
			if strings.TrimSpace(string(out)) != "everyone" {
				return nil, &BackupError{Step: "objects", Detail: "The database " + db + " has triggers or stored functions, and MariaDB on this server lets only an administrator make those, because it writes a binary log, so nothing was restored. Set log_bin_trust_function_creators=1 in MariaDB's configuration, or turn its binary log off, then restore again."}
			}
		}
		file, zones, left := objectsHere(file, old.renamed())
		if len(zones) > 0 {
			out, code, err := e.rootSQL(ctx, unknownZonesSQL(zones))
			if err != nil || code != 0 {
				return nil, backupFailed("objects", out)
			}
			unknown, _, _ := strings.Cut(string(out), "\n")
			for _, z := range zones {
				if z.zone == unknown {
					return nil, &BackupError{Step: "objects", Detail: "The " + z.event + " runs in the time zone " + z.zone + ", which MariaDB on this server does not know, so nothing was restored. Its time zone tables may be empty: as root, run mariadb-tzinfo-to-sql /usr/share/zoneinfo | mariadb mysql, then restore again."}
				}
			}
		}
		out, code, err := e.rootSQL(ctx, exportUsersSQL(r.Account.Username))
		if err != nil || code != 0 {
			return nil, backupFailed("objects", out)
		}
		users, ok := parseExportUsers(out, r.Account.Username, others, []string{db})
		if !ok {
			return nil, &BackupError{Step: "objects", Detail: "The database users of this website could not be read, so nothing was restored."}
		}
		s := stagedObject{db: db, file: file, left: left}
		for _, user := range objectOwners(users, db, kinds) {
			out, code, err := e.rootSQL(ctx, userSignInSQL(user))
			if err != nil || code != 0 {
				return nil, backupFailed("objects", out)
			}
			if hash, ok := soleNativeHash(out); ok {
				s.owner, s.hash = user, hash
				break
			}
		}
		if s.owner == "" {
			return nil, &BackupError{Step: "objects", Detail: "The backup of the database " + db + " has " + objectWords(kinds) + ", and no database user of this website that signs in with a password may make those there, so nothing was restored. Give one of the website's database users every privilege on " + db + ", then restore again."}
		}
		staged = append(staged, s)
	}
	return staged, nil
}

// readStaged reads one regular file of at most max bytes from the staged
// dump folder.
func readStaged(stage *os.File, name string, max int64) ([]byte, bool, error) {
	dumps, err := openDirectoryAt(int(stage.Fd()), "db")
	if err != nil {
		return nil, false, ErrUnavailable
	}
	defer dumps.Close()
	fd, err := unix.Openat(int(dumps.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, false, ErrUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(b)) > max {
		return nil, false, ErrUnavailable
	}
	return b, true, nil
}

// makeObjects makes one database's views, triggers, routines and events,
// the client running as the site user and signed in as the account's own
// database user: MariaDB records that user as their DEFINER and lets it
// make nothing it could not make itself. For that the user gets a second,
// random password beside its own, taken away again as soon as the client
// ends; the leftover names it in case the broker stops in between.
func (e *resticEngine) makeObjects(ctx context.Context, r record, stage *os.File, stagePath string, o stagedObject, l backupLeftover) error {
	if !idPattern.MatchString(l.secret) || l.SignIn != nativePasswordHash(l.secret) || !validDatabaseName(o.owner) {
		return ErrUnavailable
	}
	cnf := "client-objects-" + o.db + ".cnf"
	if e.writePrivate(stage, cnf, restoreClientConfig(o.owner, l.secret), e.owner, r.Account.GID, 0440) != nil {
		return ErrUnavailable
	}
	defer unix.Unlinkat(int(stage.Fd()), cnf, 0)
	defer e.removeSignIns(context.WithoutCancel(ctx), l.SignIn)
	out, code, err := e.rootSQL(ctx, addSignInSQL(o.owner, o.hash, l.SignIn))
	if err != nil || code != 0 {
		return backupFailed("objects", out)
	}
	if strings.TrimSpace(string(out)) != changedMark {
		return &BackupError{Step: "objects", Detail: "The tables of the database " + o.db + " were restored, but not its views, triggers, routines and events: the password of its database user " + o.owner + " was changed at the same moment. Restore the database again."}
	}
	out, code, err = e.run(ctx, backupCommand{path: mariadbPath, args: importArgs(stagePath+"/"+cnf, o.db), env: siteEnv(r), dir: r.Account.Home, stdin: bytes.NewReader(o.file), uid: r.Account.UID, gid: r.Account.GID, limit: backupTimeout})
	if err != nil || code != 0 {
		return &BackupError{Step: "objects", Detail: notAllObjects(o.db) + o.leftOut() + objectsFailure(o.file, out, l.secret)}
	}
	if len(o.left) > 0 {
		return &BackupError{Step: "objects", Detail: strings.TrimSpace(notAllObjects(o.db) + o.leftOut())}
	}
	return nil
}

func notAllObjects(db string) string {
	return "The tables of the database " + db + " were restored, but not all of its views, triggers, routines and events. "
}

// leftOut names what the file lacks, and says what to do about it.
func (o stagedObject) leftOut() string {
	const why = " left out: the old database's name is used there in a way Sifruno cannot change to the new one. "
	const how = " by hand, signed in as the website's database user. "
	switch n := len(o.left); n {
	case 0:
		return ""
	case 1:
		return "The " + o.left[0] + " was" + why + "Make it" + how
	default:
		return fmt.Sprintf("The %s and %d more were", o.left[0], n-1) + why + "Make them" + how
	}
}

// removeSignIns takes the temporary password off every user that has it.
// It runs on its own short limit, as dropRestoreUser does.
func (e *resticEngine) removeSignIns(ctx context.Context, signIn string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, code, err := e.rootSQL(ctx, temporarySignInsSQL(signIn))
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	users, err := parseTemporarySignIns(out)
	if err != nil {
		return ErrUnavailable
	}
	failed := false
	for user, hash := range users {
		if _, code, err := e.rootSQL(ctx, removeSignInSQL(user, hash, signIn)); err != nil || code != 0 {
			failed = true
		}
	}
	if failed {
		return ErrUnavailable
	}
	return nil
}
