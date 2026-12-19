package sitefiles

import (
	"bufio"
	"errors"
	"strconv"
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

// TestValidateRefusesChangesInTheLockedFolder: the helper itself refuses
// every change to the home's LockedFolder, the folder and anything in it,
// with errLocked (answered as locked), not only the panel. Reads stay
// allowed, and public_html/.lsns is an ordinary name.
func TestValidateRefusesChangesInTheLockedFolder(t *testing.T) {
	var locked []Request
	for _, p := range []string{LockedFolder, LockedFolder + "/tmp", LockedFolder + "/tmp/sess_1"} {
		locked = append(locked,
			Request{Op: OpWrite, Path: p, Size: 1},
			Request{Op: OpUpload, Path: p, Size: 1},
			Request{Op: OpMkdir, Path: p},
			Request{Op: OpDelete, Path: p},
			Request{Op: OpMode, Path: p, Mode: "0755"},
			Request{Op: OpRename, Path: p, To: "public_html/moved"},
			Request{Op: OpRename, Path: "public_html/x", To: p},
		)
	}
	for _, r := range locked {
		if err := Validate(r); !errors.Is(err, errLocked) {
			t.Errorf("%+v: %v, want errLocked", r, err)
		}
		line, _ := EncodeLine(r)
		if _, err := ParseRequest(line[:len(line)-1]); !errors.Is(err, errLocked) {
			t.Errorf("%s: %v, want errLocked", line, err)
		}
	}
	for _, r := range []Request{
		{Op: OpList, Path: LockedFolder},
		{Op: OpRead, Path: LockedFolder + "/tmp/a.txt"},
		{Op: OpDownload, Path: LockedFolder + "/tmp/a.txt"},
		{Op: OpAccess, Path: LockedFolder},
		{Op: OpWrite, Path: "public_html/.lsns", Size: 1},
		{Op: OpUpload, Path: "public_html/.lsns/a", Size: 1},
		{Op: OpMkdir, Path: "public_html/.lsns"},
		{Op: OpDelete, Path: "public_html/.lsns"},
		{Op: OpMode, Path: "public_html/.lsns", Mode: "0755"},
		{Op: OpRename, Path: "public_html/.lsns", To: "public_html/old"},
		{Op: OpRename, Path: "public_html/old", To: "public_html/.lsns"},
		{Op: OpMkdir, Path: ".lsns-old"},
	} {
		if err := Validate(r); err != nil {
			t.Errorf("%+v must be accepted: %v", r, err)
		}
	}
	// A request that is invalid anyway stays invalid, not locked.
	if err := Validate(Request{Op: OpMode, Path: LockedFolder, Mode: "4755"}); err == nil || errors.Is(err, errLocked) {
		t.Errorf("a bad mode on the locked folder: %v, want invalid", err)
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

func TestValidateTakesCompressFields(t *testing.T) {
	many := make([]string, MaxCompressNames)
	for i := range many {
		many[i] = "n" + strconv.Itoa(10000+i)
	}
	for _, r := range []Request{
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip"},
		{Op: OpCompress, Path: "public_html", To: "public_html.zip"},
		{Op: OpCompress, Path: "public_html", To: "Site.ZIP"},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog", Names: []string{}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"a.txt", "wp-content"}},
		{Op: OpCompress, Path: "", To: "site.zip", Names: []string{"public_html", ".lsns"}},
		{Op: OpCompress, Path: "a", To: "a/many.zip", Names: many},
	} {
		if r.To == "public_html/blog" {
			r.To = "public_html/blog-2.zip"
		}
		if err := Validate(r); err != nil {
			t.Errorf("%+v must be accepted", r)
		}
	}
	long := strings.Repeat("n", MaxNameBytes)
	var heavy []string
	for i := 0; len(heavy)*MaxNameBytes <= MaxCompressNameBytes; i++ {
		heavy = append(heavy, long[:MaxNameBytes-4]+strconv.Itoa(1000+i))
	}
	for _, r := range []Request{
		{Op: OpCompress},
		{Op: OpCompress, Path: "public_html/blog"},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.tar.gz"},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.txt"},
		{Op: OpCompress, Path: "public_html/blog", To: "blog.zip"},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog/blog.zip"},
		{Op: OpCompress, Path: "public_html/blog", To: "../blog.zip"},
		{Op: OpCompress, Path: "", To: "home.zip"},
		{Op: OpCompress, Path: "", To: "home.zip", Names: []string{}},
		{Op: OpCompress, Path: "public_html", To: "pick.zip", Names: []string{"a.txt"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/a/pick.zip", Names: []string{"a.txt"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"a/b.txt"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{""}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{".."}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"."}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"a\x00b"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"a\nb"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"a.txt", "a.txt"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{"pick.zip"}},
		{Op: OpCompress, Path: "public_html", To: "public_html/pick.zip", Names: []string{long + "x"}},
		{Op: OpCompress, Path: "a", To: "a/many.zip", Names: append(many, "one-more")},
		{Op: OpCompress, Path: "a", To: "a/heavy.zip", Names: heavy},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip", Overwrite: true},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip", Size: 1},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip", Mode: "0644"},
		{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip", ExpectedVersion: "0123456789abcdef"},
		// Names belong to compress only.
		{Op: OpList, Names: []string{}},
		{Op: OpDelete, Path: "a", Names: []string{"b"}},
		{Op: OpExtract, Path: "a.zip", To: "a", Names: []string{"b"}},
	} {
		if err := Validate(r); err == nil {
			t.Errorf("%+v must be refused", r)
		}
	}
}

// TestTheLargestCompressRequestFitsItsLine: the helper reads one request
// line of at most MaxRequestLine bytes, and a compress's names make the
// longest request there is. The longest JSON takes for every name and path
// the bounds allow is within the line.
func TestTheLargestCompressRequestFitsItsLine(t *testing.T) {
	// A quote and a backslash each take two bytes in JSON, and nothing a
	// name may hold takes more (a control character is refused).
	quotes := func(n int) string { return strings.Repeat(`"`, n) }
	folder := strings.Repeat(quotes(MaxNameBytes)+"/", 3) + quotes(MaxPathBytes-len(`/""".zip`)-3*(MaxNameBytes+1))
	r := Request{Op: OpCompress, Path: folder, To: folder + `/""".zip`}
	per, longer := MaxCompressNameBytes/MaxCompressNames, MaxCompressNameBytes%MaxCompressNames
	total := 0
	for i := range MaxCompressNames {
		name := []byte(quotes(per))
		if i < longer {
			name = append(name, '"')
		}
		for bit := range 10 {
			if i>>bit&1 == 1 {
				name[bit] = '\\'
			}
		}
		r.Names = append(r.Names, string(name))
		total += len(name)
	}
	if len(r.To) != MaxPathBytes || total != MaxCompressNameBytes {
		t.Fatalf("the request is not the largest: to %d bytes, names %d bytes", len(r.To), total)
	}
	if err := Validate(r); err != nil {
		t.Fatalf("the largest request is refused: path %d bytes, to %d bytes: %v", len(r.Path), len(r.To), err)
	}
	line, err := EncodeLine(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(line) > MaxRequestLine {
		t.Fatalf("the largest compress request is %d bytes, over the line's %d", len(line), MaxRequestLine)
	}
	if got, err := ParseRequest(line[:len(line)-1]); err != nil || len(got.Names) != MaxCompressNames {
		t.Fatalf("the largest compress request does not read back: %v", err)
	}
}

// TestParseAnswerChecksTheCompressCounts: the counts come from a process
// with the tenant's rights, so each is bounded and a compress answers with
// its counts only.
func TestParseAnswerChecksTheCompressCounts(t *testing.T) {
	folder := Request{Op: OpCompress, Path: "public_html/blog", To: "public_html/blog.zip"}
	home := Request{Op: OpCompress, Path: "", To: "site.zip", Names: []string{"public_html", ".lsns"}}
	read := Request{Op: OpRead, Path: "a.txt"}
	const counts = `"files":214,"folders":31,"bytes":13000000,"size":12400000,"links":2,"special":1,"locked":0,"unusable":3`
	good := []struct {
		r    Request
		line string
	}{
		{folder, `{"compress":{` + counts + `}}`},
		{folder, `{"compress":{"files":0,"folders":0,"bytes":0,"size":22,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{home, `{"compress":{"files":3,"folders":1,"bytes":30,"size":500,"links":0,"special":0,"locked":1,"unusable":0}}`},
		{folder, `{"error":"exists"}`},
		{folder, `{"error":"too_many"}`},
		{folder, `{"error":"locked"}`},
		{folder, `{"error":"no_space"}`},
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
		{folder, `{}`},
		{folder, `{"file":{"name":"blog.zip","type":"file","size":22,"mode":"0600","modified":"2026-11-24T10:00:00Z","version":"0123456789abcdef"}}`},
		{folder, `{"compress":{` + counts + `},"skipped":1}`},
		{folder, `{"compress":{` + counts + `,"extra":1}}`},
		{folder, `{"error":"exists","compress":{` + counts + `}}`},
		{folder, `{"extract":{"new_folder":true,"files":1,"folders":0,"replaced":0,"bytes":1,"links":0,"special":0,"unusable":0,"not_placed":0}}`},
		{folder, `{"compress":{"files":-1,"folders":0,"bytes":0,"size":22,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":1,"folders":0,"bytes":-1,"size":22,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":1,"folders":0,"bytes":4294967297,"size":22,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":100001,"folders":0,"bytes":0,"size":22,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":50000,"folders":0,"bytes":0,"size":22,"links":50001,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":0,"folders":0,"bytes":0,"size":21,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{folder, `{"compress":{"files":1,"folders":0,"bytes":10,"size":1000000,"links":0,"special":0,"locked":0,"unusable":0}}`},
		// Only the home's own working folder is locked, and only when it is ticked there.
		{folder, `{"compress":{"files":0,"folders":0,"bytes":0,"size":22,"links":0,"special":0,"locked":1,"unusable":0}}`},
		{home, `{"compress":{"files":0,"folders":0,"bytes":0,"size":22,"links":0,"special":0,"locked":2,"unusable":0}}`},
		{read, `{"compress":{` + counts + `}}`},
	}
	for _, b := range bad {
		if _, err := ParseAnswer(b.r, []byte(b.line)); err == nil {
			t.Errorf("%s: %s must be refused", b.r.Op, b.line)
		}
	}
}

func TestValidateTakesCopyFields(t *testing.T) {
	many := make([]string, MaxCompressNames)
	for i := range many {
		many[i] = "n" + strconv.Itoa(10000+i)
	}
	for _, r := range []Request{
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html/blog", To: "", Names: []string{"index.php", "css"}},
		{Op: OpCopy, Path: "", To: "public_html", Names: []string{"notes.txt"}},
		// A sibling whose name starts with the ticked folder's is not inside it.
		{Op: OpCopy, Path: "public_html", To: "public_html/blog-old", Names: []string{"blog"}},
		{Op: OpCopy, Path: "a", To: "b", Names: many},
		// Only the home's own .lsns is locked.
		{Op: OpCopy, Path: "public_html/old", To: "public_html", Names: []string{".lsns"}},
		{Op: OpCopy, Path: "public_html", To: "backup/.lsns", Names: []string{"blog"}},
	} {
		if err := Validate(r); err != nil {
			t.Errorf("%+v must be accepted", r)
		}
	}
	long := strings.Repeat("n", MaxNameBytes)
	var heavy []string
	for i := 0; len(heavy)*MaxNameBytes <= MaxCompressNameBytes; i++ {
		heavy = append(heavy, long[:MaxNameBytes-4]+strconv.Itoa(1000+i))
	}
	for _, r := range []Request{
		{Op: OpCopy},
		{Op: OpCopy, Path: "public_html", To: "backup"},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{}},
		// The same folder, into itself, and into a folder inside it.
		{Op: OpCopy, Path: "public_html", To: "public_html", Names: []string{"blog"}},
		{Op: OpCopy, Path: "", To: "", Names: []string{"a"}},
		{Op: OpCopy, Path: "public_html", To: "public_html/blog", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html", To: "public_html/blog/css", Names: []string{"index.php", "blog"}},
		{Op: OpCopy, Path: "", To: "public_html/blog", Names: []string{"public_html"}},
		{Op: OpCopy, Path: "public_html", To: "../backup", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html", To: "/backup", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"a/b"}},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{".."}},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"a\nb"}},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"a", "a"}},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{long + "x"}},
		{Op: OpCopy, Path: "a", To: "b", Names: append(many, "one-more")},
		{Op: OpCopy, Path: "a", To: "b", Names: heavy},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}, Overwrite: true},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}, Size: 1},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}, Mode: "0644"},
		{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog"}, ExpectedVersion: "0123456789abcdef"},
		{Op: OpRename, Path: "a", To: "b", Names: []string{"c"}},
		// Nothing is copied out of the home's locked folder or into it.
		{Op: OpCopy, Path: "", To: "backup", Names: []string{".lsns"}},
		{Op: OpCopy, Path: "", To: "backup", Names: []string{"notes.txt", ".lsns"}},
		{Op: OpCopy, Path: ".lsns", To: "backup", Names: []string{"tmp"}},
		{Op: OpCopy, Path: ".lsns/tmp", To: "backup", Names: []string{"sess"}},
		{Op: OpCopy, Path: "public_html", To: ".lsns", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html", To: ".lsns/tmp", Names: []string{"blog"}},
		{Op: OpCopy, Path: "public_html/old", To: "", Names: []string{".lsns"}},
		{Op: OpCopy, Path: "public_html/old", To: "", Names: []string{"a", ".lsns"}},
	} {
		if err := Validate(r); err == nil {
			t.Errorf("%+v must be refused", r)
		}
	}
}

// TestTheLargestCopyRequestFitsItsLine: a copy carries two full paths and
// the most names, each byte as long as JSON makes it.
func TestTheLargestCopyRequestFitsItsLine(t *testing.T) {
	quotes := func(n int) string { return strings.Repeat(`"`, n) }
	folder := func(last string) string {
		return strings.Repeat(quotes(MaxNameBytes)+"/", 3) + quotes(MaxPathBytes-3*(MaxNameBytes+1)-2) + "/" + last
	}
	r := Request{Op: OpCopy, Path: folder("a"), To: folder("b")}
	per := MaxCompressNameBytes / MaxCompressNames
	for i := range MaxCompressNames {
		name := []byte(quotes(per))
		for bit := range 10 {
			if i>>bit&1 == 1 {
				name[bit] = '\\'
			}
		}
		r.Names = append(r.Names, string(name))
	}
	if len(r.Path) != MaxPathBytes || len(r.To) != MaxPathBytes {
		t.Fatalf("the request is not the largest: path %d, to %d bytes", len(r.Path), len(r.To))
	}
	if err := Validate(r); err != nil {
		t.Fatalf("the largest copy is refused: %v", err)
	}
	line, err := EncodeLine(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(line) > MaxRequestLine {
		t.Fatalf("the largest copy request is %d bytes, over the line's %d", len(line), MaxRequestLine)
	}
	if got, err := ParseRequest(line[:len(line)-1]); err != nil || len(got.Names) != MaxCompressNames {
		t.Fatalf("the largest copy request does not read back: %v", err)
	}
}

// TestParseAnswerChecksTheCopyCounts: a copy answers with its counts only,
// each bounded, at least one for each ticked name.
func TestParseAnswerChecksTheCopyCounts(t *testing.T) {
	two := Request{Op: OpCopy, Path: "public_html", To: "backup", Names: []string{"blog", "notes.txt"}}
	read := Request{Op: OpRead, Path: "a.txt"}
	const counts = `"files":214,"folders":31,"bytes":13000000,"links":2,"special":1,"unusable":3`
	for _, line := range []string{
		`{"copy":{` + counts + `}}`,
		`{"copy":{"files":0,"folders":0,"bytes":0,"links":2,"special":0,"unusable":0}}`,
		`{"error":"exists"}`,
		`{"error":"time_limit"}`,
		`{"error":"quota"}`,
	} {
		if _, err := ParseAnswer(two, []byte(line)); err != nil {
			t.Errorf("%s must be accepted", line)
		}
	}
	bad := []struct {
		r    Request
		line string
	}{
		{two, `{}`},
		{two, `{"copy":{` + counts + `},"skipped":1}`},
		{two, `{"copy":{` + counts + `,"size":1}}`},
		{two, `{"error":"exists","copy":{` + counts + `}}`},
		{two, `{"compress":{"files":1,"folders":0,"bytes":1,"size":30,"links":0,"special":0,"locked":0,"unusable":0}}`},
		{two, `{"copy":{"files":1,"folders":0,"bytes":0,"links":0,"special":0,"unusable":0}}`},
		{two, `{"copy":{"files":-1,"folders":3,"bytes":0,"links":0,"special":0,"unusable":0}}`},
		{two, `{"copy":{"files":0,"folders":2,"bytes":5,"links":0,"special":0,"unusable":0}}`},
		{two, `{"copy":{"files":2,"folders":0,"bytes":4294967297,"links":0,"special":0,"unusable":0}}`},
		{two, `{"copy":{"files":100001,"folders":0,"bytes":0,"links":0,"special":0,"unusable":0}}`},
		{two, `{"copy":{"files":50000,"folders":0,"bytes":0,"links":50001,"special":0,"unusable":0}}`},
		{read, `{"copy":{` + counts + `}}`},
	}
	for _, b := range bad {
		if _, err := ParseAnswer(b.r, []byte(b.line)); err == nil {
			t.Errorf("%s: %s must be refused", b.r.Op, b.line)
		}
	}
}
