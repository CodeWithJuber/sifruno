package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"
)

// The routes of an app in a container (container.go). The values of its
// environment come in on the first POST and never leave the broker again.
var containerRoutePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/container(|/log|/change)$`)

func serveContainer(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	match := containerRoutePattern.FindStringSubmatch(r.URL.Path)
	if match == nil {
		writeError(w, ErrInvalid)
		return
	}
	id, op := match[1], match[2]
	if r.Method == "GET" && op != "/change" {
		if r.ContentLength != 0 {
			writeError(w, ErrInvalid)
			return
		}
		var out any
		var err error
		if op == "" {
			out, err = s.Container(ctx, id)
		} else {
			var lines []ContainerLogLine
			lines, err = s.ContainerLog(ctx, id)
			out = containerLog{Lines: lines}
		}
		if err != nil {
			writeContainerError(w, err)
			return
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	if r.Method != "POST" || op == "/log" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var set struct {
		Input ContainerInput `json:"input"`
		Actor string         `json:"actor"`
	}
	var change struct {
		Input ContainerChange `json:"input"`
		Actor string          `json:"actor"`
	}
	var err error
	if op == "" {
		err = decodeBodyWithin(w, r, &set, []string{"image", "port", "command", "env", "expected_revision", "reason"}, maxContainerRequest)
	} else {
		err = decodeBody(w, r, &change, []string{"action", "expected_revision", "reason"})
	}
	if err != nil {
		writeError(w, ErrInvalid)
		return
	}
	// A download takes minutes; the change runs on its own limit, not on this
	// request's.
	if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(ContainerTime + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
		writeError(w, ErrUnavailable)
		return
	}
	var out Container
	if op == "" {
		out, err = s.SetContainer(ctx, id, set.Input, set.Actor)
	} else {
		out, err = s.ChangeContainer(ctx, id, change.Input, change.Actor)
	}
	if err != nil {
		writeContainerError(w, err)
		return
	}
	json.NewEncoder(w).Encode(out)
}

type containerLog struct {
	Lines []ContainerLogLine `json:"lines"`
}

func writeContainerError(w http.ResponseWriter, err error) {
	var failed *ContainerError
	if !errors.As(err, &failed) {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusUnprocessableEntity)
	json.NewEncoder(w).Encode(struct {
		Error  string `json:"error"`
		Step   string `json:"step"`
		Detail string `json:"detail"`
		Ports  []int  `json:"ports,omitempty"`
	}{"container_failed", failed.Step, failed.Detail, failed.Ports})
}

// maxContainerLogBytes is room for maxLogLines lines of maxLogText bytes as
// JSON writes them.
const maxContainerLogBytes = 4 << 20

func (c *client) Container(ctx context.Context, id string) (Container, error) {
	if !idPattern.MatchString(id) {
		return Container{}, ErrInvalid
	}
	var out Container
	err := c.request(ctx, "GET", "/v1/accounts/"+id+"/container", nil, &out)
	return out, err
}

func (c *client) ContainerLog(ctx context.Context, id string) ([]ContainerLogLine, error) {
	if !idPattern.MatchString(id) {
		return nil, ErrInvalid
	}
	var out containerLog
	err := c.send(ctx, c.slow, "GET", "/v1/accounts/"+id+"/container/log", nil, &out, maxContainerLogBytes)
	return out.Lines, err
}

func (c *client) SetContainer(ctx context.Context, id string, in ContainerInput, actor string) (Container, error) {
	if !idPattern.MatchString(id) || !validContainerInput(in) || !validText(actor, 120) {
		return Container{}, ErrInvalid
	}
	long := *c.slow
	long.Timeout = ContainerTime + 2*time.Minute
	var out Container
	err := c.exchange(ctx, &long, "POST", "/v1/accounts/"+id+"/container", struct {
		Input ContainerInput `json:"input"`
		Actor string         `json:"actor"`
	}{in, actor}, maxContainerRequest, &out, maxResponseBytes)
	return out, err
}

func (c *client) ChangeContainer(ctx context.Context, id string, in ContainerChange, actor string) (Container, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(in.Reason, 500) || !validText(actor, 120) {
		return Container{}, ErrInvalid
	}
	long := *c.slow
	long.Timeout = ContainerTime + 2*time.Minute
	var out Container
	err := c.send(ctx, &long, "POST", "/v1/accounts/"+id+"/container/change", struct {
		Input ContainerChange `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}
