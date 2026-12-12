package sitesource

// The PHP lines a virtual host's <Directory> sections gave single folders
// below its document root (ApacheSite.FolderPHP); HtaccessFolderPHP, which
// judges the folders' .htaccess lines by the PHP that ran the website on
// the old server; and ModPHPFolders, which merges the lines mod_php
// applied into what a move carries for each folder
// (htaccess.FolderPHPSettings).

import (
	"fmt"
	"strconv"
	"strings"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// folderBelowRoot is the folder a PHP line's one section names, as Apache
// cleans it, when that section is a <Directory> that names one folder as
// written (literalDir) strictly below the site's document root (siteRoot):
// Apache 2.4.58 with mod_php applied such a line to that folder and the
// folders below it only (readPHP). It is "" for every other scope: the
// virtual host's top level, a <Directory> for the document root or a
// folder above it or outside it, a section whose path has a wildcard or is
// a regular expression or a <DirectoryMatch> (patternDir), a section
// within such a <Directory>, any other section, and a site whose document
// root is not one folder as written.
func (s *ApacheSite) folderBelowRoot(sc apacheScope) string {
	if len(sc.sections) != 1 {
		return ""
	}
	root, dir := siteRoot(s), literalDir(sc.sections[0])
	if root == "" || dir == "" || dir == root || !withinDir(dir, root) {
		return ""
	}
	return dir
}

// folderLine is a line readPHP kept for one folder below the document
// root (phpLine.folder) as htaccess.FolderPHPSettings merges it: the
// folder as a protected folder's path from the document root
// ("/blog/wp-admin/"), the line's file and line, its directive in lower
// case and its two words, and its section as the site's notes name it.
func (s *ApacheSite) folderLine(l phpLine) htaccess.FolderPHPLine {
	rel := l.folder
	if root := siteRoot(s); root != "/" {
		rel = strings.TrimPrefix(l.folder, root)
	}
	sec := l.scope.sections[0]
	return htaccess.FolderPHPLine{
		Path:      rel + "/",
		File:      s.php.file,
		Line:      l.n.Line,
		Directive: strings.ToLower(l.n.Name),
		Name:      l.n.Args[0],
		Value:     l.n.Args[1],
		Section:   "<" + sec.Name + " " + clip(strings.Join(sec.Args, " ")) + "> (" + fmt.Sprintf("%s line %d", s.php.file, sec.Line) + ")",
	}
}

// ModPHPFolders is what a move carries for the folders below the document
// root of a site whose PHP was mod_php (ServerSite.PHPValue.ModPHP) that
// the old server gave PHP settings of their own:
//
//   - lines are the site's folder lines, in any order: the virtual host's
//     <Directory> lines (ServerSite.FolderPHP, which readPHP fills only for
//     such a site) and the lines of the folders' .htaccess files that
//     Apache applied (HtaccessFolderPHP);
//   - root is the site's own PHP settings as the copy carries them, after
//     the root .htaccess's are laid over the virtual host's
//     (SiteConversion.PHPSettings at the end of hostaccounts'
//     modPHPSettings);
//   - rootLocked are the php_admin lines that locked a setting for the whole
//     site without carrying it (PHPValue.AdminNotCarried).
//
// It returns the folders for SiteConversion.PHPFolders, sorted by path,
// each with only what the old server gave it over the folder above it; a
// note for the plan for each line or folder not carried, which says what
// happened, why and what to do (Part "php", Where "FILE line N"); and a
// warning for SiteConversion.Warnings for each <Directory> line that made
// PHP run a file before or after a folder's scripts, as for the virtual
// host's own. htaccess.FolderPHPSettings has the rules.
func ModPHPFolders(lines []htaccess.FolderPHPLine, root []htaccess.PHPSetting, rootLocked []htaccess.FileWarning) (folders []htaccess.FolderPHP, notes []sitemodel.Item, warnings []htaccess.FileWarning) {
	if len(lines) == 0 {
		return nil, nil, nil
	}
	out := htaccess.FolderPHPSettings(lines, root, rootLocked)
	for _, n := range out.Notes {
		item := sitemodel.Item{Part: "php", Text: n.Text}
		if n.File != "" {
			item.Where = fmt.Sprintf("%s line %d", n.File, n.Line)
		}
		notes = append(notes, item)
	}
	return out.Folders, notes, out.Warnings
}

// maxFolderLineNotes bounds the notes HtaccessFolderPHP gives on single
// .htaccess lines; one more says how many it left out.
const maxFolderLineNotes = 32

// HtaccessFolderPHP judges the php_value and php_flag lines of the
// .htaccess files below a site's document root (the scan's
// SiteConversion.FolderLines) by what ran the site's PHP on the old
// server. Only mod_php applied such a line to its folder: Apache gives
// php_value and php_flag to a .htaccess only through PHP's module, which
// declares them for it (OR_OPTIONS, php-src sapi/apache2handler), and
// PHP-FPM, CGI and FastCGI PHP read no .htaccess file. Apache 2.4.58 with
// mod_php 8.3 applied a folder's line to that folder and those below it,
// skipped one inside an <IfModule> for another PHP version's module, and
// with PHP 8.3's PHP-FPM behind proxy_fcgi and no PHP module answered
// every request for the folder with 500 ("Invalid command 'php_value'")
// for a line outside such a section, and skipped one inside it.
//
//   - For an Apache site whose PHP was mod_php (PHPValue.ModPHP), applied
//     are the lines whose <IfModule> sections all held (Modules), decided
//     from the old server's list of loaded modules (httpd -M), as readPHP
//     decides the virtual host's: every module the list names is loaded by
//     the time Apache reads a .htaccess. ModPHPFolders carries them with
//     the virtual host's <Directory> lines. A line whose section did not
//     hold is a note that it did nothing; one whose section Sifruno cannot
//     decide is a note that whether it applied is not known.
//   - For any other site none applies, and each .htaccess file is one
//     note that says why (htaccess.FolderPHPFileNotes): OpenLiteSpeed and
//     nginx read no PHP settings from a .htaccess, PHP-FPM reads no
//     .htaccess, and with another handler, or none Sifruno knows, whether
//     the lines applied is not known. Where the list of loaded modules names no
//     module that reads php_value (no PHP module, no CloudLinux
//     lsapi_module), a line outside every <IfModule> made Apache answer
//     its folder with an error: each such file is a warning instead, for a
//     person to check before cutover, since the copy serves that folder.
//
// Sifruno takes every .htaccess as read, as the scan does: Apache's
// AllowOverride is not read.
func HtaccessFolderPHP(site ServerSite, lines []htaccess.FolderPHPLine) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, warnings []htaccess.FileWarning) {
	if len(lines) == 0 {
		return nil, nil, nil
	}
	switch {
	case site.Server == "openlitespeed":
		return nil, folderFileItems(lines, "OpenLiteSpeed does not read PHP settings from .htaccess files, so they did nothing on the old server"), nil
	case site.Server != "apache":
		return nil, folderFileItems(lines, "the old server's web server, "+clip(site.Server)+", does not read .htaccess files, so they did nothing there"), nil
	case site.PHPValue.ModPHP:
		return modPHPHtaccess(site.mods, lines)
	}
	mods := site.mods
	// unreadable says Apache had no module to read a php_value line with.
	unreadable := mods.Known && mods.PHP == 0 && !mods.listed("lsapi_module")
	// broken are the first such line of each file, whose other lines
	// the warning covers too; rest are the other files' lines.
	var broken, rest []htaccess.FolderPHPLine
	brokenFile := map[string]bool{}
	for _, l := range lines {
		if read, _ := mods.holdAll(l.Modules); unreadable && read && !brokenFile[l.File] {
			brokenFile[l.File] = true
			broken = append(broken, l)
		}
	}
	for _, l := range lines {
		if !brokenFile[l.File] {
			rest = append(rest, l)
		}
	}
	for i, l := range broken {
		if i == maxFolderBrokenFiles {
			warnings = append(warnings, htaccess.FileWarning{File: l.File, Directive: "php_value", Reason: strconv.Itoa(len(broken)-i) + " more folders' .htaccess files hold PHP lines the old server's Apache could not read either, so it answered those folders with an error and the copy serves them. Check those folders before cutover."})
			break
		}
		warnings = append(warnings, htaccess.FileWarning{File: l.File, Line: l.Line, Directive: l.Directive + " " + clip(l.Name), Reason: "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so it could not read this line and answered every request for the folder " + clip(l.Path) + " and the folders below it with an error (500, Invalid command). No PHP read the line, so it is not carried, and the copy serves that folder as the rest of the site. Check the folder before cutover."})
	}
	// An Apache site's PHPPass is the handler that hands its PHP to
	// PHP-FPM (ApacheSite.PHPHandler); any other handler, such as a
	// cPanel handler name, which cPanel maps to mod_php, suPHP, CGI,
	// mod_lsapi or PHP-FPM alike, says nothing of which PHP ran.
	why := "nothing in the old server's configuration shows that the website's PHP ran in Apache's mod_php, the one PHP that applies such lines to a folder, so whether they applied is not known. On the copy the folder runs with the website's PHP settings: check its pages before cutover"
	if strings.Contains(strings.ToLower(site.PHPPass), "proxy:") {
		why = "the website's PHP ran in PHP-FPM on the old server (" + clip(site.PHPPass) + "), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the folder runs with the website's PHP settings, as it did there"
	}
	return nil, folderFileItems(rest, why), warnings
}

// maxFolderBrokenFiles bounds HtaccessFolderPHP's warnings on folders
// Apache answered with an error; one more counts the rest.
const maxFolderBrokenFiles = 16

// folderFileItems are htaccess.FolderPHPFileNotes as the plan's notes.
func folderFileItems(lines []htaccess.FolderPHPLine, why string) []sitemodel.Item {
	var items []sitemodel.Item
	for _, n := range htaccess.FolderPHPFileNotes(lines, why) {
		item := sitemodel.Item{Part: "php", Text: n.Text}
		if n.File != "" {
			item.Where = fmt.Sprintf("%s line %d", n.File, n.Line)
		}
		items = append(items, item)
	}
	return items
}

// modPHPHtaccess is HtaccessFolderPHP for a site whose PHP was mod_php:
// the lines whose <IfModule> sections held, and a note on each other line.
func modPHPHtaccess(mods ApacheModules, lines []htaccess.FolderPHPLine) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, _ []htaccess.FileWarning) {
	left := 0
	for _, l := range lines {
		read, why := mods.holdAll(l.Modules)
		if read {
			applied = append(applied, l)
			continue
		}
		if len(notes) == maxFolderLineNotes {
			left++
			continue
		}
		notes = append(notes, sitemodel.Item{Part: "php", Text: "The PHP setting " + clip(l.Name) + " for the folder " + clip(l.Path) + ", in the folder's .htaccess (" + fmt.Sprintf("%s line %d", clip(l.File), l.Line) + "), is not carried: " + why + ".", Where: fmt.Sprintf("%s line %d", l.File, l.Line)})
	}
	if left > 0 {
		notes = append(notes, sitemodel.Item{Part: "php", Text: strconv.Itoa(left) + " more PHP lines of the folders' .htaccess files are not carried, for reasons like the ones above. Check those folders' pages on the copy before cutover."})
	}
	return applied, notes, nil
}

// listed reports a module Apache's list of loaded modules names, by the
// name the list shows ("lsapi_module").
func (m ApacheModules) listed(id string) bool {
	_, ok := m.modules[id]
	return ok
}

// holdAll decides the <IfModule> sections around a .htaccess line, as
// Apache read them when it read the file, outermost first (names as
// written, none negated): read is true when each named a module the old
// server's Apache loaded. Otherwise why says, for a plan note, which one
// did not hold and that the line did nothing, or that Sifruno cannot tell
// whether it held. A PHP module's name holds when the list names that PHP
// version's module (ApacheModules.PHP); another name when the list names
// the module (moduleName).
func (m ApacheModules) holdAll(modules []string) (read bool, why string) {
	for _, name := range modules {
		section := "<IfModule " + clip(name) + ">"
		if v, ok := phpModules[name]; ok {
			switch {
			case !m.Known || m.PHP == 0:
				return false, "it is inside " + section + ", which Apache reads only when " + phpVersionOf(v) + " module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), or listed no PHP module, so whether the line applied is not known. Check the folder's pages on the copy before cutover"
			case m.PHP != v:
				return false, "it is inside " + section + ", which Apache reads only when " + phpVersionOf(v) + " module is loaded, and the list of modules the old server's Apache loads (httpd -M) names " + phpVersionOf(m.PHP) + " module, " + phpModuleName(m.PHP) + ", so the line did nothing on the old server"
			}
			continue
		}
		id, ok := m.moduleName(name)
		switch {
		case m.modules == nil:
			return false, "it is inside " + section + ", which Apache reads only when that module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known. Check the folder's pages on the copy before cutover"
		case !ok || strings.ContainsAny(name, " \t"):
			return false, "it is inside " + section + ", which Apache reads only when that module is loaded, and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M), so whether the line applied is not known. Check the folder's pages on the copy before cutover"
		case id == "" || !m.listed(id):
			return false, "it is inside " + section + ", which Apache reads only when that module is loaded, and the list of modules the old server's Apache loads (httpd -M) does not name it, so the line did nothing on the old server"
		}
	}
	return true, ""
}
