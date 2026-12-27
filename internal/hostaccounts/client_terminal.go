package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"sifruno/internal/termwire"
)

var _ TerminalService = (*client)(nil)

func (c *client) OpenTerminal(ctx context.Context, id string, in TerminalInput, actor string) (Terminal, error) {
	if ctx == nil || !validTerminal(id, in, actor) {
		return nil, ErrInvalid
	}
	if !c.configured {
		return nil, ErrUnavailable
	}
	b, err := json.Marshal(struct {
		Input TerminalInput `json:"input"`
		Actor string        `json:"actor"`
	}{in, actor})
	if err != nil {
		return nil, ErrInvalid
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/accounts/"+id+"/terminal", bytes.NewReader(b))
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", terminalProtocol)
	// No time limit of the client's: it would end the connection too. The
	// caller's ctx bounds the answer, and nothing after it.
	h := *c.http
	h.Timeout = 0
	response, err := h.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		defer response.Body.Close()
		data, err := io.ReadAll(io.LimitReader(response.Body, 8<<10))
		if err != nil {
			return nil, ErrUnavailable
		}
		return nil, terminalRefusal(data)
	}
	conn, ok := response.Body.(io.ReadWriteCloser)
	if !ok || response.Header.Get("Upgrade") != terminalProtocol {
		response.Body.Close()
		return nil, ErrUnavailable
	}
	return newTerminalClient(conn), nil
}

// terminalRefusal reads the route's error answer.
func terminalRefusal(data []byte) error {
	var failure struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &failure) != nil {
		return ErrUnavailable
	}
	switch failure.Error {
	case "terminal_limit":
		return ErrTerminalLimit
	case "invalid":
		return ErrInvalid
	case "conflict":
		return ErrConflict
	case "not_found":
		return ErrNotFound
	case "recovery":
		return ErrRecovery
	}
	return ErrUnavailable
}

// terminalClient is the panel's end of the connection.
type terminalClient struct {
	conn   io.ReadWriteCloser
	frames *termwire.Reader
	mu     sync.Mutex // one frame at a time
	over   bool
}

func newTerminalClient(conn io.ReadWriteCloser) *terminalClient {
	return &terminalClient{conn: conn, frames: termwire.NewReader(conn, termwire.Shown, termwire.Dropped, termwire.Ended)}
}

func (t *terminalClient) Next() ([]byte, termwire.End, error) {
	if t.over {
		return nil, termwire.End{}, ErrUnavailable
	}
	kind, content, err := t.frames.Next()
	if err != nil {
		t.over = true
		return nil, termwire.End{}, ErrUnavailable
	}
	switch kind {
	case termwire.Shown:
		return content, termwire.End{}, nil
	case termwire.Dropped:
		return nil, termwire.End{}, ErrTerminalDropped
	}
	t.over = true
	end, ok := termwire.DecodeEnd(content)
	if !ok {
		return nil, termwire.End{}, ErrUnavailable
	}
	return nil, end, io.EOF
}

func (t *terminalClient) Type(p []byte) error {
	for len(p) > 0 {
		n := min(len(p), termwire.Max)
		if err := t.send(termwire.Typed, p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

func (t *terminalClient) Resume() error { return t.send(termwire.Resume, nil) }

func (t *terminalClient) Resize(columns, rows int) error {
	if !termwire.ValidSize(columns, rows) {
		return ErrInvalid
	}
	return t.send(termwire.Size, termwire.EncodeSize(columns, rows))
}

func (t *terminalClient) send(kind byte, content []byte) error {
	frame, err := termwire.Append(make([]byte, 0, len(content)+8), kind, content)
	if err != nil {
		return ErrInvalid
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err = t.conn.Write(frame); err != nil {
		return ErrUnavailable
	}
	return nil
}

func (t *terminalClient) Close() error { return t.conn.Close() }
