package mailcopy

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Names of folders. cPanel's Dovecot keeps them as Maildir++ does: one
// directory each, ".Sent.2019" for 2019 in Sent, in IMAP's modified UTF-7.

var utf7 = base64.NewEncoding("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,").WithPadding(base64.NoPadding)

// decodeUTF7 reads modified UTF-7 (RFC 3501, 5.1.3).
func decodeUTF7(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return "", false
		}
		if s[i] != '&' {
			b.WriteByte(s[i])
			continue
		}
		end := strings.IndexByte(s[i:], '-')
		if end < 0 {
			return "", false
		}
		coded := s[i+1 : i+end]
		i += end
		if coded == "" {
			b.WriteByte('&')
			continue
		}
		raw, err := utf7.DecodeString(coded)
		if err != nil || len(raw)%2 != 0 {
			return "", false
		}
		units := make([]uint16, len(raw)/2)
		for n := range units {
			units[n] = binary.BigEndian.Uint16(raw[2*n:])
		}
		for _, r := range utf16.Decode(units) {
			if r == utf8.RuneError {
				return "", false
			}
			b.WriteRune(r)
		}
	}
	return b.String(), true
}

// encodeUTF7 writes a name as LIST, CREATE, STATUS and APPEND want it.
func encodeUTF7(s string) string {
	var b strings.Builder
	var wide []byte
	flush := func() {
		if len(wide) > 0 {
			b.WriteString("&" + utf7.EncodeToString(wide) + "-")
			wide = nil
		}
	}
	for _, r := range s {
		if r < ' ' || r > '~' {
			for _, u := range utf16.AppendRune(nil, r) {
				wide = binary.BigEndian.AppendUint16(wide, u)
			}
			continue
		}
		flush()
		if b.WriteRune(r); r == '&' {
			b.WriteByte('-')
		}
	}
	flush()
	return b.String()
}

// oldParts is a folder's directory name as the parts of its name: nil for
// the inbox. A part that is not modified UTF-7 but is UTF-8 is taken as it
// is: other programs write into a Maildir too.
func oldParts(dir string) (parts []string, ok bool) {
	if dir == "" {
		return nil, true
	}
	for _, p := range strings.Split(dir[1:], ".") {
		name, ok := decodeUTF7(p)
		if !ok {
			name, ok = p, utf8.ValidString(p)
		}
		// The server here trims a name, and "/" would make two of it.
		name = strings.TrimSpace(name)
		if !ok || name == "" || strings.ContainsRune(name, '/') || strings.ContainsFunc(name, unicode.IsControl) {
			return nil, false
		}
		parts = append(parts, name)
	}
	return parts, true
}

const inbox = "INBOX"

// oldName is a folder's name for the page, as far as it can be read.
func oldName(dir string) string {
	if dir == "" {
		return inbox
	}
	if !folderName(dir) {
		return shown(dir) // not one of a Maildir's
	}
	if parts, ok := oldParts(dir); ok {
		return shown(strings.Join(parts, "/"))
	}
	return shown(dir[1:])
}

// The folders that have a purpose. An old one is known by the first part of
// its name, the one here by the attribute LIST gives it (RFC 6154), or by
// Stalwart's name for it.
var purposes = map[string]struct{ attribute, name string }{
	"sent":   {`\sent`, "Sent Items"},
	"drafts": {`\drafts`, "Drafts"},
	"trash":  {`\trash`, "Deleted Items"},
	"junk":   {`\junk`, "Junk Mail"},
	"spam":   {`\junk`, "Junk Mail"},
}

// mailbox is a folder of the mailbox here, as LIST gives it.
type mailbox struct {
	name       string
	attributes []string // in small letters
}

// target is where an old folder's mail goes.
type target struct {
	name   string
	junk   bool
	reason string // why it is MovedMail and not a folder of its own name
}

// fold is a name as the server here compares it for a new folder: without
// regard to case. To find a folder it wants the very name.
func fold(name string) string { return strings.ToLower(name) }

// plan finds a folder here for each folder of the old mailbox.
type plan struct {
	here    map[string]string // folded name: the name it has here
	planned map[string]string // folded name: the name it is to get
	purpose map[string]string // attribute: the name here
	taken   map[string]string // folded name: the old folder that has it
}

// planFolders gives every old folder its target. It goes through them in
// the order of their bytes and looks at all of the listing's folders, not
// only at the round's, so that each round and each later run finds the same
// answer.
func planFolders(old []string, here []mailbox) (map[string]target, *plan) {
	p := &plan{here: map[string]string{}, planned: map[string]string{}, purpose: map[string]string{}, taken: map[string]string{}}
	for _, m := range here {
		p.here[fold(m.name)] = m.name
		for _, a := range m.attributes {
			p.purpose[a] = m.name
		}
	}
	p.here[fold(inbox)] = inbox
	targets := make(map[string]target, len(old))
	for _, dir := range slices.Sorted(slices.Values(old)) {
		targets[dir] = p.target(dir)
	}
	return targets, p
}

func (p *plan) isJunk(name string) bool {
	junk, ok := p.purpose[`\junk`]
	return fold(name) == fold(junk) && ok || !ok && fold(name) == "junk mail"
}

func (p *plan) moved(reason string) target {
	return target{name: p.exact(MovedMail), reason: reason}
}

// exact is the name a folder has here or is to get, or the one asked for.
func (p *plan) exact(name string) string {
	if n, ok := p.here[fold(name)]; ok {
		return n
	}
	if n, ok := p.planned[fold(name)]; ok {
		return n
	}
	return name
}

func (p *plan) known(name string) bool {
	_, here := p.here[fold(name)]
	_, planned := p.planned[fold(name)]
	return here || planned
}

func (p *plan) target(dir string) target {
	parts, ok := oldParts(dir)
	if !ok {
		return p.moved(NameUnusable)
	}
	if len(parts) == 0 {
		return target{name: inbox}
	}
	if len(parts) > MaxDepth {
		return p.moved(TooDeep)
	}
	for _, part := range parts {
		if len(part) > MaxNameBytes {
			return p.moved(NameUnusable)
		}
	}
	name := parts[0]
	if special, ok := purposes[fold(name)]; ok {
		if name, ok = p.purpose[special.attribute]; !ok {
			name = special.name
		}
	}
	name = p.exact(name)
	for _, part := range parts[1:] {
		name = p.exact(name + "/" + part)
	}
	// Two old folders whose names differ in case only would be one here.
	// A folder with a purpose, and the inbox, take the mail of both.
	if other, ok := p.taken[fold(name)]; ok && other != dir && !p.hasPurpose(name) {
		if name, ok = p.free(name, dir); !ok {
			return p.moved(NameUnusable)
		}
	}
	if len(name) > maxFolderName {
		return p.moved(NameUnusable)
	}
	if !p.room(name) {
		return p.moved(TooMany)
	}
	p.taken[fold(name)] = dir
	return target{name: name, junk: p.isJunk(name)}
}

func (p *plan) hasPurpose(name string) bool {
	if fold(name) == fold(inbox) {
		return true
	}
	for _, special := range purposes {
		here, ok := p.purpose[special.attribute]
		if !ok {
			here = special.name
		}
		if fold(here) == fold(name) {
			return true
		}
	}
	return false
}

// free finds "Name (2)", "Name (3)" and so on for the second of two names.
func (p *plan) free(name, dir string) (string, bool) {
	for n := 2; n <= MaxFolders; n++ {
		next := p.exact(fmt.Sprintf("%s (%d)", name, n))
		if len(next)-strings.LastIndexByte(next, '/')-1 > MaxNameBytes {
			return "", false
		}
		if other, ok := p.taken[fold(next)]; !ok || other == dir {
			return next, true
		}
	}
	return "", false
}

// room notes a folder and those above it that are to be made, unless they
// are more than the mailbox may have. One place stays for MovedMail.
func (p *plan) room(name string) bool {
	var missing []string
	for i := 0; i <= len(name); i++ {
		if i < len(name) && name[i] != '/' {
			continue
		}
		if !p.known(name[:i]) {
			missing = append(missing, name[:i])
		}
	}
	if len(missing) == 0 {
		return true
	}
	limit := MaxFolders
	if !p.known(MovedMail) && fold(missing[0]) != fold(MovedMail) {
		limit--
	}
	if len(p.here)+len(p.planned)+len(missing) > limit {
		return false
	}
	for _, m := range missing {
		p.planned[fold(m)] = m
	}
	return true
}
