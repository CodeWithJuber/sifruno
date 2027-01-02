//go:build linux

package sitefiles

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// trash_linux.go does the trash's operations (trash.go). Everything is
// opened one name at a time from a folder already held, each with
// O_NOFOLLOW, as everywhere in this package; an item moves in and out with
// one rename, never over a name that is there, so a failure loses nothing.

var trashNow = time.Now

// Bounds on one operation's work; tests lower them.
var (
	// trashScanNames is how many names of the trash folder are read.
	trashScanNames = 20000
	maxTrashItems  = MaxTrashItems
	// sweepBudget bounds the removal of old items inside another
	// operation, which has its own caller waiting; purgeBudget a purge or
	// an empty, well within the broker's two minutes.
	sweepBudget = removeBounds{20000, 5 * time.Second}
	purgeBudget = removeBounds{500000, 45 * time.Second}
	// sizeBudget bounds adding up a folder's size.
	sizeBudget = removeBounds{100000, 5 * time.Second}
)

type removeBounds struct {
	entries int
	time    time.Duration
}

// budget is what is left of a removeBounds; nil bounds nothing.
type budget struct {
	entries int
	until   time.Time
}

func (b removeBounds) start() *budget { return &budget{b.entries, time.Now().Add(b.time)} }

// take counts one name and reports whether there was room for it.
func (b *budget) take() bool {
	if b == nil {
		return true
	}
	if b.entries <= 0 || !time.Now().Before(b.until) {
		return false
	}
	b.entries--
	return true
}

// errSpent is removeTree's answer when its budget ran out; it is never an
// answer's code.
const errSpent = "spent"

const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// trashDir opens the trash folder, making it when make is set. It answers
// fd -1 and no code when there is none. Something else at its name (a file,
// a link) is trash_blocked and left alone.
func (s *server) trashDir(make bool) (int, string) {
	if make {
		if err := unix.Mkdirat(s.home, TrashFolder, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, errorCode(err)
		}
	}
	fd, err := unix.Openat(s.home, TrashFolder, dirFlags, 0)
	switch {
	case errors.Is(err, unix.ENOENT) && !make:
		return -1, ""
	case errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
		return -1, ErrTrashBlocked
	case err != nil:
		return -1, errorCode(err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || int(st.Uid) != os.Getuid() {
		unix.Close(fd)
		return -1, ErrTrashBlocked
	}
	// Private to the website's user, whatever was done to it meanwhile.
	if st.Mode&0o7777 != 0o700 {
		if err := unix.Fchmod(fd, 0o700); err != nil {
			unix.Close(fd)
			return -1, errorCode(err)
		}
	}
	return fd, ""
}

// names reads at most trashScanNames names of the folder at fd, which stays
// open, and says whether there were more.
func names(fd int) ([]string, bool, error) {
	dup, err := unix.Openat(fd, ".", dirFlags, 0)
	if err != nil {
		return nil, false, err
	}
	f := os.NewFile(uintptr(dup), "trash")
	defer f.Close()
	var all []string
	for {
		batch, err := f.Readdirnames(512)
		all = append(all, batch...)
		if len(all) > trashScanNames {
			return all[:trashScanNames], true, nil
		}
		if errors.Is(err, io.EOF) || (err == nil && len(batch) == 0) {
			return all, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}

// goneName is the name an item's folder takes while it is removed, so that
// it is not listed or put back half removed: its ID with "x" for the first
// digit, no longer than the name it had.
func goneName(id string) string { return "x" + id[1:] }

func isGone(name string) bool {
	return len(name) > 1 && name[0] == 'x' && TrashID("1"+name[1:])
}

func itemTime(id string) time.Time {
	sec, _ := strconv.ParseInt(id[:10], 10, 64)
	return time.Unix(sec, 0).UTC()
}

// sweep removes what is older than the trash keeps, and finishes removals
// that ran out of time. It answers nothing: the operation it runs inside
// goes on whatever happens here.
func (s *server) sweep() {
	trash, code := s.trashDir(false)
	if code != "" || trash < 0 {
		return
	}
	defer unix.Close(trash)
	all, _, err := names(trash)
	if err != nil {
		return
	}
	b := sweepBudget.start()
	now := trashNow()
	for _, name := range all {
		switch {
		case isGone(name):
			if removeAny(trash, name, b) == errSpent {
				return
			}
		case TrashID(name) && now.Sub(itemTime(name)) > trashKeep:
			if removeItem(trash, name, b) == errSpent {
				return
			}
		case TrashID(name) && now.Sub(itemTime(name)) > time.Hour:
			// A move stopped before its rename leaves a folder with no
			// data in it; a recent one may be a move still running.
			dropEmptyItem(trash, name)
		}
	}
}

func dropEmptyItem(trash int, id string) {
	item, err := unix.Openat(trash, id, dirFlags, 0)
	if err != nil {
		return
	}
	defer unix.Close(item)
	var st unix.Stat_t
	if err := unix.Fstatat(item, trashData, &st, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return
	}
	unix.Unlinkat(item, trashInfo, 0)
	unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
}

// removeItem removes the item id of the trash at fd: "" when it is gone,
// errSpent when the budget ran out first (a later sweep or empty finishes
// it), or why it could not be removed, and then it is listed again.
func removeItem(trash int, id string, b *budget) string {
	name := goneName(id)
	if err := renameNoReplace(trash, id, trash, name); err != nil {
		name = id
	}
	// What was moved there goes first: if it cannot, its record is still
	// there and the item is listed again.
	code := ""
	item, err := unix.Openat(trash, name, dirFlags, 0)
	if err == nil {
		code = removeAny(item, trashData, b)
		unix.Close(item)
	}
	if code == "" {
		code = removeAny(trash, name, b)
	}
	if code != "" && code != errSpent && name != id {
		renameNoReplace(trash, name, trash, id)
	}
	return code
}

// removeAny removes a file, a link itself or a folder with all in it.
func removeAny(parent int, name string, b *budget) string {
	var st unix.Stat_t
	if err := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return ""
		}
		return errorCode(err)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		return removeTree(parent, name, 0, b)
	}
	if !b.take() {
		return errSpent
	}
	if err := unix.Unlinkat(parent, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
		return errorCode(err)
	}
	return ""
}

// sizeOf adds up the bytes of the files at name, without following a link,
// within sizeBudget; partial says it stopped before the end.
func sizeOf(parent int, name string, st *unix.Stat_t) (int64, bool) {
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		return min(st.Size, maxTrashSize), false
	case unix.S_IFDIR:
	default:
		return 0, false
	}
	var total int64
	partial := false
	b := sizeBudget.start()
	var walk func(parent int, name string, depth int)
	walk = func(parent int, name string, depth int) {
		fd, err := unix.Openat(parent, name, dirFlags, 0)
		if err != nil || depth >= maxDeleteDepth {
			partial = true
			if err == nil {
				unix.Close(fd)
			}
			return
		}
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		for {
			batch, err := f.Readdirnames(256)
			for _, child := range batch {
				if !b.take() {
					partial = true
					return
				}
				var st unix.Stat_t
				if unix.Fstatat(fd, child, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
					continue
				}
				switch st.Mode & unix.S_IFMT {
				case unix.S_IFREG:
					// A sparse file may claim any size; the sum stays bounded.
					total += min(st.Size, maxTrashSize-total)
				case unix.S_IFDIR:
					walk(fd, child, depth+1)
				}
			}
			if errors.Is(err, io.EOF) || (err == nil && len(batch) == 0) {
				return
			}
			if err != nil {
				partial = true
				return
			}
		}
	}
	walk(parent, name, 0)
	return total, partial
}

// moveToTrash renames the name at names into a new item of the trash. The
// record of where it was is written first, so anything that fails (a full
// quota, no room for the record, a rename to another filesystem) leaves the
// name where it was.
func (s *server) moveToTrash(path []string) error {
	dir, name, code := s.parent(path)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(dir)
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return s.fail(errorCode(err))
	}
	e := entry(name, &st)
	trash, code := s.trashDir(true)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(trash)
	all, more, err := names(trash)
	if err != nil {
		return s.fail(errorCode(err))
	}
	items := 0
	for _, n := range all {
		if TrashID(n) {
			items++
		}
	}
	if more || items >= maxTrashItems {
		return s.fail(ErrTrashFull)
	}
	size, partial := sizeOf(dir, name, &st)
	line, err := EncodeLine(trashRecord{Path: strings.Join(path, "/"), Type: e.Type, Size: size, Partial: partial})
	if err != nil || len(line) > maxTrashInfo {
		return s.fail(ErrFailed)
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return s.fail(ErrFailed)
	}
	id := strconv.FormatInt(trashNow().Unix(), 10) + "-" + hex.EncodeToString(random[:])
	if !TrashID(id) {
		return s.fail(ErrFailed)
	}
	if err := unix.Mkdirat(trash, id, 0o700); err != nil {
		return s.fail(errorCode(err))
	}
	item, err := unix.Openat(trash, id, dirFlags, 0)
	if err != nil {
		unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
		return s.fail(errorCode(err))
	}
	defer unix.Close(item)
	err = writeRecord(item, line)
	if err == nil {
		err = renameNoReplace(dir, name, item, trashData)
	}
	if err != nil {
		unix.Unlinkat(item, trashInfo, 0)
		unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
		return s.fail(errorCode(err))
	}
	return s.done(e)
}

func writeRecord(item int, line []byte) error {
	fd, err := unix.Openat(item, trashInfo, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), trashInfo)
	defer f.Close()
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Sync()
}

// readItem reads the item id of the trash at fd: its folder, open, and what
// it records; ok false when it is not an item the trash can use.
func readItem(trash int, id string) (int, TrashItem, bool) {
	item, err := unix.Openat(trash, id, dirFlags, 0)
	if err != nil {
		return -1, TrashItem{}, false
	}
	drop := func() (int, TrashItem, bool) { unix.Close(item); return -1, TrashItem{}, false }
	// O_NONBLOCK keeps a named pipe from holding the open.
	fd, err := unix.Openat(item, trashInfo, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return drop()
	}
	f := os.NewFile(uintptr(fd), trashInfo)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size > maxTrashInfo {
		return drop()
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTrashInfo+1))
	var r trashRecord
	if err != nil || len(data) > maxTrashInfo || decodeStrict(data, &r) != nil {
		return drop()
	}
	var held unix.Stat_t
	if unix.Fstatat(item, trashData, &held, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return drop()
	}
	// The type is what is there, not what the record says.
	i := TrashItem{ID: id, Path: r.Path, Type: entry(trashData, &held).Type, Size: r.Size, Partial: r.Partial, Deleted: itemTime(id).Format(time.RFC3339)}
	// Only a folder's size comes from the record, as it was added up when
	// the folder was moved.
	switch held.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
	case unix.S_IFREG:
		i.Size, i.Partial = min(held.Size, maxTrashSize), false
	default:
		i.Size, i.Partial = 0, false
	}
	if !validTrashItem(i) {
		return drop()
	}
	return item, i, true
}

func (s *server) answerTrash(a TrashAnswer) error { return answer(s.out, Answer{Trash: &a}) }

func (s *server) listTrash() error {
	trash, code := s.trashDir(false)
	if code != "" {
		return s.fail(code)
	}
	var a TrashAnswer
	if trash < 0 {
		return s.answerTrash(a)
	}
	defer unix.Close(trash)
	all, more, err := names(trash)
	if err != nil {
		return s.fail(errorCode(err))
	}
	a.Truncated = more
	// Newest first: an ID starts with its time.
	slices.Sort(all)
	slices.Reverse(all)
	for _, name := range all {
		if isGone(name) {
			continue
		}
		if !TrashID(name) {
			a.Skipped++
			continue
		}
		item, i, ok := readItem(trash, name)
		if !ok {
			a.Skipped++
			continue
		}
		unix.Close(item)
		if len(a.Items) == maxTrashItems {
			a.Truncated = true
			break
		}
		a.Items = append(a.Items, i)
	}
	return s.answerTrash(a)
}

// makeParents opens the folder that holds path's last name, making the
// folders that are missing; undo removes those it made.
func (s *server) makeParents(path []string) (int, func(), string) {
	var made [][]string
	undo := func() {
		for i := len(made) - 1; i >= 0; i-- {
			if dir, name, code := s.parent(made[i]); code == "" {
				unix.Unlinkat(dir, name, unix.AT_REMOVEDIR)
				unix.Close(dir)
			}
		}
	}
	for i := 1; i < len(path); i++ {
		dir, name, code := s.parent(path[:i])
		if code != "" {
			undo()
			return -1, nil, code
		}
		err := unix.Mkdirat(dir, name, 0o755)
		unix.Close(dir)
		switch {
		case err == nil:
			made = append(made, path[:i])
		case !errors.Is(err, unix.EEXIST):
			undo()
			return -1, nil, errorCode(err)
		}
	}
	dir, code := s.folder(path[:len(path)-1], false)
	if code != "" {
		undo()
		return -1, nil, code
	}
	return dir, undo, ""
}

func (s *server) restoreTrash(id string) error {
	trash, code := s.trashDir(false)
	if code != "" {
		return s.fail(code)
	}
	if trash < 0 {
		return s.fail(ErrNotFound)
	}
	defer unix.Close(trash)
	item, i, ok := readItem(trash, id)
	if !ok {
		return s.fail(ErrNotFound)
	}
	defer unix.Close(item)
	path, _ := SplitPath(i.Path)
	dir, undo, code := s.makeParents(path)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(dir)
	if err := renameNoReplace(item, trashData, dir, path[len(path)-1]); err != nil {
		undo()
		return s.fail(errorCode(err))
	}
	unix.Unlinkat(item, trashInfo, 0)
	unix.Unlinkat(trash, id, unix.AT_REMOVEDIR)
	return s.answerTrash(TrashAnswer{Items: []TrashItem{i}})
}

func (s *server) purgeTrash(id string) error {
	trash, code := s.trashDir(false)
	if code != "" {
		return s.fail(code)
	}
	if trash < 0 {
		return s.fail(ErrNotFound)
	}
	defer unix.Close(trash)
	var st unix.Stat_t
	if err := unix.Fstatat(trash, id, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return s.fail(errorCode(err))
	}
	switch code := removeItem(trash, id, purgeBudget.start()); code {
	case "":
		return s.answerTrash(TrashAnswer{})
	case errSpent:
		return s.answerTrash(TrashAnswer{Left: 1})
	default:
		return s.fail(code)
	}
}

// emptyTrash removes everything in the trash folder, what is not an item
// too. What it cannot remove, or has no time for, it counts as left.
func (s *server) emptyTrash() error {
	trash, code := s.trashDir(false)
	if code != "" {
		return s.fail(code)
	}
	if trash < 0 {
		return s.answerTrash(TrashAnswer{})
	}
	defer unix.Close(trash)
	all, _, err := names(trash)
	if err != nil {
		return s.fail(errorCode(err))
	}
	b := purgeBudget.start()
	for _, name := range all {
		var code string
		if TrashID(name) {
			code = removeItem(trash, name, b)
		} else {
			code = removeAny(trash, name, b)
		}
		if code == errSpent {
			break
		}
	}
	rest, _, err := names(trash)
	if err != nil {
		return s.fail(errorCode(err))
	}
	return s.answerTrash(TrashAnswer{Left: len(rest)})
}
