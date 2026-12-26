package rsynclist

import "testing"

func TestUnescapeUndoesRsyncsEscapesAndNothingElse(t *testing.T) {
	for _, c := range []struct {
		listed, name string
		ok           bool
	}{
		{"cur/1.a:2,S", "cur/1.a:2,S", true},
		{`cur/3.nl\#012x`, "cur/3.nl\nx", true},
		// rsync 3.2.8 prints a name that holds "\#012" itself like this.
		{`cur/4.b\#134#012c`, `cur/4.b\#012c`, true},
		{`\#000`, "\x00", true},
		{`\#377`, "\xff", true},
		{"new/5.\xe9", "new/5.\xe9", true},
		// Not an escape: fewer than three digits, or none.
		{`a\#`, `a\#`, true},
		{`a\#1`, `a\#1`, true},
		{`a\#12x`, `a\#12x`, true},
		{`a\b#123`, `a\b#123`, true},
		// Three digits that are no byte are not rsync's.
		{`a\#400`, "", false},
		{`a\#189`, "", false},
	} {
		name, ok := Unescape(c.listed)
		if name != c.name || ok != c.ok {
			t.Errorf("Unescape(%q) = %q, %v; want %q, %v", c.listed, name, ok, c.name, c.ok)
		}
	}
}

func TestEscapeWritesWhatUnescapeReads(t *testing.T) {
	for name, listed := range map[string]string{
		"cur/1.a:2,S":         "cur/1.a:2,S",
		"cur/3.nl\nx":         `cur/3.nl\#012x`,
		`cur/4.b\#012c`:       `cur/4.b\#134#012c`,
		"new/5.\xe9\x7f \x1f": "new/5.\xe9\\#177 \\#037",
		"cur/6.tab\tx":        "cur/6.tab\tx",
		`a\#`:                 `a\#`,
		`a\#12x`:              `a\#12x`,
		`a\\#123`:             `a\\#134#123`,
		`a\#400`:              `a\#134#400`,
	} {
		if got := Escape(name); got != listed {
			t.Errorf("Escape(%q) = %q; want %q", name, got, listed)
		}
		if back, ok := Unescape(Escape(name)); !ok || back != name {
			t.Errorf("%q came back as %q, %v", name, back, ok)
		}
	}
}

func FuzzEscape(f *testing.F) {
	f.Add("cur/1.a\n\\#012")
	f.Fuzz(func(t *testing.T, name string) {
		listed := Escape(name)
		for _, c := range []byte(listed) {
			if c < 0x20 && c != '\t' {
				t.Fatalf("%q holds a control byte", listed)
			}
		}
		if back, ok := Unescape(listed); !ok || back != name {
			t.Fatalf("%q came back as %q, %v", name, back, ok)
		}
	})
}
