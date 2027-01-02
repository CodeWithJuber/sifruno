package brand

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostcontact"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "brand"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func picture(t *testing.T, width, height int) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		m.Set(x, height/2, color.NRGBA{R: 232, G: 89, B: 12, A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// field is the field an error is about, "" for none.
func field(err error) string {
	var f *FieldError
	if errors.As(err, &f) {
		return f.Field
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestEachFieldAtItsLimitAndShape(t *testing.T) {
	with := func(change func(*Brand)) Brand {
		b := Brand{Name: "North Hosting"}
		change(&b)
		return b
	}
	name := func(s string) Brand { return Brand{Name: s} }
	support := func(s string) Brand { return with(func(b *Brand) { b.Support = s }) }
	accent := func(s string) Brand { return with(func(b *Brand) { b.Accent = s }) }
	for _, c := range []struct {
		what  string
		in    Brand
		field string
	}{
		{"name only", name("North Hosting"), ""},
		{"no name", name(""), "name"},
		{"name of 80 bytes", name(strings.Repeat("a", 80)), ""},
		{"name of 81 bytes", name(strings.Repeat("a", 81)), "name"},
		{"name in Hindi with a joiner", name("क्\u200dष होस्टिंग"), ""},
		{"name in Urdu", name("شمال ہوسٹنگ"), ""},
		{"name with a line break", name("North\nHosting"), "name"},
		{"name with a line separator", name("North\u2028Hosting"), "name"},
		{"name that turns the text around", name("North\u202eHosting"), "name"},
		{"name with a zero-width space", name("North\u200bHosting"), "name"},
		{"name with a space at the end", name("North "), "name"},
		{"name not UTF-8", name("North\xff"), "name"},
		{"name of marks only", name("--"), "name"},
		{"name with markup is only text", name("<b>North</b>"), ""},

		{"https page", support("https://help.example.test/new?a=b#c"), ""},
		{"http page", support("http://help.example.test/"), ""},
		{"email", support("mailto:help@example.test"), ""},
		{"https page of 2048 bytes", support("https://example.test/" + strings.Repeat("a", 2048-21)), ""},
		{"https page of 2049 bytes", support("https://example.test/" + strings.Repeat("a", 2049-21)), "support"},
		{"javascript", support("javascript:alert(1)"), "support"},
		{"javascript in capitals", support("JavaScript:alert(1)"), "support"},
		{"data", support("data:text/html,hi"), "support"},
		{"a page of this panel", support("/settings"), "support"},
		{"another server's page without its protocol", support("//example.test/"), "support"},
		{"no host", support("https:///help"), "support"},
		{"a user and a password", support("https://a:b@example.test/"), "support"},
		{"a backslash", support("https://example.test\\@evil.example.test/"), "support"},
		{"a space in front", support(" https://example.test/"), "support"},
		{"a line break", support("https://example.test/\nx"), "support"},
		{"email with a subject", support("mailto:help@example.test?subject=Hi"), "support"},
		{"email that a fragment would cut", support("mailto:a#b@example.test"), "support"},
		{"email with two addresses", support("mailto:a@example.test,b@example.test"), "support"},
		{"email with a hidden letter", support("mailto:help%0a@example.test"), "support"},
		{"email without an address", support("mailto:"), "support"},
		{"bare email address", support("help@example.test"), "support"},
		{"telephone", support("tel:+15550100199"), "support"},

		{"orange", accent("#e8590c"), ""},
		{"teal, the panel's own", accent("#087f6f"), "accent"}, // 2.4:1 on the dark card
		{"white", accent("#ffffff"), "accent"},
		{"yellow", accent("#ffd43b"), "accent"},
		{"black", accent("#000000"), "accent"},
		{"a name", accent("orange"), "accent"},
		{"three digits", accent("#e50"), "accent"},
		{"more than a colour", accent("#e8590c;background:url(x)"), "accent"},
	} {
		if got := field(validate(c.in)); got != c.field {
			t.Errorf("%s: %q, want %q", c.what, got, c.field)
		}
	}
}

// The surfaces the accent is checked against are the panel's.
func TestSurfacesAreThePanels(t *testing.T) {
	raw, err := os.ReadFile("../../assets/design-tokens.json")
	if err != nil {
		t.Fatal(err)
	}
	lower := strings.ToLower(string(raw))
	for _, s := range surfaces {
		if !strings.Contains(lower, `"`+s+`"`) {
			t.Errorf("%s is no colour of assets/design-tokens.json", s)
		}
	}
	for _, c := range []struct {
		a, b string
		want float64
	}{{"#000000", "#ffffff", 21}, {"#ffffff", "#ffffff", 1}, {"#767676", "#ffffff", 4.54}} {
		if got := contrast(c.a, c.b); got < c.want-0.01 || got > c.want+0.01 {
			t.Errorf("contrast of %s and %s is %.3f, want %.2f", c.a, c.b, got, c.want)
		}
	}
}

func chunk(kind string, body []byte) []byte {
	out := []byte{byte(len(body) >> 24), byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	out = append(append(out, kind...), body...)
	sum := crc32.ChecksumIEEE(append([]byte(kind), body...))
	return append(out, byte(sum>>24), byte(sum>>16), byte(sum>>8), byte(sum))
}

func TestLogoIsAPictureAndNothingElse(t *testing.T) {
	good := picture(t, 320, 80)
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewGray(image.Rect(0, 0, 32, 32)), nil); err != nil {
		t.Fatal(err)
	}
	// A header that says 1,000,000 by 1,000,000 pixels with nothing behind it.
	bomb := append(bytes.Clone(pngSignature), chunk("IHDR", []byte{0, 0x0f, 0x42, 0x40, 0, 0x0f, 0x42, 0x40, 8, 6, 0, 0, 0})...)
	for what, raw := range map[string][]byte{
		"an SVG":                   []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"a JPEG":                   photo.Bytes(),
		"a WebP":                   []byte("RIFF\x1a\x00\x00\x00WEBPVP8L"),
		"text with a PNG's start":  append(bytes.Clone(pngSignature), "<script>"...),
		"half a PNG":               good[:len(good)/2],
		"a picture of a million":   bomb,
		"a picture too wide":       picture(t, MaxLogoSide+1, 20),
		"a picture too small":      picture(t, 15, 40),
		"a file over the limit":    append(bytes.Clone(good), make([]byte, MaxLogo)...),
		"one byte in the middle":   func() []byte { b := bytes.Clone(good); b[len(b)/2] ^= 0xff; return b }(),
		"a start, then an SVG tag": append(bytes.Clone(pngSignature), `<svg onload="alert(1)">`...),
	} {
		if _, err := cleanLogo(raw); field(err) != "logo" {
			t.Errorf("%s: %v", what, err)
		}
	}

	// A note inside the file and a page after its end are both gone.
	end := len(good) - 12
	noted := append(bytes.Clone(good[:end]), chunk("tEXt", []byte("Comment\x00made by Ada at home"))...)
	noted = append(append(noted, good[end:]...), "<script>alert(1)</script>"...)
	clean, err := cleanLogo(noted)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(clean, []byte("Ada")) || bytes.Contains(clean, []byte("script")) {
		t.Fatal("the logo kept what came with it")
	}
	a, _ := png.Decode(bytes.NewReader(good))
	b, err := png.Decode(bytes.NewReader(clean))
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("the picture changed", err)
	}
}

func TestSaveKeepResetAndStale(t *testing.T) {
	s := openStore(t)
	server := Owner{}
	if got, err := s.Read(server); err != nil || got.Set() || got.Revision != 0 {
		t.Fatalf("nothing saved: %+v %v", got, err)
	}
	logo := picture(t, 64, 64)
	first, err := s.Save(server, Change{Name: "North Hosting", Support: "mailto:help@example.test", Accent: "#E8590C", Logo: &logo}, 0)
	if err != nil || first.Revision != 1 || first.Accent != "#e8590c" || len(first.Logo) == 0 {
		t.Fatalf("%+v %v", first, err)
	}
	info, err := os.Stat(s.Path(server))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("the file is %v, want 0600: %v", info.Mode(), err)
	}
	if dir, err := os.Stat(filepath.Dir(s.Path(server))); err != nil || dir.Mode().Perm() != 0700 {
		t.Fatalf("the folder is %v, want 0700: %v", dir.Mode(), err)
	}
	// A save without a logo keeps it; an empty one takes it away.
	second, err := s.Save(server, Change{Name: "North"}, 1)
	if err != nil || !bytes.Equal(second.Logo, first.Logo) || second.Support != "" || second.Accent != "" {
		t.Fatalf("%+v %v", second, err)
	}
	if _, err := s.Save(server, Change{Name: "Other"}, 1); !errors.Is(err, ErrStale) {
		t.Fatalf("a save on an old revision: %v", err)
	}
	if _, err := s.Reset(server, 1); !errors.Is(err, ErrStale) {
		t.Fatalf("a reset on an old revision: %v", err)
	}
	third, err := s.Save(server, Change{Name: "North", Logo: &[]byte{}}, 2)
	if err != nil || len(third.Logo) != 0 {
		t.Fatalf("%+v %v", third, err)
	}
	if got, err := s.Read(server); err != nil || !reflect.DeepEqual(got, third) {
		t.Fatalf("read %+v, saved %+v: %v", got, third, err)
	}
	reset, err := s.Reset(server, 3)
	if err != nil || reset.Set() || reset.Revision != 4 {
		t.Fatalf("%+v %v", reset, err)
	}
	// Another Store reads the same from the folder.
	again, err := Open(filepath.Dir(s.Path(server)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Read(server); err != nil || got.Set() || got.Revision != 4 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestEachOwnerHasItsOwn(t *testing.T) {
	s := openStore(t)
	made := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	north, south := Owner{"north", made}, Owner{"south", made}
	if _, err := s.Save(north, Change{Name: "North"}, 0); err != nil {
		t.Fatal(err)
	}
	for _, o := range []Owner{{}, south} {
		if got, err := s.Read(o); err != nil || got.Set() {
			t.Fatalf("%+v reads %+v %v", o, got, err)
		}
	}
	// A new login with the same name starts with nothing, and its first save
	// replaces the old file.
	later := Owner{"north", made.Add(time.Hour)}
	if got, err := s.Read(later); err != nil || got.Set() || got.Revision != 0 {
		t.Fatalf("the new login reads %+v %v", got, err)
	}
	if got, err := s.Save(later, Change{Name: "New North"}, 0); err != nil || got.Revision != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	for _, name := range []string{"../north", "North", "a", "n/orth", "server.json/x"} {
		if _, err := s.Read(Owner{Reseller: name}); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%q: %v", name, err)
		}
	}
	// One reseller's file under another's name is not that one's brand.
	if err := os.Rename(s.Path(later), s.Path(south)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(Owner{"south", later.Since}); !errors.Is(err, ErrUnreadable) {
		t.Fatal(err)
	}
}

func TestDamagedFileIsNeverNoBrand(t *testing.T) {
	s := openStore(t)
	path := s.Path(Owner{})
	good, err := json.Marshal(file{Version: 1, Revision: 1, Brand: Brand{Name: "North"}})
	if err != nil {
		t.Fatal(err)
	}
	for what, raw := range map[string]string{
		"empty":           "",
		"not JSON":        "hello",
		"two values":      string(good) + "{}",
		"another version": `{"version":2,"revision":1,"brand":{"name":"North"}}`,
		"no revision":     `{"version":1,"revision":0,"brand":{"name":"North"}}`,
		"unknown field":   `{"version":1,"revision":1,"brand":{"name":"North","html":"x"}}`,
		"a bad link":      `{"version":1,"revision":1,"brand":{"name":"North","support":"javascript:alert(1)"}}`,
		"a bad logo":      `{"version":1,"revision":1,"brand":{"name":"North","logo":"PHN2Zz4="}}`,
		"no name":         `{"version":1,"revision":1,"brand":{"name":"","accent":"#e8590c"}}`,
		"too large":       string(good) + strings.Repeat(" ", maxFileBytes),
	} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(Owner{}); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", what, err)
		}
		if _, err := s.Save(Owner{}, Change{Name: "North"}, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s, save: %v", what, err)
		}
		if left, err := os.ReadFile(path); err != nil || string(left) != raw {
			t.Errorf("%s: the file was changed", what)
		}
	}
	if err := os.WriteFile(path, good, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(Owner{}); err != nil || got.Name != "North" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestContact(t *testing.T) {
	host := hostcontact.Contact{Name: "Host", Email: "ask@host.example.test", Phone: "1", URL: "https://host.example.test"}
	for _, c := range []struct {
		in   Brand
		want hostcontact.Contact
	}{
		{Brand{}, host},
		{Brand{Name: "North"}, hostcontact.Contact{Name: "North", Email: host.Email, Phone: "1", URL: host.URL}},
		{Brand{Name: "North", Support: "mailto:a@b.test"}, hostcontact.Contact{Name: "North", Email: "a@b.test", Phone: "1", URL: host.URL}},
		{Brand{Name: "North", Support: "https://b.test"}, hostcontact.Contact{Name: "North", Email: host.Email, Phone: "1", URL: "https://b.test"}},
	} {
		if got := c.in.Over(host); got != c.want {
			t.Errorf("%+v: %+v", c.in, got)
		}
	}
	if got := (Brand{Name: "North", Support: "mailto:a@b.test"}).Contact(); got != (hostcontact.Contact{Name: "North", Email: "a@b.test"}) {
		t.Errorf("%+v", got)
	}
}

// grayNoise is a PNG of random grey pixels, two bytes each with the alpha.
// Go writes such a picture anew with four, so it comes out larger than it was.
func grayNoise(t *testing.T, side int) []byte {
	t.Helper()
	var rows bytes.Buffer
	z := zlib.NewWriter(&rows)
	random := rand.New(rand.NewPCG(1, 2))
	for range side {
		line := []byte{0}
		for range side {
			line = append(line, byte(random.Uint32()), 255)
		}
		if _, err := z.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	size := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, uint32(side)), uint32(side))
	header := append(size, 8, 4, 0, 0, 0) // 8 bits, grey with alpha
	return slices.Concat(pngSignature, chunk("IHDR", header), chunk("IDAT", rows.Bytes()), chunk("IEND", nil))
}

// A logo within the limit is taken also when it is larger once the panel has
// written it anew, and it reads back.
func TestALogoThatGrowsWhenItIsWrittenAnew(t *testing.T) {
	s := openStore(t)
	raw := grayNoise(t, 300)
	if len(raw) > MaxLogo {
		t.Fatalf("the picture has %d bytes, over the limit itself", len(raw))
	}
	kept, err := cleanLogo(raw)
	if err != nil || len(kept) <= MaxLogo {
		t.Fatalf("%d bytes became %d: %v", len(raw), len(kept), err)
	}
	if _, err := s.Save(Owner{}, Change{Name: "North Hosting", Logo: &raw}, 0); err != nil {
		t.Fatal(err)
	}
	again, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := again.Read(Owner{}); err != nil || !bytes.Equal(got.Logo, kept) {
		t.Fatalf("read back: %v", err)
	}
	// What is over the limit itself, or far over it once written, is not.
	for _, side := range []int{400, 360} {
		if _, err := cleanLogo(grayNoise(t, side)); field(err) != "logo" {
			t.Errorf("%d pixels: %v", side, err)
		}
	}
}
