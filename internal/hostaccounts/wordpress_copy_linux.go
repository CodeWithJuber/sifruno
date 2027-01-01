//go:build linux

package hostaccounts

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	duPath         = "/usr/bin/du"
	mariadbDataDir = "/var/lib/mysql"
)

// siteCopier is the Linux wordPressCopier. WP-CLI, which loads the website's
// own PHP, runs in the website's slice (runSiteProgram). tar, du and the
// database tools are fixed programs and run as the website's user through the
// backup engine, as a backup's and a restore's do: a large copy does not take
// the source's visitors their processor time and memory limits.
type siteCopier struct {
	e *resticEngine
	// x dumps a database into the copy's own staging folder.
	x     *exporter
	homes string
	tools func() error
	// cli runs WP-CLI on a website as its user.
	cli func(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error)
	// disk tells two filesystems apart.
	disk func(dir string) (uint64, error)
}

func newSiteCopier(n *linuxSystem, e *resticEngine, homes string) *siteCopier {
	return &siteCopier{e: e, x: &exporter{dir: e.stage, e: e, tools: checkExportTools, statement: WordPressCopyDumpStatement}, homes: homes, tools: checkWordPressCopyTools, cli: n.copyCLI, disk: diskOf}
}

func checkWordPressCopyTools() error {
	for _, p := range []string{tarPath, duPath, lsPath, findPath} {
		if info, e := trustedFile(p, false); e != nil || info.Mode().Perm()&0001 == 0 {
			return ErrUnavailable
		}
	}
	return checkExportTools()
}

func diskOf(dir string) (uint64, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return 0, ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, ErrUnavailable
	}
	return uint64(st.Dev), nil
}

// copyCLI runs the pinned WP-CLI with the website's own LSPHP. PHP leaves
// function arguments out of its stack traces, so a database password is in
// none.
func (n *linuxSystem) copyCLI(ctx context.Context, r record, stdout, stderr io.Writer, args ...string) (int, error) {
	if n.webUID <= 0 || !r.Web.enabled() || !validDomain(r.Account.Domain) {
		return -1, ErrUnavailable
	}
	php := wpPHP(r.Web.PHPVersion)
	if info, e := trustedFile(php, false); e != nil || info.Mode().Perm()&0001 == 0 || checkWPCLI() != nil {
		return -1, ErrUnavailable
	}
	all := append([]string{"-d", "memory_limit=512M", "-d", "display_errors=stderr", "-d", "zend.exception_ignore_args=1"}, wpcliArgs(r, args...)...)
	return n.runSiteProgram(ctx, r, r.Account.PublicHTML, php, strings.NewReader(""), stdout, stderr, all...)
}

func (c *siteCopier) Ask(ctx context.Context, r record) (wordPressCopyFound, error) {
	return c.ask(ctx, r, wordPressCopyAskArgs(r))
}

func (c *siteCopier) Finish(ctx context.Context, r record, https bool) (wordPressCopyFound, error) {
	return c.ask(ctx, r, wordPressCopyFinishArgs(r.Account.Domain, https))
}

func (c *siteCopier) ask(ctx context.Context, r record, args []string) (wordPressCopyFound, error) {
	stdout, stderr := &cappedBuffer{max: maxWordPressCopySays}, &cappedBuffer{max: maxWordPressCopySays}
	code, err := c.cli(ctx, r, stdout, stderr, args...)
	if err != nil {
		return wordPressCopyFound{}, err
	}
	return readWordPressCopy(stdout.b, code, stderr.b)
}

func (c *siteCopier) Replace(ctx context.Context, r record, p wordPressCopyPass) (uint64, error) {
	stdout, stderr := &tailBuffer{}, &cappedBuffer{max: maxWordPressCopySays}
	code, err := c.cli(ctx, r, stdout, stderr, wordPressCopyPassArgs(r.Account.Domain, p)...)
	if err != nil {
		return 0, err
	}
	n, ok := readWordPressCopyCount(stdout.b)
	if code != 0 || !ok {
		return 0, &WordPressCopyError{Reason: CopyAddresses, Detail: wpcliError(stderr.b)}
	}
	return n, nil
}

// asSite is one fixed program as a website's user. It keeps little in memory:
// the bound is for a website that is made to grow it.
func asSite(r record, path string, args []string) backupCommand {
	return backupCommand{path: path, args: args, env: siteEnv(r), dir: "/", uid: r.Account.UID, gid: r.Account.GID, limit: WordPressCopyTimeout, memory: 1 << 30}
}

func (c *siteCopier) Measure(ctx context.Context, r record, db string) (files, database uint64, err error) {
	if c.tools() != nil || c.e.prepare() != nil {
		return 0, 0, ErrUnavailable
	}
	out, code, err := c.e.rootSQL(ctx, dbObjectsSQL(db))
	if err != nil || code != 0 {
		return 0, 0, ErrUnavailable
	}
	if kinds := strings.Fields(string(out)); len(kinds) > 0 {
		if kinds[0] == "missing" {
			return 0, 0, &WordPressCopyError{Reason: CopyDatabase}
		}
		return 0, 0, &WordPressCopyError{Reason: CopyObjects, Detail: objectWords(kinds)}
	}
	if database, err = c.number(ctx, databaseSizeSQL(db)); err != nil {
		return 0, 0, err
	}
	// du ends with 1 when it could not read a folder, and has counted the rest.
	out, code, err = c.e.run(ctx, asSite(r, duPath, wordPressCopySizeArgs(r.Account.PublicHTML)))
	files, ok := readWordPressCopySize(out)
	if err != nil || code != 0 && code != 1 || !ok {
		return 0, 0, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(out)}
	}
	return files, database, nil
}

// readWordPressCopySize reads du's one number.
func readWordPressCopySize(out []byte) (uint64, bool) {
	size := wordPressCopySizePattern.FindSubmatch(out)
	if size == nil {
		return 0, false
	}
	n, err := strconv.ParseUint(string(size[1]), 10, 64)
	return n, err == nil
}

// number is the one number a query answers.
func (c *siteCopier) number(ctx context.Context, sql string) (uint64, error) {
	out, code, err := c.e.rootSQL(ctx, sql)
	if err != nil || code != 0 {
		return 0, ErrUnavailable
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, ErrUnavailable
	}
	return n, nil
}

// Fits counts what each disk would get.
func (c *siteCopier) Fits(need wordPressCopyRoom) error {
	type disk struct {
		dir  string
		need uint64
	}
	disks := map[uint64]disk{}
	for _, part := range []disk{{c.homes, need.homes}, {mariadbDataDir, need.databases}, {c.e.stage, need.stage}, {c.e.dir, need.state}} {
		id, err := c.disk(part.dir)
		if err != nil {
			return err
		}
		d, ok := disks[id]
		if !ok {
			d.dir = part.dir
		}
		d.need += part.need
		disks[id] = d
	}
	for _, d := range disks {
		room, _, err := c.e.room(d.dir)
		if err != nil {
			return err
		}
		if d.need > room {
			return &WordPressCopyError{Reason: CopyServerSpace, Need: d.need, Free: room}
		}
	}
	return nil
}

// Empty: a copy never writes over anything, so the account it goes to must be
// a new one, whatever the caller says it is.
func (c *siteCopier) Empty(ctx context.Context, r record, db string) error {
	out, code, err := c.e.run(ctx, asSite(r, lsPath, []string{"-A", "--", r.Account.PublicHTML}))
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	if len(strings.TrimSpace(string(out))) != 0 {
		return &WordPressCopyError{Reason: CopyNotEmpty}
	}
	objects, code, err := c.e.rootSQL(ctx, dbObjectsSQL(db))
	if err != nil || code != 0 {
		return ErrUnavailable
	}
	tables, err := c.number(ctx, databaseTablesSQL(db))
	if err != nil {
		return err
	}
	if tables != 0 || len(strings.TrimSpace(string(objects))) != 0 {
		return &WordPressCopyError{Reason: CopyNotEmpty}
	}
	return nil
}

// Database dumps from's database as from's user, through a MariaDB user that
// may only read it, and loads the dump as to's user, through one that may write
// only to's; with replace, that one drops to's own tables and views first. The
// dump is root's (0600) in the staging folder; its group is the
// user's whose option file is in it at that moment, and changes in between.
func (c *siteCopier) Database(ctx context.Context, from, to record, fromDB, toDB string, replace func() error, l backupLeftover) error {
	if c.tools() != nil || c.e.prepare() != nil {
		return ErrUnavailable
	}
	stage, err := c.e.newStage(l.Op)
	if err != nil {
		return err
	}
	defer stage.Close()
	if unix.Mkdirat(int(stage.Fd()), "db", 0700) != nil {
		return ErrUnavailable
	}
	dumps, err := openDirectoryAt(int(stage.Fd()), "db")
	if err != nil {
		return ErrUnavailable
	}
	defer dumps.Close()
	path := filepath.Join(c.e.stage, l.Op)
	if c.e.chown(stage, c.e.owner, from.Account.GID) != nil || stage.Chmod(0750) != nil {
		return ErrUnavailable
	}
	if err = c.x.dump(ctx, from, dumps, stage, path, fromDB, l.Users[fromDB], &exportProgress{}); err != nil {
		return wordPressCopyStepFailed(CopyDump, err)
	}
	if c.e.chown(stage, c.e.owner, to.Account.GID) != nil {
		return ErrUnavailable
	}
	if replace != nil {
		if err = replace(); err != nil {
			return err
		}
	}
	if err = c.e.loadDatabase(ctx, to, stage, path, toDB, fromDB, l.Users[toDB], replace != nil); err != nil {
		return wordPressCopyStepFailed(CopyLoad, err)
	}
	return nil
}

// wordPressCopyStepFailed is a backup step's failure as the copy's. A dump
// that MariaDB ended at the statement limit is CopySlowDump: a table stayed
// locked, or took that long to read.
func wordPressCopyStepFailed(reason string, err error) error {
	failed, ok := err.(*BackupError)
	if !ok {
		return err
	}
	switch {
	case failed.Step == "space":
		reason = CopyServerSpace
	case reason == CopyDump && strings.Contains(failed.Detail, "max_statement_time exceeded"):
		reason = CopySlowDump
	}
	return &WordPressCopyError{Reason: reason, Detail: failed.Detail}
}

// Files reads public_html as from's user and writes it as to's, through a
// pipe: no process can do both. What from's user puts into the stream, tar
// writes with to's rights.
func (c *siteCopier) Files(ctx context.Context, from, to record, left ...string) (bool, error) {
	if c.tools() != nil {
		return false, ErrUnavailable
	}
	room, _, err := c.e.room(c.homes)
	if err != nil {
		return false, err
	}
	out, in, err := os.Pipe()
	if err != nil {
		return false, ErrUnavailable
	}
	type end struct {
		said []byte
		code int
		err  error
	}
	unpacked := make(chan end, 1)
	unpack := asSite(to, tarPath, wordPressCopyUnpackArgs(to.Account.PublicHTML))
	unpack.stdin = out
	go func() {
		said, code, err := c.e.run(ctx, unpack)
		// A reader that is gone ends the other tar too.
		out.Close()
		unpacked <- end{said, code, err}
	}()
	pack := asSite(from, tarPath, wordPressCopyPackArgs(from.Account.PublicHTML, left...))
	capped := &cappedWriter{w: in, max: room}
	pack.stdout = capped
	said, code, err := c.e.run(ctx, pack)
	in.Close()
	put := <-unpacked
	switch {
	case ctx.Err() != nil:
		return false, ErrUnavailable
	case capped.over:
		return false, &WordPressCopyError{Reason: CopyServerSpace, Need: capped.n, Free: room}
	case put.err != nil || put.code != 0:
		return false, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(put.said)}
	// 1 is a file that changed while tar read it: visitors go on using the
	// website.
	case err != nil || code != 0 && code != 1:
		return false, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(said)}
	}
	return strings.Contains(string(said), ": Warning: Cannot "), nil
}
