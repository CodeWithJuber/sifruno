package cpmove

import (
	"archive/tar"
	"context"
	"hash/maphash"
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
// A message in two folders is often one file with two names, and one in two
// mailboxes can be. In the archive that is a file and a hard link to it (both
// read 2026-12-26):
//
//   - https://github.com/dovecot/documentation/blob/main/data/settings.js:
//     maildir_copy_with_hardlinks, on by default: "copying of a message is done
//     with hard links whenever possible".
//   - https://www.gnu.org/software/tar/manual/html_node/hard-links.html: "when
//     tar archives a hard link, it writes a block to the archive naming the
//     target of the link", so that the contents are "stored in file only once".
//
// The archive is untrusted: see members for the stream and its names. Regular
// files and folders count, and hard links in the place of a message, with the
// bytes of the message they lead to or without any (link). Other links, devices
// and pipes in the domain's mail are left out and counted (Mail.LeftOut).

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
	// Size is that of the message path, and whether it is there: File or Link
	// was called for it.
	Size(box, path string) (size int64, ok bool, err error)
	// Link is a message that is the same file as from in the mailbox of: one
	// that Size knows, a message by its place.
	Link(box, path, of, from string) error
	// Missing is a message that is only named: a hard link to one whose bytes
	// the sink was not given.
	Missing(box, path string, date time.Time) error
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
	// LeftOut counts what is among the domain's mail and was not taken: links,
	// but those in the place of a message (link), what is neither a file nor a
	// folder, and what lies in a folder that no mailbox can have or too deep for
	// one.
	LeftOut int
}

// MailBox is one mailbox as the file has it. Messages counts the Missing ones
// too: those of which the domain's mail in the file has a name and no bytes.
// Newest is the date of its newest message, zero without one; a date that is
// still to come does not count.
type MailBox struct {
	Name     string
	Bytes    int64
	Messages int
	Missing  int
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
	// sizes are those of the messages of mailboxes that are not wanted, by the
	// hash of their names: what a link to one of them counts. It holds
	// maxSizes; a link to one that did not fit is Missing.
	sizes    map[uint64]int64
	seed     maphash.Seed
	maxSizes int
}

// ReadMail reads the mail of one domain. limits bound the stream as they bound
// Read's, and the entries as those that Read leaves out: skippedRatio times
// limits.MaxEntries are handed on at most, and as many read past.
func ReadMail(ctx context.Context, r io.Reader, limits Limits, want MailWanted, sink MailSink) (*Mail, error) {
	if ctx == nil || r == nil || sink == nil || want.Box == nil || !cpsource.ValidDomain(want.Domain) || !limits.valid() {
		return nil, ErrInvalid
	}
	rd := &mailReader{want: want, sink: sink, now: time.Now(), boxes: map[string]*MailBox{}, others: map[string]map[string]bool{}, sizes: map[uint64]int64{}, seed: maphash.MakeSeed(), maxSizes: limits.MaxEntries}
	err := members(ctx, r, limits, func(name string, h *tar.Header, body io.Reader) error {
		count := &rd.past
		if _, rest, _ := strings.Cut(name, "/"); strings.HasPrefix(rest, "homedir/mail/"+want.Domain+"/") {
			count = &rd.taken
		}
		count.entries++
		count.cost += nameCost(h.Name)
		if h.Typeflag == tar.TypeLink {
			count.cost += nameCost(h.Linkname)
		}
		if count.entries > skippedRatio*limits.MaxEntries || count.cost > maxSkippedCost {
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
	name, path, _ := strings.Cut(below, "/")
	if h.Typeflag == tar.TypeLink {
		return rd.link(name, path, h)
	}
	if !isFile(h) && h.Typeflag != tar.TypeDir {
		rd.LeftOut++
		return nil
	}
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
		if !rd.message(box, path, h.Size, h.ModTime) {
			return nil
		}
		if kind == mailcopy.KindOdd || h.Size > mailcopy.MaxMessageBytes {
			body = nil
		}
		return rd.file(name, path, h, body)
	}
	return nil
}

// message counts a message, and says whether it is handed on.
func (rd *mailReader) message(box *MailBox, path string, size int64, date time.Time) bool {
	form, _, _ := strings.Cut(path, "/")
	box.Maildir = box.Maildir || form == "cur" || form == "new"
	box.Messages++
	box.Bytes += size
	if date.Unix() > 0 && date.After(box.Newest) && !date.After(rd.now) {
		box.Newest = date
	}
	if !rd.want.Box(box.Name) {
		if len(rd.sizes) < rd.maxSizes {
			rd.sizes[rd.hash(box.Name, path)] = size
		}
		return false
	}
	// One more than a copy takes is handed on, so that it says so.
	return box.Messages <= mailcopy.MaxMessages+1
}

func (rd *mailReader) hash(box, path string) uint64 {
	return maphash.String(rd.seed, box+"/"+path)
}

// link is a hard link among the domain's mail. In the place of a message it is
// one more message: the one it leads to, when that is of this domain too, in
// whichever mailbox, and this read has handed it on before. Any other is only
// named, for nothing here has its bytes: those of the account's own mailbox, of
// another domain and of a mailbox that is not wanted are read past, and what
// lies outside of the mail is no message. No name is followed anywhere else.
func (rd *mailReader) link(name, path string, h *tar.Header) error {
	kind := mailcopy.KindOf(path)
	if kind != mailcopy.KindMessage && kind != mailcopy.KindOdd || strings.HasPrefix(path, "storage/") || strings.Count(path, "/") >= maxMailDepth {
		rd.LeftOut++
		return nil
	}
	box, err := rd.box(name)
	if box == nil || err != nil {
		return err
	}
	target, clean := canonicalName(h.Linkname, false)
	target, same := strings.CutPrefix(target, rd.top+"/homedir/mail/"+rd.want.Domain+"/")
	of, from, _ := strings.Cut(target, "/")
	var size int64 // a link has none of its own
	found := false
	// A place that is no Maildir folder's was handed on without its bytes.
	if clean && same && mailcopy.KindOf(from) == mailcopy.KindMessage {
		if rd.want.Box(of) {
			size, found, err = rd.sink.Size(of, from)
		} else if !rd.want.Box(name) {
			size, found = rd.sizes[rd.hash(of, from)]
		}
	}
	if err != nil {
		return err
	}
	if !found {
		box.Missing++
	}
	switch {
	case !rd.message(box, path, size, h.ModTime):
		return nil
	case !found:
		return rd.sink.Missing(name, path, h.ModTime)
	}
	return rd.sink.Link(name, path, of, from)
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
