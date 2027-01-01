package hostaccounts

import "context"

// The panel's side of the mail queue (mailqueue.go): each input is checked
// here as well as in the broker, and each answer again.

// MailQueue reads one page of the messages that wait to leave this server.
func (c *client) MailQueue(ctx context.Context, in MailQueueInput) (MailQueue, error) {
	if !validMailQueue(in) {
		return MailQueue{}, ErrInvalid
	}
	var out MailQueue
	if err := c.mailQueue(ctx, "list", in, "panel", &out, maxQueueAnswer); err != nil {
		return MailQueue{}, err
	}
	if !validMailQueueAnswer(out, in) {
		return MailQueue{}, ErrUnavailable
	}
	return out, nil
}

// RetryQueued tries the messages again now.
func (c *client) RetryQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error) {
	return c.mailQueueChange(ctx, "retry", in, actor)
}

// RemoveQueued takes the messages out of the queue.
func (c *client) RemoveQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error) {
	return c.mailQueueChange(ctx, "remove", in, actor)
}

func (c *client) mailQueueChange(ctx context.Context, op string, in MailQueueChangeInput, actor string) (MailQueueChange, error) {
	if !validQueueChange(in, actor) {
		return MailQueueChange{}, ErrInvalid
	}
	var out MailQueueChange
	if err := c.mailQueue(ctx, op, in, actor, &out, maxResponseBytes); err != nil {
		return MailQueueChange{}, err
	}
	if !validMailQueueChange(out, len(in.IDs)) {
		return MailQueueChange{}, ErrUnavailable
	}
	return out, nil
}

func (c *client) mailQueue(ctx context.Context, op string, in any, actor string, out any, limit int64) error {
	return c.exchange(ctx, c.slow, "POST", mailQueuePath+op, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{in, actor}, maxQueueRequest, out, limit)
}

var _ MailQueueService = (*client)(nil)
