package cpmove

import (
	"archive/tar"
	"context"
	"io"
	"slices"
	"strings"
	"time"

	"sifruno/internal/cpsource"
	"sifruno/internal/mailcopy"
)

// ReadMail reads one domain's mail out of a cPanel backup file: the messages
// go to a MailSink as they come, and the few small files that say who the
// mailboxes belong to are read into memory. Everything else is read past.
//
// What cPanel documents of the layout (read 2026-12-26):
//
//   - https://docs.cpanel.net/knowledge-base/backup/backup-tarball-contents/:
//     homedir is "a copy of the account's /home directory"; va is copied "from
//     the /etc/valiases/ directory" and vad "from the /etc/vdomainaliases
//     directory"; homedir_paths is "the full path to the account's /home
//     directory". It warns that the contents "can change at any time".
//   - https://docs.cpanel.net/knowledge-base/transfers-and-restores/how-to-manually-migrate-accounts-to-cpanel-from-unsupported-control-panels/:
//     /home/user/mail "contains directory for each domain, subdomain, addon
//     domain, and parked domain. These directories include subdirectories for
//     each email address for the domain."
//   - https://docs.cpanel.net/knowledge-base/accounts/account-suspension-versus-website-suspension/:
//     the passwords of a domain's mailboxes are in /home/user/etc/example.com/shadow.
//   - https://docs.cpanel.net/knowledge-base/accounts/addon-domain-conversion-list/:
//     "The system stores email forwarders in the /etc/valiases/domain.name
//     file" and "domain forwarders in the /etc/vdomainaliases/domain.name file".
//   - https://docs.cpanel.net/whm/email/mailbox-conversion/: a mailbox in the
//     mdbox format has a directory storage.
//
// ASSUMED, since no page says it: that va and vad hold one file for each
// domain, by its name, as the directories they are copied from do; and that
// the DNS lines of cp/USER name the account's domains.
//
// The archive is untrusted: see members for the stream and its names. Regular
// files and folders count alone; links of both kinds, devices and pipes in the
// domain's mail are left out and counted.

// MailWanted is whose mail ReadMail reads.
type MailWanted struct {
	Domain string
	// Box says whether the messages of the mailbox name are wanted. Those of
	// another are counted, and not handed on.
	Box func(name string) bool
}

// MailSink takes what belongs to the wanted mailboxes. path is clean, below
// the mailbox's own folder, and as mailcopy reads it. The error of a call ends
// the read and is its error.
type MailSink interface {
	// Folder is one of the mailbox's folders with messages.
	Folder(box, path string) error
	// File is a message or the names of a folder's flags, of size bytes. body
	// is nil when only its name, size and date matter: it cannot be copied.
	File(box, path string, size int64, date time.Time, body io.Reader) error
}

// Mail is what the file has for the domain. Shadow is a credential: the file
// with the hashes of the mailboxes' passwords. That, Aliases (va) and
// DomainAliases (vad) are nil when the file has none, or one that is too long
// to be it.
type Mail struct {
	User, Home string // the account, and its home when the file says it
	// Owned: something in the file shows that the account has the domain.
	Owned bool
	// Boxes are the domain's mailboxes with a folder in the file, by name.
	Boxes []MailBox
	// Others are the mailboxes with mail of each of the account's other
	// domains, AccountBytes what the account's own mailbox holds.
	Others                         map[string]int
	AccountBytes                   int64
	Shadow, Aliases, DomainAliases []byte
	// LeftOut counts the links and special files among the domain's mail.
	LeftOut int
}

// MailBox is one mailbox as the file has it. Newest is the date of its newest
// message, zero without one; a date that is still to come does not count.
type MailBox struct {
	Name     string
	Bytes    int64
	Messages int
	Newest   time.Time
	// Maildir and Mdbox are the forms its mail is kept in: none, one or both.
	Maildir, Mdbox bool
}

const (
	// maxMailMeta bounds each of the small files.
	maxMailMeta = 1 << 20
	// maxMailDepth bounds the parts of a name below a mailbox's folder: a
	// message at a place that is no Maildir folder's can be anywhere.
	maxMailDepth = 16
)

type mailReader struct {
	Mail
	want   MailWanted
	sink   MailSink
	now    time.Time
	top    string
	cp     bool
	boxes  map[string]*MailBox
	others map[string]map[string]bool
	count  int // of the mailboxes of all domains
	// taken and past bound the entries that are handed on and those that are
	// not, each with what its names cost.
	taken, past struct{ entries, cost int }
}

// ReadMail reads the mail of one domain. limits bound the stream as they bound
// Read's, and the entries as those that Read leaves out: skippedRatio times
// limits.MaxEntries are handed on at most, and as many read past.
func ReadMail(ctx context.Context, r io.Reader, limits Limits, want MailWanted, sink MailSink) (*Mail, error) {
	if ctx == nil || r == nil || sink == nil || want.Box == nil || !cpsource.ValidDomain(want.Domain) || !limits.valid() {
		return nil, ErrInvalid
	}
	rd := &mailReader{want: want, sink: sink, now: time.Now(), boxes: map[string]*MailBox{}, others: map[string]map[string]bool{}}
	err := members(ctx, r, limits, func(name string, h *tar.Header, body io.Reader) error {
		count := &rd.past
		if _, rest, _ := strings.Cut(name, "/"); strings.HasPrefix(rest, "homedir/mail/"+want.Domain+"/") {
			count = &rd.taken
		}
		count.entries++
		if count.cost += nameCost(h.Name); count.entries > skippedRatio*limits.MaxEntries || count.cost > maxSkippedCost {
			return ErrLimit
		}
		return rd.entry(name, h, body)
	})
	if err != nil {
		clear(rd.Shadow)
		return nil, err
	}
	if !rd.cp {
		clear(rd.Shadow)
		return nil, ErrNotCPMove
	}
	for _, b := range rd.boxes {
		rd.Boxes = append(rd.Boxes, *b)
	}
	slices.SortFunc(rd.Boxes, func(a, b MailBox) int { return strings.Compare(a.Name, b.Name) })
	rd.Others = map[string]int{}
	for domain, boxes := range rd.others {
		rd.Others[domain] = len(boxes)
	}
	return &rd.Mail, nil
}

func isFile(h *tar.Header) bool { return h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA }

func (rd *mailReader) entry(name string, h *tar.Header, body io.Reader) (err error) {
	top, rest, _ := strings.Cut(name, "/")
	switch {
	case rd.top == "":
		rd.top, rd.User = top, topUser(top)
		if !cpsource.UserPattern.MatchString(rd.User) {
			return ErrNotCPMove
		}
	case top != rd.top:
		return ErrArchive
	}
	if mail, ok := strings.CutPrefix(rest, "homedir/mail/"); ok {
		return rd.mail(mail, h, body)
	}
	domain := rd.want.Domain
	switch rest {
	case "homedir/etc/" + domain, "userdata/" + domain, "dnszones/" + domain + ".db":
		rd.Owned = true
	case "homedir/etc/" + domain + "/shadow":
		rd.Owned = true
		err = small(&rd.Shadow, h, body)
	case "va/" + domain:
		rd.Owned = true
		err = small(&rd.Aliases, h, body)
	case "vad/" + domain:
		rd.Owned = true
		err = small(&rd.DomainAliases, h, body)
	case "homedir_paths":
		var paths []byte
		if err = small(&paths, h, body); err == nil {
			first, _, _ := strings.Cut(string(paths), "\n")
			rd.Home = strings.TrimSpace(first)
		}
	case "cp/" + rd.User:
		var values []byte
		if err = small(&values, h, body); err == nil && values != nil {
			rd.cp = true
			for key, value := range keyValues(values) {
				rd.Owned = rd.Owned || strings.HasPrefix(key, "DNS") && strings.EqualFold(value, domain)
			}
		}
	}
	return err
}

// small reads one of the small files into to, which stays nil when it is none
// or too long. One that comes twice is not cPanel's.
func small(to *[]byte, h *tar.Header, body io.Reader) error {
	if !isFile(h) || h.Size > maxMailMeta {
		return nil
	}
	if *to != nil {
		return ErrArchive
	}
	data := make([]byte, h.Size)
	if _, err := io.ReadFull(body, data); err != nil {
		return sanitize(err)
	}
	*to = data
	return nil
}

// mail is an entry below homedir/mail.
func (rd *mailReader) mail(rel string, h *tar.Header, body io.Reader) error {
	first, below, _ := strings.Cut(rel, "/")
	switch {
	case first == "cur" || first == "new" || first == "storage" || first[0] == '.':
		// The account's own mailbox.
		if isFile(h) && (first == "storage" || mailcopy.KindOf(rel) == mailcopy.KindMessage) {
			rd.AccountBytes += h.Size
		}
		return nil
	case !cpsource.ValidDomain(first):
		return nil
	case first != rd.want.Domain:
		box, path, _ := strings.Cut(below, "/")
		if form, _, _ := strings.Cut(path, "/"); form != "cur" && form != "new" && form != "storage" || rd.others[first][box] {
			return nil
		}
		if rd.others[first] == nil {
			rd.others[first] = map[string]bool{}
		}
		rd.others[first][box] = true
		return rd.another()
	}
	rd.Owned = true
	if !isFile(h) && h.Typeflag != tar.TypeDir {
		rd.LeftOut++
		return nil
	}
	name, path, _ := strings.Cut(below, "/")
	if path == "" {
		return nil // a mailbox's folder, or a file beside them
	}
	form, _, _ := strings.Cut(path, "/")
	kind := mailcopy.KindOther
	if isFile(h) {
		kind = mailcopy.KindOf(path)
	}
	if form != "cur" && form != "new" && form != "storage" && kind == mailcopy.KindOther && !mailcopy.FolderOf(path) {
		return nil
	}
	if strings.Count(path, "/") >= maxMailDepth {
		rd.LeftOut++
		return nil
	}
	box, err := rd.box(name)
	if box == nil || err != nil {
		return err
	}
	wanted := rd.want.Box(name)
	switch {
	case form == "storage":
		box.Mdbox = true
		if isFile(h) {
			box.Bytes += h.Size
		}
	case h.Typeflag == tar.TypeDir && mailcopy.FolderOf(path):
		box.Maildir = box.Maildir || form == "cur" || form == "new"
		if wanted {
			return rd.sink.Folder(name, path)
		}
	case kind == mailcopy.KindKeywords:
		if wanted && h.Size <= maxMailMeta {
			return rd.file(name, path, h, body)
		}
	case kind != mailcopy.KindOther:
		box.Maildir = box.Maildir || form == "cur" || form == "new"
		box.Messages++
		box.Bytes += h.Size
		if date := h.ModTime; date.Unix() > 0 && date.After(box.Newest) && !date.After(rd.now) {
			box.Newest = date
		}
		// One more than a copy takes is handed on, so that it says so.
		if !wanted || box.Messages > mailcopy.MaxMessages+1 {
			return nil
		}
		if kind == mailcopy.KindOdd || h.Size > mailcopy.MaxMessageBytes {
			body = nil
		}
		return rd.file(name, path, h, body)
	}
	return nil
}

// box is the mailbox of that name, nil when no mailbox has such a name.
func (rd *mailReader) box(name string) (*MailBox, error) {
	if b := rd.boxes[name]; b != nil {
		return b, nil
	}
	if !cpsource.MailboxFolder(name) {
		rd.LeftOut++
		return nil, nil
	}
	b := &MailBox{Name: name}
	rd.boxes[name] = b
	return b, rd.another()
}

// another counts a mailbox, of whichever domain.
func (rd *mailReader) another() error {
	if rd.count++; rd.count > cpsource.MaxMailboxes {
		return cpsource.ErrTooManyMailboxes
	}
	return nil
}

func (rd *mailReader) file(box, path string, h *tar.Header, body io.Reader) error {
	if body == nil {
		return rd.sink.File(box, path, h.Size, h.ModTime, nil)
	}
	counted := &countingReader{r: body}
	if err := rd.sink.File(box, path, h.Size, h.ModTime, counted); err != nil {
		if counted.err != nil {
			return sanitize(counted.err)
		}
		return err
	}
	if counted.n != h.Size {
		return ErrArchive
	}
	return nil
}
