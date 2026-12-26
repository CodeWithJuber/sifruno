package cpsource

import (
	"net"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A cPanel backup file has no answers of cPanel about a domain's forwarders,
// but copies of the two files that hold them, in its folders va and vad:
// https://docs.cpanel.net/knowledge-base/backup/backup-tarball-contents/ and
// https://docs.cpanel.net/knowledge-base/accounts/addon-domain-conversion-list/
// ("The system stores email forwarders in the /etc/valiases/domain.name file",
// and domain forwarders in /etc/vdomainaliases/domain.name), read 2026-12-26.
//
// Neither page says how a line looks. ASSUMED: as in the alias files of Exim,
// cPanel's mail server
// (https://www.exim.org/exim-html-current/doc/html/spec_html/ch-file_and_database_lookups.html,
// section lsearch): "a line beginning with the search key, terminated by a
// colon or white space", where the key is a whole address, "*" for all others,
// or for a domain forwarder the domain; the rest is where the mail goes, as in
// forwards.go; a line that starts with white space continues the one before;
// empty lines and those with "#" are ignored; "the first occurrence of the key
// that is found in the file is used". An address that answers by itself is in
// there too, with the program that answers.

// ParseAliases reads va/DOMAIN: the domain's forwarders by name, and with an
// empty Name where mail to addresses that do not exist goes. ok is false when
// the file does not say the second: that is no domain that refuses this mail.
func ParseAliases(file []byte, domain string) (forwards []Forward, fallback Forward, ok bool, err error) {
	lines, err := aliasLines(file)
	if err != nil {
		return nil, Forward{}, false, err
	}
	all := 0
	for _, line := range lines {
		f := Forward{}
		if line.key != "*" {
			if f.Name, ok = nameAt(line.key, domain); !ok {
				return nil, Forward{}, false, ErrOutput
			}
		}
		var n int
		f.To, f.Kind, n = destinations(line.data)
		if all += min(n, MaxDestinationsOf); all > MaxDestinations {
			return nil, Forward{}, false, ErrOutput
		}
		if n > MaxDestinationsOf {
			if f.Name == "" {
				continue // as if the file did not say it (ParseDefaultAddress)
			}
			if f.Kind == "" {
				f.Kind = ForwardMany
			}
		}
		slices.Sort(f.To)
		f.To = slices.Compact(f.To)
		forwards = append(forwards, f)
	}
	slices.SortFunc(forwards, func(a, b Forward) int { return strings.Compare(a.Name, b.Name) })
	if ok = len(forwards) > 0 && forwards[0].Name == ""; ok {
		forwards, fallback = forwards[1:], forwards[0]
	}
	return forwards, fallback, ok, nil
}

// ParseDomainAlias reads vad/DOMAIN: the domain that the mail to addresses that
// do not exist goes to, "" for none (as ParseDomainForwarder).
func ParseDomainAlias(file []byte, domain string) (string, error) {
	lines, err := aliasLines(file)
	if err != nil || len(lines) == 0 {
		return "", err
	}
	to := strings.ToLower(lines[0].data)
	if len(lines) > 1 || lines[0].key != domain || !ValidDomain(to) || net.ParseIP(to) != nil {
		return "", ErrOutput
	}
	return to, nil
}

type aliasLine struct{ key, data string }

// aliasLines are the file's lines, each key once and in lower case. A key in
// quotes, which Exim would take too, is ErrOutput, and so is a line that leads
// nowhere: they are not cPanel's.
func aliasLines(file []byte) ([]aliasLine, error) {
	if len(file) > MaxOutput {
		return nil, ErrOutput
	}
	lines, seen, last := []aliasLine{}, map[string]bool{}, -1 // -1: of a key that was there already
	for line := range strings.SplitSeq(string(file), "\n") {
		text := strings.TrimSpace(line)
		switch {
		case text == "" || line[0] == '#':
			continue
		case line[0] == ' ' || line[0] == '\t':
			if last >= 0 {
				lines[last].data = strings.TrimSpace(lines[last].data + " " + text)
			} else if len(seen) == 0 {
				return nil, ErrOutput
			}
			continue
		case line[0] == '"':
			return nil, ErrOutput
		}
		end := strings.IndexAny(text, ": \t")
		if end < 0 {
			end = len(text)
		}
		key := strings.ToLower(text[:end])
		data := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text[end:]), ":"))
		if last = -1; seen[key] {
			continue
		}
		if seen[key] = true; key == "" || len(seen) > MaxForwards {
			return nil, ErrOutput
		}
		last, lines = len(lines), append(lines, aliasLine{key, data})
	}
	if slices.ContainsFunc(lines, func(l aliasLine) bool { return l.data == "" }) {
		return nil, ErrOutput
	}
	return lines, nil
}

// ShadowMailboxes are the mailboxes that a file with password hashes
// (ParseMailShadow) names, each with whether nobody can sign in to it: a backup
// file has no list of them. A suspended mailbox has "*LOCKED*" in front of its
// hash: https://docs.cpanel.net/knowledge-base/accounts/account-suspension-versus-website-suspension/,
// read 2026-12-26.
func ShadowMailboxes(file []byte) (map[string]bool, error) {
	if len(file) > maxMailShadow {
		return nil, ErrOutput
	}
	locked := map[string]bool{}
	for line := range strings.Lines(string(file)) {
		name, rest, ok := strings.Cut(strings.TrimRight(line, "\r\n"), ":")
		if !ok || !MailboxFolder(name) {
			continue
		}
		if locked[name] = locked[name] || strings.HasPrefix(rest, "!") || strings.HasPrefix(rest, "*"); len(locked) > MaxMailboxes {
			return nil, ErrTooManyMailboxes
		}
	}
	return locked, nil
}

// MailboxFolder says whether a folder of that name can be a mailbox's: this
// server may still not make one of the name.
func MailboxFolder(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= maxLocalPart && utf8.ValidString(name) && !strings.ContainsFunc(name, func(r rune) bool { return r == '/' || !unicode.IsPrint(r) })
}

// maxLocalPart is how long the part of an address before the @ may be (RFC
// 5321, 4.5.3.1.1).
const maxLocalPart = 64
