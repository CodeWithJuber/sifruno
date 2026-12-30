package pleskbackup

import (
	"path"
	"slices"
	"strings"

	"sifruno/internal/cyberbackup"
)

// closes judges a website's own web server directives: restricted says that
// they limit who may see it, or may do so in a way that cannot be judged
// here; elsewhere that they serve it from another folder or give it to a
// program, so that httpdocs is not what visitors saw.
func closes(kind directives, text []byte) (restricted, elsewhere bool) {
	if kind == nginx {
		return nginxCloses(string(text))
	}
	return apacheCloses(text)
}

type directives int

const (
	apache directives = iota
	nginx
)

// customFiles are the files of a domain's conf folder that Plesk leaves to
// the person ([conf]); every other one there is Plesk's own.
var customFiles = map[string]directives{"vhost.conf": apache, "vhost_ssl.conf": apache, "vhost_nginx.conf": nginx}

// customSettings are the same directives as the panel's "Apache & nginx
// Settings" page keeps them ([websettings]).
var customSettings = map[string]directives{"additionalSettings": apache, "additionalSslSettings": apache, "additionalNginxSettings": nginx}

// byVisitor are what a rule tells visitors apart with, in Apache's and in
// nginx's words. A rule that does so may keep some of them out by sending
// them elsewhere, with no error in it. Cookies are not here: rules that
// leave a signed-in visitor out of a cache name them.
var byVisitor = []string{"remote_addr", "remote_host", "remote_user", "ssl_client", "geoip"}

func namesVisitor(rule string) bool {
	return slices.ContainsFunc(byVisitor, func(v string) bool { return strings.Contains(rule, v) })
}

// apacheCloses adds to what CyberPanel's own files can hold what a person
// may write for Apache itself.
func apacheCloses(text []byte) (restricted, elsewhere bool) {
	restricted, elsewhere = cyberbackup.Closes(text)
	joined := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(string(text)), "\r", ""), "\\\n", "")
	for line := range strings.Lines(joined) {
		f := strings.Fields(strings.TrimPrefix(line, "\ufeff"))
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		word, rest := strings.Trim(f[0], "<>"), strings.Join(f[1:], " ")
		switch {
		case word == "rewritecond", word == "if", word == "elseif":
			restricted = restricted || namesVisitor(rest)
		case strings.HasPrefix(word, "sec"):
			// ModSecurity's rules.
			restricted = restricted || strings.Contains(rest, "deny") || strings.Contains(rest, "drop") || strings.Contains(rest, "block")
		case strings.HasPrefix(word, "lua"):
			restricted = true
		case word == "alias", word == "scriptalias":
			elsewhere = elsewhere || len(f) > 1 && strings.Trim(f[1], `"'/`) == ""
		case word == "aliasmatch", word == "scriptaliasmatch", strings.HasPrefix(word, "wsgi"), strings.HasPrefix(word, "passenger"):
			elsewhere = true
		case word == "sethandler":
			elsewhere = elsewhere || strings.Contains(rest, "proxy:")
		}
	}
	return restricted, elsewhere
}

// nginxStatements reads nginx directives as nginx itself does, in words: a
// quote opens a text only where a word starts, and so does # a comment. ok
// is false for what nginx would refuse.
func nginxStatements(text string) (out [][]string, ok bool) {
	ok = true
	depth := 0
	var words []string
	end := func() {
		if len(words) > 0 {
			out = append(out, words)
		}
		words = nil
	}
	space := func(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case space(c):
			i++
		case c == '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case c == ';' || c == '{':
			if c == '{' {
				depth++
			}
			end()
			i++
		case c == '}':
			depth--
			ok = ok && len(words) == 0 && depth >= 0
			end()
			i++
		case c == '"' || c == '\'':
			var word strings.Builder
			for i++; i < len(text) && text[i] != c; i++ {
				if text[i] == '\\' && i+1 < len(text) {
					i++
				}
				word.WriteByte(text[i])
			}
			words = append(words, word.String())
			if i++; i > len(text) || i < len(text) && !space(text[i]) && text[i] != ';' && text[i] != '{' && text[i] != ')' {
				ok = false
			}
		default:
			start := i
			for ; i < len(text) && !space(text[i]) && text[i] != ';'; i++ {
				if text[i] == '{' && text[i-1] != '$' {
					break
				}
				if text[i] == '\\' {
					i++
				}
			}
			i = min(i, len(text))
			words = append(words, text[start:i])
		}
	}
	ok = ok && len(words) == 0 && depth == 0
	end()
	return out, ok
}

// nginxCloses judges nginx directives one by one. What nginx itself would
// refuse to read counts as restricted.
func nginxCloses(text string) (restricted, elsewhere bool) {
	statements, ok := nginxStatements(strings.ToLower(text))
	restricted = !ok
	for _, f := range statements {
		word, args := f[0], f[1:]
		switch word {
		case "deny", "auth_basic_user_file", "auth_request", "satisfy", "limit_except", "internal", "secure_link", "secure_link_secret", "ssl_verify_client", "valid_referers", "geo":
			// geo tells visitors apart by their address.
			restricted = true
		case "auth_basic":
			restricted = restricted || !slices.Equal(args, []string{"off"})
		case "if", "set", "map":
			restricted = restricted || namesVisitor(strings.Join(args, " "))
		case "return":
			restricted = restricted || len(args) == 0 || refusing(args[0])
		case "try_files":
			last := ""
			if len(args) > 0 {
				last = args[len(args)-1]
			}
			// "=404" is what a missing page answers anyway.
			restricted = restricted || strings.HasPrefix(last, "=") && last != "=404" && refusing(last[1:])
		case "include":
			// These two only pass a request's own values to PHP.
			if len(args) != 1 || !slices.Contains([]string{"fastcgi.conf", "fastcgi_params"}, path.Base(args[0])) {
				restricted = true
			}
		case "root", "alias", "js_content", "perl":
			elsewhere = true
		case "fastcgi_pass":
			// The website's own PHP has its socket under system/.
			elsewhere = elsewhere || len(args) != 1 || !strings.Contains(args[0], "/system/") || !strings.Contains(args[0], "php-fpm.sock")
		default:
			switch {
			case strings.HasSuffix(word, "_pass"):
				elsewhere = true
			case strings.HasPrefix(word, "auth_"), strings.Contains(word, "_by_lua"), strings.HasPrefix(word, "js_access"):
				restricted = true
			}
		}
	}
	return restricted, elsewhere
}

// refusing says whether a status is an error, which closes a page to its
// visitors whichever it is.
func refusing(status string) bool {
	return len(status) == 3 && (status[0] == '4' || status[0] == '5')
}
