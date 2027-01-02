package hostaccounts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"
)

// The broker's routes for moving an account's mailboxes here (mailmove.go):
//
//	GET  /v1/accounts/{id}/mail-move            what was moved
//	POST /v1/accounts/{id}/mail-move/look       migration, expected_revision, cpanel
//	POST /v1/accounts/{id}/mail-move/mailboxes  migration, expected_revision, mailboxes, cpanel
//
// (cpanel only for a migration with the WHM login: CPanelAnswers), for the
// migration that they and a copy take when there is no old server but a backup
// file of it (mailfile.go):
//
//	POST /v1/accounts/{id}/mail-move/file  size, expected_revision; then the file
//
// for copying the old mail into them (mailcopy.go):
//
//	POST /v1/accounts/{id}/mail-move/copy           migration, expected_revision, name
//	POST /v1/accounts/{id}/mail-move/stop
//	GET  /v1/accounts/{id}/mail-move/report/{name}  what was not copied
//
// and for ending the move of some of them (mailfinish.go):
//
//	POST /v1/accounts/{id}/mail-move/finish  expected_revision, names
var mailMovePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/mail-move(|/look|/mailboxes|/copy|/stop|/finish|/file|/report/([a-z0-9._-]{1,64}))$`)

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
		if decodeBodyWithin(w, r, &in, []string{"migration", "expected_revision", "cpanel"}, s.mailMoveBound(MaxRequestBytes, maxMailLookAnswers)) != nil {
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
		if decodeBodyWithin(w, r, &in, []string{"migration", "expected_revision", "mailboxes", "cpanel"}, s.mailMoveBound(MaxMailMoveRequest, maxMailBringAnswers)) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, mailMoveTimeout) {
			return
		}
		result, err := s.bringMailboxes(ctx, id, in.Input, in.Actor)
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/file":
		// The upload runs past the listener's 45 seconds, on its own limit.
		if e := http.NewResponseController(w).SetReadDeadline(time.Now().Add(archiveUploadTimeout)); e != nil && !errors.Is(e, http.ErrNotSupported) {
			writeError(w, ErrUnavailable)
			return
		}
		if !backupDeadline(w, archiveUploadTimeout+mailMoveTimeout) {
			return
		}
		var in body[MailFileInput]
		file, err := decodeFramed(r, &in, []string{"size", "expected_revision"})
		if err != nil {
			writeError(w, ErrInvalid)
			return
		}
		// ctx has the time of other requests (requestTime). Whether somebody still waits
		// for the answer to this one, only the request's own says.
		result, err := s.openMailFile(r.Context(), id, in.Input, file, in.Actor)
		if err != nil {
			// Whoever still sends hears the answer only once all is read.
			_, _ = io.Copy(io.Discard, file)
		}
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/copy":
		var in body[MailCopyInput]
		if decodeBody(w, r, &in, []string{"migration", "expected_revision", "name"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, mailCopyTimeout) {
			return
		}
		result, err := s.copyMail(ctx, id, in.Input, in.Actor)
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/stop":
		var in body[struct{}]
		if decodeBody(w, r, &in, nil) != nil {
			writeError(w, ErrInvalid)
			return
		}
		result, err := s.stopMailCopy(ctx, id, in.Actor)
		answerMigration(w, result, err)
	case r.Method == "POST" && op == "/finish":
		var in body[MailFinishInput]
		if decodeBody(w, r, &in, []string{"expected_revision", "names"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, mailFinishTimeout) {
			return
		}
		result, err := s.finishMailMove(ctx, id, in.Input, in.Actor)
		answerMigration(w, result, err)
	case r.Method == "GET" && match[3] != "" && noBody(r):
		result, err := s.mailCopyReport(ctx, id, match[3])
		answerMigration(w, result, err)
	default:
		writeError(w, ErrInvalid)
	}
}
