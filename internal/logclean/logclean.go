// Package logclean takes out of a website's log lines what must not leave
// the server with them: passwords, keys, tokens, cookies, salts, connection
// strings, query strings, email addresses, visitors' addresses, and the
// website's own user name and domain. AI help (internal/aihelp) sends only
// what comes out of here. An admin reads it first, except for the websites
// where an admin let AI help raise PHP limits by itself: there nobody does.
//
// It errs on the side of taking too much: a line that loses a harmless word
// still explains an error, a password that stays cannot be taken back. It
// cannot be complete: a log holds any text a program or a visitor put there,
// and the panel says so beside the text.
package logclean

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Names are the website's own names to take out.
type Names struct {
	User    string
	Domains []string
}

const (
	// MaxLines and MaxBytes bound an excerpt: the newest whole lines.
	MaxLines = 100
	MaxBytes = 12 << 10
	// A longer line is left out before it is read: it could not be kept.
	maxLineBytes = MaxBytes
)

// The words put in place of what was taken out. While a line is worked on
// they stand as one private-use rune each, so that a later rule (the user
// name may be "user" or "domain") cannot change them.
const (
	markRemoved = "\ue000"
	markUser    = "\ue001"
	markDomain  = "\ue002"
	markEmail   = "\ue003"
	markQuery   = "\ue004"
	markText    = "\ue005"
	// visitor N is markVisitor followed by the number and markEnd.
	markVisitor = "\ue006"
	markEnd     = "\ue007"
)

var written = strings.NewReplacer(markRemoved, "[removed]", markUser, "[user]", markDomain, "[domain]", markEmail, "[email]",
	markQuery, "[query]", markText, "[query text]", markVisitor, "[visitor ", markEnd, "]")

// Excerpt is the newest lines, cleaned, that fit MaxLines and MaxBytes
// (their line breaks counted), oldest first.
func Excerpt(lines []string, names Names) []string {
	cleaned := Lines(lines, names)
	size, from := 0, len(cleaned)
	for from > 0 && len(cleaned)-from < MaxLines && size+len(cleaned[from-1])+1 <= MaxBytes {
		from--
		size += len(cleaned[from]) + 1
	}
	return cleaned[from:]
}

// Lines cleans each line. Empty lines and lines too long to send are left
// out, so the result may be shorter. The same address gets the same name in
// all of them, numbered in the order it appears.
func Lines(lines []string, names Names) []string {
	c := cleaner{visitors: map[netip.Addr]int{}}
	c.names(names)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if len(line) > maxLineBytes {
			// A key block that starts or ends here still counts.
			c.pemState(line)
			continue
		}
		if line = strings.TrimSpace(c.line(line)); line != "" && len(line) < MaxBytes {
			out = append(out, line)
		}
	}
	return out
}

type cleaner struct {
	visitors map[netip.Addr]int
	user     *regexp.Regexp
	domains  []*regexp.Regexp
	inKey    bool
}

func (c *cleaner) names(n Names) {
	if u := strings.TrimSpace(n.User); u != "" {
		pattern := `(?i)` + regexp.QuoteMeta(u)
		// A very short name is inside ordinary words; only a whole one is it.
		if len(u) < 4 {
			pattern = `(?i)\b` + regexp.QuoteMeta(u) + `\b`
		}
		c.user = regexp.MustCompile(pattern)
	}
	domains := slices.Clone(n.Domains)
	// The longest first: shop.example.com before example.com.
	slices.SortFunc(domains, func(a, b string) int { return len(b) - len(a) })
	for _, d := range domains {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "www.")
		if d != "" {
			c.domains = append(c.domains, regexp.MustCompile(`(?i)(?:www\.)?`+regexp.QuoteMeta(d)))
		}
	}
}

// plain makes a line one line of printable text: no control or formatting
// characters, and none of the runes used as marks.
func plain(s string) string {
	s = strings.ToValidUTF8(s, "?")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029':
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r):
			return -1
		}
		return r
	}, s)
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-*`)

	// A header that carries a credential: the rest of the line goes.
	headers  = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization|set-cookie2?|cookie|x-api-key|x-auth-token|x-csrf-token|x-xsrf-token|x-wp-nonce|php_auth_pw|http_cookie|http_authorization)\b(["']?\]?\s*(?:=>|:|=)\s*)\S.*`)
	smtpAuth = regexp.MustCompile(`(?i)\b(auth\s+(?:plain|login|cram-md5|xoauth2)\s+)[A-Za-z0-9+/=]{4,}`)
	bearer   = regexp.MustCompile(`(?i)\b(bearer|basic|digest)(\s+)[A-Za-z0-9._~+/=-]{6,}`)

	// scheme://user:password@host, and user:password@tcp(host) as Go and
	// some tools write it. A password may hold a slash or an @ of its own, so
	// after user: it goes on to the last @.
	urlUser  = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)(?:[^\s"'/:@]*:[^\s"']*|[^/\s"']*)@`)
	bareUser = regexp.MustCompile(`[^\s:/"'@()=]+:[^\s/"'@]*@(tcp|unix)\(`)

	// Keys and hashes with a shape of their own.
	shapes = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]*)?` +
		`|\b(?:sk|pk|rk)[-_](?:live|test|proj|ant)?[-_]?[A-Za-z0-9_*-]{8,}` +
		`|\b(?:AKIA|ASIA)[0-9A-Z]{12,}` +
		`|\bgh[pousr]_[A-Za-z0-9]{16,}|\bgithub_pat_[A-Za-z0-9_]{16,}` +
		`|\bwhsec_[A-Za-z0-9+/=]{8,}` +
		`|\bxox[abprs]-[A-Za-z0-9-]{8,}` +
		`|\bAIza[A-Za-z0-9_-]{20,}` +
		`|\bSG\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}|\bglpat-[A-Za-z0-9_-]{8,}|\bshp(?:at|ca|pa|ss)_[A-Za-z0-9]{8,}` +
		`|\$(?:2[abxy]|1|5|6|P|H|S|wp|argon2[a-z]*|y)\$[^\s'"]+`)

	// SQL carries the rows' own data.
	sqlNear      = regexp.MustCompile(`(?i)\b(near\s+)'.*'(\s+at line \d+)`)
	sqlNearOpen  = regexp.MustCompile(`(?i)(right syntax to use near\s+)'[^\x{e005}].*`)
	sqlValue     = regexp.MustCompile(`(?i)\b(duplicate entry\s+|incorrect [a-z ]+ value:\s*|truncated incorrect [a-z ]+ value:\s*)'.*?'(\s|$)`)
	sqlStatement = regexp.MustCompile(`(?i)\bfor query\b|\bSELECT\b.+\bFROM\b|\bINSERT\s+(?:IGNORE\s+)?INTO\b|\bUPDATE\b.+\bSET\b|\bDELETE\s+FROM\b|\bREPLACE\s+INTO\b|\bCREATE\s+USER\b|\bGRANT\b.+\bTO\b|\bSET\s+PASSWORD\b`)
	identified   = regexp.MustCompile(`(?i)\bidentified\s+(?:with\s+\S+\s+)?(?:by|as)\s+(?:password\s+)?`)

	// A parse error quotes the code it choked on, which in wp-config.php is a
	// password or a salt.
	parseError = regexp.MustCompile(`(?i)\b(?:parse|syntax) error\b`)
	// In a file of settings a name PHP does not know is one as well: a
	// password without its quotes, or the part after a $ in one with double
	// quotes. Elsewhere it is the function or variable to look for, and stays.
	settingsFile = regexp.MustCompile(`(?i)\bin\s+/\S*(?:config|settings|env|local|parameters|database)[A-Za-z0-9_.-]*\.php\b`)
	unknownName  = regexp.MustCompile(`(?i)\b(undefined (?:constant|variable|function|method|index|offset|property|array key):?\s+)\S+`)

	// Secrets typed on a command line that a log repeats.
	mysqlP   = regexp.MustCompile(`(?i)(\b(?:mysql|mysqldump|mariadb|mariadb-dump|mysqladmin)\b.*?\s-p)[^\s]+`)
	userFlag = regexp.MustCompile(`(\s(?:-u|--user|--proxy-user)[\s=]+)[^\s'"]*:[^\s'"]+`)

	// A name that holds a secret, then what gives it a value.
	secretName = regexp.MustCompile(`(?i)(?:[A-Za-z0-9_-]*(?:passw(?:or)?[dt]|passwd|passphrase|kennwort|mot de passe|contrase(?:ñ|n)a|senha|pwd|secret|token|api[ _-]?key|apikey|private[ _-]?key|access[ _-]?key|_key|-key|salt|nonce|sess(?:ion)?[_-]?id|sessid|cookie|credentials?|authorization|signature)[A-Za-z0-9_-]*|[A-Za-z0-9_-]*pass\b|\b(?:key|auth|sig|otp|pin|pw)\b)` +
		`(?:(?:\\*["'])?\]?\s*(?:=>|==|=|:|,)\s*|\s+(?:is|was)\s+|\s+(?:provided\s*:\s*))` +
		// Without a sign between: only after a word that is never a label.
		`|[A-Za-z0-9_-]*(?:passw(?:or)?d|passwd|passphrase|pwd|secret|token)[A-Za-z0-9_-]*\s+["']`)
	// "with password hunter2": a word with a digit in it is no ordinary one.
	saidSecret = regexp.MustCompile(`(?i)\b(passw(?:or)?d|passwd|passphrase|pwd|secret|token)(\s+)[^\s"'\x{e000}-\x{e007}]*\d[^\s"']*`)
	// "Password for admin set to opensesame".
	setSecret = regexp.MustCompile(`(?i)\b(passw(?:or)?d|passwd|passphrase|pwd|secret|token)(\b.{0,60}?\b(?:set|changed|reset) to\s+)\S+`)
	location  = regexp.MustCompile(`\s+in\s+/\S+\.php(?::\d+|\s+on line\s+\d+)?\s*$`)

	queryString = regexp.MustCompile(`([A-Za-z0-9_/.%~\x{e000}-\x{e007}-])\?[^\s"'<>,)]+`)

	email = regexp.MustCompile(`[^\s<>"'()\[\]{},;:=/\\|]+(?:@|%40)(?:[\p{L}\p{N}_-]+\.)+(?:xn--[A-Za-z0-9-]+|\p{L}{2,})`)

	ipv4 = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	ipv6 = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]*:[0-9A-Fa-f]*(?:\.\d{1,3}){0,3}`)

	phone = regexp.MustCompile(`\+\d[\d ().-]{6,}\d`)
	// A payment card's digits, in groups or not.
	card = regexp.MustCompile(`\b\d(?:[ -]?\d){14,18}\b`)

	longRun = regexp.MustCompile(`[A-Za-z0-9+_=-]{24,}`)
	// Base64 may hold slashes, as an AWS secret key does. So does a path,
	// which says where the error is: one from a folder of the system stays.
	slashRun   = regexp.MustCompile(`[A-Za-z0-9+/=]{32,}`)
	systemPath = regexp.MustCompile(`^/(?:home|usr|var|opt|tmp|etc|srv)/`)
)

// pemState follows a private key printed over several lines.
func (c *cleaner) pemState(line string) {
	begin, end := keyBegin.FindAllStringIndex(line, -1), keyEnd.FindAllStringIndex(line, -1)
	switch {
	case len(begin) > 0 && (len(end) == 0 || end[len(end)-1][0] < begin[len(begin)-1][0]):
		c.inKey = true
	case len(end) > 0:
		c.inKey = false
	}
}

func (c *cleaner) line(s string) string {
	s = plain(s)
	// A private key: nothing from its first line to its last.
	if c.inKey {
		at := keyEnd.FindStringIndex(s)
		c.pemState(s)
		if at == nil {
			return written.Replace(markRemoved)
		}
		s = markRemoved + s[at[1]:]
	}
	if at := keyBegin.FindStringIndex(s); at != nil {
		c.pemState(s)
		s = s[:at[0]] + markRemoved
	}

	s = headers.ReplaceAllString(s, "${1}${2}"+markRemoved)
	s = smtpAuth.ReplaceAllString(s, "${1}"+markRemoved)
	s = bearer.ReplaceAllString(s, "${1}${2}"+markRemoved)
	s = urlUser.ReplaceAllString(s, "${1}"+markRemoved+"@")
	// Before the rules for named values, which would take the line's end too.
	s = queryString.ReplaceAllString(s, "${1}?"+markQuery)
	s = bareUser.ReplaceAllString(s, markRemoved+"@${1}(")
	s = shapes.ReplaceAllString(s, markRemoved)

	s = sqlNear.ReplaceAllString(s, "${1}'"+markText+"'${2}")
	s = sqlNearOpen.ReplaceAllString(s, "${1}'"+markText+"'")
	s = sqlValue.ReplaceAllString(s, "${1}'"+markRemoved+"'${2}")
	if at := identified.FindStringIndex(s); at != nil {
		s = s[:at[1]] + markRemoved
	}
	if parseError.MatchString(s) {
		s = quotedOut(s, 0, 2)
	} else if at := sqlStatement.FindStringIndex(s); at != nil {
		s = quotedOut(s, at[0], 0)
	}
	if settingsFile.MatchString(s) && unknownName.MatchString(s) {
		s = quotedOut(unknownName.ReplaceAllString(s, "${1}"+markRemoved), 0, 0)
	}
	s = arguments(s)
	s = mysqlP.ReplaceAllString(s, "${1}"+markRemoved)
	s = userFlag.ReplaceAllString(s, "${1}"+markRemoved)
	s = secrets(s)
	s = saidSecret.ReplaceAllString(s, "${1}${2}"+markRemoved)
	s = setSecret.ReplaceAllString(s, "${1}${2}"+markRemoved)

	s = email.ReplaceAllString(s, markEmail)
	s = c.addresses(s, ipv6)
	s = c.addresses(s, ipv4)
	s = phone.ReplaceAllString(s, markRemoved)
	s = card.ReplaceAllString(s, markRemoved)
	s = slashRun.ReplaceAllStringFunc(s, func(run string) string {
		if !systemPath.MatchString(run) && strings.ContainsFunc(run, unicode.IsDigit) && strings.ContainsFunc(run, unicode.IsUpper) && strings.ContainsFunc(run, unicode.IsLower) {
			return markRemoved
		}
		return run
	})
	s = longRun.ReplaceAllStringFunc(s, func(run string) string {
		// A hash, a session id or a key has digits among its letters; a long
		// function or option name mostly has none.
		if strings.ContainsFunc(run, unicode.IsDigit) && strings.ContainsFunc(run, unicode.IsLetter) {
			return markRemoved
		}
		return run
	})
	for _, d := range c.domains {
		s = d.ReplaceAllString(s, markDomain)
	}
	if c.user != nil {
		s = c.user.ReplaceAllString(s, markUser)
	}
	return written.Replace(s)
}

// quotedEnd is where the quoted text that starts at s[i] ends, one past its
// closing quote, or -1 when it has none. A quote with a letter or a digit
// right after it closes nothing: it is inside a text nobody escaped.
func quotedEnd(s string, i int) int {
	quote := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case quote:
			if j+1 == len(s) || !wordByte(s[j+1]) {
				return j + 1
			}
		}
	}
	return -1
}

// argumentAfter is what follows an argument's closing quote: the end, the
// call's closing bracket, or a comma and another argument.
var argumentAfter = regexp.MustCompile(`^\s*(?:$|\)(?:$|[^A-Za-z0-9_])|,\s*(?:$|['"$\[\d\\-]|\.\.\.)|,\s+(?:[A-Z]|true\b|false\b|null\b|array\b|[a-z_]+: ))`)

// argumentEnd is quotedEnd for a function's argument in a stack trace. PHP
// prints it as it is, so a password may hold quotes and backslashes: it ends
// where an argument can end, or else at the line's last such quote.
func argumentEnd(s string, i int) int {
	last := -1
	for j := i + 1; j < len(s); j++ {
		if s[j] != s[i] {
			continue
		}
		last = j + 1
		if argumentAfter.MatchString(s[last:]) {
			return last
		}
	}
	return last
}

// opensQuote reports whether the quote at s[i] starts a text rather than
// being the apostrophe of a word such as "can't".
func opensQuote(s string, i int) bool {
	if s[i] != '\'' && s[i] != '"' && s[i] != '`' {
		return false
	}
	return !(s[i] == '\'' && i > 0 && i+1 < len(s) && letter(s[i-1]) && letter(s[i+1]))
}

func letter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// quotedOut takes out every quoted text from from on that is longer than
// keep bytes. A quote that is never closed takes the rest of the line.
func quotedOut(s string, from, keep int) string {
	var b strings.Builder
	b.WriteString(s[:from])
	for i := from; i < len(s); i++ {
		if !opensQuote(s, i) {
			b.WriteByte(s[i])
			continue
		}
		end := quotedEnd(s, i)
		if end < 0 {
			b.WriteByte(s[i])
			b.WriteString(markRemoved)
			return b.String()
		}
		if end-i-2 > keep {
			b.WriteByte(s[i])
			b.WriteString(markRemoved)
			b.WriteByte(s[i])
		} else {
			b.WriteString(s[i:end])
		}
		i = end - 1
	}
	return b.String()
}

var phpFile = regexp.MustCompile(`^[A-Za-z0-9_./-]+\.php$`)

// The name of a constant, as define's first argument.
var constant = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// arguments takes out the texts handed to a function, as a stack trace
// prints them: mysqli_connect('localhost', 'wp', 'the password'). A path to
// a PHP file stays, since it says where the error is.
func arguments(s string) string {
	var b strings.Builder
	depth := []bool{} // one per open bracket: whether it is a call's
	calls := 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '(':
			call := i > 0 && (letter(s[i-1]) || s[i-1] >= '0' && s[i-1] <= '9' || s[i-1] == '_' || s[i-1] == '}')
			depth = append(depth, call)
			if call {
				calls++
			}
		case s[i] == ')' && len(depth) > 0:
			if depth[len(depth)-1] {
				calls--
			}
			depth = depth[:len(depth)-1]
		case calls > 0 && opensQuote(s, i):
			end := argumentEnd(s, i)
			if end < 0 {
				b.WriteByte(s[i])
				b.WriteString(markRemoved)
				return b.String()
			}
			inner := s[i+1 : end-1]
			if phpFile.MatchString(inner) || strings.HasSuffix(s[:i], "define(") && constant.MatchString(inner) {
				b.WriteString(s[i:end])
			} else {
				b.WriteByte(s[i])
				b.WriteString(markRemoved)
				b.WriteByte(s[i])
			}
			i = end - 1
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// secrets takes out what follows a name such as DB_PASSWORD= or 'AUTH_KEY',.
// A quoted value goes to its closing quote; an unquoted one may hold spaces,
// so the rest of the line goes, but for "in /file.php on line 3".
func secrets(s string) string {
	var b strings.Builder
	for {
		at := secretName.FindStringIndex(s)
		if at == nil {
			b.WriteString(s)
			return b.String()
		}
		start := at[1]
		// The pattern may have taken the value's opening quote.
		if start > 0 && (s[start-1] == '"' || s[start-1] == '\'') && strings.TrimRight(s[at[0]:start-1], " \t") != s[at[0]:start-1] {
			start--
		}
		b.WriteString(s[:start])
		rest := s[start:]
		// "Cookie_Jar::get" is a class and its method, not a name and a value.
		if start > 0 && s[start-1] == ':' && strings.HasPrefix(rest, ":") {
			s = rest
			continue
		}
		switch {
		case rest == "":
			return b.String()
		case rest[0] == '"' || rest[0] == '\'' || rest[0] == '`':
			end := quotedEnd(rest, 0)
			if end < 0 {
				b.WriteByte(rest[0])
				b.WriteString(markRemoved)
				return b.String()
			}
			b.WriteByte(rest[0])
			if end > 2 {
				b.WriteString(markRemoved)
			}
			b.WriteByte(rest[0])
			s = rest[end:]
		case strings.HasPrefix(rest, "YES") || strings.HasPrefix(rest, "NO)"):
			// MariaDB's "(using password: YES)".
			s = rest
		case strings.HasPrefix(rest, markRemoved):
			s = rest
		default:
			b.WriteString(markRemoved)
			if at := location.FindStringIndex(rest); at != nil {
				s = rest[at[0]:]
				continue
			}
			return b.String()
		}
	}
}

// addresses names each internet address: the same address, the same name.
func (c *cleaner) addresses(s string, pattern *regexp.Regexp) string {
	var b strings.Builder
	last := 0
	for _, at := range pattern.FindAllStringIndex(s, -1) {
		found := s[at[0]:at[1]]
		// "Cache::add" and "12:30:00" are not addresses.
		if pattern == ipv6 && (at[0] > 0 && wordByte(s[at[0]-1]) || at[1] < len(s) && (wordByte(s[at[1]]) || s[at[1]] == '(') || !strings.ContainsFunc(found, unicode.IsDigit)) {
			continue
		}
		address, err := netip.ParseAddr(found)
		// A sentence's or a port's colon may follow.
		for err != nil && strings.HasSuffix(found, ":") {
			found = found[:len(found)-1]
			address, err = netip.ParseAddr(found)
		}
		if err != nil || address.IsUnspecified() {
			continue
		}
		address = address.Unmap()
		n, known := c.visitors[address]
		if !known {
			n = len(c.visitors) + 1
			c.visitors[address] = n
		}
		b.WriteString(s[last:at[0]])
		b.WriteString(markVisitor + strconv.Itoa(n) + markEnd)
		last = at[0] + len(found)
	}
	b.WriteString(s[last:])
	return b.String()
}

func wordByte(b byte) bool { return letter(b) || b >= '0' && b <= '9' || b == '_' }
