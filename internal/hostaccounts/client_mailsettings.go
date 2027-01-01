package hostaccounts

import (
	"context"
	"unicode/utf8"
)

// The panel's side of a mailbox's automatic reply and spam handling
// (mailsettings.go), checked both ways as the other email operations are.

// MailboxSettings reads what one mailbox does by itself.
func (c *client) MailboxSettings(ctx context.Context, id, name string) (MailboxSettings, error) {
	if !idPattern.MatchString(id) || !validMailboxName(name) {
		return MailboxSettings{}, ErrInvalid
	}
	var out MailboxSettings
	if err := c.send(ctx, c.slow, "GET", "/v1/accounts/"+id+"/email/mailbox-settings/"+name, nil, &out, maxMailSettingsAnswer); err != nil {
		return MailboxSettings{}, err
	}
	return checkedMailSettings(out, name)
}

// SetReply turns a mailbox's automatic reply on or off.
func (c *client) SetReply(ctx context.Context, id string, in ReplyInput, actor string) (MailboxSettings, error) {
	return c.mailSettingsChange(ctx, id, "reply-set", in.Name, in, in.ExpectedRevision, in.valid(), actor)
}

// SetSpam sets a mailbox's spam handling.
func (c *client) SetSpam(ctx context.Context, id string, in SpamInput, actor string) (MailboxSettings, error) {
	_, valid := in.handling()
	return c.mailSettingsChange(ctx, id, "spam-set", in.Name, in, in.ExpectedRevision, valid, actor)
}

func (c *client) mailSettingsChange(ctx context.Context, id, op, name string, in any, revision uint64, valid bool, actor string) (MailboxSettings, error) {
	if !idPattern.MatchString(id) || revision == 0 || !valid || !validText(actor, 120) {
		return MailboxSettings{}, ErrInvalid
	}
	var out MailboxSettings
	err := c.exchange(ctx, c.slow, "POST", "/v1/accounts/"+id+"/email/"+op, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{in, actor}, maxMailSettingsRequest, &out, maxMailSettingsAnswer)
	if err != nil {
		return MailboxSettings{}, err
	}
	return checkedMailSettings(out, name)
}

// checkedMailSettings refuses an answer the broker would not have given. A
// reply that was not made here may be empty or longer than one made here.
func checkedMailSettings(m MailboxSettings, name string) (MailboxSettings, error) {
	r := m.Reply
	if !validDomain(m.Domain) || m.Name != name || !m.Spam.valid() || m.Others < 0 || m.Today == "" || !validReplyDay(m.Today) ||
		!validText(m.Timezone, 100) || !validEmailVersion(m.Version) || len(r.Subject) > maxReplyText || len(r.Text) > maxReplyText ||
		!utf8.ValidString(r.Subject) || !utf8.ValidString(r.Text) || !validReplyDay(r.FirstDay) || !validReplyDay(r.LastDay) {
		return MailboxSettings{}, ErrUnavailable
	}
	return m, nil
}
