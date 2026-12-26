package cyberbackup

import (
	"slices"
	"strings"
)

// The only sections of access rules in CyberPanel's own settings (doc.go,
// [vhost]): they deny sensitive files, as written here.
var ownSections = map[string]string{
	"<filesmatch":     `"(^|/)(\.env|\.htpasswd|\.htaccess|\.user\.ini)">`,
	"<directorymatch": `"/\.git">`,
}

// And its only rewrite rules that refuse.
var ownRules = []string{
	`RewriteRule (^|/)\.env - [F,L]`,
	`RewriteRule (^|/)\.git(/|$) - [F,L]`,
	`RewriteRule (^|/)\.htpasswd$ - [F,L]`,
	`RewriteRule (^|/)\.user\.ini$ - [F,L]`,
	`RewriteRule (^|/)\.htaccess$ - [F,L]`,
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
// own.
func directive(line string) (word string, args []string) {
	for strings.HasPrefix(line, "}") {
		line = strings.TrimSpace(line[1:])
	}
	f := strings.Fields(line)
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

func refusingStatus(s string) bool {
	return s == "403" || s == "410" || s == "forbidden" || s == "gone"
}

// refusingFlags says whether a rewrite rule's flags answer 403 or 410.
func refusingFlags(rule string) bool {
	i := strings.LastIndex(rule, " [")
	if i < 0 {
		return false
	}
	for _, flag := range strings.Split(strings.Trim(rule[i+1:], `[]"'`), ",") {
		name, value, _ := strings.Cut(strings.ToLower(strings.TrimSpace(flag)), "=")
		switch name {
		case "f", "forbidden", "g", "gone":
			return true
		case "r", "redirect":
			if refusingStatus(value) {
				return true
			}
		}
	}
	return false
}

// documentRoots are the folders a settings file serves the website from:
// docRoot of vhost.conf, DocumentRoot of apache.conf.
func documentRoots(conf []byte) []string {
	roots := []string{}
	for _, lines := range views(conf) {
		for _, line := range lines {
			if word, args := directive(line); word == "docroot" || word == "documentroot" {
				root := strings.TrimRight(strings.Trim(strings.Join(args, " "), `"'`), "/")
				if !slices.Contains(roots, root) {
					roots = append(roots, root)
				}
			}
		}
	}
	return roots
}
