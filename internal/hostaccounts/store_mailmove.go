package hostaccounts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/cpsource"
)

// The broker's side of moving mailboxes (mailmove.go). What it changes here
// it changes under emailMu, as every email change; the old server is read
// before that lock is taken.

// ---- What is kept -----------------------------------------------------------

// mailMoveBucket keys each account's record by its id.
var mailMoveBucket = []byte("hostbroker-mailmove-v1")

type mailMoveRecord struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	// SourceHost is "" when all came from a backup file.
	SourceHost string `json:"source_host"`
	SourceUser string `json:"source_user"`
	// SourceHome is the home of SourceUser. A copy over a migration with the
	// WHM login goes by the two: it asks cPanel nothing, and so needs no login,
	// which is gone when the panel was restarted.
	SourceHome string          `json:"source_home,omitempty"`
	StartedAt  time.Time       `json:"started_at"`
	Actor      string          `json:"actor"`
	Mailboxes  []mailMoveEntry `json:"mailboxes"`
	// Journal is the account's newest email journal row when this was saved.
	// What later rows say happened after it (since).
	Journal uint64 `json:"journal"`
}

// mailMoveEntry is one mailbox the move made. MailID is Stalwart's id of it,
// "" when nothing proves that the mailbox is the move's to change: the broker
// was stopped before it knew the id, or a person may have set a password.
type mailMoveEntry struct {
	Name     string `json:"name"`
	MailID   string `json:"mail_id,omitempty"`
	State    string `json:"state"`
	Password string `json:"password"`
	Problem  string `json:"problem,omitempty"`
	Finish   string `json:"finish,omitempty"`
}

// again is whether the move may set the mailbox's password once more: it is
// this very mailbox, and no person has set one for it.
func (e mailMoveEntry) again() bool { return e.MailID != "" && e.State != MovedReady }

// needsNew is whether only a new password can finish it: the mail server did
// not take the old one and would not the next time, or a new one was chosen.
func (e mailMoveEntry) needsNew() bool {
	return e.Problem == MovedHashRefused || e.Password == PasswordNew
}

func (e mailMoveEntry) view() MovedMailbox {
	return MovedMailbox{Name: e.Name, State: e.State, Password: e.Password, Problem: e.Problem, Again: e.again(), Finish: e.Finish}
}

func (r mailMoveRecord) valid() bool {
	seen := map[string]bool{}
	for _, e := range r.Mailboxes {
		if !e.view().valid() || seen[e.Name] || e.MailID != "" && !stalwartID.MatchString(e.MailID) || e.MailID == "" && e.State == MovedReady {
			return false
		}
		seen[e.Name] = true
	}
	if _, err := cpsource.MailFormsCommand(r.SourceUser, r.SourceHome, r.Domain); r.SourceHome != "" && err != nil {
		return false
	}
	return idPattern.MatchString(r.AccountID) && validDomain(r.Domain) && cpsource.UserPattern.MatchString(r.SourceUser) && !r.StartedAt.IsZero() && validText(r.Actor, 120)
}

func (r mailMoveRecord) view() MailMove {
	out := MailMove{Domain: r.Domain, SourceHost: r.SourceHost, Mailboxes: []MovedMailbox{}}
	for _, e := range r.Mailboxes {
		out.Mailboxes = append(out.Mailboxes, e.view())
	}
	return out
}

func (r mailMoveRecord) index(name string) int {
	return slices.IndexFunc(r.Mailboxes, func(e mailMoveEntry) bool { return e.Name == name })
}

// live drops the entries whose mailbox is gone. One with another id is
// another mailbox, whatever its name.
func (r *mailMoveRecord) live(accounts []stalwartAccount) {
	r.Mailboxes = slices.DeleteFunc(r.Mailboxes, func(e mailMoveEntry) bool {
		return !slices.ContainsFunc(accounts, func(a stalwartAccount) bool { return a.Name == e.Name && (e.MailID == "" || a.ID == e.MailID) })
	})
}

// since takes in what the account's journal, rows, says of the unfinished
// mailboxes after the record was saved. A broker older than the record writes
// the journal and not the record, and one that was stopped may have written
// only the journal. A password row that nobody refused means that a person may
// have set one: from then on the move sets none there. So it is, too, when
// rows between have dropped out of the journal. A mailbox made or deleted
// since is not the move's.
func (r *mailMoveRecord) since(rows []EmailEvent) {
	leave := func(e *mailMoveEntry) { e.MailID, e.State, e.Problem = "", MovedNeedsPassword, MovedInterrupted }
	unknown := len(rows) == 0 || rows[0].Sequence > r.Journal+1
	for n, row := range rows {
		i := r.index(row.Mailbox)
		if row.Sequence <= r.Journal || i < 0 || r.Mailboxes[i].State == MovedReady || n+1 < len(rows) && rows[n+1].Action == "refused" {
			continue
		}
		switch row.Action {
		case "mailbox_password":
			leave(&r.Mailboxes[i])
		case "mailbox_created", "mailbox_deleted":
			r.Mailboxes = slices.Delete(r.Mailboxes, i, i+1)
		}
	}
	for i := range r.Mailboxes {
		if unknown && r.Mailboxes[i].State != MovedReady {
			leave(&r.Mailboxes[i])
		}
	}
}

// mailMoveIn is the account's record as it was saved, and whether it has one.
func mailMoveIn(tx *bolt.Tx, id string) (r mailMoveRecord, ok bool, err error) {
	b := tx.Bucket(mailMoveBucket)
	if b == nil {
		return r, false, nil
	}
	v := b.Get([]byte(id))
	if v == nil {
		return r, false, nil
	}
	d := json.NewDecoder(bytes.NewReader(v))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || !r.valid() || r.AccountID != id {
		return mailMoveRecord{}, false, ErrUnavailable
	}
	return r, true, nil
}

// mailMoveOf reads the account's record, an empty one when nothing was moved
// or the account has another domain since.
func (s *store) mailMoveOf(id, domain string) (mailMoveRecord, error) {
	out := mailMoveRecord{AccountID: id, Domain: domain}
	err := s.db.View(func(tx *bolt.Tx) error {
		r, ok, err := mailMoveIn(tx, id)
		if err != nil || !ok || r.Domain != domain {
			return err
		}
		rows, err := emailRows(tx, id)
		if err != nil {
			return err
		}
		r.since(rows)
		out = r
		return nil
	})
	return out, err
}

// mailMoveAccount keeps the account and the home that a look found for what
// was moved from the same server before: either can have another name there
// since. Nothing else of the record changes, and in the one step that reads it,
// so that a move at the same time loses nothing. An account without a mailbox
// of the domain has none of its mail.
//
// What came from backup files alone names no server. It takes the two from any
// that has mailboxes of the domain, where the administrator is signed in as
// root: with the WHM login a copy goes by them (source), and a file can be
// without the home, or of an account that has another name since. The record
// goes on without a server, as its mailboxes came from none.
//
// A look into a backup file changes nothing: a file does not say which server
// it is from, and a copy from it goes by its own account and home.
func (s *store) mailMoveAccount(id, domain string, old oldMail) error {
	if len(old.boxes) == 0 || old.from.Via == ViaMailFile {
		return nil
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		r, ok, err := mailMoveIn(tx, id)
		if err != nil || !ok || r.Domain != domain || r.SourceHost != "" && r.SourceHost != old.host || r.SourceUser == old.user && r.SourceHome == old.home {
			return err
		}
		if r.SourceUser, r.SourceHome = old.user, old.home; !r.valid() {
			return ErrUnavailable
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return tx.Bucket(mailMoveBucket).Put([]byte(id), raw)
	})
}

// putMailMove keeps the record; one without mailboxes goes.
func (s *store) putMailMove(r mailMoveRecord) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(mailMoveBucket)
		if err != nil {
			return err
		}
		if len(r.Mailboxes) == 0 {
			return b.Delete([]byte(r.AccountID))
		}
		rows, err := emailRows(tx, r.AccountID)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			r.Journal = rows[len(rows)-1].Sequence
		}
		if !r.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		return b.Put([]byte(r.AccountID), raw)
	})
}

// mailMoveForget drops what is kept of the move of one mailbox, or with name
// "" of all the account's, after the mailbox went. What is left when it fails
// is harmless, a key to a mailbox that is gone, so that the change it follows
// does not fail with it. A copy of old mail into it ends first.
func (s *store) mailMoveForget(id, domain, name string) {
	r, err := mailMoveRecord{AccountID: id}, error(nil)
	if name != "" {
		r, err = s.mailMoveOf(id, domain)
		r.Mailboxes = slices.DeleteFunc(r.Mailboxes, func(e mailMoveEntry) bool { return e.Name == name })
	}
	if err == nil {
		err = s.putMailMove(r)
	}
	// After the record, without which none begins.
	s.copies.end(id, name, map[bool]string{true: CopyEmailOff, false: CopyMailboxGone}[name == ""])
	if s.moveFiles != nil {
		err = errors.Join(err, s.moveFiles.Forget(id, name))
	}
	if err != nil {
		logFailure("email", id, "remove what a mailbox move kept", ErrUnavailable)
	}
}

// ---- The old server ---------------------------------------------------------

// oldMail is what the old server has for a domain, through the migration
// from. hashes are credentials.
type oldMail struct {
	from             migrationRecord
	host, user, home string
	boxes            []cpsource.Mailbox
	others           []OldMailDomain
	account          int64
	hashes           map[string]cpsource.PasswordHash
	unread           bool
	maildir, mdbox   map[string]bool
	missing          map[string]int // messages that a backup file only names
}

// password is whether the mailbox's old password can come along: not one of
// a mailbox that is shut on the old server, which would open here.
func (o oldMail) password(b cpsource.Mailbox) (cpsource.PasswordHash, bool) {
	hash, ok := o.hashes[b.Name]
	return hash, ok && !b.Suspended
}

// readOldMail reads the domain's mailboxes and password hashes on the old
// server, or in a backup file of it, and with forms how their mail is kept. The
// domain may be any of the old account's; the account is the one that has it.
// answers are WHM's, for a migration with its login (cpanelAnswer).
func (s *store) readOldMail(ctx context.Context, migration, domain string, answers *CPanelAnswers, forms bool) (_ oldMail, err error) {
	s.migrateMu.Lock()
	m, err := s.mailMigration(migration, domain)
	s.migrateMu.Unlock()
	if err != nil {
		return oldMail{}, err
	}
	if m.Via == ViaMailFile {
		if answers != nil {
			return oldMail{}, ErrInvalid
		}
		return s.readMailFile(m)
	}
	defer func() {
		// The commands below did not end in time.
		if err == ErrUnavailable {
			err = &MigrationError{Step: "no_answer"}
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, mailMoveSourceTimeout)
	defer cancel()
	user, home, err := s.oldOwner(ctx, m, domain, answers)
	if errors.Is(err, cpsource.ErrNoDomain) {
		return oldMail{}, &MigrationError{Step: "mail_domain", Detail: "The old server has no account with the domain " + domain + "."}
	}
	if err != nil {
		return oldMail{}, err
	}
	out := oldMail{from: m, host: m.Host, user: user, home: home, others: []OldMailDomain{}}

	command, err := cpsource.MailboxesCommand(user)
	if err != nil {
		return oldMail{}, ErrInvalid
	}
	raw, err := s.cpanelAnswer(ctx, m, answers, func(a *CPanelAnswers) json.RawMessage { return a.Mailboxes }, command)
	if err != nil {
		return oldMail{}, err
	}
	all, account, err := cpsource.ParseMailboxes(raw)
	var refused *cpsource.MailError
	switch {
	case errors.As(err, &refused):
		return oldMail{}, &MigrationError{Step: "mail_list", Detail: strings.TrimSpace("cPanel does not list the mailboxes of the account " + user + ". " + refused.Reason)}
	case errors.Is(err, cpsource.ErrTooManyMailboxes):
		return oldMail{}, &MigrationError{Step: "mail_list", Detail: "The account " + user + " has more than 5,000 mailboxes on the old server."}
	case err != nil:
		return oldMail{}, &MigrationError{Step: "cpanel_output", Detail: "The old server's list of mailboxes could not be read (UAPI Email::list_pops_with_disk)."}
	}
	out.account = account
	others := map[string]int{}
	for _, b := range all {
		switch {
		case b.Domain == domain:
			out.boxes = append(out.boxes, b)
		case validDomain(b.Domain): // and no IP address, which no website has
			others[b.Domain]++
		}
	}
	for name, n := range others {
		out.others = append(out.others, OldMailDomain{name, n})
	}
	slices.SortFunc(out.others, func(a, b OldMailDomain) int { return strings.Compare(a.Domain, b.Domain) })
	slices.SortFunc(out.boxes, func(a, b cpsource.Mailbox) int { return strings.Compare(a.Name, b.Name) })
	if len(out.boxes) == 0 {
		return out, nil
	}

	if command, err = cpsource.MailShadowCommand(user, home, domain); err != nil {
		return oldMail{}, ErrInvalid
	}
	raw, ok, err := s.oldMailFile(ctx, m, command)
	if err != nil {
		return oldMail{}, err
	}
	if out.unread = !ok; ok {
		out.hashes, err = cpsource.ParseMailShadow(raw)
		out.unread = err != nil
	}
	if !forms {
		return out, nil
	}
	if command, err = cpsource.MailFormsCommand(user, home, domain); err != nil {
		return oldMail{}, ErrInvalid
	}
	raw, _, err = s.oldMailFile(ctx, m, command)
	if err != nil {
		return oldMail{}, err
	}
	out.maildir, out.mdbox = cpsource.ParseMailForms(raw, home, domain)
	return out, nil
}

// cPanelServer is whether m leads to a cPanel server, over SSH or with its WHM
// login: not a backup file, and not a server without cPanel.
func (m migrationRecord) cPanelServer() bool { return m.Via == "" || m.Via == ViaWHM }

// oldOwner is the old server's account that has the domain, and its home. The
// error is cpsource.ErrNoDomain when none has.
func (s *store) oldOwner(ctx context.Context, m migrationRecord, domain string, answers *CPanelAnswers) (user, home string, err error) {
	command, err := cpsource.DomainUserDataCommand(domain)
	if err != nil {
		return "", "", ErrInvalid
	}
	raw, err := s.cpanelAnswer(ctx, m, answers, func(a *CPanelAnswers) json.RawMessage { return a.Site }, command)
	if err != nil {
		return "", "", err
	}
	if m.Via == ViaWHM {
		// Not the broker asked for this domain.
		user, home, err = cpsource.ParseOwnerOf(raw, domain)
	} else {
		user, home, err = cpsource.ParseOwner(raw)
	}
	if err != nil && !errors.Is(err, cpsource.ErrNoDomain) {
		err = &MigrationError{Step: "cpanel_output", Detail: "The old server's details of the domain could not be read (WHM API 1 domainuserdata)."}
	}
	return user, home, err
}

// oldMailFile runs a command on the old account's files. Its failure is no
// error, since the file may not be there, and nothing it printed goes into an
// error: only what ssh itself says when it did not get to run it.
func (s *store) oldMailFile(ctx context.Context, m migrationRecord, command string) ([]byte, bool, error) {
	stdout := &limitBuffer{max: cpsource.MaxOutput}
	said, code, err := s.migrate.Remote(ctx, m, command, nil, stdout, migrateRemoteTimeout)
	switch {
	case err != nil:
		return nil, false, ErrUnavailable
	case code == 255:
		return nil, false, sshFailure("connect", said)
	}
	return stdout.b, code == 0, nil
}

// oldForwardAnswer is what the old server says of one part of OldForwarding:
// command's output, or for a migration with the WHM login what the panel got.
func (s *store) oldForwardAnswer(ctx context.Context, m migrationRecord, answers *CPanelAnswers, part, command string) ([]byte, bool, error) {
	if m.Via != ViaWHM {
		return s.oldMailFile(ctx, m, command)
	}
	raw, err := s.cpanelAnswer(ctx, m, answers, func(a *CPanelAnswers) json.RawMessage {
		return map[string]json.RawMessage{OldPartForwarders: a.Forwarders, OldPartDefault: a.DefaultAddress, OldPartDomain: a.DomainForwarder, OldPartAutoresponders: a.Autoresponders, OldPartLists: a.MailingLists}[part]
	}, command)
	return raw, err == nil, nil
}

// mailMoveBound is the size of a request to look or to bring mailboxes: large,
// for WHM's answers, only while a migration with the WHM login is open.
func (s *store) mailMoveBound(small, large int64) int64 {
	items, err := s.migrationRecords()
	if err == nil && slices.ContainsFunc(items, func(m migrationRecord) bool { return m.Via == ViaWHM && m.Pinned != "" && !m.expired(time.Now().UTC()) }) {
		return large
	}
	return small
}

// ---- The operations ---------------------------------------------------------

// mailMove reads what was moved and is still here. A mailbox that is gone is
// not, though the record may say so: when it was deleted by hand, or the
// answer to that was lost. While the mail server does not answer, or not soon,
// the record has to do.
func (s *store) mailMove(ctx context.Context, id string) (MailMove, error) {
	if ctx == nil {
		return MailMove{}, ErrInvalid
	}
	account, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return MailMove{}, err
	}
	r, err := s.mailMoveOf(id, account.Account.Domain)
	if err != nil {
		return MailMove{}, ErrUnavailable
	}
	if len(r.Mailboxes) == 0 || s.mail == nil {
		return s.mailMoveView(id, r), nil
	}
	wait := mailMoveCheckTimeout
	if s.mailCopyRuns() {
		wait = mailCopyBusyRead
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	select {
	case s.emailReads <- struct{}{}:
		defer func() { <-s.emailReads }()
	case <-ctx.Done():
		return s.mailMoveView(id, r), nil
	}
	if _, accounts, err := s.hostedEmail(ctx, r.Domain); err == nil || errors.Is(err, ErrEmailNotHosted) {
		r.live(accounts)
	}
	return s.mailMoveView(id, r), nil
}

// mailMoveReady is the account of a look or a move, active, at the caller's
// revision and with its email on, before the old server is asked for
// anything.
func (s *store) mailMoveReady(ctx context.Context, id string, revision uint64) (record, mailState, error) {
	if s.mail == nil || s.moveFiles == nil {
		return record{}, mailState{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, revision, true, true)
	if err != nil {
		return record{}, mailState{}, err
	}
	select {
	case s.emailReads <- struct{}{}:
		defer func() { <-s.emailReads }()
	case <-ctx.Done():
		return record{}, mailState{}, ErrUnavailable
	}
	m, err := s.emailSeen(ctx, r.Account.Domain, "")
	return r, m, err
}

// lookMailMove says which addresses of the account's domain the old server
// has and what bringing them would make here. It changes nothing but the
// account that the mail of those brought before is copied from, when that has
// another name or home there since.
func (s *store) lookMailMove(ctx context.Context, id string, in MailMoveLookInput, actor string) (MailMoveLook, error) {
	if ctx == nil || !validMailMoveLook(in) || !validText(actor, 120) {
		return MailMoveLook{}, ErrInvalid
	}
	ctx, cancel := backupContext(ctx, mailMoveTimeout)
	defer cancel()
	r, m, err := s.mailMoveReady(ctx, id, in.ExpectedRevision)
	if err != nil {
		return MailMoveLook{}, err
	}
	domain := r.Account.Domain
	old, err := s.readOldMail(ctx, in.Migration, domain, in.CPanel, true)
	if err != nil {
		return MailMoveLook{}, err
	}
	moved, err := s.mailMoveOf(id, domain)
	if err != nil {
		return MailMoveLook{}, ErrUnavailable
	}
	moved.live(m.accounts)
	var forwards oldForwards
	var file *MailMoveFile
	if old.from.Via == ViaMailFile {
		forwards = s.mailFileForwards(old.from)
		file = &MailMoveFile{Newest: old.from.MailFile.Newest, LeftOut: old.from.MailFile.LeftOut}
	} else {
		forwards = s.readOldForwards(ctx, old.from, in.CPanel, old.user, domain)
	}
	forwarding := oldForwarding(ctx, domain, old.boxes, forwards, m)
	out := MailMoveLook{File: file, Domain: domain, SourceHost: old.host, SourceUser: old.user, Mailboxes: []OldMailbox{}, Others: old.others, AccountBytes: uint64(old.account), PasswordsUnread: old.unread, Forwarding: forwarding}
	for _, b := range old.boxes {
		box := OldMailbox{Name: b.Name, Status: OldMailboxFree, UsedBytes: uint64(b.UsedBytes), QuotaBytes: uint64(b.QuotaBytes), SizeMB: movedSizeMB(uint64(b.QuotaBytes), uint64(b.UsedBytes)), Password: PasswordNew, Suspended: b.Suspended, Missing: old.missing[b.Name]}
		if _, ok := old.password(b); ok {
			box.Password = PasswordOld
		}
		switch i := moved.index(b.Name); {
		case !validMailboxName(b.Name):
			box.Status = OldMailboxName
		case i >= 0 && moved.Mailboxes[i].again():
			box.Status, box.Problem = OldMailboxUnfinished, moved.Mailboxes[i].Problem
			if moved.Mailboxes[i].needsNew() {
				box.Password = PasswordNew
			}
		case i >= 0 && moved.Mailboxes[i].State == MovedReady:
			box.Status = OldMailboxMoved
		case m.hasAccount(b.Name):
			box.Status = OldMailboxTaken
		case m.hasList(m.domain.ID, b.Name):
			box.Status = OldMailboxForwarder
		}
		switch {
		case old.mdbox[b.Name] && old.maildir[b.Name]:
			box.Format = "both"
		case old.mdbox[b.Name]:
			box.Format = "mdbox"
		}
		out.Mailboxes = append(out.Mailboxes, box)
	}
	if s.mailMoveAccount(id, domain, old) != nil {
		return MailMoveLook{}, ErrUnavailable
	}
	return out, nil
}

// bringMailboxes makes the mailboxes here, with their old passwords or the
// ones the administrator typed. All that can be refused is refused before
// the first is made. When the mail server stops in the middle, those made
// stay and the error names the one that was not finished.
func (s *store) bringMailboxes(ctx context.Context, id string, in MailMoveInput, actor string) (_ MailMove, err error) {
	defer func() {
		// What goes wrong with a mailbox names it. This came before the first.
		if err == ErrUnavailable {
			err = ErrMailMoveNotStarted
		}
	}()
	if ctx == nil || !validMailMove(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	ctx, cancel := backupContext(ctx, mailMoveTimeout)
	defer cancel()
	r, _, err := s.mailMoveReady(ctx, id, in.ExpectedRevision)
	if err != nil {
		return MailMove{}, err
	}
	// The hashes are read again for each request: the broker keeps none, but
	// those that a backup file had (mailfile.go).
	old, err := s.readOldMail(ctx, in.Migration, r.Account.Domain, in.CPanel, false)
	if err != nil {
		return MailMove{}, err
	}
	hashes := make([]cpsource.PasswordHash, len(in.Mailboxes))
	for n, pick := range in.Mailboxes {
		i := slices.IndexFunc(old.boxes, func(b cpsource.Mailbox) bool { return b.Name == pick.Name })
		if i < 0 {
			return MailMove{}, &MailboxError{ErrMailMoveChanged, pick.Name}
		}
		if pick.Password == PasswordNew {
			continue
		}
		hash, ok := old.password(old.boxes[i])
		if !ok {
			return MailMove{}, &MailboxError{ErrMailMoveChanged, pick.Name}
		}
		hashes[n] = hash
	}

	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return MailMove{}, err
	}
	defer done()
	// One that was cut off is shut before anything else, for the same reason
	// as in setMailboxPassword.
	if s.mailMoveFollow(ctx, id) != nil {
		return MailMove{}, ErrUnavailable
	}
	m, err := s.emailSeen(work, r.Account.Domain, "")
	if err != nil {
		return MailMove{}, err
	}
	move, err := s.mailMoveOf(id, m.domain.Name)
	if err != nil {
		return MailMove{}, ErrUnavailable
	}
	move.live(m.accounts)
	allowance, ok, err := s.emailAllowance(id)
	if err != nil {
		return MailMove{}, ErrUnavailable
	}
	total, count := mailboxTotalMB(m.boxes), len(m.boxes)
	for _, pick := range in.Mailboxes {
		total += uint64(pick.SizeMB)
		if i := move.index(pick.Name); i >= 0 && move.Mailboxes[i].again() {
			if pick.Password == PasswordOld && move.Mailboxes[i].needsNew() {
				return MailMove{}, &MailboxError{ErrMailMoveChanged, pick.Name}
			}
			for _, a := range m.boxes {
				if a.ID == move.Mailboxes[i].MailID {
					total -= sizeMB(a.QuotaBytes)
				}
			}
			continue
		}
		count++
		if m.hasAccount(pick.Name) {
			return MailMove{}, &MailboxError{ErrMailboxTaken, pick.Name}
		}
		if m.hasList(m.domain.ID, pick.Name) {
			return MailMove{}, &MailboxError{ErrForwarderTaken, pick.Name}
		}
	}
	if count > maxMailboxes {
		return MailMove{}, ErrMailboxLimit
	}
	if !ok || total > uint64(allowance) {
		return MailMove{}, ErrEmailAllowance
	}
	move.Actor = actor
	if old.from.Via != ViaMailFile || move.SourceUser == "" {
		// A backup file does not know the server, and does not take the place
		// of what a connection to it said.
		move.SourceHost, move.SourceUser, move.SourceHome = old.host, old.user, old.home
	}
	if move.StartedAt.IsZero() {
		move.StartedAt = time.Now().UTC()
	}
	for n, pick := range in.Mailboxes {
		if err := s.bringMailbox(ctx, m, &move, pick, hashes[n]); err != nil {
			return MailMove{}, &MailboxError{err, pick.Name}
		}
	}
	return s.mailMoveView(id, move), nil
}

// randomMailPassword is a password nobody is told.
func randomMailPassword() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// errHashOpens: the mail server took a hash as the password itself.
var errHashOpens = errors.New("the text of a password hash opens the mailbox")

// bringMailbox makes one mailbox, or finishes one a stopped try left, with
// emailMu held. It has a password only the broker knows, or the one the
// administrator typed, until its copy key is made and on the disk; then it
// gets the old one. Whatever goes wrong after it exists, it is left with a
// password nobody knows.
func (s *store) bringMailbox(ctx context.Context, m mailState, move *mailMoveRecord, pick BringMailbox, hash cpsource.PasswordHash) error {
	work, cancel := emailWork(ctx)
	defer cancel()
	first, err := randomMailPassword()
	if err != nil {
		return err
	}
	if pick.Password == PasswordNew {
		first = pick.NewPassword
	}
	address := pick.Name + "@" + m.domain.Name
	size := uint64(pick.SizeMB) * bytesPerMiB
	event := EmailEvent{AccountID: move.AccountID, Domain: m.domain.Name, Action: "mailbox_created", Mailbox: pick.Name, SizeMB: pick.SizeMB, Actor: move.Actor}
	before := slices.Clone(move.Mailboxes)
	i := move.index(pick.Name)
	if i < 0 || move.Mailboxes[i].MailID == "" {
		if err := s.webmailClean(work, address); err != nil {
			return err
		}
	}
	if i >= 0 {
		// The mailbox of a stopped try: its size may be another now.
		id := move.Mailboxes[i].MailID
		if slices.ContainsFunc(m.boxes, func(a stalwartAccount) bool { return a.ID == id && a.QuotaBytes != size }) {
			quota := event
			quota.Action = "mailbox_quota"
			if s.emailJournaled(quota, func() error { return s.mail.SetQuota(work, id, size) }) != nil {
				return ErrMailMoveStopped
			}
		}
		event.Action, event.SizeMB = "mailbox_password", 0
	} else {
		i = len(move.Mailboxes)
		move.Mailboxes = append(move.Mailboxes, mailMoveEntry{Name: pick.Name})
	}
	e := &move.Mailboxes[i]
	e.State, e.Password, e.Problem = MovedMaking, pick.Password, ""
	if s.putMailMove(*move) != nil {
		return ErrMailMoveUnsaved
	}

	var kept error
	err = s.emailJournaled(event, func() (err error) {
		if e.MailID == "" {
			err = s.createMoved(work, m.domain.ID, move, e, first, size)
		} else if s.putMailMove(*move) != nil {
			// The row above is the move's own, not a person's.
			return ErrUnavailable
		} else {
			err = s.mail.SetPassword(work, e.MailID, first)
		}
		if err != nil {
			return err
		}
		key, err := s.mail.CreateCopyKey(work, address, first)
		if err != nil {
			return err
		}
		if kept = s.moveFiles.SaveKey(move.AccountID, pick.Name, key); kept != nil {
			return ErrUnavailable
		}
		if pick.Password == PasswordNew {
			return nil
		}
		if err = s.mail.SetPassword(work, e.MailID, hash.Text()); err != nil {
			return ErrUnavailable
		}
		opens, err := s.mail.SignsIn(work, address, hash.Text())
		if err == nil && opens {
			err = errHashOpens
		}
		if err == nil {
			return nil
		}
		// Before anything else, and before anyone is answered.
		if s.closeMoved(ctx, e) != nil || err != errHashOpens {
			return ErrUnavailable
		}
		return nil
	})
	switch {
	case err == nil && e.State == MovedMaking:
		e.State = MovedReady
	case err == nil:
		e.Problem = MovedHashRefused
	case emailRefused(err):
		// Nothing was made or changed.
		move.Mailboxes = before
	case e.MailID != "" && e.State == MovedMaking:
		_ = s.closeMoved(ctx, e)
	}
	saved := s.putMailMove(*move)
	switch {
	case emailRefused(err) && saved == nil:
		return err
	case err != nil || saved != nil:
		// The follower closes one that is still being made.
		if s.emailWake != nil {
			s.emailWake()
		}
		if kept != nil || saved != nil {
			return ErrMailMoveUnsaved
		}
		return ErrMailMoveStopped
	}
	return nil
}

// createMoved makes the mailbox and records Stalwart's id of it. The name was
// free when this change began, and only this change runs, so a mailbox that
// has it now is this one, also when the answer to its making was lost.
func (s *store) createMoved(ctx context.Context, domainID string, move *mailMoveRecord, e *mailMoveEntry, password string, size uint64) error {
	made := s.mail.CreateMailbox(ctx, domainID, e.Name, password, size)
	if made != nil && emailRefused(made) {
		return made
	}
	accounts, err := s.mail.Accounts(ctx, domainID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(accounts, func(a stalwartAccount) bool { return a.Name == e.Name && a.Type == "User" })
	if i < 0 {
		return ErrUnavailable
	}
	e.MailID = accounts[i].ID
	if s.putMailMove(*move) != nil {
		return ErrUnavailable
	}
	return made
}

// closeMoved gives a mailbox whose making went wrong a password nobody
// knows, on a time of its own.
func (s *store) closeMoved(ctx context.Context, e *mailMoveEntry) error {
	password, err := randomMailPassword()
	if err != nil {
		return err
	}
	work, cancel := emailWork(ctx)
	defer cancel()
	if err = s.mail.SetPassword(work, e.MailID, password); err != nil {
		return err
	}
	e.State, e.Problem = MovedNeedsPassword, MovedInterrupted
	return nil
}

// mailMoveFollow closes the mailboxes that were being made when the broker or
// the mail server stopped, with emailMu held (emailFollower).
func (s *store) mailMoveFollow(ctx context.Context, id string) error {
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	move, err := s.mailMoveOf(id, r.Account.Domain)
	if err != nil {
		return err
	}
	making := func(e mailMoveEntry) bool { return e.State == MovedMaking }
	if !slices.ContainsFunc(move.Mailboxes, making) {
		return nil
	}
	work, cancel := emailWork(ctx)
	defer cancel()
	_, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if errors.Is(err, ErrEmailOff) {
		return nil
	}
	if err != nil && !errors.Is(err, ErrEmailNotHosted) {
		return err
	}
	move.live(accounts)
	for i := range move.Mailboxes {
		e := &move.Mailboxes[i]
		if !making(*e) {
			continue
		}
		if e.MailID == "" {
			// It may be another's: nothing says who made it. Its password
			// stays as it is.
			e.State, e.Problem = MovedNeedsPassword, MovedInterrupted
		} else if err = s.closeMoved(ctx, e); err != nil {
			return err
		}
	}
	return s.putMailMove(move)
}

// mailMoveSettled notes that a person gave the mailbox a password, and makes
// the copy key that its making may not have come to: with no password known
// here there is none later, and no way to bring its old mail. It is done
// after the password is set, so that the record never says "ready" too soon;
// until then, and when it fails, the journal's row says enough (since).
func (s *store) mailMoveSettled(ctx context.Context, id, domain string, box stalwartAccount, password string) {
	move, err := s.mailMoveOf(id, domain)
	if i := move.index(box.Name); err == nil && i >= 0 && move.Mailboxes[i].State != MovedReady {
		key, failed := s.mail.CreateCopyKey(ctx, box.Name+"@"+domain, password)
		if failed == nil {
			if failed = s.moveFiles.SaveKey(id, box.Name, key); failed != nil {
				// Without its secret nobody could remove it later.
				_ = s.mail.RemoveCopyKey(ctx, box.Name+"@"+domain, key)
			}
		}
		if failed != nil {
			logFailure("email", id, "make the key for the old mail of a mailbox that was moved here", ErrUnavailable)
		}
		move.Mailboxes[i] = mailMoveEntry{Name: box.Name, MailID: box.ID, State: MovedReady, Password: PasswordNew}
		err = s.putMailMove(move)
	}
	if err != nil {
		logFailure("email", id, "note the new password of a mailbox that was moved here", ErrUnavailable)
	}
}
