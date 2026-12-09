package olsweb

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func setting(name, value string, admin bool) PHPSetting {
	return PHPSetting{Name: name, Value: value, Admin: admin}
}

// A deeper folder's line wins for a name unless a folder above locked it;
// a deeper php_admin line replaces a shallower lock; folders beside the
// path, or below it, give nothing.
func TestMergedPHPSettings(t *testing.T) {
	folders := []PHPFolder{
		{Path: "/a/", Settings: []PHPSetting{setting("max_execution_time", "60", false), setting("max_input_vars", "2000", true), setting("precision", "10", true)}},
		{Path: "/a/b/", Settings: []PHPSetting{setting("max_execution_time", "90", false), setting("max_input_vars", "5000", false), setting("precision", "12", true)}},
		{Path: "/a/b/c/", Settings: []PHPSetting{setting("memory_limit", "300M", false)}},
		{Path: "/ab/", Settings: []PHPSetting{setting("upload_max_filesize", "8M", false)}},
	}
	got := mergedPHPSettings(folders, "/a/b/")
	want := []PHPSetting{setting("max_execution_time", "90", false), setting("max_input_vars", "2000", true), setting("precision", "12", true)}
	if !slices.Equal(got, want) {
		t.Fatalf("merged at /a/b/:\n got %+v\nwant %+v", got, want)
	}
	if got := mergedPHPSettings(folders, "/z/"); len(got) != 0 {
		t.Fatalf("merged at /z/: %+v", got)
	}
	if got := mergedPHPSettings(folders, "/ab/x/"); !slices.Equal(got, []PHPSetting{setting("upload_max_filesize", "8M", false)}) {
		t.Fatalf("/ab/ is not inside /a/: %+v", got)
	}
}

func TestShadowedPHPFolders(t *testing.T) {
	php := func(paths ...string) []PHPFolder {
		var out []PHPFolder
		for _, p := range paths {
			out = append(out, PHPFolder{Path: p, Settings: []PHPSetting{setting("max_execution_time", "60", false)}})
		}
		return out
	}
	site := Site{
		Folders: []Folder{
			{Path: "/closed/", Hosts: HostsNone},
			{Path: "/open/", Hosts: HostsAll, Realm: &FolderRealm{Name: "R", UserFile: "/var/lib/sifruno-realms/s/realm1.htpasswd"}},
			// Names closed only: no context for the folder itself.
			{Path: "/names/", Hosts: HostsAll, Deny: &DenyNames{Names: []string{"secret.txt"}}},
		},
		PHPFolders: php("/closed/", "/closed/in/", "/names/", "/names/in/", "/open/", "/open/in/", "/other/"),
	}
	want := []string{"/closed/", "/closed/in/", "/open/in/"}
	if got := ShadowedPHPFolders(site); !slices.Equal(got, want) {
		t.Fatalf("shadowed: got %v, want %v", got, want)
	}
	site.Suspended = true
	if got := ShadowedPHPFolders(site); len(got) != 0 {
		t.Fatalf("a suspended site renders no PHP folder, so none is shadowed: %v", got)
	}
}

// Every PHP folder is either a plain context of its own, part of the
// protected folder's context that covers it, or listed as shadowed.
func TestEveryPHPFolderIsRenderedOrShadowed(t *testing.T) {
	spec := loadSpec(t, "testdata/golden/php-folders/spec.json")
	files, err := Render(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range spec.Sites {
		conf := string(files[VhostConfigPath(s.Name)])
		shadowed := ShadowedPHPFolders(s)
		for _, p := range s.PHPFolders {
			plain := strings.Contains(conf, "\ncontext "+p.Path+" {\n")
			_, covered := coveringFolder(s.Folders, p.Path)
			inRegex := covered && strings.Contains(conf, "\ncontext exp:(?s)^"+regexQuote(p.Path)+".* {\n") && !slices.Contains(shadowed, p.Path)
			switch {
			case s.Suspended:
				if plain {
					t.Errorf("%s: suspended site renders %s", s.Name, p.Path)
				}
			case plain == (inRegex || slices.Contains(shadowed, p.Path)):
				t.Errorf("%s %s: plain %v, in a protected folder's context %v, shadowed %v", s.Name, p.Path, plain, inRegex, slices.Contains(shadowed, p.Path))
			}
		}
	}
}

func TestContextPHPIniForm(t *testing.T) {
	var b bytes.Buffer
	writeContextPHPIni(&b, []PHPSetting{{Name: "display_errors", Value: "off", Flag: true, Admin: true}, {Name: "max_execution_time", Value: "60"}})
	want := "  phpIniOverride  {\nphp_admin_flag display_errors off\nphp_value max_execution_time 60\n  }\n"
	if b.String() != want {
		t.Fatalf("got %q, want %q", b.String(), want)
	}
	b.Reset()
	writeContextPHPIni(&b, nil)
	if b.Len() != 0 {
		t.Fatalf("no settings, no block: %q", b.String())
	}
}
