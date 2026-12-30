package pleskbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"sifruno/internal/cpmove"
	"sifruno/internal/htaccess"
)

// homeSkips are the parts of the subscription's folder that are not the
// website: the folders of Plesk's chroot, logs, statistics, Plesk's own
// error pages, other people's folders, caches and keys (doc.go, [vhost]).
// The plan names each one that is there.
var homeSkips = map[string]bool{
	"bin": true, "dev": true, "etc": true, "lib": true, "lib64": true, "sbin": true, "tmp": true, "usr": true, "var": true,
	"logs": true, "statistics": true, "error_docs": true, "anon_ftp": true, "web_users": true,
	".ssh": true, ".trash": true, ".bash_history": true, ".lastlogin": true, ".gnupg": true, ".wp-cli": true,
}

// The two archives of the home.
const (
	fromUser uint8 = 1 << iota
	fromApache
)

// had is what the archives of the home listed under one name: which of them,
// the entry's type, and its size or its link's target.
type had struct {
	from, kind uint8
	size       int64
	target     string
}

type reader struct {
	ctx    context.Context
	limits cpmove.Limits
	sink   cpmove.Sink
	model  *cpmove.Home
	files  *contents
	site   *website

	seen                       map[string]had
	entries, skipped, nameCost int
	// expanded is what every archive read unpacks to, the outer one and those
	// in it, which share one bound; directives, the settings files judged.
	expanded, directives int64

	homeMade, public, statistics bool
	htaccess, wpConfig           []byte
	bigHtaccess                  bool
	homeBytes                    int64
	// dumps are the databases whose dump was read, and whether it is empty.
	dumps map[string]bool
	mail  bool
	// closed are the settings files of a person's own that restrict access
	// or serve another folder, by the folder of the site they are of (""
	// for the main one).
	closed map[string]string
	// hardLinks are some of the second names that were not copied.
	hardLinks     []string
	hardLinkCount int
	odd           bool
	left          map[string]bool
	// custom says that a settings file of a person's own is there that does
	// neither, whose rules are lost; settings that the main website's
	// settings files are in the backup at all.
	custom, settings bool
	// cgi says that there are files in the folder of CGI programs.
	cgi bool
	// lost are the parts of the backup nothing is made of, and apart the
	// folders of the sites whose files are in a part of their own.
	lost  map[string]bool
	apart map[string]bool
}

// read reads a Plesk backup whose settings file is known, with
// cpmove.Read's guards and bounds: the home goes to the sink as "home/...",
// with the website in "home/public_html", and the dumps as
// "mysql/NAME.sql".
func read(ctx context.Context, r io.Reader, limits cpmove.Limits, sink cpmove.Sink, files *contents, site *website) (*cpmove.Archive, error) {
	rd := &reader{ctx: ctx, limits: limits, sink: sink, files: files, site: site, model: cpmove.NewHome(2*limits.MaxEntries, maxHomeCost),
		seen: map[string]had{}, dumps: map[string]bool{}, closed: map[string]string{}, left: map[string]bool{}, lost: map[string]bool{}, apart: map[string]bool{}}
	if _, err := cpmove.MembersTail(ctx, r, limits, rd.entry); err != nil {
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

// skip counts an entry of which nothing is made.
func (rd *reader) skip(name string) error {
	rd.skipped++
	if rd.nameCost += cpmove.NameCost(name); rd.skipped > skippedRatio*rd.limits.MaxEntries || rd.nameCost > maxNameCost {
		return cpmove.ErrLimit
	}
	return nil
}

// inner reads an archive inside the backup, with the same guards. It may
// unpack to what the backup has left, and all that it unpacks to counts
// against the backup's bound: what lies behind its end too.
func (rd *reader) inner(h *tar.Header, body io.Reader, each func(name string, h *tar.Header, body io.Reader) error) error {
	limits := rd.limits
	limits.MaxArchiveBytes = max(h.Size, 1)
	if limits.MaxExpandedBytes -= rd.expanded; limits.MaxExpandedBytes <= 0 {
		return cpmove.ErrLimit
	}
	expanded, err := cpmove.MembersTail(rd.ctx, body, limits, each)
	rd.expanded += expanded
	return err
}

// entry takes one member of the backup itself.
func (rd *reader) entry(name string, h *tar.Header, body io.Reader) error {
	if err := rd.spend(h.Size); err != nil {
		return err
	}
	if err := rd.skip(name); err != nil {
		return err
	}
	p, ok := rd.files.parts[name]
	if !ok || h.Typeflag == tar.TypeDir {
		return nil
	}
	if !isFile(h) || p.size != h.Size {
		// The first read saw another file.
		return cpmove.ErrArchive
	}
	inside, ok := strings.CutPrefix(name, rd.files.base)
	if !ok {
		rd.lost[name] = true
		return nil
	}
	if db, ok := rd.site.dumps[name]; ok {
		return rd.dump(db, h, body)
	}
	switch dir := strings.TrimSuffix(path.Dir(inside), "."); {
	case p.kind == "xml":
	case dir == "" && p.what == "user-data":
		return rd.inner(h, body, func(rel string, h *tar.Header, body io.Reader) error { return rd.homeEntry(fromUser, rel, h, body) })
	case dir == "" && p.what == "apache-files":
		return rd.inner(h, body, func(rel string, h *tar.Header, body io.Reader) error { return rd.homeEntry(fromApache, rel, h, body) })
	case p.what == "conf":
		return rd.inner(h, body, func(rel string, h *tar.Header, body io.Reader) error { return rd.conf(dir, rel, h, body) })
	case p.what == "domainmail":
		rd.mail = true
	case strings.HasPrefix(dir, "databases/"):
		// Counted with the databases.
	default:
		site, ok := strings.CutPrefix(dir, "sites/")
		if ok && (p.what == "user-data" || p.what == "apache-files") && slices.ContainsFunc(rd.site.sites, func(o otherSite) bool { return siteFolder(o.name) == siteFolder(site) }) {
			rd.apart[siteFolder(site)] = true
			return nil
		}
		rd.lost[inside] = true
	}
	return nil
}

// dump takes a database's dump: an archive with the one SQL file in it.
func (rd *reader) dump(db string, h *tar.Header, body io.Reader) error {
	files := 0
	err := rd.inner(h, body, func(name string, h *tar.Header, body io.Reader) error {
		if h.Typeflag == tar.TypeDir {
			return nil
		}
		if files++; files > 1 || !isFile(h) {
			return &Refusal{"The backup's dump of the database " + clip(db) + " is not the one SQL file Plesk writes, so Sifruno does not read it. Make the backup again on the old server, or move the website over SSH: Move a website here, Another Linux server."}
		}
		rd.dumps[db] = h.Size == 0
		return cpmove.Hand(rd.ctx, rd.sink, "mysql/"+db+".sql", 0600, h.Size, body)
	})
	return err
}

// conf looks at the settings files a person may write for the web server.
// site is the folder of the site they are of, "" for the main one.
func (rd *reader) conf(site, rel string, h *tar.Header, body io.Reader) error {
	if err := rd.skip(rel); err != nil {
		return err
	}
	rd.settings = rd.settings || site == ""
	file := path.Base(rel)
	kind, ok := customFiles[file]
	if !ok || h.Typeflag == tar.TypeDir {
		return nil
	}
	if !isFile(h) || h.Size > maxMetadataFile {
		rd.closed[site] = file
		return nil
	}
	if rd.directives += h.Size; rd.directives > maxDirectives {
		return cpmove.ErrLimit
	}
	data, err := readAll(h.Size, body)
	if err != nil {
		return err
	}
	if restricted, elsewhere := closes(kind, data); restricted || elsewhere {
		rd.closed[site] = file
	}
	rd.custom = rd.custom || len(bytes.TrimSpace(data)) > 0
	return nil
}

// keep counts a name of the home, and refuses one that comes twice in one
// archive, or in both as two different things. again says that the other
// archive had it already: Plesk's pages do not say whether a file that
// Apache owns is in the archive of the person's files as well.
func (rd *reader) keep(from uint8, name string, h *tar.Header) (again bool, err error) {
	if rd.entries++; rd.entries > rd.limits.MaxEntries {
		return false, cpmove.ErrLimit
	}
	if rd.nameCost += cpmove.NameCost(name) + cpmove.NameCost(h.Linkname); rd.nameCost > maxNameCost {
		return false, cpmove.ErrLimit
	}
	now := had{from, h.Typeflag, h.Size, h.Linkname}
	if now.kind == tar.TypeRegA {
		now.kind = tar.TypeReg
	}
	before, twice := rd.seen[name]
	if twice && (before.from&from != 0 || before.kind != now.kind || before.size != now.size || before.target != now.target) {
		return false, cpmove.ErrArchive
	}
	now.from |= before.from
	rd.seen[name] = now
	return twice, nil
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

// homeEntry takes one entry of the subscription's folder, from the archive
// of the person's files or from that of the files Apache made, which are of
// the same folder.
func (rd *reader) homeEntry(from uint8, rel string, h *tar.Header, body io.Reader) error {
	if rel == "." {
		if h.Typeflag != tar.TypeDir {
			return cpmove.ErrArchive
		}
		return nil
	}
	first, rest, below := strings.Cut(rel, "/")
	switch {
	case homeSkips[first]:
		rd.left[first] = true
		return rd.skip(rel)
	case rel == "public_html" && h.Typeflag == tar.TypeSymlink && slices.Contains([]string{"httpdocs", rd.site.home + "/httpdocs"}, path.Clean(h.Linkname)):
		// The name some people give httpdocs: here it is that folder's.
		return rd.skip(rel)
	case first == "public_html":
		return &Refusal{"The website's folder on the old server holds a folder of its own named public_html, the name this server gives the website's files (httpdocs there). On the old server, give that folder another name, then make the backup again."}
	case first == "httpdocs" && !below && h.Typeflag == tar.TypeSymlink:
		return &Refusal{"The website's httpdocs folder is a link, not a folder, and Sifruno does not move such a website. On the old server, put the files in a real httpdocs folder, then make the backup again."}
	case first == "httpdocs" && !below && h.Typeflag != tar.TypeDir:
		return cpmove.ErrArchive
	case first == "cgi-bin":
		rd.cgi = rd.cgi || below && isFile(h)
	case first == "httpdocs":
		rd.public = true
		rd.statistics = rd.statistics || strings.HasPrefix(rest, "plesk-stat/")
		rel = path.Join("public_html", rest)
	}
	again, err := rd.keep(from, "home/"+rel, h)
	if err != nil || again {
		return err
	}
	return rd.place(rel, h, body)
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
			data, err := readAll(h.Size, body)
			if err != nil {
				return err
			}
			// wp-config.php holds the password: it is cleared once read
			// (wordPress).
			*keep = data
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

// linkOldName makes httpdocs a link to public_html, so that a scheduled task
// or a PHP file that names the old folder still finds it.
func (rd *reader) linkOldName() error {
	made, err := rd.model.Make("httpdocs", cpmove.EntryLink, "public_html")
	if err != nil || !made {
		return err
	}
	if rd.sink.Symlink("home/httpdocs", "public_html") != nil {
		return cpmove.ErrIO
	}
	return nil
}
