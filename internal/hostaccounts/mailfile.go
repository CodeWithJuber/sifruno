package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
)

// Moving an account's mailboxes from a cPanel backup file, for whoever has
// only that of the old server. The file replaces the server: once it is here,
// a look, bringing the mailboxes, copying their mail and ending the move are
// those of mailmove.go, mailcopy.go and mailfinish.go.
//
// The file itself is not kept. While the panel sends it, the broker unpacks
// what belongs to the website's own domain into a folder below mailFileRoot,
// for a migration of a kind of its own, and reads past the rest
// (cpmove.ReadMail says what is where in the file, and which of that cPanel
// documents):
//
//	mail/BOX/...    the messages, root's, 0600 in folders of 0700
//	shadow          the hashes of the mailboxes' passwords
//	forwards.json   fileForwards, where the domain's other addresses lead
//	mail.json       mailFile, the mailboxes and their sizes
//
// shadow is a credential, and here one that is kept: over SSH it is read again
// for each request, and nobody can ask the person for the file each time. It
// lies there, 0600 and root's, until the migration ends: with Finish or
// Disconnect, or after migrationLifetime. It is never in a record, a log, an
// error or an answer.
//
// The file says what was there when it was made. Mail that came to the old
// server afterwards is in no copy from it, so a copy has no UpTo; it says the
// date of the newest message in the file instead (MailCopy.Newest).

// ViaMailFile is a migration that is the mail of one domain, unpacked from a
// cPanel backup file. No step of a website's move takes it, and the steps for
// mailboxes take no website's backup file (ViaArchive).
const ViaMailFile = "mail_file"

// mailFileRoot holds the mail and the hashes that were unpacked, a folder for
// each migration of this kind, root's and 0700. The backup file of a website's
// move (ViaArchive) lies there too, whole. It is beside the broker's state
// and not in it: an update and a rollback copy the state whole and keep three
// copies (sifruno-rollback), and what a person was told is gone after 24 hours
// is not to lie in those.
const mailFileRoot = "/var/lib/sifruno-mailfile"

// MailFileInput comes with the backup file of Size bytes.
type MailFileInput struct {
	Size             int64  `json:"size"`
	ExpectedRevision uint64 `json:"expected_revision"`
}

// MigrationMailFile is what the file had for the domain. Newest is the date
// of its newest message, absent when it has none. LeftOut is how much of the
// domain's mail was left out (cpmove.Mail). A message without its text is not
// among that: it counts for its mailbox (OldMailbox.Missing), and a copy names it.
type MigrationMailFile struct {
	User    string     `json:"user"`
	Domain  string     `json:"domain"`
	Bytes   int64      `json:"bytes"`
	Newest  *time.Time `json:"newest,omitempty"`
	LeftOut int        `json:"left_out,omitempty"`
}

func (f *MigrationMailFile) valid() bool {
	return f != nil && cpsource.UserPattern.MatchString(f.User) && validDomain(f.Domain) && f.Bytes > 0 && f.Bytes <= maxArchiveBytes && (f.Newest == nil || !f.Newest.IsZero()) && f.LeftOut >= 0
}

// mailFile is the summary in the migration's folder.
type mailFile struct {
	User         string           `json:"user"`
	Home         string           `json:"home,omitempty"` // when the file says it
	Boxes        []cpmove.MailBox `json:"boxes"`
	Others       map[string]int   `json:"others"`
	AccountBytes int64            `json:"account_bytes"`
	LeftOut      int              `json:"left_out"`
}

func (f mailFile) box(name string) cpmove.MailBox {
	if i := slices.IndexFunc(f.Boxes, func(b cpmove.MailBox) bool { return b.Name == name }); i >= 0 {
		return f.Boxes[i]
	}
	return cpmove.MailBox{Name: name}
}

// newest is the date of the newest message in boxes, nil without one.
func newest(boxes ...cpmove.MailBox) *time.Time {
	var at time.Time
	for _, b := range boxes {
		if b.Newest.After(at) {
			at = b.Newest
		}
	}
	if at.IsZero() {
		return nil
	}
	at = at.UTC()
	return &at
}

// The small files beside the mail, by their names in the migration's folder.
const (
	mailPartShadow   = "shadow"
	mailPartForwards = "forwards.json"
)

// fileForwards is what the file says of the domain's forwarders, as it is kept
// beside the mail. The file's own lines are not kept, not even for root: a
// forwarder to a program is written as its command, which can hold a secret
// (cpsource.Forward).
type fileForwards struct {
	Unread     []string           `json:"unread"`
	Forwarders []cpsource.Forward `json:"forwarders"`
	Default    cpsource.Forward   `json:"default"`
	DomainTo   string             `json:"domain_to"`
}

// readFileForwards reads the copies of cPanel's two files, each nil when the
// backup has none. What answers by itself stands among the forwarders there, as
// a program, and mailing lists are not read, so both parts are unread.
func readFileForwards(aliases, domainAliases []byte, domain string) fileForwards {
	out := fileForwards{Unread: []string{}, Forwarders: []cpsource.Forward{}}
	fallback, err := false, error(nil)
	if aliases != nil {
		out.Forwarders, out.Default, fallback, err = cpsource.ParseAliases(aliases, domain)
	}
	if err != nil || aliases == nil {
		out.Unread = append(out.Unread, OldPartForwarders)
	}
	if !fallback {
		out.Unread = append(out.Unread, OldPartDefault)
	}
	if domainAliases != nil {
		out.DomainTo, err = cpsource.ParseDomainAlias(domainAliases, domain)
	}
	if err != nil || domainAliases == nil {
		out.Unread = append(out.Unread, OldPartDomain)
	}
	out.Unread = append(out.Unread, OldPartAutoresponders, OldPartLists)
	for i, f := range out.Forwarders {
		out.Forwarders[i] = addressesOnly(f)
	}
	out.Default = addressesOnly(out.Default)
	return out
}

// addressesOnly drops what is no address from f.To: whatever has an @ in it is
// there, also a command in quotes that stands between addresses.
func addressesOnly(f cpsource.Forward) cpsource.Forward {
	all := len(f.To)
	if f.To = slices.DeleteFunc(f.To, func(to string) bool { return !validForwardAddress(to) }); len(f.To) < all {
		f.Kind = cpsource.ForwardUnknown
	}
	return f
}

// unpackedMail is what a file had, and whether it is of any use for domain:
// a mailbox, or at the least a forwarder. forwards is how many it has.
func unpackedMail(mail *cpmove.Mail, forwards int, domain string) (mailFile, error) {
	boxes, err := cpsource.ShadowMailboxes(mail.Shadow)
	switch {
	case errors.Is(err, cpsource.ErrTooManyMailboxes):
		return mailFile{}, mailFileFailure(err)
	case !mail.Owned:
		return mailFile{}, &MigrationError{Step: "mail_file", Detail: "The account " + mail.User + " in the backup file does not have the domain " + domain + ". What is needed is a backup of the account that has it."}
	}
	if len(mail.Boxes) == 0 && len(boxes) == 0 && forwards == 0 {
		return mailFile{}, &MigrationError{Step: "mail_file", Detail: "The backup file has no mailbox of " + domain + ": the account " + mail.User + " has none there, or the backup was made without its mail. What is needed is a full account backup (in cPanel: Files, Backup)."}
	}
	home := mail.Home
	// What a later copy over a connection is to find the mail by.
	if _, err := cpsource.MailFormsCommand(mail.User, home, domain); err != nil {
		home = ""
	}
	return mailFile{User: mail.User, Home: home, Boxes: mail.Boxes, Others: mail.Others, AccountBytes: mail.AccountBytes, LeftOut: mail.LeftOut}, nil
}

// mailFileFailure is what a person reads of a file that cpmove refused. What
// it says of a file is not in it: that can hold names and addresses.
func mailFileFailure(err error) error {
	switch {
	case errors.Is(err, cpsource.ErrTooManyMailboxes):
		return &MigrationError{Step: "mail_file", Detail: "The account in the backup file has more than 5,000 mailboxes, which is more than this server takes in one move."}
	case errors.Is(err, cpmove.ErrNotCPMove):
		return &MigrationError{Step: "mail_file", Detail: "The file is not a cPanel account backup: it has no cp/USER file for the account its top folder names. What is needed is the file that cPanel's full account backup made, cpmove-USER.tar.gz or backup-..._USER.tar.gz."}
	case errors.Is(err, cpmove.ErrLimit):
		return &MigrationError{Step: "mail_file", Detail: "The backup file holds more than this server takes: 2,000,000 entries of the domain's mail and 2,000,000 others, 32 GiB in one file, 4,096 bytes in one name, and 128 GiB or 64 times its own size once unpacked."}
	case errors.Is(err, cpmove.ErrArchive), errors.Is(err, cpmove.ErrUnsupported):
		return &MigrationError{Step: "mail_file", Detail: "The backup file is damaged, cut off, or in a form Sifruno does not read. It has to be the one whole .tar.gz (or .tar) that cPanel's full account backup makes. If its size differs from that of the file on the old server, it has to be downloaded again."}
	}
	return ErrUnavailable
}

// errMailFileCut is an upload that ended early.
var errMailFileCut = &MigrationError{Step: "mail_file", Detail: "The upload of the backup file stopped before its end (the connection ended, or it took longer than two hours)."}

// mailFileRoom is a file with more mail than there is room for, of which free
// was there when it began.
func mailFileRoom(free, margin uint64) error {
	return &MigrationError{Step: "space", Detail: "The mail in the backup file needs more than the " + byteSize(free) + " that is free on this server beyond the " + byteSize(margin) + " it always keeps free. The largest mailbox counts twice, since a copy needs its size again."}
}

// mailFileInodes is a file with more messages and folders than the filesystem
// takes, which can be full while there is much space left. places is how many it
// took when the unpacking began.
func mailFileInodes(places, margin uint64) error {
	return &MigrationError{Step: "space", Detail: fmt.Sprintf("The mail in the backup file is more files and folders than this server's disk can hold: it has places for %d more, beyond the %d it always keeps free. A place becomes free with each file that is deleted, however small it is.", places, margin)}
}

// What real mail does not come near: a mailbox here has 250 folders at most,
// and one folder of a mailbox is three on the disk.
const (
	maxBoxFolders  = 10_000
	maxFileFolders = 1_000_000
)

var (
	errBoxFolders  = &MigrationError{Step: "mail_file", Detail: "One mailbox in the backup file has more than 10,000 folders, which is more than this server takes."}
	errFileFolders = &MigrationError{Step: "mail_file", Detail: "The domain's mail in the backup file has more than 1,000,000 folders, which is more than this server takes."}
)

func validMailFile(in MailFileInput, actor string) bool {
	return in.Size > 0 && in.Size <= maxArchiveBytes && in.ExpectedRevision > 0 && validText(actor, 120)
}

// openMailFile takes the mail of the account's domain out of a backup file, as
// a migration. As with a website's file (openArchiveMigration) the upload runs
// outside migrateMu, with its id reserved.
func (s *store) openMailFile(ctx context.Context, id string, in MailFileInput, body io.Reader, actor string) (Migration, error) {
	if ctx == nil || body == nil || !validMailFile(in, actor) {
		return Migration{}, ErrInvalid
	}
	if s.migrate == nil {
		return Migration{}, ErrUnavailable
	}
	ready, cancel := backupContext(ctx, mailMoveTimeout)
	r, _, err := s.mailMoveReady(ready, id, in.ExpectedRevision)
	cancel()
	if err != nil {
		return Migration{}, err
	}
	domain := r.Account.Domain
	migration, err := s.reserveArchive(ctx)
	if err != nil {
		return Migration{}, err
	}
	defer func() {
		s.migrateMu.Lock()
		delete(s.uploading, migration)
		s.migrateMu.Unlock()
	}()
	work, cancel := backupContext(ctx, archiveUploadTimeout)
	defer cancel()
	file, err := s.migrate.SaveMailFile(work, migration, domain, in.Size, body)
	if err != nil {
		_ = s.migrate.Forget(migration)
		return Migration{}, err
	}
	m := migrationRecord{ID: migration, Via: ViaMailFile, Actor: actor, Reason: "bring the mailboxes of a website from a backup file", CreatedAt: time.Now().UTC(),
		MailFile: &MigrationMailFile{User: file.User, Domain: domain, Bytes: in.Size, Newest: newest(file.Boxes...), LeftOut: file.LeftOut}}
	s.migrateMu.Lock()
	defer s.migrateMu.Unlock()
	// Its id is in the answer and nowhere else. When nobody waits for that any
	// more (the upload was stopped, the page closed), nobody could end the
	// migration, and the hashes would stay for a day.
	if err = errMailFileCut; ctx.Err() == nil {
		err = s.putMigration(m)
	}
	if err != nil {
		_ = s.migrate.Forget(migration)
		return Migration{}, err
	}
	return m.view(), nil
}

// mailMigration reads a live migration that has the mail of domain: one to a
// cPanel server, or a backup file that was unpacked for this domain.
func (s *store) mailMigration(id, domain string) (migrationRecord, error) {
	m, err := s.migration(id, false)
	if err == nil && m.Via != ViaMailFile {
		if m, err = s.migration(id, true); err == nil && !m.cPanelServer() {
			err = ErrInvalid
		}
	} else if err == nil && m.MailFile.Domain != domain {
		err = ErrInvalid
	}
	if errors.Is(err, ErrNotFound) {
		err = ErrMailMoveEnded
	}
	if err != nil {
		return migrationRecord{}, err
	}
	return m, nil
}

// readMailFile is readOldMail for a backup file. It has no list of the
// mailboxes: they are those that have a folder and those that have a password.
func (s *store) readMailFile(m migrationRecord) (oldMail, error) {
	file, err := s.migrate.ReadMailFile(m)
	if err != nil {
		return oldMail{}, err
	}
	shadow, err := s.migrate.MailFilePart(m, mailPartShadow)
	if err != nil {
		return oldMail{}, err
	}
	defer clear(shadow)
	domain := m.MailFile.Domain
	out := oldMail{from: m, user: file.User, home: file.Home, others: []OldMailDomain{}, account: file.AccountBytes, maildir: map[string]bool{}, mdbox: map[string]bool{}, missing: map[string]int{}}
	out.hashes, err = cpsource.ParseMailShadow(shadow)
	out.unread = err != nil || shadow == nil
	locked, err := cpsource.ShadowMailboxes(shadow)
	if err != nil {
		return oldMail{}, mailFileFailure(err)
	}
	for _, b := range file.Boxes {
		out.boxes = append(out.boxes, cpsource.Mailbox{Name: b.Name, Domain: domain, UsedBytes: b.Bytes, Suspended: locked[b.Name]})
		out.maildir[b.Name], out.mdbox[b.Name], out.missing[b.Name] = b.Maildir, b.Mdbox, b.Missing
		delete(locked, b.Name)
	}
	for name, suspended := range locked {
		out.boxes = append(out.boxes, cpsource.Mailbox{Name: name, Domain: domain, Suspended: suspended})
	}
	slices.SortFunc(out.boxes, func(a, b cpsource.Mailbox) int { return strings.Compare(a.Name, b.Name) })
	for name, n := range file.Others {
		if validDomain(name) && name != domain {
			out.others = append(out.others, OldMailDomain{name, n})
		}
	}
	slices.SortFunc(out.others, func(a, b OldMailDomain) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}

// mailFileForwards is readOldForwards for a backup file.
func (s *store) mailFileForwards(m migrationRecord) oldForwards {
	var kept fileForwards
	raw, err := s.migrate.MailFilePart(m, mailPartForwards)
	if err != nil || json.Unmarshal(raw, &kept) != nil {
		return oldForwards{unread: []string{OldPartForwarders, OldPartDefault, OldPartDomain, OldPartAutoresponders, OldPartLists}}
	}
	return oldForwards{unread: kept.Unread, forwarders: kept.Forwarders, catchAll: kept.Default, domainTo: kept.DomainTo}
}

// mailFileEnded is a finished migration of this kind, in the broker's words. The
// mail goes after the answer (Forget).
const mailFileEnded = "The hashes of the passwords out of the backup file were deleted from this server. The mail that was unpacked of it is being deleted too, which can take some minutes."
