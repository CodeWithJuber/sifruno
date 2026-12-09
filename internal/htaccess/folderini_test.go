package htaccess

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/olsweb"
)

// show is a folder's settings as "path name=value", locked ones marked.
func showFolders(folders []FolderPHP) []string {
	var out []string
	for _, f := range folders {
		for _, s := range f.Settings {
			line := f.Path + " " + s.Name + "=" + s.Value
			if s.Admin {
				line += " (locked)"
			}
			out = append(out, line)
		}
	}
	return out
}

func showNotes(notes []FolderNote) []string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Where+": "+n.Text)
	}
	return out
}

// lockedByPool is how the caller words a setting the PHP-FPM pool locked.
var lockedByPool = map[string]string{"max_execution_time": "the website's PHP-FPM pool on the old server sets it with a php_admin line, which a .user.ini cannot change, so the line did nothing there"}

// A PHP-FPM site's folders: each folder holds its own file's lines, read
// by the root's rule, without a setting the pool locked.
func TestUserINIFolderPHPReadsEachFolderOwnLines(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		".user.ini":                 "memory_limit = 256M\n",
		"blog/.user.ini":            "; WordPress\nmemory_limit = 512M\nmax_execution_time = 300\ndisplay_errors = Off\nopen_basedir = /home/a\n",
		"blog/wp-admin/.user.ini":   "upload_max_filesize = 64M\npost_max_size = 64M\nmemory_limit = 768M\n",
		"blog/wp-content/x.txt":     "no .user.ini here",
		"shop/.user.ini":            wordfenceUserINI + "[PATH=/home/a/shop/cart]\nmax_input_vars = 5000\n",
		"my files/.user.ini":        "memory_limit = 64M\n",
		".well-known/x/.user.ini":   "memory_limit = 32M\n",
		"blog/wp-admin/.htaccess":   "Options -Indexes\n",
		"blog/wp-content/.user.ini": "; nothing\n",
	})
	site := scan(t, root, LayoutSingle, DefaultLimits()).Sites[0]
	got := UserINIFolderPHP(site.UserINIFolders, site.UserINIFoldersOver, lockedByPool)
	want := []string{
		"/blog/ display_errors=off",
		"/blog/ memory_limit=512M",
		"/blog/wp-admin/ memory_limit=768M",
		"/blog/wp-admin/ post_max_size=64M",
		"/blog/wp-admin/ upload_max_filesize=64M",
	}
	if g := showFolders(got.Folders); !reflect.DeepEqual(g, want) {
		t.Fatalf("folders\n%s\nwant\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
	}
	for _, f := range got.Folders {
		for _, s := range f.Settings {
			if !strings.HasSuffix(s.File, ".user.ini") || s.Line == 0 || !CarriedPHPSetting(s) {
				t.Errorf("%s %+v: not a setting the broker records, or no place of origin", f.Path, s)
			}
		}
	}
	wantNotes := []string{
		".well-known/x/.user.ini line 1: The PHP settings the old server gave the folder /.well-known/x/ are not carried: this server writes PHP settings only for a folder whose names use letters, digits and . _ @ ~ - and do not start with a dot, in a path of at most 200 characters. If the folder's scripts need them, set them again after the move.",
		"blog/.user.ini line 5: The PHP setting open_basedir in the .user.ini of the folder /blog/ is not carried: " + strings.TrimSuffix(phpRefusal("open_basedir", "/home/a"), ".") + ".",
		"blog/.user.ini line 3: The PHP setting max_execution_time in the .user.ini of the folder /blog/ is not carried: the website's PHP-FPM pool on the old server sets it with a php_admin line, which a .user.ini cannot change, so the line did nothing there.",
		"my files/.user.ini line 1: The PHP settings the old server gave the folder /my files/ are not carried: this server writes PHP settings only for a folder whose names use letters, digits and . _ @ ~ - and do not start with a dot, in a path of at most 200 characters. If the folder's scripts need them, set them again after the move.",
		"shop/.user.ini line 5: The PHP setting max_input_vars in the .user.ini of the folder /shop/ is not carried: it is in a [PATH=...] or [HOST=...] section, so on the old server it applied to that path or host only, and this server sets PHP options for the whole site.",
	}
	// Notes come in the walk's order, then the folders BoundFolderPHP left
	// out in path order.
	notes := showNotes(got.Notes)
	wantOrder := []string{wantNotes[1], wantNotes[2], wantNotes[4], wantNotes[0], wantNotes[3]}
	if !reflect.DeepEqual(notes, wantOrder) {
		t.Fatalf("notes\n%s\nwant\n%s", strings.Join(notes, "\n"), strings.Join(wantOrder, "\n"))
	}
	if len(got.Warnings) != 1 || got.Warnings[0].File != "shop/.user.ini" || got.Warnings[0].Directive != "auto_prepend_file" {
		t.Fatalf("warnings %+v", got.Warnings)
	}
	// What the copy records is what olsweb checks.
	if err := olsweb.CheckPHPFolders(olsFolders(got.Folders), 1024); err != nil {
		t.Fatal(err)
	}

	// Files the scan did not read are one note.
	got = UserINIFolderPHP(nil, 3, nil)
	if len(got.Folders) != 0 || len(got.Notes) != 1 || got.Notes[0].Text != "3 more .user.ini files below the website's document root were not read: Sifruno reads at most 64 of one website's, so the PHP settings they gave their folders are not carried. If those folders' scripts need them, set them again after the move." {
		t.Fatalf("over: %+v", got)
	}
}

func olsFolders(folders []FolderPHP) []olsweb.PHPFolder {
	var out []olsweb.PHPFolder
	for _, f := range folders {
		of := olsweb.PHPFolder{Path: f.Path}
		for _, s := range f.Settings {
			of.Settings = append(of.Settings, olsweb.PHPSetting{Name: s.Name, Value: s.Value, Flag: s.Flag, Admin: s.Admin})
		}
		out = append(out, of)
	}
	return out
}

func setting(file string, line int, name, value string) PHPSetting {
	return PHPSetting{File: file, Line: line, Name: name, Value: value}
}

func TestBoundFolderPHP(t *testing.T) {
	// Sorted by path, each folder's settings by name, a path named twice
	// laid over itself, a folder without settings left out.
	got, notes := BoundFolderPHP([]FolderPHP{
		{Path: "/b/", Settings: []PHPSetting{setting("b/.user.ini", 2, "post_max_size", "8M"), setting("b/.user.ini", 1, "memory_limit", "64M")}},
		{Path: "/a-b/", Settings: []PHPSetting{setting("a-b/.user.ini", 1, "memory_limit", "32M")}},
		{Path: "/a/"},
		{Path: "/b/", Settings: []PHPSetting{setting("vhost.conf", 9, "memory_limit", "96M")}},
	})
	want := []string{"/a-b/ memory_limit=32M", "/b/ memory_limit=96M", "/b/ post_max_size=8M"}
	if g := showFolders(got); !reflect.DeepEqual(g, want) || len(notes) != 0 {
		t.Fatalf("folders %q, notes %q", g, showNotes(notes))
	}

	// More folders than the copy carries: the first ones in path order
	// carry, and every one after them is a note.
	var many []FolderPHP
	for i := MaxSitePHPFolders + 1; i > 0; i-- {
		many = append(many, FolderPHP{Path: fmt.Sprintf("/f%02d/", i), Settings: []PHPSetting{setting(fmt.Sprintf("f%02d/.user.ini", i), 1, "memory_limit", "64M")}})
	}
	got, notes = BoundFolderPHP(many)
	if len(got) != MaxSitePHPFolders || got[0].Path != "/f01/" || got[MaxSitePHPFolders-1].Path != "/f16/" || len(notes) != 1 || notes[0].Folder != "/f17/" ||
		showNotes(notes)[0] != "f17/.user.ini line 1: The PHP settings the old server gave the folder /f17/ are not carried: this server carries PHP settings for at most 16 folders of one website, and at most 128 settings in those folders together, and the folders before it in path order use them up. If the folder's scripts need them, set them again after the move." {
		t.Fatalf("%d folders, notes %q", len(got), showNotes(notes))
	}

	// More settings than the copy carries: a smaller folder after the one
	// that does not fit is left out too, as it may hold that one's
	// settings.
	big := func(path string, n int) FolderPHP {
		f := FolderPHP{Path: path}
		for i := range n {
			f.Settings = append(f.Settings, setting(strings.Trim(path, "/")+"/.user.ini", i+1, "s"+strconv.Itoa(100+i), "1"))
		}
		return f
	}
	got, notes = BoundFolderPHP([]FolderPHP{big("/a/", 60), big("/b/", 60), big("/c/", 10), big("/c/d/", 1)})
	if len(got) != 2 || got[1].Path != "/b/" || len(notes) != 2 || notes[0].Folder != "/c/" || notes[1].Folder != "/c/d/" {
		t.Fatalf("%d folders, notes %q", len(got), showNotes(notes))
	}

	// Paths the copy does not write are notes; they do not count.
	var paths []FolderPHP
	for _, p := range []string{"", "/", "a/", "/a", "/a//b/", "/./", "/../", "/a/../b/", "/.git/", "/x y/", "/a\x00/", "/" + strings.Repeat("a", 200) + "/", "/ok/"} {
		paths = append(paths, FolderPHP{Path: p, Settings: []PHPSetting{setting(".user.ini", 1, "memory_limit", "64M")}})
	}
	got, notes = BoundFolderPHP(paths)
	if len(got) != 1 || got[0].Path != "/ok/" || len(notes) != len(paths)-1 {
		t.Fatalf("%d folders, notes %q", len(got), showNotes(notes))
	}
	for _, n := range notes {
		if strings.ContainsAny(n.Text, "\x00") || len(n.Text) > 600 {
			t.Errorf("note %q", n.Text)
		}
	}
}

// folderPHPPath is olsweb's ValidFolderPath, which the copy checks a
// recorded folder with.
func TestFolderPHPPathIsTheCopys(t *testing.T) {
	for _, p := range []string{"", "/", "//", "/a/", "a/", "/a", "/a//b/", "//a/", "/a/b//", "/./", "/../", "/a/../b/", "/.git/", "/x y/", "/~user/", "/wp-admin/", "/a.b/", "/@x/",
		"/" + strings.Repeat("a", 127) + "/", "/" + strings.Repeat("a", 128) + "/", "/" + strings.Repeat("ab/", 66), "/" + strings.Repeat("ab/", 67), "/é/", "/a\n/"} {
		if got, want := folderPHPPath(p), olsweb.ValidFolderPath(p); got != want {
			t.Errorf("%q: %v, olsweb says %v", p, got, want)
		}
	}
}

// An OpenLiteSpeed site whose LSPHP read .user.ini files: the contexts'
// lines first, then each .user.ini from the document root down, except
// over a php_admin line.
func TestLayFolderPHPAsLSPHPApplies(t *testing.T) {
	ctx := func(path string, settings ...PHPSetting) FolderPHP { return FolderPHP{Path: path, Settings: settings} }
	value := func(line int, name, v string) PHPSetting { return setting("vhost.conf", line, name, v) }
	admin := func(line int, name, v string) PHPSetting {
		s := setting("vhost.conf", line, name, v)
		s.Admin = true
		return s
	}
	ini := func(file string, line int, name, v string) PHPSetting { return setting(file, line, name, v) }
	contexts := []FolderPHP{
		ctx("/a/", value(10, "memory_limit", "300M"), value(11, "max_input_vars", "3000"), admin(12, "post_max_size", "16M")),
		ctx("/a/b/", value(20, "upload_max_filesize", "2M")),
		ctx("/c/", value(30, "max_execution_time", "90")),
		ctx("/d/e/", admin(40, "memory_limit", "128M")),
	}
	folders := []FolderPHP{
		ctx("/a/", ini("a/.user.ini", 1, "memory_limit", "400M"), ini("a/.user.ini", 2, "post_max_size", "64M")),
		ctx("/a/b/", ini("a/b/.user.ini", 1, "post_max_size", "32M"), ini("a/b/.user.ini", 2, "max_input_vars", "4000")),
		ctx("/d/", ini("d/.user.ini", 1, "memory_limit", "256M")),
	}
	root := []PHPSetting{ini(".user.ini", 3, "max_execution_time", "60")}
	got, notes := LayFolderPHP(contexts, folders, root)
	want := []string{
		// /a/: the .user.ini's memory_limit, the context's own
		// max_input_vars and locked post_max_size.
		"/a/ max_input_vars=3000",
		"/a/ memory_limit=400M",
		"/a/ post_max_size=16M (locked)",
		// /a/b/: the context's upload_max_filesize and the .user.ini's
		// max_input_vars, which a deeper context or file gives as on the
		// old server; post_max_size stays locked from /a/.
		"/a/b/ max_input_vars=4000",
		"/a/b/ upload_max_filesize=2M",
		// /d/: the .user.ini's, which applies above the context below it.
		"/d/ memory_limit=256M",
		"/d/e/ memory_limit=128M (locked)",
	}
	if g := showFolders(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("folders\n%s\nwant\n%s", strings.Join(g, "\n"), strings.Join(want, "\n"))
	}
	wantNotes := []string{
		"vhost.conf line 10: The PHP setting memory_limit in the virtual host's context for the folder /a/ is not carried: the website's a/.user.ini sets it too (line 1), and LSPHP applied the .user.ini files after the context's line, so the line did nothing there.",
		"vhost.conf line 30: The PHP setting max_execution_time in the virtual host's context for the folder /c/ is not carried: the website's .user.ini sets it too (line 3), and LSPHP applied the .user.ini files after the context's line, so the line did nothing there.",
		"a/.user.ini line 2: The PHP setting post_max_size in the .user.ini of the folder /a/ is not carried: the virtual host's context for the folder /a/ sets it with a php_admin line (vhost.conf line 12), which a .user.ini cannot change, so the line did nothing there.",
		"a/b/.user.ini line 1: The PHP setting post_max_size in the .user.ini of the folder /a/b/ is not carried: the virtual host's context for the folder /a/ sets it with a php_admin line (vhost.conf line 12), which a .user.ini cannot change, so the line did nothing there.",
	}
	if g := showNotes(notes); !reflect.DeepEqual(g, wantNotes) {
		t.Fatalf("notes\n%s\nwant\n%s", strings.Join(g, "\n"), strings.Join(wantNotes, "\n"))
	}
	if err := olsweb.CheckPHPFolders(olsFolders(got), 1024); err != nil {
		t.Fatal(err)
	}

	// Only one kind: the other is passed through, bounded.
	if got, notes := LayFolderPHP(contexts, nil, nil); len(got) != 4 || len(notes) != 0 {
		t.Fatalf("contexts only: %q %q", showFolders(got), showNotes(notes))
	}
	if got, notes := LayFolderPHP(nil, folders, root); len(got) != 3 || len(notes) != 0 {
		t.Fatalf(".user.ini only: %q %q", showFolders(got), showNotes(notes))
	}
}

func TestFolderNotesAreBounded(t *testing.T) {
	var found []UserINIFolder
	for i := range 40 {
		found = append(found, UserINIFolder{Path: fmt.Sprintf("/f%02d/", i), File: fmt.Sprintf("f%02d/.user.ini", i), PHP: UserINISettings(fmt.Sprintf("f%02d/.user.ini", i), []byte("open_basedir = /a\ndefault_charset = UTF-8\n"))})
	}
	got := UserINIFolderPHP(found, 0, nil)
	if len(got.Notes) != maxFolderNotes || got.Notes[maxFolderNotes-1].Text != "The PHP settings of the website's folders have more lines that are not carried than this list shows." {
		t.Fatalf("%d notes, last %+v", len(got.Notes), got.Notes[len(got.Notes)-1])
	}
}
