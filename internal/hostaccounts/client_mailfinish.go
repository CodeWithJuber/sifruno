package hostaccounts

import "context"

// FinishMailMove ends the move of some of the account's mailboxes
// (mailfinish.go) and answers as MailMove does. ErrMailCopyBusy means that
// one of them is being copied: nothing was begun. After another error those
// before the one it names (MailboxError) are finished, and MailMove says how
// far each is.
func (c *client) FinishMailMove(ctx context.Context, id string, in MailFinishInput, actor string) (MailMove, error) {
	if !idPattern.MatchString(id) || !validMailFinish(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	var out MailMove
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/mail-move/finish", migrationBody[MailFinishInput]{in, actor}, &out, maxResponseBytes)
	return checkedMailMove(out, err)
}
