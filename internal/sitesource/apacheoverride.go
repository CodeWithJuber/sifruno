package sitesource

// Which .htaccess files of a website the old server's Apache read, and
// which lines it let them hold: the AllowOverride and AllowOverrideList
// lines of the main server's and the virtual host's <Directory> sections
// (apacheOverrides). HtaccessFolderPHP judges a folder's .htaccess PHP
// lines by them, UnreadHtaccess warns of a file Apache never read, and
// RefusedHtaccess of one whose other lines it refused or skipped
// (apacheoverride_directives.go).
//
// How Apache comes to them (github.com/apache/httpd, 2.4.58):
//
//   - AllowOverride and AllowOverrideList stand in a <Directory> section
//     (ACCESS_CONF; set_override and set_override_list in server/core.c).
//     Apache refuses them outside every section, so a server that runs has
//     none there, and keeps one in a <Location>, <Files> or <If> in that
//     section's configuration with a warning ("Useless use of
//     AllowOverride"), where it decides nothing about .htaccess files.
//     AllowOverride sets anew, each line, the groups of directives a
//     .htaccess may hold: Limit, Options (also Options=LIST), FileInfo,
//     AuthConfig, Indexes, All or None, and Nonfatal=Override, =Unknown or
//     =All, which make Apache skip a line it does not allow, or does not
//     know, instead of answering with an error. AllowOverrideList names
//     single directives a .htaccess may hold beside them.
//   - ap_directory_walk (server/request.c) walks from / down to the folder
//     of the file asked for. At each folder it merges the <Directory>
//     sections that name it, those without a regular expression only:
//     sorted by the number of their path's parts, and among those with as
//     many the main server's before the virtual host's, each in the order
//     Apache read them (merge_core_server_configs appends the virtual
//     host's sections to the main server's, and ap_core_reorder_directories
//     sorts them stably). A path with a wildcard names the folders it
//     matches part by part (apr_fnmatch with APR_FNM_PATHNAME). The last
//     AllowOverride and the last AllowOverrideList merged so far hold
//     (core_opts_merge). Unless neither lets the .htaccess hold anything
//     (AllowOverride None, and no AllowOverrideList or an empty one), Apache
//     then reads the folder's .htaccess, and a directive neither allows
//     makes it answer the request with 500 ("php_value not allowed here",
//     invoke_cmd in server/config.c). php_value and php_flag need Options:
//     mod_php declares them OR_OPTIONS (php-src sapi/apache2handler). A
//     <Directory ~> or <DirectoryMatch> section is merged after the walk,
//     once every .htaccess is read, so its AllowOverride decides nothing.
//   - Without any AllowOverride for the folder, Apache 2.4 keeps its
//     default: no group, but not None either (OR_UNSET|OR_NONE in
//     create_core_dir_config), so it reads the .htaccess and refuses every
//     line in it. Stock configurations set AllowOverride None for / and for
//     /var/www (Debian) or /var/www/html (RHEL), so a site's .htaccess
//     counts where its virtual host allows it, as most do with All.
//
// Apache 2.4.58 with mod_php 8.3 did exactly that on a running server: a
// virtual host's AllowOverride All under the main server's None applied a
// folder's php_value, as did Options=Indexes and AllowOverride None with
// AllowOverrideList php_value; with None, Apache did not read the file
// (its Require all denied did nothing either); FileInfo, and
// AllowOverrideList php_value for a php_flag line, answered 500 "not
// allowed here"; Nonfatal=Override skipped the line; a deeper <Directory>
// went over a shallower one, the main server's deeper one over the
// virtual host's; for the same folder the virtual host's went over the
// main server's; a <DirectoryMatch> and a <Directory ~> with AllowOverride
// All changed nothing; and with no AllowOverride at all Apache answered
// 500.

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"sifruno/internal/htaccess"
)

// Apache's AllowOverride groups as set_override keeps them
// (include/http_config.h, 2.4.58).
const (
	orLimit          = 1
	orOptions        = 2
	orFileInfo       = 4
	orAuthCfg        = 8
	orIndexes        = 16
	orUnset          = 32
	nonfatalOverride = 512
	nonfatalUnknown  = 1024
	orAll            = orLimit | orOptions | orFileInfo | orAuthCfg | orIndexes
)

// maxOverrideLines bounds the AllowOverride and AllowOverrideList lines
// Sifruno reads of the main server, and of one virtual host.
const maxOverrideLines = 128

// apacheOverride is one AllowOverride or AllowOverrideList line (list) of
// a <Directory> section: the folder the section names (dir, clean), or the
// pattern of a path with a wildcard Apache matches part by part (wild);
// the line's words, and where it stands ("FILE line N"). doubt, when not
// "", says why Sifruno cannot tell what the line set; within says it
// cannot tell which folders the section names either, beyond their being
// dir or below it.
type apacheOverride struct {
	dir    string
	wild   bool
	within bool
	list   bool
	words  []string
	at     string
	doubt  string
}

// overrideLine reads an AllowOverride or AllowOverrideList line n (name in
// lower case) of file whose outermost section is sec, in secFile; nested
// says other sections stand between them, and doubt why what the line set
// is not known ("" when it is). ok is false for a line that decides nothing
// about .htaccess files: one outside a <Directory>, or in a <Directory ~>
// or <DirectoryMatch>.
func overrideLine(file string, n *htaccess.Node, name string, sec *htaccess.Node, secFile string, nested bool, doubt string) (o apacheOverride, ok bool) {
	if sec == nil || !strings.EqualFold(sec.Name, "directory") || len(sec.Args) > 0 && sec.Args[0] == "~" {
		return apacheOverride{}, false
	}
	o = apacheOverride{list: name == "allowoverridelist", words: slices.Clone(n.Args), at: fmt.Sprintf("%s line %d", file, n.Line), doubt: doubt}
	switch {
	case literalDir(sec) != "":
		o.dir = literalDir(sec)
	case wildDir(sec) != "":
		o.dir, o.wild = wildDir(sec), true
	default:
		o.dir, o.within = cmp.Or(dirFolder(sec), "/"), true
		o.doubt = cmp.Or(o.doubt, "it stands in "+sectionAt(sec, secFile)+", whose path Sifruno does not match against the website's folders")
	}
	_, groupsOK := overrideGroups(o.words)
	_, listOK := overrideList(o.words)
	switch {
	case o.doubt != "":
	case nested:
		o.doubt = "it stands in a section within " + sectionAt(sec, secFile) + ", which Sifruno does not judge"
	case o.list && !listOK, !o.list && !groupsOK:
		o.doubt = "Apache refuses the line as written, so the old server cannot have run with it"
	}
	return o, true
}

// overrideLine keeps an AllowOverride or AllowOverrideList line n of the
// virtual host (name in lower case) in scope sc, whose first variable
// whose value is not known is unknown (nil for none), as the walk keeps
// the main server's (apacheWalk.override). Its <IfModule> sections are
// decided from Apache's list of loaded modules (ifModuleHolds); whether
// another condition held is not known.
func (s *ApacheSite) overrideLine(n *htaccess.Node, name string, sc apacheScope, unknown *apacheUnknown) {
	if len(sc.sections) == 0 {
		return
	}
	doubt := ""
	for _, c := range sc.conds {
		holds, why := s.php.mods.ifModuleHolds(c)
		switch {
		case why != "":
			doubt = cmp.Or(doubt, "it stands inside "+sectionAt(c, s.File)+", "+why)
		case !holds:
			return
		}
	}
	if unknown != nil {
		doubt = cmp.Or(doubt, unknown.known())
	}
	if u := s.unknownIn(sc.sections[0]); u != nil {
		doubt = cmp.Or(doubt, "it stands in "+sectionAt(sc.sections[0], s.File)+": "+u.known())
	}
	o, ok := overrideLine(s.File, n, name, sc.sections[0], s.File, len(sc.sections) > 1, doubt)
	switch {
	case !ok:
	case len(s.overrideLines) == maxOverrideLines:
		s.overrideWhy = "the virtual host holds more AllowOverride lines than Sifruno reads (" + strconv.Itoa(maxOverrideLines) + ")"
	default:
		s.overrideLines = append(s.overrideLines, o)
	}
}

// override takes an AllowOverride or AllowOverrideList line n of file
// (name in lower case) where the walk stands: the main server's in
// ApacheMain.overrides; a virtual host's own lines are apacheSite's
// (ApacheSite.overrideLine), and one in a file a virtual host includes,
// whose sections the walk does not follow, leaves that virtual host's not
// known. A line outside every section Apache refuses, so the server that
// runs has none.
func (w *apacheWalk) override(file string, n *htaccess.Node, name string, at apacheAt) {
	switch {
	case at.skip:
		return
	case at.vhost != nil:
		if at.included {
			w.overrideDoubt(at, "the virtual host includes "+clip(file)+", which holds "+n.Name+" at line "+strconv.Itoa(n.Line)+", and Sifruno does not follow the sections of a file a virtual host includes")
		}
		return
	case len(at.sections) == 0:
		return
	}
	sec := at.sections[0]
	doubt := ""
	unknown := slices.IndexFunc(at.sections, func(s apacheSection) bool { return w.unresolved[s.n] != nil })
	switch {
	case at.cond != nil:
		doubt = "it stands inside " + at.condText()
	case unknown >= 0:
		s := at.sections[unknown]
		doubt = "it stands in " + sectionAt(s.n, s.file) + ": " + w.unresolved[s.n].known()
	case w.unresolved[n] != nil:
		doubt = w.unresolved[n].known()
	}
	o, ok := overrideLine(file, n, name, sec.n, sec.file, len(at.sections) > 1, doubt)
	switch {
	case !ok:
	case len(w.m.overrides) == maxOverrideLines:
		w.m.overrideWhy = cmp.Or(w.m.overrideWhy, "Apache's main server holds more AllowOverride lines than Sifruno reads ("+strconv.Itoa(maxOverrideLines)+")")
	default:
		w.m.overrides = append(w.m.overrides, o)
	}
}

// overrideDoubt records why an AllowOverride line Apache may have read
// where the walk stands is not known: for the virtual host it stands in,
// or for every one.
func (w *apacheWalk) overrideDoubt(at apacheAt, why string) {
	if at.vhost != nil {
		w.m.vhostOverrides[at.key] = cmp.Or(w.m.vhostOverrides[at.key], why)
		return
	}
	w.m.overrideWhy = cmp.Or(w.m.overrideWhy, why)
}

// allowOverride gives the site what decides which of its .htaccess files
// Apache read (apacheOverrides): the main server's lines, then the virtual
// host's own, sorted stably by the depth of their sections' folders, as
// Apache merges the <Directory> sections. Call it after variables, which
// reads the virtual host again.
func (m *ApacheMain) allowOverride(s *ApacheSite) {
	key := vhostKey(s.File, s.Line)
	o := &apacheOverrides{root: siteRoot(s)}
	switch {
	case !m.listed:
		o.why = "the old server's Apache did not list the files it reads (httpd -t -D DUMP_INCLUDES), so the AllowOverride lines of its main server are not known"
	case m.overrideWhy != "":
		o.why = m.overrideWhy
	case m.vhosts[key] == nil:
		o.why = "Sifruno did not find the virtual host in the files Apache lists it reads (httpd -t -D DUMP_INCLUDES), so the AllowOverride lines that hold for it are not known"
	case m.vhostOverrides[key] != "":
		o.why = m.vhostOverrides[key]
	case s.overrideWhy != "":
		o.why = s.overrideWhy
	case o.root == "":
		o.why = "the website's DocumentRoot (" + clip(s.Root) + ") is not one folder as written"
	}
	o.lines = append(slices.Clone(m.overrides), s.overrideLines...)
	slices.SortStableFunc(o.lines, func(a, b apacheOverride) int { return cmp.Compare(dirDepth(a.dir), dirDepth(b.dir)) })
	s.overrides = o
}

// ifModuleHolds decides a condition n around a virtual host's line from
// Apache's list of loaded modules: an <IfModule> that names one module,
// with or without "!", which Apache decides by the modules loaded so far,
// and every LoadModule line of a stock configuration stands before its
// virtual hosts. why says, for a note, why Sifruno cannot tell.
func (m ApacheModules) ifModuleHolds(n *htaccess.Node) (holds bool, why string) {
	if !strings.EqualFold(n.Name, "ifmodule") || len(n.Args) != 1 {
		return false, "which Apache reads only when its condition holds, and whether it held on the old server is not known"
	}
	name, not := strings.CutPrefix(n.Args[0], "!")
	id, ok := m.moduleName(name)
	switch {
	case m.modules == nil:
		return false, "which Apache reads only when that module is loaded (or, with !, is not), and the old server's Apache did not list the modules it loads (httpd -M)"
	case !ok:
		return false, "which Apache reads only when that module is loaded (or, with !, is not), and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M)"
	}
	return (id != "" && m.listed(id)) != not, ""
}

// line names the line in a note: "AllowOverride FileInfo (FILE line N)".
func (o *apacheOverride) line() string {
	name := "AllowOverride"
	if o.list {
		name = "AllowOverrideList"
	}
	return strings.TrimSpace(name+" "+clip(strings.Join(o.words, " "))) + " (" + o.at + ")"
}

// wildDir is the path of a <Directory> section with a wildcard that
// Apache's apr_fnmatch and path.Match read alike, clean: absolute, with
// "*" and "?" and none of "[", "\", "$", "%" or "~".
func wildDir(sec *htaccess.Node) string {
	if !strings.EqualFold(sec.Name, "directory") || len(sec.Args) != 1 {
		return ""
	}
	d := sec.Args[0]
	if !strings.HasPrefix(d, "/") || !strings.ContainsAny(d, "*?") || strings.ContainsAny(d, "[\\$%~") {
		return ""
	}
	return path.Clean(d)
}

// dirDepth is the number of parts of a clean absolute path, which orders
// the <Directory> sections Apache merges: 0 for /.
func dirDepth(d string) int {
	if d == "/" {
		return 0
	}
	return strings.Count(d, "/")
}

// holds says whether the line's section names folder f (clean, absolute)
// or a folder above it, as ap_directory_walk matches it; maybe says
// Sifruno cannot tell.
func (o *apacheOverride) holds(f string) (holds, maybe bool) {
	switch {
	case o.within:
		return false, withinDir(f, o.dir)
	case !o.wild:
		return withinDir(f, o.dir), false
	}
	k := dirDepth(o.dir)
	parts := strings.Split(strings.TrimPrefix(f, "/"), "/")
	if f == "/" {
		parts = nil
	}
	if len(parts) < k {
		return false, false
	}
	ok, err := path.Match(o.dir, "/"+strings.Join(parts[:k], "/"))
	return ok && err == nil, err != nil
}

// overrideGroups is what an AllowOverride line sets, as set_override reads
// it: each word by its part before "=", without regard to case; ok is
// false for a line Apache refuses ("Illegal override option").
func overrideGroups(words []string) (groups int, ok bool) {
	for _, w := range words {
		k, v, eq := strings.Cut(w, "=")
		switch strings.ToLower(k) {
		case "limit":
			groups |= orLimit
		case "options":
			groups |= orOptions
		case "fileinfo":
			groups |= orFileInfo
		case "authconfig":
			groups |= orAuthCfg
		case "indexes":
			groups |= orIndexes
		case "nonfatal":
			if !eq {
				return 0, false
			}
			switch strings.ToLower(v) {
			case "override":
				groups |= nonfatalOverride
			case "unknown":
				groups |= nonfatalUnknown
			case "all":
				groups |= nonfatalOverride | nonfatalUnknown
			}
		case "none":
			groups = 0
		case "all":
			groups = orAll
		default:
			return 0, false
		}
	}
	return groups, true
}

// overrideList is the directives an AllowOverrideList line lets a
// .htaccess hold, in lower case (Apache looks them up without regard to
// case); ok is false for a line Apache refuses (None beside a name). Apache
// drops a name no loaded module declares as it reads the line; Sifruno
// keeps it.
func overrideList(words []string) (list map[string]bool, ok bool) {
	list = map[string]bool{}
	for _, w := range words {
		if strings.EqualFold(w, "none") {
			return list, len(words) == 1
		}
		list[strings.ToLower(w)] = true
	}
	return list, true
}

// apacheOverrides is what decides which .htaccess files of one virtual
// host the old server's Apache read (ApacheMain.Inherit gives it,
// ApacheSite.overrides): the site's DocumentRoot as a clean path (root),
// the AllowOverride and AllowOverrideList lines of the main server's and
// the virtual host's <Directory> sections in the order Apache merges them,
// and, when not "", why none of it can be judged.
type apacheOverrides struct {
	root  string
	lines []apacheOverride
	why   string
}

// htaccessRead is what the old server's Apache let a folder's .htaccess
// hold: groups and list as the walk left them for the folder (groups
// starts as Apache's default, orUnset), and the lines that set them last,
// by and byList (nil for none). known is false when Sifruno cannot tell;
// why then says why.
type htaccessRead struct {
	known      bool
	why        string
	groups     int
	list       map[string]bool
	by, byList *apacheOverride
}

// read says Apache read the .htaccess.
func (r htaccessRead) read() bool { return r.groups != 0 || len(r.list) > 0 }

// allows says a .htaccess line with this directive (in lower case) did not
// make Apache answer with an error for AllowOverride, once it read the
// file.
func (r htaccessRead) allows(directive string) bool {
	return r.groups&orOptions != 0 || r.list[directive]
}

// folder is what Apache let the .htaccess of the site's folder at urlPath
// ("/blog/", "/" for the document root) hold.
func (o *apacheOverrides) folder(urlPath string) htaccessRead {
	switch {
	case o == nil:
		return htaccessRead{why: "Sifruno did not read Apache's configuration outside the virtual host"}
	case o.why != "":
		return htaccessRead{why: o.why}
	}
	f := path.Clean(o.root + "/" + urlPath)
	r := htaccessRead{known: true, groups: orUnset}
	// groupsWhy and listWhy say a line Sifruno cannot judge may have set
	// the groups or the list last.
	var groupsWhy, listWhy string
	for i := range o.lines {
		l := &o.lines[i]
		holds, maybe := l.holds(f)
		why := l.line() + " may hold for the folder, and Sifruno cannot tell what it set: " + l.doubt
		switch {
		case maybe:
			return htaccessRead{why: why}
		case !holds:
		case l.doubt != "" && l.list:
			listWhy = why
		case l.doubt != "":
			groupsWhy = why
		case l.list:
			r.list, _ = overrideList(l.words)
			r.byList, listWhy = l, ""
		default:
			r.groups, _ = overrideGroups(l.words)
			r.by, groupsWhy = l, ""
		}
	}
	if why := cmp.Or(groupsWhy, listWhy); why != "" {
		return htaccessRead{why: why}
	}
	return r
}

// htaccessRead is what the old server's Apache let the .htaccess of the
// site's folder at urlPath hold, by each of the virtual hosts that serve
// it (apacheOverrides.folder): not known when one of them does not know,
// or when they differ.
func (s ServerSite) htaccessRead(urlPath string) htaccessRead {
	if len(s.overrides) == 0 {
		return htaccessRead{why: "Sifruno did not read Apache's configuration outside the virtual host"}
	}
	r := s.overrides[0].folder(urlPath)
	for _, o := range s.overrides[1:] {
		x := o.folder(urlPath)
		switch {
		case !r.known:
			return r
		case !x.known:
			return x
		case x.read() != r.read() || x.allows("php_value") != r.allows("php_value") || x.allows("php_flag") != r.allows("php_flag") || x.groups&(nonfatalOverride|nonfatalUnknown) != r.groups&(nonfatalOverride|nonfatalUnknown):
			return htaccessRead{why: "the website's virtual hosts give the folder different AllowOverride lines (" + r.lines() + "; " + x.lines() + ")"}
		}
	}
	return r
}

// lines names the lines that hold for the folder, for a note.
func (r htaccessRead) lines() string {
	t := "no AllowOverride line"
	if r.by != nil {
		t = r.by.line()
	}
	if r.byList != nil {
		t += " and " + r.byList.line()
	}
	return t
}

// neverRead says why Apache did not read the .htaccess of place ("the
// folder", "the website's document root"); r.by is set: without an
// AllowOverride line Apache reads it.
func (r htaccessRead) neverRead(place string) string {
	return r.by.line() + " holds for " + place + ", with no AllowOverrideList"
}

// refused says why Apache answered with an error for a PHP line with
// directive (in lower case) that it read in the .htaccess of place ("the
// folder", "the website's document root").
func (r htaccessRead) refused(directive, place string) string {
	return r.refusedFor(directive, place, "it needs Options")
}

// refusedFor says why Apache answered with an error for a line with
// directive that it read in the .htaccess of place, which AllowOverride
// allows as needs says ("it needs Options").
func (r htaccessRead) refusedFor(directive, place, needs string) string {
	t := "no AllowOverride line holds for " + place + ", and without one Apache 2.4 lets a .htaccess hold no directive"
	if r.by != nil {
		t = r.by.line() + " holds there and does not allow " + directive + " (" + needs + ")"
	}
	if r.byList != nil {
		t += ", nor does " + r.byList.line()
	}
	return t
}

// rulesRead is htaccessRead for the lines of the .htaccess of the site's
// folder at urlPath other than its PHP lines: not known when the virtual
// hosts that serve the site give the folder different groups or lists.
func (s ServerSite) rulesRead(urlPath string) htaccessRead {
	r := s.htaccessRead(urlPath)
	if !r.known {
		return r
	}
	for _, o := range s.overrides[1:] {
		if x := o.folder(urlPath); x.groups != r.groups || !maps.Equal(x.list, r.list) {
			return htaccessRead{why: "the website's virtual hosts give the folder different AllowOverride lines (" + r.lines() + "; " + x.lines() + ")"}
		}
	}
	return r
}

// UnreadHtaccess warns of each .htaccess file (files, from the scan of the
// site's document root) that the old server's Apache never read, because
// AllowOverride None held for its folder and no AllowOverrideList named a
// directive for it (htaccessRead): its lines did nothing there, and the
// copy carries those the move carries from any .htaccess, so a person
// checks the folder before cutover. A file with no line but PHP lines,
// which HtaccessFolderPHP, or HtaccessRootPHP for the root .htaccess,
// leaves out and names, is not one; nor is one of a site served by
// another web server, or whose Apache Sifruno cannot judge. At most
// maxFolderBrokenFiles, and one more that counts the rest.
func UnreadHtaccess(site ServerSite, files []htaccess.FileResult) []htaccess.FileWarning {
	if site.Server != "apache" {
		return nil
	}
	var out []htaccess.FileWarning
	left := 0
	for _, f := range files {
		if !slices.ContainsFunc(f.Findings, func(g htaccess.Finding) bool { return g.FolderPHP == nil }) {
			continue
		}
		r := site.htaccessRead(f.URLPath)
		switch {
		case !r.known || r.read():
		case len(out) == maxFolderBrokenFiles:
			left++
		default:
			out = append(out, htaccess.FileWarning{File: f.Path, Directive: "AllowOverride", Reason: "the old server's Apache never read this file, because " + r.neverRead("the folder") + ", so its rules did nothing there. The copy applies the rules Sifruno carries from it to the folder " + clip(f.URLPath) + " and those below it: check them before cutover, and if they are not wanted, delete the file on the old server before the move."})
		}
	}
	if left > 0 {
		out = append(out, htaccess.FileWarning{Directive: "AllowOverride", Reason: strconv.Itoa(left) + " more .htaccess files the old server's Apache never read (AllowOverride None held for their folders) hold rules the copy applies. Check those folders before cutover."})
	}
	return out
}

// RefusedHtaccess warns of each .htaccess file (files, from the scan of
// the site's document root) that the old server's Apache read and that
// held a line, beside its PHP lines, that AllowOverride and
// AllowOverrideList did not let it hold, or that no module Apache loaded
// declares (judgeHtaccess, apacheoverride_directives.go): Apache answered
// every request for its folder and the folders below it, or for the
// website, with 500, or, where Nonfatal held, skipped the line, which did
// nothing there. The move carries the file's rules as it did before, so
// that folder answers on the copy, and a person checks it before cutover.
// A file the scan found malformed is not one, nor one whose PHP lines
// HtaccessFolderPHP (folderLines), or HtaccessRootPHP for the root
// .htaccess (rootLines), warns of already, nor one of a site served by
// another web server, or whose Apache Sifruno cannot judge: its main
// server's configuration not read, or virtual hosts that give the folder
// different lines (rulesRead). At most maxFolderBrokenFiles, and one more
// that counts the rest.
func RefusedHtaccess(site ServerSite, files []htaccess.FileResult, rootLines, folderLines []htaccess.FolderPHPLine) []htaccess.FileWarning {
	if site.Server != "apache" {
		return nil
	}
	warned := map[string]bool{}
	for _, b := range []struct {
		lines []htaccess.FolderPHPLine
		root  bool
	}{{rootLines, true}, {folderLines, false}} {
		_, _, _, broken := site.htaccessPHP(b.lines, b.root)
		maps.Copy(warned, broken)
	}
	var out []htaccess.FileWarning
	left := 0
	for _, f := range files {
		if f.Error != "" || len(f.Problems) > 0 || warned[f.Path] {
			continue
		}
		r := site.rulesRead(f.URLPath)
		if !r.known || !r.read() {
			continue
		}
		w, ok := r.refusedWarning(f, site.mods)
		switch {
		case !ok:
		case len(out) == maxFolderBrokenFiles:
			left++
		default:
			out = append(out, w)
		}
	}
	if left > 0 {
		out = append(out, htaccess.FileWarning{Directive: "AllowOverride", Reason: strconv.Itoa(left) + " more .htaccess files hold lines the old server's Apache did not let them hold, or did not know, so it answered their folders with 500 or skipped those lines, and the copy applies them. Check those folders before cutover."})
	}
	return out
}
