package htaccess

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// PHP settings an Apache server with mod_php gave one folder of a website
// below its document root, which a move carries into an OpenLiteSpeed
// context for the folder (SiteConversion.PHPFolders, olsweb phpfolders.go).
// mod_php took them from two places:
//
//   - a <Directory> section of the virtual host that names the folder
//     (sitesource's readPHP keeps its php_value, php_flag, php_admin_value
//     and php_admin_flag lines, judged as the virtual host's other lines);
//   - the folder's own .htaccess: its php_value and php_flag lines at the
//     top level or inside <IfModule> sections Apache reads, as the root
//     .htaccess's are read (the scan's Finding.FolderPHP, which
//     ConvertSite gathers into SiteConversion.FolderLines, and
//     HtaccessFolderPHPLines for one file). Apache takes php_admin_value
//     and php_admin_flag from its own configuration only (ACCESS_CONF |
//     RSRC_CONF in php-src sapi/apache2handler), never from a .htaccess:
//     there it answers every request for the folder with an error (500,
//     "php_admin_value not allowed here"), so none carries from there and
//     the scan refuses the line.
//
// mod_php declares php_value and php_flag for .htaccess files too
// (OR_OPTIONS), so with a PHP module loaded Apache took a folder's lines.
// Only mod_php then applied them: PHP-FPM, CGI and FastCGI PHP read no
// .htaccess file, so for a site whose PHP ran there the lines did nothing
// (Apache skipped them in an <IfModule> for PHP's module, and with no
// module that declares them it answered every request for the folder with
// an error instead: "Invalid command 'php_value'"). Apache 2.4.58 with
// mod_php 8.3.6, and with PHP-FPM 8.3.6 behind proxy_fcgi, did so on a
// running server. sitesource's HtaccessFolderPHP judges a site's lines by
// its PHP and its lines' <IfModule> sections, and FolderPHPFileNotes names
// those that do not carry, one note per file. A move from another server
// judges the root .htaccess's lines the same way (HtaccessRootPHP, on
// SiteConversion.RootLines, which RootPHPSettings makes the site's own).
//
// For a request, ap_directory_walk (server/request.c of
// github.com/apache/httpd, 2.4.58) merges, from the document root down to
// the folder of the file asked for, at each folder first the <Directory>
// sections for it, in the order they stand, and then its .htaccess, over
// the configuration of the whole site. mod_php lays each of them over what
// came before (merge_php_config): a later entry replaces an earlier one
// unless the earlier one is a php_admin line and the later one is not
// (should_overwrite_per_dir_entry), and within one section or one file the
// last line for a name wins, whatever its kind (real_value_hnd; php-src
// sapi/apache2handler/apache_config.c, PHP-8.3). FolderPHPSettings replays
// that merge over the website's own settings, folder by folder, and the
// copy's plain contexts cascade the same way (olsweb phpfolders.go): a
// deeper folder wins, and a php_admin line above it locks the setting. So
// each folder carries the settings whose value, as the copy writes it,
// differs from what the copy gives the folder without a context of its
// own: what the old server gave that folder over its parent.
//
// A line carries by the rule its kind of line follows for the whole site:
// a <Directory> line as a line of the virtual host (ApachePHPSettings), a
// .htaccess line as a line of the root .htaccess (CarryPHP). A line that
// does not carry is a note with the same reason, and a line that did
// nothing on the old server (a later line for the name in the same place,
// a lock above it) is a note saying so. A line that made PHP run a file
// before or after every script of the folder (auto_prepend_file,
// auto_append_file) is a warning a person checks before cutover, from a
// <Directory> section or a .htaccess alike. A <Directory> section's
// php_flag engine off is a note too: carried, OpenLiteSpeed would answer
// the folder's PHP files with 403 Forbidden where mod_php sent them as
// text, a stricter change than a move makes on its own (a .htaccess's is
// an access rule the scan judges). A folder whose name this server does
// not put in its configuration (the alphabet of protected folders,
// validRulePath), and a folder with more than MaxSitePHPSettings settings
// of its own or past MaxSitePHPFolders or MaxSiteFolderPHPSettings, are a
// note each, not a refusal of the site.

// FolderPHPLine is one PHP line mod_php applied to one folder below the
// document root and the folders below it, or, with Path "/", one line of
// the root .htaccess that carries for the whole site
// (SiteConversion.RootLines). Path is the folder as a
// protected folder's ("/blog/wp-admin/"); File and Line are where the line
// stands; Directive is php_value, php_flag, php_admin_value or
// php_admin_flag, in lower case, and Name and Value are its two words as
// Apache read them. Section names the virtual host's <Directory> section
// the line stands in ("<Directory /var/www/blog/wp-admin> (FILE line 8)"),
// and is empty for a line of the folder's .htaccess. Modules are, for a
// .htaccess line, the names the <IfModule> sections around it give,
// outermost first ("mod_php.c"): Apache applied the line only when each
// named a loaded module. None is negated or names LiteSpeed: the scan
// refuses a line in such a section.
type FolderPHPLine struct {
	Path      string   `json:"path"`
	File      string   `json:"file"`
	Line      int      `json:"line"`
	Directive string   `json:"directive"`
	Name      string   `json:"name"`
	Value     string   `json:"value"`
	Section   string   `json:"section,omitempty"`
	Modules   []string `json:"if_module,omitempty"`
}

// FolderPHPNote is a line FolderPHPSettings does not carry, or a folder it
// leaves out: Text says what, why and what to do, as a whole sentence;
// File and Line say where.
type FolderPHPNote struct {
	File string
	Line int
	Text string
}

// FolderPHPResult is FolderPHPSettings' answer: the folders the copy
// carries PHP settings for, sorted by path, each folder's settings by
// name; a note for each line or folder that is not carried; and a warning
// for each <Directory> or .htaccess line that made PHP run a file before
// or after every script of a folder (auto_prepend_file, auto_append_file),
// which a person checks before cutover as the virtual host's own.
type FolderPHPResult struct {
	Folders  []FolderPHP
	Notes    []FolderPHPNote
	Warnings []FileWarning
}

// maxFolderPHPNotes bounds the notes FolderPHPSettings gives; one more
// says how many it left out.
const maxFolderPHPNotes = 64

// HtaccessFolderPHPLines reads the php_value and php_flag lines of the
// .htaccess f of the folder at urlPath ("/blog/wp-admin/"), named file,
// that mod_php applied to the folder: two-word lines at the file's top
// level or inside <IfModule> sections Apache reads, the lines the root
// .htaccess carries for the whole site (convertPHP, movable), as the scan
// finds them (Finding.FolderPHP). A line in another section (<Files>,
// <If>, a negated or LiteSpeed <IfModule>) applied to part of the folder
// only, or not at all; a php_admin line Apache refuses in a .htaccess; a
// line without two words Apache refuses too; and php_flag engine off is
// an access rule the scan judges as one: the scan names each of them
// already, so none is read here. The site root's own file (urlPath "/") is
// the site's, not a folder's, and a file with lines Apache cannot read
// (Problems) applied none: Apache answers every request in its folder with
// an error, and the scan refuses the site for it.
func HtaccessFolderPHPLines(f *File, file, urlPath string) []FolderPHPLine {
	if f == nil || urlPath == "/" || len(f.Problems) > 0 {
		return nil
	}
	return fileFolderLines(Classify(f, file, urlPath))
}

// fileFolderLines are a classified file's folder PHP lines, in the order
// they stand.
func fileFolderLines(r FileResult) []FolderPHPLine {
	var out []FolderPHPLine
	for _, g := range r.Findings {
		if g.FolderPHP != nil {
			out = append(out, *g.FolderPHP)
		}
	}
	return out
}

// folderEntry is the line that holds a setting at a folder on the old
// server, as the merge leaves it: its key, whether it is a php_admin line,
// the setting the copy writes for it (nil when it does not carry), where
// it stands, and the folder it is for ("" for the whole site).
type folderEntry struct {
	admin   bool
	carried *PHPSetting
	where   string
	folder  string
	line    *FolderPHPLine
}

// FolderPHPSettings merges a website's folder lines (the virtual host's
// <Directory> lines and the folders' .htaccess lines, in any order) as
// mod_php did, over the website's own settings as the copy carries them
// (root, each with its lock) and the names the old server locked for the
// whole website without the copy carrying the line (rootLocked: the
// virtual host's or main server's php_admin lines that do not carry, each
// with its file, line and setting name in Directive), and returns what the
// copy carries for each folder (the package comment above).
func FolderPHPSettings(lines []FolderPHPLine, root []PHPSetting, rootLocked []FileWarning) FolderPHPResult {
	var out FolderPHPResult
	var notes []FolderPHPNote
	note := func(l FolderPHPLine, text string) {
		notes = append(notes, FolderPHPNote{File: l.File, Line: l.Line, Text: text})
	}
	notCarried := func(l FolderPHPLine, why string) {
		note(l, "The PHP setting "+clipName(l.Name)+" for the folder "+l.Path+", "+lineSource(l)+", is not carried: "+strings.TrimSuffix(why, ".")+".")
	}

	// The whole site's settings: on the old server (old) and on the copy
	// (copied).
	old := map[string]folderEntry{}
	copied := map[string]PHPSetting{}
	for _, s := range root {
		s := s
		old[s.Name] = folderEntry{admin: s.Admin, carried: &s, where: fmt.Sprintf("%s line %d", s.File, s.Line)}
		copied[s.Name] = s
	}
	for _, w := range rootLocked {
		e := old[w.Directive]
		e.admin, e.where = true, fmt.Sprintf("%s line %d", w.File, w.Line)
		old[w.Directive] = e
	}

	// Each folder's lines, its <Directory> sections in the order they
	// first stand and then its .htaccess.
	byPath := map[string][]FolderPHPLine{}
	var paths []string
	for _, l := range lines {
		if _, seen := byPath[l.Path]; !seen {
			paths = append(paths, l.Path)
		}
		byPath[l.Path] = append(byPath[l.Path], l)
	}
	// Sorted by path, a folder comes after every folder above it.
	slices.Sort(paths)
	olds := map[string]map[string]folderEntry{}
	copies := map[string]map[string]PHPSetting{}
	// above is the nearest folder above path in m, or "" for none.
	above := func(path string, has func(string) bool) string {
		for p := strings.TrimSuffix(path, "/"); ; {
			i := strings.LastIndexByte(p, '/')
			if i <= 0 {
				return ""
			}
			p = p[:i]
			if has(p + "/") {
				return p + "/"
			}
		}
	}
	total := 0
	for _, path := range paths {
		folderLines := byPath[path]
		if !validRulePath(path) {
			first := folderLines[0]
			notes = append(notes, FolderPHPNote{File: first.File, Line: first.Line, Text: "The PHP settings the old server gave the folder " + clipName(path) + " (" + lineSource(first) + more(len(folderLines)-1) + ") are not carried: the folder's name has characters this server does not use in its web server configuration (letters, digits and . _ @ ~ - only, no part that starts with a dot, 200 characters at most). On the copy the folder runs with the PHP settings of the folder above it: check its pages before cutover."})
			continue
		}
		base := old
		if p := above(path, func(p string) bool { _, ok := olds[p]; return ok }); p != "" {
			base = olds[p]
		}
		eff := maps(base)
		for _, layer := range folderLayers(folderLines) {
			last := map[string]int{}
			for i, l := range layer {
				last[lineKey(l)] = i
			}
			for i, l := range layer {
				key := lineKey(l)
				if j := last[key]; j != i {
					notCarried(l, "a later line there (line "+strconv.Itoa(layer[j].Line)+") sets it again, and mod_php keeps the later line")
					continue
				}
				admin := strings.HasPrefix(l.Directive, "php_admin_")
				prev, ok := eff[key]
				if ok && prev.admin && !admin {
					notCarried(l, lockedBy(prev, path)+", which a "+l.Directive+" line for the folder cannot change, so the line did nothing there")
					continue
				}
				if ok && prev.folder == path && prev.line != nil && prev.carried != nil {
					notCarried(*prev.line, "line "+strconv.Itoa(l.Line)+" "+lineSource(l)+" sets it again for the folder, and Apache applies "+laterPlace(*prev.line, l))
				}
				e, keep := judgeFolderLine(l, &out, notCarried, note)
				if !keep {
					// A line that turns PHP off, or that does nothing on
					// either server: the line before it no longer holds.
					delete(eff, key)
					continue
				}
				e.admin, e.folder, e.line = admin, path, &l
				eff[key] = e
			}
		}
		olds[path] = eff

		// What the copy gives the folder without a context of its own,
		// and what the folder carries over it.
		parent := copied
		if p := above(path, func(p string) bool { _, ok := copies[p]; return ok }); p != "" {
			parent = copies[p]
		}
		var settings []PHPSetting
		for _, e := range eff {
			if e.carried == nil {
				continue
			}
			if p, ok := parent[e.carried.Name]; ok && p.Value == e.carried.Value && p.Flag == e.carried.Flag && p.Admin == e.carried.Admin {
				continue
			}
			settings = append(settings, *e.carried)
		}
		if len(settings) == 0 {
			continue
		}
		if len(settings) > MaxSitePHPSettings || len(out.Folders) == MaxSitePHPFolders || total+len(settings) > MaxSiteFolderPHPSettings {
			first := folderLines[0]
			why := "this server carries PHP settings for at most " + strconv.Itoa(MaxSitePHPFolders) + " folders of a website and " + strconv.Itoa(MaxSiteFolderPHPSettings) + " settings in all, and the folders before it in name order took them"
			if len(settings) > MaxSitePHPSettings {
				why = "it has " + strconv.Itoa(len(settings)) + " settings of its own, and this server carries at most " + strconv.Itoa(MaxSitePHPSettings) + " for one folder"
			}
			notes = append(notes, FolderPHPNote{File: first.File, Line: first.Line, Text: "The PHP settings the old server gave the folder " + path + " (" + lineSource(first) + more(len(folderLines)-1) + ") are not carried: " + why + ". On the copy the folder runs with the PHP settings of the folder above it: check its pages before cutover."})
			continue
		}
		slices.SortFunc(settings, func(a, b PHPSetting) int { return strings.Compare(a.Name, b.Name) })
		total += len(settings)
		out.Folders = append(out.Folders, FolderPHP{Path: path, Settings: settings})
		c := maps(parent)
		for _, s := range settings {
			c[s.Name] = s
		}
		copies[path] = c
	}
	slices.SortStableFunc(notes, func(a, b FolderPHPNote) int {
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		return a.Line - b.Line
	})
	if len(notes) > maxFolderPHPNotes {
		rest := len(notes) - maxFolderPHPNotes
		notes = append(notes[:maxFolderPHPNotes], FolderPHPNote{Text: strconv.Itoa(rest) + " more PHP lines for single folders are not carried, for reasons like the ones above. Check those folders' pages on the copy before cutover."})
	}
	out.Notes = notes
	return out
}

// judgeFolderLine checks the line that won for its name in its place by
// the rule its kind of line follows for the whole site: a <Directory>
// line as the virtual host's own (ApachePHPSettings), a .htaccess line as
// the root .htaccess's (CarryPHP). It returns the line's entry, with the
// setting the copy writes when it carries; keep is false for a line that
// takes the setting's place without one: engine (mod_php's own switch,
// noted when off) and a line that does nothing on either server.
func judgeFolderLine(l FolderPHPLine, out *FolderPHPResult, notCarried func(FolderPHPLine, string), note func(FolderPHPLine, string)) (e folderEntry, keep bool) {
	e.where = fmt.Sprintf("%s line %d", l.File, l.Line)
	if lineKey(l) == "engine" {
		if _, off := ApachePHPSettings(l.File, []PoolLine{{Line: l.Line, Directive: l.Directive, Name: "engine", Value: l.Value}}); off != nil {
			note(l, l.Directive+" engine "+clipName(l.Value)+" for the folder "+l.Path+" ("+lineSource(l)+"): the old server's mod_php ran no PHP file in that folder or below it, and Apache sent such a file as it is, as text. It is not carried: OpenLiteSpeed would answer such a file with 403 Forbidden instead, which is stricter, so on the copy the folder's PHP files run. Before cutover, check that the folder holds no PHP file that should not run (an uploads folder should hold none), and delete any you find.")
		}
		return e, false
	}
	if name := strings.ToLower(l.Name); l.Section == "" && (name == "auto_prepend_file" || name == "auto_append_file") {
		// A file PHP ran before or after every script of the folder is a
		// warning a person checks before cutover, as a <Directory> line's
		// and a folder's .user.ini's are; "none" names no file.
		ini, _ := ApachePHPSettings(l.File, []PoolLine{{Line: l.Line, Directive: l.Directive, Name: name, Value: l.Value}})
		if len(ini.Warnings) == 0 {
			return e, false
		}
		for _, w := range ini.Warnings {
			w.Reason = strings.Replace(w.Reason, "the old server's Apache virtual host set it", "the folder's .htaccess on the old server set it for the folder "+l.Path, 1)
			out.Warnings = append(out.Warnings, w)
		}
		return e, true
	}
	if l.Section == "" {
		s, ok, why := CarryPHP(l.Name, l.Value, l.Directive == "php_flag")
		switch {
		case ok:
			s.File, s.Line = l.File, l.Line
			e.carried = &s
		case why == "":
			return e, false
		default:
			notCarried(l, why)
		}
		return e, true
	}
	ini, _ := ApachePHPSettings(l.File, []PoolLine{{Line: l.Line, Directive: l.Directive, Name: l.Name, Value: l.Value}})
	switch {
	case len(ini.Settings) == 1:
		s := ini.Settings[0]
		e.carried = &s
	case len(ini.Warnings) > 0:
		for _, w := range ini.Warnings {
			w.Reason = strings.Replace(w.Reason, "the old server's Apache virtual host set it", "the old server's Apache virtual host set it for the folder "+l.Path, 1)
			out.Warnings = append(out.Warnings, w)
		}
	case len(ini.NotCarried) > 0:
		notCarried(l, ini.NotCarried[0].Reason)
	case len(ini.AdminNotCarried) > 0:
		notCarried(l, ini.AdminNotCarried[0].Reason)
	default:
		return e, false
	}
	return e, true
}

// folderLayers splits one folder's lines into the configurations mod_php
// merges in turn: each <Directory> section, in the order the sections
// first stand, and then the folder's .htaccess.
func folderLayers(lines []FolderPHPLine) [][]FolderPHPLine {
	var sections []string
	bySection := map[string][]FolderPHPLine{}
	var htaccess []FolderPHPLine
	for _, l := range lines {
		if l.Section == "" {
			htaccess = append(htaccess, l)
			continue
		}
		if _, seen := bySection[l.Section]; !seen {
			sections = append(sections, l.Section)
		}
		bySection[l.Section] = append(bySection[l.Section], l)
	}
	var out [][]FolderPHPLine
	for _, s := range sections {
		out = append(out, bySection[s])
	}
	if len(htaccess) > 0 {
		out = append(out, htaccess)
	}
	return out
}

// lineKey is the name mod_php keeps a line under: as written for a
// <Directory> line, as PHP finds a setting only by its exact name, and in
// lower case for a .htaccess line, as the root .htaccess's rule takes its
// names (CarryPHP).
func lineKey(l FolderPHPLine) string {
	if l.Section == "" {
		return strings.ToLower(l.Name)
	}
	return l.Name
}

// lineSource says where a folder's line stands, for a note.
func lineSource(l FolderPHPLine) string {
	if l.Section == "" {
		return "in the folder's .htaccess (" + clipName(l.File) + " line " + strconv.Itoa(l.Line) + ")"
	}
	return "in the virtual host's " + l.Section
}

// laterPlace says why Apache applied the later of two lines for one
// folder after the earlier one.
func laterPlace(earlier, later FolderPHPLine) string {
	if later.Section == "" && earlier.Section != "" {
		return "a folder's .htaccess after its <Directory> sections"
	}
	return "the <Directory> sections for one folder in the order they stand"
}

// lockedBy names the php_admin line that locked a setting above a folder's
// line: the whole website's, or one for the folder or a folder above it.
func lockedBy(e folderEntry, path string) string {
	switch {
	case e.line == nil:
		return "the old server locks it for the whole website with a php_admin line (" + e.where + ")"
	case e.folder == path:
		return "an earlier <Directory> section for the folder locks it with a php_admin line (" + e.where + ")"
	}
	return "the folder " + e.folder + " above it locks it with a php_admin line (" + e.where + ")"
}

// more is " and N more lines" for n > 0.
func more(n int) string {
	switch {
	case n == 1:
		return ", and 1 more line"
	case n > 1:
		return ", and " + strconv.Itoa(n) + " more lines"
	}
	return ""
}

// maxFolderFileNotes bounds the notes FolderPHPFileNotes gives; one more
// says how many files it left out.
const maxFolderFileNotes = 16

// FolderPHPFileNotes names the .htaccess PHP lines of a site's folders
// (SiteConversion.FolderLines), or of its root .htaccess (RootLines, Path
// "/"), that a move does not carry for one reason that holds for every
// one of them: why says what they did on the old server and what to do,
// without a full stop. It gives one note per file, with its folder, its
// first line and how many more it holds, in the order the lines come: at
// most maxFolderFileNotes, and one more that counts the other files.
func FolderPHPFileNotes(lines []FolderPHPLine, why string) []FolderPHPNote {
	type file struct {
		first FolderPHPLine
		lines int
	}
	var files []*file
	byFile := map[string]*file{}
	for _, l := range lines {
		if f := byFile[l.File]; f != nil {
			f.lines++
			continue
		}
		f := &file{first: l, lines: 1}
		byFile[l.File] = f
		files = append(files, f)
	}
	var out []FolderPHPNote
	for i, f := range files {
		if i == maxFolderFileNotes {
			out = append(out, FolderPHPNote{Text: strconv.Itoa(len(files)-i) + " more folders' .htaccess files set PHP settings that are not carried, for the same reason. Check those folders' pages on the copy before cutover."})
			break
		}
		l := f.first
		file := "the .htaccess of the folder " + clipName(l.Path)
		if l.Path == "/" {
			file = "the website's .htaccess"
		}
		out = append(out, FolderPHPNote{File: l.File, Line: l.Line, Text: "The PHP settings in " + file + " (" + clipName(l.File) + " line " + strconv.Itoa(l.Line) + more(f.lines-1) + ") are not carried: " + strings.TrimSuffix(why, ".") + "."})
	}
	return out
}

// clipName bounds a name or value from the old server's files in a note.
func clipName(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

// maps copies a folder's entries, so a folder below it starts from them.
func maps[V any](m map[string]V) map[string]V {
	c := make(map[string]V, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}
