package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// The broker's routes for the mail queue (mailqueue.go):
//
//	POST /v1/mail-queue/list     sender, offset, limit: one page, and who sends most
//	POST /v1/mail-queue/retry    ids: try these messages now
//	POST /v1/mail-queue/remove   ids: take these messages out of the queue
//
// The list is a POST for its input: no route of the broker's has a query.
const mailQueuePath = "/v1/mail-queue/"

func mailQueueRoute(path string) bool { return strings.HasPrefix(path, mailQueuePath) }

func serveMailQueue(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	var out any
	var err error
	op := strings.TrimPrefix(r.URL.Path, mailQueuePath)
	if r.Method != http.MethodPost {
		writeError(w, ErrNotFound)
		return
	}
	// A long queue is many requests to Stalwart, on their own limit.
	if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(emailTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
		writeError(w, ErrUnavailable)
		return
	}
	switch op {
	case "list":
		out, err = mailQueueRequest(ctx, w, r, func(ctx context.Context, in MailQueueInput, _ string) (MailQueue, error) { return s.mailQueue(ctx, in) }, "sender", "offset", "limit")
	case "retry":
		out, err = mailQueueRequest(ctx, w, r, s.retryQueued, "ids")
	case "remove":
		out, err = mailQueueRequest(ctx, w, r, s.removeQueued, "ids")
	default:
		err = ErrNotFound
	}
	if err != nil {
		writeError(w, err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

// mailQueueRequest reads one operation's input, with only its keys, and runs
// it.
func mailQueueRequest[In, Out any](ctx context.Context, w http.ResponseWriter, r *http.Request, run func(context.Context, In, string) (Out, error), keys ...string) (Out, error) {
	var in struct {
		Input In     `json:"input"`
		Actor string `json:"actor"`
	}
	if decodeBodyWithin(w, r, &in, keys, maxQueueRequest) != nil {
		var none Out
		return none, ErrInvalid
	}
	return run(ctx, in.Input, in.Actor)
}
