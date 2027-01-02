package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// The broker's side of the mail queue (mailqueue.go).

var mailQueueBucket = []byte("hostbroker-mail-queue-v1")

// queueWebsites is each account's id by its domain: a website's email is
// always on that domain (email.go).
func (s *store) queueWebsites(ctx context.Context) (map[string]string, error) {
	accounts, err := s.list(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(accounts))
	for _, a := range accounts {
		out[a.Domain] = a.ID
	}
	return out, nil
}

// mailQueue reads one page of the queue. It has one of the slots for reads
// (email): a list of a long queue is many requests to Stalwart, one after
// the other. One list is read at a time and the next waits before it takes a
// slot, so the other slots stay free for the websites' email.
func (s *store) mailQueue(ctx context.Context, in MailQueueInput) (MailQueue, error) {
	if ctx == nil || !validMailQueue(in) {
		return MailQueue{}, ErrInvalid
	}
	if s.mail == nil {
		return MailQueue{}, ErrUnavailable
	}
	select {
	case s.queueReads <- struct{}{}:
		defer func() { <-s.queueReads }()
	case <-ctx.Done():
		return MailQueue{}, ErrUnavailable
	}
	select {
	case s.emailReads <- struct{}{}:
		defer func() { <-s.emailReads }()
	case <-ctx.Done():
		return MailQueue{}, ErrUnavailable
	}
	out := MailQueue{Available: true, Senders: []MailQueueSender{}, Messages: []MailQueueMessage{}, IDs: []string{}}
	websites, err := s.queueWebsites(ctx)
	if err != nil {
		return MailQueue{}, err
	}
	work, cancel := context.WithTimeout(ctx, emailTimeout)
	defer cancel()
	queued, total, err := s.mail.Queued(work, "", maxQueueRead)
	if err == ErrEmailOff {
		out.Available = false
		return out, nil
	}
	if err != nil {
		return MailQueue{}, mailQueueError(err)
	}
	shown := func(queued []stalwartQueued) []MailQueueMessage {
		messages := make([]MailQueueMessage, 0, len(queued))
		for _, m := range queued {
			messages = append(messages, queueMessage(m, websites))
		}
		slices.SortStableFunc(messages, func(a, b MailQueueMessage) int {
			if order := a.Since.Compare(b.Since); order != 0 {
				return order
			}
			return strings.Compare(a.ID, b.ID)
		})
		return messages
	}
	messages := shown(queued)
	out.Total, out.Read, out.Senders = total, len(messages), queueSenders(messages)
	if in.Sender != "" {
		// A queue too long to read whole is asked for this sender's own.
		if total > len(messages) && in.Sender != noQueueSender {
			if queued, _, err = s.mail.Queued(work, in.Sender, maxQueueRead); err != nil {
				return MailQueue{}, mailQueueError(err)
			}
			messages = shown(queued)
		}
		messages = slices.DeleteFunc(messages, func(m MailQueueMessage) bool { return m.Sender != in.Sender })
		out.Read = max(out.Read, len(messages))
		out.Total = max(out.Total, out.Read)
	}
	out.Matching = len(messages)
	for _, m := range messages[:min(len(messages), maxQueueChange)] {
		out.IDs = append(out.IDs, m.ID)
	}
	from := min(in.Offset, len(messages))
	out.Messages = append(out.Messages, messages[from:min(from+in.Limit, len(messages))]...)
	return out, nil
}

// retryQueued tries the messages again now.
func (s *store) retryQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error) {
	return s.changeQueued(ctx, "retry", in, actor, func(work context.Context) (MailQueueChange, error) {
		return s.mail.RetryQueued(work, in.IDs, time.Now())
	})
}

// removeQueued takes the messages out of the queue. Nobody is told.
func (s *store) removeQueued(ctx context.Context, in MailQueueChangeInput, actor string) (MailQueueChange, error) {
	return s.changeQueued(ctx, "remove", in, actor, func(work context.Context) (MailQueueChange, error) {
		return s.mail.RemoveQueued(work, in.IDs)
	})
}

// changeQueued makes one change, with its two rows in the journal, under
// emailMu as every change in Stalwart. It does not follow the caller's
// context, so a client that gives up leaves no change half journaled.
func (s *store) changeQueued(ctx context.Context, action string, in MailQueueChangeInput, actor string, change func(context.Context) (MailQueueChange, error)) (MailQueueChange, error) {
	if ctx == nil || !validQueueChange(in, actor) {
		return MailQueueChange{}, ErrInvalid
	}
	if s.mail == nil {
		return MailQueueChange{}, ErrUnavailable
	}
	s.emailMu.Lock()
	defer s.emailMu.Unlock()
	work, cancel := emailWork(ctx)
	defer cancel()
	id, err := randomID()
	if err != nil {
		return MailQueueChange{}, err
	}
	row := MailQueueEvent{OperationID: id, Action: action, Status: "requested", Actor: actor, Messages: len(in.IDs)}
	if s.appendMailQueueEvent(row) != nil {
		return MailQueueChange{}, ErrUnavailable
	}
	out, err := change(work)
	row.Status, row.Done, row.Gone, row.Failed = "done", out.Done, out.Gone, out.Failed
	if err != nil {
		row.Status = "failed"
	}
	if s.appendMailQueueEvent(row) != nil {
		return MailQueueChange{}, ErrUnavailable
	}
	if err != nil {
		return MailQueueChange{}, mailQueueError(err)
	}
	return out, nil
}

// mailQueueEvents reads the journal, oldest first. A row that does not read
// back as one the broker wrote is ErrUnavailable.
func (s *store) mailQueueEvents() ([]MailQueueEvent, error) {
	out := []MailQueueEvent{}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(mailQueueBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e MailQueueEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if d.Decode(&e) != nil || !e.valid() || !bytes.Equal(k, phpKey(e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
			return nil
		})
	})
	return out, err
}

// appendMailQueueEvent journals one row after the newest and drops the
// oldest past maxQueueEvents, in one transaction. Rows are keyed by their
// sequence, as the services' are.
func (s *store) appendMailQueueEvent(e MailQueueEvent) error {
	e.RecordedAt = time.Now().UTC()
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(mailQueueBucket)
		if err != nil {
			return err
		}
		c := b.Cursor()
		e.Sequence = 1
		if k, _ := c.Last(); k != nil {
			if len(k) != 8 {
				return ErrUnavailable
			}
			e.Sequence = binary.BigEndian.Uint64(k) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err = b.Put(phpKey(e.Sequence), raw); err != nil {
			return err
		}
		if e.Sequence <= maxQueueEvents {
			return nil
		}
		oldest := phpKey(e.Sequence - maxQueueEvents)
		var old [][]byte
		for k, _ := c.First(); k != nil && bytes.Compare(k, oldest) <= 0; k, _ = c.Next() {
			old = append(old, slices.Clone(k))
		}
		for _, k := range old {
			if err = b.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}
