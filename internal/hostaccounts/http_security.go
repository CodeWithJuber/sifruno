package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// The broker's routes for firewall and sign-in blocking (security.go):
//
//	GET  /v1/security                  what firewalld and fail2ban do now
//	POST /v1/security/install          dnf for fail2ban and firewalld, in the background
//	POST /v1/security/signin-blocking  on, admin_address
//	POST /v1/security/unblock          address, service
//	POST /v1/security/never-block      addresses: the whole list
//	POST /v1/security/firewall/start   turn firewalld on, SSH let in first
//
// A change refused because of how the server is answers 409
// security_refused with its reason, and one that failed 422
// security_failed with its step and what the command said.
func securityRoute(path string) bool {
	switch path {
	case "/v1/security", "/v1/security/install", "/v1/security/signin-blocking", "/v1/security/unblock",
		"/v1/security/never-block", "/v1/security/firewall/start":
		return true
	}
	return false
}

func serveSecurity(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	answer := func(result SecurityState, err error) { answerSecurity(w, result, err) }
	if r.URL.Path == "/v1/security" {
		if r.Method != http.MethodGet {
			writeError(w, ErrNotFound)
			return
		}
		if !noBody(r) {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.securityState(ctx))
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, ErrNotFound)
		return
	}
	// A change waits for systemctl and fail2ban; it is on its own limit.
	if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(securityChangeTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
		writeError(w, ErrUnavailable)
		return
	}
	switch r.URL.Path {
	case "/v1/security/install", "/v1/security/firewall/start":
		var in struct {
			Input struct{} `json:"input"`
			Actor string   `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if r.URL.Path == "/v1/security/install" {
			answer(s.installSecurity(ctx, in.Actor))
		} else {
			answer(s.startFirewall(ctx, in.Actor))
		}
	case "/v1/security/signin-blocking":
		var in struct {
			Input SigninBlockingInput `json:"input"`
			Actor string              `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"on", "admin_address"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.setSigninBlocking(ctx, in.Input, in.Actor))
	case "/v1/security/unblock":
		var in struct {
			Input UnblockInput `json:"input"`
			Actor string       `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"address", "service"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.unblock(ctx, in.Input, in.Actor))
	case "/v1/security/never-block":
		var in struct {
			Input NeverBlockInput `json:"input"`
			Actor string          `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"addresses"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.setNeverBlock(ctx, in.Input, in.Actor))
	}
}

// answerSecurity writes the state, or the refusal or failure, or the usual
// error.
func answerSecurity(w http.ResponseWriter, result SecurityState, err error) {
	var refused *SecurityRefusedError
	var failed *SecurityFailedError
	switch {
	case errors.As(err, &refused):
		w.WriteHeader(409)
		json.NewEncoder(w).Encode(map[string]string{"error": "security_refused", "reason": refused.Reason})
	case errors.As(err, &failed):
		w.WriteHeader(422)
		json.NewEncoder(w).Encode(map[string]string{"error": "security_failed", "step": failed.Step, "detail": failed.Detail})
	case err != nil:
		writeError(w, err)
	default:
		json.NewEncoder(w).Encode(result)
	}
}
