package hostaccounts

import "context"

// The panel's side of moving mailboxes (mailmove.go), with the checks of
// email_client.go.

// MailMove reads which mailboxes a move made in the account's domain.
func (c *client) MailMove(ctx context.Context, id string) (MailMove, error) {
	if !idPattern.MatchString(id) {
		return MailMove{}, ErrInvalid
	}
	var out MailMove
	err := c.send(ctx, c.http, "GET", "/v1/accounts/"+id+"/mail-move", nil, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}

// LookMailMove asks the old server, through an open migration, which
// addresses of the account's domain it has.
func (c *client) LookMailMove(ctx context.Context, id string, in MailMoveLookInput, actor string) (MailMoveLook, error) {
	if !idPattern.MatchString(id) || !validMailMoveLook(in) || !validText(actor, 120) {
		return MailMoveLook{}, ErrInvalid
	}
	limit := MaxRequestBytes
	if in.CPanel != nil {
		limit = maxMailLookAnswers
	}
	var out MailMoveLook
	err := c.exchange(ctx, c.long, "POST", "/v1/accounts/"+id+"/mail-move/look", migrationBody[MailMoveLookInput]{in, actor}, limit, &out, maxMailMoveAnswer)
	if err != nil {
		return MailMoveLook{}, err
	}
	if !out.valid() {
		return MailMoveLook{}, ErrUnavailable
	}
	return out, nil
}

// BringMailboxes makes mailboxes of the old server here. An error that is a
// MailboxError names the one it is about.
func (c *client) BringMailboxes(ctx context.Context, id string, in MailMoveInput, actor string) (MailMove, error) {
	if !idPattern.MatchString(id) || !validMailMove(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	limit := MaxMailMoveRequest
	if in.CPanel != nil {
		limit = maxMailBringAnswers
	}
	var out MailMove
	err := c.exchange(ctx, c.long, "POST", "/v1/accounts/"+id+"/mail-move/mailboxes", migrationBody[MailMoveInput]{in, actor}, limit, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}

func checkedMailMove(m MailMove, err error) (MailMove, error) {
	if err != nil {
		return MailMove{}, err
	}
	if !m.valid() {
		return MailMove{}, ErrUnavailable
	}
	return m, nil
}

// mailboxError is the broker's refusal of one mailbox, with its name when it
// gave one.
func mailboxError(refused error, name string) error {
	if !validMailboxName(name) {
		return refused
	}
	return &MailboxError{refused, name}
}
