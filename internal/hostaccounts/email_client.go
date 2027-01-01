package hostaccounts

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"
)

// The panel's side of the email operations (email.go). Each input is
// checked here as well as in the broker, and each answer again as the DNS
// ones are: what the broker would not have said is ErrUnavailable.

// Email reads the account's email.
func (c *client) Email(ctx context.Context, id string) (EmailDomain, error) {
	if !idPattern.MatchString(id) {
		return EmailDomain{}, ErrInvalid
	}
	var out EmailDomain
	if err := c.send(ctx, c.slow, "GET", "/v1/accounts/"+id+"/email", nil, &out, emailResponseBytes); err != nil {
		return EmailDomain{}, err
	}
	return checkedEmail(out, id)
}

// EnableEmail makes the account's domain a mail domain.
func (c *client) EnableEmail(ctx context.Context, id string, in EnableEmailInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "enable", in, in.ExpectedRevision, validEmailAllowance(in.AllowanceMB), actor)
}

// SetEmailAllowance sets what the account's mailboxes may add up to.
func (c *client) SetEmailAllowance(ctx context.Context, id string, in EmailAllowanceInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "allowance", in, in.ExpectedRevision, validEmailAllowance(in.AllowanceMB), actor)
}

// DisableEmail removes the account's mail domain, its mailboxes and mail.
func (c *client) DisableEmail(ctx context.Context, id string, in DisableEmailInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "disable", in, in.ExpectedRevision, validDomain(in.Domain), actor)
}

// CreateMailbox makes a mailbox.
func (c *client) CreateMailbox(ctx context.Context, id string, in CreateMailboxInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "mailbox-create", in, in.ExpectedRevision, validMailboxName(in.Name) && validMailboxPassword(in.Password) && validMailboxQuota(in.QuotaMB), actor)
}

// SetMailboxPassword gives a mailbox a new password.
func (c *client) SetMailboxPassword(ctx context.Context, id string, in MailboxPasswordInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "mailbox-password", in, in.ExpectedRevision, validMailboxName(in.Name) && validMailboxPassword(in.Password), actor)
}

// SetMailboxQuota changes a mailbox's size.
func (c *client) SetMailboxQuota(ctx context.Context, id string, in MailboxQuotaInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "mailbox-quota", in, in.ExpectedRevision, validMailboxName(in.Name) && validMailboxQuota(in.QuotaMB), actor)
}

// DeleteMailbox removes a mailbox and its mail.
func (c *client) DeleteMailbox(ctx context.Context, id string, in DeleteMailboxInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "mailbox-delete", in, in.ExpectedRevision, validMailboxName(in.Name) && validEmailVersion(in.ExpectedVersion), actor)
}

// SetForwarder makes or changes a forwarder.
func (c *client) SetForwarder(ctx context.Context, id string, in ForwarderInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "forwarder-set", in, in.ExpectedRevision, validForwarder(in.Name, in.To) && validForwarderVersion(in), actor)
}

// DeleteForwarder removes a forwarder.
func (c *client) DeleteForwarder(ctx context.Context, id string, in DeleteForwarderInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "forwarder-delete", in, in.ExpectedRevision, validMailboxName(in.Name) && validEmailVersion(in.ExpectedVersion), actor)
}

// SetCatchAll names the catch-all mailbox, or turns the catch-all off.
func (c *client) SetCatchAll(ctx context.Context, id string, in CatchAllInput, actor string) (EmailDomain, error) {
	return c.emailChange(ctx, id, "catch-all", in, in.ExpectedRevision, (in.Name == "" || validMailboxName(in.Name)) && validEmailVersion(in.ExpectedVersion), actor)
}

func (c *client) emailChange(ctx context.Context, id, op string, in any, revision uint64, valid bool, actor string) (EmailDomain, error) {
	if !idPattern.MatchString(id) || revision == 0 || !valid || !validText(actor, 120) {
		return EmailDomain{}, ErrInvalid
	}
	var out EmailDomain
	err := c.exchange(ctx, c.slow, "POST", "/v1/accounts/"+id+"/email/"+op, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{in, actor}, MaxRequestBytes, &out, emailResponseBytes)
	if err != nil {
		return EmailDomain{}, err
	}
	return checkedEmail(out, id)
}

// forwardAddressError is the broker's refusal of a forwarder's address, with
// the address when it named one.
func forwardAddressError(refused error, address string) error {
	if !validForwardAddress(address) {
		return refused
	}
	return &ForwardAddressError{refused, address}
}

// forwarderNamedError is the broker's refusal of a new forwarder that others
// lead to, with whose they are when it said so.
func forwarderNamedError(by *NamedBy) error {
	if !by.valid() {
		by = nil
	}
	return &ForwarderNamedError{by}
}

// checkedEmail refuses an answer the broker would not have given: a bad
// domain or mail host, a mailbox, forwarder or record outside the bounds, a
// journal row of another account.
func checkedEmail(e EmailDomain, id string) (EmailDomain, error) {
	if !validDomain(e.Domain) || e.Mailboxes == nil || e.Forwarders == nil || e.Records == nil || e.Recent == nil ||
		len(e.Mailboxes) > maxMailboxes || len(e.Forwarders) > maxForwarders || e.CatchAll != "" && !validForwardAddress(e.CatchAll) ||
		e.ForwardersOff && len(e.Forwarders)+len(e.Missing) > 0 || len(e.Missing) > maxMissing || e.MissingMore < 0 || len(e.Records) > maxEmailRecords || len(e.Recent) > recentEmailEvents ||
		e.Hosted && (!e.Available || e.Unanswered || !validDomain(e.MailHost) || !validEmailAllowance(e.AllowanceMB) || !validEmailVersion(e.Version)) ||
		e.SettingsOff && e.RepliesUnread ||
		!e.Hosted && (e.SettingsOff || e.RepliesUnread || len(e.Mailboxes) > 0 || len(e.Forwarders) > 0 || e.CatchAll != "" || e.Version != "" || e.ForwardersOff || len(e.Records) > 0 || e.AllowanceMB != 0) {
		return EmailDomain{}, ErrUnavailable
	}
	seen := map[string]bool{}
	for _, m := range e.Mailboxes {
		if !validMailboxName(m.Name) || seen[m.Name] || m.QuotaMB == 0 || !m.NamedBy.valid() ||
			m.Reply != nil && (e.SettingsOff || e.RepliesUnread || !validReplyDay(m.Reply.From) || !validReplyDay(m.Reply.Until)) {
			return EmailDomain{}, ErrUnavailable
		}
		seen[m.Name] = true
	}
	for _, f := range e.Forwarders {
		if !validForwarder(f.Name, f.To) || seen[f.Name] || slices.ContainsFunc(f.Lost, func(address string) bool { return !slices.Contains(f.To, address) }) {
			return EmailDomain{}, ErrUnavailable
		}
		seen[f.Name] = true
	}
	for _, m := range e.Missing {
		if name, domain, _ := strings.Cut(m.Address, "@"); !validMailboxName(name) || domain != e.Domain || !m.NamedBy.valid() {
			return EmailDomain{}, ErrUnavailable
		}
	}
	for _, set := range e.Records {
		if _, ok := dnsAbsolute(set.Name, e.Domain); !ok || set.Type != "MX" && set.Type != "TXT" || len(set.Values) != 1 {
			return EmailDomain{}, ErrUnavailable
		}
		if v := set.Values[0]; v == "" || len(v) > maxDNSText || !utf8.ValidString(v) {
			return EmailDomain{}, ErrUnavailable
		}
	}
	for _, r := range e.Recent {
		if !r.valid() || r.AccountID != id || r.Domain != e.Domain {
			return EmailDomain{}, ErrUnavailable
		}
	}
	return e, nil
}
