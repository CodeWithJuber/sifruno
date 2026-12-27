package termwire

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestFramesComeBackAsTheyWent(t *testing.T) {
	var wire []byte
	sent := []struct {
		kind    byte
		content string
	}{{Shown, "hello\r\n"}, {Shown, ""}, {Alive, ""}, {Dropped, ""}, {Shown, strings.Repeat("x", Max)}, {Ended, string(EncodeEnd(End{"exited", 3}))}}
	for _, s := range sent {
		var err error
		if wire, err = Append(wire, s.kind, []byte(s.content)); err != nil {
			t.Fatal(err)
		}
	}
	// One byte at a time, as a slow connection may bring them.
	r := NewReader(iotest.OneByteReader(bytes.NewReader(wire)), Alive, Shown, Dropped, Ended)
	for i, s := range sent {
		kind, content, err := r.Next()
		if err != nil || kind != s.kind || string(content) != s.content {
			t.Fatalf("frame %d: kind %d, %d bytes, %v", i, kind, len(content), err)
		}
	}
	if _, _, err := r.Next(); err != io.EOF {
		t.Fatalf("after the last frame: %v", err)
	}
}

func TestReaderRefusesWhatIsNotAFrame(t *testing.T) {
	for name, c := range map[string]struct {
		wire string
		want error
	}{
		"a kind for the other side": {"\x01\x00\x01a", ErrFrame},
		"a kind there is not":       {"\xff\x00\x00", ErrFrame},
		"a drop, not asked for":     {"\x06\x00\x00", ErrFrame},
		"content over the limit":    {"\x03\x80\x01", ErrFrame},
		"an end inside the header":  {"\x03\x00", io.ErrUnexpectedEOF},
		"an end before the content": {"\x03\x00\x02", io.ErrUnexpectedEOF},
		"an end inside the content": {"\x03\x00\x02a", io.ErrUnexpectedEOF},
		"nothing":                   {"", io.EOF},
	} {
		if _, _, err := NewReader(strings.NewReader(c.wire), Shown, Ended).Next(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if out, err := Append(nil, Shown, make([]byte, Max+1)); !errors.Is(err, ErrFrame) || len(out) != 0 {
		t.Errorf("content over the limit was framed: %d bytes, %v", len(out), err)
	}
}

func TestSizes(t *testing.T) {
	for _, c := range []struct {
		columns, rows int
		ok            bool
	}{{80, 24, true}, {MinColumns, MinRows, true}, {MaxColumns, MaxRows, true}, {0, 0, false}, {1, 24, false}, {80, 0, false}, {MaxColumns + 1, 24, false}, {80, MaxRows + 1, false}} {
		columns, rows, ok := DecodeSize(EncodeSize(c.columns, c.rows))
		if ok != c.ok || columns != c.columns || rows != c.rows {
			t.Errorf("%dx%d: %d %d %v", c.columns, c.rows, columns, rows, ok)
		}
	}
	for _, content := range []string{"", "\x00\x50\x00", "\x00\x50\x00\x18\x00"} {
		if _, _, ok := DecodeSize([]byte(content)); ok {
			t.Errorf("%q was taken as a size", content)
		}
	}
}

func TestEnds(t *testing.T) {
	for _, e := range []End{{"exited", 0}, {"exited", 255}, {"switched_off", NoStatus}} {
		if got, ok := DecodeEnd(EncodeEnd(e)); !ok || got != e {
			t.Errorf("%+v came back as %+v, %v", e, got, ok)
		}
	}
	for _, content := range []string{"", "\x00\x00", "\x01\x00exited", "\x00\x00Exited", "\x00\x00a b", "\x00\x00a\nb", "\x00\x00" + strings.Repeat("a", maxReason+1)} {
		if e, ok := DecodeEnd([]byte(content)); ok {
			t.Errorf("%q was taken as an end: %+v", content, e)
		}
	}
}

// Whatever the bytes are, the reader ends, never answers more than Max bytes
// of content or a kind it was not asked for, and what it takes goes back to
// the same bytes.
func FuzzReader(f *testing.F) {
	for _, seed := range []string{"", "\x03\x00\x02hi\x04\x00\x08\x00\x00exited", "\x01\x00\x01a", "\x02\x00\x04\x00\x50\x00\x18", "\x03\xff\xff", "\x04\x00\x03\xff\xffa", "\x06\x00\x00\x07\x00\x00"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, wire []byte) {
		r, back := NewReader(bytes.NewReader(wire), Typed, Size, Shown, Ended, Dropped, Resume), []byte(nil)
		for {
			kind, content, err := r.Next()
			if err != nil {
				break
			}
			if len(content) > Max || kind < Typed || kind > Resume || kind == Quiet {
				t.Fatalf("kind %d with %d bytes", kind, len(content))
			}
			if kind == Size {
				if columns, rows, ok := DecodeSize(content); ok && !ValidSize(columns, rows) {
					t.Fatalf("size %d x %d", columns, rows)
				}
			}
			if kind == Ended {
				if e, ok := DecodeEnd(content); ok && !bytes.Equal(EncodeEnd(e), content) {
					t.Fatalf("end %q became %+v", content, e)
				}
			}
			if back, err = Append(back, kind, content); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.HasPrefix(wire, back) {
			t.Fatalf("%q read as %q", wire, back)
		}
	})
}
