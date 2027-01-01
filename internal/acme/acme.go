// Package acme gets and renews the websites' certificates in the panel, which
// runs without root. lego talks to the certificate authority and answers
// HTTP-01 challenges with files in one shared directory; the finished
// certificate and key go to the account broker through an Installer, the
// only way a certificate reaches the web server. Nothing here runs as root.
//
// One certificate covers a site's domain and those of its aliases that
// reach this server when it is asked for: the panel first asks each alias's
// challenge path itself (Reaches), so an alias whose DNS does not point here
// yet waits on http instead of failing the certificate for every domain.
package acme

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// LetsEncrypt is Let's Encrypt's production directory, the default.
	LetsEncrypt = "https://acme-v02.api.letsencrypt.org/directory"
	// ChallengeDir holds the HTTP-01 answers. It is outside every tenant
	// home, owned by the panel's user, and every vhost the broker renders
	// maps /.well-known/acme-challenge/ to it. Provisioning creates it.
	ChallengeDir = "/var/lib/sifruno-acme"
)

const (
	issueLimit = 3 * time.Minute // lego's part of one attempt: order, challenge, download
	firstCheck = 2 * time.Minute // the renewal loop's first look after start
	checkEvery = 12 * time.Hour  // and every 12 hours after that
	retryEvery = 6 * time.Hour   // at most one attempt per site in this time
	// A site's domain change asks for a certificate at once (Refresh), but
	// not within an hour of the site's last attempt. Let's Encrypt allows 5
	// authorization failures per name per account an hour, 50 certificates
	// per registered domain in 7 days (refilled one every 202 minutes) and
	// 300 new orders per account in 3 hours
	// (https://letsencrypt.org/docs/rate-limits/, updated 2026-08-05): an
	// alias added and removed over and over, or one that never validates,
	// costs at most one order an hour per site.
	refreshEvery = time.Hour
	// After the broker refused to install an issued certificate, wait a
	// week, for the renewal loop and a domain change alike: whatever made
	// the broker refuse it is not likely to change by itself, and each try
	// costs an order and two rows of the account's journal.
	installRetryEvery = 7 * 24 * time.Hour
	// Except where the refusal was for that moment (ErrNotNow): then a
	// domain change waits its usual hour and the renewal loop a day. A day,
	// not 6 hours, since each try costs an order and Let's Encrypt issues 5
	// certificates for the same names in 7 days.
	notNowRetryEvery = 24 * time.Hour
	// Aliases that stopped an order for all of a site's domains are left
	// out of its certificate for a day (aliasHold), and then asked for again.
	// Before, every look asked for them again: each renewal check (every 12
	// hours, once the site's 6 hours since its last attempt are over), and
	// each change of the site's domains (at most once an hour), so a CAA
	// record for another authority or a name the authority refuses cost a
	// failed order at every look. Now it costs one a day, well inside the 5
	// authorization failures per name per account an hour above, and
	// someone who fixes the alias's DNS outside the panel sees it named at
	// the first check a day after the failure: within a day and a half with
	// checks every 12 hours. The week a refused install waits
	// (installRetryEvery) is for the broker's answer, which does not change
	// by itself; an alias's DNS is changed by a person, who expects it to
	// work within a day, not a week. A change of the site's aliases asks for
	// all of them again at once.
	aliasRetryEvery = 24 * time.Hour
	// The renewal loop also asks a first certificate for a live site the
	// panel never tried: one made before certificates were set up, one
	// moved from another server, or one whose record was lost. It asks for
	// at most firstOrders such sites in one check, and only once the site's
	// own domain answers this server's challenge path, so it never orders
	// for a name that does not point here. Turning certificates on, on a
	// server with hundreds of moved sites, would otherwise order for all of
	// them at once. While more wait, the next check comes within
	// firstLookEvery: 3 sites an hour, at most 6 orders (one per site, two
	// when an alias fails validation and the domain is asked alone), is a
	// small part of Let's Encrypt's 300 new orders per account in 3 hours
	// and leaves room for renewals, new websites and domain changes, while
	// a server with 100 such sites has them all in under two days. A site
	// whose domain does not point here yet, a moved site before its DNS
	// changes, is looked at again within the hour too, so its certificate
	// follows soon after the DNS does.
	firstOrders    = 3
	firstLookEvery = time.Hour
	renewBefore    = 30 * 24 * time.Hour // renew once less than this is left
	minWait        = time.Minute         // the loop never spins faster than this
	logLimit       = 300                 // bytes of error text in one log line
	stateDirMode   = 0o700
)

// Installer installs a finished certificate (the chain, leaf first) and its
// key for one hosting account at its expected revision, and answers the
// account's new revision and the leaf's expiry. Root wires it to the account
// broker's certificate operation. Install must not keep keyPEM after it
// returns: the Manager clears those bytes then.
type Installer interface {
	Install(ctx context.Context, accountID string, revision uint64, certPEM, keyPEM []byte) (newRevision uint64, notAfter time.Time, err error)
}

// Issuer gets one certificate naming these domains, the first the site's
// own. The lego client is the real one; tests use a fake.
type Issuer interface {
	Issue(ctx context.Context, domains []string) (Certificate, error)
}

// Reacher is what an Issuer may also do: say whether a domain reaches this
// server's HTTP-01 challenge path now. Without it every alias is asked for.
type Reacher interface {
	Reaches(ctx context.Context, domain string) bool
}

// Certificate is what an Issuer answers: the chain PEM, leaf first, and the
// private key PEM.
type Certificate struct {
	ChainPEM []byte
	KeyPEM   []byte
}

// Site is a hosting account as the renewal loop sees it. NotAfter is the
// expiry of the certificate the broker reports for it, zero when the broker
// does not say; the loop then uses its own record.
type Site struct {
	AccountID string
	Domain    string
	// Aliases are the site's other domains. A certificate names those of
	// them that reach this server when it is asked for; the others wait for
	// their DNS and are served over http.
	Aliases []string
	// Covered are the domains the installed certificate names, as the broker
	// reports them; empty when it reports none.
	Covered  []string
	Revision uint64
	Active   bool
	// Live says the web server serves the site and the broker would install
	// a certificate on it now: its account is active, its PHP is on and its
	// site folder is as the broker recorded it. The renewal loop asks a
	// certificate, the first or a renewal, only for a live site.
	Live     bool
	NotAfter time.Time
	// Own says the installed certificate is one the site's owner installed
	// themselves (internal/owncert): the panel neither renews nor replaces
	// it, even once it has expired, and asks for no certificate when the
	// site's domains change. The site's page and the server's alerts say
	// when it ends.
	Own bool
	// Replace says the owner asked to go back to a free certificate for
	// their own certificate installed now: it is due at once, whatever its
	// expiry, until a certificate from the authority replaces it.
	Replace bool
}

// Sites lists the hosting accounts.
type Sites interface {
	Sites(context.Context) ([]Site, error)
}

var (
	// ErrValidation: the certificate authority could not reach the domain on
	// this server, usually because the domain does not point here yet.
	ErrValidation = errors.New("acme: the certificate authority could not validate the domain")
	// ErrRateLimited: the certificate authority's rate limit was reached.
	ErrRateLimited = errors.New("acme: the certificate authority's rate limit was reached")
	// ErrAuthority: the certificate authority did not answer or refused.
	ErrAuthority = errors.New("acme: the certificate authority did not issue a certificate")
	// ErrInstall: a certificate was issued, but the broker did not install it.
	ErrInstall = errors.New("acme: the certificate could not be installed")
	// ErrNotNow is what an Installer's error also wraps when it could not
	// take the certificate at that moment only, such as while the website
	// was being changed: the panel does not wait a week to ask again.
	ErrNotNow = errors.New("acme: the certificate could not be installed at that moment")
	// ErrTooSoon: Refresh asked for nothing because the site's last attempt
	// was too recent; the renewal loop asks later.
	ErrTooSoon = errors.New("acme: a certificate was asked for this site too recently")
)

// Manager gets, installs and renews certificates, one at a time, and keeps a
// record of every site it has tried, so the renewal loop can come back to it.
type Manager struct {
	issuer    Issuer
	installer Installer
	sites     Sites
	records   *records
	busy      chan struct{} // one attempt at a time
	log       io.Writer
	now       func() time.Time
	reaches   func(context.Context, string) bool
	// notHere are the live sites without a certificate whose domain did
	// not reach this server at the last check, by account, with that
	// domain: each is logged once, not every hour. notServed are the sites
	// due for a certificate that the loop left alone because they are not
	// live, logged once too. Only check uses them, and Run calls check from
	// one goroutine.
	notHere   map[string]string
	notServed map[string]bool
	// wake tells Run that a refused Refresh wants a sooner check; after is
	// the loop's timer, a field for the tests.
	wake  chan struct{}
	after func(time.Duration) <-chan time.Time
}

// NewManager returns a manager over any issuer, keeping its records in
// stateDir (made 0700).
func NewManager(issuer Issuer, installer Installer, sites Sites, stateDir string) (*Manager, error) {
	if issuer == nil || installer == nil || sites == nil {
		return nil, errors.New("acme: an issuer, an installer and a site list are all needed")
	}
	dir, err := privateDir(stateDir)
	if err != nil {
		return nil, err
	}
	m := &Manager{issuer: issuer, installer: installer, sites: sites, busy: make(chan struct{}, 1), log: os.Stderr, now: time.Now, wake: make(chan struct{}, 1), after: time.After}
	m.reaches = func(context.Context, string) bool { return true }
	if r, ok := issuer.(Reacher); ok {
		m.reaches = r.Reaches
	}
	if m.records, err = openRecords(dir, m.log); err != nil {
		return nil, err
	}
	return m, nil
}

// Alongside returns a manager for other certificates, such as the panel's
// own, over m's issuer: the same certificate authority account, and one
// attempt at a time across both managers. Its records are kept in stateDir
// (made 0700), which must not be m's. Its sites are not hosting accounts:
// the account broker does not install their certificates, so nothing
// refuses one for the state of a website, and each counts as live.
func (m *Manager) Alongside(installer Installer, sites Sites, stateDir string) (*Manager, error) {
	dir, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	if dir == filepath.Dir(m.records.path) {
		return nil, errors.New("acme: a manager alongside another needs its own state directory")
	}
	n, err := NewManager(m.issuer, installer, liveSites{sites}, dir)
	if err != nil {
		return nil, err
	}
	n.busy = m.busy
	return n, nil
}

// liveSites lists the sites of a manager alongside, each as live.
type liveSites struct{ list Sites }

func (l liveSites) Sites(ctx context.Context) ([]Site, error) {
	sites, err := l.list.Sites(ctx)
	for i := range sites {
		sites[i].Live = true
	}
	return sites, err
}

// Reaches says whether domain reaches this server's HTTP-01 challenge path
// now, as an alias is probed; true when the issuer cannot tell.
func (m *Manager) Reaches(ctx context.Context, domain string) bool {
	return m.reaches(ctx, domain)
}

// Secure gets a certificate for domain and installs it on the account at
// revision. It answers the account's new revision and the certificate's
// expiry. Every attempt is recorded, so a site that fails now is tried again
// by the renewal loop, and logged as one line without secrets. The error
// wraps ErrValidation, ErrRateLimited, ErrAuthority or ErrInstall; running
// out of time while issuing counts as ErrAuthority. Only a context that ends
// while another attempt holds the manager answers the bare context error.
func (m *Manager) Secure(ctx context.Context, accountID, domain string, revision uint64) (uint64, time.Time, error) {
	if accountID == "" || domain == "" {
		return 0, time.Time{}, errors.New("acme: an account and a domain are needed")
	}
	select {
	case m.busy <- struct{}{}:
	case <-ctx.Done():
		return 0, time.Time{}, ctx.Err()
	}
	defer func() { <-m.busy }()
	return m.secure(ctx, accountID, []string{domain}, revision)
}

// secure gets and installs one certificate for names, the site's own domain
// first, while the caller holds m.busy.
func (m *Manager) secure(ctx context.Context, accountID string, names []string, revision uint64) (uint64, time.Time, error) {
	label := strings.Join(names, ", ")
	m.records.attempt(accountID, names[0], m.now())
	issueCtx, cancel := context.WithTimeout(ctx, issueLimit)
	cert, err := m.issuer.Issue(issueCtx, names)
	cancel()
	if err != nil {
		err = classify(err)
		m.records.failed(accountID, err)
		m.logf("acme: %s (account %s): no certificate: %s", label, accountID, oneLine(err))
		return 0, time.Time{}, err
	}
	newRevision, notAfter, err := m.installer.Install(ctx, accountID, revision, cert.ChainPEM, cert.KeyPEM)
	// The panel keeps no copy of the key; the broker holds the installed one.
	clear(cert.KeyPEM)
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrInstall, err)
		m.records.failed(accountID, err)
		m.logf("acme: %s (account %s): certificate issued but not installed: %s", label, accountID, oneLine(err))
		return 0, time.Time{}, err
	}
	m.records.installed(accountID, notAfter)
	m.logf("acme: %s (account %s): certificate installed, valid until %s", label, accountID, notAfter.UTC().Format(time.DateOnly))
	return newRevision, notAfter, nil
}

// Refresh brings a live site's certificate up to date after its domains
// changed: it asks for one naming the site's domain and those of its aliases
// that reach this server now, unless the installed one names all of those
// (names only removed stay on it until the next renewal) and has more than
// 30 days left. The aliases that do not reach this server are recorded
// (Waiting). A person changed the site, so it does not wait for the renewal
// loop's 6 hours, but it asks for nothing within an hour of the site's last
// attempt, or a week after a refused install (ErrNotNow aside), and answers
// ErrTooSoon: the renewal loop asks then. Otherwise it answers the attempt's
// error, nil when nothing was needed.
//
// The loop remembers a refused site in memory only (record.Again): after a
// restart of the panel it comes back after the loop's own 6 hours.
//
// A site that uses its owner's own certificate (Site.Own) gets nothing; one
// whose owner asked to go back to a free certificate (Site.Replace) gets
// one at once, as if it had none.
func (m *Manager) Refresh(ctx context.Context, s Site) error {
	if s.AccountID == "" || s.Domain == "" {
		return errors.New("acme: an account and a domain are needed")
	}
	if !s.Active || s.Own {
		return nil
	}
	notAfter := s.NotAfter
	if notAfter.IsZero() {
		r, _ := m.records.get(s.AccountID)
		notAfter = r.NotAfter
	}
	if s.Replace {
		notAfter = time.Time{}
	}
	return m.renew(ctx, s, due(notAfter, time.Time{}, m.now()), byRefresh, time.Time{})
}

// Copied records that the certificate installed on the account is the one
// copied from its old server when the site moved here, valid until
// notAfter. The renewal loop replaces it before it runs out, as any other,
// but asks for the new one only once domain reaches this server.
func (m *Manager) Copied(accountID, domain string, notAfter time.Time) {
	if accountID == "" || domain == "" || notAfter.IsZero() {
		return
	}
	m.records.copied(accountID, domain, notAfter)
	m.logf("acme: %s (account %s): certificate copied from the old server, valid until %s; the panel replaces it before then, once the domain points here", domain, accountID, notAfter.UTC().Format(time.DateOnly))
}

// CopiedUntil answers the expiry of the certificate copied from the
// account's old server while the panel knows it as the one installed.
func (m *Manager) CopiedUntil(accountID string) (time.Time, bool) {
	r, ok := m.records.get(accountID)
	if !ok || !r.Copied {
		return time.Time{}, false
	}
	return r.NotAfter, true
}

// Waiting names the site's aliases its last certificate request left out
// because they did not reach this server: their DNS does not point here
// yet.
func (m *Manager) Waiting(accountID string) []string {
	r, _ := m.records.get(accountID)
	return slices.Clone(r.Waiting)
}

// renew asks for a certificate naming the site's domain and its aliases
// that reach this server, when the installed one is expiring (or missing)
// or does not name one of those. A certificate that names more, an alias
// since removed, stays: an extra name is harmless, the next renewal of an
// expiring certificate drops it, and asking again on every removal would
// let a site that adds and removes an alias spend an order each time.
//
// Aliases that stopped an order for all of the site's domains are left out
// for a day (aliasHold, leaveOut): those the failure names, or every alias
// asked for when it names none. The site's domain is never left out, and an
// alias left out that the installed certificate names keeps it until that
// certificate is due. An expiring certificate whose order the certificate
// authority did not issue is asked once more for the site's own domain
// alone (fallsBack), so an alias it cannot reach or will not name does not
// let the site's certificate run out. A rate limit, a refused install and
// an authority that did not answer say nothing of an alias, so they leave
// none out.
//
// For a refresh (Refresh) the site's last attempt must be refreshWait old;
// for a first certificate the site must still have no record, and for a
// renewal its last attempt must still be seen, the one the loop decided on.
func (m *Manager) renew(ctx context.Context, s Site, expiring bool, by renewal, seen time.Time) error {
	// The probes run before the manager is taken, all at once: a domain
	// that answers slowly holds up neither another site's certificate nor
	// its own for longer than one probe's limit.
	names, waiting := m.probe(ctx, s)
	select {
	case m.busy <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-m.busy }()
	// While the probes ran or another attempt held the manager, the
	// wizard's https step or a domain change may have asked for the site
	// the loop found due: it is not asked for twice.
	switch r, known := m.records.get(s.AccountID); {
	case by == byFirst && known, by == byLoop && !r.LastAttempt.Equal(seen):
		return nil
	}
	hold, stands := m.leaveOut(s)
	ask, out := names, []string(nil)
	if stands {
		ask, out = without(names, hold.Aliases)
	}
	// The aliases left out are served over http, as those that wait for
	// their DNS are.
	m.records.waiting(s.AccountID, s.Domain, inSiteOrder(s, waiting, out))
	if !expiring && namesAll(covered(s), ask) {
		if hold.held() && !stands {
			// The certificate installed names every alias again.
			m.records.release(s.AccountID)
		}
		return nil
	}
	// An alias left out that the installed certificate still names keeps
	// https until that certificate is due: one without it waits until then.
	if !expiring && slices.ContainsFunc(out, func(n string) bool { return slices.Contains(covered(s), n) }) {
		return nil
	}
	// Read while the manager is held, so two refreshes of one site at once
	// make one order.
	if by == byRefresh {
		r, _ := m.records.get(s.AccountID)
		if at := r.LastAttempt.Add(refreshWait(r)); m.now().Before(at) {
			m.logf("acme: %s (account %s): no certificate asked for: the last attempt was at %s; the renewal check asks again from %s", strings.Join(ask, ", "), s.AccountID, r.LastAttempt.UTC().Format(time.RFC3339), at.UTC().Format(time.RFC3339))
			m.records.again(s.AccountID, true)
			select {
			case m.wake <- struct{}{}:
			default: // one is pending, and the loop reads every site
			}
			return ErrTooSoon
		}
	}
	switch {
	case len(out) > 0:
		m.logf("acme: %s (account %s): asks without %s until %s, since an order with %s failed at %s (reason: %s); the panel asks for all of the site's domains again at its first look after that, or sooner if the site's aliases change", s.Domain, s.AccountID, strings.Join(out, ", "), stamp(hold.Until), them(out), stamp(hold.At), hold.Reason)
	case hold.held() && !stands && slices.ContainsFunc(ask, func(n string) bool { return slices.Contains(hold.Aliases, n) }):
		m.logf("acme: %s (account %s): asks for all of the site's domains again, %s included; the panel left %s out from %s to %s, since an order with %s failed (reason: %s)", s.Domain, s.AccountID, strings.Join(hold.Aliases, ", "), them(hold.Aliases), stamp(hold.At), stamp(hold.Until), them(hold.Aliases), hold.Reason)
	}
	_, _, err := m.secure(ctx, s.AccountID, ask, s.Revision)
	stopped := len(ask) > 1 && fallsBack(err) && ctx.Err() == nil
	switch {
	case stopped:
		var before []string
		if stands {
			before = hold.Aliases
		}
		hold = m.holdAfter(s, ask, before, err)
		m.records.hold(s.AccountID, hold)
	case err == nil && hold.held() && !stands:
		// All of the site's domains are named again.
		m.records.release(s.AccountID)
	}
	if !stopped {
		return err
	}
	what := "all of the site's domains"
	if len(out) > 0 {
		what = "the site's domains it asked for"
	}
	if !expiring {
		m.records.waiting(s.AccountID, s.Domain, inSiteOrder(s, waiting, hold.Aliases))
		m.logf("acme: %s (account %s): %s for %s (the reason is on the line before); the installed certificate stays, and %s", s.Domain, s.AccountID, stoppedBy(err, ask[1:]), what, holdSentence(hold))
		return err
	}
	m.records.waiting(s.AccountID, s.Domain, inSiteOrder(s, waiting, hold.Aliases, ask[1:]))
	m.logf("acme: %s (account %s): %s for %s (the reason is on the line before), and %s, so the panel asks for %s alone; the aliases left out (%s) are served over http until a later check gets a certificate that names them, and %s", s.Domain, s.AccountID, stoppedBy(err, ask[1:]), what, m.expiry(s), s.Domain, strings.Join(ask[1:], ", "), holdSentence(hold))
	_, _, err = m.secure(ctx, s.AccountID, ask[:1], s.Revision)
	return err
}

// leaveOut answers the site's hold on aliases (aliasHold) and whether it
// stands: it was made for the site's domain and aliases as they are now,
// and its day is not over. A hold made for other aliases ends here, so a
// change of the site's aliases asks for all of them again at once. One
// whose day is over stays recorded until an order names all of its
// aliases, or another is made in its place.
func (m *Manager) leaveOut(s Site) (aliasHold, bool) {
	r, _ := m.records.get(s.AccountID)
	h := r.Hold
	switch {
	case !h.held():
		return aliasHold{}, false
	case h.Domain != s.Domain:
		m.records.release(s.AccountID)
		return aliasHold{}, false
	case !slices.Equal(h.SiteAliases, sortedAliases(s)):
		m.records.release(s.AccountID)
		m.logf("acme: %s (account %s): the site's aliases changed, so the panel no longer leaves out %s, left out since %s (reason: %s)", s.Domain, s.AccountID, strings.Join(h.Aliases, ", "), stamp(h.At), h.Reason)
		return aliasHold{}, false
	}
	return h, m.now().Before(h.Until)
}

// holdAfter is the site's hold once an order for ask (the site's domain
// first) failed with err for a reason that falls back: the aliases err
// names, or every alias asked for when it names none, with those before
// left out already, for aliasRetryEvery from now.
func (m *Manager) holdAfter(s Site, ask, before []string, err error) aliasHold {
	left := namedIn(err, ask[1:])
	if len(left) == 0 {
		left = ask[1:]
	}
	now := m.now().UTC()
	return aliasHold{
		AccountID:   s.AccountID,
		Domain:      s.Domain,
		Aliases:     inSiteOrder(s, before, left),
		SiteAliases: sortedAliases(s),
		Reason:      string(ReasonOf(err)),
		At:          now,
		Until:       now.Add(aliasRetryEvery),
	}
}

// holdSentence says, for a log line, which aliases h leaves out and until
// when.
func holdSentence(h aliasHold) string {
	return fmt.Sprintf("the panel leaves %s out of the site's certificate until %s and asks for all of its domains again at its first look after that, or sooner if the site's aliases change", strings.Join(h.Aliases, ", "), stamp(h.Until))
}

// them is the pronoun for names in a log line.
func them(names []string) string {
	if len(names) == 1 {
		return "it"
	}
	return "them"
}

// stamp is a time in a log line.
func stamp(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// fallsBack reports whether a certificate the authority did not issue for
// a site's domain and its aliases is asked again for the domain alone: on
// any failure but three, where asking again cannot help. A rate limit
// (ErrRateLimited) would only be hit again. A refused install (ErrInstall)
// is the broker's answer for the site, not for a name. And an authority
// the panel could not reach, or that did not answer in time, would not
// answer the next request either: lego's network errors and the attempt's
// time running out, which classify counts as ErrAuthority with no problem
// from the authority, and ReasonOf as ReasonNoAnswer.
func fallsBack(err error) bool {
	return err != nil && !errors.Is(err, ErrRateLimited) && !errors.Is(err, ErrInstall) && ReasonOf(err) != ReasonNoAnswer
}

// namedIn answers the aliases err names, as the authority's problem and
// lego's error for each domain ("[shop.example.net: ...]") do.
func namedIn(err error, aliases []string) []string {
	words := strings.FieldsFunc(strings.ToLower(err.Error()), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-'
	})
	var named []string
	for _, alias := range aliases {
		for _, w := range words {
			if strings.TrimRight(w, ".") == alias {
				named = append(named, alias)
				break
			}
		}
	}
	return named
}

// stoppedBy says what stopped a certificate, for a log line: the aliases
// err names (namedIn), or the authority when it names none.
func stoppedBy(err error, aliases []string) string {
	named := namedIn(err, aliases)
	if len(named) == 0 {
		return "the certificate authority refused the certificate"
	}
	return strings.Join(named, ", ") + " stopped the certificate"
}

// expiry says when the site's certificate runs out, for a log line.
func (m *Manager) expiry(s Site) string {
	notAfter := s.NotAfter
	if notAfter.IsZero() {
		r, _ := m.records.get(s.AccountID)
		notAfter = r.NotAfter
	}
	switch {
	case notAfter.IsZero():
		return "the site has no certificate"
	case m.now().Before(notAfter):
		return "its certificate runs out on " + notAfter.UTC().Format(time.DateOnly)
	}
	return "its certificate ran out on " + notAfter.UTC().Format(time.DateOnly)
}

// renewal says who asks renew for a certificate.
type renewal int

const (
	byLoop    renewal = iota // the renewal loop, for a site the panel tried before
	byFirst                  // the renewal loop, for a live site the panel never tried
	byRefresh                // a change of the site's domains (Refresh)
)

// probe asks every alias of the site at once whether it reaches this
// server, and answers the names to ask a certificate for (the site's domain
// first, then the aliases that reach it, in the site's order) and the
// aliases that wait for their DNS.
func (m *Manager) probe(ctx context.Context, s Site) (names, waiting []string) {
	aliases := aliasesOf(s)
	reached := make([]bool, len(aliases))
	var wg sync.WaitGroup
	for i, alias := range aliases {
		wg.Go(func() { reached[i] = m.reaches(ctx, alias) })
	}
	wg.Wait()
	names, waiting = []string{s.Domain}, []string{}
	for i, alias := range aliases {
		if reached[i] {
			names = append(names, alias)
		} else {
			waiting = append(waiting, alias)
		}
	}
	return names, waiting
}

// aliasesOf are the site's aliases in its order, each once, without its
// own domain.
func aliasesOf(s Site) []string {
	aliases := []string{}
	for _, alias := range s.Aliases {
		if alias != s.Domain && !slices.Contains(aliases, alias) {
			aliases = append(aliases, alias)
		}
	}
	return aliases
}

// sortedAliases are the site's aliases (aliasesOf), sorted, as a hold
// records them.
func sortedAliases(s Site) []string {
	aliases := aliasesOf(s)
	slices.Sort(aliases)
	return aliases
}

// inSiteOrder answers the site's aliases that are in any of lists, in the
// site's order, each once.
func inSiteOrder(s Site, lists ...[]string) []string {
	out := []string{}
	for _, alias := range aliasesOf(s) {
		for _, list := range lists {
			if slices.Contains(list, alias) {
				out = append(out, alias)
				break
			}
		}
	}
	return out
}

// without answers names without the domains of leave, and those it left
// out, both in names' order.
func without(names, leave []string) (kept, left []string) {
	for _, name := range names {
		if slices.Contains(leave, name) {
			left = append(left, name)
		} else {
			kept = append(kept, name)
		}
	}
	return kept, left
}

// covered are the domains the site's installed certificate names: what the
// broker reports, or the site's own domain alone for a certificate the
// broker reports no names for, or none without a certificate.
func covered(s Site) []string {
	if len(s.Covered) > 0 {
		return s.Covered
	}
	if !s.NotAfter.IsZero() {
		return []string{s.Domain}
	}
	return nil
}

// namesAll reports whether have names every domain of want.
func namesAll(have, want []string) bool {
	for _, name := range want {
		if !slices.Contains(have, name) {
			return false
		}
	}
	return true
}

// mayChange reports whether the names a site's certificate should carry
// can differ from the site's own domain: it has aliases, or the installed
// certificate names other domains.
func mayChange(s Site) bool {
	c := covered(s)
	return len(s.Aliases) > 0 || (len(c) > 0 && !slices.Equal(c, []string{s.Domain}))
}

// Run renews certificates until ctx ends: once 2 minutes after start, then
// every 12 hours, sooner when a site that has no certificate is due to be
// tried again, within the hour while a live site waits for its first or
// for its domain to replace a copied certificate that is due, and when a
// refused Refresh may ask.
func (m *Manager) Run(ctx context.Context) {
	next, timer := m.now().Add(firstCheck), m.after(firstCheck)
	for {
		var wait time.Duration
		select {
		case <-ctx.Done():
			return
		case <-timer:
			wait = m.check(ctx)
		case <-m.wake:
			// Only ever sooner: the sleep may be the short one after
			// start, or one for a site waiting for its DNS.
			if wait = m.nextWait(); !m.now().Add(wait).Before(next) {
				continue
			}
		}
		next, timer = m.now().Add(wait), m.after(wait)
	}
}

// check renews what is due and answers how long to wait for the next check.
// A site is due when it has no certificate or less than 30 days left, and
// was not tried in the last 6 hours. A live site the panel has not tried and
// the broker reports no certificate for gets its first certificate once its
// domain reaches this server, for at most firstOrders sites per check. A
// site that is not live is left alone, for a first certificate and a
// renewal alike, since the broker would refuse it; the first check after it
// is live again asks. A certificate copied from a moved site's old server
// (Copied) is due as any other, and replaced once the site's domain reaches
// this server. A site whose Refresh was refused is looked at once the
// refresh's own wait is over, without the 6 hours. A site that uses its
// owner's own certificate (Site.Own) is left alone, and one whose owner
// asked to go back to a free certificate (Site.Replace) is due at once.
func (m *Manager) check(ctx context.Context) time.Duration {
	// Read before the sites: a site refused after that may have a domain
	// this list does not name yet.
	asked := map[string]bool{}
	for _, r := range m.records.all() {
		asked[r.AccountID] = r.Again
	}
	sites, err := m.sites.Sites(ctx)
	if err != nil {
		m.logf("acme: renewal check: the account list could not be read: %s", oneLine(err))
		return m.nextWait()
	}
	byID := map[string]Site{}
	for _, s := range sites {
		byID[s.AccountID] = s
	}
	for _, r := range m.records.all() {
		s, ok := byID[r.AccountID]
		switch {
		case !ok:
			m.records.forget(r.AccountID)
			m.logf("acme: %s (account %s): the account is gone, so its certificate is no longer renewed", r.Domain, r.AccountID)
		case s.Domain != r.Domain:
			m.records.forget(r.AccountID)
			m.logf("acme: %s (account %s): the account's domain is now %s, so the old certificate is no longer renewed", r.Domain, r.AccountID, s.Domain)
		}
	}
	now := m.now()
	// soon: a site waits for its domain to reach this server, or over
	// firstOrders, so the next check comes within the hour.
	first, soon := 0, false
	notHere, notServed := map[string]string{}, map[string]bool{}
	for _, s := range sites {
		if ctx.Err() != nil {
			break
		}
		r, known := m.records.get(s.AccountID)
		// again: the refused refresh's time has come. This look ends the
		// memory of it, whatever comes of it.
		again := asked[s.AccountID] && r.Again && !m.now().Before(r.LastAttempt.Add(refreshWait(r)))
		if again {
			m.records.again(s.AccountID, false)
		}
		// The owner's own certificate is theirs to renew: the site's page
		// and the alerts say when it ends.
		if !s.Active || s.Own {
			continue
		}
		if !known && s.NotAfter.IsZero() {
			switch {
			case !s.Live:
			case first == firstOrders:
				soon = true
				// Not probed this time: what was logged for it stands.
				if domain, ok := m.notHere[s.AccountID]; ok {
					notHere[s.AccountID] = domain
				}
			case !m.reaches(ctx, s.Domain):
				soon = true
				notHere[s.AccountID] = s.Domain
				if m.notHere[s.AccountID] != s.Domain {
					m.logf("acme: %s (account %s): no certificate yet: the domain does not reach this server on port 80, usually because its DNS points elsewhere; the panel looks again every hour and asks for one once it does", s.Domain, s.AccountID)
				}
			default:
				first++
				// secure logs the outcome; the error is already in the record.
				_ = m.renew(ctx, s, true, byFirst, time.Time{})
			}
			continue
		}
		notAfter := s.NotAfter
		if notAfter.IsZero() {
			notAfter = r.NotAfter
		}
		// Going back to a free certificate: due as if the site had none.
		if s.Replace {
			notAfter = time.Time{}
		}
		retryAt := r.LastAttempt.Add(retryWait(r))
		// A site with aliases is looked at too when its certificate is not
		// due: an alias whose DNS now points here is a name it should
		// carry. One removed waits for the renewal (renew).
		expiring := due(notAfter, retryAt, now)
		if again {
			expiring = due(notAfter, time.Time{}, now)
		}
		// A site the web server does not serve is not renewed: the broker
		// installs a certificate only on a live site, so an order now would
		// end in a refused install and hold the site back a week
		// (installRetryEvery). Nothing is recorded for it, so the first
		// check once it is live again renews it, and nextWait does not come
		// back sooner for it.
		if !s.Live {
			if expiring {
				notServed[s.AccountID] = true
				if !m.notServed[s.AccountID] {
					m.logNotServed(s, notAfter, now)
				}
			}
			continue
		}
		// The certificate copied from a moved site's old server is replaced
		// only once the site's domain reaches this server: an order before
		// that fails validation and counts against the authority's limits.
		// Until then the site is looked at again within the hour.
		if expiring && r.Copied && (s.NotAfter.IsZero() || s.NotAfter.Equal(r.NotAfter)) && !m.reaches(ctx, s.Domain) {
			soon = true
			notHere[s.AccountID] = s.Domain
			if m.notHere[s.AccountID] != s.Domain {
				m.logf("acme: %s (account %s): the certificate copied from the old server runs out on %s; the domain does not reach this server on port 80 yet, so the panel looks again every hour and asks for a new certificate once it does", s.Domain, s.AccountID, r.NotAfter.UTC().Format(time.DateOnly))
			}
			continue
		}
		if expiring || ((again || !now.Before(retryAt)) && mayChange(s)) {
			// secure logs the outcome; the error is already in the record.
			_ = m.renew(ctx, s, expiring, byLoop, r.LastAttempt)
		}
	}
	m.notHere, m.notServed = notHere, notServed
	wait := m.nextWait()
	if soon {
		wait = min(wait, firstLookEvery)
	}
	// A refused site whose time came while this check ran, after its turn.
	for _, r := range m.records.all() {
		if r.Again && !m.now().Before(r.LastAttempt.Add(refreshWait(r))) {
			wait = minWait
		}
	}
	return wait
}

// logNotServed says once that a site due for a certificate is left alone
// because the web server does not serve it, and what happens next.
func (m *Manager) logNotServed(s Site, notAfter, now time.Time) {
	what, next := "no certificate is asked for", "asks for one"
	switch {
	case notAfter.IsZero():
	case now.Before(notAfter):
		what, next = "the certificate runs out on "+notAfter.UTC().Format(time.DateOnly)+" and is not renewed", "renews it"
	default:
		what, next = "the certificate ran out on "+notAfter.UTC().Format(time.DateOnly)+" and is not renewed", "renews it"
	}
	m.logf("acme: %s (account %s): %s: the website is not served (its PHP is off or its site folder changed), and the account service installs a certificate only on a website it serves; the panel asks for none until the website is served again, and %s at the first check after that", s.Domain, s.AccountID, what, next)
}

// due: no certificate yet, or less than 30 days left, and the site may be
// tried again (now is past retryAt).
func due(notAfter, retryAt, now time.Time) bool {
	if now.Before(retryAt) {
		return false
	}
	return notAfter.IsZero() || notAfter.Sub(now) < renewBefore
}

// retryWait is how long a site waits after its last attempt: 6 hours, or a
// week after the broker refused to install what was issued, or a day when
// it refused it for that moment only.
func retryWait(r record) time.Duration {
	switch r.LastResult {
	case ErrInstall.Error():
		return installRetryEvery
	case ErrNotNow.Error():
		return notNowRetryEvery
	}
	return retryEvery
}

// refreshWait is how long a domain change waits after the site's last
// attempt before it asks for a certificate: an hour, or a week after the
// broker refused to install what was issued, unless for that moment only.
func refreshWait(r record) time.Duration {
	if r.LastResult == ErrInstall.Error() {
		return installRetryEvery
	}
	return refreshEvery
}

// nextWait is the time to the next check: 12 hours, or sooner when a
// recorded site becomes due or a refused refresh may ask, but never less
// than a minute. A site already due was left alone by the check just made
// (its account is suspended, its site is not live, or the list could not be
// read), so it waits for the regular check.
func (m *Manager) nextWait() time.Duration {
	now := m.now()
	wait := checkEvery
	for _, r := range m.records.all() {
		at := r.LastAttempt.Add(retryWait(r))
		if !r.NotAfter.IsZero() {
			if renew := r.NotAfter.Add(-renewBefore); renew.After(at) {
				at = renew
			}
		}
		if d := at.Sub(now); d > 0 && d < wait {
			wait = d
		}
		if d := r.LastAttempt.Add(refreshWait(r)).Sub(now); r.Again && d > 0 && d < wait {
			wait = d
		}
	}
	return max(wait, minWait)
}

func (m *Manager) logf(format string, args ...any) {
	fmt.Fprintf(m.log, format+"\n", args...)
}

// oneLine keeps error text to one short line, and drops it entirely if it
// looks like it carries a private key.
func oneLine(err error) string {
	text := strings.Join(strings.Fields(err.Error()), " ")
	if strings.Contains(text, "PRIVATE KEY") {
		return "[error text removed: it quoted key material]"
	}
	if len(text) > logLimit {
		text = text[:logLimit] + "..."
	}
	return text
}
