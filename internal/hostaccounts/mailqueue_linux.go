package hostaccounts

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Stalwart 1.4.0's outbound queue, its x:QueuedMessage: /query for the ids,
// /get for the envelopes, /set to try one again (nextRetry) or to destroy it.
// Destroying one sends nobody a notice. The calls use the broker's first key,
// whose role needs sysQueuedMessageGet, Query, Update and Destroy; without
// them each answers ErrMailQueueOld.
//
// The same right to get a message's envelope also opens its stored text to
// whoever knows its blob id. queuedProperties leaves blobId out, so Stalwart
// is never asked for one.
const queuedObject = "x:QueuedMessage"

var queuedProperties = []string{"createdAt", "returnPath", "recipients", "flags", "size"}

// askQueue is ask with the refusal of an older role in the queue's words.
func (p *stalwartJMAP) askQueue(ctx context.Context, call jmapCall) (json.RawMessage, error) {
	answers, err := p.ask(ctx, call)
	if err == errStalwartForbidden {
		err = ErrMailQueueOld
	}
	if err != nil {
		return nil, err
	}
	return answers[0], nil
}

// Queued reads at most limit messages of the queue, those due first, and how
// many there are. With a sender it reads only messages whose envelope sender
// holds that text; the caller compares it whole.
func (p *stalwartJMAP) Queued(ctx context.Context, sender string, limit int) ([]stalwartQueued, int, error) {
	args := map[string]any{"position": 0, "limit": limit, "calculateTotal": true, "sort": []map[string]any{{"property": "due", "isAscending": true}}}
	if sender != "" {
		args["filter"] = map[string]any{"returnPath": sender}
	}
	answer, err := p.askQueue(ctx, jmapCall{queuedObject + "/query", args})
	if err != nil {
		return nil, 0, err
	}
	ids, err := foundIDs(answer, limit)
	var count struct {
		Total *int `json:"total"`
	}
	if err != nil || json.Unmarshal(answer, &count) != nil || count.Total == nil || *count.Total < len(ids) ||
		slices.ContainsFunc(ids, func(id string) bool { return !queueIDPattern.MatchString(id) }) {
		return nil, 0, ErrUnavailable
	}
	out := make([]stalwartQueued, 0, len(ids))
	for page := range slices.Chunk(ids, stalwartQueueGet) {
		answer, err := p.askQueue(ctx, jmapCall{queuedObject + "/get", map[string]any{"ids": page, "properties": queuedProperties}})
		if err != nil {
			return nil, 0, err
		}
		messages, err := queuedMessages(answer, page)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, messages...)
	}
	// What left the queue between the two calls does not wait any more.
	return out, *count.Total - (len(ids) - len(out)), nil
}

// queuedMessages takes the messages out of a /get's answer: each one asked
// for, and each once.
func queuedMessages(answer json.RawMessage, asked []string) ([]stalwartQueued, error) {
	var got struct {
		List []struct {
			ID         string          `json:"id"`
			CreatedAt  time.Time       `json:"createdAt"`
			ReturnPath string          `json:"returnPath"`
			Size       uint64          `json:"size"`
			Flags      map[string]bool `json:"flags"`
			Recipients map[string]struct {
				RetryCount uint64    `json:"retryCount"`
				RetryDue   time.Time `json:"retryDue"`
				Orcpt      string    `json:"orcpt"`
				Status     struct {
					Type     string `json:"@type"`
					Error    string `json:"errorType"`
					Message  string `json:"errorMessage"`
					Server   string `json:"responseHostname"`
					Code     uint64 `json:"responseCode"`
					Enhanced string `json:"responseEnhanced"`
					Answered string `json:"responseMessage"`
				} `json:"status"`
			} `json:"recipients"`
		} `json:"list"`
	}
	if json.Unmarshal(answer, &got) != nil || got.List == nil || len(got.List) > len(asked) {
		return nil, ErrUnavailable
	}
	left := slices.Clone(asked)
	out := make([]stalwartQueued, 0, len(got.List))
	for _, m := range got.List {
		i := slices.Index(left, m.ID)
		if i < 0 || m.ID == "" || m.CreatedAt.IsZero() {
			return nil, ErrUnavailable
		}
		left[i] = ""
		q := stalwartQueued{ID: m.ID, Sender: m.ReturnPath, Size: m.Size, CreatedAt: m.CreatedAt, Flags: m.Flags}
		if q.Sender == "" {
			q.Sender = noQueueSender
		}
		for address, r := range m.Recipients {
			to := stalwartQueuedTo{Address: address, Asked: r.Orcpt, Retries: r.RetryCount, Due: r.RetryDue, Status: r.Status.Type,
				Error: r.Status.Error, Server: r.Status.Server, Code: r.Status.Code, Enhanced: r.Status.Enhanced, Answered: r.Status.Answered}
			if to.Answered == "" {
				to.Answered = r.Status.Message
			}
			if address == "" || !slices.Contains([]string{"Scheduled", "Completed", "TemporaryFailure", "PermanentFailure"}, to.Status) {
				return nil, ErrUnavailable
			}
			q.To = append(q.To, to)
		}
		slices.SortFunc(q.To, func(a, b stalwartQueuedTo) int { return strings.Compare(a.Address, b.Address) })
		out = append(out, q)
	}
	return out, nil
}

// RetryQueued has Stalwart try each message now, for every recipient it has
// not given up on.
func (p *stalwartJMAP) RetryQueued(ctx context.Context, ids []string, now time.Time) (MailQueueChange, error) {
	patch := map[string]string{"nextRetry": now.UTC().Format(time.RFC3339)}
	return p.changeQueue(ctx, ids, func(page []string) map[string]any {
		changes := make(map[string]any, len(page))
		for _, id := range page {
			changes[id] = patch
		}
		return map[string]any{"update": changes}
	}, func(out jmapSet, id string) bool { _, ok := out.Updated[id]; return ok })
}

// RemoveQueued takes each message out of the queue, for all its recipients.
func (p *stalwartJMAP) RemoveQueued(ctx context.Context, ids []string) (MailQueueChange, error) {
	return p.changeQueue(ctx, ids, func(page []string) map[string]any { return map[string]any{"destroy": page} },
		func(out jmapSet, id string) bool { return slices.Contains(out.Destroyed, id) })
}

// changeQueue runs one /set for each page of the ids and counts how each
// ended. When Stalwart stops answering, what it did not confirm is Failed,
// and the error says so.
func (p *stalwartJMAP) changeQueue(ctx context.Context, ids []string, args func([]string) map[string]any, done func(jmapSet, string) bool) (MailQueueChange, error) {
	out := MailQueueChange{Failed: len(ids)}
	for page := range slices.Chunk(ids, stalwartPage) {
		answer, err := p.askQueue(ctx, jmapCall{queuedObject + "/set", args(page)})
		if err != nil {
			return out, err
		}
		var set jmapSet
		if json.Unmarshal(answer, &set) != nil {
			return out, ErrUnavailable
		}
		for _, id := range page {
			switch {
			case done(set, id):
				out.Done++
				out.Failed--
			case set.NotUpdated[id].Type == "notFound" || set.NotDestroyed[id].Type == "notFound":
				out.Gone++
				out.Failed--
			}
		}
	}
	return out, nil
}
