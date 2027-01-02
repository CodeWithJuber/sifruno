//go:build linux

package sitefiles

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// An extract unpacks an archive the user has in their home into a folder of
// the home, as the user, with Go's standard library only (archive/zip,
// archive/tar, compress/gzip).
//
// What it writes. Regular files, 0644, or 0755 when the archive marks them
// executable, and folders, 0755: never a setuid, setgid or sticky bit, and
// never the archive's owner. A file that replaces one of the same name
// (Overwrite) keeps that file's permission bits, as an upload does.
//
// What it skips, counted in the answer: symbolic and hard links, devices,
// pipes and sockets (none is ever made, so a link the archive names first
// cannot redirect a later entry: that entry's folder is made as a real
// folder), and names the file manager cannot show (ValidName, or a path
// over MaxPathBytes or MaxDepth), as a list skips them.
//
// What refuses the whole archive, before anything is written: a
// destination in the home's .lsns, or an entry that would land there
// through the home (locked: LockedFolder, which the file manager never
// changes); an entry whose name is empty, holds a NUL, is absolute, has a
// ".." name, or would land outside the destination once cleaned
// (unsafe_entry); one path named twice, or as a file and a folder
// (unsafe_entry); more entries, longer names, bigger files or a higher
// packing ratio than extractLimits allow (too_many, too_large); a
// password, a compression other than store and deflate, or an archive that
// does not read (not_archive); in a folder that is already there, any name
// the archive would write over that is a link (is_link), of the other kind
// (is_a_folder, not_a_folder, not_a_file), or a file while Overwrite is
// off (exists), and the folder itself, or any folder in it the archive
// adds a name to or replaces a file in, that the user may not write
// (permission: a folder the archive only goes through, all its names in
// the archive being folders it has, need not be writable); and less free
// room on the destination's disk, for the user, than the archive unpacks
// to and a margin (no_space). zip's
// directory gives all of this up front; a tar is read twice, once to check
// and once to write, and the second read must match the first (changed).
//
// A failure leaves nothing. The archive is unpacked into a hidden folder
// (.sifruno-<random>.tmp, 0700): beside the destination when the extract
// makes the destination, inside it when the destination is there already.
// Any failure while unpacking (a damaged entry, the quota, a full disk)
// removes the hidden folder and answers the error. Then a new destination
// is the hidden folder renamed into place, all at once, never over a name
// that appeared meanwhile, and only then opened to others (0755); in a
// destination that was there, each name is moved into place without
// following a link and without replacing a name that appeared meanwhile,
// and what could not be moved is counted, as Denied when the user's
// permissions refused it (a folder made read-only meanwhile) and as
// NotPlaced when the folder changed, and removed with the hidden folder. A
// helper ended by its time limit while unpacking leaves the hidden folder
// behind; the file manager lists it, and delete removes it. So does, empty,
// a destination that was there whose own permissions changed while the
// archive was unpacked (made read-only): what was in the hidden folder is
// removed, but the user may no longer remove the hidden folder's own name
// from the destination; delete removes it once the destination is
// writable again.
//
// Paths are opened one name at a time from a folder already held, each
// with O_NOFOLLOW, as everywhere in this package: the destination from the
// home, and every folder and file of the extract from the hidden folder.

// extractBounds are the bounds an extract applies; tests lower them.
type extractBounds struct {
	entries   int   // entries in the archive, and files and folders made
	bytes     int64 // all files, unpacked
	file      int64 // one file, unpacked
	ratio     int64 // unpacked bytes per byte of archive, past floor
	floor     int64 // unpacked bytes below which the ratio is not checked
	directory int64 // bytes of a zip's central directory read, and of the entries' names kept
}

// maxZipDirectoryBytes bounds the zip central directory, which Go's reader
// reads whole, one record per entry, before it can be counted. 100 000
// entries with paths of 300 bytes take 32 MiB; past that the archive is
// refused as too_many while it is read. What it bounds is the directory's
// bytes, and so the reader's records only in proportion: each takes about
// 200 bytes beside the 46 of its entry and the name, so a directory of
// the smallest records just under the bound (625 113) took 134 to 140 MiB
// resident before the count refused it (MaxExtractEntries in protocol.go
// has the measurements). A tar has no directory, but its first read keeps
// every entry's name for the second, and a PAX name may be a MiB long, so
// the names kept take the same bound, also refused as too_many.
const maxZipDirectoryBytes = 32 << 20

// extractSpare is the free room an extract leaves on the destination's disk
// beyond what it writes, so that one extract does not take the last of it
// from every other site on the disk (room).
const extractSpare = 64 << 20

var extractLimits = extractBounds{
	entries: MaxExtractEntries, bytes: MaxExtractBytes, file: MaxExtractFileBytes,
	ratio: MaxExtractRatio, floor: ExtractRatioFloor, directory: maxZipDirectoryBytes,
}

// Test seams: writeTo writes a file's bytes, betweenPasses runs between a
// tar's two reads, foldersMade after the folders are made and before the
// files are written, fstatfs reads the free room of the destination's disk,
// fsync makes one file or folder this extract wrote durable.
var (
	writeTo       = func(f *os.File, p []byte) (int, error) { return f.Write(p) }
	betweenPasses = func() {}
	foldersMade   = func() {}
	fstatfs       = unix.Fstatfs
	fsync         = unix.Fsync
)

// The kinds of archive entry.
const (
	kindFile = iota + 1
	kindFolder
	kindLink
	kindSpecial
	kindGlobal // a tar's global header: settings, not an entry
)

// step is one archive entry as the first read saw it. path is where the
// extract puts it under the destination, set for the files and folders it
// makes only.
type step struct {
	name string
	kind int
	size int64
	exec bool
	path []string
}

// node is one file or folder the extract makes. names keeps the children
// in the order the archive first named them; files, folders and bytes
// count the node's subtree, itself included.
type node struct {
	folder   bool
	size     int64
	children map[string]*node
	names    []string
	files    int
	folders  int
	bytes    int64
}

type plan struct {
	root    *node
	steps   []step
	nodes   int
	bytes   int64
	names   int64    // bytes of the entries' names the steps keep
	archive int64    // the archive's own size, for the ratio
	dest    []string // the destination's names under the home
	prefix  int      // bytes of the destination's path, with the slash after it
	depth   int      // names in the destination's path
	skipped ExtractResult
}

// entryNames reads an entry's name as names under the destination. "" and
// "." names are dropped ("./a//b" is a/b); nil is the destination itself.
func entryNames(raw string) ([]string, string) {
	if raw == "" || strings.IndexByte(raw, 0) >= 0 || strings.HasPrefix(raw, "/") {
		return nil, ErrUnsafe
	}
	var names []string
	for _, n := range strings.Split(raw, "/") {
		switch n {
		case "..":
			return nil, ErrUnsafe
		case "", ".":
			continue
		}
		names = append(names, n)
	}
	if names != nil && !filepath.IsLocal(strings.Join(names, "/")) {
		return nil, ErrUnsafe
	}
	return names, ""
}

// lockedAt reports whether names, under the folder at dest (both from the
// home), land in the home's LockedFolder.
func lockedAt(dest, names []string) bool {
	if len(dest) > 0 {
		return dest[0] == LockedFolder
	}
	return len(names) > 0 && names[0] == LockedFolder
}

// usable reports whether the file manager can show the path the names make
// under the destination.
func (p *plan) usable(names []string) bool {
	if p.depth+len(names) > MaxDepth {
		return false
	}
	n := p.prefix + len(names) - 1
	for _, name := range names {
		if !ValidName(name) {
			return false
		}
		n += len(name)
	}
	return n <= MaxPathBytes
}

// add takes the archive's next entry and checks it against the bounds and
// the entries before it. Every step keeps the entry's name, which a tar
// reads a second time, so the names are bounded in all. An entry that
// would land in the home's LockedFolder refuses the archive, whatever it
// is: even one of the links or names that are never made.
func (p *plan) add(raw string, kind int, size int64, exec bool) string {
	if len(p.steps) >= extractLimits.entries {
		return ErrTooMany
	}
	if p.names += int64(len(raw)); p.names > extractLimits.directory {
		return ErrTooMany
	}
	s := step{name: raw, kind: kind, size: size, exec: exec}
	if kind == kindGlobal {
		p.steps = append(p.steps, s)
		return ""
	}
	names, code := entryNames(raw)
	if code != "" {
		return code
	}
	if lockedAt(p.dest, names) {
		return ErrLocked
	}
	switch {
	case names == nil:
		// "./": the destination itself.
		if kind != kindFolder {
			return ErrUnsafe
		}
	case kind == kindLink:
		p.skipped.Links++
	case kind == kindSpecial:
		p.skipped.Special++
	case !p.usable(names):
		p.skipped.Unusable++
	default:
		if code := p.place(names, kind == kindFolder, size); code != "" {
			return code
		}
		s.path = names
	}
	p.steps = append(p.steps, s)
	return ""
}

// place puts a file or folder in the tree, with the folders above it. A
// folder may be named again; a file may not, and no name may be a file
// and a folder.
func (p *plan) place(names []string, folder bool, size int64) string {
	n := p.root
	for i, name := range names {
		last := i == len(names)-1
		child := n.children[name]
		if child != nil {
			if !child.folder || (last && !folder) {
				return ErrUnsafe
			}
			n = child
			continue
		}
		if p.nodes >= extractLimits.entries {
			return ErrTooMany
		}
		p.nodes++
		child = &node{folder: !last || folder}
		if !child.folder {
			if size < 0 {
				return ErrNotArchive
			}
			if size > extractLimits.file {
				return ErrTooLarge
			}
			if p.bytes += size; p.bytes > extractLimits.bytes {
				return ErrTooLarge
			}
			if p.bytes > extractLimits.floor && p.bytes > extractLimits.ratio*p.archive {
				return ErrTooLarge
			}
			child.size = size
		}
		if n.children == nil {
			n.children = map[string]*node{}
		}
		n.children[name] = child
		n.names = append(n.names, name)
		n = child
	}
	return ""
}

func (n *node) count() {
	if !n.folder {
		n.files, n.bytes = 1, n.size
		return
	}
	n.folders = 1
	for _, c := range n.children {
		c.count()
		n.files += c.files
		n.folders += c.folders
		n.bytes += c.bytes
	}
}

type extractor struct {
	s       *server
	req     Request
	kind    string
	archive *os.File
	size    int64
	zip     *zip.Reader
	plan    plan

	// The destination: dest is its folder when it is there already
	// (existing); otherwise parent holds the name it gets.
	existing bool
	dest     int
	parent   int
	name     string

	// The hidden folder, in hiddenIn, and the folder the last file went in.
	hidden   int
	hiddenAt string
	hiddenIn int
	cacheKey string
	cacheFd  int

	// The first failure to make a merged-into folder durable.
	syncErr error
}

func (s *server) extract(r Request, names, to []string) error {
	if lockedAt(to, nil) {
		return s.fail(ErrLocked)
	}
	x := &extractor{s: s, req: r, kind: ArchiveKind(names[len(names)-1]), dest: -1, parent: -1, hidden: -1, cacheFd: -1}
	defer x.close()
	if code := x.open(names); code != "" {
		return s.fail(code)
	}
	if code := x.destination(to); code != "" {
		return s.fail(code)
	}
	x.plan = plan{root: &node{folder: true}, archive: x.size, dest: to, depth: len(to)}
	if len(to) > 0 {
		x.plan.prefix = len(r.To) + 1
	}
	code := x.check()
	if code == "" && x.existing {
		// The hidden folder is made in the destination, so the user must
		// be able to write it whatever the archive puts in it.
		if err := writable(x.dest); err != nil {
			code = errorCode(err)
		}
	}
	if code == "" && x.existing {
		var conflicts int
		if conflicts, code = precheck(x.dest, x.plan.root, r.Overwrite); code == "" && conflicts > 0 && !r.Overwrite {
			code = ErrExists
		}
	}
	x.hiddenIn = x.parent
	if x.existing {
		x.hiddenIn = x.dest
	}
	if code == "" {
		code = x.room()
	}
	if code != "" {
		return s.fail(code)
	}
	x.plan.root.count()
	betweenPasses()
	if x.hiddenAt, x.hidden, code = hiddenFolder(x.hiddenIn); code != "" {
		return s.fail(code)
	}
	code = x.unpack()
	if code == "" {
		// Only what this extract wrote: syncfs would flush every site on the
		// disk and fail on another site's writeback error.
		if err := syncTree(x.hidden, x.plan.root); err != nil {
			code = errorCode(err)
		}
	}
	var result ExtractResult
	if code == "" {
		result, code = x.commit()
	}
	if code != "" {
		x.discard()
		return s.fail(code)
	}
	return answer(s.out, Answer{Extract: &result})
}

func (x *extractor) close() {
	for _, fd := range []int{x.dest, x.parent, x.hidden, x.cacheFd} {
		if fd >= 0 {
			unix.Close(fd)
		}
	}
	x.dest, x.parent, x.hidden, x.cacheFd = -1, -1, -1, -1
	if x.archive != nil {
		x.archive.Close()
	}
}

// discard removes the hidden folder and everything in it.
func (x *extractor) discard() {
	if x.cacheFd >= 0 {
		unix.Close(x.cacheFd)
		x.cacheFd = -1
	}
	if x.hidden >= 0 {
		unix.Close(x.hidden)
		x.hidden = -1
		removeTree(x.hiddenIn, x.hiddenAt, 0, nil)
	}
}

// open opens the archive: a regular file, never through a link.
func (x *extractor) open(names []string) string {
	dir, name, code := x.s.parent(names)
	if code != "" {
		return code
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return classify(dir, name, err)
	}
	x.archive = os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return errorCode(err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
	case unix.S_IFDIR:
		return ErrIsAFolder
	default:
		return ErrNotAFile
	}
	x.size = st.Size
	return ""
}

// destination opens the folder the archive goes in, or, when it is not
// there, the folder that will hold it. A link is refused, at the
// destination and on the way to it.
func (x *extractor) destination(to []string) string {
	if len(to) == 0 {
		fd, code := x.s.folder(nil, false)
		x.dest, x.existing = fd, true
		return code
	}
	dir, name, code := x.s.parent(to)
	if code != "" {
		return code
	}
	x.parent, x.name = dir, name
	var st unix.Stat_t
	err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	switch {
	case errors.Is(err, unix.ENOENT):
		return ""
	case err != nil:
		return errorCode(err)
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
	case unix.S_IFLNK:
		return ErrIsLink
	default:
		return ErrNotAFolder
	}
	fd, err := unix.Openat(dir, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return classify(dir, name, err)
	}
	x.dest, x.existing = fd, true
	return ""
}

// check is the first read: every entry against the bounds, the names and
// the entries before it. Nothing is written.
func (x *extractor) check() string {
	var code string
	if x.kind == "zip" {
		code = x.checkZip()
	} else {
		code = x.checkTar()
	}
	if code != "" {
		return code
	}
	for _, s := range x.plan.steps {
		if s.kind != kindGlobal {
			return ""
		}
	}
	return ErrNotArchive // no entry at all
}

// budgetReader refuses reads past a budget while on: zip.NewReader reads
// the archive's central directory whole, so the directory's size is
// bounded as it is read.
type budgetReader struct {
	r    io.ReaderAt
	left int64
	on   bool
}

var errBudget = errors.New("the zip directory is over its bound")

func (b *budgetReader) ReadAt(p []byte, off int64) (int, error) {
	if b.on {
		if int64(len(p)) > b.left {
			return 0, errBudget
		}
		b.left -= int64(len(p))
	}
	return b.r.ReadAt(p, off)
}

func (x *extractor) checkZip() string {
	br := &budgetReader{r: x.archive, left: extractLimits.directory, on: true}
	r, err := zip.NewReader(br, x.size)
	br.on = false
	switch {
	case errors.Is(err, errBudget):
		return ErrTooMany
	case errors.Is(err, zip.ErrInsecurePath):
		return ErrUnsafe
	case err != nil:
		return ErrNotArchive
	}
	if len(r.File) > extractLimits.entries {
		return ErrTooMany
	}
	x.zip = r
	for _, f := range r.File {
		kind, exec := zipKind(f)
		if kind == kindFile && (f.Flags&0x1 != 0 || (f.Method != zip.Store && f.Method != zip.Deflate)) {
			return ErrNotArchive
		}
		if f.UncompressedSize64 > math.MaxInt64 {
			return ErrTooLarge
		}
		if code := x.plan.add(f.Name, kind, int64(f.UncompressedSize64), exec); code != "" {
			return code
		}
	}
	return ""
}

func zipKind(f *zip.File) (int, bool) {
	m := f.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		return kindLink, false
	case m.IsDir():
		return kindFolder, false
	case m&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice|fs.ModeIrregular) != 0:
		return kindSpecial, false
	}
	return kindFile, m.Perm()&0o111 != 0
}

func tarKind(h *tar.Header) (int, bool) {
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeCont, tar.TypeGNUSparse:
		return kindFile, h.Mode&0o111 != 0
	case tar.TypeDir:
		return kindFolder, false
	case tar.TypeSymlink, tar.TypeLink:
		return kindLink, false
	case tar.TypeXGlobalHeader:
		return kindGlobal, false
	}
	return kindSpecial, false
}

// tarReader reads the archive from its start: a .tar through a section,
// which tar seeks over a file's bytes it does not need, a .tar.gz through
// gzip.
func (x *extractor) tarReader() (*tar.Reader, *gzip.Reader, string) {
	section := io.NewSectionReader(x.archive, 0, x.size)
	if x.kind == "tar" {
		return tar.NewReader(section), nil, ""
	}
	gz, err := gzip.NewReader(section)
	if err != nil {
		return nil, nil, ErrNotArchive
	}
	return tar.NewReader(gz), gz, ""
}

func (x *extractor) checkTar() string {
	tr, gz, code := x.tarReader()
	if code != "" {
		return code
	}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			return ErrUnsafe
		}
		if err != nil {
			return ErrNotArchive
		}
		kind, exec := tarKind(h)
		size := int64(0)
		if kind == kindFile {
			size = h.Size
		}
		if code := x.plan.add(h.Name, kind, size, exec); code != "" {
			return code
		}
	}
	if gz != nil {
		// gzip checks its checksum at the end of its stream, past the
		// tar's end: read up to there, within a bound for what follows.
		if _, err := io.CopyN(io.Discard, gz, 1<<20); err != nil && !errors.Is(err, io.EOF) {
			return ErrNotArchive
		}
	}
	return ""
}

// precheck walks the tree against a destination that is there already,
// without writing: a link, or a name of the other kind, in the archive's
// way refuses the extract, and so does a folder the user may not write
// that the archive adds a name to, or replaces a file in (overwrite). A
// folder whose names in the archive are all folders it has already gets
// no name of its own: the merge only goes through it, so it need not be
// writable. precheck counts the files the archive would replace.
func precheck(dst int, n *node, overwrite bool) (int, string) {
	checked := false
	changes := func() string {
		if checked {
			return ""
		}
		checked = true
		if err := writable(dst); err != nil {
			return errorCode(err)
		}
		return ""
	}
	conflicts := 0
	for _, name := range n.names {
		c := n.children[name]
		var st unix.Stat_t
		err := unix.Fstatat(dst, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			if code := changes(); code != "" {
				return 0, code
			}
			continue
		}
		if err != nil {
			return 0, errorCode(err)
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			return 0, ErrIsLink
		case unix.S_IFDIR:
			if !c.folder {
				return 0, ErrIsAFolder
			}
			fd, err := unix.Openat(dst, name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return 0, classify(dst, name, err)
			}
			k, code := precheck(fd, c, overwrite)
			unix.Close(fd)
			if code != "" {
				return 0, code
			}
			conflicts += k
		case unix.S_IFREG:
			if c.folder {
				return 0, ErrNotAFolder
			}
			conflicts++
			if overwrite {
				if code := changes(); code != "" {
					return 0, code
				}
			}
		default:
			if c.folder {
				return 0, ErrNotAFolder
			}
			return 0, ErrNotAFile
		}
	}
	return conflicts, ""
}

// writable reports whether the user may add and remove names in the folder
// held by dir: write and search permission, as the kernel checks them for
// the user (access(2), on that very folder through /proc/self/fd).
func writable(dir int) error {
	return unix.Faccessat(unix.AT_FDCWD, "/proc/self/fd/"+strconv.Itoa(dir), unix.W_OK|unix.X_OK, 0)
}

// room checks, before anything is written, that the disk the hidden folder
// goes on has room for the user (Bavail, what a user who is not root may
// still take) for every file the archive unpacks to, a block more for each
// file and folder (a file's last block is whole, a folder takes one), and
// extractSpare. It reserves nothing: another write may take the room
// meanwhile, and extracts that run at once (up to four of each account,
// the broker's maxFileRuns, on any number of accounts) each see the same
// free room, may each pass, and together fill the disk, spare and all. A
// disk that fills while unpacking is still answered no_space, and that
// extract's hidden folder is removed; extracts are not weighed against
// each other.
func (x *extractor) room() string {
	var st unix.Statfs_t
	if err := fstatfs(x.hiddenIn, &st); err != nil {
		return errorCode(err)
	}
	if st.Blocks == 0 {
		// A filesystem that reports no size at all (tmpfs mounted without
		// one, some FUSE filesystems) reports no free room either, and is
		// not full; the writes still answer no_space if it fills.
		return ""
	}
	unit := int64(st.Frsize) // Bavail counts these
	if unit <= 0 {
		unit = int64(st.Bsize)
	}
	if unit <= 0 {
		return "" // a disk that gives no block size; the writes still answer no_space
	}
	need := x.plan.bytes + int64(x.plan.nodes+1)*min(unit, 64<<10) + extractSpare
	if st.Bavail < uint64(math.MaxInt64/unit) && int64(st.Bavail)*unit < need {
		return ErrNoSpace
	}
	return ""
}

// hiddenFolder makes a new folder only the user can open, under a name no
// one else chose, and opens it without following a link.
func hiddenFolder(dir int) (string, int, string) {
	for range 4 {
		name, ok := hiddenName()
		if !ok {
			return "", -1, ErrFailed
		}
		err := unix.Mkdirat(dir, name, 0o700)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", -1, errorCode(err)
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			removeTree(dir, name, 0, nil)
			return "", -1, classify(dir, name, err)
		}
		return name, fd, ""
	}
	return "", -1, ErrFailed
}

// unpack makes the folders, then writes the files in the archive's order:
// the second read.
func (x *extractor) unpack() string {
	if code := makeFolders(x.hidden, x.plan.root); code != "" {
		return code
	}
	foldersMade()
	if x.kind == "zip" {
		for i, f := range x.zip.File {
			s := x.plan.steps[i]
			if s.kind != kindFile || s.path == nil {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return ErrNotArchive
			}
			code := x.writeFile(s, rc)
			rc.Close()
			if code != "" {
				return code
			}
		}
		return ""
	}
	tr, _, code := x.tarReader()
	if code != "" {
		return ErrChanged
	}
	for i := 0; ; i++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if i != len(x.plan.steps) {
				return ErrChanged
			}
			return ""
		}
		if err != nil || i >= len(x.plan.steps) {
			return ErrChanged
		}
		s := x.plan.steps[i]
		kind, exec := tarKind(h)
		size := int64(0)
		if kind == kindFile {
			size = h.Size
		}
		if h.Name != s.name || kind != s.kind || size != s.size || exec != s.exec {
			return ErrChanged
		}
		if s.kind == kindFile && s.path != nil {
			if code := x.writeFile(s, tr); code != "" {
				return code
			}
		}
	}
}

// makeFolders makes the tree's folders under dir, each 0755 whatever the
// umask, each opened without following a link before anything goes in it.
func makeFolders(dir int, n *node) string {
	for _, name := range n.names {
		c := n.children[name]
		if !c.folder {
			continue
		}
		if err := unix.Mkdirat(dir, name, 0o755); err != nil {
			return errorCode(err)
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return classify(dir, name, err)
		}
		code := ""
		if err := unix.Fchmod(fd, 0o755); err != nil {
			code = errorCode(err)
		} else {
			code = makeFolders(fd, c)
		}
		unix.Close(fd)
		if code != "" {
			return code
		}
	}
	return ""
}

// folderOf opens the folder at names under the hidden folder, one name at
// a time without following a link; the last one stays open for the next
// file, which is usually in the same folder.
func (x *extractor) folderOf(names []string) (int, string) {
	key := strings.Join(names, "/")
	if x.cacheFd >= 0 && x.cacheKey == key {
		return x.cacheFd, ""
	}
	if x.cacheFd >= 0 {
		unix.Close(x.cacheFd)
		x.cacheFd = -1
	}
	flags := unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(x.hidden, ".", flags, 0)
	if err != nil {
		return -1, errorCode(err)
	}
	for _, name := range names {
		next, err := unix.Openat(fd, name, flags, 0)
		if err != nil {
			code := classify(fd, name, err)
			unix.Close(fd)
			return -1, code
		}
		unix.Close(fd)
		fd = next
	}
	x.cacheFd, x.cacheKey = fd, key
	return fd, ""
}

// fileWriter remembers a write error, so a full disk is told apart from a
// damaged archive.
type fileWriter struct {
	f   *os.File
	err error
}

func (w *fileWriter) Write(p []byte) (int, error) {
	n, err := writeTo(w.f, p)
	if err != nil {
		w.err = err
	}
	return n, err
}

// writeFile writes one file, a new name in a folder the extract made, with
// exactly the size the archive gave it.
func (x *extractor) writeFile(s step, src io.Reader) string {
	dir, code := x.folderOf(s.path[:len(s.path)-1])
	if code != "" {
		return code
	}
	name := s.path[len(s.path)-1]
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return classify(dir, name, err)
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	w := &fileWriter{f: f}
	if _, err := io.CopyN(w, src, s.size); err != nil {
		if w.err != nil {
			return errorCode(w.err)
		}
		return ErrNotArchive
	}
	// Reading past the end is where zip checks the file's checksum; there
	// must be nothing more.
	var one [1]byte
	if n, err := io.ReadFull(src, one[:]); n != 0 || !errors.Is(err, io.EOF) {
		return ErrNotArchive
	}
	mode := uint32(0o644)
	if s.exec {
		mode = 0o755
	}
	if err := unix.Fchmod(fd, mode); err != nil {
		return errorCode(err)
	}
	return ""
}

// syncWorkers bounds the files fsynced at once. A fsync per file while
// writing waits for a journal commit each time; several together let the
// filesystem batch them, without thousands of descriptors open.
const syncWorkers = 12

// syncFiles makes the files named in n durable, each reopened by name from
// dir without following a link, syncWorkers at a time. It returns the first
// error.
func syncFiles(dir int, n *node) error {
	var files []string
	for _, name := range n.names {
		if !n.children[name].folder {
			files = append(files, name)
		}
	}
	return syncPooled(files, func(name string) error { return syncFile(dir, name) })
}

// syncPooled runs one for each name, syncWorkers at a time, and returns
// the first error; no new name starts after one fails.
func syncPooled(names []string, one func(name string) error) error {
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
		slots = make(chan struct{}, syncWorkers)
	)
	for _, name := range names {
		mu.Lock()
		failed := first != nil
		mu.Unlock()
		if failed {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(name string) {
			defer func() { <-slots; wg.Done() }()
			if err := one(name); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}(name)
	}
	wg.Wait()
	return first
}

func syncFile(dir int, name string) error {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return fsync(fd)
}

// syncTree makes the files the extract wrote in dir and under it, then the
// folders, durable.
func syncTree(dir int, n *node) error {
	if err := syncFiles(dir, n); err != nil {
		return err
	}
	if err := fsync(dir); err != nil {
		return err
	}
	for _, name := range n.names {
		c := n.children[name]
		if !c.folder {
			continue
		}
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		err = syncTree(fd, c)
		unix.Close(fd)
		if err != nil {
			return err
		}
	}
	return nil
}

// syncFolder makes the names in dir durable. It reopens dir because the
// handles held for the destination are O_PATH, which fsync refuses.
func syncFolder(dir int) error {
	fd, err := unix.Openat(dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return fsync(fd)
}

// commit puts the unpacked tree in place.
func (x *extractor) commit() (ExtractResult, string) {
	r := x.plan.skipped
	root := x.plan.root
	if !x.existing {
		if err := renameNoReplace(x.hiddenIn, x.hiddenAt, x.parent, x.name); err != nil {
			return r, errorCode(err)
		}
		// In place: the folder is the user's now, not the hidden folder to
		// remove on a failure. It is opened to others only now, through the
		// handle held since it was made, whatever its name is meanwhile.
		err := unix.Fchmod(x.hidden, 0o755)
		unix.Close(x.hidden)
		x.hidden = -1
		if err != nil {
			// Nothing to undo safely: the folder stays, the user's alone,
			// and the answer says the extract did not finish.
			return r, ErrFailed
		}
		if err := syncFolder(x.parent); err != nil {
			return r, errorCode(err)
		}
		r.NewFolder, r.Files, r.Folders, r.Bytes = true, root.files, root.folders-1, root.bytes
		return r, ""
	}
	if x.cacheFd >= 0 {
		unix.Close(x.cacheFd)
		x.cacheFd = -1
	}
	x.merge(x.hidden, x.dest, root, &r)
	x.discard()
	if x.syncErr != nil {
		return r, errorCode(x.syncErr)
	}
	return r, ""
}

// merge moves each name of the tree from the hidden folder into the
// destination: a name the destination lacks is moved whole, never over a
// name that appeared meanwhile; a folder it has is merged into; a file it
// has is replaced when the request allows, keeping that file's permission
// bits. What the destination no longer takes is counted (missed), not
// forced.
func (x *extractor) merge(src, dst int, n *node, r *ExtractResult) {
	for _, name := range n.names {
		c := n.children[name]
		var st unix.Stat_t
		err := unix.Fstatat(dst, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		switch {
		case errors.Is(err, unix.ENOENT):
			if err = renameNoReplace(src, name, dst, name); err == nil {
				r.Files, r.Folders, r.Bytes = r.Files+c.files, r.Folders+c.folders, r.Bytes+c.bytes
				continue
			}
		case err == nil && c.folder && st.Mode&unix.S_IFMT == unix.S_IFDIR:
			flags := unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
			var from, to int
			if from, err = unix.Openat(src, name, flags, 0); err == nil {
				if to, err = unix.Openat(dst, name, flags, 0); err == nil {
					x.merge(from, to, c, r)
					unix.Close(to)
				}
				unix.Close(from)
				if err == nil {
					continue
				}
			}
			// The folder is there; what it should have held is not.
			missed(r, err, c.files+c.folders-1)
			continue
		case err == nil && !c.folder && st.Mode&unix.S_IFMT == unix.S_IFREG && x.req.Overwrite:
			if err = keepMode(src, name, st.Mode&0o777); err == nil {
				if err = unix.Renameat(src, name, dst, name); err == nil {
					r.Files, r.Replaced, r.Bytes = r.Files+1, r.Replaced+1, r.Bytes+c.size
					continue
				}
			}
		}
		missed(r, err, c.files+c.folders)
	}
	if err := syncFolder(dst); err != nil && x.syncErr == nil {
		x.syncErr = err
	}
}

// missed counts n files and folders that were not put in place: as Denied
// when the user's own permissions refused it, and otherwise as NotPlaced,
// the folder having changed (a name appeared, or turned into a link or a
// name of the other kind; err is nil when a name stood in the way).
func missed(r *ExtractResult, err error, n int) {
	if err != nil && errorCode(err) == ErrPermission {
		r.Denied += n
		return
	}
	r.NotPlaced += n
}

// keepMode gives the unpacked file at name the bits of the file it
// replaces.
func keepMode(dir int, name string, mode uint32) error {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Fchmod(fd, mode)
}
