package hostaccounts

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
	"sifruno/internal/olsweb"
)

// PHP settings for single folders are recorded with the site's set, in
// the record's canonical form, and a set without them keeps its form.
func TestSitePHPFoldersAreRecorded(t *testing.T) {
	s, _ := webStore(t)
	live := liveFixture(t, s)
	defer busy(s, live.Account.ID)()
	folders := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "display_errors", Value: "on", Flag: true}, {Name: "memory_limit", Value: "512M"}}},
		{Path: "/blog/wp-admin/", Settings: []olsweb.PHPSetting{{Name: "max_execution_time", Value: "300", Admin: true}}},
	}
	p := SiteProtection{Users: map[string][]byte{}, PHPFolders: folders}
	if err := s.setSiteFolders(context.Background(), live.Account.ID, p, "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	encoded := recordFor(t, s, live.Account.ID).Folders
	stored, ok := decodeFolders(encoded)
	if !ok || !reflect.DeepEqual(stored.PHPFolders, folders) {
		t.Fatalf("recorded %q", encoded)
	}
	if !validStoredFolders(live.Account.ID, encoded) {
		t.Fatalf("the recorded set is refused: %s", encoded)
	}
	older := encodeFolders(siteFolders{Users: map[string]string{}, PHPSettings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}}})
	if strings.Contains(older, "php_folders") {
		t.Fatalf("a set without PHP folders changed its form: %s", older)
	}
}

func TestStoredPHPFoldersAreChecked(t *testing.T) {
	mem := olsweb.PHPSetting{Name: "memory_limit", Value: "256M"}
	for name, folders := range map[string][]olsweb.PHPFolder{
		"file setting": {{Path: "/a/", Settings: []olsweb.PHPSetting{{Name: "auto_prepend_file", Value: "x.php"}}}},
		"path value":   {{Path: "/a/", Settings: []olsweb.PHPSetting{{Name: "max_input_vars", Value: "/etc/passwd"}}}},
		"bad path":     {{Path: "/a/../", Settings: []olsweb.PHPSetting{mem}}},
		"site root":    {{Path: "/", Settings: []olsweb.PHPSetting{mem}}},
		"unsorted":     {{Path: "/b/", Settings: []olsweb.PHPSetting{mem}}, {Path: "/a/", Settings: []olsweb.PHPSetting{mem}}},
		"twice":        {{Path: "/a/", Settings: []olsweb.PHPSetting{mem}}, {Path: "/a/", Settings: []olsweb.PHPSetting{mem}}},
		"empty":        {{Path: "/a/"}},
		"not a size":   {{Path: "/a/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "lots"}}}},
	} {
		if validStoredPHPFolders(folders) {
			t.Errorf("%s: accepted %+v", name, folders)
		}
	}
	// memory_limit above any plan is written at the plan's memory, as for
	// the site's own settings.
	if !validStoredPHPFolders([]olsweb.PHPFolder{{Path: "/a/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "99G"}}}}) {
		t.Error("refused a set the converter makes")
	}
}

func TestProtectionPHPFoldersAreSorted(t *testing.T) {
	conv := htaccess.SiteConversion{PHPFolders: []htaccess.FolderPHP{
		{Path: "/shop/", Settings: []htaccess.PHPSetting{{Name: "memory_limit", Value: "256M"}, {Name: "display_errors", Value: "off", Flag: true, Admin: true}}},
		{Path: "/blog/", Settings: []htaccess.PHPSetting{{Name: "upload_max_filesize", Value: "64M"}}},
	}}
	if !converts(conv) {
		t.Fatal("PHP folders alone are not carried")
	}
	want := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "upload_max_filesize", Value: "64M"}}},
		{Path: "/shop/", Settings: []olsweb.PHPSetting{{Name: "display_errors", Value: "off", Flag: true, Admin: true}, {Name: "memory_limit", Value: "256M"}}},
	}
	got := protectionPHPFolders(conv)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if !validStoredPHPFolders(got) {
		t.Fatalf("not a valid stored set: %+v", got)
	}
}
