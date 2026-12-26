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
