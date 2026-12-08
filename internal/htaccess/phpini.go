package htaccess

import (
	"slices"
	"strconv"
	"strings"
)

// PHP settings written as INI text: a document root's .user.ini, and
// nginx's fastcgi_param PHP_VALUE and PHP_ADMIN_VALUE. PHP-FPM reads all
// three (php-src sapi/fpm/fpm/fpm_main.c, PHP-8.3): init_request_info
// parses PHP_VALUE and then PHP_ADMIN_VALUE with zend_parse_ini_string and
// ZEND_INI_SCANNER_NORMAL, and sapi_cgi_activate, which runs later in
// php_request_startup, reads each .user.ini from the document root down to
// the script's folder with the same scanner and applies it at
// PHP_INI_PERDIR. So for one setting PHP_ADMIN_VALUE wins over PHP_VALUE,
// and a .user.ini wins over PHP_VALUE but not over PHP_ADMIN_VALUE, which
// locks the setting (PHPAdminValueSettings). Apache's mod_php reads none
// of them, so these carry only for a site whose PHP runs through PHP-FPM;
// the caller decides that (a cPanel move carries none of them).
//
// A setting carries by the root .htaccess's own rule (phpsettings.go): the
// same names, the same value shapes, into the same phpIniOverride. Only
// the INI form differs, as zend_ini_scanner.l and zend_ini_parser.y read
// it:
//
//   - "name = value" lines; ";" starts a comment, and a "#" line is no
//     setting PHP 7 or later knows, so it does nothing either way;
//   - a value in double or single quotes is taken as written, an unquoted
//     one ends at ";";
//   - unquoted true, on and yes read as "1"; false, off, no, none and null
//     as "" (PHP's ini booleans, any case);
//   - error_reporting may be a constant expression (E_ALL & ~E_NOTICE),
//     which PHP evaluates: the error constants, whole numbers, |, &, ^, ~,
//     ! and brackets, the binary operators of equal precedence from left
//     to right;
//   - names are matched exactly, as PHP looks them up, and a line in a
//     .user.ini's [PATH=...] or [HOST=...] section applied to that path or
//     host only. In nginx's PHP_VALUE and PHP_ADMIN_VALUE a section line
//     does nothing: fastcgi_ini_parser in sapi/fpm/fpm/fpm_main.c takes
//     classic entries only and drops a section with a log line, so the
//     lines after it applied to every request (seen on PHP-FPM 8.3.6:
//     memory_limit under [PATH=/nowhere] and under [HOST=other.example]
//     both reached a request for another path and host) and carry.
//
// A value that names another setting or an environment variable (${...})
// does not carry. auto_prepend_file and auto_append_file are warnings, not
// notes: the file they name, often a firewall, does not run on the copy.

// PHPINI is what a .user.ini, or nginx's PHP_VALUE and PHP_ADMIN_VALUE,
// set for the whole site: the settings this server carries, each once with
// its last line, in the order they first appear; each other setting line
// with why it does not move; and a warning for each file PHP ran before or
// after every script. AdminNotCarried are the lines of a PHP_ADMIN_VALUE
// that do not move, kept apart from NotCarried so that each names its own
// fastcgi_param; only PHPAdminValueSettings and PHPValueAndAdmin fill it.
type PHPINI struct {
	Settings        []PHPSetting
	NotCarried      []FileWarning
	AdminNotCarried []FileWarning
	Warnings        []FileWarning
}

// MaxININotCarried bounds the lines PHPINI names as not carried.
const MaxININotCarried = 64

// UserINISettings reads a document root's .user.ini, named file.
func UserINISettings(file string, data []byte) PHPINI {
	lines := strings.Split(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\n")
	return readPHPINI(file, lines, func(i int) int { return i + 1 }, "")
}

// PHPValueSettings reads the value of one fastcgi_param PHP_VALUE
// directive at line of file: one setting per line of the value. nginx puts
// its variables' values in for each request, so a line that names one
// ($document_root) does not carry.
func PHPValueSettings(file string, line int, value string) PHPINI {
	return readPHPINI(file, strings.Split(value, "\n"), func(int) int { return line }, "PHP_VALUE")
}

// PHPAdminValueSettings reads the value of one fastcgi_param
// PHP_ADMIN_VALUE directive at line of file as PHPValueSettings reads a
// PHP_VALUE, and marks each setting it carries locked (Admin). PHP-FPM
// reads both the same way (php-src PHP-8.3): init_request_info in
// sapi/fpm/fpm/fpm_main.c parses each with the same zend_parse_ini_string
// call and ZEND_INI_SCANNER_NORMAL, and fastcgi_ini_parser hands each
// entry to fpm_php_apply_defines_ex (sapi/fpm/fpm/fpm_php.c), PHP_VALUE's
// with ZEND_INI_USER and PHP_ADMIN_VALUE's with ZEND_INI_SYSTEM. That
// passes on to fpm_php_zend_ini_alter_master, which sets the value whatever
// the setting's lock and, for ZEND_INI_SYSTEM only, sets its modifiable to
// ZEND_INI_SYSTEM: the website's .user.ini, applied at PHP_INI_PERDIR, and
// its own ini_set then no longer change it (Zend/zend_ini.c
// zend_alter_ini_entry_ex refuses a mode the setting's modifiable lacks).
// The copy writes such a setting as php_admin_value or php_admin_flag,
// which locks it the same way. Its lines that do not carry are
// AdminNotCarried; its warnings say PHP_ADMIN_VALUE named the file.
func PHPAdminValueSettings(file string, line int, value string) PHPINI {
	out := readPHPINI(file, strings.Split(value, "\n"), func(int) int { return line }, "PHP_ADMIN_VALUE")
	for i := range out.Settings {
		out.Settings[i].Admin = true
	}
	out.AdminNotCarried, out.NotCarried = out.NotCarried, nil
	return out
}

// PHPValueAndAdmin is what nginx's fastcgi_param PHP_VALUE and
// PHP_ADMIN_VALUE set together, read by PHPValueSettings and
// PHPAdminValueSettings: PHP_ADMIN_VALUE's settings laid over PHP_VALUE's
// by mergeSetting's rule, as init_request_info applies PHP_ADMIN_VALUE
// after PHP_VALUE, so a setting both name takes PHP_ADMIN_VALUE's value
// and lock. Both's lines that do not carry stay. A PHP_VALUE warning
// stays unless PHP_ADMIN_VALUE names a file for the same setting too: PHP
// ran that one instead.
func PHPValueAndAdmin(value, admin PHPINI) PHPINI {
	out := PHPINI{Settings: MergePHPSettings(value.Settings, admin.Settings), NotCarried: value.NotCarried, AdminNotCarried: admin.AdminNotCarried}
	for _, w := range value.Warnings {
		if !slices.ContainsFunc(admin.Warnings, func(a FileWarning) bool { return a.Directive == w.Directive }) {
			out.Warnings = append(out.Warnings, w)
		}
	}
	out.Warnings = append(out.Warnings, admin.Warnings...)
	return out
}

// readPHPINI reads INI lines: a .user.ini's, or with param those of the
// value of nginx's fastcgi_param of that name (PHP_VALUE or
// PHP_ADMIN_VALUE).
func readPHPINI(file string, lines []string, lineOf func(int) int, param string) PHPINI {
	how := "the old server's PHP-FPM read the website's .user.ini"
	nginx := param != ""
	if nginx {
		how = "the old server's nginx handed " + param + " to the website's PHP-FPM"
	}
	var out PHPINI
	special := false
	for i, raw := range lines {
		line := strings.Trim(strings.TrimSuffix(raw, "\r"), " \t")
		at := lineOf(i)
		switch {
		case line == "" || line[0] == ';' || line[0] == '#':
			continue
		case line[0] == '[':
			// PHP-FPM drops a section in a fastcgi_param's value and keeps
			// the lines after it.
			if !nginx {
				section := strings.ToUpper(strings.TrimPrefix(line, "["))
				special = strings.HasPrefix(section, "PATH") || strings.HasPrefix(section, "HOST")
			}
			continue
		}
		key, rest, ok := strings.Cut(line, "=")
		name := strings.Trim(key, " \t")
		if !ok || name == "" {
			out.skip(file, at, "", "the line is not a setting = value pair, so it was not read")
			continue
		}
		if special {
			out.skip(file, at, name, "it is in a [PATH=...] or [HOST=...] section, so on the old server it applied to that path or host only, and this server sets PHP options for the whole site")
			continue
		}
		out.read(file, at, name, rest, how, nginx, false)
	}
	return out
}

// skip names a line that does not carry, and why; past MaxININotCarried
// lines it names no more.
func (out *PHPINI) skip(file string, line int, name, reason string) {
	if len(out.NotCarried) < MaxININotCarried {
		out.NotCarried = append(out.NotCarried, FileWarning{File: file, Line: line, Directive: name, Reason: reason})
	}
}

// read reads one setting, name = rest, at line at of file: it carries, it
// does not and why, or it named a file PHP ran before or after every
// script. how says who applied it on the old server; nginx says rest is a
// PHP_VALUE line's, and flag a php_flag line's, whose value is on or off.
func (out *PHPINI) read(file string, at int, name, rest, how string, nginx, flag bool) {
	value, ok := iniValue(name, rest)
	if name == "auto_prepend_file" || name == "auto_append_file" {
		// A value this server does not read still names a file.
		if ok && value == "" {
			return
		}
		when := "before"
		if name == "auto_append_file" {
			when = "after"
		}
		out.Warnings = append(out.Warnings, FileWarning{File: file, Line: at, Directive: name, Reason: how + ", which made PHP run a file " + when + " every script (" + name + "), often a security plugin's firewall such as Wordfence's. This server does not carry PHP settings that name files, so that file does not run after the move and the firewall's extended protection is off. Check the plugin's firewall settings on the copy before cutover."})
		return
	}
	if nginx && strings.Contains(rest, "$") {
		out.skip(file, at, name, "it names an nginx variable, whose value nginx puts in for each request, so the value PHP saw is not known")
		return
	}
	if !ok {
		out.skip(file, at, name, "its value is written in a form this server does not read (several parts, a backslash, or a ${...} that names another setting or an environment variable)")
		return
	}
	if removedPHPSettings[name] && (value == "" || value == "0") {
		// Off for a setting PHP 5.4 removed does nothing on either server.
		return
	}
	rule, known := phpSettings[name]
	if !known {
		if _, lower := phpSettings[strings.ToLower(name)]; lower {
			out.skip(file, at, name, "PHP reads a setting's name exactly as written, and "+name+" is not one, so it did nothing on the old server either")
			return
		}
		out.skip(file, at, name, phpRefusal(name, value))
		return
	}
	if rule.shape == phpOnOff || rule.shape == phpOnOffOrNumber {
		switch strings.ToLower(value) {
		case "yes", "true":
			value = "1"
		case "", "no", "false", "none", "null":
			value = "0"
		}
	}
	v, isFlag, ok := phpValue(rule.shape, rule.minusOne, value, flag)
	if !ok {
		out.skip(file, at, name, "a value for "+name+" this server does not carry: "+phpShapeText(rule.shape, rule.minusOne))
		return
	}
	out.Settings = mergeSetting(out.Settings, PHPSetting{File: file, Line: at, Name: name, Value: v, Flag: isFlag})
}

// mergeSetting puts s over the setting of the same name, or after the
// others. The names come from phpSettings, fewer than MaxSitePHPSettings,
// so a site never has more than one move carries. The lock of the setting
// it replaces stays (Admin): PHP-FPM applies nginx's PHP_VALUE over a
// pool's php_admin line with fpm_php_zend_ini_alter_master, which changes
// the value but sets modifiable only for ZEND_INI_SYSTEM (php-src
// sapi/fpm/fpm/fpm_php.c, PHP-8.3), so the setting stays the
// administrator's with PHP_VALUE's value. A locked s, as PHP_ADMIN_VALUE's
// are (PHPValueAndAdmin), brings its lock with its value. A .user.ini line
// for a setting the pool locked never gets here (serverPHPSettings leaves
// it out).
func mergeSetting(list []PHPSetting, s PHPSetting) []PHPSetting {
	for i := range list {
		if list[i].Name == s.Name {
			s.Admin = s.Admin || list[i].Admin
			list[i] = s
			return list
		}
	}
	return append(list, s)
}

// MergePHPSettings lays later settings over earlier ones, as PHP applies
// them: a setting both name takes the later one's value and place of
// origin, and keeps a lock either had (mergeSetting); a new one goes after
// the others.
func MergePHPSettings(earlier []PHPSetting, later ...[]PHPSetting) []PHPSetting {
	out := append([]PHPSetting(nil), earlier...)
	for _, list := range later {
		for _, s := range list {
			out = mergeSetting(out, s)
		}
	}
	return out
}

// iniValue reads the value after "=" as PHP's INI scanner does for the
// forms this server carries. ok is false for a form it does not read.
func iniValue(name, rest string) (string, bool) {
	rest = strings.Trim(rest, " \t")
	if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
		end := strings.IndexByte(rest[1:], rest[0])
		if end < 0 {
			return "", false
		}
		value, after := rest[1:1+end], strings.Trim(rest[2+end:], " \t")
		if after != "" && after[0] != ';' {
			return "", false
		}
		if rest[0] == '"' && (strings.Contains(value, "${") || strings.Contains(value, `\`)) {
			return "", false
		}
		return value, true
	}
	value, _, _ := strings.Cut(rest, ";")
	value = strings.Trim(value, " \t")
	if strings.ContainsAny(value, "\"'$\\") {
		return "", false
	}
	switch strings.ToLower(value) {
	case "true", "on", "yes":
		return "1", true
	case "false", "off", "no", "none", "null":
		return "", true
	}
	if name == "error_reporting" && value != "-1" && strings.ContainsAny(value, "E|&^~!() ") {
		n, ok := iniExpression(value)
		if !ok {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	}
	return value, true
}

// errorConstants are PHP's error level constants (PHP 7.4 to 8.4 give them
// these values; E_ALL has been 32767 since 5.4).
var errorConstants = map[string]int64{
	"E_ERROR": 1, "E_WARNING": 2, "E_PARSE": 4, "E_NOTICE": 8, "E_CORE_ERROR": 16, "E_CORE_WARNING": 32,
	"E_COMPILE_ERROR": 64, "E_COMPILE_WARNING": 128, "E_USER_ERROR": 256, "E_USER_WARNING": 512,
	"E_USER_NOTICE": 1024, "E_STRICT": 2048, "E_RECOVERABLE_ERROR": 4096, "E_DEPRECATED": 8192,
	"E_USER_DEPRECATED": 16384, "E_ALL": 32767,
}

// iniExpression evaluates an error_reporting expression as zend_ini_parser.y
// does: |, & and ^ of equal precedence from left to right, ~ and ! before
// them, brackets, whole numbers and the error constants. Anything else, or
// brackets nested deeper than 8, is not read.
func iniExpression(s string) (int64, bool) {
	var tokens []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case strings.IndexByte("|&^~!()", c) >= 0:
			tokens = append(tokens, string(c))
			i++
		case c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c == '_':
			j := i
			for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] >= 'A' && s[j] <= 'Z' || s[j] == '_') {
				j++
			}
			tokens = append(tokens, s[i:j])
			i = j
		default:
			return 0, false
		}
	}
	if len(tokens) == 0 || len(tokens) > 64 {
		return 0, false
	}
	p := exprParser{tokens: tokens}
	n, ok := p.expr(0)
	return n, ok && p.pos == len(p.tokens)
}

type exprParser struct {
	tokens []string
	pos    int
}

func (p *exprParser) expr(depth int) (int64, bool) {
	left, ok := p.unary(depth)
	for ok && p.pos < len(p.tokens) {
		op := p.tokens[p.pos]
		if op != "|" && op != "&" && op != "^" {
			break
		}
		p.pos++
		var right int64
		if right, ok = p.unary(depth); !ok {
			break
		}
		switch op {
		case "|":
			left |= right
		case "&":
			left &= right
		case "^":
			left ^= right
		}
	}
	return left, ok
}

func (p *exprParser) unary(depth int) (int64, bool) {
	if p.pos == len(p.tokens) {
		return 0, false
	}
	t := p.tokens[p.pos]
	p.pos++
	switch t {
	case "~":
		n, ok := p.unary(depth)
		return ^n, ok
	case "!":
		n, ok := p.unary(depth)
		if n == 0 {
			return 1, ok
		}
		return 0, ok
	case "(":
		if depth == 8 {
			return 0, false
		}
		n, ok := p.expr(depth + 1)
		if !ok || p.pos == len(p.tokens) || p.tokens[p.pos] != ")" {
			return 0, false
		}
		p.pos++
		return n, true
	}
	if n, ok := errorConstants[t]; ok {
		return n, true
	}
	if t == "0" || t[0] != '0' && len(t) <= 10 && phpNumberValue.MatchString(t) {
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}
