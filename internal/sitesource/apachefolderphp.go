package sitesource

// The PHP lines a virtual host's <Directory> sections gave single folders
// below its document root (ApacheSite.FolderPHP), and ModPHPFolders, which
// merges them with the folders' .htaccess lines into what a move carries
// for each folder (htaccess.FolderPHPSettings).

import (
	"fmt"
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
//     such a site) and those of the folders' .htaccess files
//     (htaccess.HtaccessFolderPHPLines for each scanned .htaccess below the
//     site root);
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
