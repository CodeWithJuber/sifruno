package sitesource

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// WPConfigCopy is what the wp-config.php of a test copy says in place of its
// website's. Password is a credential of the copy's own new database user.
type WPConfigCopy struct {
	Name, User, Password, Host string
	// Domains are the names the website answers on, lower case; URL is the
	// copy's address, "https://test.example.com".
	Domains []string
	URL     string
	// Home and CopyHome are the two home folders, without a slash at the end.
	Home, CopyHome string
	// Closed answers every visitor 503, while the copy is being made. WP-CLI
	// gets past it.
	Closed bool
}

// wpSalts are the constants WordPress signs its cookies and links with.
var wpSalts = []string{"AUTH_KEY", "SECURE_AUTH_KEY", "LOGGED_IN_KEY", "NONCE_KEY", "AUTH_SALT", "SECURE_AUTH_SALT", "LOGGED_IN_SALT", "NONCE_SALT"}

// wpCacheSalt keeps the entries of two websites in one object cache apart. It
// is set only where the website sets it.
const wpCacheSalt = "WP_CACHE_KEY_SALT"

const wpNoCron = "DISABLE_WP_CRON"

// WPConfigClosed is a whole wp-config.php that answers every visitor 503. It
// is the copy's first file: without one, WordPress shows whoever comes first
// its setup page.
var WPConfigClosed = []byte("<?php\n" + wpClosed + "exit;\n")

// wpClosed comes before WordPress loads. WP-CLI sets WP_CLI before it reads
// wp-config.php.
const wpClosed = `if ( ! defined( 'WP_CLI' ) ) {
	http_response_code( 503 );
	header( 'Retry-After: 300' );
	header( 'Content-Type: text/plain; charset=utf-8' );
	exit( 'This test copy is still being made. Try again in a few minutes.' );
}
`

// wpFilling is the same for a website whose test copy is being put live.
const wpFilling = `if ( ! defined( 'WP_CLI' ) ) {
	http_response_code( 503 );
	header( 'Retry-After: 300' );
	header( 'Content-Type: text/plain; charset=utf-8' );
	exit( 'This website is being updated. Try again in a few minutes.' );
}
`

// WPConfigFilling is a whole wp-config.php that says so: it stands in while a
// backup of the website is put back.
var WPConfigFilling = []byte("<?php\n" + wpFilling + "exit;\n")

// WPConfigIsFilling: every visitor of a website with this wp-config.php gets
// that 503.
func WPConfigIsFilling(data []byte) bool {
	return bytes.Contains(data, []byte(wpFilling))
}

// CloseWPConfig is a website's own wp-config.php that answers every visitor 503
// before WordPress loads, and changes nothing else. WP-CLI gets past it.
func CloseWPConfig(data []byte) ([]byte, error) {
	old, err := ParseWPConfig(data)
	if err != nil {
		return nil, err
	}
	top := wpTop(blankPHPComments(string(data)))
	if top < 0 {
		return nil, ErrWPConfig
	}
	closed := slices.Concat(data[:top], []byte("\n"+wpFilling), data[top:])
	if now, err := ParseWPConfig(closed); err != nil || now != old {
		return nil, ErrWPConfig
	}
	return closed, nil
}

// wpNoTimedJobs comes before WordPress loads too. wp-cron.php sets DOING_CRON
// and then reads wp-config.php, so a visit to its address runs nothing.
const wpNoTimedJobs = `// A test copy runs none of its website's timed jobs: both would send the same mail.
if ( defined( 'DOING_CRON' ) && ! defined( 'WP_CLI' ) ) {
	exit;
}
`

// CopyWPConfig is the website's wp-config.php for its test copy: another
// database, new keys and salts, no timed jobs, and the copy's address and home
// where the code names the website's. Nothing else changes.
//
// Every value it sets is replaced wherever the code sets it, in each branch of
// an if, so none of the website's stays: PHP keeps the first define, and a
// second one warns. A constant that is set by more than a plain value is
// ErrWPConfig, as is a file that does not read back with the new values. The
// website's database password goes from comments too.
func CopyWPConfig(data []byte, c WPConfigCopy) ([]byte, error) {
	old, err := ParseWPConfig(data)
	if err != nil {
		return nil, err
	}
	if !wpName.MatchString(c.Name) || !wpName.MatchString(c.User) || c.Password == "" || c.Host == "" || c.URL == "" || c.Home == "" || c.CopyHome == "" {
		return nil, errors.New("the copy's own settings are incomplete")
	}
	values := map[string]string{"DB_NAME": phpQuote(c.Name), "DB_USER": phpQuote(c.User), "DB_PASSWORD": phpQuote(c.Password), "DB_HOST": phpQuote(c.Host), wpNoCron: "true"}
	for _, name := range append(slices.Clone(wpSalts), wpCacheSalt) {
		salt, err := newSalt()
		if err != nil {
			return nil, err
		}
		values[name] = phpQuote(salt)
	}

	text := blankPHPComments(string(data))
	inString := stringsOf(text)
	type change struct {
		from, to int
		value    string
	}
	var changes []change
	set := map[string]bool{}
	for _, d := range wpDefined(text, inString) {
		value, ours := values[d.name]
		if !ours {
			continue
		}
		if !d.plain {
			return nil, ErrWPConfig
		}
		set[d.name] = true
		changes = append(changes, change{d.from, d.to, value})
	}
	replaced := func(from int) bool {
		return slices.ContainsFunc(changes, func(c change) bool { return from >= c.from && from < c.to })
	}
	domain := c.URL[strings.Index(c.URL, "//")+2:]
	for _, span := range phpLiterals(text) {
		if replaced(span[0]) {
			continue
		}
		body := text[span[0]+1 : span[1]-1]
		next := copyAddresses(body, c.Domains, c.URL)
		next = copyPath(next, c.Home, c.CopyHome)
		if cookieDomain(text, inString, span[0]) && slices.Contains(c.Domains, strings.TrimPrefix(strings.ToLower(body), ".")) {
			next = domain
		}
		if next != body {
			changes = append(changes, change{span[0] + 1, span[1] - 1, next})
		}
	}
	slices.SortFunc(changes, func(a, b change) int { return a.from - b.from })

	top := wpTop(text)
	if top < 0 {
		return nil, ErrWPConfig
	}
	var first strings.Builder
	first.WriteString("\n")
	if c.Closed {
		first.WriteString(wpClosed)
	}
	first.WriteString(wpNoTimedJobs)
	for _, name := range append(slices.Clone(wpSalts), wpNoCron, "DB_HOST") {
		if !set[name] {
			first.WriteString("define( '" + name + "', " + values[name] + " );\n")
		}
	}

	var out bytes.Buffer
	last := 0
	put := func(to int) {
		out.Write(data[last:to])
		last = to
	}
	put(top)
	out.WriteString(first.String())
	for _, c := range changes {
		if c.from < last {
			return nil, ErrWPConfig
		}
		put(c.from)
		out.WriteString(c.value)
		last = c.to
	}
	put(len(data))

	done := out.Bytes()
	// Long enough not to be a word of the file's own.
	if len(old.Password) >= 6 {
		done = bytes.ReplaceAll(done, []byte(old.Password), []byte("removed"))
	}
	now, err := ParseWPConfig(done)
	if err != nil || now.Name != c.Name || now.User != c.User || now.Password != c.Password || now.Host != c.Host || now.Prefix != old.Prefix {
		return nil, ErrWPConfig
	}
	return done, nil
}

// wpSetting is one define of the code. plain: from and to are its value, a
// plain literal, a number, true, false or null, and nothing else is in it.
type wpSetting struct {
	name     string
	plain    bool
	from, to int
}

var (
	wpAnyDefine  = regexp.MustCompile(`(?i:\bdefine)\s*\(\s*['"]([A-Za-z_][A-Za-z0-9_]*)['"]\s*,\s*`)
	wpPlainValue = regexp.MustCompile(`^('(?:[^'\\]|\\.)*'|"(?:[^"\\$]|\\.)*"|(?i:true|false|null)|-?[0-9]+)\s*(?:,\s*(?i:true|false)\s*)?\)`)
)

// wpDefined lists the defines of text, whose comments are blanked.
func wpDefined(text string, inString []bool) []wpSetting {
	var out []wpSetting
	for _, m := range wpAnyDefine.FindAllStringSubmatchIndex(text, -1) {
		if inString[m[0]] {
			continue
		}
		d := wpSetting{name: text[m[2]:m[3]]}
		if v := wpPlainValue.FindStringSubmatchIndex(text[m[1]:]); v != nil {
			d.plain, d.from, d.to = true, m[1]+v[2], m[1]+v[3]
		}
		out = append(out, d)
	}
	return out
}

// cookieDomain reports whether the literal at is COOKIE_DOMAIN's whole value.
func cookieDomain(text string, inString []bool, at int) bool {
	return slices.ContainsFunc(wpDefined(text, inString), func(d wpSetting) bool { return d.name == "COOKIE_DOMAIN" && d.plain && d.from == at })
}

// phpLiterals are the quoted strings of text, whose comments are blanked, with
// their quotes.
func phpLiterals(text string) [][2]int {
	var out [][2]int
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '\'', '"':
			j := i + 1
			for ; j < len(text) && text[j] != c; j++ {
				if text[j] == '\\' {
					j++
				}
			}
			if j >= len(text) {
				return out
			}
			out = append(out, [2]int{i, j + 1})
			i = j
		case '<':
			if end := heredocEnd(text, i); end >= 0 {
				i = end - 1
			}
		}
	}
	return out
}

// wpTop is where the code starts: after <?php, and after a declare, which
// must stay the first statement. -1 without one.
func wpTop(text string) int {
	at := strings.Index(text, "<?php")
	if at < 0 {
		return -1
	}
	at += len("<?php")
	rest := text[at:]
	if word := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(word, "declare") {
		end := strings.IndexByte(rest, ';')
		if end < 0 {
			return -1
		}
		at += end + 1
	}
	return at
}

// copyAddresses puts the copy's address where text has one of the website's,
// with http, https or neither before it.
func copyAddresses(text string, domains []string, url string) string {
	host := url[strings.Index(url, "//"):]
	for _, d := range domains {
		for _, from := range []string{"https://", "http://", "//"} {
			to := url
			if from == "//" {
				to = host
			}
			text = replaceName(text, from+d, to)
		}
	}
	return text
}

// replaceName replaces from where the name it ends with ends too: example.com
// is not in example.com.au, and not in example.community. Only ASCII letters
// match in either case, as in a domain: the index found in the folded text is
// an index of text itself, whose other bytes stay as they are.
func replaceName(text, from, to string) string {
	var out strings.Builder
	from = foldASCII(from)
	for {
		at := strings.Index(foldASCII(text), from)
		if at < 0 {
			out.WriteString(text)
			return out.String()
		}
		end := at + len(from)
		goesOn := end < len(text) && (isWordByte(text[end]) || text[end] == '-' || text[end] == '.' && end+1 < len(text) && isWordByte(text[end+1]))
		out.WriteString(text[:at])
		if goesOn {
			out.WriteString(text[at:end])
		} else {
			out.WriteString(to)
		}
		text = text[end:]
	}
}

// foldASCII is s with A to Z in lower case, and every other byte, so every
// index, the same. It goes byte by byte, unlike asciiLower: a text that is not
// UTF-8 keeps its length too.
func foldASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// copyPath puts the copy's home where text names the website's.
func copyPath(text, from, to string) string {
	var out strings.Builder
	for {
		at := strings.Index(text, from)
		if at < 0 {
			out.WriteString(text)
			return out.String()
		}
		end := at + len(from)
		out.WriteString(text[:at])
		if end == len(text) || text[end] == '/' {
			out.WriteString(to)
		} else {
			out.WriteString(from)
		}
		text = text[end:]
	}
}

// CopySitePaths is a small text file of a website with its home's path changed
// to the copy's.
func CopySitePaths(data []byte, home, copyHome string) []byte {
	return []byte(copyPath(string(data), home, copyHome))
}

// notHost is a rewrite condition that holds for every host, or for pages of
// every host, but the named one; onHost one that holds for the named host.
var (
	notHost = regexp.MustCompile(`(?i)^\s*RewriteCond\s+"?%\{(?:HTTP_HOST|SERVER_NAME|HTTP_REFERER)\}"?\s+"?!`)
	onHost  = regexp.MustCompile(`(?i)^\s*RewriteCond\s+"?%\{(?:HTTP_HOST|SERVER_NAME)\}"?\s+"?([^!"\s][^"\s]*)`)
)

// CopyHtaccess is a website's .htaccess for its test copy, at host. Without a
// change "on every host but www.example.com, go to https://www.example.com"
// sends the copy's visitors to the website, and "no pictures for pages of
// another host" leaves the copy without pictures: so those conditions and every
// address name the copy. "On example.com, go to www.example.com" stays: it does
// nothing on the copy, and would go in circles there with the copy's name.
// both says that such a condition takes in the copy's host too.
func CopyHtaccess(data []byte, domains []string, host string) (out []byte, both bool) {
	lines := strings.SplitAfter(string(data), "\n")
	for i, line := range lines {
		switch on := onHost.FindStringSubmatch(line); {
		case strings.HasPrefix(strings.TrimSpace(line), "#"):
		case notHost.MatchString(line):
			for _, d := range domains {
				next := replaceHost(line, regexp.QuoteMeta(d), regexp.QuoteMeta(host))
				if next == line {
					next = replaceHost(line, d, regexp.QuoteMeta(host))
				}
				if next != line {
					lines[i] = next
					break
				}
			}
		case on != nil:
			if NamesSite(line, domains) {
				pattern, err := regexp.Compile("(?i)" + on[1])
				both = both || err != nil || pattern.MatchString(host)
			}
		default:
			for _, d := range domains {
				for _, scheme := range []string{"https://", "http://"} {
					lines[i] = replaceName(lines[i], scheme+d, scheme+host)
				}
			}
		}
	}
	return []byte(strings.Join(lines, "")), both
}

// NamesSite reports whether text names one of the domains, its dots written
// plainly or, as in a rewrite rule, escaped.
func NamesSite(text string, domains []string) bool {
	text = strings.ReplaceAll(strings.ToLower(text), `\.`, ".")
	return slices.ContainsFunc(domains, func(d string) bool { return strings.Contains(text, d) })
}

// replaceHost replaces from, in any case, everywhere in line.
func replaceHost(line, from, to string) string {
	return regexp.MustCompile("(?i)"+regexp.QuoteMeta(from)).ReplaceAllLiteralString(line, to)
}

// WPConfigMultisite reports whether the code sets MULTISITE to true.
func WPConfigMultisite(data []byte) bool {
	text := blankPHPComments(string(data))
	return slices.ContainsFunc(wpDefined(text, stringsOf(text)), func(d wpSetting) bool {
		return d.name == "MULTISITE" && d.plain && !slices.Contains([]string{"false", "0", "null", "''", `""`}, strings.ToLower(text[d.from:d.to]))
	})
}

func phpQuote(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}

// newSalt is 64 characters from crypto/rand that need no quoting in PHP.
func newSalt() (string, error) {
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
