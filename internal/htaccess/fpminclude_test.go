package htaccess

import (
	"reflect"
	"testing"
)

// TestFPMPoolSettingsAcrossIncludedFiles reads a pool PHP-FPM read from
// three files: the pool's own, and two its include lines led to. The
// first line of a kind wins across them as in one file, a php_admin line
// in any of them wins over every php_value line, and each setting, or
// line not carried, names the file and line it stands on.
func TestFPMPoolSettingsAcrossIncludedFiles(t *testing.T) {
	own := "/etc/php-fpm.d/shop.conf"
	more := "/etc/php-fpm.d/extra/shop-more.conf"
	last := "/etc/php-fpm.d/extra/shop-last.conf"
	lines := poolLines(3,
		"php_value[memory_limit] = 128M",
		"php_value[upload_max_filesize] = 16M",
	)
	lines = append(lines, inFile(more, poolLines(1,
		"php_value[memory_limit] = 512M",
		"php_admin_value[upload_max_filesize] = 64M",
		"php_value[max_input_vars] = 3000",
		"php_value[ max_input_time ] = 9",
	))...)
	lines = append(lines, PoolLine{Line: 5, Directive: "include = /srv/pools/*.conf", File: more, Reason: "PHP-FPM also reads the files this line names, and Sifruno did not"})
	lines = append(lines, inFile(last, poolLines(2,
		"php_value[max_input_vars] = 1000",
		"php_value[date.timezone] = Europe/Paris",
	))...)
	// The include line's note is not a php_admin line, though it names
	// one's directive in its own.
	lines = append(lines, PoolLine{Line: 9, Directive: "php_admin_value", Name: "date.timezone", File: last, Reason: "a note"})

	got := FPMPoolSettings(own, lines)
	want := []PHPSetting{
		{File: own, Line: 3, Name: "memory_limit", Value: "128M"},
		{File: more, Line: 2, Name: "upload_max_filesize", Value: "64M", Admin: true},
		{File: more, Line: 3, Name: "max_input_vars", Value: "3000"},
		{File: last, Line: 3, Name: "date.timezone", Value: "Europe/Paris"},
	}
	if !reflect.DeepEqual(got.Settings, want) {
		t.Fatalf("settings\n%+v\nwant\n%+v", got.Settings, want)
	}
	if !reflect.DeepEqual(got.Locked, []string{"upload_max_filesize"}) {
		t.Fatalf("locked %q", got.Locked)
	}
	wantNot := []FileWarning{
		{File: more, Line: 4, Directive: "max_input_time", Reason: "PHP-FPM takes the name between the brackets as written, spaces included, so the line named no setting and did nothing on the old server either"},
		{File: more, Line: 5, Directive: "include = /srv/pools/*.conf", Reason: "PHP-FPM also reads the files this line names, and Sifruno did not"},
		{File: last, Line: 9, Directive: "php_admin_value", Reason: "a note"},
	}
	if !reflect.DeepEqual(got.NotCarried, wantNot) {
		t.Fatalf("not carried\n%+v\nwant\n%+v", got.NotCarried, wantNot)
	}
}

// inFile names file on each line.
func inFile(file string, lines []PoolLine) []PoolLine {
	for i := range lines {
		lines[i].File = file
	}
	return lines
}
