package hostaccounts

import (
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The terminal's route: POST /v1/accounts/{id}/terminal, with a JSON body
// {"input": {"columns", "rows"}, "actor"} and "Upgrade: sifruno-terminal".
// Once the shell runs it answers 101, and from there the connection carries
// frames (internal/termwire): typed, size and resume from the panel, shown,
// dropped and one ended from the broker. The end of the connection ends the
// terminal. A
// refusal answers as the other routes do, before any 101.
var terminalRoutePattern = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/terminal$`)

const terminalProtocol = "sifruno-terminal"

func serveTerminalRoute(w http.ResponseWriter, r *http.Request, s *store) {
	m := terminalRoutePattern.FindStringSubmatch(r.URL.Path)
	if m == nil || r.Method != http.MethodPost {
		writeError(w, ErrNotFound)
		return
	}
	var in struct {
		Input TerminalInput `json:"input"`
		Actor string        `json:"actor"`
	}
	if !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") || r.Header.Get("Upgrade") != terminalProtocol || decodeBody(w, r, &in, []string{"columns", "rows"}) != nil {
		writeError(w, ErrInvalid)
		return
	}
	l, err := s.openTerminal(r.Context(), m[1], in.Input, in.Actor)
	if err != nil {
		writeError(w, err)
		return
	}
	conn, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.dropTerminal(l)
		writeError(w, ErrUnavailable)
		return
	}
	// The server's own deadlines are for a request.
	if conn.SetDeadline(time.Time{}) == nil {
		_, err = conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + terminalProtocol + "\r\n\r\n"))
	}
	if err != nil {
		conn.Close()
		s.dropTerminal(l)
		return
	}
	s.serveTerminal(l, conn, buffered)
}
