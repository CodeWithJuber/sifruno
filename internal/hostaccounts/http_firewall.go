package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"
)

// The broker's routes for the web application firewall (firewall.go):
//
//	GET  /v1/firewall                        the server's setting
//	POST /v1/firewall                        enabled, mode, customers_may_change (may be left out),
//	                                         wordpress_sites, expected_revision, reason
//	GET  /v1/firewall/events                 the requests it last matched, every website's
//	GET  /v1/accounts/{id}/firewall          one website's setting
//	POST /v1/accounts/{id}/firewall          off, rules_off, wordpress, expected_revision, reason
//	GET  /v1/accounts/{id}/firewall/events   the requests it last matched on that website
//
// A server not set up with --waf answers 409 firewall_off, and turning it on
// without its files 409 firewall_missing.
var firewallPath = regexp.MustCompile(`^/v1/(?:accounts/([a-f0-9]{32})/)?firewall(/events)?$`)

// maxFirewallRequestBytes bounds a server change, which may name every
// website.
const maxFirewallRequestBytes = 128 << 10

func firewallRoute(path string) bool { return firewallPath.MatchString(path) }

func serveFirewall(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	m := firewallPath.FindStringSubmatch(r.URL.Path)
	id, events := m[1], m[2] != ""
	// A change runs the web apply, on its own limit.
	if r.Method == http.MethodPost {
		if e := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(webApplyTimeout + time.Minute)); e != nil && !errors.Is(e, http.ErrNotSupported) {
			writeError(w, ErrUnavailable)
			return
		}
	}
	answer := func(v any, err error) {
		if err != nil {
			writeError(w, err)
			return
		}
		json.NewEncoder(w).Encode(v)
	}
	switch {
	case r.Method == http.MethodPost && !events && id == "":
		var in struct {
			Input FirewallInput `json:"input"`
			Actor string        `json:"actor"`
		}
		if decodeBodyWithin(w, r, &in, []string{"enabled", "mode", "customers_may_change", "wordpress_sites", "expected_revision", "reason"}, maxFirewallRequestBytes) != nil {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.setFirewall(ctx, in.Input, in.Actor))
	case r.Method == http.MethodPost && !events:
		var in struct {
			Input SiteFirewallInput `json:"input"`
			Actor string            `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"off", "rules_off", "wordpress", "expected_revision", "reason"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		answer(s.setSiteFirewall(ctx, id, in.Input, in.Actor))
	case r.Method != http.MethodGet:
		writeError(w, ErrNotFound)
	case !noBody(r):
		writeError(w, ErrInvalid)
	case events:
		answer(s.firewallEventsFor(ctx, id))
	case id == "":
		answer(s.getFirewall(ctx))
	default:
		answer(s.getSiteFirewall(ctx, id))
	}
}
