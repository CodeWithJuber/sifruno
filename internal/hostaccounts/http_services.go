package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"
)

// The broker's routes for the services websites run on (services.go):
//
//	GET  /v1/services                   what each does now, and the last restarts
//	POST /v1/services/restart           service, even_if_busy, reason: start one again
//	GET  /v1/services/{word}/log        the last lines of its log
//	GET  /v1/services/{word}/problems   the last warnings and errors in it
//
// {word} is a word of the fixed list, and for problems also "server", the
// whole server's. A restart not made because of other work answers 409
// service_busy, and one that failed 422 service_failed with its step and
// what systemd said.
var servicesPath = regexp.MustCompile(`^/v1/services(?:/restart|/([a-z]{2,16})/(log|problems))?$`)

func servicesRoute(path string) bool { return servicesPath.MatchString(path) }

func serveServices(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	m := servicesPath.FindStringSubmatch(r.URL.Path)
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/services/restart":
		var in struct {
			Input RestartServiceInput `json:"input"`
			Actor string              `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"service", "even_if_busy", "reason"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		// A service may take its time to stop; the restart is on its own
		// limit, not this request's.
		if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(serviceRestartTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
			writeError(w, ErrUnavailable)
			return
		}
		result, err := s.restartService(ctx, in.Input, in.Actor)
		var busy *ServiceBusyError
		var failed *ServiceRestartError
		switch {
		case errors.As(err, &busy):
			w.WriteHeader(409)
			json.NewEncoder(w).Encode(map[string]string{"error": "service_busy", "detail": busy.By})
		case errors.As(err, &failed):
			w.WriteHeader(422)
			json.NewEncoder(w).Encode(map[string]string{"error": "service_failed", "step": failed.Step, "detail": failed.Detail})
		case err != nil:
			writeError(w, err)
		default:
			json.NewEncoder(w).Encode(result)
		}
	case r.Method != http.MethodGet || r.URL.Path == "/v1/services/restart":
		writeError(w, ErrNotFound)
	case !noBody(r):
		writeError(w, ErrInvalid)
	case m[1] == "":
		result, err := s.hostServicesNow(ctx)
		if err != nil {
			writeError(w, err)
			return
		}
		json.NewEncoder(w).Encode(result)
	default:
		result, err := s.serviceLog(ctx, m[1], m[2] == "problems")
		if err != nil {
			writeError(w, err)
			return
		}
		json.NewEncoder(w).Encode(result)
	}
}
