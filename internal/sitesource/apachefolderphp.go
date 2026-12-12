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

// maxFolderLineNotes bounds the notes HtaccessFolderPHP and HtaccessRootPHP
// give on single .htaccess lines; one more says how many they left out.
const maxFolderLineNotes = 32

// HtaccessFolderPHP judges the php_value and php_flag lines of the
// .htaccess files below a site's document root (the scan's
// SiteConversion.FolderLines) by what ran the site's PHP on the old
// server, and by what Apache let each file hold. Only mod_php applied such
// a line to its folder: Apache gives php_value and php_flag to a .htaccess
// only through PHP's module, which declares them for it (OR_OPTIONS,
// php-src sapi/apache2handler), and PHP-FPM, CGI and FastCGI PHP read no
// .htaccess file. Apache 2.4.58 with mod_php 8.3 applied a folder's line
// to that folder and those below it, skipped one inside an <IfModule> for
// another PHP version's module, and with PHP 8.3's PHP-FPM behind
// proxy_fcgi and no PHP module answered every request for the folder with
// 500 ("Invalid command 'php_value'") for a line outside such a section,
// and skipped one inside it.
//
// Apache reads a folder's .htaccess, and lets it hold a php_value or
// php_flag line, as the AllowOverride and AllowOverrideList lines of the
// old server's <Directory> sections say (htaccessRead,
// apacheoverride.go):
//
//   - a file Apache never read (AllowOverride None for its folder, and no
//     AllowOverrideList) did nothing, whatever ran the site's PHP: each is
//     one note, and none of its lines carries;
//   - a line Apache read (its <IfModule> sections held) that AllowOverride
//     did not let the file hold (no Options, and no AllowOverrideList that
//     names it) made Apache answer every request for the folder with 500
//     ("php_value not allowed here"), as did a line no loaded module
//     declares: each such file is a warning, for a person to check before
//     cutover, since the copy serves that folder, and none of its lines
//     carries. With Nonfatal=Override (=Unknown for a line no module
//     declares) Apache skipped such a line instead, and it did nothing;
//   - where Sifruno cannot tell what Apache let the file hold (it could
//     not read the main server's configuration, or a section it cannot
//     judge may name the folder), the file counts as read, as the scan
//     takes it.
//
// Then:
//
//   - For an Apache site whose PHP was mod_php (PHPValue.ModPHP), applied
//     are the lines whose <IfModule> sections all held (Modules), decided
//     from the old server's list of loaded modules (httpd -M), as readPHP
//     decides the virtual host's: every module the list names is loaded by
//     the time Apache reads a .htaccess. ModPHPFolders carries them with
//     the virtual host's <Directory> lines. A line whose section did not
//     hold is a note that it did nothing; one whose section Sifruno cannot
//     decide is a note that whether it applied is not known. A file whose
//     lines carry although Sifruno cannot tell whether Apache read it is
//     one note more, which says so.
//   - For any other site none applies, and each .htaccess file is one
//     note that says why (htaccess.FolderPHPFileNotes): OpenLiteSpeed and
//     nginx read no PHP settings from a .htaccess, PHP-FPM reads no
//     .htaccess, and with another handler, or none Sifruno knows, whether
//     the lines applied is not known. Where the list of loaded modules
//     names no module that reads php_value (no PHP module, no CloudLinux
//     lsapi_module), a line outside every <IfModule> made Apache answer
//     its folder with an error, once it read the file, as did one
//     AllowOverride did not allow where such a module is loaded: each such
//     file is a warning instead.
func HtaccessFolderPHP(site ServerSite, lines []htaccess.FolderPHPLine) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, warnings []htaccess.FileWarning) {
	applied, notes, warnings, _ = site.htaccessPHP(lines, false)
	return applied, notes, warnings
}

// HtaccessRootPHP judges the php_value and php_flag lines of a site's root
// .htaccess that the scan carries (SiteConversion.RootLines) as
// HtaccessFolderPHP judges a folder's, by the same code: a line applied
// to the whole site only where the old server's Apache read the file, its
// AllowOverride let the file hold the line, the line's <IfModule> sections
// held, and its PHP was mod_php. Apache 2.4.58 with mod_php 8.3, and with
// PHP 8.3's PHP-FPM, did so on a running server for the document root as
// for a folder below it. It returns the lines that carry, which
// htaccess.RootPHPSettings makes the site's settings; a note for the plan
// on each file or line that does not, worded for the website's .htaccess;
// and a warning on a file whose line made Apache answer every request for
// the website with an error (500).
//
// Two cases differ from a folder's, on purpose. A root .htaccess's PHP
// lines have always been carried, while a folder's were not before a move
// judged them, so where Sifruno cannot tell whether a root line applied
// it keeps doing what it did before and says it cannot tell, rather than
// drop a setting a mod_php site relied on:
//
//   - an Apache site whose PHP handler Sifruno cannot tell (no proxy:
//     handler that hands PHP to PHP-FPM, and nothing that shows mod_php,
//     as when it did not read the main server's configuration) is judged
//     as one whose PHP was mod_php, and each file whose lines carry is one
//     note that says whether the old server's PHP applied them is not
//     known;
//   - a line inside an <IfModule> section Sifruno cannot decide (Apache's
//     list of loaded modules was not read or names no PHP module, or does
//     not tell the module) carries, with a note that says so, where a
//     folder's line is only a note.
//
// The OpenLiteSpeed and nginx answers are a folder's: neither reads a PHP
// setting from a .htaccess (a move from nginx leaves the files out at the
// fetch, and hostaccounts keeps its own per-setting notes for an
// OpenLiteSpeed site's root lines).
func HtaccessRootPHP(site ServerSite, lines []htaccess.FolderPHPLine) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, warnings []htaccess.FileWarning) {
	applied, notes, warnings, _ = site.htaccessPHP(lines, true)
	return applied, notes, warnings
}

// htaccessPHP is HtaccessFolderPHP for the lines of folders' .htaccess
// files, or HtaccessRootPHP for those of the root .htaccess (root); broken
// are the files its warnings name (errorWarnings), which RefusedHtaccess
// does not warn of again.
func (site ServerSite) htaccessPHP(lines []htaccess.FolderPHPLine, root bool) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, warnings []htaccess.FileWarning, broken map[string]bool) {
	if len(lines) == 0 {
		return nil, nil, nil, nil
	}
	switch {
	case site.Server == "openlitespeed":
		return nil, folderFileItems(lines, "OpenLiteSpeed does not read PHP settings from .htaccess files, so they did nothing on the old server"), nil, nil
	case site.Server != "apache":
		return nil, folderFileItems(lines, "the old server's web server, "+clip(site.Server)+", does not read .htaccess files, so they did nothing there"), nil, nil
	}
	// reads is what Apache let each file hold; unread are the lines of the
	// files it never read, rest the others.
	reads := map[string]htaccessRead{}
	var unread, rest []htaccess.FolderPHPLine
	for _, l := range lines {
		r, ok := reads[l.File]
		if !ok {
			r = site.htaccessRead(l.Path)
			reads[l.File] = r
		}
		if r.known && !r.read() {
			unread = append(unread, l)
		} else {
			rest = append(rest, l)
		}
	}
	notes = unreadItems(unread, reads, root)
	mods := site.mods
	// unreadable says Apache had no module to read a php_value line with.
	unreadable := mods.Known && mods.PHP == 0 && !mods.listed("lsapi_module")
	// An Apache site's PHPPass is the handler that hands its PHP to
	// PHP-FPM (ApacheSite.PHPHandler); any other handler, such as a
	// cPanel handler name, which cPanel maps to mod_php, suPHP, CGI,
	// mod_lsapi or PHP-FPM alike, says nothing of which PHP ran.
	fpm := strings.Contains(strings.ToLower(site.PHPPass), "proxy:")
	if site.PHPValue.ModPHP || root && !fpm && !unreadable {
		// A root line of a site whose handler is not known carries as
		// written, as before (HtaccessRootPHP).
		applied, more, warnings, broken := modPHPHtaccess(mods, reads, rest, root, !site.PHPValue.ModPHP)
		return applied, append(notes, more...), warnings, broken
	}
	warnings, broken = errorWarnings(mods, reads, rest, unreadable, root)
	var others []htaccess.FolderPHPLine
	for _, l := range rest {
		if !broken[l.File] {
			others = append(others, l)
		}
	}
	var why string
	switch {
	case fpm && root:
		why = "the website's PHP ran in PHP-FPM on the old server (" + clip(site.PHPPass) + "), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the website runs with the PHP settings PHP-FPM gave it, as it did there"
	case fpm:
		why = "the website's PHP ran in PHP-FPM on the old server (" + clip(site.PHPPass) + "), and PHP-FPM reads no .htaccess file, so they did nothing for the website's PHP there. On the copy the folder runs with the website's PHP settings, as it did there"
	case root:
		// unreadable: no module read them.
		why = "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so no PHP applied them there. On the copy the website runs without them, as it did there"
	default:
		why = "nothing in the old server's configuration shows that the website's PHP ran in Apache's mod_php, the one PHP that applies such lines to a folder, so whether they applied is not known. On the copy the folder runs with the website's PHP settings: check its pages before cutover"
	}
	return nil, append(notes, folderFileItems(others, why)...), warnings, broken
}

// placeOf names the place of a .htaccess for a note on what held for it:
// its folder, or the document root (root).
func placeOf(root bool) string {
	if root {
		return "the website's document root"
	}
	return "the folder"
}

// maxFolderBrokenFiles bounds HtaccessFolderPHP's warnings on folders
// Apache answered with an error, and its notes on whole files; one more
// counts the rest.
const maxFolderBrokenFiles = 16

// errorWarnings are a warning for each file of lines whose first line
// Apache read (its <IfModule> sections held) made it answer every request
// for the folder, or for the website (root), with an error (errorReason),
// at most maxFolderBrokenFiles and one more that counts the rest; broken
// are those files.
func errorWarnings(mods ApacheModules, reads map[string]htaccessRead, lines []htaccess.FolderPHPLine, unreadable, root bool) (warnings []htaccess.FileWarning, broken map[string]bool) {
	broken = map[string]bool{}
	var first []htaccess.FolderPHPLine
	var reasons []string
	for _, l := range lines {
		if broken[l.File] {
			continue
		}
		if held, _, _ := mods.holdAll(l.Modules); !held {
			continue
		}
		if why := errorReason(l, reads[l.File], unreadable, root); why != "" {
			broken[l.File] = true
			first, reasons = append(first, l), append(reasons, why)
		}
	}
	for i, l := range first {
		if i == maxFolderBrokenFiles {
			warnings = append(warnings, htaccess.FileWarning{File: l.File, Directive: "php_value", Reason: strconv.Itoa(len(first)-i) + " more folders' .htaccess files hold PHP lines the old server's Apache could not read either, so it answered those folders with an error and the copy serves them. Check those folders before cutover."})
			break
		}
		warnings = append(warnings, htaccess.FileWarning{File: l.File, Line: l.Line, Directive: l.Directive + " " + clip(l.Name), Reason: reasons[i]})
	}
	return warnings, broken
}

// errorReason says, for a warning, why Apache answered every request for
// the folder of line l, or for the website (root), with an error once it
// read the line, "" when it did not: no loaded module declares php_value
// and php_flag (unreadable), so Apache did not know the line ("Invalid
// command"), or AllowOverride did not let the .htaccess hold it (r; "not
// allowed here"), unless Nonfatal made Apache skip such a line. Where
// Sifruno cannot tell what Apache let the file hold, it takes the file as
// read.
func errorReason(l htaccess.FolderPHPLine, r htaccessRead, unreadable, root bool) string {
	switch {
	case unreadable && r.groups&nonfatalUnknown == 0 && root:
		return "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so it could not read this line of the website's .htaccess and answered every request for the website with an error (500, Invalid command). No PHP read the line, so it is not carried, and the copy serves the website where the old server answered with that error. Check the website before cutover."
	case unreadable && r.groups&nonfatalUnknown == 0:
		return "the old server's Apache loads no module that reads PHP settings (its list of loaded modules, httpd -M, names no PHP module), so it could not read this line and answered every request for the folder " + clip(l.Path) + " and the folders below it with an error (500, Invalid command). No PHP read the line, so it is not carried, and the copy serves that folder as the rest of the site. Check the folder before cutover."
	case unreadable || !r.known || r.allows(l.Directive) || r.groups&nonfatalOverride != 0:
		return ""
	case root:
		return "the old server's Apache answered every request for the website with 500 (" + l.Directive + " not allowed here): " + r.refused(l.Directive, placeOf(root)) + ". Its PHP settings are not carried: check the website on the copy before cutover."
	}
	return "the old server's Apache answered the folder " + clip(l.Path) + " and those below it with 500 (" + l.Directive + " not allowed here): " + r.refused(l.Directive, placeOf(root)) + ". Its PHP settings are not carried: check the folder on the copy before cutover."
}

// unreadItems names the PHP lines of the .htaccess files Apache never
// read, one note for each file, with the AllowOverride line that kept
// Apache from reading it (reads), for the folder or the document root
// (root): at most maxFolderBrokenFiles, and one more that counts the rest.
func unreadItems(lines []htaccess.FolderPHPLine, reads map[string]htaccessRead, root bool) []sitemodel.Item {
	var files []string
	byFile := map[string][]htaccess.FolderPHPLine{}
	for _, l := range lines {
		if byFile[l.File] == nil {
			files = append(files, l.File)
		}
		byFile[l.File] = append(byFile[l.File], l)
	}
	var items []sitemodel.Item
	for i, f := range files {
		if i == maxFolderBrokenFiles {
			items = append(items, sitemodel.Item{Part: "php", Text: strconv.Itoa(len(files)-i) + " more folders' .htaccess files set PHP settings the old server's Apache never read (AllowOverride None held for their folders), so they are not carried."})
			break
		}
		items = append(items, folderFileItems(byFile[f], "the old server's Apache never read that file, because "+reads[f].neverRead(placeOf(root))+", so they did nothing there")...)
	}
	return items
}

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

// modPHPHtaccess is HtaccessFolderPHP for a site whose PHP was mod_php,
// on the lines of the files Apache read or may have read (reads): the
// lines whose <IfModule> sections held and AllowOverride allowed, a
// warning on each file one of whose lines Apache refused, a note on each
// other line, and a note on each file whose lines carry although whether
// Apache read it is not known. For the root .htaccess (root) a line whose
// sections Sifruno cannot decide carries too, with a note, and for a site
// whose PHP handler is not known (handlerUnknown, root only) each file
// whose lines carry is one note that says whether its PHP applied them is
// not known, which says too when whether Apache read the file is not
// known (HtaccessRootPHP). broken are the files its warnings name.
func modPHPHtaccess(mods ApacheModules, reads map[string]htaccessRead, lines []htaccess.FolderPHPLine, root, handlerUnknown bool) (applied []htaccess.FolderPHPLine, notes []sitemodel.Item, warnings []htaccess.FileWarning, broken map[string]bool) {
	warnings, broken = errorWarnings(mods, reads, lines, false, root)
	left := 0
	note := func(l htaccess.FolderPHPLine, text string) {
		if len(notes) == maxFolderLineNotes {
			left++
			return
		}
		notes = append(notes, sitemodel.Item{Part: "php", Text: text, Where: fmt.Sprintf("%s line %d", l.File, l.Line)})
	}
	// doubtful are the first carried line of each file whose reading, or
	// whose PHP (handlerUnknown), is not known, and carried how many lines
	// of each file carry.
	var doubtful []htaccess.FolderPHPLine
	carried := map[string]int{}
	for _, l := range lines {
		if broken[l.File] {
			continue
		}
		r := reads[l.File]
		held, known, why := mods.holdAll(l.Modules)
		refused := r.known && !r.allows(l.Directive)
		at := fmt.Sprintf("%s line %d", clip(l.File), l.Line)
		switch {
		case held && !refused, root && !known && !refused:
			applied = append(applied, l)
			if carried[l.File] == 0 && (!r.known || handlerUnknown) {
				doubtful = append(doubtful, l)
			}
			carried[l.File]++
			if !held {
				note(l, "The PHP setting "+clip(l.Name)+" in the website's .htaccess ("+at+") is carried as written, but whether it applied on the old server is not known: "+why+". Check the website's pages on the copy before cutover.")
			}
			continue
		case held:
			// errorReason gave none: Nonfatal had Apache skip it.
			why = r.refused(l.Directive, placeOf(root)) + ", and its Nonfatal option made Apache skip such a line, so the line did nothing on the old server"
		case root && !known:
			why += ", and " + r.refused(l.Directive, placeOf(root)) + ", so the line did not apply on the old server, whether that section held or not. Check the website's pages on the copy before cutover"
		case !known:
			why += ", so whether the line applied is not known. Check the folder's pages on the copy before cutover"
		default:
			why += ", so the line did nothing on the old server"
		}
		if root {
			note(l, "The PHP setting "+clip(l.Name)+" in the website's .htaccess ("+at+") is not carried: "+why+".")
		} else {
			note(l, "The PHP setting "+clip(l.Name)+" for the folder "+clip(l.Path)+", in the folder's .htaccess ("+at+"), is not carried: "+why+".")
		}
	}
	switch {
	case left > 0 && root:
		notes = append(notes, sitemodel.Item{Part: "php", Text: "The plan leaves out " + strconv.Itoa(left) + " more notes like the ones above on PHP lines of the website's .htaccess. Check the website's pages on the copy before cutover."})
	case left > 0:
		notes = append(notes, sitemodel.Item{Part: "php", Text: strconv.Itoa(left) + " more PHP lines of the folders' .htaccess files are not carried, for reasons like the ones above. Check those folders' pages on the copy before cutover."})
	}
	for i, l := range doubtful {
		if i == maxFolderBrokenFiles {
			notes = append(notes, sitemodel.Item{Part: "php", Text: strconv.Itoa(len(doubtful)-i) + " more folders' .htaccess files carry PHP settings although whether the old server's Apache read them is not known. Check those folders' pages on the copy before cutover."})
			break
		}
		r := reads[l.File]
		switch {
		case handlerUnknown:
			text := "The PHP settings in the website's .htaccess (" + clip(l.File) + " line " + strconv.Itoa(l.Line) + moreLines(carried[l.File]-1) + ") are carried as written, but whether the old server's PHP applied them is not known: nothing in the old server's configuration shows whether the website's PHP ran in Apache's mod_php, the one PHP that applies such lines, or in PHP-FPM, which reads no .htaccess file"
			if !r.known {
				text += ", nor whether its Apache read the file: " + strings.TrimSuffix(r.why, ".")
			}
			notes = append(notes, sitemodel.Item{Part: "php", Text: text + ". Check the website's PHP settings on the copy before cutover.", Where: fmt.Sprintf("%s line %d", l.File, l.Line)})
		case root:
			notes = append(notes, sitemodel.Item{Part: "php", Text: "Whether the old server's Apache read the website's .htaccess (" + clip(l.File) + ") is not known: " + strings.TrimSuffix(r.why, ".") + ". Sifruno carries its PHP settings as written: check the website's pages on the copy before cutover.", Where: fmt.Sprintf("%s line %d", l.File, l.Line)})
		default:
			notes = append(notes, sitemodel.Item{Part: "php", Text: "Whether the old server's Apache read the .htaccess of the folder " + clip(l.Path) + " (" + clip(l.File) + ") is not known: " + strings.TrimSuffix(r.why, ".") + ". Sifruno carries its PHP settings as written: check the folder's pages on the copy before cutover.", Where: fmt.Sprintf("%s line %d", l.File, l.Line)})
		}
	}
	return applied, notes, warnings, broken
}

// moreLines is ", and N more lines" for n > 0.
func moreLines(n int) string {
	switch {
	case n == 1:
		return ", and 1 more line"
	case n > 1:
		return ", and " + strconv.Itoa(n) + " more lines"
	}
	return ""
}

// listed reports a module Apache's list of loaded modules names, by the
// name the list shows ("lsapi_module").
func (m ApacheModules) listed(id string) bool {
	_, ok := m.modules[id]
	return ok
}

// holdAll decides the <IfModule> sections around a .htaccess line, as
// Apache read them when it read the file, outermost first (names as
// written, none negated): held is true when each named a module the old
// server's Apache loaded. Otherwise known says whether Sifruno can tell
// that one did not hold, and why says, for a plan note, which one did not
// hold or cannot be decided, and why, without what follows from it. A PHP
// module's name holds when the list names that PHP version's module
// (ApacheModules.PHP); another name when the list names the module
// (moduleName).
func (m ApacheModules) holdAll(modules []string) (held, known bool, why string) {
	for _, name := range modules {
		section := "<IfModule " + clip(name) + ">"
		if v, ok := phpModules[name]; ok {
			switch {
			case !m.Known || m.PHP == 0:
				return false, false, "it is inside " + section + ", which Apache reads only when " + phpVersionOf(v) + " module is loaded, and the old server's Apache did not list the modules it loads (httpd -M), or listed no PHP module"
			case m.PHP != v:
				return false, true, "it is inside " + section + ", which Apache reads only when " + phpVersionOf(v) + " module is loaded, and the list of modules the old server's Apache loads (httpd -M) names " + phpVersionOf(m.PHP) + " module, " + phpModuleName(m.PHP)
			}
			continue
		}
		id, ok := m.moduleName(name)
		switch {
		case m.modules == nil:
			return false, false, "it is inside " + section + ", which Apache reads only when that module is loaded, and the old server's Apache did not list the modules it loads (httpd -M)"
		case !ok || strings.ContainsAny(name, " \t"):
			return false, false, "it is inside " + section + ", which Apache reads only when that module is loaded, and Sifruno cannot tell that module from the old server's list of loaded modules (httpd -M)"
		case id == "" || !m.listed(id):
			return false, true, "it is inside " + section + ", which Apache reads only when that module is loaded, and the list of modules the old server's Apache loads (httpd -M) does not name it"
		}
	}
	return true, true, ""
}
