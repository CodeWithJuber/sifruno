package hostaccounts

import "context"

// copyMail, stopMailCopy and mailCopyReport are the operations of
// mailcopy.go. They are not built yet.

func (s *store) copyMail(ctx context.Context, id string, in MailCopyInput, actor string) (MailMove, error) {
	if ctx == nil || !validMailCopy(in) || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	return MailMove{}, ErrUnavailable
}

func (s *store) stopMailCopy(ctx context.Context, id, actor string) (MailMove, error) {
	if ctx == nil || !validText(actor, 120) {
		return MailMove{}, ErrInvalid
	}
	return MailMove{}, ErrUnavailable
}

func (s *store) mailCopyReport(ctx context.Context, id, name string) (MailCopyReport, error) {
	if ctx == nil || !validMailboxName(name) {
		return MailCopyReport{}, ErrInvalid
	}
	return MailCopyReport{}, ErrUnavailable
}
