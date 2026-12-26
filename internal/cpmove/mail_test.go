package cpmove

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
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
		syntheticEntry{h: tar.Header{Name: p + "example.com/info/cur/9.hard:2,S", Typeflag: tar.TypeLink, Linkname: p + "example.com/info/cur/1.a:2,S"}},
		syntheticEntry{h: tar.Header{Name: p + "example.com/info/new/10.pipe", Typeflag: tar.TypeFifo}},
		syntheticEntry{h: tar.Header{Name: p + "example.com/info/new/11.device", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3}},
		link(p+"example.com/linked", "info"),
		file(p+"example.com/info/"+strings.Repeat("deep/", 15)+"cur/12.a", "x"),
		// One in the other form, one in both, one whose name none has here.
		dir(p+"example.com/dense/storage/"), file(p+"example.com/dense/storage/m.1", "12345"),
		dir(p+"example.com/both/storage/"), dir(p+"example.com/both/cur/"),
		dated(file(p+"example.com/Odd Name/cur/1.a", "never made here"), at),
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
		// Two links and a hard one, a pipe, a device, one far too deep, and a
		// name that is too long.
		LeftOut: 7,
		Boxes: []MailBox{
			{Name: "Odd Name", Bytes: 15, Messages: 1, Newest: at, Maildir: true},
			{Name: "both", Maildir: true, Mdbox: true},
			{Name: "dense", Bytes: 5, Mdbox: true},
			{Name: "info", Bytes: int64(3 + 7 + len(big) + 4 + 9), Messages: 6, Newest: at.Add(time.Hour), Maildir: true},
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
		"info: dovecot-keywords": "0 $Forwarded\n", "info: .Sent/cur/6.a:2,S": "sent", "info: Nested/cur/7.a:2,S": "(9)"}; !reflect.DeepEqual(sink.files, files) {
		t.Errorf("handed on %q", sink.files)
	}
	if want := []string{"info: cur", "info: new", "info: .Sent/cur", "info: .Empty/cur", "both: cur"}; !reflect.DeepEqual(sink.folders, want) {
		t.Errorf("folders %q", sink.folders)
	}
	if !sink.dates["info: new/2.a"].Equal(at.Add(time.Hour)) {
		t.Errorf("dated %v", sink.dates)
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
