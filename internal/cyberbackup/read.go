package cyberbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/dabackup"
	"sifruno/internal/htaccess"
)

// ErrNotCyberPanel means the archive has no meta.xml of a CyberPanel backup.
var ErrNotCyberPanel = errors.New("not a CyberPanel website backup")

// Refusal is a CyberPanel backup this server does not move, in plain words
// that say what to do. Text is ASCII and short enough for the panel.
type Refusal struct{ Text string }

func (r *Refusal) Error() string { return r.Text }

// Bounds on the metadata kept in memory, and on the names that make nothing
// (mail, logs), as cpmove's.
const (
	// meta.xml lists every DNS record and mailbox, so it gets more room
	// than the other small files.
	maxMeta          = 4 << 20
	maxMetadataFile  = 1 << 20
	maxMetadataTotal = 16 << 20
	maxMetadataFiles = 512
	maxDumps         = 1024
	skippedRatio     = 20
	maxNameCost      = 1 << 30
	maxHomeCost      = 1 << 28
)

// homeSkips are the parts of the home that are not the website: logs, other
// backups, caches and keys. CyberPanel leaves most of them out itself.
var homeSkips = map[string]bool{
	"logs": true, "backup": true, "incbackup": true, "incrementalbackups": true, "lscache": true, ".wp-cli": true,
	".ssh": true, ".trash": true, "tmp": true, ".bash_history": true, ".lastlogin": true, ".gnupg": true,
}

// Names says which account names a move may give the website: Valid that
// the panel takes the name at all, Taken that an account here has it
// already. Either may be nil.
type Names struct {
	Valid, Taken func(string) bool
}

// Open reads a backup file of any of the three kinds, deciding from what is
// in it and never from its name: a CyberPanel backup is read here, anything
// else as dabackup.Open reads it. The model's Source says which it was.
func Open(ctx context.Context, r io.ReadSeeker, limits cpmove.Limits, sink cpmove.Sink, names Names) (*cpmove.Archive, error) {
	cyber, err := Is(ctx, r, limits)
	if errors.Is(err, cpmove.ErrCanceled) {
		return nil, err
	}
	// Any other trouble with the first entry is the reader's to name.
	if _, serr := r.Seek(0, io.SeekStart); serr != nil {
		return nil, cpmove.ErrIO
	}
	if cyber {
		return Read(ctx, r, limits, sink, names)
	}
	return dabackup.Open(ctx, r, limits, sink)
}

var errSeen = errors.New("seen enough")

// Is says whether the archive starts as a CyberPanel website backup does. It
// reads no further than the first entry below the root that is not of a
// vmail folder, which is enough: a cPanel backup starts with a folder named after the account, a DirectAdmin
// one with one of its own folders, and only CyberPanel's holds these files
// with no folder around them. The entries come in whatever order the old
// disk listed them.
func Is(ctx context.Context, r io.Reader, limits cpmove.Limits) (bool, error) {
	found := false
	err := cpmove.Members(ctx, r, limits, func(name string, h *tar.Header, _ io.Reader) error {
		if name == "." {
			return nil
		}
		top, rest, below := strings.Cut(name, "/")
		switch {
		case top == "vmail":
			// CyberPanel's mail folder, or a cPanel account of that name,
			// which holds cp and homedir. What comes later says which.
			if first, _, _ := strings.Cut(rest, "/"); first == "cp" || first == "homedir" {
				return errSeen
			}
			return nil
		case top == "public_html":
			found = true
		case !below && isFile(h):
			found = topFile(top)
		}
		return errSeen
	})
	if errors.Is(err, errSeen) {
		err = nil
	}
	return found, err
}

// topFile says that a file at the top of the archive is one CyberPanel puts
// there.
func topFile(name string) bool {
	switch name {
	case "meta.xml", "vhost.conf", "apache.conf", "public_html.tar.gz":
		return true
	}
	for _, suffix := range []string{".sql", ".sql.gz", ".backup.json", ".pem", ".vhost.conf", ".apache.conf"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

type reader struct {
	ctx    context.Context
	limits cpmove.Limits
	sink   cpmove.Sink
	model  *cpmove.Home
	names  Names

	seen                       map[string]bool
	entries, skipped, nameCost int

	// meta is meta.xml and pems the certificates and keys at the top, read
	// once the domain is known.
	meta       []byte
	pems       map[string][]byte
	smallFiles int
	smallBytes int
	// dumps are the databases with a dump, and whether it is empty.
	dumps     map[string]bool
	homeMade  bool
	public    bool
	htaccess  []byte
	wpConfig  []byte
	homeBytes int64

	mail, odd bool
	// protected are the web server settings files that restrict access, and
	// served how each of them serves the website, by the file's name.
	protected []string
	served    map[string]serving
	// hardLinks are some of the second names that were not copied.
	hardLinks     []string
	hardLinkCount int
	publicLink    bool
	bigHtaccess   bool
	// What is left out, to be named: the parts of the home (homeSkips),
	// the other files at the top, and dumps whose names cannot be used.
	left             map[string]bool
	others, badDumps int
}

// Read reads one CyberPanel website backup, with cpmove.Read's guards and
// bounds: the home goes to the sink as "home/...", with the website in
// "home/public_html", and the dumps as "mysql/NAME.sql".
func Read(ctx context.Context, r io.Reader, limits cpmove.Limits, sink cpmove.Sink, names Names) (*cpmove.Archive, error) {
	if ctx == nil || r == nil || sink == nil || limits.MaxEntries <= 0 {
		return nil, cpmove.ErrInvalid
	}
	rd := &reader{ctx: ctx, limits: limits, sink: sink, names: names, model: cpmove.NewHome(2*limits.MaxEntries, maxHomeCost),
		seen: map[string]bool{}, served: map[string]serving{}, pems: map[string][]byte{}, dumps: map[string]bool{}, left: map[string]bool{}}
	if err := cpmove.Members(ctx, r, limits, rd.entry); err != nil {
		return nil, err
	}
	return rd.archive()
}

// skip counts an entry of which nothing is made: an account's mail is one
// file a message, so there is room for more of these than of entries kept.
func (rd *reader) skip() error {
	if rd.skipped++; rd.skipped > skippedRatio*rd.limits.MaxEntries {
		return cpmove.ErrLimit
	}
	return nil
}

// keep counts a name that is remembered, and refuses one that comes twice.
func (rd *reader) keep(name string) error {
	if rd.entries++; rd.entries > rd.limits.MaxEntries {
		return cpmove.ErrLimit
	}
	if rd.seen[name] {
		return cpmove.ErrArchive
	}
	rd.seen[name] = true
	return nil
}

func isFile(h *tar.Header) bool { return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA }

// entry takes one member. Every one is charged for its name, and counted
// by keep or by skip.
func (rd *reader) entry(name string, h *tar.Header, body io.Reader) error {
	if rd.nameCost += cpmove.NameCost(name); rd.nameCost > maxNameCost {
		return cpmove.ErrLimit
	}
	if name == "." {
		if h.Typeflag != tar.TypeDir {
			return cpmove.ErrArchive
		}
		return rd.keep(name)
	}
	top, rest, below := strings.Cut(name, "/")
	switch {
	case top == "public_html":
		if !below {
			// The home itself: anything but a folder would replace it.
			if h.Typeflag != tar.TypeDir {
				return cpmove.ErrArchive
			}
			if err := rd.keep(name); err != nil {
				return err
			}
			return rd.dir("", 0)
		}
		return rd.homeEntry(rest, h, body)
	case top == "vmail":
		rd.mail = true
		return rd.skip()
	case below || h.Typeflag == tar.TypeDir:
		return &Refusal{"The file holds a folder that a CyberPanel website backup does not have (public_html, vmail). Upload the file as CyberPanel made it."}
	}
	return rd.topEntry(name, h, body)
}

// topEntry takes one file at the top of the archive.
func (rd *reader) topEntry(name string, h *tar.Header, body io.Reader) error {
	switch {
	case !topFile(name):
		rd.others++
		return rd.skip()
	case !isFile(h):
		// meta.xml or a dump that is a link or a pipe is not CyberPanel's.
		return cpmove.ErrArchive
	}
	if err := rd.keep(name); err != nil {
		return err
	}
	switch {
	case name == "meta.xml":
		data, err := readAll(h.Size, maxMeta, body)
		rd.meta = data
		return err
	case name == "public_html.tar.gz":
		return older()
	case strings.HasSuffix(name, ".sql.gz"):
		return &Refusal{"The backup holds a compressed database dump (" + clip(name) + "), a form Sifruno does not read. On the old server, set use_compression to false under database_backup in /usr/local/CyberCP/plogical/backup_config.json (in /etc/cyberpanel/backup_config.json if that file is missing), then make the backup again."}
	case strings.HasSuffix(name, ".sql"):
		db := strings.TrimSuffix(name, ".sql")
		if !cpsource.DatabasePattern.MatchString(db) {
			rd.badDumps++
			return nil
		}
		if len(rd.dumps) >= maxDumps {
			return cpmove.ErrLimit
		}
		rd.dumps[db] = h.Size == 0
		return cpmove.Hand(rd.ctx, rd.sink, "mysql/"+db+".sql", 0600, h.Size, body)
	case strings.HasSuffix(name, ".pem"):
		data, err := rd.small(h.Size, body)
		rd.pems[name] = data
		return err
	case strings.HasSuffix(name, "vhost.conf") || strings.HasSuffix(name, "apache.conf"):
		if h.Size > maxMetadataFile {
			return &Refusal{"The web server settings file " + clip(name) + " is larger than 1 MiB, more than Sifruno reads, so whether the website is protected could not be checked. On the old server, make that website's settings smaller, then make the backup again."}
		}
		data, err := rd.small(h.Size, body)
		if err != nil {
			return err
		}
		if restricts(data) {
			rd.protected = append(rd.protected, name)
		}
		rd.served[name] = servingOf(data)
		return nil
	}
	return nil
}

// small reads a certificate or a settings file, within what is held of
// them in all.
func (rd *reader) small(size int64, body io.Reader) ([]byte, error) {
	if rd.smallFiles++; rd.smallFiles > maxMetadataFiles || int64(rd.smallBytes)+min(size, maxMetadataTotal+1) > maxMetadataTotal {
		return nil, cpmove.ErrLimit
	}
	data, err := readAll(size, maxMetadataFile, body)
	rd.smallBytes += len(data)
	return data, err
}

// readAll reads one small member whole.
func readAll(size, limit int64, body io.Reader) ([]byte, error) {
	if size > limit {
		return nil, cpmove.ErrLimit
	}
	data, err := io.ReadAll(io.LimitReader(body, size))
	if err != nil {
		return nil, cpmove.Sanitize(err)
	}
	if int64(len(data)) != size {
		return nil, cpmove.ErrArchive
	}
	return data, nil
}

func (rd *reader) dir(rel string, mode fs.FileMode) error {
	if !rd.homeMade {
		if err := rd.sink.Dir("home", 0750); err != nil {
			return cpmove.ErrIO
		}
		rd.homeMade = true
	}
	if rel == "" {
		return nil
	}
	if rd.sink.Dir("home/"+rel, mode) != nil {
		return cpmove.ErrIO
	}
	return nil
}

// homeEntry records one entry of the home and hands it to the sink.
func (rd *reader) homeEntry(rel string, h *tar.Header, body io.Reader) error {
	first, _, below := strings.Cut(rel, "/")
	if homeSkips[first] {
		rd.left[first] = true
		return rd.skip()
	}
	if err := rd.keep("home/" + rel); err != nil {
		return err
	}
	if first == "public_html" && (below || h.Typeflag == tar.TypeDir) {
		rd.public = true
	}
	if rel == "public_html" && h.Typeflag == tar.TypeSymlink {
		rd.publicLink = true
	}
	if err := rd.dir("", 0); err != nil {
		return err
	}
	name, mode := "home/"+rel, fs.FileMode(h.Mode).Perm()
	switch h.Typeflag {
	case tar.TypeDir:
		if _, err := rd.model.Make(rel, cpmove.EntryFolder, ""); err != nil {
			return err
		}
		if err := rd.dir(rel, mode); err != nil {
			return err
		}
	case tar.TypeReg, tar.TypeRegA:
		if _, err := rd.model.Make(rel, cpmove.EntryFile, ""); err != nil {
			return err
		}
		rd.homeBytes += h.Size
		var keep *[]byte
		switch {
		case rel == "public_html/.htaccess" && h.Size > htaccess.MaxFileBytes:
			rd.bigHtaccess = true
		case rel == "public_html/.htaccess":
			keep = &rd.htaccess
		case rel == "public_html/wp-config.php" && h.Size <= maxWPConfig:
			keep = &rd.wpConfig
		}
		if keep != nil {
			data, err := io.ReadAll(io.LimitReader(body, h.Size))
			if err != nil {
				return cpmove.Sanitize(err)
			}
			*keep = data
			// wp-config.php holds the password: it is cleared once read
			// (wordPress).
			body = bytes.NewReader(data)
		}
		if err := cpmove.Hand(rd.ctx, rd.sink, name, mode, h.Size, body); err != nil {
			return err
		}
	case tar.TypeSymlink:
		made, err := rd.model.Make(rel, cpmove.EntryLink, h.Linkname)
		if err != nil || !made {
			return err
		}
		if rd.sink.Symlink(name, h.Linkname) != nil {
			return cpmove.ErrIO
		}
		return nil
	case tar.TypeLink:
		if path.Base(rel) == ".htaccess" {
			return &Refusal{"The backup holds " + clip(rel) + " as a second name (hard link) of another file, which Sifruno does not copy, so its rules would be lost. On the old server, replace it with a copy of the file, then make the backup again."}
		}
		if rd.hardLinkCount++; len(rd.hardLinks) < 5 {
			rd.hardLinks = append(rd.hardLinks, clip(rel))
		}
		return nil
	default:
		rd.odd = true
		return nil
	}
	if g, ok := rd.sink.(cpmove.GroupSink); ok && h.Gname != "" && g.Group(name, h.Gname) != nil {
		return cpmove.ErrIO
	}
	return nil
}

func older() error {
	return &Refusal{"The backup was made by an older CyberPanel, whose layout Sifruno does not read. Update CyberPanel on the old server and make the backup again."}
}

func clip(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
}
