//go:build linux

package sitefiles

import (
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// A copy copies names the user ticked in one folder of the home into
// another folder of the home that is there already, as the user. It walks
// what it copies as a compress does (compress_linux.go): the same first
// walk checks the bounds and read permission, reading no file's bytes, and
// the second walk, which must meet exactly the files and folders the first
// one planned, copies them.
//
// What it copies. Files, byte for byte, with their permission bits, and
// folders, with theirs, never a setuid, setgid or sticky bit, and never an
// owner or a modified time: the copies are new files of the user's.
//
// What it leaves out, counted in the answer and never read or made:
// symbolic links, devices, pipes and sockets, and names the file manager
// cannot show (ValidName, or a path past MaxDepth or MaxPathBytes from the
// home, where the name is or where its copy would go). A folder left out is
// not looked into.
//
// What refuses the whole copy, before anything is written: a folder in the
// home's LockedFolder, or LockedFolder ticked in the home (locked); either
// folder, or a ticked name, that is not there (not_found), is a link or is
// reached through one (is_link), or is a file (not_a_folder); a ticked name
// that the destination already has, as anything, a link included (exists:
// nothing is ever replaced); a file or folder to copy the user may not
// read, or a destination the user may not write (permission); more than
// the compress bounds (too_many, too_large); and less free room on the disk
// than the files take, a block for each, and a margin (no_space).
//
// A failure leaves nothing. The copies are written into a hidden folder
// (.sifruno-<random>.tmp, 0700) in the destination, each folder 0700 while
// it fills; the copies are then renamed into the destination, never over a
// name that appeared meanwhile (exists), and only then are the folders
// given their own permission bits, deepest first. Any failure (a file that
// cannot be read, the quota, a full disk, a name that appeared, the time
// limit) removes the hidden folder and every copy already renamed into
// place, and answers the error.
//
// Paths are opened one name at a time from a folder already held, each
// with O_NOFOLLOW, as everywhere in this package.

// copyBlock is the room a copy counts for each file and folder beside the
// files' bytes: one block of a usual filesystem (a file's last block is
// whole, a folder takes one).
const copyBlock = 4096

// copier writes a copy's second walk into the hidden folder.
type copier struct {
	hidden   int
	cacheKey string
	cacheFd  int
	top      []string // the ticked names copied, in the order made
	files    []string // every file copied, by its path in the hidden folder
	folders  []copiedFolder
}

// copiedFolder is a folder the copy made, by its path in the hidden folder
// (later in the destination), and the permission bits it takes at the end.
type copiedFolder struct {
	rel  string
	mode uint32
}

// placedName is a copy renamed into the destination: removed again, by its
// device and inode, if the copy fails after all.
type placedName struct {
	name     string
	dev, ino uint64
}

func (s *server) copyNames(r Request, names, to []string) error {
	// Validate refuses this already; kept so the copy never depends on it.
	if CopyLocked(r) {
		return s.fail(ErrLocked)
	}
	limits := compressLimits
	deadline := compressNow().Add(limits.time)
	src, code := s.folder(names, false)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(src)
	dest, code := s.folder(to, false)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(dest)
	if code := namesFree(dest, r.Names); code != "" {
		return s.fail(code)
	}
	if err := writable(dest); err != nil {
		return s.fail(errorCode(err))
	}
	newWalk := func(checking bool) *walk {
		// A name must fit where it is and where its copy goes.
		w := &walk{limits: limits, deadline: deadline, depth: max(len(names), len(to)), ticked: r.Names, checking: checking}
		if longest := max(len(r.Path), len(r.To)); longest > 0 {
			w.prefix = longest + 1
		}
		return w
	}
	check := newWalk(true)
	if code := check.run(src); code != "" {
		return s.fail(code)
	}
	need := check.result.Bytes + int64(check.result.Files+check.result.Folders)*copyBlock
	if code := compressRoom(dest, need); code != "" {
		return s.fail(code)
	}
	hiddenAt, hidden, code := hiddenFolder(dest)
	if code != "" {
		return s.fail(code)
	}
	c := &copier{hidden: hidden, cacheFd: -1}
	pack := newWalk(false)
	pack.plan, pack.copy = check.plan, c
	betweenWalks()
	code = pack.run(src)
	c.closeCache()
	if code == "" && len(pack.plan) != 0 {
		code = ErrChanged
	}
	if code == "" {
		// Only what this copy wrote: syncfs would flush every site on the
		// disk and fail on another site's writeback error.
		if err := c.sync(); err != nil {
			code = errorCode(err)
		}
	}
	if code == "" && !compressNow().Before(deadline) {
		code = ErrTimeLimit
	}
	var placed []placedName
	if code == "" {
		placed, code = c.place(dest)
	}
	if code == "" {
		if err := syncFolder(dest); err != nil {
			code = errorCode(err)
		}
	}
	if code == "" {
		code = c.setModes(dest)
	}
	unix.Close(hidden)
	if code != "" {
		for _, p := range placed {
			discardPlaced(dest, p)
		}
		discardTree(dest, hiddenAt)
		return s.fail(code)
	}
	// Empty now; a name a process of the user added meanwhile goes with it.
	discardTree(dest, hiddenAt)
	res := pack.result
	return answer(s.out, Answer{Copy: &CopyResult{Files: res.Files, Folders: res.Folders, Bytes: res.Bytes, Links: res.Links, Special: res.Special, Unusable: res.Unusable}})
}

// namesFree refuses a copy whose ticked names the destination already has,
// as anything at all, before anything is written.
func namesFree(dest int, names []string) string {
	for _, name := range names {
		var st unix.Stat_t
		err := unix.Fstatat(dest, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err == nil {
			return ErrExists
		}
		if !errors.Is(err, unix.ENOENT) {
			return errorCode(err)
		}
	}
	return ""
}

// put copies one folder (rel ends in a slash, src is nil) or file into the
// hidden folder, at rel, and counts it.
func (c *copier) put(w *walk, rel string, st *unix.Stat_t, src *os.File, version string) string {
	clean := strings.TrimSuffix(rel, "/")
	parent, name := path.Split(clean)
	dir, code := c.folderOf(strings.TrimSuffix(parent, "/"))
	if code != "" {
		return code
	}
	if parent == "" {
		c.top = append(c.top, name)
	}
	if src == nil {
		if err := unix.Mkdirat(dir, name, 0o700); err != nil {
			return errorCode(err)
		}
		c.folders = append(c.folders, copiedFolder{rel: clean, mode: st.Mode & 0o777})
		w.result.Folders++
		return ""
	}
	n, code := copyFile(dir, name, st, src, version, w.deadline)
	if code != "" {
		return code
	}
	c.files = append(c.files, clean)
	w.result.Files++
	w.result.Bytes += n
	return ""
}

// copyFile writes src, exactly its planned size and version, to a new file
// at name in dir, then gives it src's permission bits without setuid,
// setgid or sticky.
func copyFile(dir int, name string, st *unix.Stat_t, src *os.File, want string, deadline time.Time) (int64, string) {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return 0, errorCode(err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	out := &fileWriter{f: f}
	in := &packReader{r: io.LimitReader(src, st.Size), deadline: deadline}
	n, err := io.Copy(out, in)
	switch {
	case in.late:
		return 0, ErrTimeLimit
	case out.err != nil:
		return 0, errorCode(out.err)
	case in.err != nil:
		return 0, errorCode(in.err)
	case err != nil:
		return 0, errorCode(err)
	case n != st.Size:
		return 0, ErrChanged
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(src.Fd()), &after); err != nil {
		return 0, errorCode(err)
	}
	if version(&after) != want {
		return 0, ErrChanged
	}
	if err := unix.Fchmod(fd, st.Mode&0o777); err != nil {
		return 0, errorCode(err)
	}
	return n, ""
}

// folderOf opens the folder at rel in the hidden folder, one name at a time
// without following a link; the last one stays open for the next name,
// which is usually in the same folder.
func (c *copier) folderOf(rel string) (int, string) {
	if c.cacheFd >= 0 && c.cacheKey == rel {
		return c.cacheFd, ""
	}
	c.closeCache()
	fd, code := openUnder(c.hidden, rel)
	if code != "" {
		return -1, code
	}
	c.cacheFd, c.cacheKey = fd, rel
	return fd, ""
}

func (c *copier) closeCache() {
	if c.cacheFd >= 0 {
		unix.Close(c.cacheFd)
		c.cacheFd = -1
	}
}

// openUnder opens the folder at rel ("" is dir itself) under dir, one name
// at a time with O_NOFOLLOW, as O_PATH.
func openUnder(dir int, rel string) (int, string) {
	flags := unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(dir, ".", flags, 0)
	if err != nil {
		return -1, errorCode(err)
	}
	if rel == "" {
		return fd, ""
	}
	for _, name := range strings.Split(rel, "/") {
		next, err := unix.Openat(fd, name, flags, 0)
		if err != nil {
			code := classify(fd, name, err)
			unix.Close(fd)
			return -1, code
		}
		unix.Close(fd)
		fd = next
	}
	return fd, ""
}

// sync makes the files and folders the copy wrote in the hidden folder
// durable, files first, so a name is never renamed into the destination
// ahead of its bytes. Folders are reopened by path, without following a
// link, each time: the files are synced from several goroutines, which
// the cached folder cannot serve. A tree changed under it fails the copy.
func (c *copier) sync() error {
	err := syncPooled(c.files, func(rel string) error {
		parent, name := path.Split(rel)
		return c.withFolder(strings.TrimSuffix(parent, "/"), func(dir int) error { return syncFile(dir, name) })
	})
	for i := 0; err == nil && i < len(c.folders); i++ {
		err = c.withFolder(c.folders[i].rel, syncFolder)
	}
	if err == nil {
		err = syncFolder(c.hidden)
	}
	return err
}

func (c *copier) withFolder(rel string, do func(dir int) error) error {
	dir, code := openUnder(c.hidden, rel)
	if code != "" {
		return unix.EIO
	}
	defer unix.Close(dir)
	return do(dir)
}

// place renames each copied ticked name from the hidden folder into the
// destination, never over a name that is there, and returns those placed.
func (c *copier) place(dest int) ([]placedName, string) {
	var placed []placedName
	for _, name := range c.top {
		var st unix.Stat_t
		if err := unix.Fstatat(c.hidden, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return placed, errorCode(err)
		}
		if err := renameNoReplace(c.hidden, name, dest, name); err != nil {
			return placed, errorCode(err)
		}
		placed = append(placed, placedName{name: name, dev: st.Dev, ino: st.Ino})
	}
	return placed, ""
}

// setModes gives each copied folder, now in the destination, its own
// permission bits, deepest first, so that no folder is closed to the user
// before the folders in it are done.
func (c *copier) setModes(dest int) string {
	for i := len(c.folders) - 1; i >= 0; i-- {
		f := c.folders[i]
		parent, name := path.Split(f.rel)
		dir, code := openUnder(dest, strings.TrimSuffix(parent, "/"))
		if code != "" {
			return code
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(dir)
		if err != nil {
			return errorCode(err)
		}
		err = unix.Fchmod(fd, f.mode)
		unix.Close(fd)
		if err != nil {
			return errorCode(err)
		}
	}
	return ""
}

// discardPlaced removes a copy renamed into the destination, if the name
// is still that copy.
func discardPlaced(dest int, p placedName) {
	var st unix.Stat_t
	if unix.Fstatat(dest, p.name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Dev != p.dev || st.Ino != p.ino {
		return
	}
	discardTree(dest, p.name)
}

// discardTree removes a file, or a folder with everything in it, that the
// copy made, first opening every folder in it to the user (a copied folder
// may already have its own read-only bits). Nothing is followed.
func discardTree(dir int, name string) {
	var st unix.Stat_t
	if unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		unix.Unlinkat(dir, name, 0)
		return
	}
	openTree(dir, name, 0)
	removeTree(dir, name, 0, nil)
}

// openTree gives the folder at name in dir, and every folder in it, the
// bits 0700, so that removeTree can empty them.
func openTree(dir int, name string, depth int) {
	if depth >= maxDeleteDepth {
		return
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		// Not readable: open it to the user through a handle that needs no
		// permission, then try again once.
		if p, e := unix.Openat(dir, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0); e == nil {
			unix.Chmod("/proc/self/fd/"+strconv.Itoa(p), 0o700)
			unix.Close(p)
		}
		if fd, err = unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0); err != nil {
			return
		}
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	unix.Fchmod(fd, 0o700)
	for {
		batch, err := f.Readdirnames(256)
		for _, child := range batch {
			var st unix.Stat_t
			if unix.Fstatat(fd, child, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFDIR {
				openTree(fd, child, depth+1)
			}
		}
		if err != nil || len(batch) == 0 {
			return
		}
	}
}
