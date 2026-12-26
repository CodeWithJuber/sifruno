package dabackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/htaccess"
)

var (
	// ErrNotDirectAdmin means the archive has no backup/user.conf that
	// names an account.
	ErrNotDirectAdmin = errors.New("not a DirectAdmin user backup")
)

// Refusal is a DirectAdmin backup this server does not move, in plain words
// that say what to do. Text is ASCII and short enough for the panel.
type Refusal struct{ Text string }

func (r *Refusal) Error() string { return r.Text }

// Bounds on the metadata kept in memory, and on the names that make nothing
// (mail, logs), as cpmove's.
const (
	maxMetadataFile  = 1 << 20
	maxMetadataTotal = 16 << 20
	maxMetadataFiles = 4096
	maxDomains       = 256
	maxDumps         = 1024
	skippedRatio     = 20
	maxSkippedCost   = 1 << 30
	maxHomeCost      = 1 << 28
)

// homeSkips are the parts of backup/home.tar.zst that are not the website:
// mail, the domains (the outer file holds them), old keys, caches and other
// backups.
var homeSkips = map[string]bool{
	"Maildir": true, "imap": true, "mail": true, "domains": true, "public_html": true, "backups": true, "user_backups": true,
	"admin_backups": true, ".ssh": true, "tmp": true, ".trash": true, ".spamassassin": true, ".bash_history": true,
	".lastlogin": true, ".gnupg": true,
}

var mailParts = map[string]bool{"Maildir": true, "imap": true, "mail": true}

// domainFolders are what DirectAdmin itself keeps in a domain's folder
// (doc.go, [layout]).
var domainFolders = map[string]bool{"public_html": true, "private_html": true, "public_ftp": true, "logs": true, "stats": true}

const maxBeside = 5

// domainSkips are the folders of a domain that are not the website.
var domainSkips = map[string]bool{"logs": true, "stats": true, "public_ftp": true}

// Open reads a backup file of either kind, deciding from what is in it and
// never from its name: a DirectAdmin user backup starts with one of that
// format's folders, anything else is read as a cPanel account backup. The
// model's Source says which it was.
//
// A DirectAdmin file is looked through once for user.conf before it is read,
// so that the order of its members does not matter.
func Open(ctx context.Context, r io.ReadSeeker, limits cpmove.Limits, sink cpmove.Sink) (*cpmove.Archive, error) {
	da, err := isDirectAdmin(ctx, r, limits)
	if errors.Is(err, cpmove.ErrCanceled) {
		return nil, err
	}
	// Any other trouble with the first entry is the reader's to name.
	if _, serr := r.Seek(0, io.SeekStart); serr != nil {
		return nil, cpmove.ErrIO
	}
	if da {
		main := defaultDomain(ctx, r, limits)
		if _, serr := r.Seek(0, io.SeekStart); serr != nil {
			return nil, cpmove.ErrIO
		}
		return read(ctx, r, limits, sink, main)
	}
	return cpmove.Read(ctx, r, limits, sink)
}

var errSeen = errors.New("seen enough")

func isDirectAdmin(ctx context.Context, r io.Reader, limits cpmove.Limits) (bool, error) {
	found := false
	err := cpmove.Members(ctx, r, limits, func(name string, _ *tar.Header, _ io.Reader) error {
		if name == "." {
			return nil
		}
		switch top, _, _ := strings.Cut(name, "/"); top {
		case "backup", "domains", "imap", "non_readable_files":
			found = true
		}
		return errSeen
	})
	if errors.Is(err, errSeen) {
		err = nil
	}
	return found, err
}

// defaultDomain is user.conf's domain, or "" when the file does not give
// one before it ends or breaks: the read that follows says why.
func defaultDomain(ctx context.Context, r io.Reader, limits cpmove.Limits) string {
	domain := ""
	_ = cpmove.Members(ctx, r, limits, func(name string, h *tar.Header, body io.Reader) error {
		if name != "backup/user.conf" || !isFile(h) || h.Size > maxMetadataFile {
			return nil
		}
		data, err := io.ReadAll(body)
		if d := strings.ToLower(keyValues(data)["domain"]); err == nil && cpsource.ValidDomain(d) {
			domain = d
		}
		return errSeen
	})
	return domain
}

type reader struct {
	ctx    context.Context
	limits cpmove.Limits
	sink   cpmove.Sink
	model  *cpmove.Home

	seen                          map[string]bool
	entries, skipped, skippedCost int
	// nameCost is the work of the kept names; expanded is the bytes of the
	// entries of both archives, which share one bound.
	nameCost int
	expanded int64

	meta      map[string][]byte
	metaBytes int
	dumps     map[string]bool
	// badDumps are dumps, and badDomains folders under domains/, whose
	// names cannot be used here: the plan names them.
	badDumps, badDomains []string
	// domains are the names seen as backup/NAME/domain.conf or domains/NAME.
	domains map[string]bool
	// main is user.conf's domain, known before domains/ is read.
	main string
	// folders are the home's folders the sink was told of.
	folders                   map[string]bool
	homeMade                  bool
	homeTar                   bool
	public                    bool
	htaccess                  []byte
	homeBytes                 int64
	unreadable, private       int
	mail, ftp, zone, pointers bool
	homePublic                bool
	// beside is what the main domain's folder holds that DirectAdmin does
	// not put there: files the website's code may open from below.
	beside                map[string]bool
	privateElsewhere, odd bool
	// hardLinks are some of the second names that were not copied.
	hardLinks     []string
	hardLinkCount int
}

// Read reads one DirectAdmin user backup, with cpmove.Read's guards and
// bounds: the home goes to the sink as "home/...", with the main domain's
// public_html as the home's own, and the dumps as "mysql/NAME.sql".
//
// The old home keeps the website in domains/DOMAIN/public_html. Here it is
// in public_html, and domains/DOMAIN/public_html becomes a link to it, so a
// cron job or a PHP file that names the old full path still finds it.
//
// Read takes the file once, so backup/user.conf has to come before domains/;
// Open has no such need.
func Read(ctx context.Context, r io.Reader, limits cpmove.Limits, sink cpmove.Sink) (*cpmove.Archive, error) {
	return read(ctx, r, limits, sink, "")
}

func read(ctx context.Context, r io.Reader, limits cpmove.Limits, sink cpmove.Sink, main string) (*cpmove.Archive, error) {
	if ctx == nil || r == nil || sink == nil || limits.MaxEntries <= 0 {
		return nil, cpmove.ErrInvalid
	}
	rd := &reader{main: main, ctx: ctx, limits: limits, sink: sink, model: cpmove.NewHome(2*limits.MaxEntries, maxHomeCost),
		seen: map[string]bool{}, beside: map[string]bool{}, meta: map[string][]byte{}, dumps: map[string]bool{}, domains: map[string]bool{}, folders: map[string]bool{}}
	if err := cpmove.Members(ctx, r, limits, rd.entry); err != nil {
		return nil, err
	}
	return rd.archive()
}

// spend counts an entry's bytes, its header block and its padding.
func (rd *reader) spend(size int64) error {
	if rd.expanded += 512 + (size+511)&^511; rd.expanded > rd.limits.MaxExpandedBytes {
		return cpmove.ErrLimit
	}
	return nil
}

// root takes the "." entry or a top folder, which make nothing and may
// come once each.
func (rd *reader) root(name string, h *tar.Header) error {
	if h.Typeflag != tar.TypeDir {
		return cpmove.ErrArchive
	}
	return rd.keep(name)
}

// skip counts a name of which nothing is made.
func (rd *reader) skip(name string) error {
	rd.skipped++
	if rd.skippedCost += cpmove.NameCost(name); rd.skipped > skippedRatio*rd.limits.MaxEntries || rd.skippedCost > maxSkippedCost {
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
	if rd.nameCost += cpmove.NameCost(name); rd.nameCost > maxHomeCost {
		return cpmove.ErrLimit
	}
	rd.seen[name] = true
	return nil
}

func isFile(h *tar.Header) bool { return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA }

func (rd *reader) entry(name string, h *tar.Header, body io.Reader) error {
	if err := rd.spend(h.Size); err != nil {
		return err
	}
	if name == "." {
		return rd.root(name, h)
	}
	top, rest, _ := strings.Cut(name, "/")
	if top != "backup" && top != "domains" && top != "imap" && top != "non_readable_files" {
		return &Refusal{"The file holds a top folder that a DirectAdmin user backup does not have (backup, domains, imap, non_readable_files). Upload the file as DirectAdmin made it."}
	}
	if rest == "" {
		return rd.root(top, h)
	}
	switch top {
	case "imap":
		rd.mail = true
		return rd.skip(name)
	case "non_readable_files":
		if h.Typeflag != tar.TypeDir {
			rd.unreadable++
		}
		return rd.skip(name)
	case "domains":
		return rd.domainEntry(rest, h, body)
	}
	return rd.backupEntry(rest, h, body)
}

// backupEntry takes one member below backup/.
func (rd *reader) backupEntry(rest string, h *tar.Header, body io.Reader) error {
	parts := strings.Split(rest, "/")
	if len(parts) > 2 && parts[1] == "email" {
		rd.mail = true
		return rd.skip(rest)
	}
	if err := rd.keep("backup/" + rest); err != nil {
		return err
	}
	if !isFile(h) {
		return nil
	}
	if len(parts) == 1 {
		switch {
		case rest == "home.tar.zst" || rest == "home.tar.gz" || rest == "home.tar":
			return rd.home(h, body)
		case strings.HasPrefix(rest, "home.tar"):
			return &Refusal{"backup/" + clip(rest) + " is compressed in a form Sifruno does not read. On the old server, run: da config-set backup_gzip 1. Then make the backup again."}
		case strings.HasSuffix(rest, ".sql"):
			db := strings.TrimSuffix(rest, ".sql")
			if !cpsource.DatabasePattern.MatchString(db) {
				if len(rd.badDumps) >= maxDumps {
					return cpmove.ErrLimit
				}
				rd.badDumps = append(rd.badDumps, rest)
				return nil
			}
			// The home is one archive's or the other's: whether the database
			// is the account's is said once user.conf is read.
			if len(rd.dumps) >= maxDumps {
				return cpmove.ErrLimit
			}
			rd.dumps[db] = true
			return cpmove.Hand(rd.ctx, rd.sink, "mysql/"+db+".sql", 0600, h.Size, body)
		case strings.HasSuffix(rest, ".sql.gz"), strings.HasSuffix(rest, ".sql.zst"), strings.HasSuffix(rest, ".sql.bz2"), strings.HasSuffix(rest, ".sql.xz"):
			return &Refusal{"backup/" + clip(rest) + " is a compressed database dump, a form Sifruno does not read. Make the backup again with plain .sql dumps."}
		case strings.HasSuffix(rest, ".conf"):
			return rd.metadata(rest, h.Size, body)
		}
		return nil
	}
	if len(parts) != 2 || !cpsource.ValidDomain(parts[0]) {
		return nil
	}
	domain, file := parts[0], parts[1]
	switch file {
	case "domain.conf":
		if err := rd.domain(domain); err != nil {
			return err
		}
		return rd.metadata(rest, h.Size, body)
	case "subdomain.list", "domain.cert", "domain.key", "domain.cacert":
		return rd.metadata(rest, h.Size, body)
	case "ftp.passwd":
		rd.ftp = rd.ftp || h.Size > 0
	case domain + ".db":
		rd.zone = true
	case "domain.pointers":
		rd.pointers = rd.pointers || h.Size > 0
	}
	return nil
}

func (rd *reader) domain(name string) error {
	if !rd.domains[name] && len(rd.domains) >= maxDomains {
		return cpmove.ErrLimit
	}
	rd.domains[name] = true
	return nil
}

func (rd *reader) metadata(rest string, size int64, body io.Reader) error {
	if size > maxMetadataFile || len(rd.meta) >= maxMetadataFiles || rd.metaBytes+int(size) > maxMetadataTotal {
		return cpmove.ErrLimit
	}
	data, err := io.ReadAll(io.LimitReader(body, size))
	if err != nil {
		return cpmove.Sanitize(err)
	}
	if int64(len(data)) != size {
		return cpmove.ErrArchive
	}
	rd.metaBytes += len(data)
	rd.meta[rest] = data
	return nil
}

// domainEntry takes one member below domains/.
func (rd *reader) domainEntry(rest string, h *tar.Header, body io.Reader) error {
	if rd.main == "" {
		main := strings.ToLower(keyValues(rd.meta["user.conf"])["domain"])
		if !cpsource.ValidDomain(main) {
			return &Refusal{"The backup names no default domain before its website files (backup/user.conf, domain=). Upload the file as DirectAdmin made it, for an account that has a domain."}
		}
		rd.main = main
	}
	domain, sub, _ := strings.Cut(rest, "/")
	if rest == ".htaccess" && h.Typeflag != tar.TypeDir {
		// The broker's tier check reads it: the old web server applied it
		// to the website.
		if err := rd.keep("home/domains/.htaccess"); err != nil {
			return err
		}
		return rd.place("domains/.htaccess", h, body)
	}
	if !cpsource.ValidDomain(domain) {
		if (h.Typeflag == tar.TypeDir || sub != "") && !slices.Contains(rd.badDomains, domain) {
			if len(rd.badDomains) >= maxDomains {
				return cpmove.ErrLimit
			}
			rd.badDomains = append(rd.badDomains, domain)
		}
		return rd.skip(rest)
	}
	if h.Typeflag == tar.TypeDir || sub != "" {
		if err := rd.domain(domain); err != nil {
			return err
		}
	}
	first, _, below := strings.Cut(sub, "/")
	if domainSkips[first] {
		return rd.skip(rest)
	}
	if first == "private_html" && !below && h.Typeflag == tar.TypeSymlink {
		// DirectAdmin's usual link to public_html: this server serves
		// public_html for https too.
		if domain == rd.main && !strings.HasSuffix(strings.TrimSuffix(h.Linkname, "/"), "public_html") {
			rd.privateElsewhere = true
		}
		return rd.skip(rest)
	}
	if domain == rd.main && first == "public_html" && (below || h.Typeflag == tar.TypeDir) {
		rd.public = true
	}
	if domain == rd.main && first != "" && first != ".htaccess" && !domainFolders[first] && len(rd.beside) < maxBeside {
		rd.beside[first] = true
	}
	if domain == rd.main && first == "private_html" && isFile(h) {
		rd.private++
	}
	rel := "domains/" + rest
	if domain == rd.main && first == "public_html" {
		rel = sub
	}
	if err := rd.keep("home/" + rel); err != nil {
		return err
	}
	return rd.place(rel, h, body)
}

// home reads backup/home.tar.zst (or .gz, or bare), a TAR of the old home inside the backup,
// with the same guards. It may unpack to what the outer archive has left,
// and what it unpacks to counts against the outer one's bound.
func (rd *reader) home(h *tar.Header, body io.Reader) error {
	if rd.homeTar {
		return cpmove.ErrArchive
	}
	rd.homeTar = true
	limits := rd.limits
	limits.MaxArchiveBytes = max(h.Size, 1)
	if limits.MaxExpandedBytes -= rd.expanded; limits.MaxExpandedBytes <= 0 {
		return cpmove.ErrLimit
	}
	return cpmove.Members(rd.ctx, body, limits, func(rel string, h *tar.Header, body io.Reader) error {
		if err := rd.spend(h.Size); err != nil {
			return err
		}
		if rel == "." {
			return rd.root("home.tar:.", h)
		}
		first, _, below := strings.Cut(rel, "/")
		if homeSkips[first] {
			rd.homePublic = rd.homePublic || (first == "public_html" && below && isFile(h))
			rd.mail = rd.mail || (mailParts[first] && below)
			return rd.skip(rel)
		}
		if err := rd.keep("home/" + rel); err != nil {
			return err
		}
		return rd.place(rel, h, body)
	})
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
	rd.folders[rel] = true
	if rd.sink.Dir("home/"+rel, mode) != nil {
		return cpmove.ErrIO
	}
	return nil
}

// place records one entry of the new home and hands it to the sink.
func (rd *reader) place(rel string, h *tar.Header, body io.Reader) error {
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
		if rel == "public_html/.htaccess" && h.Size <= htaccess.MaxFileBytes {
			data, err := io.ReadAll(io.LimitReader(body, h.Size))
			if err != nil {
				return cpmove.Sanitize(err)
			}
			rd.htaccess = data
			body = bytes.NewReader(data)
		}
		if err := cpmove.Hand(rd.ctx, rd.sink, name, mode, h.Size, body); err != nil {
			return err
		}
	case tar.TypeSymlink:
		target := h.Linkname
		if inside, ok := strings.CutPrefix(rel, "public_html/"); ok {
			target = movedLink(rd.main, inside, target)
		}
		made, err := rd.model.Make(rel, cpmove.EntryLink, target)
		if err != nil || !made {
			return err
		}
		if rd.sink.Symlink(name, target) != nil {
			return cpmove.ErrIO
		}
		return nil
	case tar.TypeLink:
		if rd.websiteRules(rel) {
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

// movedLink is the text of a link of the website, at inside below
// public_html, for its new place: one folder below the home where it was
// three. A relative link that left public_html is followed from its old
// place and written from the new one, so it leads where it led; any other
// is kept as it is. A link that left the home still does.
func movedLink(domain, inside, target string) string {
	if target == "" || strings.HasPrefix(target, "/") {
		return target
	}
	old := "domains/" + domain + "/public_html"
	from := strings.Split(path.Dir(old+"/"+inside), "/")
	parts := strings.Split(path.Clean(target), "/")
	up := 0
	for up < len(parts) && parts[up] == ".." {
		up++
	}
	// from[:3] is domains/DOMAIN/public_html.
	if up <= len(from)-3 || up > len(from) {
		return target
	}
	to := path.Join(path.Join(from[:len(from)-up]...), path.Join(parts[up:]...))
	if to == old || strings.HasPrefix(to, old+"/") {
		to = "public_html" + strings.TrimPrefix(to, old)
	}
	return relative(path.Dir("public_html/"+inside), to)
}

// relative is the way from one folder of the home to a name in it; to may
// be "", the home itself.
func relative(from, to string) string {
	a, b := strings.Split(from, "/"), []string{}
	if to != "" {
		b = strings.Split(to, "/")
	}
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	out := path.Join(path.Join(slices.Repeat([]string{".."}, len(a)-n)...), path.Join(b[n:]...))
	if out == "" {
		return "."
	}
	return out
}

// linkOldPath makes domains/DOMAIN/public_html a link to public_html.
func (rd *reader) linkOldPath() error {
	for _, rel := range []string{"domains", "domains/" + rd.main} {
		if !rd.folders[rel] {
			if err := rd.dir(rel, 0750); err != nil {
				return err
			}
		}
	}
	rel := "domains/" + rd.main + "/public_html"
	made, err := rd.model.Make(rel, cpmove.EntryLink, "../../public_html")
	if err != nil || !made {
		return err
	}
	if rd.sink.Symlink("home/"+rel, "../../public_html") != nil {
		return cpmove.ErrIO
	}
	return nil
}

// websiteRules says whether rel is a .htaccess file the old web server
// applied to the website: one in it, or in a folder above it.
func (rd *reader) websiteRules(rel string) bool {
	switch rel {
	case ".htaccess", "domains/.htaccess", "domains/" + rd.main + "/.htaccess":
		return true
	}
	return path.Base(rel) == ".htaccess" && strings.HasPrefix(rel, "public_html/")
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
