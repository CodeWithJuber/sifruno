package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// The broker's side of the email operations (email.go). One email change
// runs at a time (emailMu), outside mu, so its checks hold until Stalwart
// has made it. The mail domain is always the account's own, and every
// Stalwart id a change names was read in the same operation from that
// domain.

const (
	// emailPanelDomain is the installer's own domain in Stalwart, which holds
	// the broker's service account. No account's email is ever that domain.
	emailPanelDomain = "panel.sifruno.internal"
	// emailTimeout bounds one operation's calls to Stalwart.
	emailTimeout = 40 * time.Second
	bytesPerMiB  = 1 << 20
)

// emailKeyWait is how long enable waits for the domain's DKIM keys, which
// Stalwart makes shortly after the domain.
var emailKeyWait, emailKeyPoll = 5 * time.Second, 200 * time.Millisecond

// stalwartDomain is a domain Stalwart has; ZoneFile is its zone text, and
// CatchAll the address that gets the mail for those that do not exist.
type stalwartDomain struct{ ID, Name, ZoneFile, CatchAll string }

// stalwartList is one mailing list of a domain: a forwarder, or one made by
// hand.
type stalwartList struct {
	ID, Name string
	To       []string
}

// stalwartAccount is one account of a domain: a mailbox, or something made
// by hand (a group, a mailbox without a size).
type stalwartAccount struct {
	ID, Name, Type        string
	QuotaBytes, UsedBytes uint64
	CreatedAt             time.Time
	Suspended             bool
}

// mailSystem is Stalwart's management API (email_linux.go); tests use a
// fake. Every call answers ErrEmailOff when the API key file is not there.
type mailSystem interface {
	// Domain reads one domain; false when Stalwart has none of that name.
	Domain(ctx context.Context, name string) (stalwartDomain, bool, error)
	CreateDomain(ctx context.Context, name string) error
	DestroyDomain(ctx context.Context, id string) error
	// Accounts lists every account of the domain, and only of it.
	Accounts(ctx context.Context, domainID string) ([]stalwartAccount, error)
	CreateMailbox(ctx context.Context, domainID, name, password string, size uint64) error
	SetPassword(ctx context.Context, accountID, password string) error
	SetQuota(ctx context.Context, accountID string, size uint64) error
	// SetSuspended stops or restores signing in and sending; mail still
	// arrives.
	SetSuspended(ctx context.Context, accountIDs []string, suspended bool) error
	DestroyAccounts(ctx context.Context, ids []string) error
	// DKIMKeys lists the domain's signing keys, and only its own.
	DKIMKeys(ctx context.Context, domainID string) ([]string, error)
	DestroyDKIMKeys(ctx context.Context, ids []string) error
	// Lists reads every mailing list of the domain, and only of it. It
	// answers errStalwartForbidden when the broker's role is an older
	// release's.
	Lists(ctx context.Context, domainID string) ([]stalwartList, error)
	CreateList(ctx context.Context, domainID, name string, to []string) error
	SetListRecipients(ctx context.Context, listID string, to []string) error
	DestroyLists(ctx context.Context, ids []string) error
	// SetCatchAll names the domain's catch-all; "" turns it off.
	SetCatchAll(ctx context.Context, domainID, address string) error
}

// emailError keeps the errors a caller acts on and makes the rest
// ErrUnavailable.
func emailError(err error) error {
	for _, known := range []error{ErrEmailOff, ErrEmailDomainTaken, ErrMailboxTaken, ErrForwarderTaken, ErrMailboxPasswordWeak} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrUnavailable
}

// ---- Reading ------------------------------------------------------------

// mailDomain reads the account's domain from Stalwart. The installer's own
// domain is never an account's.
func (s *store) mailDomain(ctx context.Context, name string) (stalwartDomain, bool, error) {
	d, found, err := s.mail.Domain(ctx, name)
	if err != nil || name == emailPanelDomain {
		return stalwartDomain{}, false, err
	}
	return d, found, nil
}

// mailboxAccounts are the accounts that are mailboxes as this panel makes
// them, by name: a user with a name of the pattern and a size. Anything
// else in the domain was made by hand: it is not listed, counted or changed
// one by one, but suspend reaches every user and disable removes everything.
func mailboxAccounts(accounts []stalwartAccount) []stalwartAccount {
	var out []stalwartAccount
	for _, a := range accounts {
		if a.Type == "User" && validMailboxName(a.Name) && a.QuotaBytes > 0 {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b stalwartAccount) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// forwarderLists are the mailing lists that are forwarders as this panel
// makes them, by name. Any other was made by hand, as in mailboxAccounts.
func forwarderLists(lists []stalwartList) []stalwartList {
	var out []stalwartList
	for _, l := range lists {
		if validForwarder(l.Name, l.To) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b stalwartList) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// mailLists reads the domain's mailing lists; off says that the broker's
// key may not, so that it never made one either.
func (s *store) mailLists(ctx context.Context, domainID string) (lists []stalwartList, off bool, err error) {
	lists, err = s.mail.Lists(ctx, domainID)
	if errors.Is(err, errStalwartForbidden) {
		return nil, true, nil
	}
	return lists, false, err
}

// sizeMB is a mailbox's size in MiB, rounded up.
func sizeMB(size uint64) uint64 {
	mb := size / bytesPerMiB
	if size%bytesPerMiB != 0 {
		mb++
	}
	return min(mb, math.MaxUint32)
}

func mailboxTotalMB(boxes []stalwartAccount) uint64 {
	var total uint64
	for _, a := range boxes {
		total += sizeMB(a.QuotaBytes)
	}
	return total
}

// email reads the account's email. While Stalwart does not answer, an
// account whose journal says its email is off is answered so (Unanswered),
// for dnsZone's reasons: a domain is only ever made after its row is
// journaled (emailJournaled).
//
// Stalwart answers four requests of the broker's at once and refuses a
// fifth. Reads wait for one of maxEmailReads slots, so however many pages
// are open, a change (one at a time, under emailMu) and a certificate's
// reload always have theirs, and a suspend reaches the mailboxes.
func (s *store) email(ctx context.Context, id string) (EmailDomain, error) {
	if ctx == nil {
		return EmailDomain{}, ErrInvalid
	}
	if s.mail == nil {
		return EmailDomain{}, ErrUnavailable
	}
	select {
	case s.emailReads <- struct{}{}:
		defer func() { <-s.emailReads }()
	case <-ctx.Done():
		return EmailDomain{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return EmailDomain{}, err
	}
	out, err := s.readEmail(ctx, r)
	if err != nil {
		if events, e := s.emailEvents(id); e == nil && emailOffByJournal(events) {
			return EmailDomain{Available: true, Domain: r.Account.Domain, Mailboxes: []Mailbox{}, Forwarders: []Forwarder{}, Records: []DNSRecordSet{}, Recent: events, Unanswered: true}, nil
		}
		return EmailDomain{}, err
	}
	return out, nil
}

// emailOffByJournal is whether the journal's last word is that the account
// has no email here. A change Stalwart refused, two rows, says nothing about
// that: a domain another account has is refused, and email stays off.
func emailOffByJournal(events []EmailEvent) bool {
	left := events
	for n := len(left); n >= 2 && left[n-1].Action == "refused"; n = len(left) {
		left = left[:n-2]
	}
	if len(left) == 0 {
		// Only a journal that still has its first row can say never.
		return len(events) == 0 || events[0].Sequence == 1
	}
	return left[len(left)-1].Action == "disabled"
}

// readEmail reads the account's domain, mailboxes, forwarders and journal
// rows. A
// hosted domain without an allowance record (only a change made outside the
// broker leaves one) is shown with no room left: the allowance is what the
// mailboxes' sizes add up to, and no mailbox is made or enlarged until the
// allowance is set again.
func (s *store) readEmail(ctx context.Context, r record) (EmailDomain, error) {
	out := EmailDomain{Domain: r.Account.Domain, Mailboxes: []Mailbox{}, Forwarders: []Forwarder{}, Records: []DNSRecordSet{}}
	events, err := s.emailEvents(r.Account.ID)
	if err != nil {
		return EmailDomain{}, err
	}
	out.Recent = events
	d, hosted, err := s.mailDomain(ctx, out.Domain)
	if errors.Is(err, ErrEmailOff) {
		return out, nil
	}
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	out.Available = true
	if !hosted {
		return out, nil
	}
	accounts, err := s.mail.Accounts(ctx, d.ID)
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	lists, off, err := s.mailLists(ctx, d.ID)
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	host, records, ok := emailRecords(d.ZoneFile, out.Domain)
	if !ok {
		return EmailDomain{}, ErrUnavailable
	}
	out.Hosted, out.MailHost, out.Records = true, host, records
	boxes := mailboxAccounts(accounts)
	allowance, ok, err := s.emailAllowance(r.Account.ID)
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	if !ok {
		allowance = uint32(min(max(mailboxTotalMB(boxes), minEmailAllowanceMB), maxEmailAllowanceMB))
	}
	out.AllowanceMB = allowance
	for _, a := range boxes[:min(len(boxes), maxMailboxes)] {
		out.Mailboxes = append(out.Mailboxes, Mailbox{Name: a.Name, QuotaMB: uint32(sizeMB(a.QuotaBytes)), UsedBytes: a.UsedBytes, CreatedAt: a.CreatedAt})
	}
	forwarders := forwarderLists(lists)
	for _, l := range forwarders[:min(len(forwarders), maxForwarders)] {
		out.Forwarders = append(out.Forwarders, Forwarder{Name: l.Name, To: l.To})
	}
	out.ForwardersOff = off
	if validForwardAddress(d.CatchAll) {
		out.CatchAll = d.CatchAll
	}
	return out, nil
}

// ---- The DNS records ------------------------------------------------------

// dkimValue is a DKIM key record's text as Stalwart writes it.
var dkimValue = regexp.MustCompile(`^v=DKIM1(; (k=(rsa|ed25519)|h=sha256))*; p=[A-Za-z0-9+/]+={0,2}$`)

// emailRecords are the records the domain's DNS needs, and the mail host,
// from Stalwart's zone text. Only the MX host and the DKIM keys are taken
// from it; the SPF and DMARC records are the broker's own, and every other
// line (Stalwart also suggests TLSA, SRV, CNAME, MTA-STS and p=reject) is
// left out. An MX or DKIM line in another form is not ok.
func emailRecords(zone, domain string) (string, []DNSRecordSet, bool) {
	host, keys := "", map[string]string{}
	lines := strings.Split(zone, "\n")
	for i := 0; i < len(lines); i++ {
		name, rest, found := strings.Cut(lines[i], " IN ")
		if !found || strings.ContainsAny(name, " \t") {
			continue
		}
		typ, data, _ := strings.Cut(rest, " ")
		switch {
		case typ == "MX" && name == domain+".":
			priority, target, _ := strings.Cut(data, " ")
			target, absolute := strings.CutSuffix(target, ".")
			if !isDigits(priority) || !absolute || !validDNSHost(target) || host != "" && host != target {
				return "", nil, false
			}
			host = target
		case typ == "TXT":
			relative, inZone := dnsRelative(name, domain)
			selector, isKey := strings.CutSuffix(relative, "._domainkey")
			if !inZone || !isKey {
				continue
			}
			// A long key is on lines of its own between parentheses.
			if data == "(" {
				var quoted []string
				for i++; i < len(lines) && strings.TrimSpace(lines[i]) != ")"; i++ {
					quoted = append(quoted, strings.TrimSpace(lines[i]))
				}
				if i == len(lines) {
					return "", nil, false
				}
				data = strings.Join(quoted, " ")
			}
			text, ok := dnsTXTText(data)
			_, named := dnsAbsolute(relative, domain)
			if _, twice := keys[relative]; twice || !ok || !named || strings.Contains(selector, "*") || len(text) > maxDNSText || !dkimValue.MatchString(text) {
				return "", nil, false
			}
			keys[relative] = text
		}
	}
	set := func(name, typ, value string) DNSRecordSet {
		return DNSRecordSet{Name: name, Type: typ, TTL: dnsDefaultTTL, Values: []string{value}}
	}
	records := []DNSRecordSet{
		set("@", "MX", "10 "+host),
		set("@", "TXT", "v=spf1 mx ~all"),
		set("_dmarc", "TXT", "v=DMARC1; p=none"),
	}
	names := make([]string, 0, len(keys))
	for name := range keys {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		records = append(records, set(name, "TXT", keys[name]))
	}
	return host, records, host != "" && len(records) <= maxEmailRecords
}

// ---- Changing -------------------------------------------------------------

// emailWork is the context of one change's calls: a caller that gives up
// does not stop a change half made.
func emailWork(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), emailTimeout)
}

// emailChange starts one change: emailMu held, then the account at the
// caller's revision, active when the change gives or keeps access. The
// caller runs done when it returns.
func (s *store) emailChange(ctx context.Context, id string, revision uint64, active bool, actor string) (r record, items []record, work context.Context, done func(), err error) {
	if ctx == nil || revision == 0 || !validText(actor, 120) {
		return record{}, nil, nil, nil, ErrInvalid
	}
	if s.mail == nil {
		return record{}, nil, nil, nil, ErrUnavailable
	}
	// emailMu before the account, as in delete: an account deleted while
	// this waited is not found, so no mail domain outlives its account.
	s.emailMu.Lock()
	r, items, err = s.dnsAccount(ctx, id, revision, true, active)
	if err != nil {
		s.emailMu.Unlock()
		return record{}, nil, nil, nil, err
	}
	work, cancel := emailWork(ctx)
	return r, items, work, func() { cancel(); s.emailMu.Unlock() }, nil
}

// hostedEmail reads the account's domain and its accounts for a change.
func (s *store) hostedEmail(ctx context.Context, name string) (stalwartDomain, []stalwartAccount, error) {
	d, hosted, err := s.mailDomain(ctx, name)
	if err != nil {
		return stalwartDomain{}, nil, emailError(err)
	}
	if !hosted {
		return stalwartDomain{}, nil, ErrEmailNotHosted
	}
	accounts, err := s.mail.Accounts(ctx, d.ID)
	if err != nil {
		return stalwartDomain{}, nil, emailError(err)
	}
	return d, accounts, nil
}

// hostedMailbox finds one of the domain's mailboxes by name, with them all.
func (s *store) hostedMailbox(ctx context.Context, domain, name string) (stalwartAccount, []stalwartAccount, error) {
	_, accounts, err := s.hostedEmail(ctx, domain)
	if err != nil {
		return stalwartAccount{}, nil, err
	}
	boxes := mailboxAccounts(accounts)
	for _, a := range boxes {
		if a.Name == name {
			return a, boxes, nil
		}
	}
	return stalwartAccount{}, nil, ErrMailboxNotFound
}

// enableEmail makes the account's domain a mail domain of this server.
func (s *store) enableEmail(ctx context.Context, id string, in EnableEmailInput, actor string) (EmailDomain, error) {
	if !validEmailAllowance(in.AllowanceMB) {
		return EmailDomain{}, ErrInvalid
	}
	r, items, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	domain := r.Account.Domain
	if domain == emailPanelDomain || domainTaken(items, id, domain) {
		return EmailDomain{}, ErrEmailDomainTaken
	}
	_, hosted, err := s.mail.Domain(work, domain)
	if err != nil {
		return EmailDomain{}, emailError(err)
	}
	if hosted {
		return EmailDomain{}, ErrEmailDomainTaken
	}
	event := EmailEvent{AccountID: id, Domain: domain, Action: "enabled", SizeMB: in.AllowanceMB, Actor: actor}
	// The allowance is recorded first: a domain Stalwart made has one.
	if err = s.emailJournaled(event, func() error {
		if s.putEmailAllowance(id, in.AllowanceMB) != nil {
			return ErrUnavailable
		}
		return s.mail.CreateDomain(work, domain)
	}); err != nil {
		return EmailDomain{}, err
	}
	// MX, SPF, DMARC and the two keys a new domain gets.
	for until := time.Now().Add(emailKeyWait); ; time.Sleep(emailKeyPoll) {
		out, err := s.readEmail(work, r)
		if err != nil || len(out.Records) >= 5 || time.Now().After(until) {
			return out, err
		}
	}
}

// setEmailAllowance sets what the account's mailboxes may add up to; it
// changes nothing in Stalwart.
func (s *store) setEmailAllowance(ctx context.Context, id string, in EmailAllowanceInput, actor string) (EmailDomain, error) {
	if !validEmailAllowance(in.AllowanceMB) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	_, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	if mailboxTotalMB(mailboxAccounts(accounts)) > uint64(in.AllowanceMB) {
		return EmailDomain{}, ErrEmailAllowance
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "allowance", SizeMB: in.AllowanceMB, Actor: actor}
	if err = s.emailJournaled(event, func() error { return s.putEmailAllowance(id, in.AllowanceMB) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// disableEmail removes the account's mail domain with everything in it. A
// suspended account's may go too: removing gives nobody anything.
func (s *store) disableEmail(ctx context.Context, id string, in DisableEmailInput, actor string) (EmailDomain, error) {
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, false, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	domain := r.Account.Domain
	if in.Domain != domain {
		return EmailDomain{}, ErrInvalid
	}
	d, hosted, err := s.mailDomain(work, domain)
	if err != nil {
		return EmailDomain{}, emailError(err)
	}
	if !hosted {
		// A broker stopped after the removal left the record.
		if s.removeEmailAllowance(id) != nil {
			return EmailDomain{}, ErrUnavailable
		}
		return EmailDomain{}, ErrEmailNotHosted
	}
	event := EmailEvent{AccountID: id, Domain: domain, Action: "disabled", Actor: actor}
	if err = s.emailJournaled(event, func() error { return s.destroyMailDomain(work, d) }); err != nil {
		return EmailDomain{}, err
	}
	if s.removeEmailAllowance(id) != nil {
		return EmailDomain{}, ErrUnavailable
	}
	return s.readEmail(work, r)
}

// destroyMailDomain removes the domain's catch-all and forwarders, then its
// accounts, then its keys, then the domain, which Stalwart refuses to remove
// with anything left in it. In that order mail for an address that is gone
// is refused, never taken in and lost, wherever a failure stops it. It
// succeeds only once a read shows the domain gone; a repeat after a failure
// removes what is left.
func (s *store) destroyMailDomain(ctx context.Context, d stalwartDomain) error {
	if d.CatchAll != "" {
		if err := s.mail.SetCatchAll(ctx, d.ID, ""); err != nil {
			return err
		}
	}
	lists, _, err := s.mailLists(ctx, d.ID)
	if err != nil {
		return err
	}
	if len(lists) > 0 {
		var ids []string
		for _, l := range lists {
			ids = append(ids, l.ID)
		}
		if err = s.mail.DestroyLists(ctx, ids); err != nil {
			return err
		}
	}
	accounts, err := s.mail.Accounts(ctx, d.ID)
	if err != nil {
		return err
	}
	// Users before the groups they may belong to.
	slices.SortStableFunc(accounts, func(a, b stalwartAccount) int { return strings.Compare(b.Type, a.Type) })
	ids := make([]string, 0, len(accounts))
	for _, a := range accounts {
		ids = append(ids, a.ID)
	}
	if len(ids) > 0 {
		if err = s.mail.DestroyAccounts(ctx, ids); err != nil {
			return err
		}
	}
	keys, err := s.mail.DKIMKeys(ctx, d.ID)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		if err = s.mail.DestroyDKIMKeys(ctx, keys); err != nil {
			return err
		}
	}
	if err = s.mail.DestroyDomain(ctx, d.ID); err != nil {
		return err
	}
	if _, hosted, err := s.mail.Domain(ctx, d.Name); err != nil || hosted {
		return ErrUnavailable
	}
	return nil
}

// createMailbox makes a mailbox within the account's allowance. Stalwart
// refuses a forwarder's name.
func (s *store) createMailbox(ctx context.Context, id string, in CreateMailboxInput, actor string) (EmailDomain, error) {
	if !validMailboxName(in.Name) || !validMailboxPassword(in.Password) || !validMailboxQuota(in.QuotaMB) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	d, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	if slices.ContainsFunc(accounts, func(a stalwartAccount) bool { return a.Name == in.Name }) {
		return EmailDomain{}, ErrMailboxTaken
	}
	boxes := mailboxAccounts(accounts)
	if len(boxes) >= maxMailboxes {
		return EmailDomain{}, ErrMailboxLimit
	}
	allowance, ok, err := s.emailAllowance(id)
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	if !ok || mailboxTotalMB(boxes)+uint64(in.QuotaMB) > uint64(allowance) {
		return EmailDomain{}, ErrEmailAllowance
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "mailbox_created", Mailbox: in.Name, SizeMB: in.QuotaMB, Actor: actor}
	if err = s.emailJournaled(event, func() error {
		return s.mail.CreateMailbox(work, d.ID, in.Name, in.Password, uint64(in.QuotaMB)*bytesPerMiB)
	}); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// setMailboxPassword gives a mailbox a new password.
func (s *store) setMailboxPassword(ctx context.Context, id string, in MailboxPasswordInput, actor string) (EmailDomain, error) {
	if !validMailboxName(in.Name) || !validMailboxPassword(in.Password) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	box, _, err := s.hostedMailbox(work, r.Account.Domain, in.Name)
	if err != nil {
		return EmailDomain{}, err
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "mailbox_password", Mailbox: in.Name, Actor: actor}
	if err = s.emailJournaled(event, func() error { return s.mail.SetPassword(work, box.ID, in.Password) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// setMailboxQuota changes a mailbox's size. Making one smaller is allowed
// even while the sizes add up to more than the allowance.
func (s *store) setMailboxQuota(ctx context.Context, id string, in MailboxQuotaInput, actor string) (EmailDomain, error) {
	if !validMailboxName(in.Name) || !validMailboxQuota(in.QuotaMB) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	box, boxes, err := s.hostedMailbox(work, r.Account.Domain, in.Name)
	if err != nil {
		return EmailDomain{}, err
	}
	allowance, ok, err := s.emailAllowance(id)
	if err != nil {
		return EmailDomain{}, ErrUnavailable
	}
	now, next := sizeMB(box.QuotaBytes), uint64(in.QuotaMB)
	if next > now && (!ok || mailboxTotalMB(boxes)-now+next > uint64(allowance)) {
		return EmailDomain{}, ErrEmailAllowance
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "mailbox_quota", Mailbox: in.Name, SizeMB: in.QuotaMB, Actor: actor}
	if err = s.emailJournaled(event, func() error { return s.mail.SetQuota(work, box.ID, next*bytesPerMiB) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// deleteMailbox removes a mailbox and its mail, and before it all that
// leads to it (detachAddress). A suspended account's may go too.
func (s *store) deleteMailbox(ctx context.Context, id string, in DeleteMailboxInput, actor string) (EmailDomain, error) {
	if !validMailboxName(in.Name) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, false, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	d, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	boxes := mailboxAccounts(accounts)
	i := slices.IndexFunc(boxes, func(a stalwartAccount) bool { return a.Name == in.Name })
	if i < 0 {
		return EmailDomain{}, ErrMailboxNotFound
	}
	lists, _, err := s.mailLists(work, d.ID)
	if err != nil {
		return EmailDomain{}, emailError(err)
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "mailbox_deleted", Mailbox: in.Name, Actor: actor}
	if err = s.detachAddress(work, d, lists, event); err != nil {
		return EmailDomain{}, err
	}
	if err = s.emailJournaled(event, func() error { return s.mail.DestroyAccounts(work, []string{boxes[i].ID}) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// setForwarder makes a forwarder, or gives the one there is other addresses.
func (s *store) setForwarder(ctx context.Context, id string, in ForwarderInput, actor string) (EmailDomain, error) {
	if !validForwarder(in.Name, in.To) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, true, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	if slices.ContainsFunc(in.To, func(to string) bool { return emailLocal(to, r.Account.Domain) == in.Name }) {
		return EmailDomain{}, ErrInvalid
	}
	d, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	lists, off, err := s.mailLists(work, d.ID)
	if err != nil {
		return EmailDomain{}, emailError(err)
	}
	if off {
		return EmailDomain{}, ErrForwardersOff
	}
	named := func(l stalwartList) bool { return l.Name == in.Name }
	forwarders := forwarderLists(lists)
	i := slices.IndexFunc(forwarders, named)
	switch {
	case !in.New && i < 0:
		return EmailDomain{}, ErrForwarderNotFound
	case in.New && slices.ContainsFunc(accounts, func(a stalwartAccount) bool { return a.Name == in.Name }):
		return EmailDomain{}, ErrMailboxTaken
	case in.New && slices.ContainsFunc(lists, named):
		return EmailDomain{}, ErrForwarderTaken
	case in.New && len(forwarders) >= maxForwarders:
		return EmailDomain{}, ErrForwarderLimit
	}
	if err = s.hostedAddresses(work, d, accounts, lists, in.To); err != nil {
		return EmailDomain{}, err
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "forwarder_changed", Mailbox: in.Name, Actor: actor}
	change := func() error { return s.mail.SetListRecipients(work, forwarders[i].ID, in.To) }
	if in.New {
		event.Action = "forwarder_created"
		change = func() error { return s.mail.CreateList(work, d.ID, in.Name, in.To) }
	}
	if err = s.emailJournaled(event, change); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// hostedAddresses refuses an address of a domain Stalwart has, the account's
// own or another website's, that is neither a mailbox nor a forwarder:
// Stalwart would take its mail and lose it, and a catch-all does not get it
// either. It says no more than the mail port does to anyone who asks.
func (s *store) hostedAddresses(ctx context.Context, own stalwartDomain, accounts []stalwartAccount, lists []stalwartList, to []string) error {
	names := map[string]map[string]bool{}
	read := func(accounts []stalwartAccount, lists []stalwartList) map[string]bool {
		out := map[string]bool{}
		for _, a := range accounts {
			out[a.Name] = true
		}
		for _, l := range lists {
			out[l.Name] = true
		}
		return out
	}
	names[own.Name] = read(accounts, lists)
	for _, address := range to {
		_, domain, _ := strings.Cut(address, "@")
		have, known := names[domain]
		if !known {
			d, hosted, err := s.mail.Domain(ctx, domain)
			if err != nil {
				return emailError(err)
			}
			if hosted {
				accounts, err := s.mail.Accounts(ctx, d.ID)
				if err != nil {
					return emailError(err)
				}
				lists, _, err := s.mailLists(ctx, d.ID)
				if err != nil {
					return emailError(err)
				}
				have = read(accounts, lists)
			}
			names[domain] = have
		}
		if have != nil && !have[emailLocal(address, domain)] {
			return ErrForwardTo
		}
	}
	return nil
}

// deleteForwarder removes a forwarder, and before it all that leads to it.
// A suspended account's may go too.
func (s *store) deleteForwarder(ctx context.Context, id string, in DeleteForwarderInput, actor string) (EmailDomain, error) {
	if !validMailboxName(in.Name) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, false, actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	d, _, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	lists, off, err := s.mailLists(work, d.ID)
	if err != nil {
		return EmailDomain{}, emailError(err)
	}
	if off {
		return EmailDomain{}, ErrForwardersOff
	}
	forwarders := forwarderLists(lists)
	i := slices.IndexFunc(forwarders, func(l stalwartList) bool { return l.Name == in.Name })
	if i < 0 {
		return EmailDomain{}, ErrForwarderNotFound
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "forwarder_deleted", Mailbox: in.Name, Actor: actor}
	if err = s.detachAddress(work, d, lists, event); err != nil {
		return EmailDomain{}, err
	}
	if err = s.emailJournaled(event, func() error { return s.mail.DestroyLists(work, []string{forwarders[i].ID}) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// detachAddress makes nothing of the account's lead to the mailbox or
// forwarder e names, which is about to go: Stalwart would go on taking mail
// for it and lose it without a word. The catch-all is turned off, the
// address comes out of the forwarders, and one left with no address is
// deleted, so that its senders are told that it does not exist. Each is a
// change of its own in the journal.
func (s *store) detachAddress(ctx context.Context, d stalwartDomain, lists []stalwartList, e EmailEvent) error {
	forwarders := forwarderLists(lists)
	left := func(gone map[string]bool, to []string) []string {
		return slices.DeleteFunc(slices.Clone(to), func(address string) bool { return gone[emailLocal(address, d.Name)] })
	}
	// Forwarders that go lead others nowhere, so again until none does.
	gone := map[string]bool{e.Mailbox: true}
	var empty []stalwartList
	for again := true; again; {
		again = false
		for _, f := range forwarders {
			if !gone[f.Name] && len(left(gone, f.To)) == 0 {
				gone[f.Name], again = true, true
				empty = append(empty, f)
			}
		}
	}
	journaled := func(action, name string, change func() error) error {
		return s.emailJournaled(EmailEvent{AccountID: e.AccountID, Domain: e.Domain, Action: action, Mailbox: name, Actor: e.Actor}, change)
	}
	if gone[emailLocal(d.CatchAll, d.Name)] {
		if err := journaled("catch_all_off", "", func() error { return s.mail.SetCatchAll(ctx, d.ID, "") }); err != nil {
			return err
		}
	}
	for _, f := range forwarders {
		to := left(gone, f.To)
		if gone[f.Name] || len(to) == len(f.To) {
			continue
		}
		if err := journaled("forwarder_changed", f.Name, func() error { return s.mail.SetListRecipients(ctx, f.ID, to) }); err != nil {
			return err
		}
	}
	// The one found last leads to those before it.
	for _, f := range slices.Backward(empty) {
		if err := journaled("forwarder_deleted", f.Name, func() error { return s.mail.DestroyLists(ctx, []string{f.ID}) }); err != nil {
			return err
		}
	}
	return nil
}

// setCatchAll names the mailbox that gets the mail for addresses that do not
// exist, or turns that off, which a suspended account's may be too.
func (s *store) setCatchAll(ctx context.Context, id string, in CatchAllInput, actor string) (EmailDomain, error) {
	if in.Name != "" && !validMailboxName(in.Name) {
		return EmailDomain{}, ErrInvalid
	}
	r, _, work, done, err := s.emailChange(ctx, id, in.ExpectedRevision, in.Name != "", actor)
	if err != nil {
		return EmailDomain{}, err
	}
	defer done()
	d, accounts, err := s.hostedEmail(work, r.Account.Domain)
	if err != nil {
		return EmailDomain{}, err
	}
	event := EmailEvent{AccountID: id, Domain: r.Account.Domain, Action: "catch_all_off", Actor: actor}
	address := ""
	if in.Name != "" {
		if !slices.ContainsFunc(mailboxAccounts(accounts), func(a stalwartAccount) bool { return a.Name == in.Name }) {
			return EmailDomain{}, ErrMailboxNotFound
		}
		event.Action, event.Mailbox, address = "catch_all_set", in.Name, in.Name+"@"+r.Account.Domain
	}
	if err = s.emailJournaled(event, func() error { return s.mail.SetCatchAll(work, d.ID, address) }); err != nil {
		return EmailDomain{}, err
	}
	return s.readEmail(work, r)
}

// ---- Delete, suspend and resume -------------------------------------------

// emailGone is delete's check for email, as dnsZoneGone is for the zone,
// made holding emailMu and not mu: nil when the server hosts no email or
// Stalwart has no domain for the account; ErrEmailHosted when it has one;
// ErrEmailUnchecked when Stalwart did not answer, unless the account has no
// email journal rows: a domain is only ever made after its row is journaled
// (emailJournaled).
func (s *store) emailGone(ctx context.Context, id string) error {
	if s.mail == nil {
		return nil
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return nil
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), stalwartTimeout)
	defer cancel()
	_, hosted, err := s.mailDomain(work, r.Account.Domain)
	switch {
	case errors.Is(err, ErrEmailOff):
		return nil
	case err != nil:
		if events, e := s.emailEvents(id); e == nil && len(events) == 0 {
			return nil
		}
		return ErrEmailUnchecked
	case hosted:
		return ErrEmailHosted
	}
	return nil
}

// emailFollowsState is a state change's last step: the mailboxes of a
// suspended account may not sign in or send (mail still arrives), and those
// of an active one may again. It runs after mu is released, under emailMu,
// and applies the account's state as it is then, so no email change and no
// other state change crosses it. ErrUnavailable means the mailboxes do not
// match the account yet: the same suspend or resume again repeats this
// step, and the follower does without being asked. An account whose email is
// off by the journal does not depend on Stalwart being up; the follower
// still looks, in case the broker stopped while it was turned off.
func (s *store) emailFollowsState(ctx context.Context, id, actor string) error {
	if s.mail == nil {
		return nil
	}
	s.emailMu.Lock()
	defer s.emailMu.Unlock()
	domain, err := s.mailboxesFollow(ctx, id)
	if err == nil {
		return nil
	}
	if s.emailWake != nil {
		s.emailWake()
	}
	if events, e := s.emailEvents(id); e == nil && emailOffByJournal(events) {
		return nil
	}
	if domain != "" {
		// The journal says why the mailboxes and the account may differ.
		s.appendEmailEvent(EmailEvent{AccountID: id, Domain: domain, Action: "failed", Actor: actor})
	}
	return ErrUnavailable
}

// mailboxesFollow gives the account's mailboxes the account's state, with
// emailMu held; the domain is the account's, once it was read. A suspension
// that ended in recovery counts as one: the website may still serve, but
// its mailboxes stop.
func (s *store) mailboxesFollow(ctx context.Context, id string) (string, error) {
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if errors.Is(err, ErrNotFound) {
		return "", nil // deleted since, and its mail before it
	}
	if err != nil {
		return "", ErrUnavailable
	}
	suspended := r.Account.State == "suspended" || r.Pending != nil && r.Pending.Action == "state" && r.Pending.Target == "suspended"
	if !suspended && r.Account.State != "active" {
		return "", nil
	}
	events, err := s.emailEvents(id)
	if err != nil {
		return "", ErrUnavailable
	}
	work, cancel := emailWork(ctx)
	defer cancel()
	d, hosted, err := s.mailDomain(work, r.Account.Domain)
	switch {
	case errors.Is(err, ErrEmailOff), err != nil && len(events) == 0, err == nil && !hosted:
		return "", nil
	case err == nil:
		err = s.suspendMailboxes(work, d.ID, suspended)
	}
	return r.Account.Domain, err
}

// suspendMailboxes sets every user of the domain, listed or not, that is
// not so already.
func (s *store) suspendMailboxes(ctx context.Context, domainID string, suspended bool) error {
	accounts, err := s.mail.Accounts(ctx, domainID)
	if err != nil {
		return err
	}
	var users []string
	for _, a := range accounts {
		if a.Type == "User" && a.Suspended != suspended {
			users = append(users, a.ID)
		}
	}
	return s.mail.SetSuspended(ctx, users, suspended)
}

// emailFollower puts right the mailboxes a suspend or resume did not reach
// because Stalwart, or the broker itself, had stopped: without it, a website
// suspended for sending spam could go on sending. It looks at every account
// with email when the broker starts, after each step that failed, and every
// retry while one is left.
type emailFollower struct {
	retry  time.Duration
	wakeup chan struct{}
	failed bool // said in the log, until it is put right
}

func newEmailFollower() *emailFollower {
	return &emailFollower{retry: time.Minute, wakeup: make(chan struct{}, 1)}
}

// wake asks the follower to look again soon; it never waits.
func (f *emailFollower) wake() {
	select {
	case f.wakeup <- struct{}{}:
	default:
	}
}

// run looks until ctx ends: now, and a retry after each look or step that
// did not put everything right.
func (f *emailFollower) run(ctx context.Context, s *store) {
	for {
		if f.follow(ctx, s) {
			select {
			case <-ctx.Done():
				return
			case <-f.wakeup:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.retry):
		}
	}
}

// follow goes over the accounts once, and says whether all of their
// mailboxes match them. One that does not keeps no other from its turn.
func (f *emailFollower) follow(ctx context.Context, s *store) bool {
	s.mu.Lock()
	items, err := s.records()
	s.mu.Unlock()
	id := "-"
	for i := 0; i < len(items) && ctx.Err() == nil; i++ {
		one := items[i].Account.ID
		events, e := s.emailEvents(one)
		if e == nil && len(events) == 0 {
			continue
		}
		if e == nil {
			s.emailMu.Lock()
			_, e = s.mailboxesFollow(ctx, one)
			s.emailMu.Unlock()
		}
		if e != nil && err == nil {
			id, err = one, e
		}
	}
	switch {
	case ctx.Err() != nil:
	case err != nil && !f.failed:
		logFailure("email", id, "suspend or resume the mailboxes with their account (tried again every minute)", err)
	case err == nil && f.failed:
		logFailure("email", "-", "the mailboxes match their accounts again", nil)
	}
	f.failed = err != nil
	return err == nil
}

// ---- Journaled changes ------------------------------------------------------

// emailJournaled journals a change, then makes it: a change that cannot be
// journaled is not made. One Stalwart refused is followed by a "refused"
// row, and nothing was changed; one it did not confirm by a "failed" row,
// and it may still have made it when the answer was lost.
// No row holds a password.
func (s *store) emailJournaled(e EmailEvent, change func() error) error {
	if s.appendEmailEvent(e) != nil {
		return ErrUnavailable
	}
	err := change()
	if err == nil {
		return nil
	}
	why := emailError(err)
	ended := EmailEvent{AccountID: e.AccountID, Domain: e.Domain, Action: "failed", Mailbox: e.Mailbox, Actor: e.Actor}
	if why == ErrEmailDomainTaken || why == ErrMailboxTaken || why == ErrForwarderTaken || why == ErrMailboxPasswordWeak {
		ended.Action = "refused"
	}
	if s.appendEmailEvent(ended) != nil {
		return ErrUnavailable
	}
	return why
}

// ---- The journal and the allowance ---------------------------------------

// emailBucket keys rows as dnsBucket does, and each account keeps its own
// newest maxEmailEvents. emailAllowanceBucket keys each hosted account's
// allowance in MiB, 4 bytes big-endian, by account id.
var (
	emailBucket          = []byte("hostbroker-email-v1")
	emailAllowanceBucket = []byte("hostbroker-email-allowance-v1")
)

// emailEvents is the account's newest recentEmailEvents journal rows,
// oldest first. A row that does not read back as one the broker wrote is
// ErrUnavailable.
func (s *store) emailEvents(accountID string) ([]EmailEvent, error) {
	out := []EmailEvent{}
	prefix := []byte(accountID + "/")
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(emailBucket)
		if b == nil {
			return nil
		}
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			var e EmailEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if len(out) >= maxEmailEvents+1 || d.Decode(&e) != nil || !e.valid() || e.AccountID != accountID || !bytes.Equal(k, dnsEventKey(accountID, e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
		}
		return nil
	})
	if len(out) > recentEmailEvents {
		out = out[len(out)-recentEmailEvents:]
	}
	return out, err
}

// appendEmailEvent journals one row after the account's newest, and drops
// its oldest rows past maxEmailEvents, in one transaction.
func (s *store) appendEmailEvent(e EmailEvent) error {
	e.RecordedAt = time.Now().UTC()
	prefix := []byte(e.AccountID + "/")
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(emailBucket)
		if err != nil {
			return err
		}
		var keys [][]byte
		c := b.Cursor()
		for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			if len(k) != len(prefix)+8 {
				return ErrUnavailable
			}
			keys = append(keys, slices.Clone(k))
		}
		e.Sequence = 1
		if len(keys) > 0 {
			e.Sequence = binary.BigEndian.Uint64(keys[len(keys)-1][len(prefix):]) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		key := dnsEventKey(e.AccountID, e.Sequence)
		if err = b.Put(key, raw); err != nil {
			return err
		}
		keys = append(keys, key)
		for len(keys) > maxEmailEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}

// emailAllowance is the account's recorded allowance; false when none is.
func (s *store) emailAllowance(accountID string) (uint32, bool, error) {
	var mb uint32
	var found bool
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(emailAllowanceBucket)
		if b == nil {
			return nil
		}
		v := b.Get([]byte(accountID))
		if v == nil {
			return nil
		}
		if len(v) != 4 || !validEmailAllowance(binary.BigEndian.Uint32(v)) {
			return ErrUnavailable
		}
		mb, found = binary.BigEndian.Uint32(v), true
		return nil
	})
	return mb, found, err
}

func (s *store) putEmailAllowance(accountID string, mb uint32) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(emailAllowanceBucket)
		if err != nil {
			return err
		}
		return b.Put([]byte(accountID), binary.BigEndian.AppendUint32(nil, mb))
	})
}

func (s *store) removeEmailAllowance(accountID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(emailAllowanceBucket)
		if b == nil {
			return nil
		}
		return b.Delete([]byte(accountID))
	})
}
