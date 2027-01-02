//go:build linux

package hostaccounts

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// findPath is GNU find, of the package xargs is in.
const findPath = "/usr/bin/find"

func (c *siteCopier) State(ctx context.Context, r record, set *wordPressLiveKept) (wordPressCopyFound, error) {
	return c.ask(ctx, r, wordPressLiveStateArgs(r, set))
}

// look is one find over a website's files, as its own user, that changes
// nothing. Without a word an error of find is one of ours.
func (c *siteCopier) look(ctx context.Context, r record, args []string) ([]byte, error) {
	if c.tools() != nil {
		return nil, ErrUnavailable
	}
	out, code, err := c.e.run(ctx, asSite(r, findPath, args))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 && code != 0 {
		return nil, ErrUnavailable
	}
	return out, nil
}

// inPublic is a path find printed, for a person.
func inPublic(r record, said string) string {
	return installDetail([]byte(strings.ReplaceAll(said, r.Account.PublicHTML, "public_html")))
}

func (c *siteCopier) Locked(ctx context.Context, r record) (string, error) {
	out, err := c.look(ctx, r, wordPressLiveLockedArgs(r.Account.PublicHTML))
	if err != nil {
		return "", err
	}
	said, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	// A folder it may not even read is an error of find that names it.
	return inPublic(r, said), nil
}

func (c *siteCopier) Linked(ctx context.Context, r record, folder string) (string, error) {
	if c.tools() != nil {
		return "", ErrUnavailable
	}
	var links bytes.Buffer
	capped := &cappedWriter{w: &links, max: maxUploadLinks}
	find := asSite(r, findPath, wordPressLiveLinkArgs(r.Account.PublicHTML, folder))
	find.stdout = capped
	out, code, err := c.e.run(ctx, find)
	if away := uploadLinkAway(links.String(), r.Account.PublicHTML+"/"+folder); away != "" {
		return inPublic(r, away), nil
	}
	// More links than are looked through, or a folder its own user may not
	// read: where they all lead is not known.
	if capped.over || err == nil && code != 0 {
		return inPublic(r, strings.TrimSpace(folder+" "+string(out))), nil
	}
	return "", err
}

func (c *siteCopier) Whole(ctx context.Context, r record) (uint64, error) {
	if c.tools() != nil {
		return 0, ErrUnavailable
	}
	out, code, err := c.e.run(ctx, asSite(r, duPath, []string{"--summarize", "--block-size=1", "--one-file-system", "--", r.Account.PublicHTML}))
	n, ok := readWordPressCopySize(out)
	if err != nil || code != 0 && code != 1 || !ok {
		return 0, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(out), Live: true}
	}
	return n, nil
}

func (c *siteCopier) Held(ctx context.Context, r record, left []string) (uint64, error) {
	if c.tools() != nil {
		return 0, ErrUnavailable
	}
	out, code, err := c.e.run(ctx, asSite(r, duPath, wordPressCopySizeArgs(r.Account.PublicHTML, left...)))
	n, ok := readWordPressCopySize(out)
	if err != nil || code != 0 && code != 1 || !ok {
		return 0, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(out)}
	}
	return n, nil
}

func (c *siteCopier) Freed(ctx context.Context, r record, keep []string) (uint64, error) {
	if c.tools() != nil {
		return 0, ErrUnavailable
	}
	blocks := &lineSum{}
	find := asSite(r, findPath, wordPressLiveFreedArgs(r.Account.PublicHTML, keep))
	find.stdout = blocks
	out, code, err := c.e.run(ctx, find)
	if err != nil || code != 0 || blocks.bad || blocks.n > 1<<50 {
		return 0, &WordPressCopyError{Reason: CopyFiles, Detail: installDetail(out), Live: true}
	}
	return (blocks.n + blocks.line) * 512, nil
}

// lineSum adds up the numbers it is given, one on a line.
type lineSum struct {
	n, line uint64
	bad     bool
}

func (s *lineSum) Write(p []byte) (int, error) {
	for _, c := range p {
		switch {
		case c == '\n':
			s.n, s.line = s.n+s.line, 0
		case c < '0' || c > '9' || s.line > 1<<50:
			s.bad = true
			return 0, ErrUnavailable
		default:
			s.line = s.line*10 + uint64(c-'0')
		}
	}
	return len(p), nil
}

func (c *siteCopier) Newer(ctx context.Context, r record, since time.Time, keep []string) (bool, error) {
	out, err := c.look(ctx, r, wordPressLiveNewerArgs(r.Account.PublicHTML, since, keep))
	return len(bytes.TrimSpace(out)) > 0, err
}

func (c *siteCopier) Clear(ctx context.Context, r record, keep []string) error {
	if c.tools() != nil {
		return ErrUnavailable
	}
	for _, args := range wordPressLiveClearArgs(r.Account.PublicHTML, keep) {
		out, code, err := c.e.run(ctx, asSite(r, findPath, args))
		if err != nil {
			return err
		}
		if code != 0 {
			return &WordPressCopyError{Reason: CopyClear, Detail: installDetail(out)}
		}
	}
	return nil
}

// wayBackFolder in the broker's backup folder holds what a website is put back
// with, beside its backup: root's alone, and in no staging folder, which the
// next backup operation empties.
const wayBackFolder = "live"

// wayBack opens the folder of an account's way back, nil when there is none.
func (c *siteCopier) wayBack(id string, create bool) (*os.File, error) {
	if !idPattern.MatchString(id) || c.e.prepare() != nil {
		return nil, ErrUnavailable
	}
	root, err := openRootDir(filepath.Join(c.e.dir, wayBackFolder))
	if err != nil {
		return nil, ErrUnavailable
	}
	defer root.Close()
	if create {
		if os.RemoveAll(filepath.Join(c.e.dir, wayBackFolder, id)) != nil || unix.Mkdirat(int(root.Fd()), id, 0700) != nil {
			return nil, ErrUnavailable
		}
	}
	d, err := openDirectoryAt(int(root.Fd()), id)
	if err != nil {
		if _, gone := os.Lstat(filepath.Join(c.e.dir, wayBackFolder, id)); os.IsNotExist(gone) && !create {
			return nil, nil
		}
		return nil, ErrUnavailable
	}
	if create && (c.e.chown(d, c.e.owner, c.e.owner) != nil || d.Chmod(0700) != nil) {
		d.Close()
		return nil, ErrUnavailable
	}
	return d, nil
}

const wayBackConfig = "wp-config.php"

func (c *siteCopier) KeepConfig(id string, config []byte) error {
	d, err := c.wayBack(id, true)
	if err != nil {
		return err
	}
	defer d.Close()
	if c.e.writePrivate(d, wayBackConfig, config, c.e.owner, c.e.owner, 0600) != nil || d.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *siteCopier) KeptConfig(id string) ([]byte, error) {
	d, err := c.wayBack(id, false)
	if err != nil || d == nil {
		return nil, err
	}
	defer d.Close()
	config, found, err := c.e.readPrivate(d, wayBackConfig)
	if err != nil || !found {
		return nil, err
	}
	return config, nil
}

func (c *siteCopier) KeepOwn(id string, files map[string][]byte) error {
	d, err := c.wayBack(id, false)
	if err != nil || d == nil {
		return ErrUnavailable
	}
	defer d.Close()
	for _, name := range wordPressLiveOwn {
		if data, had := files[name]; had && c.e.writePrivate(d, name, data, c.e.owner, c.e.owner, 0600) != nil {
			return ErrUnavailable
		}
	}
	if d.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *siteCopier) KeptOwn(id string) (map[string][]byte, error) {
	d, err := c.wayBack(id, false)
	if err != nil || d == nil {
		return nil, err
	}
	defer d.Close()
	files := map[string][]byte{}
	for _, name := range wordPressLiveOwn {
		data, found, err := c.e.readPrivate(d, name)
		if err != nil {
			return nil, err
		}
		if found {
			files[name] = append([]byte{}, data...)
		}
	}
	return files, nil
}

func (c *siteCopier) KeepDatabase(ctx context.Context, r record, db string, l backupLeftover) error {
	if c.tools() != nil {
		return ErrUnavailable
	}
	d, err := c.wayBack(r.Account.ID, false)
	if err != nil || d == nil {
		return ErrUnavailable
	}
	defer d.Close()
	stage, stagePath, err := c.siteStage(l.Op, r)
	if err != nil {
		return err
	}
	defer stage.Close()
	x := &exporter{dir: filepath.Join(c.e.dir, wayBackFolder), e: c.e, statement: c.x.statement}
	if err = x.dump(ctx, r, d, stage, stagePath, db, l.Users[db], &exportProgress{}); err != nil {
		return aboutLive(wordPressCopyStepFailed(CopyDump, err))
	}
	// The tables go next, so this one must be on the disk, not on its way.
	fd, err := unix.Openat(int(d.Fd()), dumpName(db), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrUnavailable
	}
	dump := os.NewFile(uintptr(fd), dumpName(db))
	defer dump.Close()
	if dump.Sync() != nil || d.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *siteCopier) KeptDatabase(id, db string) bool {
	info, err := os.Lstat(filepath.Join(c.e.dir, wayBackFolder, id, dumpName(db)))
	return err == nil && info.Mode().IsRegular()
}

func (c *siteCopier) LoadKept(ctx context.Context, r record, db string, l backupLeftover) error {
	if c.tools() != nil {
		return ErrUnavailable
	}
	gone := wayBackGone("database " + db)
	d, err := c.wayBack(r.Account.ID, false)
	if err != nil {
		return err
	}
	if d == nil {
		return gone
	}
	defer d.Close()
	fd, err := unix.Openat(int(d.Fd()), dumpName(db), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return gone
	}
	dump := os.NewFile(uintptr(fd), dumpName(db))
	defer dump.Close()
	stage, stagePath, err := c.siteStage(l.Op, r)
	if err != nil {
		return err
	}
	defer stage.Close()
	return c.e.loadDump(ctx, r, stage, stagePath, db, l.Users[db], io.Reader(dump), true)
}

// siteStage is an operation's staging folder that the website's group may
// enter, for the option file of the database tools.
func (c *siteCopier) siteStage(op string, r record) (*os.File, string, error) {
	if c.e.prepare() != nil {
		return nil, "", ErrUnavailable
	}
	stage, err := c.e.newStage(op)
	if err != nil {
		return nil, "", err
	}
	if c.e.chown(stage, c.e.owner, r.Account.GID) != nil || stage.Chmod(0750) != nil {
		stage.Close()
		return nil, "", ErrUnavailable
	}
	return stage, filepath.Join(c.e.stage, op), nil
}

func (c *siteCopier) DropWayBack(id string) error {
	if !idPattern.MatchString(id) {
		return ErrInvalid
	}
	// RemoveAll follows no link, and only root writes in there.
	if os.RemoveAll(filepath.Join(c.e.dir, wayBackFolder, id)) != nil {
		return ErrUnavailable
	}
	return nil
}

func (c *siteCopier) WaysBack() []string {
	entries, err := os.ReadDir(filepath.Join(c.e.dir, wayBackFolder))
	if err != nil {
		return nil
	}
	var ids []string
	for _, entry := range entries {
		if idPattern.MatchString(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	return ids
}
