package hostaccounts

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/mailcopy"
)

// How the mail of an old mailbox comes here: rsync as root on this side, over
// the migration's SSH connection, and as the old account on the other, as for
// a website's files (migrate.go). The old server is only read. The mail out of
// a backup file is on this server's disk already (mailfile_linux.go).

// oldMailbox is one mailbox on the old server: the account that has it, by
// its name there, and that account's home.
type oldMailbox struct{ user, home, domain, name string }

// Why the old mail did not come. What ssh or rsync say is a MigrationError.
var (
	errMailTooLong = errors.New("the old server's list of the mailbox is too long")
	errMailRoom    = errors.New("this server has no room for the old mail")
	errMailMore    = errors.New("the old server sent more than it had listed")
	errMailTime    = errors.New("the old server took too long")
)

const (
	// mailListTimeout bounds the listing of one mailbox; the largest takes a
	// minute or two.
	mailListTimeout = 10 * time.Minute
	// maxMailRsyncMemory bounds rsync's memory on this side, which grows with
	// the names the old server sends: 500,000 of them took 82 MiB.
	maxMailRsyncMemory = 512 << 20
)

// from is rsync's program on the old server, run as the account, and the
// mailbox's folder. The account may have a name that this server gives to
// none (senderPath).
func (o oldMailbox) from(host string) (sender, source string, ok bool) {
	source = o.home + "/mail/" + o.domain + "/" + o.name
	if !cpsource.UserPattern.MatchString(o.user) || path.Base(o.home) != o.user || !cpsource.ValidDomain(o.domain) || !validMailboxName(o.name) ||
		path.Clean(source) != source || !path.IsAbs(source) || !resticSafeArgumentSet.MatchString(source) || !validMigrationHost(host) {
		return "", "", false
	}
	return sourceRunuserPath + " -u " + o.user + " -- " + sourceRsyncPath, host + ":" + source + "/", true
}

// mailListArgs lists the mailbox in the form internal/mailcopy reads.
func mailListArgs(rsh, host string, o oldMailbox) ([]string, bool) {
	sender, source, ok := o.from(host)
	if !ok {
		return nil, false
	}
	return []string{"--rsh=" + rsh, "--rsync-path=" + sender, "--list-only", "-r", "-8", "--one-file-system", "--exclude=tmp", "--timeout=300", "--", source}, true
}

// mailFetchArgs brings the files that the list round names, each with a NUL
// after it, into dest: regular files alone, readable for the program, and
// none larger than the mail server takes.
func mailFetchArgs(rsh, host string, o oldMailbox, round, dest string) ([]string, bool) {
	sender, source, ok := o.from(host)
	if !ok || !mailCopyStagePattern.MatchString(round) || !mailCopyStagePattern.MatchString(dest) {
		return nil, false
	}
	return []string{"--rsh=" + rsh, "--rsync-path=" + sender, "-t", "--no-links", "--no-specials", "--no-devices", "--chmod=D755,F644",
		"--max-size=" + strconv.Itoa(mailcopy.MaxMessageBytes), "--from0", "--files-from=" + round, "--timeout=300", "--", source, dest + "/"}, true
}

// ListMail writes rsync's listing of the mailbox to list, which is a file in
// the folder dir, and stops at mailcopy.MaxListBytes. It is not whole when a
// message moved or went while rsync listed (exit 24): one that only moved is
// in the next listing. One that is short for another reason is none.
func (m *migrator) ListMail(ctx context.Context, rec migrationRecord, o oldMailbox, list io.Writer, dir string, limit time.Duration) (whole bool, err error) {
	if rec.Via == ViaMailFile {
		return true, m.listUnpacked(ctx, rec, o, list, limit)
	}
	capped := &cappedWriter{w: list, max: mailcopy.MaxListBytes}
	out, code, err := m.mailRsync(ctx, rec, dir, 0, limit, capped, func(rsh string) ([]string, bool) { return mailListArgs(rsh, rec.Host, o) })
	switch {
	case capped.over:
		return false, errMailTooLong
	case err != nil:
		return false, err
	case code != 0 && code != 24:
		return false, sshFailure("fetch", out)
	}
	return code == 0, nil
}

// FetchMail brings a round's files into dest, which are bytes together. What
// came is whole also after an error, since rsync gives a file its name last.
func (m *migrator) FetchMail(ctx context.Context, rec migrationRecord, o oldMailbox, round, dest string, bytes uint64, limit time.Duration) error {
	// Once here and once in the mail server's own files.
	avail, total, _, err := m.e.space(dest)
	if err != nil {
		return ErrUnavailable
	}
	if roomLeft(avail, total) < 2*bytes+64<<20 {
		return errMailRoom
	}
	if rec.Via == ViaMailFile {
		return m.fetchUnpacked(ctx, rec, o, round, dest, limit)
	}
	out, code, err := m.mailRsync(ctx, rec, dest, bytes+bytes/4+128<<20, limit, nil, func(rsh string) ([]string, bool) { return mailFetchArgs(rsh, rec.Host, o, round, dest) })
	switch {
	case err != nil:
		return err
	// 23 and 24: a message was read, moved or deleted meanwhile, or the
	// account may not read it.
	case code != 0 && code != 23 && code != 24:
		return sshFailure("fetch", out)
	}
	return nil
}

// mailRsync runs rsync over the migration's connection. It is stopped when
// limit is over, when the disk comes to what this server keeps free, or when
// dir holds more than most (0: not counted): what the old server says of its
// files does not bind it.
func (m *migrator) mailRsync(ctx context.Context, rec migrationRecord, dir string, most uint64, limit time.Duration, stdout io.Writer, args func(rsh string) ([]string, bool)) ([]byte, int, error) {
	if m.tools() != nil {
		return nil, -1, ErrUnavailable
	}
	d, err := m.folder(rec.ID)
	if err != nil {
		return nil, -1, err
	}
	d.Close()
	rsh, ok := migrateRsh(filepath.Join(m.dir, rec.ID), rec.Port)
	if !ok {
		return nil, -1, ErrInvalid
	}
	list, ok := args(rsh)
	if !ok {
		return nil, -1, ErrInvalid
	}
	command := backupCommand{path: rsyncPath, args: list, env: append(m.env(), "TZ=UTC"), dir: "/", stdout: stdout, limit: limit, memory: maxMailRsyncMemory}

	running, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		tick := time.NewTicker(mailWatch)
		defer tick.Stop()
		for {
			select {
			case <-running.Done():
				return
			case <-tick.C:
			}
			if avail, total, _, err := m.e.space(dir); err == nil && roomLeft(avail, total) == 0 {
				stop(errMailRoom)
			} else if most > 0 && diskUse(dir) > most {
				stop(errMailMore)
			}
		}
	}()
	began := time.Now()
	out, code, err := m.e.run(running, command)
	stop(nil)
	<-watched
	switch cause := context.Cause(running); {
	case cause == errMailRoom || cause == errMailMore:
		return nil, -1, cause
	case ctx.Err() != nil:
		return nil, -1, ErrUnavailable
	case err != nil && time.Since(began) >= limit:
		return nil, -1, errMailTime
	}
	return out, code, err
}

// mailWatch is how often a running rsync is looked after.
const mailWatch = 2 * time.Second

// diskUse is what the files below dir take, without following a link.
func diskUse(dir string) (used uint64) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // renamed or removed meanwhile
		}
		if info, err := d.Info(); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				used += uint64(st.Blocks) * 512
			}
		}
		return nil
	})
	return used
}
