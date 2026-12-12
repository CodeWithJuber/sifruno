package sitefiles

import (
	"bufio"
	"strings"
	"testing"

	"sifruno/internal/htaccess"
)

func TestSplitPathRefusesWhatLeavesTheHome(t *testing.T) {
	long := strings.Repeat("a", MaxNameBytes)
	deep := strings.TrimSuffix(strings.Repeat("a/", MaxDepth), "/")
	for _, p := range []string{"public_html", "public_html/index.php", ".htaccess", "a b/ç.txt", long, deep, "...", "a..b"} {
		if _, ok := SplitPath(p); !ok {
			t.Errorf("%q must be accepted", p)
		}
	}
	for _, p := range []string{
		"/etc/shadow", "../x", "a/../../b", "..", ".", "./a", "a/.", "a//b", "a/", "/", "a\x00b", "a\nb", "a\tb", "a\x7fb", "a\u0085b",
		long + "a", deep + "/a", strings.Repeat("ab/", 400) + "c", "\xff\xfe", "a\\..",
	} {
		if p == "a\\.." {
			// A backslash is an ordinary character in a Linux name.
			if _, ok := SplitPath(p); !ok {
				t.Errorf("%q must be accepted", p)
			}
			continue
		}
		if _, ok := SplitPath(p); ok {
			t.Errorf("%q must be refused", p)
		}
	}
	if names, ok := SplitPath(""); !ok || names != nil {
		t.Fatal("the empty path is the home")
	}
}

func TestValidateTakesOnlyEachOperationsFields(t *testing.T) {
	ok := []Request{
		{Op: OpList},
		{Op: OpList, Path: "public_html"},
		{Op: OpRead, Path: "a.txt"},
		{Op: OpDownload, Path: "a.zip"},
		{Op: OpWrite, Path: "a.txt", Size: MaxTextBytes},
		{Op: OpWrite, Path: "a.txt", Size: 3, ExpectedVersion: "0123456789abcdef"},
		{Op: OpUpload, Path: "a.zip", Size: MaxUploadBytes, Overwrite: true},
		{Op: OpMkdir, Path: "new"},
		{Op: OpRename, Path: "a", To: "b/a"},
		{Op: OpRename, Path: "a", To: "ab"},
		{Op: OpDelete, Path: "a"},
		{Op: OpMode, Path: "a", Mode: "0640"},
		{Op: OpMode, Path: "a", Mode: "755"},
		{Op: OpAccess, Path: "public_html"},
	}
	for _, r := range ok {
		if err := Validate(r); err != nil {
			t.Errorf("%+v must be accepted", r)
		}
	}
	bad := []Request{
		{Op: "exec", Path: "a"},
		{Op: OpRead},
		{Op: OpDelete},
		{Op: OpMkdir},
		{Op: OpList, Size: 1},
		{Op: OpRead, Path: "a", Mode: "0644"},
		{Op: OpWrite, Path: "a", Size: MaxTextBytes + 1},
		{Op: OpWrite, Path: "a", Size: -1},
		{Op: OpWrite, Path: "a", Overwrite: true},
		{Op: OpWrite, Path: "a", ExpectedVersion: "yesterday"},
		{Op: OpWrite, Path: "a", ExpectedVersion: "0123456789ABCDEF"},
		{Op: OpUpload, Path: "a", Size: MaxUploadBytes + 1},
		{Op: OpUpload, Path: "a", ExpectedVersion: "0123456789abcdef"},
		{Op: OpRename, Path: "a"},
		{Op: OpRename, Path: "a", To: "a"},
		{Op: OpRename, Path: "a", To: "a/b"},
		{Op: OpRename, Path: "a", To: "../b"},
		{Op: OpMode, Path: "a", Mode: "4755"},
		{Op: OpMode, Path: "a", Mode: "2755"},
		{Op: OpMode, Path: "a", Mode: "1777"},
		{Op: OpMode, Path: "a", Mode: "0778"},
		{Op: OpMode, Path: "a", Mode: "+x"},
		{Op: OpMode, Path: "a"},
		{Op: OpDownload, Path: "/etc/shadow"},
		{Op: OpAccess},
		{Op: OpAccess, Path: "public_html", Size: 1},
		{Op: OpAccess, Path: "../public_html"},
	}
	for _, r := range bad {
		if err := Validate(r); err == nil {
			t.Errorf("%+v must be refused", r)
		}
	}
}

func TestParseRequestIsStrict(t *testing.T) {
	for _, line := range []string{
		`{"op":"list","path":"","extra":1}`,
		`{"op":"list","path":""} {"op":"list"}`,
		`{"op":"list","path":""}}`,
		`{"op":"list","path":""}]`,
		`{"op":"read","path":"../x"}`,
		`["list"]`,
		"{\"op\":\"read\",\"path\":\"a\xff\"}",
	} {
		if _, err := ParseRequest([]byte(line)); err == nil {
			t.Errorf("%s must be refused", line)
		}
	}
	if r, err := ParseRequest([]byte(`{"op":"read","path":"public_html/index.php"}`)); err != nil || r.Path != "public_html/index.php" {
		t.Fatal(r, err)
	}
}

func TestReadLineIsBounded(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 100)+"\nrest"), 16)
	if _, err := ReadLine(r, 50); err == nil {
		t.Fatal("a line over the bound must be refused")
	}
	r = bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 40)+"\nrest"), 16)
	line, err := ReadLine(r, 50)
	if err != nil || len(line) != 40 {
		t.Fatal(len(line), err)
	}
	if rest, _ := r.ReadString(0); rest != "rest" {
		t.Fatalf("the bytes after the line must stay: %q", rest)
	}
	if _, err := ReadLine(bufio.NewReader(strings.NewReader("no newline")), 50); err == nil {
		t.Fatal("a line without its newline must be refused")
	}
}

func TestParseAnswerChecksTheHelpersWords(t *testing.T) {
	const when = "2026-11-24T10:00:00.5Z"
	list := Request{Op: OpList}
	read := Request{Op: OpRead, Path: "public_html/index.php"}
	write := Request{Op: OpWrite, Path: "a.txt", Size: 5}
	rename := Request{Op: OpRename, Path: "a", To: "b/c"}
	mode := Request{Op: OpMode, Path: "a", Mode: "0600"}
	good := []struct {
		r    Request
		line string
	}{
		{list, `{}`},
		{list, `{"entries":[{"name":"a","type":"file","size":3,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"},{"name":"l","type":"link","size":0,"mode":"0777","modified":"` + when + `"}],"skipped":2,"truncated":true}`},
		{read, `{"file":{"name":"index.php","type":"file","size":10,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{write, `{"file":{"name":"a.txt","type":"file","size":5,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{rename, `{"file":{"name":"c","type":"folder","size":0,"mode":"0755","modified":"` + when + `"}}`},
		{mode, `{"file":{"name":"a","type":"file","size":1,"mode":"0600","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"error":"is_link"}`},
	}
	for _, g := range good {
		if _, err := ParseAnswer(g.r, []byte(g.line)); err != nil {
			t.Errorf("%s: %s must be accepted", g.r.Op, g.line)
		}
	}
	bad := []struct {
		r    Request
		line string
	}{
		{list, `{"entries":[{"name":"../etc","type":"file","size":3,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}]}`},
		{list, `{"entries":[{"name":"a","type":"file","size":3,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"},{"name":"a","type":"file","size":3,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}]}`},
		{list, `{"entries":[{"name":"a","type":"device","size":0,"mode":"0644","modified":"` + when + `"}]}`},
		{list, `{"entries":[{"name":"a","type":"folder","size":9,"mode":"0644","modified":"` + when + `"}]}`},
		{list, `{"entries":[{"name":"a","type":"folder","size":0,"mode":"0755","modified":"` + when + `","version":"0123456789abcdef"}]}`},
		{list, `{"entries":[{"name":"a","type":"file","size":1,"mode":"0644","modified":"` + when + `"}]}`},
		{list, `{"entries":[{"name":"a","type":"file","size":-1,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}]}`},
		{list, `{"entries":[{"name":"a","type":"file","size":1,"mode":"644","modified":"` + when + `","version":"0123456789abcdef"}]}`},
		{list, `{"file":{"name":"a","type":"file","size":1,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"file":{"name":"other.php","type":"file","size":10,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"file":{"name":"index.php","type":"file","size":1048577,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"file":{"name":"index.php","type":"link","size":0,"mode":"0777","modified":"` + when + `"}}`},
		{read, `{}`},
		{write, `{"file":{"name":"a.txt","type":"file","size":6,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{rename, `{"file":{"name":"a","type":"folder","size":0,"mode":"0755","modified":"` + when + `"}}`},
		{mode, `{"file":{"name":"a","type":"file","size":1,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"error":"a message the helper made up"}`},
		{read, `{"error":"failed"}}`},
		{list, `{}]`},
		{read, `{"error":"is_link","file":{"name":"index.php","type":"file","size":1,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"}}`},
		{read, `{"file":{"name":"index.php","type":"file","size":1,"mode":"0644","modified":"` + when + `","version":"0123456789abcdef"},"extra":1}`},
	}
	for _, b := range bad {
		if _, err := ParseAnswer(b.r, []byte(b.line)); err == nil {
			t.Errorf("%s: %s must be refused", b.r.Op, b.line)
		}
	}
}

// TestParseAnswerBoundsTheAccessRules: the rules come from a process with
// the tenant's rights, so their counts and words are bounded here; the
// broker checks what they mean before any reaches the config.
func TestParseAnswerBoundsTheAccessRules(t *testing.T) {
	access := Request{Op: OpAccess, Path: "public_html"}
	rule := `{"file":"wp-content/plugins/akismet/.htaccess","path":"/wp-content/plugins/akismet/","hosts":{"kind":"none"},"allow":["form.js"]}`
	refusal := `{"file":"x/.htaccess","line":2,"directive":"Frobnicate on","cause":"unknown","reason":"a directive this panel does not know"}`
	rules := func(n int) string { return strings.TrimSuffix(strings.Repeat(rule+",", n), ",") }
	good := []string{
		`{"access":{"rules":[]}}`,
		`{"access":{"rules":[` + rule + `],"refused":[` + refusal + `]}}`,
		`{"access":{"rules":[` + rules(htaccess.MaxLiveRules) + `]}}`,
		`{"error":"is_link"}`,
	}
	for _, line := range good {
		if _, err := ParseAnswer(access, []byte(line)); err != nil {
			t.Errorf("%s must be accepted", line)
		}
	}
	long := strings.Repeat("x", 2000)
	bad := []string{
		`{}`,
		`{"access":{"rules":[` + rules(htaccess.MaxLiveRules+1) + `]}}`,
		`{"access":{"rules":[],"refused":[` + strings.TrimSuffix(strings.Repeat(refusal+",", htaccess.MaxLiveRefused+1), ",") + `]}}`,
		`{"access":{"rules":[{"path":"/a/","hosts":{"kind":"none"},"allow":["` + long + `"]}]}}`,
		`{"access":{"rules":[],"refused":[{"file":"x/.htaccess","reason":"line\u0007bell"}]}}`,
		`{"access":{"rules":[],"refused":[{"file":"x/.htaccess","line":-1,"reason":"x"}]}}`,
		`{"access":{"rules":[],"refused":[{"file":"x/.htaccess","reason":"` + long + `"}]}}`,
		`{"access":{"rules":[]},"file":{"name":"public_html","type":"folder","size":0,"mode":"0755","modified":"2026-11-24T10:00:00Z"}}`,
		`{"access":{"rules":[]},"extra":1}`,
		`{"error":"failed","access":{"rules":[]}}`,
	}
	for _, line := range bad {
		if _, err := ParseAnswer(access, []byte(line)); err == nil {
			t.Errorf("%s must be refused", line)
		}
	}
	// No other operation answers with rules.
	if _, err := ParseAnswer(Request{Op: OpList}, []byte(`{"access":{"rules":[]}}`)); err == nil {
		t.Error("a list answered with access rules")
	}
}

func TestTextRefusesBinary(t *testing.T) {
	if !Text([]byte("<?php echo 'héllo';\n")) || Text([]byte("a\x00b")) || Text([]byte{0xff, 0xfe}) {
		t.Fatal("text check")
	}
}

func TestArchiveKindNamesTheFormatsExtractReads(t *testing.T) {
	for name, want := range map[string]string{
		"site.zip": "zip", "SITE.ZIP": "zip", "backup.tar": "tar", "backup.tar.gz": "tar.gz", "Backup.TGZ": "tar.gz",
		"a.b.tar.gz": "tar.gz", "notes.txt": "", "dump.gz": "", "site.rar": "", "zip": "", ".zip": "zip", "tar.gz": "",
		"site.zip.txt": "", "site.7z": "",
	} {
		if got := ArchiveKind(name); got != want {
			t.Errorf("ArchiveKind(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestValidateTakesExtractsFields(t *testing.T) {
	for _, r := range []Request{
		{Op: OpExtract, Path: "public_html/shop.zip", To: "public_html/shop"},
		{Op: OpExtract, Path: "public_html/shop.zip", To: "public_html"},
		{Op: OpExtract, Path: "shop.tar.gz", To: ""},
		{Op: OpExtract, Path: "a/shop.tgz", To: "b/c", Overwrite: true},
		{Op: OpExtract, Path: "a/site.tar", To: "a/site"},
	} {
		if err := Validate(r); err != nil {
			t.Errorf("%+v must be accepted", r)
		}
	}
	for _, r := range []Request{
		{Op: OpExtract},
		{Op: OpExtract, Path: "notes.txt", To: "notes"},
		{Op: OpExtract, Path: "shop.zip", To: "shop.zip"},
		{Op: OpExtract, Path: "shop.zip", To: "shop.zip/inside"},
		{Op: OpExtract, Path: "shop.zip", To: "../shop"},
		{Op: OpExtract, Path: "shop.zip", To: "/tmp/shop"},
		{Op: OpExtract, Path: "shop.zip", To: "a//b"},
		{Op: OpExtract, Path: "../shop.zip", To: "shop"},
		{Op: OpExtract, Path: "shop.zip", To: "shop", Size: 1},
		{Op: OpExtract, Path: "shop.zip", To: "shop", Mode: "0644"},
		{Op: OpExtract, Path: "shop.zip", To: "shop", ExpectedVersion: "0123456789abcdef"},
		{Op: OpList, Overwrite: true},
	} {
		if err := Validate(r); err == nil {
			t.Errorf("%+v must be refused", r)
		}
	}
}

// TestParseAnswerChecksTheExtractCounts: the counts come from a process
// with the tenant's rights, so each is bounded and an extract answers with
// its counts only.
func TestParseAnswerChecksTheExtractCounts(t *testing.T) {
	extract := Request{Op: OpExtract, Path: "shop.zip", To: "shop"}
	replace := Request{Op: OpExtract, Path: "shop.zip", To: "shop", Overwrite: true}
	read := Request{Op: OpRead, Path: "a.txt"}
	const counts = `"files":214,"folders":31,"replaced":0,"bytes":1048576,"links":2,"special":0,"unusable":1,"not_placed":0`
	good := []struct {
		r    Request
		line string
	}{
		{extract, `{"extract":{"new_folder":true,` + counts + `}}`},
		{replace, `{"extract":{"new_folder":false,"files":3,"folders":0,"replaced":3,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":2}}`},
		{extract, `{"error":"unsafe_entry"}`},
		{extract, `{"error":"not_archive"}`},
		{extract, `{"error":"too_many"}`},
		{extract, `{"error":"locked"}`},
		{replace, `{"extract":{"new_folder":false,"files":3,"folders":0,"replaced":1,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":1,"denied":4}}`},
	}
	for _, g := range good {
		if _, err := ParseAnswer(g.r, []byte(g.line)); err != nil {
			t.Errorf("%s: %s must be accepted", g.r.Op, g.line)
		}
	}
	bad := []struct {
		r    Request
		line string
	}{
		{extract, `{}`},
		{extract, `{"file":{"name":"shop","type":"folder","size":0,"mode":"0755","modified":"2026-11-24T10:00:00Z"}}`},
		{extract, `{"extract":{"new_folder":true,` + counts + `},"file":{"name":"shop","type":"folder","size":0,"mode":"0755","modified":"2026-11-24T10:00:00Z"}}`},
		{extract, `{"extract":{"new_folder":true,` + counts + `},"skipped":1}`},
		{extract, `{"extract":{"new_folder":false,"files":1,"folders":0,"replaced":1,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{replace, `{"extract":{"new_folder":false,"files":1,"folders":0,"replaced":2,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":-1,"folders":0,"replaced":0,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":-5,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":4294967297,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":100001,"folders":0,"replaced":0,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":0,"links":100001,"special":0,"unusable":0,"not_placed":0}}`},
		{extract, `{"extract":{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0,"denied":-1}}`},
		{extract, `{"extract":{"new_folder":true,"files":50000,"folders":0,"replaced":0,"bytes":0,"links":0,"special":0,"unusable":0,"not_placed":0,"denied":50001}}`},
		{extract, `{"extract":{"new_folder":true,` + counts + `,"extra":1}}`},
		{extract, `{"error":"not_archive","extract":{"new_folder":true,` + counts + `}}`},
		{read, `{"extract":{"new_folder":true,` + counts + `}}`},
		{read, `{"file":{"name":"a.txt","type":"file","size":1,"mode":"0644","modified":"2026-11-24T10:00:00Z","version":"0123456789abcdef"},"extract":{"new_folder":true,` + counts + `}}`},
	}
	for _, b := range bad {
		if _, err := ParseAnswer(b.r, []byte(b.line)); err == nil {
			t.Errorf("%s: %s must be refused", b.r.Op, b.line)
		}
	}
}
