package hostaccounts

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
)

// mailSettingsPattern matches the routes for what one mailbox does by
// itself (mailsettings.go):
//
//	GET  /v1/accounts/{id}/email/mailbox-settings/{name}
//	POST /v1/accounts/{id}/email/reply-set
//	POST /v1/accounts/{id}/email/spam-set
var mailSettingsPattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/email/(reply-set|spam-set|mailbox-settings/([a-z0-9._-]{1,64}))$`)

func serveMailSettings(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	match := mailSettingsPattern.FindStringSubmatch(r.URL.Path)
	id, op, name := match[1], match[2], match[3]
	var out MailboxSettings
	err := ErrInvalid
	switch {
	case name != "" && r.Method == "GET" && noBody(r):
		out, err = s.mailSettings(ctx, id, name)
	case r.Method != "POST":
	case op == "reply-set":
		out, err = mailSettingsRequest(ctx, w, r, id, s.setReply, "expected_revision", "expected_version", "name", "on", "subject", "text", "first_day", "last_day")
	case op == "spam-set":
		out, err = mailSettingsRequest(ctx, w, r, id, s.setSpam, "expected_revision", "expected_version", "name", "folder", "never", "always")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

// mailSettingsRequest reads one change's input, with only its keys, and
// makes the change.
func mailSettingsRequest[T any](ctx context.Context, w http.ResponseWriter, r *http.Request, id string, change func(context.Context, string, T, string) (MailboxSettings, error), keys ...string) (MailboxSettings, error) {
	var in struct {
		Input T      `json:"input"`
		Actor string `json:"actor"`
	}
	if decodeBodyWithin(w, r, &in, keys, maxMailSettingsRequest) != nil {
		return MailboxSettings{}, ErrInvalid
	}
	return change(ctx, id, in.Input, in.Actor)
}
