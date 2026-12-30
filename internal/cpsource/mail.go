package cpsource

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A cPanel account's mailboxes: their addresses and sizes as cPanel lists
// them, and the hashes of their passwords, so that they can be made on this
// server with the passwords people already have.

const (
	runuser = "/usr/sbin/runuser"
	// MaxMailboxes bounds the mailboxes of one account, over all its domains.
	MaxMailboxes = 5000
	// maxMailShadow bounds one domain's file of password hashes.
	maxMailShadow = 1 << 20
	// Rounds of a SHA-crypt hash and the cost of a bcrypt one that are taken
	// over. Stalwart computes whatever a hash asks for, on one of its threads:
	// 1,000,000 rounds took 0.4 seconds at each sign-in, and 999,999,999 held
	// the thread until the server was stopped (measured with 1.3.2; 1.3.2 and
	// 1.4.0 take the same time side by side).
	minHashRounds, maxHashRounds = 1000, 1000000
)

// ErrTooManyMailboxes is an account with more than MaxMailboxes.
var ErrTooManyMailboxes = errors.New("the old server lists more than 5,000 mailboxes for the account")

// MailError is cPanel's own answer that it lists no mailboxes, as when its
// Receive Mail role is off.
type MailError struct{ Reason string }

func (e *MailError) Error() string { return "the old server listed no mailboxes: " + e.Reason }

// ErrNoDomain means the old server has no such domain.
var ErrNoDomain = errors.New("the old server does not have the domain")

// ParseOwner reads whmapi1 --output=json domainuserdata of any domain of an
// account, its main one or another: the account's name and home.
func ParseOwner(out []byte) (user, home string, err error) {
	var raw struct {
		Data struct {
			Userdata struct {
				User    string `json:"user"`
				HomeDir string `json:"homedir"`
			} `json:"userdata"`
		} `json:"data"`
		Metadata struct {
			Result json.RawMessage `json:"result"`
		} `json:"metadata"`
	}
	if len(out) > MaxOutput || json.Unmarshal(out, &raw) != nil {
		return "", "", ErrOutput
	}
	u := raw.Data.Userdata
	if len(raw.Metadata.Result) > 0 && !flag(raw.Metadata.Result) || u.User == "" && u.HomeDir == "" {
		return "", "", ErrNoDomain
	}
	if !UserPattern.MatchString(u.User) || !accountHome(u.HomeDir, u.User) {
		return "", "", ErrOutput
	}
	return u.User, u.HomeDir, nil
}

// ParseOwnerOf is ParseOwner for an answer that somebody else asked for: it
// has to be about domain. The virtual host in it names the domain, as its
// servername or among its serveralias ("The domain's aliases. A
// space-separated list of domain aliases.",
// https://api.docs.cpanel.net/openapi/whm/operation/domainuserdata/, read
// 2026-12-26). ASSUMED: also for an account's other domains, of which the page
// says nothing.
func ParseOwnerOf(out []byte, domain string) (user, home string, err error) {
	if user, home, err = ParseOwner(out); err != nil {
		return "", "", err
	}
	var raw struct {
		Data struct {
			Userdata struct {
				ServerName  string `json:"servername"`
				ServerAlias string `json:"serveralias"`
			} `json:"userdata"`
		} `json:"data"`
	}
	if json.Unmarshal(out, &raw) != nil {
		return "", "", ErrOutput
	}
	u := raw.Data.Userdata
	if u.ServerName != domain && !slices.Contains(strings.Fields(u.ServerAlias), domain) {
		return "", "", ErrOutput
	}
	return user, home, nil
}

// accountHome is a plain path that ends in the account's name.
func accountHome(home, user string) bool {
	return homePattern.MatchString(home) && path.Base(home) == user && path.Clean(home) == home
}

// MailboxesCommand lists the mailboxes of all the account's domains, with
// their sizes and what they hold.
// UAPI Email::list_pops_with_disk: https://api.docs.cpanel.net/specifications/cpanel.openapi/email-accounts/email-list_pops_with_disk
// (read 2026-12-26; "When you disable the Receive Mail role, the system
// disables this function").
func MailboxesCommand(user string) (string, error) {
	if !UserPattern.MatchString(user) {
		return "", ErrOutput
	}
	return uapi + " --output=json --user=" + user + " Email list_pops_with_disk", nil
}

// asAccount is a command of fixed words and checked names on the account's
// own files, run as the account: a link the account put there leads only to
// what the account may read anyway.
func asAccount(user, home, domain, command string) (string, error) {
	if !UserPattern.MatchString(user) || !accountHome(home, user) || !ValidDomain(domain) {
		return "", ErrOutput
	}
	return runuser + " -u " + user + " -- " + command, nil
}

// MailShadowCommand prints the file with the hashes of the domain's mailbox
// passwords, and one byte past its bound when it is longer. cPanel does not
// document the file's form: people who run cPanel servers describe a line as
// "name:hash:number::::::".
func MailShadowCommand(user, home, domain string) (string, error) {
	return asAccount(user, home, domain, "/usr/bin/head -c "+strconv.Itoa(maxMailShadow+1)+" "+home+"/etc/"+domain+"/shadow")
}

// MailFormsCommand prints the folders that show in which form Dovecot keeps
// each of the domain's mailboxes, each ending in a NUL.
func MailFormsCommand(user, home, domain string) (string, error) {
	return asAccount(user, home, domain, "/usr/bin/find "+home+"/mail/"+domain+" -mindepth 2 -maxdepth 2 -type d '(' -name cur -o -name storage ')' -print0")
}

// Mailbox is one mailbox of the account as cPanel lists it. Name is the part
// before the @, in the old server's own spelling, for display only until it
// is checked. QuotaBytes 0 is no limit. Suspended: nobody can sign in to it
// there.
type Mailbox struct {
	Name, Domain          string
	QuotaBytes, UsedBytes int64
	Suspended             bool
}

// ParseMailboxes reads uapi Email list_pops_with_disk. The account's own
// mailbox, which cPanel lists as "Main Account", is not one of the
// addresses: own is what it holds.
func ParseMailboxes(out []byte) (boxes []Mailbox, own int64, err error) {
	var raw struct {
		Result struct {
			Data []struct {
				Email     string          `json:"email"`
				Quota     json.RawMessage `json:"_diskquota"`
				Used      json.RawMessage `json:"_diskused"`
				Suspended json.RawMessage `json:"suspended_login"`
			} `json:"data"`
			Status json.RawMessage `json:"status"`
			Errors []string        `json:"errors"`
		} `json:"result"`
	}
	if len(out) > MaxOutput || json.Unmarshal(out, &raw) != nil || len(raw.Result.Status) == 0 {
		return nil, 0, ErrOutput
	}
	if !flag(raw.Result.Status) {
		return nil, 0, &MailError{Reason: clean(strings.Join(raw.Result.Errors, " "), 300)}
	}
	if len(raw.Result.Data) > MaxMailboxes {
		return nil, 0, ErrTooManyMailboxes
	}
	seen := map[string]bool{}
	for _, m := range raw.Result.Data {
		used, okUsed := byteCount(m.Used)
		quota, okQuota := byteCount(m.Quota)
		if !okUsed || !okQuota {
			return nil, 0, ErrOutput
		}
		at := strings.LastIndexByte(m.Email, '@')
		if at < 0 {
			own = used
			continue
		}
		box := Mailbox{Name: clean(m.Email[:at], 64), Domain: strings.ToLower(m.Email[at+1:]), QuotaBytes: quota, UsedBytes: used, Suspended: flag(m.Suspended)}
		if box.Name == "" || !ValidDomain(box.Domain) || seen[box.Name+"@"+box.Domain] {
			return nil, 0, ErrOutput
		}
		seen[box.Name+"@"+box.Domain] = true
		boxes = append(boxes, box)
	}
	return boxes, own, nil
}

// byteCount reads a number of bytes, which cPanel writes as a number or as
// text, a large one perhaps as 1.5e+9. None at all is 0.
func byteCount(raw json.RawMessage) (int64, bool) {
	s := strings.Trim(string(raw), `"`)
	if s == "" || s == "null" || s == "unlimited" {
		return 0, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f >= 0 && f < 1<<53) {
		return 0, false
	}
	return int64(f), true
}

// ParseMailForms reads MailFormsCommand: the mailboxes that Dovecot keeps as
// mdbox (a folder storage) or as Maildir (a folder cur), or has both of.
func ParseMailForms(out []byte, home, domain string) (maildir, mdbox map[string]bool) {
	maildir, mdbox = map[string]bool{}, map[string]bool{}
	for _, line := range strings.Split(string(out), "\x00") {
		name, form, _ := strings.Cut(strings.TrimPrefix(line, home+"/mail/"+domain+"/"), "/")
		switch form {
		case "cur":
			maildir[name] = true
		case "storage":
			mdbox[name] = true
		}
	}
	return maildir, mdbox
}

// PasswordHash is a mailbox's password as the old server keeps it. It is a
// credential: whoever has it can guess at the password in peace. It prints
// and marshals without its text, which only Text gives.
type PasswordHash struct{ text string }

// Text is the hash itself, for the mail server alone.
func (h PasswordHash) Text() string { return h.text }

// Format keeps the text out of every fmt verb.
func (h PasswordHash) Format(f fmt.State, _ rune) { io.WriteString(f, "(a password hash)") }

// The forms of a hash that Stalwart 1.3.2 and 1.4.0 were seen to check as the
// hash it is: the real password signs in, a wrong one and the hash's own text
// do not. Anything else they take as the password itself, so that the text of
// the old server's file would open the mailbox. That holds for the forms cPanel
// gives a locked mailbox ("!" or "*" in front) and for a hash that is cut short.
var (
	shaCrypt = regexp.MustCompile(`^\$(?:6\$(?:rounds=([1-9][0-9]{3,6})\$)?[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{86}|5\$(?:rounds=([1-9][0-9]{3,6})\$)?[./0-9A-Za-z]{1,16}\$[./0-9A-Za-z]{43})$`)
	md5Crypt = regexp.MustCompile(`^\$1\$[./0-9A-Za-z]{1,8}\$[./0-9A-Za-z]{22}$`)
	bcrypt   = regexp.MustCompile(`^\$2[aby]\$(?:0[4-9]|1[0-2])\$[./0-9A-Za-z]{53}$`)
)

// passwordHash takes a whole text of one of those forms, and nothing else.
func passwordHash(text string) (PasswordHash, bool) {
	m := shaCrypt.FindStringSubmatch(text)
	if m == nil && !md5Crypt.MatchString(text) && !bcrypt.MatchString(text) {
		return PasswordHash{}, false
	}
	if m != nil && m[1]+m[2] != "" {
		if n, err := strconv.Atoi(m[1] + m[2]); err != nil || n < minHashRounds || n > maxHashRounds {
			return PasswordHash{}, false
		}
	}
	return PasswordHash{text}, true
}

// ParseMailShadow reads MailShadowCommand: the hashes that can be taken over,
// by mailbox. A mailbox that is not among them needs a new password: it is
// locked, its hash has another form, or the file names it twice. Only a
// line's first two fields are read. ErrOutput: the file is over its bound.
func ParseMailShadow(out []byte) (map[string]PasswordHash, error) {
	if len(out) > maxMailShadow {
		return nil, ErrOutput
	}
	hashes, seen := map[string]PasswordHash{}, []string{}
	for line := range strings.Lines(string(out)) {
		fields := strings.SplitN(strings.TrimRight(line, "\r\n"), ":", 3)
		if len(fields) < 2 {
			continue
		}
		seen = append(seen, fields[0])
		if hash, ok := passwordHash(fields[1]); ok {
			hashes[fields[0]] = hash
		}
	}
	slices.Sort(seen)
	for i := 1; i < len(seen); i++ {
		if seen[i] == seen[i-1] {
			delete(hashes, seen[i])
		}
	}
	return hashes, nil
}
