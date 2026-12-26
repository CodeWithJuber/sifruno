// Package rsynclist reads what rsync's --list-only prints. The account
// broker reads a home's listing with it, and the program that copies old
// mail a mailbox's.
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
