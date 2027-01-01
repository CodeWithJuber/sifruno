package api

import (
	"encoding/json"
	"hash/maphash"
	"net/http"
	"net/netip"
	"sync"

	"golang.org/x/time/rate"
	"sifruno/internal/operator"
)

// What anyone may read without signing in: GET /api/v1/status-page, and only
// while an admin has the page on. The gate (api.go) answers it here before it
// asks who is there, so a cookie or a token changes nothing about the answer.
// While the page is off this answers nothing at all: the request goes on
// through the gate, and ends as one for an address that does not exist.
//
// The answer is statuspage.View, from memory: the groups with their states
// and the admin's words. A visit reads no file, asks no service and starts
// nothing.

// The requests one address may make: an open page asks once a minute, so this
// is room for 600 of them behind one address, as a mobile network may have in
// an outage, and none for a flood.
const (
	statusVisitsBurst     = 240
	statusVisitsPerSecond = 10
	statusVisitBuckets    = 4096
)

const statusVisitsTooMany = "Your network asked for the status page too often in a short time, so this answer was left out. Wait a minute, then reload the page."

// statusVisits limits each address on its own. Addresses share a fixed number
// of buckets, so visitors cannot make the panel keep more.
type statusVisits struct {
	seed    maphash.Seed
	mu      sync.Mutex
	buckets [statusVisitBuckets]*rate.Limiter
}

func newStatusVisits() *statusVisits { return &statusVisits{seed: maphash.MakeSeed()} }

func (v *statusVisits) allow(address string) bool {
	// One home or server has a whole IPv6 /64, so that is one address here.
	if ip, err := netip.ParseAddr(address); err == nil && ip.Is6() && !ip.Is4In6() {
		if network, err := ip.WithZone("").Prefix(64); err == nil {
			address = network.String()
		}
	}
	i := maphash.String(v.seed, address) % statusVisitBuckets
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.buckets[i] == nil {
		v.buckets[i] = rate.NewLimiter(statusVisitsPerSecond, statusVisitsBurst)
	}
	return v.buckets[i].Allow()
}

// serveStatusPage answers a visitor and reports whether it did.
func serveStatusPage(w http.ResponseWriter, r *http.Request, o Options, visits *statusVisits) bool {
	if r.URL.Path != statusPagePath || (r.Method != http.MethodGet && r.Method != http.MethodHead) || o.StatusPage == nil {
		return false
	}
	view, on := o.StatusPage.Public()
	if !on {
		return false
	}
	if !visits.allow(requestFrom(r)) {
		w.Header().Set("Retry-After", "60")
		operator.WriteError(w, http.StatusTooManyRequests, "too_many_requests", statusVisitsTooMany)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(view)
	}
	return true
}
