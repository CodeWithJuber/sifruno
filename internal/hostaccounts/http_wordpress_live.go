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

// The three routes of putting a test copy live. The account is the live
// website.
var wordPressLiveRoutePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/wordpress-live(|/check|/undo)$`)

func serveWordPressLive(w http.ResponseWriter, r *http.Request, s *store) {
	match := wordPressLiveRoutePattern.FindStringSubmatch(r.URL.Path)
	if match == nil {
		writeError(w, ErrInvalid)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var run func(ctx context.Context, id string) (any, error)
	var limit time.Duration
	var err error
	switch match[2] {
	case "/check":
		var in struct {
			Input WordPressLiveCheckInput `json:"input"`
			Actor string                  `json:"actor"`
		}
		limit = 2 * wordPressCopyCheckTimeout
		err = decodeBody(w, r, &in, []string{"expected_revision", "source", "source_revision", "files_only"})
		run = func(ctx context.Context, id string) (any, error) {
			return s.checkWordPressLive(ctx, id, in.Input, in.Actor)
		}
	case "/undo":
		var in struct {
			Input WordPressLiveUndoInput `json:"input"`
			Actor string                 `json:"actor"`
		}
		limit = 2 * backupTimeout
		err = decodeBody(w, r, &in, []string{"expected_revision", "backup", "reason"})
		run = func(ctx context.Context, id string) (any, error) {
			return s.undoWordPressLive(ctx, id, in.Input, in.Actor)
		}
	default:
		var in struct {
			Input WordPressLiveInput `json:"input"`
			Actor string             `json:"actor"`
		}
		limit = WordPressCopyTimeout
		err = decodeBody(w, r, &in, []string{"expected_revision", "source", "source_revision", "files_only", "backup", "reason"})
		run = func(ctx context.Context, id string) (any, error) {
			return s.putWordPressLive(ctx, id, in.Input, in.Actor)
		}
	}
	if err != nil {
		writeError(w, ErrInvalid)
		return
	}
	// As for a copy: the server's own limits would end these after seconds.
	control := http.NewResponseController(w)
	for _, e := range []error{control.SetReadDeadline(time.Time{}), control.SetWriteDeadline(time.Now().Add(limit + 2*time.Minute))} {
		if e != nil && !errors.Is(e, http.ErrNotSupported) {
			writeError(w, ErrUnavailable)
			return
		}
	}
	out, err := run(r.Context(), match[1])
	var failed *WordPressCopyError
	if errors.As(err, &failed) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		json.NewEncoder(w).Encode(struct {
			Error string `json:"error"`
			WordPressCopyError
		}{"wordpress_live_failed", *failed})
		return
	}
	answerBackup(w, out, err)
}

func (c *client) wordPressLive(ctx context.Context, limit time.Duration, path string, in any, actor string, out any) error {
	return c.send(ctx, c.wordPressCopyClient(limit), "POST", path, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{in, actor}, out, maxResponseBytes)
}

// CheckWordPressLive asks whether in.Source can be put live over the account
// now. A refusal comes back as a *WordPressCopyError.
func (c *client) CheckWordPressLive(ctx context.Context, id string, in WordPressLiveCheckInput, actor string) (WordPressLiveCheck, error) {
	if !idPattern.MatchString(id) || !validWordPressLiveCheck(in, id) || !validText(actor, 120) {
		return WordPressLiveCheck{}, ErrInvalid
	}
	var out WordPressLiveCheck
	if err := c.wordPressLive(ctx, 2*wordPressCopyCheckTimeout, "/v1/accounts/"+id+"/wordpress-live/check", in, actor, &out); err != nil {
		return WordPressLiveCheck{}, err
	}
	if !wpVersionPattern.MatchString(out.Version) {
		return WordPressLiveCheck{}, ErrUnavailable
	}
	return out, nil
}

// PutWordPressLive asks the broker to fill the account from in.Source, its test
// copy. After any error the website can be closed: UndoWordPressLive opens it
// again, as it was.
func (c *client) PutWordPressLive(ctx context.Context, id string, in WordPressLiveInput, actor string) (WordPressLiveResult, error) {
	if !idPattern.MatchString(id) || !validWordPressLive(in, id) || !validText(actor, 120) {
		return WordPressLiveResult{}, ErrInvalid
	}
	var out WordPressLiveResult
	if err := c.wordPressLive(ctx, WordPressCopyTimeout, "/v1/accounts/"+id+"/wordpress-live", in, actor, &out); err != nil {
		return WordPressLiveResult{}, err
	}
	if !wpVersionPattern.MatchString(out.Version) || len(out.Replaced) > 1000 || slices.ContainsFunc(out.Replaced, func(a WordPressCopyAddress) bool { return !validDomain(a.Name) }) {
		return WordPressLiveResult{}, ErrUnavailable
	}
	return out, nil
}

// UndoWordPressLive puts the account back as in.Backup has it, when a copy was
// put live, or began to be, with that backup. A failure comes back as a
// *WordPressCopyError or a *BackupError, and it can be asked for again.
func (c *client) UndoWordPressLive(ctx context.Context, id string, in WordPressLiveUndoInput, actor string) (WordPressLiveUndoResult, error) {
	if !idPattern.MatchString(id) || !validWordPressLiveUndo(in) || !validText(actor, 120) {
		return WordPressLiveUndoResult{}, ErrInvalid
	}
	var out WordPressLiveUndoResult
	err := c.wordPressLive(ctx, 2*backupTimeout, "/v1/accounts/"+id+"/wordpress-live/undo", in, actor, &out)
	return out, err
}

// readWordPressLiveError is the broker's refusal as the client gives it on.
func readWordPressLiveError(reason, detail string, need, free uint64, live bool) error {
	if !slices.Contains(wordPressLiveReasons, reason) {
		return ErrUnavailable
	}
	return &WordPressCopyError{Reason: reason, Detail: installDetail([]byte(detail)), Need: need, Free: free, Live: live}
}
