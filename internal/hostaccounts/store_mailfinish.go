package hostaccounts

import "context"

// finishMailMove is the operation of mailfinish.go. It is not built yet.
func (s *store) finishMailMove(ctx context.Context, id string, in MailFinishInput, actor string) (MailMove, error) {
	if ctx == nil || !idPattern.MatchString(id) || !validMailFinish(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	return MailMove{}, ErrUnavailable
}
