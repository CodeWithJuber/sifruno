package cpmove

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/mailcopy"
)

// memMail keeps what ReadMail hands on.
type memMail struct {
	folders []string
	files   map[string]string // the bytes, or "(size)" of one that is only named
	dates   map[string]time.Time
	links   []string
	missing []string
	fail    error
}

func (m *memMail) Folder(box, path string) error {
	m.folders = append(m.folders, box+": "+path)
	return m.fail
}

func (m *memMail) File(box, path string, size int64, date time.Time, body io.Reader) error {
	if m.fail != nil {
		return m.fail
	}
	name, text := box+": "+path, "("+strconv.FormatInt(size, 10)+")"
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return errors.New("the sink's own words")
		}
		text = string(b)
	}
	if _, twice := m.files[name]; twice {
		return errors.New("twice")
	}
	m.files[name], m.dates[name] = text, date.UTC()
	return nil
}

// Size is that of a message by what File kept of it.
func (m *memMail) Size(box, path string) (int64, bool, error) {
	text, ok := m.files[box+": "+path]
	if text == "(missing)" {
		return 0, false, m.fail
	}
	if size, err := strconv.ParseInt(strings.Trim(text, "()"), 10, 64); err == nil && text[0] == '(' {
		return size, ok, m.fail
	}
	return int64(len(text)), ok, m.fail
}

func (m *memMail) Link(box, path, of, from string) error {
	name, first := box+": "+path, of+": "+from
	if _, twice := m.files[name]; twice {
		return errors.New("twice")
	}
	m.files[name] = m.files[first]
	m.links = append(m.links, name+" = "+strings.TrimPrefix(first, box+": "))
	return m.fail
}

func (m *memMail) Missing(box, path string, date time.Time) error {
	name := box + ": " + path
	if _, twice := m.files[name]; twice {
		return errors.New("twice")
	}
	m.files[name], m.dates[name] = "(missing)", date.UTC()
	m.missing = append(m.missing, name)
	return m.fail
}

func readMail(t testing.TB, b []byte) (*Mail, *memMail, error) {
	t.Helper()
	sink := &memMail{files: map[string]string{}, dates: map[string]time.Time{}}
	m, err := ReadMail(context.Background(), bytes.NewReader(b), DefaultLimits(), MailWanted{Domain: "example.com", Box: func(name string) bool { return name != "Odd Name" }}, sink)
	return m, sink, err
}

func dated(e syntheticEntry, at time.Time) syntheticEntry {
	e.h.ModTime = at
	return e
}

// mailArchive is a backup file of the account shop with extra behind what
// every one has.
func mailArchive(t testing.TB, extra ...syntheticEntry) []byte {
	p := "cpmove-shop/"
	return gzipOf(t, tarOf(t, append([]syntheticEntry{dir(p), file(p+"version", "pkgacct version: 10\n"), file(p+"cp/shop", "DNS=example.com\nDNS1=second.example\nUSER=shop\n"), dir(p + "homedir/")}, extra...)...))
}

func TestReadMailOfOneDomain(t *testing.T) {
	p, at := "cpmove-shop/homedir/mail/", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	big := strings.Repeat("x", mailcopy.MaxMessageBytes+1)
	b := mailArchive(t,
		file("cpmove-shop/homedir_paths", "/home2/shop\n"),
		file("cpmove-shop/homedir/public_html/index.php", "<?php"),
		file("cpmove-shop/homedir/etc/example.com/shadow", "info:hash:1::::::\n"),
		file("cpmove-shop/homedir/etc/second.example/shadow", "secret\n"),
		file("cpmove-shop/va/example.com", "*: shop\n"),
		file("cpmove-shop/va/second.example", "*: other\n"),
		file("cpmove-shop/vad/example.com", "example.com: example.net\n"),
		// The account's own mailbox.
		dated(file(p+"cur/1.own:2,S", "own"), at), dated(file(p+".Sent/cur/2.own:2,S", "own!"), at), file(p+"dovecot.index", "index"),
		link(p+".info@example_com", "example.com/info"),
		dir(p+"example.com/"), file(p+"example.com/readme", "a file beside the mailboxes"),
		dir(p+"example.com/info/"), dir(p+"example.com/info/cur/"), dir(p+"example.com/info/new/"), dir(p+"example.com/info/tmp/"),
		dated(file(p+"example.com/info/cur/1.a:2,S", "one"), at),
		dated(file(p+"example.com/info/new/2.a", "two two"), at.Add(time.Hour)),
		// Its date is still to come, so it is not the newest.
		dated(file(p+"example.com/info/cur/3.a:2,S", ""), at.AddDate(500, 0, 0)),
		dated(file(p+"example.com/info/cur/4.big:2,S", big), at),
		file(p+"example.com/info/tmp/5.a", "not delivered"),
		file(p+"example.com/info/dovecot-keywords", "0 $Forwarded\n"), file(p+"example.com/info/dovecot-uidlist", "3 V1\n"),
		dir(p+"example.com/info/.Sent/"), dir(p+"example.com/info/.Sent/cur/"), dated(file(p+"example.com/info/.Sent/cur/6.a:2,S", "sent"), at),
		dir(p+"example.com/info/.Empty/cur/"),
		dated(file(p+"example.com/info/Nested/cur/7.a:2,S", "odd place"), at),
		link(p+"example.com/info/cur/8.link:2,S", "/etc/shadow"),
		// One message in two folders, one of them with the name of the other.
		dated(hard(p+"example.com/info/.Sent/cur/9.hard:2,S", p+"example.com/info/cur/1.a:2,S"), at),
		syntheticEntry{h: tar.Header{Name: p + "example.com/info/new/10.pipe", Typeflag: tar.TypeFifo}},
		syntheticEntry{h: tar.Header{Name: p + "example.com/info/new/11.device", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}},
		link(p+"example.com/linked", "info"),
		file(p+"example.com/info/"+strings.Repeat("deep/", 15)+"cur/12.a", "x"),
		// One in the other form, one in both, one whose name none has here.
		dir(p+"example.com/dense/storage/"), file(p+"example.com/dense/storage/m.1", "12345"),
		dir(p+"example.com/both/storage/"), dir(p+"example.com/both/cur/"),
		dated(file(p+"example.com/Odd Name/cur/1.a", "never made here"), at),
		dated(hard(p+"example.com/Odd Name/.Sent/cur/2.a", p+"example.com/Odd Name/cur/1.a"), at),
		file(p+"example.com/"+strings.Repeat("n", 65)+"/cur/1.a", "x"),
		file(p+"second.example/a/cur/1.a", "x"), file(p+"second.example/a/cur/2.a", "x"), file(p+"second.example/b/storage/m.1", "x"), file(p+"second.example/c/notes", "x"),
		file(p+"no_domain/a/cur/1.a", "x"),
	)
	got, sink, err := readMail(t, b)
	if err != nil {
		t.Fatal(err)
	}
	want := &Mail{User: "shop", Home: "/home2/shop", Owned: true, Others: map[string]int{"second.example": 2}, AccountBytes: 7,
		Shadow: []byte("info:hash:1::::::\n"), Aliases: []byte("*: shop\n"), DomainAliases: []byte("example.com: example.net\n"),
		// Two links, a pipe, a device, one far too deep, and a name that is
		// too long.
		LeftOut: 6,
		Boxes: []MailBox{
			{Name: "Odd Name", Bytes: 2 * 15, Messages: 2, Newest: at, Maildir: true},
			{Name: "both", Maildir: true, Mdbox: true},
			{Name: "dense", Bytes: 5, Mdbox: true},
			{Name: "info", Bytes: int64(3 + 7 + len(big) + 4 + 9 + 3), Messages: 7, Newest: at.Add(time.Hour), Maildir: true},
		}}
	for i := range got.Boxes {
		if !got.Boxes[i].Newest.IsZero() {
			got.Boxes[i].Newest = got.Boxes[i].Newest.UTC()
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v\nwant %+v", got, want)
	}
	if files := map[string]string{"info: cur/1.a:2,S": "one", "info: new/2.a": "two two", "info: cur/3.a:2,S": "", "info: cur/4.big:2,S": "(" + strconv.Itoa(len(big)) + ")",
		"info: dovecot-keywords": "0 $Forwarded\n", "info: .Sent/cur/6.a:2,S": "sent", "info: Nested/cur/7.a:2,S": "(9)", "info: .Sent/cur/9.hard:2,S": "one"}; !reflect.DeepEqual(sink.files, files) {
		t.Errorf("handed on %q", sink.files)
	}
	if want := []string{"info: cur", "info: new", "info: .Sent/cur", "info: .Empty/cur", "both: cur"}; !reflect.DeepEqual(sink.folders, want) {
		t.Errorf("folders %q", sink.folders)
	}
	if !sink.dates["info: new/2.a"].Equal(at.Add(time.Hour)) {
		t.Errorf("dated %v", sink.dates)
	}
}

func hard(name, target string) syntheticEntry {
	return syntheticEntry{h: tar.Header{Name: name, Typeflag: tar.TypeLink, Linkname: target, Mode: 0644}}
}

// A message that was copied to another folder is one file with two names, and
// in the archive the second is a link. It comes along when what it leads to
// did, in the same mailbox, and else it is left out and counted.
func TestReadMailHardLinks(t *testing.T) {
	top, at := "cpmove-shop/", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	p := top + "homedir/mail/example.com/info/"
	odd, sales, new := top+"homedir/mail/example.com/Odd Name/", top+"homedir/mail/example.com/sales/", top+"homedir/mail/example.com/new/"
	big := strings.Repeat("x", mailcopy.MaxMessageBytes+1)
	before := []syntheticEntry{
		file(top+"homedir/etc/example.com/shadow", "info:hash:1::::::\n"),
		dir(p + "cur/"), dir(p + ".Sent/cur/"),
		dated(file(p+"cur/1", "first"), at),
		file(p+"Nested/cur/1", "odd place"), file(p+"dovecot-keywords", "0 $Forwarded\n"), file(p+"dovecot-uidlist", "3 V1\n"),
		file(sales+"cur/1", "another's"),
		file(top+"homedir/mail/second.example/info/cur/1", "another's"),
		file(top+"homedir/mail/cur/1", "the account's own"),
		file(odd+"cur/1", "never made"),
	}
	base := mailArchive(t, before...)
	was, _, err := readMail(t, base)
	if err != nil || was.LeftOut != 0 {
		t.Fatal(was, err)
	}
	box := func(m *Mail, name string) MailBox {
		for _, b := range m.Boxes {
			if b.Name == name {
				return b
			}
		}
		return MailBox{}
	}
	sent2 := "info: .Sent/cur/2"
	for name, c := range map[string]struct {
		links   []syntheticEntry
		more    int64  // the bytes of the messages that came
		made    string // the links that were made
		missing string // the messages that are only named
		out     int    // what was left out
		boxes   int    // the mailboxes that nothing else in the file has
	}{
		"to another folder":       {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"cur/1")}, more: 5, made: sent2 + " = cur/1"},
		"to the same folder":      {links: []syntheticEntry{hard(p+"cur/2", p+"cur/1")}, more: 5, made: "info: cur/2 = cur/1"},
		"with a dot in front":     {links: []syntheticEntry{hard("./"+p+".Sent/cur/2", "./"+p+"cur/1")}, more: 5, made: sent2 + " = cur/1"},
		"to one that is a link":   {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"cur/1"), hard(p+".Work/new/3", p+".Sent/cur/2")}, more: 10, made: sent2 + " = cur/1, info: .Work/new/3 = .Sent/cur/2"},
		"at a place of no folder": {links: []syntheticEntry{hard(p+"Nested/cur/2", p+"cur/1")}, more: 5, made: "info: Nested/cur/2 = cur/1"},
		// As large as the first name is, and as little to be copied.
		"to one that is too large": {links: []syntheticEntry{file(p+"cur/big", big), hard(p+".Sent/cur/2", p+"cur/big")}, more: 2 * int64(len(big)), made: sent2 + " = cur/big"},
		// A message to two mailboxes is one file too.
		"to another mailbox":                    {links: []syntheticEntry{hard(p+".Sent/cur/2", sales+"cur/1")}, more: 9, made: sent2 + " = sales: cur/1"},
		"of a new mailbox":                      {links: []syntheticEntry{hard(new+"cur/2", p+"cur/1")}, more: 5, made: "new: cur/2 = info: cur/1", boxes: 1},
		"to another mailbox's link":             {links: []syntheticEntry{hard(new+"cur/2", p+"cur/1"), hard(p+".Sent/cur/2", new+"cur/2")}, more: 10, made: "new: cur/2 = info: cur/1, " + sent2 + " = new: cur/2", boxes: 1},
		"to another mailbox's, too large":       {links: []syntheticEntry{file(sales+"cur/big", big), hard(p+".Sent/cur/2", sales+"cur/big")}, more: 2 * int64(len(big)), made: sent2 + " = sales: cur/big"},
		"to another mailbox's place of no mail": {links: []syntheticEntry{file(sales+"Nested/cur/1", "odd"), hard(p+".Sent/cur/2", sales+"Nested/cur/1")}, more: 3, missing: sent2},
		// The file has a message in this place, and its bytes are not to be had.
		"to one that is not wanted":    {links: []syntheticEntry{hard(p+".Sent/cur/2", odd+"cur/1")}, missing: sent2},
		"to another domain":            {links: []syntheticEntry{hard(p+".Sent/cur/2", top+"homedir/mail/second.example/info/cur/1")}, missing: sent2},
		"to the account's own":         {links: []syntheticEntry{hard(p+".Sent/cur/2", top+"homedir/mail/cur/1")}, missing: sent2},
		"to one that is missing":       {links: []syntheticEntry{hard(p+".Sent/cur/2", top+"homedir/mail/cur/1"), hard(sales+"cur/2", p+".Sent/cur/2")}, missing: sent2 + ", sales: cur/2"},
		"of a new mailbox, missing":    {links: []syntheticEntry{hard(new+"cur/2", top+"homedir/mail/cur/1")}, missing: "new: cur/2", boxes: 1},
		"both at a place of no folder": {links: []syntheticEntry{hard(p+"Nested/cur/2", p+"Nested/cur/1")}, missing: "info: Nested/cur/2"},
		"to a place of no folder":      {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"Nested/cur/1")}, missing: sent2},
		"up and down again":            {links: []syntheticEntry{hard(p+".Sent/cur/2", p+".Sent/../cur/1")}, missing: sent2},
		"out of the archive":           {links: []syntheticEntry{hard(p+".Sent/cur/2", "../"+p+"cur/1")}, missing: sent2},
		"to an absolute name":          {links: []syntheticEntry{hard(p+".Sent/cur/2", "/"+p+"cur/1")}, missing: sent2},
		"to /etc/shadow":               {links: []syntheticEntry{hard(p+".Sent/cur/2", "/etc/shadow")}, missing: sent2},
		"to nothing":                   {links: []syntheticEntry{hard(p+".Sent/cur/2", "")}, missing: sent2},
		"to another top folder":        {links: []syntheticEntry{hard(p+".Sent/cur/2", strings.Replace(p, "shop", "else", 1)+"cur/1")}, missing: sent2},
		"to the hashes":                {links: []syntheticEntry{hard(p+".Sent/cur/2", top+"homedir/etc/example.com/shadow")}, missing: sent2},
		"to a folder":                  {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"cur")}, missing: sent2},
		"to the names of the flags":    {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"dovecot-keywords")}, missing: sent2},
		"to a file that did not come":  {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"dovecot-uidlist")}, missing: sent2},
		"to one that comes later":      {links: []syntheticEntry{hard(p+".Sent/cur/2", p+"cur/later"), file(p+"cur/later", "later")}, more: 5, missing: sent2},
		"to itself, new":               {links: []syntheticEntry{hard(p+"cur/2", p+"cur/2")}, missing: "info: cur/2"},
		// In no message's place.
		"of the names of the flags":  {links: []syntheticEntry{hard(p+".Sent/dovecot-keywords", p+"dovecot-keywords")}, out: 1},
		"of a file that is no mail":  {links: []syntheticEntry{hard(p+"tmp/2", p+"cur/1")}, out: 1},
		"in the other form's folder": {links: []syntheticEntry{hard(p+"storage/cur/2", p+"cur/1")}, out: 1},
		"of a mailbox":               {links: []syntheticEntry{hard(top+"homedir/mail/example.com/other", p+"cur/1")}, out: 1},
		"of what no mailbox is":      {links: []syntheticEntry{hard(top+"homedir/mail/example.com/a\tb/cur/2", p+"cur/1")}, out: 1},
		"too deep":                   {links: []syntheticEntry{hard(p+strings.Repeat("deep/", 15)+"cur/2", p+"cur/1")}, out: 1},
	} {
		m, sink, err := readMail(t, mailArchive(t, append(before, c.links...)...))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var bytes int64
		messages, missing := 0, 0
		for _, b := range m.Boxes {
			old := box(was, b.Name)
			bytes, messages, missing = bytes+b.Bytes-old.Bytes, messages+b.Messages-old.Messages, missing+b.Missing
		}
		if made, named := strings.Join(sink.links, ", "), strings.Join(sink.missing, ", "); made != c.made || named != c.missing || bytes != c.more ||
			messages+c.out != len(c.links) || missing != len(sink.missing) || m.LeftOut != c.out || len(m.Boxes) != len(was.Boxes)+c.boxes {
			t.Errorf("%s: made %q, named %q, %d messages and %d bytes more, %d missing, %d left out, %d mailboxes", name, made, named, messages, bytes, missing, m.LeftOut, len(m.Boxes))
		}
	}

	// One is a message like any other, with its own date.
	for name, target := range map[string]string{"here": p + "cur/1", "missing": top + "homedir/mail/cur/1"} {
		m, _, err := readMail(t, mailArchive(t, append(before, dated(hard(p+".Sent/cur/2", target), at.Add(time.Hour)))...))
		if err != nil || !box(m, "info").Newest.Equal(at.Add(time.Hour)) {
			t.Errorf("%s: %+v %v", name, m, err)
		}
	}
	// A mailbox that is not wanted: counted alone, by what was counted.
	m, sink, err := readMail(t, mailArchive(t, append(before, hard(odd+".Sent/cur/2", odd+"cur/1"), hard(odd+".Work/cur/3", odd+".Sent/cur/2"), hard(odd+".Work/cur/4", odd+"cur/none"), hard(odd+".Work/cur/5", p+"cur/1"))...))
	if b := box(m, "Odd Name"); err != nil || b.Messages != 5 || b.Bytes != 3*10+5 || b.Missing != 1 || m.LeftOut != 0 || len(sink.links)+len(sink.missing) != 0 {
		t.Errorf("%+v %q %v", m, sink.links, err)
	}
	// The same name twice is no archive of cPanel's, also when it is a link.
	for name, links := range map[string][]syntheticEntry{
		"a file and a link": {file(p+"cur/2", "second"), hard(p+"cur/2", p+"cur/1")}, "to itself": {hard(p+"cur/1", p+"cur/1")},
		"missing": {hard(p+"cur/2", top+"homedir/mail/cur/1"), hard(p+"cur/2", p+"cur/1")},
	} {
		if _, _, err := readMail(t, mailArchive(t, append(before, links...)...)); err == nil {
			t.Error("a name twice: ", name)
		}
	}
}

func TestReadMailHardLinksOfRealTar(t *testing.T) {
	const program = "/usr/bin/tar"
	if _, err := os.Stat(program); err != nil {
		t.Skip("no tar on this machine")
	}
	root := t.TempDir()
	box := filepath.Join(root, "cpmove-shop/homedir/mail/example.com/info")
	long := strings.Repeat("a name that is too long for a header of tar ", 5) + ":2,S"
	for _, d := range []string{box + "/cur", box + "/.Sent/cur", box + "/.Work/cur", root + "/cpmove-shop/cp"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{root + "/cpmove-shop/cp/shop": "DNS=example.com\n", box + "/cur/1:2,S": "the first", box + "/cur/" + long: "the second"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for to, from := range map[string]string{"/.Sent/cur/2:2,S": "/cur/1:2,S", "/.Work/cur/3:2,S": "/cur/1:2,S", "/.Work/cur/" + long: "/cur/" + long} {
		if err := os.Link(box+from, box+to); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"info: cur/1:2,S": "the first", "info: .Sent/cur/2:2,S": "the first", "info: .Work/cur/3:2,S": "the first", "info: cur/" + long: "the second", "info: .Work/cur/" + long: "the second"}
	for _, args := range [][]string{{"-cf", "-", "cpmove-shop"}, {"-czf", "-", "cpmove-shop"}, {"-cf", "-", "./cpmove-shop"}, {"-cf", "-", "--format=ustar", "--exclude=a name*", "cpmove-shop"}, {"-cf", "-", "--format=pax", "cpmove-shop"}} {
		c := exec.Command(program, append([]string{"-C", root}, args...)...)
		c.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
		b, err := c.Output()
		if err != nil {
			t.Fatal(args, err)
		}
		m, sink, err := readMail(t, b)
		wanted, links := maps.Clone(want), 3
		if slices.Contains(args, "--format=ustar") { // it has no names that long
			maps.DeleteFunc(wanted, func(name, _ string) bool { return strings.Contains(name, long) })
			links = 2
		}
		if err != nil || m.LeftOut != 0 || len(m.Boxes) != 1 || m.Boxes[0].Messages != len(wanted) || !maps.Equal(sink.files, wanted) || len(sink.links) != links {
			t.Errorf("%q: %+v %q %v", args, m, sink.files, err)
		}
	}
}

func TestReadMailSaysWhoseTheDomainIs(t *testing.T) {
	other := func(extra ...syntheticEntry) []byte {
		return tarOf(t, append([]syntheticEntry{file("backup-12.1.2026_08-00-00_shop/cp/shop", "DNS=other.example\nUSER=shop\n")}, extra...)...)
	}
	p := "backup-12.1.2026_08-00-00_shop/"
	for name, c := range map[string]struct {
		b     []byte
		owned bool
	}{
		"another account's":    {other(file(p+"homedir/mail/other.example/info/cur/1", "x")), false},
		"its main domain":      {mailArchive(t), true},
		"by its zone":          {other(file(p+"dnszones/example.com.db", "x")), true},
		"by its website":       {other(file(p+"userdata/example.com", "x")), true},
		"by its forwarders":    {other(file(p+"va/example.com", "")), true},
		"by its mail":          {other(file(p+"homedir/mail/example.com/info/cur/1", "x")), true},
		"by an empty mail dir": {other(dir(p + "homedir/mail/example.com/")), true},
	} {
		m, _, err := readMail(t, c.b)
		if err != nil || m.Owned != c.owned || m.User != "shop" {
			t.Errorf("%s: %+v %v", name, m, err)
		}
	}
}

func TestReadMailRefuses(t *testing.T) {
	p := "cpmove-shop/homedir/mail/example.com/info/cur/"
	whole := mailArchive(t, file(p+"1.a:2,S", strings.Repeat("message ", 9000)), file(p+"2.a:2,S", "x"))
	wrong := bytes.Clone(whole)
	wrong[len(wrong)-6] ^= 1 // gzip's checksum
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"nothing":                     {nil, ErrArchive},
		"no archive":                  {[]byte(strings.Repeat("not an archive ", 100)), ErrArchive},
		"cut off":                     {whole[:len(whole)/2], ErrArchive},
		"a wrong checksum":            {wrong, ErrArchive},
		"without cp/USER":             {tarOf(t, file("cpmove-shop/homedir/mail/example.com/info/cur/1", "x")), ErrNotCPMove},
		"another archive":             {tarOf(t, file("Photos/1.jpg", "x")), ErrNotCPMove},
		"a name out of the mailbox":   {mailArchive(t, file(p+"../../../../../etc/x", "x")), ErrArchive},
		"an absolute name":            {mailArchive(t, file("/etc/passwd", "x")), ErrArchive},
		"two top folders":             {mailArchive(t, file("cpmove-other/homedir/mail/example.com/info/cur/1", "x")), ErrArchive},
		"two files with the hashes":   {mailArchive(t, file("cpmove-shop/homedir/etc/example.com/shadow", "a"), file("cpmove-shop/homedir/etc/example.com/shadow", "b")), ErrArchive},
		"something behind the end":    {append(tarOf(t, file("cpmove-shop/cp/shop", "DNS=example.com\n")), "more"...), ErrArchive},
		"an archive with sparse data": {bytes.Replace(tarOf(t, file("cpmove-shop/cp/shop", "x")), []byte("ustar\x00"), []byte("nostar"), 1), ErrArchive},
	} {
		if m, _, err := readMail(t, c.b); !errors.Is(err, c.want) || m != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	// What the sink says ends the read, and is told as it is.
	full := errors.New("no room")
	sink := &memMail{fail: full}
	if _, err := ReadMail(context.Background(), bytes.NewReader(whole), DefaultLimits(), MailWanted{Domain: "example.com", Box: func(string) bool { return true }}, sink); err != full {
		t.Errorf("a full disk: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadMail(ctx, bytes.NewReader(whole), DefaultLimits(), MailWanted{Domain: "example.com", Box: func(string) bool { return true }}, &memMail{}); err != ErrCanceled {
		t.Errorf("cancelled: %v", err)
	}
}

// The files of a real archive are many: what is read past and what is handed
// on have bounds of their own, and a file with the mailboxes of too many
// domains stops as well.
func TestReadMailBounds(t *testing.T) {
	few := DefaultLimits()
	few.MaxEntries = 10 // 200 of each
	read := func(n int, entry func(i int) syntheticEntry) error {
		_, err := ReadMail(context.Background(), streamOf(t, n, entry), few, MailWanted{Domain: "example.com", Box: func(string) bool { return true }}, &memMail{files: map[string]string{}, dates: map[string]time.Time{}})
		return err
	}
	p := "cpmove-shop/homedir/"
	message := func(i int) syntheticEntry {
		return file(p+"mail/example.com/info/cur/"+strconv.Itoa(i), "x")
	}
	picture := func(i int) syntheticEntry { return file(p+"public_html/"+strconv.Itoa(i), "x") }
	both := func(i int) syntheticEntry {
		if i%2 == 0 {
			return message(i)
		}
		return picture(i)
	}
	if err := read(390, both); err != nil {
		t.Errorf("195 messages and 195 pictures: %v", err)
	}
	if err := read(201, message); !errors.Is(err, ErrLimit) {
		t.Errorf("201 messages: %v", err)
	}
	copies := func(i int) syntheticEntry {
		if i == 0 {
			return message(0)
		}
		return hard(message(i).h.Name, message(0).h.Name)
	}
	if err := read(200, copies); err != nil {
		t.Errorf("199 links to a message: %v", err)
	}
	if err := read(201, copies); !errors.Is(err, ErrLimit) {
		t.Errorf("200 links to a message: %v", err)
	}
	if err := read(201, picture); !errors.Is(err, ErrLimit) {
		t.Errorf("201 pictures: %v", err)
	}
	few = DefaultLimits()
	if err := read(cpsource.MaxMailboxes+1, func(i int) syntheticEntry {
		return file(p+"mail/"+[]string{"example.com", "second.example"}[i%2]+"/box"+strconv.Itoa(i)+"/cur/1", "x")
	}); !errors.Is(err, cpsource.ErrTooManyMailboxes) {
		t.Errorf("5,001 mailboxes: %v", err)
	}
	few.MaxExpandedBytes = 1 << 20
	if err := read(1, func(int) syntheticEntry { return file(p+"public_html/big", strings.Repeat("x", 1<<20)) }); !errors.Is(err, ErrLimit) {
		t.Errorf("an archive that unpacks to more than it may: %v", err)
	}
}

func FuzzReadMail(f *testing.F) {
	p := "cpmove-shop/homedir/mail/example.com/info/"
	f.Add(mailArchive(f, dir(p+"cur/"), file(p+"cur/1.a:2,S", "x"), link(p+"cur/2", "../../x")))
	f.Add(tarOf(f, file("cpmove-shop/cp/shop", "DNS=example.com\n"), file(p+"cur/1", "x")))
	f.Add(tarOf(f, file("cpmove-shop/cp/shop", "DNS=example.com\n"), file(p+"cur/1", "x"), hard(p+".Sent/cur/2", p+"cur/1"), hard(p+".Sent/cur/3", "../../etc/passwd")))
	f.Fuzz(func(t *testing.T, b []byte) {
		limits := DefaultLimits()
		limits.MaxExpandedBytes = 1 << 20
		sink := &memMail{files: map[string]string{}, dates: map[string]time.Time{}}
		_, _ = ReadMail(context.Background(), bytes.NewReader(b), limits, MailWanted{Domain: "example.com", Box: func(string) bool { return true }}, sink)
		for name := range sink.files {
			_, path, _ := strings.Cut(name, ": ")
			if strings.HasPrefix(path, "/") || strings.Contains("/"+path+"/", "/../") || mailcopy.KindOf(path) == mailcopy.KindOther {
				t.Fatalf("handed on %q", name)
			}
		}
	})
}
