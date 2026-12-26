// Package rsynclist reads what rsync's --list-only prints. The account
// broker reads a home's listing with it, and the program that copies old
// mail a mailbox's. For a mailbox that lies on this server the broker writes
// such a listing itself (Escape).
package rsynclist

import (
	"strconv"
	"strings"
)

// Unescape undoes rsync's escapes in a listed name or link text: "\#" and
// three octal digits is that byte. rsync escapes a backslash that "#" and
// three digits follow (as "\#134"), so "\#" and three digits is always an
// escape, and one that is no byte is not rsync's; a "\#" that no three
// digits follow is the name's own.
func Unescape(s string) (string, bool) {
	if !strings.Contains(s, `\#`) {
		return s, true
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+4 >= len(s) || s[i+1] != '#' || !digit(s[i+2]) || !digit(s[i+3]) || !digit(s[i+4]) {
			b.WriteByte(s[i])
			continue
		}
		c, err := strconv.ParseUint(s[i+2:i+5], 8, 8)
		if err != nil {
			return "", false
		}
		b.WriteByte(byte(c))
		i += 4
	}
	return b.String(), true
}

// Escape writes a name as rsync lists it, so that Unescape gives it back: a
// control byte other than a tab is "\#" and three octal digits, and so is a
// backslash that "#" and three digits follow.
func Escape(s string) string {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		escape := s[i] == '\\' && i+4 < len(s) && s[i+1] == '#' && digit(s[i+2]) && digit(s[i+3]) && digit(s[i+4])
		if (s[i] >= 0x20 || s[i] == '\t') && s[i] != 0x7f && !escape {
			b.WriteByte(s[i])
			continue
		}
		b.WriteString(`\#`)
		b.Write([]byte{'0' + s[i]>>6, '0' + s[i]>>3&7, '0' + s[i]&7})
	}
	return b.String()
}
