package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// The firewall's settings (firewall.go) in firewallBucket:
//
//	"server"      firewallState: on or off, the mode, the revision
//	"site/<id>"   SiteFirewall: one website's own, once it has one
//	"applying"    firewallUndo: while a change is put in force, what it
//	              replaces
//
// A change writes its settings and "applying" in one transaction, renders
// and loads the web config, then deletes "applying". A config the web
// server's test refuses puts the old settings back. A broker that stopped
// in between finds "applying" at its next start and renders the settings
// again (finishFirewallAtStart), or puts back what it names if the test
// refuses them.
var firewallBucket = []byte("hostbroker-firewall-v1")

const firewallServerKey, firewallApplyingKey = "server", "applying"

func firewallSiteKey(id string) []byte { return []byte("site/" + id) }

// firewallState is the server's setting as the broker keeps it. Revision 0
// is a server that never changed it: off, in Detect only, revision 1.
type firewallState struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	// CustomersLocked: customers may not change the firewall on their
	// websites. False, the zero value, is the default: they may.
	CustomersLocked bool   `json:"customers_locked,omitempty"`
	Revision        uint64 `json:"revision"`
}

func (f firewallState) settled() firewallState {
	if f.Revision == 0 {
		return firewallState{Mode: olsweb.WAFDetect, Revision: 1}
	}
	return f
}

// waf is the server setting for olsweb, nil while the firewall is off.
func (f firewallState) waf() *olsweb.WAF {
	if !f.Enabled {
		return nil
	}
	return &olsweb.WAF{Mode: f.Mode}
}

// firewallUndo is what a change replaces: the server's setting, and each
// website's it changes (Revision 0: the website had none).
type firewallUndo struct {
	Server firewallState           `json:"server"`
	Sites  map[string]SiteFirewall `json:"sites"`
}

func defaultSiteFirewall() SiteFirewall { return SiteFirewall{RulesOff: []int{}, Revision: 1} }

// loadFirewall reads the settings into the store and gives the server's to
// the system for the first render. s.mu is not needed: nothing else runs.
func (s *store) loadFirewall() error {
	if host, able := s.native.(interface{ firewallSystem() firewallSystem }); able {
		s.firewall = host.firewallSystem()
	}
	s.fwSites = map[string]SiteFirewall{}
	if s.firewall == nil {
		return nil
	}
	return s.readFirewall()
}

// readFirewall reads firewallBucket into the store.
func (s *store) readFirewall() error {
	s.fwServer, s.fwSites = firewallState{}, map[string]SiteFirewall{}
	var applying bool
	err := s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(firewallBucket)
		if err != nil {
			return err
		}
		applying = b.Get([]byte(firewallApplyingKey)) != nil
		if raw := b.Get([]byte(firewallServerKey)); raw != nil {
			var f firewallState
			if json.Unmarshal(raw, &f) != nil || f.Revision == 0 || !validFirewallMode(f.Mode) {
				return ErrRecovery
			}
			s.fwServer = f
		}
		c := b.Cursor()
		prefix := []byte("site/")
		for k, v := c.Seek(prefix); k != nil && len(k) > len(prefix) && string(k[:len(prefix)]) == string(prefix); k, v = c.Next() {
			id := string(k[len(prefix):])
			var f SiteFirewall
			if !idPattern.MatchString(id) || json.Unmarshal(v, &f) != nil || !validSiteFirewall(f) {
				return ErrRecovery
			}
			s.fwSites[id] = f
		}
		return nil
	})
	if err != nil {
		return ErrRecovery
	}
	s.fwApplying = applying
	s.firewall.SetFirewall(s.fwServer.settled().waf())
	return nil
}

// finishFirewallAtStart puts in force a change a stopped broker left (see
// firewallBucket), before the socket accepts requests.
func (s *store) finishFirewallAtStart(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firewall == nil || !s.fwApplying || s.web == nil {
		return nil
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return err
	}
	var undo firewallUndo
	err = s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(firewallBucket).Get([]byte(firewallApplyingKey))
		if raw == nil || json.Unmarshal(raw, &undo) != nil {
			return ErrRecovery
		}
		return nil
	})
	if err != nil {
		return err
	}
	e := s.applySites(ctx, items, "")
	if errors.Is(e, ErrWebRejected) {
		s.undoFirewall(undo)
		if e := s.saveFirewall(undo.Server, undo.Sites, nil); e != nil {
			return e
		}
		s.fwApplying = false
		return s.applySites(ctx, items, "")
	}
	if e != nil {
		return e
	}
	if e := s.saveFirewall(firewallState{}, nil, nil); e != nil {
		return e
	}
	s.fwApplying = false
	return nil
}

// saveFirewall writes a server setting (Revision 0: unchanged), website
// settings (Revision 0: removed) and the undo note (nil: removed) in one
// transaction.
func (s *store) saveFirewall(server firewallState, sites map[string]SiteFirewall, undo *firewallUndo) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(firewallBucket)
		if err != nil {
			return err
		}
		if server.Revision != 0 {
			raw, _ := json.Marshal(server)
			if err := b.Put([]byte(firewallServerKey), raw); err != nil {
				return err
			}
		}
		for id, f := range sites {
			if f.Revision == 0 {
				if err := b.Delete(firewallSiteKey(id)); err != nil {
					return err
				}
				continue
			}
			raw, _ := json.Marshal(f)
			if err := b.Put(firewallSiteKey(id), raw); err != nil {
				return err
			}
		}
		if undo == nil {
			return b.Delete([]byte(firewallApplyingKey))
		}
		raw, _ := json.Marshal(undo)
		return b.Put([]byte(firewallApplyingKey), raw)
	})
}

// undoFirewall puts the settings an undo note names back in memory and in
// the system's next render. s.mu is held.
func (s *store) undoFirewall(undo firewallUndo) {
	if undo.Server.Revision != 0 {
		s.fwServer = undo.Server
	}
	for id, f := range undo.Sites {
		if f.Revision == 0 {
			delete(s.fwSites, id)
		} else {
			s.fwSites[id] = f
		}
	}
	s.firewall.SetFirewall(s.fwServer.settled().waf())
}

// firewallChecks reports whether the firewall checks a website's requests:
// the server's is on and the website's own is not off. s.mu is held.
func (s *store) firewallChecks(id string) bool {
	return s.fwServer.settled().Enabled && !s.fwSites[id].Off
}

// firewallBlocks reports whether the firewall refuses what its rules match
// on a website: it checks it, in Block. s.mu is held.
func (s *store) firewallBlocks(id string) bool {
	return s.firewallChecks(id) && s.fwServer.settled().Mode == "block"
}

// changeFirewall puts a change in force: the new server setting (Revision
// 0: unchanged) and the websites' settings it changes. s.mu is held and
// items come from mutationReady. A config the test refuses is undone and
// answers ErrWebRejected. Once the change is in force it answers the live
// websites it turned the firewall on for, or turned to Block, whose page
// caches the caller empties after s.mu is released (emptyFirewallCaches).
func (s *store) changeFirewall(ctx context.Context, items []record, subject string, server firewallState, sites map[string]SiteFirewall) ([]record, error) {
	checked, blocked := map[string]bool{}, map[string]bool{}
	for _, r := range items {
		checked[r.Account.ID], blocked[r.Account.ID] = s.firewallChecks(r.Account.ID), s.firewallBlocks(r.Account.ID)
	}
	undo := firewallUndo{Sites: map[string]SiteFirewall{}}
	if server.Revision != 0 {
		undo.Server = s.fwServer.settled()
	}
	for id := range sites {
		undo.Sites[id] = s.fwSites[id] // Revision 0 when it had none
	}
	if err := s.saveFirewall(server, sites, &undo); err != nil {
		return nil, ErrUnavailable
	}
	s.fwApplying = true
	if server.Revision != 0 {
		s.fwServer = server
	}
	for id, f := range sites {
		s.fwSites[id] = f
	}
	s.firewall.SetFirewall(s.fwServer.settled().waf())
	e := s.applySites(ctx, items, subject)
	if e == nil {
		if s.saveFirewall(firewallState{}, nil, nil) == nil {
			s.fwApplying = false
		}
		var turnedOn []record
		for _, r := range items {
			id := r.Account.ID
			if r.Web.enabled() && (!checked[id] && s.firewallChecks(id) || !blocked[id] && s.firewallBlocks(id)) {
				turnedOn = append(turnedOn, r)
			}
		}
		return turnedOn, nil
	}
	s.undoFirewall(undo)
	if !errors.Is(e, ErrWebRejected) {
		// The config may be half in place: render the old settings again.
		if again := s.applySites(ctx, items, subject); again != nil {
			logRecovery("firewall", record{}, "render the settings before the change again", again)
		}
	}
	if s.saveFirewall(undo.Server, undo.Sites, nil) != nil {
		logRecovery("firewall", record{}, "keep the settings before the change", ErrUnavailable)
	} else {
		s.fwApplying = false
	}
	if errors.Is(e, ErrWebRejected) {
		return nil, ErrWebRejected
	}
	return nil, ErrUnavailable
}

// emptyFirewallCaches empties the page caches of the websites a change
// turned the firewall on for, or turned to Block. OpenLiteSpeed answers a
// page it has cached before the firewall sees the request, so a page
// cached while the firewall was off, or only logging in Detect only, would
// be served unchecked, or not refused, until it expires, up to a week. A
// page cached while the firewall blocks was checked when it was made. It runs after s.mu is released, as a restore's does: emptying a
// store is file work. A failure is logged and does not undo the change,
// which is in force; the website's own purge still works.
func (s *store) emptyFirewallCaches(ctx context.Context, sites []record) {
	for _, r := range sites {
		s.emptySiteCache(ctx, "firewall", r)
	}
}

// firewallNow is the server's setting as an answer. s.mu is held.
func (s *store) firewallNow() Firewall {
	f := s.fwServer.settled()
	out := Firewall{Offered: s.firewall != nil, Enabled: f.Enabled, Mode: f.Mode, RuleSet: FirewallRuleSet, CustomersMayChange: !f.CustomersLocked, Revision: f.Revision}
	if s.firewall != nil {
		out.Ready = s.firewall.FirewallReady() == nil
	}
	return out
}

func (s *store) getFirewall(ctx context.Context) (Firewall, error) {
	if ctx == nil {
		return Firewall{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.healthy() != nil {
		return Firewall{}, ErrUnavailable
	}
	return s.firewallNow(), nil
}

// setFirewall turns the firewall on or off for the server, or changes its
// mode or whether customers may change it on their websites, and marks the
// websites the panel names as WordPress. Only the last setting changed
// needs no new web config: it is saved alone.
func (s *store) setFirewall(ctx context.Context, in FirewallInput, actor string) (Firewall, error) {
	if snapshotReentry(ctx, s) {
		return Firewall{}, ErrConflict
	}
	var turnedOn []record
	// Deferred before the unlock, so it runs after it.
	defer func() { s.emptyFirewallCaches(ctx, turnedOn) }()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validFirewallInput(in, actor) {
		return Firewall{}, ErrInvalid
	}
	if s.firewall == nil || s.web == nil {
		return Firewall{}, ErrFirewallOff
	}
	now := s.fwServer.settled()
	if in.ExpectedRevision != now.Revision || now.Revision == ^uint64(0) {
		return Firewall{}, ErrConflict
	}
	// Turning it on, or changing the mode it checks in, needs its files;
	// turning it off, or the customers' setting, does not.
	if *in.Enabled && (!now.Enabled || in.Mode != now.Mode) && s.firewall.FirewallReady() != nil {
		return Firewall{}, ErrFirewallMissing
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return Firewall{}, err
	}
	known := map[string]bool{}
	for _, r := range items {
		known[r.Account.ID] = true
	}
	sites := map[string]SiteFirewall{}
	for _, id := range in.WordPressSites {
		f, had := s.fwSites[id]
		if !had {
			f = defaultSiteFirewall()
		}
		if !known[id] || f.WordPress || f.Revision == ^uint64(0) {
			continue
		}
		f.WordPress = true
		f.RulesOff = slices.Clone(f.RulesOff)
		f.Revision++
		sites[id] = f
	}
	next := firewallState{Enabled: *in.Enabled, Mode: in.Mode, CustomersLocked: now.CustomersLocked, Revision: now.Revision}
	if in.CustomersMayChange != nil {
		next.CustomersLocked = !*in.CustomersMayChange
	}
	if next == now && len(sites) == 0 {
		return s.firewallNow(), nil
	}
	next.Revision++
	if next.Enabled == now.Enabled && next.Mode == now.Mode && len(sites) == 0 && !s.fwApplying {
		// The customers' setting alone: nothing for the web server. (With
		// an earlier change not yet known to be in force, the full path
		// below renders it again.)
		if err := s.saveFirewall(next, nil, nil); err != nil {
			return Firewall{}, ErrUnavailable
		}
		s.fwServer = next
	} else if turnedOn, err = s.changeFirewall(ctx, items, "", next, sites); err != nil {
		return Firewall{}, err
	}
	fmt.Fprintf(os.Stderr, "sifruno broker: firewall: on=%t mode=%s customers_may_change=%t by %q (%s)\n", next.Enabled, next.Mode, !next.CustomersLocked, actor, in.Reason)
	return s.firewallNow(), nil
}

// siteFirewallOf is a website's setting, or the default. s.mu is held.
func (s *store) siteFirewallOf(id string) SiteFirewall {
	f, had := s.fwSites[id]
	if !had {
		return defaultSiteFirewall()
	}
	f.RulesOff = slices.Clone(f.RulesOff)
	return f
}

// firewallSite finds a live website for a firewall read or change. s.mu is
// held.
func firewallSite(items []record, id string) (record, error) {
	for _, r := range items {
		if r.Account.ID == id {
			if !r.Web.enabled() {
				return record{}, ErrConflict
			}
			return r, nil
		}
	}
	return record{}, ErrNotFound
}

func (s *store) getSiteFirewall(ctx context.Context, id string) (SiteFirewall, error) {
	if ctx == nil || !idPattern.MatchString(id) {
		return SiteFirewall{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.healthy() != nil {
		return SiteFirewall{}, ErrUnavailable
	}
	if s.firewall == nil {
		return SiteFirewall{}, ErrFirewallOff
	}
	items, err := s.records()
	if err != nil {
		return SiteFirewall{}, err
	}
	if _, err := firewallSite(items, id); err != nil && !errors.Is(err, ErrConflict) {
		return SiteFirewall{}, err
	}
	return s.siteFirewallOf(id), nil
}

// setSiteFirewall changes one website's setting. While the server's
// firewall is off the setting is kept for when it is on; the config is
// rendered all the same, and does not change.
func (s *store) setSiteFirewall(ctx context.Context, id string, in SiteFirewallInput, actor string) (SiteFirewall, error) {
	if snapshotReentry(ctx, s) {
		return SiteFirewall{}, ErrConflict
	}
	var turnedOn []record
	// Deferred before the unlock, so it runs after it.
	defer func() { s.emptyFirewallCaches(ctx, turnedOn) }()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) || !validSiteFirewallInput(in, actor) {
		return SiteFirewall{}, ErrInvalid
	}
	if s.firewall == nil || s.web == nil {
		return SiteFirewall{}, ErrFirewallOff
	}
	items, err := s.mutationReady(ctx)
	if err != nil {
		return SiteFirewall{}, err
	}
	if _, err := firewallSite(items, id); err != nil {
		return SiteFirewall{}, err
	}
	now := s.siteFirewallOf(id)
	if in.ExpectedRevision != now.Revision || now.Revision == ^uint64(0) || s.installing[id] {
		return SiteFirewall{}, ErrConflict
	}
	rules := slices.Clone(in.RulesOff)
	slices.Sort(rules)
	next := SiteFirewall{Off: *in.Off, RulesOff: rules, WordPress: *in.WordPress, Revision: now.Revision}
	if next.Off == now.Off && next.WordPress == now.WordPress && slices.Equal(next.RulesOff, now.RulesOff) {
		return now, nil
	}
	next.Revision++
	if turnedOn, err = s.changeFirewall(ctx, items, id, firewallState{}, map[string]SiteFirewall{id: next}); err != nil {
		return SiteFirewall{}, err
	}
	fmt.Fprintf(os.Stderr, "sifruno broker: firewall: account=%s off=%t rules_off=%v wordpress=%t by %q (%s)\n", id, next.Off, next.RulesOff, next.WordPress, actor, in.Reason)
	return s.siteFirewallOf(id), nil
}

// markFirewallWordPress marks a website the broker just installed WordPress
// on, so the WordPress exclusion plugin is on for it. A failure is logged:
// the panel can still mark it on the website's page.
func (s *store) markFirewallWordPress(ctx context.Context, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.firewall == nil || s.web == nil {
		return
	}
	now := s.siteFirewallOf(id)
	if now.WordPress || now.Revision == ^uint64(0) {
		return
	}
	items, err := s.mutationReady(ctx)
	if err == nil {
		now.WordPress = true
		now.Revision++
		// The exclusions leave the website checked as it was: no cache to
		// empty.
		_, err = s.changeFirewall(ctx, items, id, firewallState{}, map[string]SiteFirewall{id: now})
	}
	if err != nil {
		logCleanup(id, "turn the firewall's WordPress exclusions on for the new WordPress", err)
	}
}

// firewallEventsFor answers the recent events: every website's, or with id
// one website's, those for a host name that was the website's when they
// were read. A read of what the log gained goes first, unless one was
// within firewallFresh; the feed's lock lets one read run at a time.
func (s *store) firewallEventsFor(ctx context.Context, id string) (FirewallEvents, error) {
	if ctx == nil || id != "" && !idPattern.MatchString(id) {
		return FirewallEvents{}, ErrInvalid
	}
	s.mu.Lock()
	if s.healthy() != nil {
		s.mu.Unlock()
		return FirewallEvents{}, ErrUnavailable
	}
	system := s.firewall
	var hosts map[string]string
	var err error
	if system != nil {
		var items []record
		if items, err = s.records(); err == nil && id != "" {
			if _, err = firewallSite(items, id); errors.Is(err, ErrConflict) {
				err = nil
			}
		}
		hosts = firewallHostSites(items)
	}
	s.mu.Unlock()
	if system == nil {
		return FirewallEvents{}, ErrFirewallOff
	}
	if err != nil {
		return FirewallEvents{}, err
	}
	// The read is outside the store's lock: the log is root's, and the
	// read is bounded.
	if err := s.fwFeed.refresh(system, hosts, false, time.Now()); err != nil {
		return FirewallEvents{}, err
	}
	return s.fwFeed.events(id), nil
}

// firewallHostSites names the website each host name is for, by account
// ID: each website's domains, with and without www.
func firewallHostSites(items []record) map[string]string {
	out := map[string]string{}
	for _, r := range items {
		for h := range siteHosts(r) {
			out[h] = r.Account.ID
		}
	}
	return out
}

// followFirewallLog reads what the audit log gained every interval, so each
// website keeps its recent events whether or not anyone looks, and copies
// the log aside once it reaches firewallLogCap. It runs while the server
// has the firewall (--waf).
func (s *store) followFirewallLog(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	quiet := false
	for {
		err := s.followFirewallOnce()
		if err != nil && !quiet {
			fmt.Fprintln(os.Stderr, "sifruno broker: firewall: the audit log could not be read; the next read tries again")
		}
		quiet = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *store) followFirewallOnce() error {
	s.mu.Lock()
	system := s.firewall
	var hosts map[string]string
	err := s.healthy()
	if err == nil && system != nil {
		var items []record
		if items, err = s.records(); err == nil {
			hosts = firewallHostSites(items)
		}
	}
	s.mu.Unlock()
	if system == nil || err != nil {
		return err
	}
	if err := s.fwFeed.refresh(system, hosts, true, time.Now()); err != nil {
		return err
	}
	return s.fwFeed.rotate(system)
}

// siteWAF is a website's setting for olsweb. s.mu is held.
func (s *store) siteWAF(id string) olsweb.SiteWAF {
	f, had := s.fwSites[id]
	if !had {
		return olsweb.SiteWAF{}
	}
	return olsweb.SiteWAF{Off: f.Off, RulesOff: slices.Clone(f.RulesOff), WordPress: f.WordPress}
}
