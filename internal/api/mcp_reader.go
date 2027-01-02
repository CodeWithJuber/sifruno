package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"sifruno/internal/mcp"
)

// maxMCPReading bounds an answer of the API that a tool reads: the list of
// some thousand websites.
const maxMCPReading = 8 << 20

// mcpReader reads the panel's API as the assistant that asked.
type mcpReader struct {
	panel http.Handler
	from  *http.Request
}

type mcpAskedKey struct{}

// mcpAsked reports whether the request is one an mcpReader made.
func mcpAsked(ctx context.Context) bool { return ctx.Value(mcpAskedKey{}) != nil }

// get asks for one path of the API and reads its answer into out. The request
// goes the way any other does: same listener, same address it came from, same
// token, and nothing else of what the assistant sent.
func (m mcpReader) get(ctx context.Context, path string, out any) error {
	r, err := http.NewRequestWithContext(context.WithValue(ctx, mcpAskedKey{}, true), http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	r.Host, r.RemoteAddr, r.TLS, r.RequestURI = m.from.Host, m.from.RemoteAddr, m.from.TLS, path
	r.Header["Authorization"] = m.from.Header.Values("Authorization")
	w := &mcpReading{header: http.Header{}}
	m.panel.ServeHTTP(w, r)
	switch {
	case ctx.Err() != nil:
		return &mcp.Refusal{Text: "The panel took too long to read this, so there is no answer. Try again in a minute."}
	case w.tooLarge:
		return &mcp.Refusal{Text: "The panel's own answer is too large to read here. Look at it in the panel."}
	case w.status != 0 && w.status != http.StatusOK:
		var problem struct {
			Detail string `json:"detail"`
		}
		if json.Unmarshal(w.body.Bytes(), &problem) != nil || problem.Detail == "" {
			problem.Detail = "The panel could not read this (HTTP " + strconv.Itoa(w.status) + "). Try again; if it stays like this, look at it in the panel."
		}
		return &mcp.Refusal{Text: problem.Detail}
	}
	return json.Unmarshal(w.body.Bytes(), out)
}

// mcpReading keeps an answer of the API.
type mcpReading struct {
	header   http.Header
	status   int
	body     bytes.Buffer
	tooLarge bool
}

func (w *mcpReading) Header() http.Header { return w.header }

func (w *mcpReading) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *mcpReading) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.body.Len()+len(p) > maxMCPReading {
		w.tooLarge = true
		return 0, errors.New("larger than a tool reads")
	}
	return w.body.Write(p)
}
