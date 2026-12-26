package mailcopy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"golang.org/x/sys/unix"
)

func readAll(list string) (all []listing, err error) {
	err = readList(strings.NewReader(list), int64(len(list)), func(l listing) error { all = append(all, l); return nil })
	return all, err
}

func TestTheListingIsReadAsRsyncPrintsIt(t *testing.T) {
	// Lines of rsync 3.2.8, with a link, a pipe, a socket and a device.
	list := `drwxr-xr-x          4,096 2026/12/26 02:27:19 .
-rw-r--r--              3 2026/12/26 02:27:19 cur/3.nl\#012x
-rw-r--r--      1,234,567 1960/01/01 00:00:00 cur/4.b\#134#012c
-rw-r--r--              0 2446/05/10 22:38:55 cur/5 two  spaces` + " " + `
-rw-r--r--              1 12026/05/10 22:38:55 cur/6
-rw-r--r--              1 -100/05/10 22:38:55 cur/7
lrwxrwxrwx             11 2026/12/26 02:27:19 cur/link
prw-r--r--              0 2026/12/26 02:27:19 cur/pipe
srwxr-xr-x              0 2026/12/26 02:27:19 cur/socket
crw-rw-rw-          1,  3 2026/12/26 02:27:19 cur/null
`
	all, err := readAll(list)
	if err != nil || len(all) != 6 {
		t.Fatalf("%+v, %v", all, err)
	}
	for i, want := range []listing{
		{kind: 'd', size: 4096, path: ".", time: 1798252039},
		{kind: '-', size: 3, path: "cur/3.nl\nx", time: 1798252039},
		{kind: '-', size: 1234567, path: `cur/4.b\#012c`, time: -315619200},
		{kind: '-', size: 0, path: "cur/5 two  spaces ", time: 15032385535},
	} {
		if want.offset = all[i].offset; all[i] != want {
			t.Errorf("line %d = %+v, want %+v", i, all[i], want)
		}
	}
	for name, list := range map[string]string{
		"nothing":                "",
		"cut in a line":          list[:len(list)-1],
		"cut in a line's name":   strings.TrimSuffix(list, "l\n"),
		"rsync's own words":      "receiving file list ... done\n" + list,
		"a time that is none":    "-rw-r--r-- 3 2026-12-26 02:27:19 cur/3\n",
		"a size that is none":    "-rw-r--r-- x 2026/12/26 02:27:19 cur/3\n",
		"a size below zero":      "-rw-r--r-- -3 2026/12/26 02:27:19 cur/3\n",
		"an escape that is none": `-rw-r--r-- 3 2026/12/26 02:27:19 cur/3\#777` + "\n",
		"no name":                "-rw-r--r-- 3 2026/12/26 02:27:19 \n",
		"a NUL":                  `-rw-r--r-- 3 2026/12/26 02:27:19 cur/3\#000` + "\n",
		"a line of 48 KiB":       "-rw-r--r-- 3 2026/12/26 02:27:19 cur/" + strings.Repeat("a", maxListedLine) + "\n",
	} {
		var stop *Stop
		if _, err := readAll(list); !errors.As(err, &stop) || stop.Reason != ListUnreadable {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The broker knows how long it was.
	whole := strings.SplitAfter(list, "\n")
	short := strings.Join(whole[:3], "")
	if err := readList(strings.NewReader(short), int64(len(list)), func(listing) error { return nil }); err == nil {
		t.Error("a listing without its last lines was taken")
	}
	var stop *Stop
	if err := readList(strings.NewReader(short), MaxListBytes+1, nil); !errors.As(err, &stop) || stop.Reason != ListTooLong {
		t.Errorf("too long: %v", err)
	}
}

func TestWhatAPathIs(t *testing.T) {
	for _, c := range []struct {
		path   string
		what   where
		folder string
	}{
		{"cur/1.a:2,S", isMessage, ""},
		{"new/1.a", isMessage, ""},
		{".Sent/cur/1.a", isMessage, ".Sent"},
		{".A.B.C/new/1.a", isMessage, ".A.B.C"},
		{"new/a\nb", isMessage, ""},
		{"tmp/1.a", isOther, ""},
		{".Sent/tmp/1.a", isOther, ""},
		{"cur/.nfs0001", isOther, ""},
		{"cur", isOther, ""},
		{"dovecot.index.log", isOther, ""},
		{"dovecot-keywords", isKeywords, ""},
		{".Sent/dovecot-keywords", isKeywords, ".Sent"},
		{"mail/cur/1.a", isOdd, "mail"},
		{"../cur/1.a", isOdd, ".."},
		{"./cur/1.a", isOdd, "."},
		{".A/.B/cur/1.a", isOdd, ".A/.B"},
		{"cur/cur/1.a", isOdd, "cur"},
	} {
		if what, folder, _ := parsePath(c.path); what != c.what || folder != c.folder {
			t.Errorf("%q = %v in %q, want %v in %q", c.path, what, folder, c.what, c.folder)
		}
	}
}

func TestNamesOfFolders(t *testing.T) {
	for coded, name := range map[string]string{
		"Caf&AOk-": "Café", "a&-b": "a&b", "&ZeVnLIqe-": "日本語", "&2D3eAA-": "😀", "~peter": "~peter", "": "",
		"&U,BTFw-": "台北", // RFC 3501's own
	} {
		if got, ok := decodeUTF7(coded); !ok || got != name {
			t.Errorf("decode %q = %q, %v", coded, got, ok)
		}
		if got := encodeUTF7(name); got != coded {
			t.Errorf("encode %q = %q, want %q", name, got, coded)
		}
	}
	for _, coded := range []string{"&", "a&AOk", "&AOk=-", "&A-", "&2D0-", "&3gA-", "Café", "&AO+/-"} {
		if got, ok := decodeUTF7(coded); ok {
			t.Errorf("decode %q = %q", coded, got)
		}
	}
}

func TestEachOldFolderHasItsPlaceHere(t *testing.T) {
	standard := []mailbox{{"INBOX", nil}, {"Sent Items", []string{`\sent`}}, {"Drafts", []string{`\drafts`}}, {"Deleted Items", []string{`\trash`}}, {"Junk Mail", []string{`\junk`}}}
	at := func(name string) target { return target{name: name} }
	junk := target{name: "Junk Mail", junk: true}
	moved := func(reason string) target { return target{name: MovedMail, reason: reason} }
	deep := ".1.2.3.4.5.6.7.8.9.10"
	long := strings.Repeat("a", MaxNameBytes)
	for _, c := range []struct {
		name string
		here []mailbox
		want map[string]target
	}{
		{"the usual ones", standard, map[string]target{
			"": at("INBOX"), ".Sent": at("Sent Items"), ".Drafts": at("Drafts"), ".Trash": at("Deleted Items"), ".Junk": junk, ".spam": junk,
			".Sent.2019": at("Sent Items/2019"), ".spam.old": at("Junk Mail/old"), ".Sent Items": at("Sent Items"), ".Archive": at("Archive"),
			".Caf&AOk-.2024": at("Café/2024"), ".INBOX": at("INBOX"), ".Work.sent": at("Work/sent"),
		}},
		{"other names here", []mailbox{{"INBOX", nil}, {"Gesendet", []string{`\sent`}}, {"Müll", []string{`\junk`}}}, map[string]target{
			".Sent": at("Gesendet"), ".Junk": {name: "Müll", junk: true}, ".Trash": at("Deleted Items"), ".Junk Mail": at("Junk Mail"),
		}},
		{"names that differ in case only", standard, map[string]target{
			".WORK": at("WORK"), ".Work": at("WORK (2)"), ".work": at("WORK (3)"),
		}},
		{"the same in a later run", append(slices.Clone(standard), mailbox{"WORK", nil}, mailbox{"WORK (2)", nil}, mailbox{"WORK (3)", nil}), map[string]target{
			".WORK": at("WORK"), ".Work": at("WORK (2)"), ".work": at("WORK (3)"),
		}},
		{"a parent in another case", standard, map[string]target{".Work.a": at("Work/a"), ".work.b": at("Work/b"), ".work.A": at("Work/a (2)")}},
		{"a folder of the owner", append(slices.Clone(standard), mailbox{"PROJECTS", nil}), map[string]target{".Projects": at("PROJECTS"), ".projects.x": at("PROJECTS/x")}},
		{"too deep, too long, broken", standard, map[string]target{
			deep: at("1/2/3/4/5/6/7/8/9/10"), deep + ".11": moved(TooDeep), "." + long: at(long), "." + long + "a": moved(NameUnusable),
			".a..b": moved(NameUnusable), ". ": moved(NameUnusable), ".a&AC8-b": moved(NameUnusable), ".a\nb": moved(NameUnusable), ".\xff": moved(NameUnusable),
			".a&AAo-b": moved(NameUnusable), ". x ": at("x"), ".Café": at("Café"), ".&bad": at("&bad"),
		}},
	} {
		got, _ := planFolders(slices.Collect(maps.Keys(c.want)), c.here)
		if !maps.Equal(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}

	// 251 folders: what fits, and one place for the rest.
	var many []string
	for n := range 251 {
		many = append(many, fmt.Sprintf(".f%03d", n))
	}
	got, plan := planFolders(many, standard)
	rest := 0
	for _, target := range got {
		if target == moved(TooMany) {
			rest++
		}
	}
	if own := 251 - rest; own+len(standard)+1 != MaxFolders || len(plan.here)+len(plan.planned)+1 != MaxFolders {
		t.Errorf("%d folders of their own, %d in %s, %d planned", own, rest, MovedMail, len(plan.planned))
	}
	// Levels between count too.
	many = nil
	for n := range 200 {
		many = append(many, fmt.Sprintf(".f%03d.x", n))
	}
	if _, plan := planFolders(many, standard); len(plan.here)+len(plan.planned)+1 > MaxFolders {
		t.Errorf("%d folders", len(plan.here)+len(plan.planned)+1)
	}
}

func TestFlagsAndKeywords(t *testing.T) {
	words := parseKeywords([]byte("0 $Label1\n1 $Junk\n2 NonJunk\n3 bad word\n4 " + strings.Repeat("k", 129) + "\n5 " + strings.Repeat("k", 128) +
		"\n6 (a)\n7 caf\xc3\xa9\n8 \\Seen\n9 $label1\n10 $NotJunk\n11 junk\n26 past\n-1 less\nx y\n12\n13 last\r\n"))
	for file, want := range map[string][]string{
		"1.a":                     nil,
		"1.a:2,":                  nil,
		"1.a:1,S":                 nil,
		"1.a:2,DFPRST":            {`\Draft`, `\Flagged`, "$Forwarded", `\Answered`, `\Seen`, `\Deleted`},
		"1.a:2,SS":                {`\Seen`},
		"1.a:2,Sabcdeghijklmnopz": {`\Seen`, "$Label1", "last"},
		"1.a:2,f":                 {strings.Repeat("k", 128)},
		"1.a:2,X!\r\n{9}":         nil,
	} {
		if got := flags(file, words); !slices.Equal(got, want) {
			t.Errorf("flags of %q = %q, want %q", file, got, want)
		}
	}
	if got := flags("1.a:2,Sa", nil); !slices.Equal(got, []string{`\Seen`}) {
		t.Errorf("without dovecot-keywords: %q", got)
	}
}

func TestTheDateOfAMessage(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		modified int64
		file     string
		want     int64
	}{
		{1_700_000_000, "1600000000.a", 1_700_000_000},
		{0, "1600000000.a", 1_600_000_000},
		{-5, "1600000000.a", 1_600_000_000},
		{1_800_000_001, "1600000000.a", 1_600_000_000},
		{0, "1900000000.a", 0},
		{0, "name.a", 0},
		{0, "99999999999999999999.a", 0},
	} {
		got, ok := received(c.modified, c.file, now)
		if ok != (c.want != 0) || ok && got.Unix() != c.want {
			t.Errorf("%d, %q: %v, %v", c.modified, c.file, got, ok)
		}
	}
}

func TestLineEnds(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "a": "a", "\n": "\r\n", "a\nb\n": "a\r\nb\r\n", "a\r\nb": "a\r\nb", "\n\n": "\r\n\r\n", "\r\r\n\n": "\r\r\n\r\n", "a\rb\r": "a\rb\r",
	} {
		for name, r := range map[string]io.Reader{"whole": strings.NewReader(in), "bytes": iotest.OneByteReader(strings.NewReader(in)), "end with data": iotest.DataErrReader(strings.NewReader(in))} {
			if got, err := io.ReadAll(iotest.OneByteReader(&lineEnds{r: r})); err != nil || string(got) != want {
				t.Errorf("%q, %s = %q, %v", in, name, got, err)
			}
			if got, err := io.ReadAll(&lineEnds{r: r}); err != nil || name == "" && string(got) != want {
				t.Errorf("%q, %s = %q, %v", in, name, got, err)
			}
		}
	}
	if _, err := io.ReadAll(&lineEnds{r: iotest.ErrReader(io.ErrUnexpectedEOF)}); err != io.ErrUnexpectedEOF {
		t.Errorf("a broken file: %v", err)
	}
}

func TestMessagesThatAreNotCopied(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("cur/1.a:2,S", body(1))
	o.put(".Work/cur/2.gzip:2,S", "\x1f\x8b\x08 and more")
	o.put("cur/3.empty:2,S", "")
	o.put("mail/cur/4.odd:2,S", body(4))
	o.put("cur/5.large:2,S", "x")
	if err := os.Truncate(o.path("cur/5.large:2,S"), MaxMessageBytes+1); err != nil {
		t.Fatal(err)
	}
	// As large as the server takes, and larger once its line ends are CR LF.
	o.put("cur/6.grows:2,S", strings.Repeat("\n", maxLiteral/2+1))
	a := b.mustCopy(o)
	want := map[string]int{Compressed: 1, Empty: 1, OddPlace: 1, TooLarge: 2}
	if a.Copied != 1 || !maps.Equal(a.NotCopied, want) {
		t.Errorf("sum = %+v, want %v", a, want)
	}
	s.want("INBOX", 1)
	for _, n := range b.refused {
		if n.Reason == Compressed && n.Folder != "Work" || n.Reason == OddPlace && n.Folder != "mail" {
			t.Errorf("named %+v", n)
		}
	}
	// Named once in each listing, however many rounds it takes.
	b.refused = nil
	b.mustCopy(o)
	if len(b.refused) != 5 {
		t.Errorf("named %+v", b.refused)
	}
}

// What rsync fetched is not what was listed: a hostile old server, or one
// at work.
func TestAStageThatIsNotWhatWasListed(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	for n := 1; n <= 7; n++ {
		o.put(fmt.Sprintf("cur/%d.a:2,S", n), body(n))
	}
	o.put(".Link/cur/8.a:2,S", body(8))
	secret := t.TempDir() + "/secret"
	if err := os.WriteFile(secret, []byte("the server's own file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.fetched = func(files string) {
		cur := files + "/cur/"
		for _, err := range []error{
			os.Remove(cur + "1.a:2,S"),
			os.Remove(cur + "2.a:2,S"), os.Symlink(secret, cur+"2.a:2,S"),
			os.Remove(cur + "3.a:2,S"), unix.Mkfifo(cur+"3.a:2,S", 0o644),
			os.Remove(cur + "4.a:2,S"), os.Mkdir(cur+"4.a:2,S", 0o755),
			os.RemoveAll(files + "/.Link"), os.MkdirAll(files+"/elsewhere/cur", 0o755), os.WriteFile(files+"/elsewhere/cur/8.a:2,S", []byte("x"), 0o644),
			os.Symlink("elsewhere", files+"/.Link"),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		// Between the first look at them and the sending, one is made
		// longer, one shorter and one goes.
		s.mu.Lock()
		defer s.mu.Unlock()
		s.status = func(f *folder) string {
			if f.name != "INBOX" {
				return ""
			}
			s.status = nil
			for _, err := range []error{os.WriteFile(cur+"5.a:2,S", []byte(body(5)+"more\n"), 0o644), os.WriteFile(cur+"6.a:2,S", []byte(body(6)[:9]), 0o644), os.Remove(cur + "7.a:2,S")} {
				if err != nil {
					t.Error(err)
				}
			}
			return ""
		}
	}
	a := b.mustCopy(o)
	if a.Copied != 0 || a.Missing != 4 || a.NotCopied[Unreadable] != 4 || a.Doubtful != 0 {
		t.Errorf("sum = %+v", a)
	}
	// Those that are to come with the next listing are named, for one that
	// is of another source.
	want := []string{item{file: "1.a"}.id(), item{file: "5.a"}.id(), item{file: "6.a"}.id(), item{file: "7.a"}.id()}
	if slices.Sort(a.Missed); !slices.Equal(a.Missed, slices.Sorted(slices.Values(want))) {
		t.Errorf("missed %q", a.Missed)
	}
	if s.count() != 0 {
		t.Errorf("here: %q", s.all())
	}
	// Once it is right, all come.
	b.fetched = nil
	if a := b.mustCopy(o); a.Copied != 8 {
		t.Errorf("then: %+v", a)
	}
	s.want("INBOX", 1, 2, 3, 4, 5, 6, 7)
}

// Odd names go to rsync and back as they are.
func TestOddNames(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	for n, name := range []string{"cur/a\nb:2,S", `cur/a\#012b:2,S`, "cur/\xff\xfe:2,S", "cur/-rf:2,S", "cur/a b  c :2,S", ".A\nB/cur/1:2,S", ".a&b/cur/#x:2,S", ".%*/cur/1:2,S"} {
		o.put(name, body(n+1))
	}
	if a := b.mustCopy(o); a.Copied != 8 {
		t.Errorf("sum = %+v", a)
	}
	s.want("INBOX", 1, 2, 3, 4, 5)
	s.want(MovedMail, 6)
	s.want("a&b", 7)
	s.want("%*", 8)
	if want := []FolderNote{{"A\ufffdB", MovedMail, NameUnusable}}; !slices.Equal(b.notes, want) {
		t.Errorf("notes = %+v", b.notes)
	}
	if a := b.mustCopy(o); a.Copied != 0 {
		t.Errorf("then: %+v", a)
	}
}

func TestManyFoldersLoseNoMail(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	for n := range 251 {
		o.put(fmt.Sprintf(".f%03d/cur/1.a:2,S", n), body(n))
	}
	if a := b.mustCopy(o); a.Copied != 251 || len(s.folders) != MaxFolders {
		t.Errorf("sum = %+v, %d folders", a, len(s.folders))
	}
	if n := len(s.all()[MovedMail]); n != 251-(MaxFolders-6) {
		t.Errorf("%d in %s", n, MovedMail)
	}
	if a := b.mustCopy(o); a.Copied != 0 || len(s.folders) != MaxFolders {
		t.Errorf("then: %+v, %d folders", a, len(s.folders))
	}
}

// A listing by hand, for more messages than a test wants to write.
func (b *broker) chooseFrom(list []byte, after Place) (Chosen, []string) {
	b.Helper()
	b.write(ListFile, list)
	c, err := b.choose(after)
	if err != nil {
		b.Fatal(err)
	}
	return c, strings.Split(strings.TrimSuffix(string(b.read(RoundFile)), "\x00"), "\x00")
}

func TestARoundTakesTheOldestFirst(t *testing.T) {
	b := newBroker(t, Server{})
	var list bytes.Buffer
	list.WriteString(listLine('d', 4096, 0, "."))
	const total = 2*MaxRoundMessages + 10
	for n := range total {
		// Listed newest first; every ten of one time.
		list.WriteString(listLine('-', 10, int64(1_000_000-n/10), fmt.Sprintf("cur/%d.a:2,S", n)))
	}
	seen := map[string]bool{}
	var after Place
	for round, want := range []int{MaxRoundMessages, MaxRoundMessages, 10, 0} {
		c, names := b.chooseFrom(list.Bytes(), after)
		if c.Messages != want || c.Total != total || c.Left != total-len(seen)-want || c.Before != len(seen) {
			t.Fatalf("round %d: %+v", round, c)
		}
		if want == 0 {
			break
		}
		if round == 0 && (names[0] != "cur/10000.a:2,S" || names[len(names)-1] != fmt.Sprintf("cur/%d.a:2,S", total-MaxRoundMessages+9-total%10)) {
			t.Errorf("first round: %s to %s", names[0], names[len(names)-1])
		}
		for _, n := range names {
			if seen[n] {
				t.Fatalf("%s came twice", n)
			}
			seen[n] = true
		}
		after = c.Next
	}
	if len(seen) != total {
		t.Errorf("%d of %d came", len(seen), total)
	}

	// By size: 1 GiB a round, and always at least one message.
	list.Reset()
	for n := range 50 {
		list.WriteString(listLine('-', 40_000_000, int64(n-25), fmt.Sprintf("cur/%d.a:2,S", n)))
	}
	c, names := b.chooseFrom(list.Bytes(), Place{})
	if c.Messages != 26 || c.Bytes > MaxRoundBytes || names[0] != "cur/0.a:2,S" {
		t.Errorf("by size: %+v from %s", c, names[0])
	}
	if c, _ := b.chooseFrom(list.Bytes(), c.Next); c.Messages != 24 || c.Left != 0 {
		t.Errorf("the rest: %+v", c)
	}
}

func TestARoundBringsTheKeywordFilesItNeeds(t *testing.T) {
	b := newBroker(t, Server{})
	list := listLine('-', 10, 1, ".A/cur/1.a:2,Sb") + listLine('-', 30, 1, ".A/dovecot-keywords") +
		listLine('-', 10, 1, ".B/cur/1.a:2,S") + listLine('-', 30, 1, ".B/dovecot-keywords") +
		listLine('-', 10, 1, ".C/cur/1.a:2,a") + listLine('-', maxKeywordBytes+1, 1, ".C/dovecot-keywords") +
		listLine('-', 10, 1, "cur/1.a:2,z") + listLine('-', 30, 1, "dovecot-keywords")
	c, names := b.chooseFrom([]byte(list), Place{})
	want := []string{".A/cur/1.a:2,Sb", ".A/dovecot-keywords", ".B/cur/1.a:2,S", ".C/cur/1.a:2,a", "cur/1.a:2,z", "dovecot-keywords"}
	if slices.Sort(names); c.Messages != 4 || !slices.Equal(names, want) {
		t.Errorf("chosen %+v, %q", c, names)
	}
}

func TestLongNamesAreNamed(t *testing.T) {
	b := newBroker(t, Server{})
	fits, long := "cur/"+strings.Repeat("a", MaxPathBytes-4), "cur/"+strings.Repeat("\n", MaxPathBytes-3)
	c, names := b.chooseFrom([]byte(listLine('-', 1, 1, fits)+listLine('-', 1, 1, long)), Place{})
	if c.Messages != 1 || names[0] != fits || c.Unfit[NameTooLong] != 1 || len(b.refused) != 1 {
		t.Errorf("chosen %+v, named %+v", c, b.refused)
	}
}

// What another source could not deliver stays so while this one does not have it
// either. One that is listed, with whatever flags and in whatever form, is this
// listing's to decide; one that is here has come some other way.
func TestWhatAnotherSourceCouldNotDeliver(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("new/here.a", body(1))
	b.mustCopy(o)
	id := func(path string) string {
		what, folder, file := parsePath(path)
		return listing{path: path}.id(what, folder, file)
	}
	long := func(c string) string { return "cur/" + strings.Repeat(c, MaxPathBytes) }
	list := listLine('-', 9, 1, "cur/fits.a:2,S") + listLine('-', MaxMessageBytes+1, 1, ".Sent/cur/large.a:2,") + listLine('-', 9, 1, "Odd/cur/odd.a") + listLine('-', 9, 1, long("n"))
	b.earlier = []string{id("cur/here.a:2,S"), id("new/fits.a"), id(".Sent/new/large.a"), id("Odd/cur/odd.a"), id(long("n"))}
	if c, _ := b.chooseFrom([]byte(list), Place{}); c.Total != 4 || len(c.Apart) != 0 {
		t.Errorf("chosen %+v", c)
	}
	want := []string{id(".Sent/cur/here.a"), id("cur/large.a"), id("Odd2/cur/odd.a"), id(long("m"))}
	slices.Sort(want)
	b.earlier = append(b.earlier, want...)
	if c, _ := b.chooseFrom([]byte(list), Place{}); c.Total != 4 || !slices.Equal(c.Apart, want) {
		t.Errorf("chosen %+v", c)
	}
}

func TestTheKeptListIsAsLongAsTheBrokerSaid(t *testing.T) {
	one := copiedRecords([]Message{{Entry: e1}, {Entry: e2}})
	if kept, err := readKept(bytes.NewReader(append(one, movedRecords([]Move{{e1, e3}})...)), int64(4*recordBytes)); err != nil || !maps.Equal(kept, map[Entry]bool{e2: true, e3: true}) {
		t.Errorf("kept = %v, %v", kept, err)
	}
	if _, err := readKept(bytes.NewReader(one), int64(3*recordBytes)); err == nil {
		t.Error("a kept list that lost its end was taken")
	}
	var stop *Stop
	if _, err := readKept(nil, (MaxKept+1)*int64(recordBytes)); !errors.As(err, &stop) || stop.Reason != KeptTooLong {
		t.Errorf("too long: %v", err)
	}
}

func TestThePaceStaysUnderTheServersLimit(t *testing.T) {
	var slept []time.Duration
	p := &pace{most: 3, sleep: func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }}
	for range 5 {
		if err := p.wait(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(slept) != 2 || slept[0] < 59*time.Second || slept[0] > time.Minute {
		t.Errorf("slept %v", slept)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (&pace{most: 3}).wait(ctx); err == nil {
		t.Error("a command after the end")
	}
}

// FuzzList reads any listing, and one with any names.
func FuzzList(f *testing.F) {
	f.Add(listLine('d', 4096, 1, ".")+listLine('-', 10, 1, "cur/1.a:2,S")+listLine('l', 1, 1, ".."), "cur/1.a:2,S\x00.A&AOk-.b/new/a\nb\x00../cur/1")
	f.Add(listLine('-', 1, -1, "../cur/1"), ".a/cur/1\x00.A/cur/1\x00.&U,BTFw-/cur/2:2,abS\x00.a..b/cur/1\x00.Sent/cur/1\x00.INBOX.x/new/1")
	f.Fuzz(func(t *testing.T, list, names string) {
		all, _ := readAll(list)
		list = ""
		for name := range strings.SplitSeq(names, "\x00") {
			if name != "" {
				list += listLine('-', 1, 1, name)
			}
		}
		if more, err := readAll(list); err == nil {
			if got := len(more); got != strings.Count(list, "\n") {
				t.Errorf("%d of the names came back", got)
			}
			all = append(all, more...)
		} else if list != "" {
			t.Errorf("names %q: %v", names, err)
		}
		var folders []string
		for _, l := range all {
			what, folder, file := parsePath(l.path)
			if what != isMessage {
				continue
			}
			for part := range strings.SplitSeq(l.path, "/") {
				if part == "" || part == "." || part == ".." {
					t.Errorf("a message at %q", l.path)
				}
			}
			for _, flag := range flags(file, nil) {
				if strings.ContainsAny(flag, " ()\r\n") {
					t.Errorf("flag %q", flag)
				}
			}
			folders = append(folders, folder)
		}
		targets, plan := planFolders(folders, nil)
		if len(plan.here)+len(plan.planned) > MaxFolders {
			t.Errorf("%d folders", len(plan.here)+len(plan.planned))
		}
		own := map[string]string{}
		for _, folder := range folders {
			target, ok := targets[folder]
			if !ok || !validFolder(target.name) {
				t.Errorf("folder %q goes to %+v", folder, target)
			}
			if name, ok := decodeUTF7(encodeUTF7(target.name)); !ok || name != target.name {
				t.Errorf("name %q does not come back: %q", target.name, name)
			}
			if q := quotedFolder(target.name); q == "" || strings.ContainsAny(q, "\r\n") {
				t.Errorf("name %q on the wire: %q", target.name, q)
			}
			// No two folders of the same name but for their case.
			if other, ok := own[fold(target.name)]; ok && other != target.name {
				t.Errorf("%q and %q", other, target.name)
			}
			own[fold(target.name)] = target.name
		}
	})
}

// FuzzAnswers reads what a mail server might say.
func FuzzAnswers(f *testing.F) {
	f.Add(`LIST (\HasNoChildren \Sent) "/" "Sent Items"`)
	f.Add(`STATUS "a\"b" (UIDVALIDITY 1 UIDNEXT 2 MESSAGES 1 SIZE 99)`)
	f.Add("NO [LIMIT] Too many requests, retry in 40 seconds")
	f.Fuzz(func(t *testing.T, line string) {
		a := parseAnswer(line)
		if d := a.detail(); (a.ok() || a.word == "NO" || a.word == "BAD" || a.word == "BYE") && !detailPattern.MatchString(d) {
			t.Errorf("detail %q", d)
		}
		if a.retry < 0 {
			t.Errorf("wait %v", a.retry)
		}
		if m, ok := parseList(line); ok && len(m.name) > 2*len(line) {
			t.Errorf("mailbox %+v", m)
		}
		if s, ok := parseStatus(line); ok && s.Size < 0 {
			t.Errorf("status %+v", s)
		}
	})
}
