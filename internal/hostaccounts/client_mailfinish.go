package hostaccounts

import "context"

// FinishMailMove ends the move of some of the account's mailboxes
// (mailfinish.go) and answers as MailMove does. After an error that names a
// mailbox (MailboxError) those before it are finished and it may be begun, and
// MailMove says how far each is. ErrMailCopyBusy, that one of them is being
// copied, most often names none: nothing was begun.
func (c *client) FinishMailMove(ctx context.Context, id string, in MailFinishInput, actor string) (MailMove, error) {
	if !idPattern.MatchString(id) || !validMailFinish(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	var out MailMove
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/mail-move/finish", migrationBody[MailFinishInput]{in, actor}, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}
