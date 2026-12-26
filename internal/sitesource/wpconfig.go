package sitesource

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// WPConfig is what a WordPress site's wp-config.php names for its
// database. Password is a credential: the caller keeps it in memory for
// the copy only and never logs, stores or answers it.
type WPConfig struct {
	Name, User, Password, Host, Prefix string
}

// ErrWPConfig means wp-config.php does not name its database in a form
// this reads; the person then types the database's details.
var ErrWPConfig = errors.New("wp-config.php does not name its database plainly")

// maxWPConfig bounds the file read.
const maxWPConfig = 256 << 10

var (
	wpDefine = regexp.MustCompile(`(?m)^\s*define\s*\(\s*['"](DB_NAME|DB_USER|DB_PASSWORD|DB_HOST)['"]\s*,\s*('(?:[^'\\]|\\.)*'|"(?:[^"\\$]|\\.)*")\s*\)\s*;`)
	// wpNamed are the database and user defines of any form, plain or not.
	wpNamed  = regexp.MustCompile(`(?i:define)\s*\(\s*['"](DB_NAME|DB_USER)['"]`)
	wpPrefix = regexp.MustCompile(`(?m)^\s*\$table_prefix\s*=\s*('(?:[^'\\]|\\.)*'|"(?:[^"\\$]|\\.)*")\s*;`)
)

// ParseWPConfig reads the four DB_ constants and the table prefix as plain
// PHP string literals. A value built from an expression, an environment
// variable or a constant is not read: ErrWPConfig. Each constant counts
// once, as PHP's define keeps the first: so the first DB_NAME and DB_USER
// define of the file must be a plain one, or a later one would be read for
// it.
func ParseWPConfig(data []byte) (WPConfig, error) {
	if len(data) > maxWPConfig {
		return WPConfig{}, ErrWPConfig
	}
	text := blankPHPComments(string(data))
	var c WPConfig
	seen := map[string]bool{}
	inString := stringsOf(text)
	named := map[string]int{}
	for _, m := range wpNamed.FindAllStringSubmatchIndex(text, -1) {
		constant := text[m[2]:m[3]]
		if _, ok := named[constant]; !ok && !inString[m[0]] && (m[0] == 0 || !isWordByte(text[m[0]-1])) {
			named[constant] = m[0]
		}
	}
	for _, x := range plainDefines(text, inString) {
		m := []string{text[x[0]:x[1]], text[x[2]:x[3]], text[x[4]:x[5]]}
		if first, ok := named[m[1]]; ok && !seen[m[1]] && first != defineAt(text, x) {
			return WPConfig{}, ErrWPConfig
		}
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		v := phpString(m[2])
		switch m[1] {
		case "DB_NAME":
			c.Name = v
		case "DB_USER":
			c.User = v
		case "DB_PASSWORD":
			c.Password = v
		case "DB_HOST":
			c.Host = v
		}
	}
	if m := wpPrefix.FindStringSubmatch(text); m != nil {
		c.Prefix = phpString(m[1])
	}
	if !seen["DB_NAME"] || !seen["DB_USER"] || !seen["DB_PASSWORD"] || c.Name == "" || c.User == "" {
		return WPConfig{}, ErrWPConfig
	}
	if !seen["DB_HOST"] {
		c.Host = "localhost"
	}
	return c, nil
}

// LocalDatabase says the site's database is on the same server, where the
// copy's dump runs: localhost, 127.0.0.1 or a local socket.
func (c WPConfig) LocalDatabase() bool {
	h := c.Host
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == ""
}

// NativeHash is the mysql_native_password hash of the site's password,
// "*" and 40 upper-case hex digits (SHA1 of SHA1), so the user is made here
// with the same password without the password leaving the caller.
func (c WPConfig) NativeHash() string {
	first := sha1.Sum([]byte(c.Password))
	second := sha1.Sum(first[:])
	return "*" + strings.ToUpper(hex.EncodeToString(second[:]))
}

// DatabaseSignInCommand signs in to the old server's own database, over
// its local socket, as the user and with the password SignInOptions
// writes on standard input, and prints the account the database took the
// sign-in for ("wpuser@localhost"). The password is never in an argument.
// The server's option files still say where the socket is, but root's own
// (~/.my.cnf, ~/.mylogin.cnf) are not read, so a saved sign-in of root's
// cannot take the user's place: HOME and MYSQL_TEST_LOGIN_FILE point
// nowhere, and the extra file, read after the server's, sets the user.
const DatabaseSignInCommand = "export HOME=/nonexistent MYSQL_TEST_LOGIN_FILE=/nonexistent; if [ -x /usr/bin/mariadb ]; then exec /usr/bin/mariadb" + signInArgs + "; else exec /usr/bin/mysql" + signInArgs + "; fi"

const signInArgs = " --defaults-extra-file=/dev/stdin --protocol=socket --host=localhost --batch --skip-column-names --raw --execute='SELECT CURRENT_USER()'"

// maxSignInPassword bounds the password SignInOptions writes: MySQL's
// option file reader takes lines of up to 4 KiB.
const maxSignInPassword = 1024

// SignInOptions is the option file DatabaseSignInCommand reads: the
// [client] group with the user and password wp-config.php gives, each in
// double quotes with \ and " escaped, which MariaDB's and MySQL's option
// file readers undo. A user name that is not letters, digits and _, or a
// password with a control character or longer than 1 KiB, has no such
// form: ErrWPConfig. The result holds the password; the caller clears it.
func (c WPConfig) SignInOptions() ([]byte, error) {
	if !wpName.MatchString(c.User) || len(c.Password) > maxSignInPassword {
		return nil, ErrWPConfig
	}
	for i := 0; i < len(c.Password); i++ {
		if b := c.Password[i]; b < 0x20 || b == 0x7f {
			return nil, ErrWPConfig
		}
	}
	// Room for every byte escaped, so append never copies the password.
	out := make([]byte, 0, 32+2*len(c.User)+2*len(c.Password))
	out = append(out, "[client]\n"...)
	out = appendOption(out, "user", c.User)
	return appendOption(out, "password", c.Password), nil
}

// appendOption writes one option file line, name="value", with \ and "
// in the value escaped.
func appendOption(out []byte, name, value string) []byte {
	out = append(out, name...)
	out = append(out, '=', '"')
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' || value[i] == '"' {
			out = append(out, '\\')
		}
		out = append(out, value[i])
	}
	return append(out, '"', '\n')
}

// SignedIn reads DatabaseSignInCommand's answer: the database took the
// sign-in for wp-config.php's own user at localhost, not an anonymous
// user or the same name at another host.
func (c WPConfig) SignedIn(out []byte) bool {
	return string(out) == c.User+"@localhost\n"
}

// phpString undoes a PHP literal's quoting: in single quotes only \' and
// \\; in double quotes the usual escapes (a $ was refused by the pattern).
func phpString(lit string) string {
	q, body := lit[0], lit[1:len(lit)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' || i+1 == len(body) {
			b.WriteByte(c)
			continue
		}
		n := body[i+1]
		switch {
		case n == '\\' || n == byte(q):
			b.WriteByte(n)
			i++
		case q == '"' && n == 'n':
			b.WriteByte('\n')
			i++
		case q == '"' && n == 't':
			b.WriteByte('\t')
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// plainDefines are wpDefine's matches that are PHP, not the text of a
// string or a heredoc.
func plainDefines(text string, inString []bool) [][]int {
	return slices.DeleteFunc(wpDefine.FindAllStringSubmatchIndex(text, -1), func(m []int) bool { return inString[defineAt(text, m)] })
}

// defineAt is where the word define of one of wpDefine's matches starts.
func defineAt(text string, m []int) int { return m[0] + strings.Index(text[m[0]:m[1]], "define") }

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

var heredoc = regexp.MustCompile(`^<<<[ \t]*["']?([A-Za-z_][A-Za-z0-9_]*)["']?\r?\n`)

// heredocEnd is where the heredoc or nowdoc that starts at s[i:] ends, after
// its closing word, or -1 when none starts there. One that is not closed
// runs to the end.
func heredocEnd(s string, i int) int {
	m := heredoc.FindStringSubmatch(s[i:])
	if m == nil {
		return -1
	}
	for at := i + len(m[0]); at < len(s); {
		line, _, _ := strings.Cut(s[at:], "\n")
		rest, ok := strings.CutPrefix(strings.TrimLeft(line, " \t"), m[1])
		if ok && (rest == "" || !isWordByte(rest[0])) {
			return at + len(line) - len(rest)
		}
		at += len(line) + 1
	}
	return len(s)
}

// stringsOf marks the bytes of text, its comments blanked, that are inside a
// string literal or a heredoc.
func stringsOf(text string) []bool {
	in := make([]bool, len(text))
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\'', '"':
			j := i + 1
			for ; j < len(text) && text[j] != c; j++ {
				in[j] = true
				if text[j] == '\\' && j+1 < len(text) {
					j++
					in[j] = true
				}
			}
			i = j
		case '<':
			if end := heredocEnd(text, i); end >= 0 {
				for j := i + 3; j < end; j++ {
					in[j] = true
				}
				i = end - 1
			}
		}
	}
	return in
}

// blankPHPComments turns // and # line comments and /* */ blocks outside
// string literals into spaces, keeping every other byte where it is, so a
// commented-out define is not read and a match's offsets are the file's.
// An unclosed block blanks the rest of the file.
func blankPHPComments(s string) string {
	b := []byte(s)
	blank := func(from, to int) {
		for k := from; k < to; k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '<' && heredocEnd(s, i) >= 0:
			// Its text holds no comments, and its quotes open no string.
			i = heredocEnd(s, i) - 1
		case c == '\'' || c == '"':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			i = min(j, len(s)-1)
		case c == '#' || (c == '/' && i+1 < len(s) && s[i+1] == '/'):
			j := i
			for j < len(s) && s[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				blank(i, len(s))
				return string(b)
			}
			blank(i, i+2+end+2)
			i += 2 + end + 1
		}
	}
	return string(b)
}

// wpName is a database or user name this server writes into wp-config.php.
var wpName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// RewriteWPConfig points wp-config.php at the database here: the string
// literal of the first DB_NAME, DB_USER and DB_HOST define (the ones PHP
// keeps) becomes 'name', 'user' and 'localhost', and nothing else in the
// file changes. The password stays: the user here has the same one. A file
// ParseWPConfig does not read is ErrWPConfig and is not changed.
func RewriteWPConfig(data []byte, name, user string) ([]byte, error) {
	if !wpName.MatchString(name) || !wpName.MatchString(user) {
		return nil, ErrWPConfig
	}
	if _, err := ParseWPConfig(data); err != nil {
		return nil, err
	}
	text := blankPHPComments(string(data))
	values := map[string]string{"DB_NAME": name, "DB_USER": user, "DB_HOST": "localhost"}
	type change struct {
		from, to int
		value    string
	}
	var changes []change
	seen := map[string]bool{}
	for _, m := range plainDefines(text, stringsOf(text)) {
		constant := text[m[2]:m[3]]
		if seen[constant] {
			continue
		}
		seen[constant] = true
		if v, ok := values[constant]; ok {
			changes = append(changes, change{m[4], m[5], "'" + v + "'"})
		}
	}
	out := make([]byte, 0, len(data)+64)
	last := 0
	for _, c := range changes {
		out = append(out, data[last:c.from]...)
		out = append(out, c.value...)
		last = c.to
	}
	out = append(out, data[last:]...)
	return out, nil
}
