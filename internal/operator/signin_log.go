package operator

import (
	"net/http"
	"net/netip"
	"time"
)

// Failed sign-ins are written to the panel's log, one line each with the
// time and the address the request came from, and nothing else: no
// username, no password, no code. fail2ban's sifruno-panel filter
// (internal/hostaccounts, security.go) counts these lines in the panel
// unit's journal and blocks an address that fails too often.

// SignInFailedLine is that line. Its words are what the filter matches:
// change both together.
func SignInFailedLine(at time.Time, address netip.Addr) string {
	return "Sign-in failed at " + at.UTC().Format(time.RFC3339) + " from " + address.String()
}

// LogFailedSignIns sends each failed sign-in's line to logf (the panel's
// standard error, which is the journal under systemd). Call it once, before
// the panel serves; without it nothing is written.
func (m *Manager) LogFailedSignIns(logf func(string)) {
	m.signInLog.Store(&logf)
}

// statusRecorder keeps the status a handler answered.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// signInAttempt wraps a sign-in handler: an answer of 401 (a wrong access
// key, password, code or passkey) is a failed sign-in. A refusal for any
// other reason (the rate limit, a login turned off, a bad request) is not:
// it says nothing of whether the person knew the password.
func (m *Manager) signInAttempt(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		next(rec, r)
		if rec.status != http.StatusUnauthorized {
			return
		}
		logf := m.signInLog.Load()
		if logf == nil {
			return
		}
		from, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			return
		}
		(*logf)(SignInFailedLine(m.now(), from.Addr().Unmap()))
	}
}
