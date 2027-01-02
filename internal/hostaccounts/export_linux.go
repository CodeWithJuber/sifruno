//go:build linux

package hostaccounts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/sitefiles"
)

// exporter is the Linux exportEngine. Its root effects, each on handles:
//   - <state>/export (root 0700) and one folder per account in it (root
//     0700), made with mkdirat under root-owned parents; the dumps and the
//     file are created there with O_EXCL and O_NOFOLLOW, root 0600;
//   - each database is checked as root (it exists and holds tables and rows
//     only, as for a backup), then dumped by mariadb-dump running as the
//     site's user through a temporary MariaDB user that may only read it,
//     whose option file sits in a staging folder only the site's group may
//     enter; the dump comes back on a pipe, so the site's user never
//     writes into the broker's folder;
//   - the database users' hashes and grants are read as root from mysql.user
//     and mysql.db, the account's prefix only;
//   - the home is read through an os.Root (links are written as links and
//     never followed out of it), only entries the account's user owns;
//   - the certificate and key are read from the site's TLS folder (root
//     0700, files root 0600), and only when the leaf is the one the record
//     names.
//
// Nothing runs through a shell, and nothing is written into a home.
type exporter struct {
	dir    string
	e      *resticEngine
	tlsDir string
	// prepare makes dir; uidOf reads an entry's owner. Fields, so a test
	// that is not root can run the engine on scratch folders.
	prepare func() error
	uidOf   func(fs.FileInfo) (int, bool)
	tools   func() error
	// statement bounds each statement of a dump, a lock wait included; zero
	// for none (exportDumpArgs).
	statement time.Duration
}

func newExporter(stateDir string, e *resticEngine, tlsDir string) *exporter {
	x := &exporter{dir: stateDir + "/export", e: e, tlsDir: tlsDir, uidOf: statUID, tools: checkExportTools}
	x.prepare = func() error {
		if authority(filepath.Dir(x.dir)) != nil {
			return ErrUnavailable
		}
		return ensureOwnDir(filepath.Dir(x.dir), filepath.Base(x.dir), 0700)
	}
	return x
}

func statUID(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// checkExportTools accepts the database tools only as regular root-owned
// executables, as checkBackupTools does.
func checkExportTools() error {
	for _, p := range []string{mariadbPath, mariadbDumpPath} {
		if info, e := trustedFile(p, false); e != nil || info.Mode().Perm()&0001 == 0 {
			return ErrUnavailable
		}
	}
	return nil
}

// folder opens the account's export folder; fresh removes what was there
// and makes it again.
func (x *exporter) folder(id string, fresh bool) (*os.File, error) {
	if !idPattern.MatchString(id) || x.prepare() != nil {
		return nil, ErrUnavailable
	}
	parent, err := openRootDir(x.dir)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer parent.Close()
	if fresh {
		if os.RemoveAll(filepath.Join(x.dir, id)) != nil || unix.Mkdirat(int(parent.Fd()), id, 0700) != nil {
			return nil, ErrUnavailable
		}
	}
	d, err := openDirectoryAt(int(parent.Fd()), id)
	if err != nil {
		return nil, ErrUnavailable
	}
	if fresh && (x.e.chown(d, x.e.owner, x.e.owner) != nil || d.Chmod(0700) != nil) {
		d.Close()
		return nil, ErrUnavailable
	}
	if uid, _, mode, err := ownerOfHandle(d); err != nil || uid != x.e.owner || mode != 0700 {
		d.Close()
		return nil, ErrUnavailable
	}
	return d, nil
}

func dumpName(db string) string { return db + ".sql" }

func (x *exporter) Dumps(ctx context.Context, job exportJob, l backupLeftover, p *exportProgress) ([]cpsource.DatabaseUser, error) {
	r := job.Record
	if x.tools() != nil || x.e.prepare() != nil {
		return nil, ErrUnavailable
	}
	for _, db := range job.Databases {
		out, code, err := x.e.rootSQL(ctx, dbObjectsSQL(db))
		if err != nil || code != 0 {
			return nil, backupFailed("database", out)
		}
		if kinds := strings.Fields(string(out)); len(kinds) > 0 {
			if kinds[0] == "missing" {
				return nil, &BackupError{Step: "database", Detail: "The database " + db + " does not exist."}
			}
			return nil, &BackupError{Step: "database", Detail: "The database " + db + " has " + objectWords(kinds) + ", which run as a named MariaDB user. The export carries tables and their rows only, so this database cannot be exported yet. If the website does not use them, remove them, then export again."}
		}
	}
	out, code, err := x.e.rootSQL(ctx, exportUsersSQL(r.Account.Username))
	if err != nil || code != 0 {
		return nil, backupFailed("database", out)
	}
	users, ok := parseExportUsers(out, r.Account.Username, job.Others, job.Databases)
	if !ok {
		return nil, &BackupError{Step: "database", Detail: "The database users of this website could not be read."}
	}
	folder, err := x.folder(r.Account.ID, true)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	stage, err := x.e.newStage(l.Op)
	if err != nil {
		return nil, err
	}
	defer stage.Close()
	// Only the site's group may enter the staging folder: its option files
	// are the group's to read, one at a time.
	if x.e.chown(stage, x.e.owner, r.Account.GID) != nil || stage.Chmod(0750) != nil {
		return nil, ErrUnavailable
	}
	stagePath := filepath.Join(x.e.stage, l.Op)
	for _, db := range job.Databases {
		if err := x.dump(ctx, r, folder, stage, stagePath, db, l.Users[db], p); err != nil {
			return nil, err
		}
	}
	return users, nil
}

// dump writes one database's dump into the export folder. mariadb-dump runs
// as the site's user with the temporary user's option file; its output
// comes to the broker on a pipe and is capped at the free space beyond the
// margin, and at maxDumpBytes.
func (x *exporter) dump(ctx context.Context, r record, folder, stage *os.File, stagePath, db, user string, p *exportProgress) error {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ErrUnavailable
	}
	password := hex.EncodeToString(b[:])
	if !restoreUserPattern.MatchString(user) || !restoreSecretPattern.MatchString(password) {
		return ErrUnavailable
	}
	cnf := "client-" + db + ".cnf"
	if x.e.writePrivate(stage, cnf, restoreClientConfig(user, password), x.e.owner, r.Account.GID, 0440) != nil {
		return ErrUnavailable
	}
	defer unix.Unlinkat(int(stage.Fd()), cnf, 0)
	defer x.e.dropRestoreUser(user)
	if out, code, err := x.e.rootSQL(ctx, createDumpUserSQL(db, user, password)); err != nil || code != 0 {
		return backupFailed("dump", out, password)
	}
	room, margin, err := x.e.room(x.dir)
	if err != nil {
		return err
	}
	if room == 0 {
		return &BackupError{Step: "space", Detail: "The server has less than " + byteSize(margin) + " of disk free, which must stay free for the server itself, so the database " + db + " was not dumped. Free up disk space on the server, then try again."}
	}
	limit := min(room, maxDumpBytes)
	fd, err := unix.Openat(int(folder.Fd()), dumpName(db), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), dumpName(db))
	capped := &cappedWriter{w: countingWriter{w: f, p: p}, max: limit}
	out, code, err := x.e.run(ctx, backupCommand{path: mariadbDumpPath, args: exportDumpArgs(stagePath+"/"+cnf, db, x.statement), env: siteEnv(r), dir: r.Account.Home, stdout: capped, uid: r.Account.UID, gid: r.Account.GID, limit: exportTimeout})
	if closeErr := f.Close(); err == nil && closeErr != nil {
		err = closeErr
	}
	switch {
	case capped.over && limit == maxDumpBytes:
		return &BackupError{Step: "dump", Detail: "The dump of the database " + db + " grew past " + byteSize(maxDumpBytes) + ", the most an export takes of one database, so it was stopped."}
	case capped.over:
		return &BackupError{Step: "space", Detail: "The dump of the database " + db + " would have left less than " + byteSize(margin) + " of disk free on the server, so it was stopped. Free up disk space on the server, then try again."}
	case err != nil || code != 0:
		return backupFailed("dump", out, password)
	}
	return nil
}

// certificate reads the site's live chain and key, only when the chain's
// leaf is the certificate the record names.
func (x *exporter) certificate(r record) (chain, key []byte, err error) {
	if authority(filepath.Dir(x.tlsDir)) != nil {
		return nil, nil, ErrUnavailable
	}
	parent, err := openRootDir(filepath.Dir(x.tlsDir))
	if err != nil {
		return nil, nil, ErrUnavailable
	}
	defer parent.Close()
	var dirs []*os.File
	defer func() {
		for _, d := range dirs {
			d.Close()
		}
	}()
	at := parent
	for _, name := range []string{filepath.Base(x.tlsDir), siteName(r.Account.ID)} {
		d, err := openDirectoryAt(int(at.Fd()), name)
		if err != nil {
			return nil, nil, ErrUnavailable
		}
		dirs = append(dirs, d)
		if uid, _, mode, err := ownerOfHandle(d); err != nil || uid != 0 || mode&0077 != 0 {
			return nil, nil, ErrUnavailable
		}
		at = d
	}
	chain, cmeta, cfound, err := readAt(at, siteCertFile)
	if err != nil || !cfound || cmeta.uid != 0 || cmeta.mode != 0600 {
		return nil, nil, ErrUnavailable
	}
	key, kmeta, kfound, err := readAt(at, siteKeyFile)
	if err != nil || !kfound || kmeta.uid != 0 || kmeta.mode != 0600 {
		return nil, nil, ErrUnavailable
	}
	leaf, _ := pem.Decode(chain)
	if leaf == nil || leaf.Type != "CERTIFICATE" {
		return nil, nil, ErrUnavailable
	}
	if sum := sha256.Sum256(leaf.Bytes); hex.EncodeToString(sum[:]) != r.TLS.Fingerprint {
		return nil, nil, ErrUnavailable
	}
	return chain, key, nil
}

func (x *exporter) Archive(ctx context.Context, job exportJob, users []cpsource.DatabaseUser, p *exportProgress) (int64, bool, error) {
	r := job.Record
	folder, err := x.folder(r.Account.ID, len(job.Databases) == 0)
	if err != nil {
		return 0, false, err
	}
	defer folder.Close()
	var chain, key []byte
	if job.IncludeKey && r.TLS.Fingerprint != "" {
		if chain, key, err = x.certificate(r); err != nil {
			return 0, false, &BackupError{Step: "certificate", Detail: "The website's certificate could not be read as the server keeps it, so the export was stopped. Try again without the certificate; the new host can make one."}
		}
	}
	home, err := os.OpenRoot(r.Account.Home)
	if err != nil {
		logFailure("export", r.Account.ID, "open the home folder", err)
		return 0, false, &BackupError{Step: "files", Detail: "The website's home folder could not be opened, so nothing was exported."}
	}
	defer home.Close()
	if info, err := home.Stat("."); err != nil || !info.IsDir() {
		return 0, false, ErrUnavailable
	} else if uid, ok := x.uidOf(info); !ok || uid != r.Account.UID {
		return 0, false, ErrConflict
	}
	dbs := make([]cpmove.ExportDatabase, 0, len(job.Databases))
	for _, db := range job.Databases {
		fd, err := unix.Openat(int(folder.Fd()), dumpName(db), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return 0, false, ErrUnavailable
		}
		f := os.NewFile(uintptr(fd), dumpName(db))
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return 0, false, ErrUnavailable
		}
		dbs = append(dbs, cpmove.ExportDatabase{Name: db, Size: info.Size(), Dump: f})
	}
	room, margin, err := x.e.room(x.dir)
	if err != nil {
		return 0, false, err
	}
	if room == 0 {
		return 0, false, &BackupError{Step: "space", Detail: "The server has less than " + byteSize(margin) + " of disk free, which must stay free for the server itself, so the website was not exported. Free up disk space on the server, then try again."}
	}
	limit := min(room, uint64(maxExportBytes))
	name := exportName(r.Account.Username)
	part := name + ".part"
	fd, err := unix.Openat(int(folder.Fd()), part, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return 0, false, ErrUnavailable
	}
	out := os.NewFile(uintptr(fd), part)
	capped := &cappedWriter{w: countingWriter{w: out, p: p}, max: limit}
	uid := r.Account.UID
	err = cpmove.Write(ctx, capped, cpmove.Export{
		User: r.Account.Username, Domain: r.Account.Domain, Aliases: job.Aliases, PHP: r.Web.PHPVersion,
		Home: home.FS(),
		Owned: func(name string, info fs.FileInfo) bool {
			// Not the image of an app in a container nor the cron jobs'
			// last runs, as in a backup; nor the trash, which is what the
			// website's people deleted and would not expect to hand over.
			owner, ok := x.uidOf(info)
			return ok && owner == uid && name != containerFolder && name != cronRunsFolder && name != sitefiles.TrashFolder
		},
		Databases: dbs, Users: users, Cron: exportCron(job.Cron),
		CertificatePEM: chain, KeyPEM: key, Now: job.Now,
	})
	if err == nil {
		err = out.Sync()
	}
	var size int64
	if err == nil {
		var info os.FileInfo
		if info, err = out.Stat(); err == nil {
			size = info.Size()
		}
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	switch {
	case capped.over && limit == uint64(maxExportBytes):
		return 0, false, &BackupError{Step: "size", Detail: "The website's backup file grew past " + byteSize(maxExportBytes) + ", the most a move into Sifruno takes, so it was stopped. Make the website smaller (old backups, caches, logs in its home), then try again."}
	case capped.over:
		return 0, false, &BackupError{Step: "space", Detail: "The website's backup file would have left less than " + byteSize(margin) + " of disk free on the server, so it was stopped. Free up disk space on the server, then try again."}
	case ctx.Err() != nil:
		return 0, false, &BackupError{Step: "time", Detail: "The export took longer than two hours, so it was stopped. Make the website smaller, then try again."}
	case errors.Is(err, cpmove.ErrExport):
		logFailure("export", r.Account.ID, "read the website's files", err)
		return 0, false, &BackupError{Step: "files", Detail: "A file of the website changed while it was read (it shrank, or stopped being a plain file of the site's own), so the export was stopped. Try again when the site is quieter."}
	case err != nil:
		logFailure("export", r.Account.ID, "write the file", err)
		return 0, false, &BackupError{Step: "files", Detail: "The website's files could not all be read, so the export was stopped. Try again; if it fails again, the server's log has more."}
	}
	if unix.Renameat(int(folder.Fd()), part, int(folder.Fd()), name) != nil || folder.Sync() != nil {
		return 0, false, ErrUnavailable
	}
	// The dumps are in the file now.
	for _, db := range job.Databases {
		_ = unix.Unlinkat(int(folder.Fd()), dumpName(db), 0)
	}
	return size, chain != nil, nil
}

func (x *exporter) Open(id, name string) (io.ReadCloser, int64, error) {
	if !exportNamePattern.MatchString(name) {
		return nil, 0, ErrInvalid
	}
	folder, err := x.folder(id, false)
	if err != nil {
		return nil, 0, err
	}
	defer folder.Close()
	fd, err := unix.Openat(int(folder.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, 0, ErrNotFound
	}
	f := os.NewFile(uintptr(fd), name)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, 0, ErrUnavailable
	}
	return f, info.Size(), nil
}

// Remove removes the account's folder. RemoveAll removes relative to each
// opened folder and never follows a link.
func (x *exporter) Remove(id string) error {
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	if err := os.RemoveAll(filepath.Join(x.dir, id)); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (x *exporter) Folders() ([]string, error) {
	entries, err := os.ReadDir(x.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	var ids []string
	for _, e := range entries {
		if idPattern.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}
