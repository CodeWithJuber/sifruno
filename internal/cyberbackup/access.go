package cyberbackup

import (
	"regexp"
	"slices"
	"strings"
)

// The only sections of access rules in CyberPanel's own settings (doc.go,
// [vhost]): they deny sensitive files, as written here.
var ownSections = map[string]string{
	"<filesmatch":     `"(^|/)(\.env|\.htpasswd|\.htaccess|\.user\.ini)">`,
	"<directorymatch": `"/\.git">`,
}

// And its only rewrite rules that refuse, or that pass visitors on: these
// two to the Apache that runs beside OpenLiteSpeed.
var ownRules = []string{
	`RewriteRule (^|/)\.env - [F,L]`,
	`RewriteRule (^|/)\.git(/|$) - [F,L]`,
	`RewriteRule (^|/)\.htpasswd$ - [F,L]`,
	`RewriteRule (^|/)\.user\.ini$ - [F,L]`,
	`RewriteRule (^|/)\.htaccess$ - [F,L]`,
	`RewriteRule ^(.*)$ HTTP://apachebackend/$1 [P,L]`,
	`RewriteRule ^(.*)$ HTTP://proxyApacheBackendSSL/$1 [P,L]`,
}

// views are a settings file's lines three ways: as written, and with the
// lines a backslash continues joined as each web server joins them,
// OpenLiteSpeed dropping the next line's indent and Apache keeping it. What
// any of the three shows counts.
func views(conf []byte) [3][]string {
	raw := strings.Split(strings.ReplaceAll(string(conf), "\r", ""), "\n")
	written := make([]string, len(raw))
	for i, l := range raw {
		raw[i] = strings.TrimPrefix(l, "\ufeff")
		written[i] = strings.TrimSpace(raw[i])
	}
	return [3][]string{written, join(written), join(raw)}
}

func join(lines []string) []string {
	joined, open := []string{}, ""
	for _, l := range lines {
		if rest, ok := strings.CutSuffix(l, `\`); ok {
			open += rest
			continue
		}
		joined, open = append(joined, strings.TrimSpace(open+l)), ""
	}
	return append(joined, strings.TrimSpace(open))
}

// directive is a line's first word in lower case and its arguments. What
// OpenLiteSpeed reads after a brace that closes a block is a line of its
// own, and so is a rewrite rule written behind the word rules.
func directive(line string) (word string, args []string) {
	for strings.HasPrefix(line, "}") {
		line = strings.TrimSpace(line[1:])
	}
	f := strings.Fields(line)
	if len(f) > 1 && strings.EqualFold(f[0], "rules") && !strings.HasPrefix(f[1], "<<<") {
		f = f[1:]
	}
	if len(f) == 0 || strings.HasPrefix(f[0], "#") {
		return "", nil
	}
	return strings.TrimRight(strings.ToLower(f[0]), "{>"), f[1:]
}

// restricts says whether a vhost.conf or apache.conf of CyberPanel limits
// who may see the website, or may do so in a way that cannot be judged here:
// password protection, an access rule, a rule that refuses a page, a client
// certificate, or another file it includes, which the backup does not hold.
func restricts(conf []byte) bool {
	v := views(conf)
	return slices.ContainsFunc(v[:], restrictsIn)
}

func restrictsIn(lines []string) bool {
	// Whether each open FilesMatch or DirectoryMatch is CyberPanel's own.
	own := []bool{}
	for _, line := range lines {
		word, args := directive(line)
		value := strings.ToLower(strings.Join(args, " "))
		switch word {
		case "<filesmatch", "<directorymatch":
			own = append(own, strings.Join(args, " ") == ownSections[word])
		case "</filesmatch", "</directorymatch":
			if len(own) > 0 {
				own = own[:len(own)-1]
			}
		case "realm", "accesscontrol", "accessdenydir", "authtype", "authuserfile", "authorizer", "allow", "deny", "order", "sslrequire":
			return true
		case "allowbrowse":
			// OpenLiteSpeed reads a number, so "no" and "00" close it too.
			if value != "1" {
				return true
			}
		case "clientverify":
			if value != "0" {
				return true
			}
		case "sslverifyclient":
			if value != "none" {
				return true
			}
		case "require":
			ownDenial := value == "all denied" && len(own) > 0 && own[len(own)-1]
			if value != "all granted" && !ownDenial {
				return true
			}
		case "rewriterule":
			if !slices.Contains(ownRules, "RewriteRule "+strings.Join(args, " ")) && refusingFlags(strings.Join(args, " ")) {
				return true
			}
		case "redirect", "redirectmatch":
			if len(args) > 0 && refusingStatus(strings.ToLower(args[0])) {
				return true
			}
		case "statuscode":
			if refusingStatus(value) {
				return true
			}
		default:
			// include, Include and IncludeOptional.
			if strings.HasPrefix(word, "include") {
				return true
			}
		}
	}
	return false
}

// refusingStatus says whether a status is an error: a page that answers one
// is closed to visitors, whichever error it is.
func refusingStatus(s string) bool {
	return len(s) == 3 && (s[0] == '4' || s[0] == '5') || s == "forbidden" || s == "gone"
}

// flags are a rewrite rule's flags in lower case.
func flags(rule string) []string {
	i := strings.LastIndex(rule, " [")
	if i < 0 {
		return nil
	}
	f := strings.Split(strings.ToLower(strings.Trim(rule[i+1:], `[]"'`)), ",")
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	return f
}

// refusingFlags says whether a rewrite rule's flags answer an error.
func refusingFlags(rule string) bool {
	return slices.ContainsFunc(flags(rule), func(flag string) bool {
		name, value, _ := strings.Cut(flag, "=")
		switch name {
		case "f", "forbidden", "g", "gone":
			return true
		case "r", "redirect":
			return refusingStatus(value)
		}
		return false
	})
}

// counted is a counted repetition, as in [0-9]{4}. everyPath reads it as any
// number of times, which takes no less: a few nested ones would make each
// pattern cost thousands of times what its length says.
var counted = regexp.MustCompile(`\{[0-9]*,?[0-9]*\}`)

// everyPath says whether a pattern takes a page of any name, with or without
// its first slash. One that cannot be read here counts as if it did.
func everyPath(pattern string) bool {
	re, err := regexp.Compile(counted.ReplaceAllString(strings.Trim(pattern, `"'`), "*"))
	return err != nil || re.MatchString("/sifruno/any") || re.MatchString("sifruno/any")
}

// passedOn says whether a settings file gives the whole website to a program
// (a Node.js one, say) instead of serving public_html, whose files no
// visitor saw then.
func passedOn(conf []byte) bool {
	v := views(conf)
	return slices.ContainsFunc(v[:], func(lines []string) bool {
		root := false
		for _, line := range lines {
			switch word, args := directive(line); word {
			case "context":
				root = wholeSite(args)
			case "realm":
				root = false
			case "type":
				if kind := strings.ToLower(strings.Join(args, " ")); root && kind != "null" && kind != "static" {
					return true
				}
			case "rewriterule":
				rule := strings.Join(args, " ")
				f := flags(rule)
				if (slices.Contains(f, "p") || slices.Contains(f, "proxy")) && !slices.Contains(ownRules, "RewriteRule "+rule) && everyPath(args[0]) {
					return true
				}
			case "proxypass":
				if len(args) > 1 && strings.Trim(args[0], `"'`) == "/" && args[1] != "!" {
					return true
				}
			case "proxypassmatch":
				if len(args) > 1 && args[1] != "!" && everyPath(args[0]) {
					return true
				}
			}
		}
		return false
	})
}

// wholeSite says whether an OpenLiteSpeed context is for every page: the one
// of "/", or a pattern that takes any.
func wholeSite(args []string) bool {
	uri := strings.Trim(strings.TrimSpace(strings.TrimSuffix(strings.Join(args, " "), "{")), `"'`)
	if pattern, ok := strings.CutPrefix(uri, "exp:"); ok {
		return everyPath(strings.TrimSpace(pattern))
	}
	return strings.Trim(uri, "/") == ""
}

// serving is what a settings file says of how the website is served.
type serving struct {
	roots []string
	// main says whether the file names a document root, program whether a
	// program answers for the whole website instead.
	main, program bool
}

func servingOf(conf []byte) serving {
	roots, main := documentRoots(conf)
	return serving{roots, main, passedOn(conf)}
}

// documentRoots are the folders a settings file serves the website from:
// docRoot of vhost.conf, DocumentRoot of apache.conf, and the location of an
// OpenLiteSpeed context for every page, which takes docRoot's place. main
// says whether the first two are there.
func documentRoots(conf []byte) (roots []string, main bool) {
	for _, lines := range views(conf) {
		inRoot := false
		for _, line := range lines {
			word, args := directive(line)
			switch word {
			case "context":
				inRoot = wholeSite(args)
				continue
			case "realm":
				// Its userDB and groupDB have a location too.
				inRoot = false
				continue
			case "docroot", "documentroot":
				main = true
			case "location":
				if !inRoot {
					continue
				}
			default:
				continue
			}
			root := strings.TrimRight(strings.Trim(strings.Join(args, " "), `"'`), "/")
			if !slices.Contains(roots, root) {
				roots = append(roots, root)
			}
		}
	}
	return roots, main
}

// Closes judges Apache directives of another panel (internal/pleskbackup)
// by the same rules: restricted says that they limit who may see the
// website, or may do so; elsewhere that they serve it from a folder of their
// own choice or give it to a program.
func Closes(conf []byte) (restricted, elsewhere bool) {
	_, main := documentRoots(conf)
	return restricts(conf), main || passedOn(conf)
}
