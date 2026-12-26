package hostaccounts

import "context"

// The panel's side of copying old mail (mailcopy.go).

// CopyMail copies one mailbox's old mail until all is here, MailCopyTime is
// over or something stops it, and answers as MailMove does; the mailbox's
// Copy says which. An error means that nothing was begun, but for
// ErrUnavailable, after which MailMove says how far it is.
func (c *client) CopyMail(ctx context.Context, id string, in MailCopyInput, actor string) (MailMove, error) {
	if !idPattern.MatchString(id) || !validMailCopy(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	var out MailMove
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/mail-move/copy", migrationBody[MailCopyInput]{in, actor}, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}

// StopMailCopy ends the account's running copy after the messages that are
// on their way, waits up to mailCopyStopTimeout for that, and answers as
// MailMove does. Without a running copy it changes nothing.
func (c *client) StopMailCopy(ctx context.Context, id, actor string) (MailMove, error) {
	if !idPattern.MatchString(id) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	var out MailMove
	err := c.send(ctx, c.http, "POST", "/v1/accounts/"+id+"/mail-move/stop", migrationBody[struct{}]{Actor: actor}, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}

// MailCopyReport reads what of one mailbox was not copied, and why.
func (c *client) MailCopyReport(ctx context.Context, id, name string) (MailCopyReport, error) {
	if !idPattern.MatchString(id) || !validMailboxName(name) {
		return MailCopyReport{}, ErrInvalid
	}
	var out MailCopyReport
	err := c.send(ctx, c.http, "GET", "/v1/accounts/"+id+"/mail-move/report/"+name, nil, &out, maxResponseBytes)
	if err != nil {
		return MailCopyReport{}, err
	}
	if !out.valid() || out.Name != name {
		return MailCopyReport{}, ErrUnavailable
	}
	return out, nil
}
