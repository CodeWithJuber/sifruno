package hostaccounts

import (
	"context"
	"net/http"
	"regexp"
)

// The broker's routes for moving an account's mailboxes here (mailmove.go):
//
//	GET  /v1/accounts/{id}/mail-move            what was moved
//	POST /v1/accounts/{id}/mail-move/look       migration, expected_revision
//	POST /v1/accounts/{id}/mail-move/mailboxes  migration, expected_revision, mailboxes
var mailMovePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/mail-move(|/look|/mailboxes)$`)

func serveMailMove(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	type body[T any] struct {
		Input T      `json:"input"`
		Actor string `json:"actor"`
	}
	match := mailMovePattern.FindStringSubmatch(r.URL.Path)
	id, op := match[1], match[2]
	switch {
	case r.Method == "GET" && op == "" && noBody(r):
		result, err := s.mailMove(ctx, id)
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/look":
		var in body[MailMoveLookInput]
		if decodeBody(w, r, &in, []string{"migration", "expected_revision"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, mailMoveTimeout) {
			return
		}
		result, err := s.lookMailMove(ctx, id, in.Input, in.Actor)
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/mailboxes":
		var in body[MailMoveInput]
		if decodeBodyWithin(w, r, &in, []string{"migration", "expected_revision", "mailboxes"}, MaxMailMoveRequest) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, mailMoveTimeout) {
			return
		}
		result, err := s.bringMailboxes(ctx, id, in.Input, in.Actor)
		answerMigration(w, result, err)
	default:
		writeError(w, ErrInvalid)
	}
}
