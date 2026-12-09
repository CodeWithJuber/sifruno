package htaccess

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The PHP settings the old server gave single folders below a site's
// document root, for a move from another server, as one FolderPHP per
// folder (olsweb phpfolders.go renders each as a plain OpenLiteSpeed
// context for the folder):
//
//   - PHP-FPM, and other CGI or FastCGI PHP, reads each .user.ini from the
//     document root down to the script's folder and applies it at
//     PHP_INI_PERDIR, a deeper file's line winning for its name, except
//     for a setting the pool's php_admin line or nginx's PHP_ADMIN_VALUE
//     locked (php-src PHP-8.3 sapi/cgi/cgi_main.c and sapi/fpm/fpm/
//     fpm_main.c php_cgi_ini_activate_user_config; phpini.go). The copy's
//     plain contexts cascade the same way: a deeper one wins for a name,
//     and a php_admin line above locks it. So a folder carries only its own
//     file's lines, read by the root's rule (UserINISettings), without the
//     names the caller says the old server locked: such a line did
//     nothing there (UserINIFolderPHP). PHP-FPM 8.3.6 behind nginx did so
//     on a running server (2026-12-08, the unit's proof).
//   - An OpenLiteSpeed context that sets only PHP is such a folder already
//     (sitesource ols.go). LSPHP that reads .user.ini files
//     (LSPHP_ENABLE_USER_INI on) applies the virtual host's and the
//     contexts' lines first, and then each .user.ini from the document
//     root down at PHP_INI_PERDIR (php-src sapi/litespeed/lsapi_main.c:
//     override_ini before php_request_startup), so a .user.ini line at or
//     above a context's folder beats the context's php_value line for its
//     name, and a context's php_admin line beats every .user.ini line at
//     or below its folder. LayFolderPHP lays the two so (OpenLiteSpeed
//     1.9.5 with LSPHP 8.3.37 did so on a running server for a .user.ini
//     above a context's folder and in it, and for a context's php_admin
//     line over a .user.ini below it: 2026-12-09, the unit's proof).
//
// A folder whose path the copy does not write, and the folders past
// MaxSitePHPFolders or MaxSiteFolderPHPSettings, are notes naming them
// (BoundFolderPHP).

// FolderNote is a line, or a whole folder, of the PHP settings the old
// server gave single folders that the copy does not carry: Folder the
// folder's URL path, Setting the setting's name when the line names one,
// Text what the plan says, and Where the file and line it stands at.
type FolderNote struct {
	Folder  string
	Setting string
	Text    string
	Where   string
}

// FolderPHPRead is what the .user.ini files below a site's document root
// set: Folders, sorted by path and bounded (BoundFolderPHP); Notes, what
// does not carry and why; and Warnings, the files a .user.ini made PHP run
// before or after every script in its folder and the .user.ini files that
// were not read, which a person checks before cutover.
type FolderPHPRead struct {
	Folders  []FolderPHP
	Notes    []FolderNote
	Warnings []FileWarning
}

// maxFolderNotes bounds the notes one site's folders give; the last says
// that there are more.
const maxFolderNotes = 64

// UserINIFolderPHP reads the .user.ini files the scan found below a site's
// document root (SiteResult.UserINIFolders, and over more it did not
// read), for a site whose PHP read them: one FolderPHP for each folder
// with a setting that carries, its own file's lines only, each named once
// by its last line. locked holds the settings the old server locked for
// the whole site (the PHP-FPM pool's or OpenLiteSpeed virtual host's
// php_admin lines, nginx's PHP_ADMIN_VALUE) with why each did nothing in a
// .user.ini, as the root's are worded ("the website's PHP-FPM pool on the
// old server sets it with a php_admin line, which a .user.ini cannot
// change, so the line did nothing there"); such a line is a note.
func UserINIFolderPHP(found []UserINIFolder, over int, locked map[string]string) FolderPHPRead {
	var out FolderPHPRead
	var folders []FolderPHP
	for _, f := range found {
		out.Warnings = append(out.Warnings, f.Warnings...)
		of := "the .user.ini of the folder " + folderNoteText(f.Path, 200)
		for _, w := range f.PHP.NotCarried {
			text := "A line of " + of + " is not carried: " + strings.TrimSuffix(w.Reason, ".") + "."
			if w.Directive != "" {
				text = "The PHP setting " + folderNoteText(w.Directive, 64) + " in " + of + " is not carried: " + strings.TrimSuffix(w.Reason, ".") + "."
			}
			out.Notes = addFolderNote(out.Notes, FolderNote{Folder: f.Path, Setting: w.Directive, Text: text, Where: folderWhere(w.File, w.Line)})
		}
		folder := FolderPHP{Path: f.Path}
		for _, s := range f.PHP.Settings {
			if why, ok := locked[s.Name]; ok {
				out.Notes = addFolderNote(out.Notes, FolderNote{Folder: f.Path, Setting: s.Name, Text: "The PHP setting " + s.Name + " in " + of + " is not carried: " + strings.TrimSuffix(why, ".") + ".", Where: folderWhere(s.File, s.Line)})
				continue
			}
			folder.Settings = append(folder.Settings, s)
		}
		folders = append(folders, folder)
	}
	if over > 0 {
		out.Notes = addFolderNote(out.Notes, FolderNote{Text: strconv.Itoa(over) + " more .user.ini files below the website's document root were not read: Sifruno reads at most " + strconv.Itoa(MaxUserINIFolders) + " of one website's, so the PHP settings they gave their folders are not carried. If those folders' scripts need them, set them again after the move."})
	}
	var notes []FolderNote
	out.Folders, notes = BoundFolderPHP(folders)
	for _, n := range notes {
		out.Notes = addFolderNote(out.Notes, n)
	}
	return out
}

// LayFolderPHP lays the PHP settings an OpenLiteSpeed site's contexts gave
// single folders (contexts, sitesource's OLSSite.PHPFolders) and those its
// .user.ini files gave them (ini, UserINIFolderPHP's Folders, with rootINI
// the settings the document root's .user.ini carries) together as LSPHP
// applied them when it read .user.ini files: a context's php_value or
// php_flag line for a setting a .user.ini sets at or above the context's
// folder did nothing, nor did a .user.ini line for a setting a context
// locks with a php_admin line at or above the file's folder; each is a
// note. A folder both name holds the lines of both, and the result is
// bounded (BoundFolderPHP). With no .user.ini settings it only bounds
// contexts; with no contexts, ini.
func LayFolderPHP(contexts, ini []FolderPHP, rootINI []PHPSetting) ([]FolderPHP, []FolderNote) {
	var notes []FolderNote
	under := func(folder, above string) bool { return strings.HasPrefix(folder, above) }
	var out []FolderPHP
	for _, f := range contexts {
		kept := FolderPHP{Path: f.Path}
		for _, s := range f.Settings {
			if w, ok := iniLineAt(f.Path, s.Name, ini, rootINI); ok && !s.Admin {
				notes = addFolderNote(notes, FolderNote{Folder: f.Path, Setting: s.Name, Text: "The PHP setting " + s.Name + " in the virtual host's context for the folder " + folderNoteText(f.Path, 200) + " is not carried: the website's " + folderNoteText(w.File, 200) + " sets it too (line " + strconv.Itoa(w.Line) + "), and LSPHP applied the .user.ini files after the context's line, so the line did nothing there.", Where: folderWhere(s.File, s.Line)})
				continue
			}
			kept.Settings = append(kept.Settings, s)
		}
		out = append(out, kept)
	}
	for _, f := range ini {
		kept := FolderPHP{Path: f.Path}
		for _, s := range f.Settings {
			i := slices.IndexFunc(contexts, func(c FolderPHP) bool {
				return under(f.Path, c.Path) && slices.ContainsFunc(c.Settings, func(p PHPSetting) bool { return p.Admin && p.Name == s.Name })
			})
			if i >= 0 {
				c := contexts[i]
				at := c.Settings[slices.IndexFunc(c.Settings, func(p PHPSetting) bool { return p.Admin && p.Name == s.Name })]
				notes = addFolderNote(notes, FolderNote{Folder: f.Path, Setting: s.Name, Text: "The PHP setting " + s.Name + " in the .user.ini of the folder " + folderNoteText(f.Path, 200) + " is not carried: the virtual host's context for the folder " + folderNoteText(c.Path, 200) + " sets it with a php_admin line (" + folderWhere(at.File, at.Line) + "), which a .user.ini cannot change, so the line did nothing there.", Where: folderWhere(s.File, s.Line)})
				continue
			}
			kept.Settings = append(kept.Settings, s)
		}
		out = append(out, kept)
	}
	folders, bound := BoundFolderPHP(out)
	for _, n := range bound {
		notes = addFolderNote(notes, n)
	}
	return folders, notes
}

// iniLineAt is the .user.ini line PHP applied last for name in folder: the
// deepest at or above it, or the document root's.
func iniLineAt(folder, name string, ini []FolderPHP, rootINI []PHPSetting) (PHPSetting, bool) {
	var found PHPSetting
	ok, depth := false, -1
	for _, s := range rootINI {
		if s.Name == name {
			found, ok, depth = s, true, 0
		}
	}
	for _, f := range ini {
		if !strings.HasPrefix(folder, f.Path) || len(f.Path) <= depth {
			continue
		}
		for _, s := range f.Settings {
			if s.Name == name {
				found, ok, depth = s, true, len(f.Path)
			}
		}
	}
	return found, ok
}

// BoundFolderPHP is folders as the copy records them: sorted by path, the
// settings of a path named twice laid over each other in order
// (MergePHPSettings), each folder's settings sorted by name, a folder
// without settings left out. A folder whose path the copy does not write
// (a folder name with other characters, one that starts with a dot, or a
// path over 200 bytes; olsweb's ValidFolderPath) is a note, and so is
// every folder, in path order, from the first one past MaxSitePHPFolders
// folders or MaxSiteFolderPHPSettings settings in all: a folder kept
// after one left out could hold settings that one gave it.
func BoundFolderPHP(folders []FolderPHP) ([]FolderPHP, []FolderNote) {
	var merged []FolderPHP
	for _, f := range folders {
		if len(f.Settings) == 0 {
			continue
		}
		if i := slices.IndexFunc(merged, func(m FolderPHP) bool { return m.Path == f.Path }); i >= 0 {
			merged[i].Settings = MergePHPSettings(merged[i].Settings, f.Settings)
			continue
		}
		merged = append(merged, FolderPHP{Path: f.Path, Settings: slices.Clone(f.Settings)})
	}
	slices.SortStableFunc(merged, func(a, b FolderPHP) int { return strings.Compare(a.Path, b.Path) })
	var out []FolderPHP
	var notes []FolderNote
	total, full := 0, false
	for _, f := range merged {
		slices.SortStableFunc(f.Settings, func(a, b PHPSetting) int { return strings.Compare(a.Name, b.Name) })
		first := f.Settings[0]
		switch {
		case !folderPHPPath(f.Path):
			notes = addFolderNote(notes, FolderNote{Folder: f.Path, Text: "The PHP settings the old server gave the folder " + folderNoteText(f.Path, 200) + " are not carried: this server writes PHP settings only for a folder whose names use letters, digits and . _ @ ~ - and do not start with a dot, in a path of at most 200 characters. If the folder's scripts need them, set them again after the move.", Where: folderWhere(first.File, first.Line)})
			continue
		case !full && (len(out) == MaxSitePHPFolders || total+len(f.Settings) > MaxSiteFolderPHPSettings):
			full = true
		}
		if full {
			notes = addFolderNote(notes, FolderNote{Folder: f.Path, Text: "The PHP settings the old server gave the folder " + f.Path + " are not carried: this server carries PHP settings for at most " + strconv.Itoa(MaxSitePHPFolders) + " folders of one website, and at most " + strconv.Itoa(MaxSiteFolderPHPSettings) + " settings in those folders together, and the folders before it in path order use them up. If the folder's scripts need them, set them again after the move.", Where: folderWhere(first.File, first.Line)})
			continue
		}
		total += len(f.Settings)
		out = append(out, f)
	}
	return out, notes
}

// folderPHPPath reports a folder path the copy writes PHP settings for,
// exactly as olsweb's ValidFolderPath does: "/", then folder names of
// rulePathPart's characters, each followed by "/", at most 200 bytes.
func folderPHPPath(p string) bool {
	if len(p) < 3 || len(p) > 200 || p[0] != '/' || !strings.HasSuffix(p, "/") {
		return false
	}
	for _, part := range strings.Split(p[1:len(p)-1], "/") {
		if !rulePathPart.MatchString(part) {
			return false
		}
	}
	return true
}

// addFolderNote adds n to notes, past maxFolderNotes only one that says
// there are more.
func addFolderNote(notes []FolderNote, n FolderNote) []FolderNote {
	switch {
	case len(notes) < maxFolderNotes-1:
		return append(notes, n)
	case len(notes) == maxFolderNotes-1:
		return append(notes, FolderNote{Text: "The PHP settings of the website's folders have more lines that are not carried than this list shows."})
	}
	return notes
}

// folderNoteText is a name or path from the old server's files as a note
// shows it: control characters as spaces, at most n bytes.
func folderNoteText(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "") + "..."
	}
	return s
}

// folderWhere is where a line stands, as a note names it.
func folderWhere(file string, line int) string {
	if line <= 0 {
		return folderNoteText(file, 300)
	}
	return fmt.Sprintf("%s line %d", folderNoteText(file, 300), line)
}

// folderINIUnread is the warning for a .user.ini below the document root
// the scan could not read.
func folderINIUnread(file, folder, why string) FileWarning {
	return FileWarning{File: file, Reason: "the .user.ini of the folder " + folderNoteText(folder, 200) + " was not read (" + why + "), so what PHP settings it gave that folder, and whether it made PHP run a file before every script there (such as a firewall), is not known. Check it on the old server before cutover, and set what the folder needs again after the move."}
}
