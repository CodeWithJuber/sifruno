package olsweb

import (
	"errors"
	"strings"
	"testing"
)

func phpFolderSite(memoryMiB int, folders ...PHPFolder) Server {
	s := folderSite()
	s.Sites[0].Limits.MemoryMiB = memoryMiB
	s.Sites[0].PHPFolders = folders
	return s
}

func TestPHPFoldersValidation(t *testing.T) {
	mem := func(v string) PHPSetting { return PHPSetting{Name: "memory_limit", Value: v} }
	errs := PHPSetting{Name: "display_errors", Value: "off", Flag: true}
	ok := [][]PHPFolder{
		nil,
		{{Path: "/blog/", Settings: []PHPSetting{mem("256M")}}},
		{{Path: "/a/", Settings: []PHPSetting{errs, mem("128M")}}, {Path: "/a/b/", Settings: []PHPSetting{mem("64M")}}, {Path: "/b/", Settings: []PHPSetting{errs}}},
	}
	for i, folders := range ok {
		if err := Validate(phpFolderSite(1024, folders...)); err != nil {
			t.Errorf("ok[%d]: %v", i, err)
		}
		if err := CheckPHPFolders(folders, 1024); err != nil {
			t.Errorf("ok[%d] CheckPHPFolders: %v", i, err)
		}
	}
	bad := map[string][]PHPFolder{
		"root":            {{Path: "/", Settings: []PHPSetting{mem("64M")}}},
		"no slash":        {{Path: "/blog", Settings: []PHPSetting{mem("64M")}}},
		"dot dot":         {{Path: "/a/../", Settings: []PHPSetting{mem("64M")}}},
		"hidden":          {{Path: "/.git/", Settings: []PHPSetting{mem("64M")}}},
		"space":           {{Path: "/a b/", Settings: []PHPSetting{mem("64M")}}},
		"unsorted":        {{Path: "/b/", Settings: []PHPSetting{mem("64M")}}, {Path: "/a/", Settings: []PHPSetting{mem("64M")}}},
		"twice":           {{Path: "/a/", Settings: []PHPSetting{mem("64M")}}, {Path: "/a/", Settings: []PHPSetting{errs}}},
		"no settings":     {{Path: "/a/"}},
		"unknown setting": {{Path: "/a/", Settings: []PHPSetting{{Name: "auto_prepend_file", Value: "x.php"}}}},
		"value newline":   {{Path: "/a/", Settings: []PHPSetting{{Name: "max_input_vars", Value: "1\nphpIniOverride x"}}}},
		"value brace":     {{Path: "/a/", Settings: []PHPSetting{{Name: "max_input_vars", Value: "1}"}}}},
		"unsorted inside": {{Path: "/a/", Settings: []PHPSetting{mem("64M"), errs}}},
		"memory above":    {{Path: "/a/", Settings: []PHPSetting{mem("2G")}}},
		"memory no limit": {{Path: "/a/", Settings: []PHPSetting{mem("-1")}}},
	}
	for name, folders := range bad {
		t.Run(name, func(t *testing.T) {
			var fe *FieldError
			if err := Validate(phpFolderSite(1024, folders...)); !errors.As(err, &fe) || !strings.HasPrefix(fe.Field, "sites[0].php_folders") {
				t.Fatalf("Validate: got %v", err)
			}
			if err := CheckPHPFolders(folders, 1024); !errors.As(err, &fe) || !strings.HasPrefix(fe.Field, "site.php_folders") {
				t.Fatalf("CheckPHPFolders: got %v", err)
			}
		})
	}
}

func TestPHPFoldersBounds(t *testing.T) {
	path := func(i int) string { return "/f" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + "/" }
	many := make([]PHPFolder, MaxPHPFolders+1)
	for i := range many {
		many[i] = PHPFolder{Path: path(i), Settings: []PHPSetting{{Name: "memory_limit", Value: "64M"}}}
	}
	if err := Validate(phpFolderSite(0, many[:MaxPHPFolders]...)); err != nil {
		t.Fatalf("refused %d folders: %v", MaxPHPFolders, err)
	}
	if err := Validate(phpFolderSite(0, many...)); err == nil {
		t.Fatal("accepted more folders than the bound")
	}
	// Each folder within the per-folder bound, all together above the
	// shared one.
	per := MaxPHPFolderSettings/MaxPHPFolders + 1
	names := []string{"date.timezone", "default_socket_timeout", "display_errors", "error_reporting", "log_errors",
		"max_execution_time", "max_file_uploads", "max_input_time", "max_input_vars", "memory_limit"}
	values := map[string]PHPSetting{
		"date.timezone": {Value: "UTC"}, "display_errors": {Value: "off", Flag: true}, "log_errors": {Value: "on", Flag: true},
		"memory_limit": {Value: "64M"},
	}
	if per > len(names) {
		t.Fatalf("test needs %d setting names", per)
	}
	full := make([]PHPFolder, MaxPHPFolders)
	for i := range full {
		full[i].Path = path(i)
		for _, n := range names[:per] {
			s := values[n]
			if s.Value == "" {
				s.Value = "10"
			}
			s.Name = n
			full[i].Settings = append(full[i].Settings, s)
		}
	}
	var fe *FieldError
	if err := Validate(phpFolderSite(0, full...)); !errors.As(err, &fe) || fe.Field != "sites[0].php_folders" {
		t.Fatalf("settings above the shared bound: got %v", err)
	}
	full[0].Settings = full[0].Settings[:1]
	if err := CheckPHPFolders(full[:MaxPHPFolderSettings/per+1], 0); err != nil {
		t.Fatalf("settings within the bound: %v", err)
	}
}
