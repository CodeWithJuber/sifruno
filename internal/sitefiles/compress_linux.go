//go:build linux

package sitefiles

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// A compress packs a folder of the home, or names the user ticked in one
// folder, into a new .zip in the folder that holds them, as the user, with
// Go's standard library only (archive/zip).
//
// What it packs. Files, deflated, and folders, each with its own
// permission bits and modified time, never a setuid, setgid or sticky bit
// and never an owner. The names in the .zip are relative to the folder
// packed: a folder's own contents are at the top of its .zip, and ticked
// names are at the top of theirs, so extract's new folder named after the
// .zip holds them as they were. Names in each folder are packed sorted.
//
// What it leaves out, counted in the answer and never read: symbolic
// links, devices, pipes and sockets; the home's LockedFolder when it is
// ticked; and names the file manager cannot show (ValidName, or a folder
// or file past MaxDepth or MaxPathBytes from the home), as a list skips
// them. A folder left out is not looked into. A change to what was
// checked for packing invalidates the archive.
//
// What refuses the whole compress, before anything is written: a folder in
// the home's LockedFolder (locked); a folder, or a ticked name, that is
// not there (not_found), is a link or is reached through one (is_link), or
// a folder to pack that is a file (not_a_folder); a .zip name that is
// taken, by anything, a link included (exists); a folder to pack or a file
// in it the user may not read, or a folder the .zip goes in the user may
// not write (permission); more names, more bytes or longer names than
// compressLimits allow (too_many, too_large); and less free room on the
// disk, for the user, than the files take, the zip's own records and a
// margin (no_space). A first walk checks all of this, reading no file's
// bytes; a second walk packs, with the same rules and bounds, so a folder
// that grew in between is refused the same way.
//
// A failure leaves nothing. The .zip is written to a hidden file
// (.sifruno-<random>.tmp, 0600) in the folder it goes in, which no walk
// reads (the walks skip its device and inode), synced, then renamed to the
// .zip's name, never over a name that appeared meanwhile (exists). Any
// failure while packing (a file that cannot be read, the quota, a full
// disk) removes the hidden file and answers the error, and so does a
// compress still packing after compressLimits.time (time_limit), which
// stops well before the broker ends the helper with no chance to remove
// anything. The .zip stays 0600, private to the website's user: an archive
// of a site holds its configuration and passwords, and the user changes
// its permissions with the file manager if they want it served.
//
// Paths are opened one name at a time from a folder already held, each
// with O_NOFOLLOW, as everywhere in this package.

// compressBounds are the bounds a compress applies; tests lower them.
type compressBounds struct {
	entries int           // names read, those left out included
	bytes   int64         // the files packed
	names   int64         // bytes of the names read, each its path in the folder packed and one more
	time    time.Duration // from the start until the zip is packed
}

var compressLimits = compressBounds{entries: MaxCompressEntries, bytes: MaxCompressBytes, names: maxZipDirectoryBytes, time: CompressTime}

// betweenWalks is a test seam: it runs after the first walk, once the
// hidden file is made, before the second.
var betweenWalks = func() {}
var compressNow = time.Now

// zipEntryBytes bounds what one entry adds to a zip beside its name, which
// it holds twice: a local header of 30 bytes, a data descriptor of at most
// 24, a directory record of 46, and their extra fields (a modified time of
// 9 bytes in each header, zip64 sizes of up to 28 in the directory).
// zipEndBytes is the end of the directory with its zip64 records.
const (
	zipEntryBytes = 160
	zipEndBytes   = EmptyZipBytes + 56 + 20
)

var errLate = errors.New("the compress ran past its time")

// The sorted walks must agree on every packed path and its version, not
// just totals: replacing a file of the same size changes the archive too.
type packEntry struct {
	path, version string
}

// walk is one pass over the names a compress packs: the check, which reads
// no file's bytes, or the packing.
type walk struct {
	limits   compressBounds
	deadline time.Time
	prefix   int // bytes of the home's path to the folder packed, with a slash
	depth    int // names in that path
	home     bool
	ticked   []string
	checking bool
	zip      *zip.Writer
	out      *zipOut
	self     [2]uint64 // the hidden file's device and inode
	entries  int
	names    int64
	records  int64 // what the zip takes beside the files' bytes, while checking
	plan     []packEntry
	result   CompressResult
	copy     *copier // a copy's second walk writes files and folders, not a zip
}

func (s *server) compress(r Request, names []string) error {
	if Locked(r.Path) {
		return s.fail(ErrLocked)
	}
	limits := compressLimits
	deadline := compressNow().Add(limits.time)
	src, dest, code := s.compressFolders(names, len(r.Names) > 0)
	if code != "" {
		return s.fail(code)
	}
	defer unix.Close(src)
	if dest != src {
		defer unix.Close(dest)
	}
	to, _ := SplitPath(r.To)
	zipName := to[len(to)-1]
	var st unix.Stat_t
	switch err := unix.Fstatat(dest, zipName, &st, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return s.fail(ErrExists)
	case !errors.Is(err, unix.ENOENT):
		return s.fail(errorCode(err))
	}
	if err := writable(dest); err != nil {
		return s.fail(errorCode(err))
	}
	newWalk := func(checking bool) *walk {
		w := &walk{limits: limits, deadline: deadline, depth: len(names), home: r.Path == "", ticked: r.Names, checking: checking}
		if r.Path != "" {
			w.prefix = len(r.Path) + 1
		}
		return w
	}
	check := newWalk(true)
	if code := check.run(src); code != "" {
		return s.fail(code)
	}
	need := check.result.Bytes + check.result.Bytes>>10 + check.records + zipEndBytes
	if code := compressRoom(dest, need); code != "" {
		return s.fail(code)
	}
	tmp, fd, code := temporary(dest)
	if code != "" {
		return s.fail(code)
	}
	f := os.NewFile(uintptr(fd), tmp)
	pack := newWalk(false)
	pack.plan = check.plan
	pack.out = &zipOut{f: f}
	pack.zip = zip.NewWriter(pack.out)
	if err := unix.Fstat(fd, &st); err != nil {
		code = errorCode(err)
	}
	pack.self = [2]uint64{st.Dev, st.Ino}
	betweenWalks()
	if code == "" {
		code = pack.run(src)
	}
	if code == "" && len(pack.plan) != 0 {
		code = ErrChanged
	}
	if code == "" {
		if err := pack.zip.Close(); err != nil {
			code = pack.failure(err)
		}
	}
	if code == "" {
		if err := f.Sync(); err != nil {
			code = errorCode(err)
		}
	}
	if code == "" && !compressNow().Before(deadline) {
		code = ErrTimeLimit
	}
	if code == "" {
		if err := renameNoReplace(dest, tmp, dest, zipName); err != nil {
			code = errorCode(err)
		}
	}
	f.Close()
	if code != "" {
		unix.Unlinkat(dest, tmp, 0)
		return s.fail(code)
	}
	pack.result.Size = pack.out.n
	return answer(s.out, Answer{Compress: &pack.result})
}

// compressFolders opens, without following a link, the folder whose names
// are packed and the folder the .zip goes in: the folder at names and the
// one that holds it, or, for ticked names, the folder at names for both.
func (s *server) compressFolders(names []string, ticked bool) (int, int, string) {
	if ticked {
		fd, code := s.folder(names, false)
		return fd, fd, code
	}
	dir, name, code := s.parent(names)
	if code != "" {
		return -1, -1, code
	}
	fd, err := unix.Openat(dir, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		code := classify(dir, name, err)
		unix.Close(dir)
		return -1, -1, code
	}
	return fd, dir, ""
}

// compressRoom checks, before anything is written, that the disk the .zip
// goes on has room for the user (Bavail) for need bytes, a block, and
// extractSpare, as an extract's room does, and as it, reserves nothing. A
// disk that reports no size at all is let be, and a write that fills a
// disk still answers no_space.
func compressRoom(dir int, need int64) string {
	var st unix.Statfs_t
	if err := fstatfs(dir, &st); err != nil {
		return errorCode(err)
	}
	if st.Blocks == 0 {
		return ""
	}
	unit := int64(st.Frsize)
	if unit <= 0 {
		unit = int64(st.Bsize)
	}
	if unit <= 0 {
		return ""
	}
	need += unit + extractSpare
	if st.Bavail < uint64(math.MaxInt64/unit) && int64(st.Bavail)*unit < need {
		return ErrNoSpace
	}
	return ""
}

// run walks the names packed: the ticked ones in the folder held by src,
// or every name in it.
func (w *walk) run(src int) string {
	if len(w.ticked) == 0 {
		fd, err := unix.Openat(src, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return errorCode(err)
		}
		return w.folder(fd, "", 0)
	}
	for _, name := range slices.Sorted(slices.Values(w.ticked)) {
		if code := w.count(name); code != "" {
			return code
		}
		if w.home && name == LockedFolder {
			w.result.Locked++
			continue
		}
		if code := w.name(src, name, name, 1, true); code != "" {
			return code
		}
	}
	return ""
}

// count bounds the names read, and the time.
func (w *walk) count(rel string) string {
	w.entries++
	w.names += int64(len(rel)) + 1
	if w.entries > w.limits.entries || w.names > w.limits.names {
		return ErrTooMany
	}
	if !compressNow().Before(w.deadline) {
		return ErrTimeLimit
	}
	return ""
}

// folder packs every name in the folder held by fd, sorted, and closes fd.
// rel is the folder's path in the folder packed, with a slash, or "".
func (w *walk) folder(fd int, rel string, depth int) string {
	f := os.NewFile(uintptr(fd), "folder")
	defer f.Close()
	var list []string
	for {
		batch, err := f.Readdirnames(512)
		for _, name := range batch {
			if code := w.count(rel + name); code != "" {
				return code
			}
			list = append(list, name)
		}
		if errors.Is(err, io.EOF) || (err == nil && len(batch) == 0) {
			break
		}
		if err != nil {
			return errorCode(err)
		}
	}
	slices.Sort(list)
	for _, name := range list {
		if code := w.name(fd, name, rel+name, depth+1, false); code != "" {
			return code
		}
	}
	return ""
}

// name packs one name in the folder held by dir: rel is its path in the
// folder packed, depth its names. Only a folder or a file is opened, with
// O_NOFOLLOW, and what was opened is packed as what it is then.
func (w *walk) name(dir int, name, rel string, depth int, ticked bool) string {
	// The listing may have finished long before this entry is processed.
	if !compressNow().Before(w.deadline) {
		return ErrTimeLimit
	}
	if !ValidName(name) || w.depth+depth > MaxDepth || w.prefix+len(rel) > MaxPathBytes {
		w.result.Unusable++
		return ""
	}
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			if ticked && w.checking {
				return ErrNotFound
			}
			return ErrChanged
		}
		return errorCode(err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR, unix.S_IFREG:
	case unix.S_IFLNK:
		w.result.Links++
		return ""
	default:
		w.result.Special++
		return ""
	}
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	switch {
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.ENXIO), errors.Is(err, unix.ENOENT):
		return ErrChanged
	case err != nil:
		return errorCode(err)
	}
	before := version(&st)
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return errorCode(err)
	}
	if version(&st) != before {
		unix.Close(fd)
		return ErrChanged
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		if code := w.add(rel+"/", &st, nil); code != "" {
			unix.Close(fd)
			return code
		}
		return w.folder(fd, rel+"/", depth)
	case unix.S_IFREG:
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		return w.add(rel, &st, f)
	}
	unix.Close(fd)
	return ErrChanged
}

// add packs one folder (rel ends in a slash, src is nil) or file, with its
// permission bits and modified time. Only pack the files and sizes that
// the free space check covered.
func (w *walk) add(rel string, st *unix.Stat_t, src *os.File) string {
	if src != nil && !w.checking && w.self == [2]uint64{st.Dev, st.Ino} {
		return "" // the hidden file the zip is written to
	}
	entry := packEntry{path: rel, version: version(st)}
	if w.checking {
		if src != nil && st.Size > w.limits.bytes-w.result.Bytes {
			return ErrTooLarge
		}
		w.plan = append(w.plan, entry)
		w.records += zipEntryBytes + 2*int64(len(rel))
		if src == nil {
			w.result.Folders++
		} else {
			w.result.Files++
			w.result.Bytes += st.Size
		}
		return ""
	}
	if len(w.plan) == 0 || w.plan[0] != entry {
		return ErrChanged
	}
	w.plan = w.plan[1:]
	if w.copy != nil {
		return w.copy.put(w, rel, st, src, entry.version)
	}
	sec, nsec := st.Mtim.Unix()
	h := &zip.FileHeader{Name: rel, Method: zip.Deflate, Modified: time.Unix(sec, nsec)}
	mode := fs.FileMode(st.Mode & 0o777)
	if src == nil {
		mode |= fs.ModeDir
	}
	h.SetMode(mode)
	dst, err := w.zip.CreateHeader(h)
	if err != nil {
		return w.failure(err)
	}
	if src == nil {
		w.result.Folders++
		return ""
	}
	in := &packReader{r: io.LimitReader(src, st.Size), deadline: w.deadline}
	n, err := io.Copy(dst, in)
	switch {
	case in.late:
		return ErrTimeLimit
	case w.out.err != nil:
		return errorCode(w.out.err)
	case in.err != nil:
		return errorCode(in.err)
	case err != nil:
		return w.failure(err)
	case n != st.Size:
		return ErrChanged
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(src.Fd()), &after); err != nil {
		return errorCode(err)
	}
	if version(&after) != entry.version {
		return ErrChanged
	}
	w.result.Files++
	w.result.Bytes += n
	return ""
}

// failure names why the zip writer failed: the hidden file's write, or
// anything else.
func (w *walk) failure(err error) string {
	if w.out != nil && w.out.err != nil {
		return errorCode(w.out.err)
	}
	return errorCode(err)
}

// zipOut writes the zip to the hidden file, counting its bytes and keeping
// a write error, so a full disk is told apart from a file that could not
// be read.
type zipOut struct {
	f   *os.File
	n   int64
	err error
}

func (o *zipOut) Write(p []byte) (int, error) {
	n, err := writeTo(o.f, p)
	o.n += int64(n)
	if err != nil {
		o.err = err
	}
	return n, err
}

// packReader reads a file's bytes for the zip, keeping a read error and
// stopping at the compress's deadline.
type packReader struct {
	r        io.Reader
	deadline time.Time
	err      error
	late     bool
}

func (p *packReader) Read(b []byte) (int, error) {
	if !compressNow().Before(p.deadline) {
		p.late = true
		return 0, errLate
	}
	n, err := p.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		p.err = err
	}
	return n, err
}
