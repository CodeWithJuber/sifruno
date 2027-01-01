package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"time"
)

// The two routes of a WordPress copy. The account of the check is the source;
// the account of the copy is the one it goes to.
var wordPressCopyRoutePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/wordpress-copy(|/check)$`)

func serveWordPressCopy(w http.ResponseWriter, r *http.Request, s *store) {
	match := wordPressCopyRoutePattern.FindStringSubmatch(r.URL.Path)
	if match == nil {
		writeError(w, ErrInvalid)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var check struct {
		Input WordPressCopyCheckInput `json:"input"`
		Actor string                  `json:"actor"`
	}
	var into struct {
		Input WordPressCopyInput `json:"input"`
		Actor string             `json:"actor"`
	}
	limit := wordPressCopyCheckTimeout
	var err error
	if match[2] != "" {
		err = decodeBody(w, r, &check, []string{"expected_revision"})
	} else {
		limit = WordPressCopyTimeout
		err = decodeBody(w, r, &into, []string{"expected_revision", "source", "source_revision", "https", "db_name", "db_user", "db_password", "reason"})
	}
	if err != nil {
		writeError(w, ErrInvalid)
		return
	}
	// Both run as long as the caller waits, and end when it is gone: a panel
	// that started again takes the half copy away. The server's own limit on
	// reading a request would end them after seconds, so it is lifted.
	control := http.NewResponseController(w)
	for _, e := range []error{control.SetReadDeadline(time.Time{}), control.SetWriteDeadline(time.Now().Add(limit + 2*time.Minute))} {
		if e != nil && !errors.Is(e, http.ErrNotSupported) {
			writeError(w, ErrUnavailable)
			return
		}
	}
	var out any
	if match[2] != "" {
		out, err = s.checkWordPressCopy(r.Context(), match[1], check.Input, check.Actor)
	} else {
		out, err = s.copyWordPress(r.Context(), match[1], into.Input, into.Actor)
	}
	var failed *WordPressCopyError
	if errors.As(err, &failed) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(struct {
			Error string `json:"error"`
			WordPressCopyError
		}{"wordpress_copy_failed", *failed})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

// wordPressCopyClient waits as long as the operation may take.
func (c *client) wordPressCopyClient(limit time.Duration) *http.Client {
	long := *c.long
	long.Timeout = limit + 3*time.Minute
	return &long
}

// CheckWordPressCopy asks whether the account's WordPress can be copied now. A
// refusal comes back as a *WordPressCopyError.
func (c *client) CheckWordPressCopy(ctx context.Context, id string, in WordPressCopyCheckInput, actor string) (WordPressCopyCheck, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(actor, 120) {
		return WordPressCopyCheck{}, ErrInvalid
	}
	var out WordPressCopyCheck
	err := c.send(ctx, c.wordPressCopyClient(wordPressCopyCheckTimeout), "POST", "/v1/accounts/"+id+"/wordpress-copy/check", struct {
		Input WordPressCopyCheckInput `json:"input"`
		Actor string                  `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return WordPressCopyCheck{}, err
	}
	if !wpVersionPattern.MatchString(out.Version) {
		return WordPressCopyCheck{}, ErrUnavailable
	}
	return out, nil
}

// CopyWordPress asks the broker to fill the account from in.Source's
// WordPress. A failure comes back as a *WordPressCopyError; what it made by
// then goes with the account.
func (c *client) CopyWordPress(ctx context.Context, id string, in WordPressCopyInput, actor string) (WordPressCopyResult, error) {
	if !idPattern.MatchString(id) || !validWordPressCopy(in, id) || !validText(actor, 120) {
		return WordPressCopyResult{}, ErrInvalid
	}
	var out WordPressCopyResult
	err := c.send(ctx, c.wordPressCopyClient(WordPressCopyTimeout), "POST", "/v1/accounts/"+id+"/wordpress-copy", struct {
		Input WordPressCopyInput `json:"input"`
		Actor string             `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return WordPressCopyResult{}, err
	}
	if !validWordPressCopyResult(out) {
		return WordPressCopyResult{}, ErrUnavailable
	}
	return out, nil
}

// readWordPressCopyError is the broker's refusal as the client gives it on.
func readWordPressCopyError(reason, detail string, need, free uint64) error {
	if !slices.Contains(wordPressCopyReasons, reason) {
		return ErrUnavailable
	}
	return &WordPressCopyError{Reason: reason, Detail: installDetail([]byte(detail)), Need: need, Free: free}
}
