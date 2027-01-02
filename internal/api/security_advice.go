package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/alerts"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
	"sifruno/internal/securityadvice"
	"sifruno/internal/sitebackups"
	"sifruno/internal/version"
)

// "How safe is this server", the first card of the Security page: what each
// check of internal/securityadvice says about what the panel already reads.
// It asks the Panel helper only what other pages ask it, and nobody outside
// the server: the newest release is the last answer the Updates page or Home
// got. An admin's own session only, as all of /api/v1/security (security.go).

const (
	securityAdvicePath          = securityPath + "/advice"
	securityAdviceDismissPath   = securityAdvicePath + "/dismiss"
	securityAdviceBringBackPath = securityAdvicePath + "/bring-back"
)

// adviceScans is how many websites' last scans are read at once.
const adviceScans = 4

// adviceWait bounds every source: one that has not answered by then could
// not be read, and the page shows the others. A variable for the tests.
var adviceWait = 8 * time.Second

// SecurityAdvice is the checklist and its score.
type SecurityAdvice struct {
	CheckedAt    time.Time             `json:"checked_at" doc:"When the checks were read, in UTC."`
	Good         int                   `json:"good" doc:"How many of the counted checks are good."`
	Counted      int                   `json:"counted" doc:"How many checks count: those that are good or bad and not set aside."`
	Unknown      int                   `json:"unknown" doc:"How many checks that are not set aside could not be told either way. They count neither way."`
	Checks       []SecurityAdviceCheck `json:"checks" doc:"Every check, set aside or not: the bad ones first, then those that could not be told, then the good ones."`
	Revision     uint64                `json:"revision" doc:"The revision of what is set aside, which a change names as expected_revision."`
	AsideProblem string                `json:"aside_problem,omitempty" doc:"Why the checks set aside could not be read. Then none is left out of the score, and none can be changed."`
	AsideDetail  string                `json:"aside_detail,omitempty" doc:"The file and the error, for Technical details."`
}

// SecurityAdviceCheck is one check. The panel has the sentences for each
// check and code (web/src/lib/security-advice.ts).
type SecurityAdviceCheck struct {
	ID        string                  `json:"id" enum:"admins,firewall,signin_blocking,malware_found,php_versions,web_server,updates,web_firewall,website_certificates,panel_certificate,backups,malware_scanner,api_tokens,alerts"`
	State     string                  `json:"state" enum:"good,bad,unknown" doc:"unknown: it could not be read, or nothing says yet whether it is good."`
	Code      string                  `json:"code" doc:"What was found, as one word of this check's own; unread when its source did not answer."`
	Count     int                     `json:"count" doc:"How many of total the finding is about; 0 when it counts nothing."`
	Total     int                     `json:"total"`
	Websites  []SecurityAdviceWebsite `json:"websites" doc:"The first websites it is about, at most 5; count says how many there are."`
	Version   string                  `json:"version,omitempty" doc:"The newer release, the PHP versions that are past their end, or the web server's version."`
	Technical string                  `json:"technical,omitempty" doc:"Why it could not be read, for Technical details."`
	Aside     *SecurityAdviceAside    `json:"aside" doc:"Set when an admin set the check aside; null otherwise."`
}

// SecurityAdviceWebsite is a website a check is about.
type SecurityAdviceWebsite struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
}

// SecurityAdviceAside is who set a check aside, when and why.
type SecurityAdviceAside struct {
	Reason string    `json:"reason" doc:"Text, never markup."`
	At     time.Time `json:"at"`
	By     string    `json:"by" doc:"The admin; empty when it was done with the server's access key, which names nobody."`
}

type securityAdviceOutput struct{ Body SecurityAdvice }

// SecurityAdviceDismissBody sets one check aside.
type SecurityAdviceDismissBody struct {
	Check            string  `json:"check" doc:"The check's id."`
	Reason           string  `json:"reason" doc:"Why, on one line of at most 300 letters."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a change over a newer one is refused (409)."`
}
type securityAdviceDismissInput struct{ Body SecurityAdviceDismissBody }

// SecurityAdviceBringBackBody brings one check back.
type SecurityAdviceBringBackBody struct {
	Check            string  `json:"check" doc:"The check's id."`
	ExpectedRevision *uint64 `json:"expected_revision" doc:"The revision GET answered; a change over a newer one is refused (409)."`
}
type securityAdviceBringBackInput struct{ Body SecurityAdviceBringBackBody }

const (
	adviceAdmin      = "Only an admin of this server can see and change its security checks, so nothing was done. Sign in as an admin, then try again."
	adviceNoStore    = "This panel cannot keep which checks are set aside, so nothing changed. Restart Sifruno so it opens its state folder (security-advice) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."
	adviceIncomplete = "The change did not say which check it is about and which list it changes, so nothing changed. Reload the page, then try again."
	adviceStale      = "Another admin changed which checks are set aside after this page loaded them, so nothing changed. Reload the page, then make your change again."
	adviceUnreadable = "Which checks are set aside could not be read: the file that keeps them is damaged. Every check counts until then, and nothing was changed. Move the file named under Technical details out of the way, then set the checks aside again."
	adviceUnwritable = "The change could not be saved: the panel could not write the file that keeps it. Nothing changed. Check that the server has free disk space, then try again."
	adviceNoCheck    = "That check is not one the panel has, or it is not set aside any more, so nothing changed. Reload the page to see the checks as they are now."
)

func registerSecurityAdvice(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-security-advice", Method: http.MethodGet, Path: securityAdvicePath,
		Summary:     "How safe this server is: the checks and the score",
		Description: "An admin's own session only (a customer's or a reseller's: 403; an API token: 403). Computed from what the panel already reads, with nothing asked outside the server. A source that fails or does not answer in time makes its check unknown, which counts neither way."},
		func(ctx context.Context, _ *struct{}) (*securityAdviceOutput, error) {
			if !adviceAllowed(ctx) {
				return nil, huma.Error403Forbidden(adviceAdmin)
			}
			return &securityAdviceOutput{Body: securityAdvice(ctx, o)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "dismiss-security-check", Method: http.MethodPost, Path: securityAdviceDismissPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Set a security check aside",
		Description: "An admin's own session, with Origin and the CSRF header. The check leaves the score and is listed apart with the reason, until an admin brings it back. 409 when the list changed since it was read."},
		func(ctx context.Context, in *securityAdviceDismissInput) (*securityAdviceOutput, error) {
			return adviceChange(ctx, o, in.Body.Check, in.Body.ExpectedRevision, func(store *securityadvice.Store, by string, expected uint64) error {
				_, err := store.SetAside(in.Body.Check, in.Body.Reason, by, expected, time.Now())
				return err
			})
		})

	huma.Register(a, huma.Operation{OperationID: "bring-back-security-check", Method: http.MethodPost, Path: securityAdviceBringBackPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Bring a security check back",
		Description: "An admin's own session, with Origin and the CSRF header. The check counts again. 404 when it is not set aside, 409 when the list changed since it was read."},
		func(ctx context.Context, in *securityAdviceBringBackInput) (*securityAdviceOutput, error) {
			return adviceChange(ctx, o, in.Body.Check, in.Body.ExpectedRevision, func(store *securityadvice.Store, _ string, expected uint64) error {
				_, err := store.BringBack(in.Body.Check, expected)
				return err
			})
		})
}

// adviceAllowed is the second lock: the gate and the customer table already
// refused anyone but an admin's own session.
func adviceAllowed(ctx context.Context) bool {
	p, admitted := requestPrincipal(ctx)
	return admitted && !p.Restricted()
}

func adviceChange(ctx context.Context, o Options, check string, expected *uint64, save func(*securityadvice.Store, string, uint64) error) (*securityAdviceOutput, error) {
	p, admitted := requestPrincipal(ctx)
	if !admitted || p.Restricted() {
		return nil, huma.Error403Forbidden(adviceAdmin)
	}
	if o.SecurityAdvice == nil {
		return nil, huma.Error503ServiceUnavailable(adviceNoStore)
	}
	if expected == nil || check == "" {
		return nil, huma.Error422UnprocessableEntity(adviceIncomplete)
	}
	if !slices.Contains(securityadvice.IDs, check) {
		return nil, huma.Error404NotFound(adviceNoCheck)
	}
	noteActivityID(ctx, "check", check)
	if err := save(o.SecurityAdvice, p.Admin, *expected); err != nil {
		return nil, adviceProblem(o.SecurityAdvice, err)
	}
	return &securityAdviceOutput{Body: securityAdvice(ctx, o)}, nil
}

func adviceProblem(store *securityadvice.Store, err error) error {
	var reason *securityadvice.ReasonError
	switch {
	case errors.As(err, &reason):
		return huma.Error422UnprocessableEntity(reason.Why+" Nothing changed.", &huma.ErrorDetail{Location: "body.reason", Message: "securityadvice: reason"})
	case errors.Is(err, securityadvice.ErrStale):
		return huma.Error409Conflict(adviceStale)
	case errors.Is(err, securityadvice.ErrCheck):
		return huma.Error404NotFound(adviceNoCheck)
	case errors.Is(err, securityadvice.ErrUnreadable):
		return huma.Error503ServiceUnavailable(adviceUnreadable, errors.New(store.Path()+": "+err.Error()))
	}
	return huma.Error503ServiceUnavailable(adviceUnwritable, err)
}

// securityAdvice reads every check and puts what is set aside beside them.
func securityAdvice(ctx context.Context, o Options) SecurityAdvice {
	now := time.Now()
	checks := adviceChecks(ctx, o, now)
	out := SecurityAdvice{CheckedAt: now.UTC().Truncate(time.Second), Checks: make([]SecurityAdviceCheck, 0, len(checks))}
	var aside map[string]securityadvice.Aside
	if o.SecurityAdvice == nil {
		out.AsideProblem = adviceNoStore
	} else if record, err := o.SecurityAdvice.Read(); err != nil {
		out.AsideProblem, out.AsideDetail = adviceUnreadable, adviceTechnical(o.SecurityAdvice.Path()+": "+err.Error())
	} else {
		aside, out.Revision = record.Checks, record.Revision
	}
	score := securityadvice.Count(checks, aside)
	out.Good, out.Counted, out.Unknown = score.Good, score.Counted, score.Unknown
	rank := map[securityadvice.State]int{securityadvice.Bad: 0, securityadvice.Unknown: 1, securityadvice.Good: 2}
	slices.SortStableFunc(checks, func(a, b securityadvice.Check) int { return cmp.Compare(rank[a.State], rank[b.State]) })
	for _, c := range checks {
		item := SecurityAdviceCheck{ID: c.ID, State: string(c.State), Code: c.Code, Count: c.Count, Total: c.Total, Websites: make([]SecurityAdviceWebsite, len(c.Websites)), Version: c.Version, Technical: adviceTechnical(c.Technical)}
		for i, w := range c.Websites {
			item.Websites[i] = SecurityAdviceWebsite(w)
		}
		if a, ok := aside[c.ID]; ok {
			item.Aside = &SecurityAdviceAside{Reason: a.Reason, At: a.At, By: a.By}
		}
		out.Checks = append(out.Checks, item)
	}
	return out
}

// adviceTechnical keeps a text for Technical details within what the page
// takes (5,000 letters, web/src/lib/security-advice.ts): it refuses an answer
// with a longer one whole.
func adviceTechnical(s string) string { return strings.ToValidUTF8(s[:min(len(s), 2000)], "") }

// errNotHere: the panel runs without the part a check reads.
var errNotHere = errors.New("this panel runs without the part this check reads")

// adviceSources are the reads that several checks share, each made once.
type adviceSources struct {
	o        Options
	now      time.Time
	security func() (hostaccounts.SecurityState, error)
	sites    func() (adviceSites, error)
}

// adviceSites are all the websites, and those of them that a check can speak
// for (active or suspended) apart from those that wait for a check of their
// own.
type adviceSites struct {
	all, settled []hostaccounts.Account
	waiting      []securityadvice.Website
}

// adviceChecks runs every check at once, each bounded by adviceWait, in the
// order of securityadvice.IDs.
func adviceChecks(ctx context.Context, o Options, now time.Time) []securityadvice.Check {
	ctx, cancel := context.WithTimeout(ctx, adviceWait)
	defer cancel()
	s := adviceSources{o: o, now: now}
	s.security = sync.OnceValues(func() (hostaccounts.SecurityState, error) {
		service := securityService(ctx, o)
		if service == nil {
			return hostaccounts.SecurityState{}, errNotHere
		}
		st, err := service.SecurityState(ctx)
		if err != nil {
			err = technicalError(err)
		}
		return st, err
	})
	s.sites = sync.OnceValues(func() (adviceSites, error) { return adviceWebsites(ctx, o) })
	run := map[string]func(context.Context) (securityadvice.Check, error){
		securityadvice.Admins:              s.admins,
		securityadvice.Firewall:            s.firewall,
		securityadvice.SignInBlocking:      s.signInBlocking,
		securityadvice.MalwareFound:        s.malwareFound,
		securityadvice.PHPVersions:         s.phpVersions,
		securityadvice.WebServer:           s.webServer,
		securityadvice.Updates:             s.updates,
		securityadvice.WebFirewall:         s.webFirewall,
		securityadvice.WebsiteCertificates: s.websiteCertificates,
		securityadvice.PanelCertificate:    s.panelCertificate,
		securityadvice.Backups:             s.backups,
		securityadvice.MalwareScanner:      s.malwareScanner,
		securityadvice.APITokens:           s.apiTokens,
		securityadvice.Alerts:              s.alerts,
	}
	out := make([]securityadvice.Check, len(securityadvice.IDs))
	var wg sync.WaitGroup
	for i, id := range securityadvice.IDs {
		wg.Go(func() { out[i] = boundedCheck(ctx, id, run[id]) })
	}
	wg.Wait()
	return out
}

// boundedCheck answers when the check does or when ctx ends, whichever is
// first, so a source that ignores ctx holds nothing up. An error, a panic or
// no answer is a check that could not be read.
func boundedCheck(ctx context.Context, id string, run func(context.Context) (securityadvice.Check, error)) securityadvice.Check {
	answer := make(chan securityadvice.Check, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				answer <- securityadvice.CouldNotRead(id, fmt.Sprintf("the check stopped: %T", p))
			}
		}()
		check, err := run(ctx)
		if err != nil {
			check = securityadvice.CouldNotRead(id, err.Error())
		}
		answer <- check
	}()
	select {
	case check := <-answer:
		return check
	case <-ctx.Done():
		return securityadvice.CouldNotRead(id, "no answer within "+adviceWait.String())
	}
}

func adviceSite(a hostaccounts.Account) securityadvice.Website {
	return securityadvice.Website{AccountID: a.ID, Domain: a.Domain}
}

// adviceWebsites are the websites as the Websites page lists them: a hosting
// account a kept job made.
func adviceWebsites(ctx context.Context, o Options) (adviceSites, error) {
	if o.Accounts == nil || o.Wizard == nil || brokerNotConfigured(ctx, o.Accounts) {
		return adviceSites{}, errNotHere
	}
	accounts, err := o.Accounts.List(ctx)
	if err != nil {
		return adviceSites{}, technicalError(err)
	}
	made := map[string]bool{}
	for _, j := range o.Wizard.Succeeded() {
		if j.Result != nil {
			made[j.Result.AccountID] = true
		}
	}
	out := adviceSites{all: slices.DeleteFunc(accounts, func(a hostaccounts.Account) bool { return !made[a.ID] })}
	slices.SortStableFunc(out.all, func(a, b hostaccounts.Account) int { return cmp.Compare(a.Domain, b.Domain) })
	for _, a := range out.all {
		if a.State == "active" || a.State == "suspended" {
			out.settled = append(out.settled, a)
		} else {
			out.waiting = append(out.waiting, adviceSite(a))
		}
	}
	return out, nil
}

func (s adviceSources) signIns() (securityadvice.SignIns, error) {
	if s.o.Operator == nil {
		return securityadvice.SignIns{}, errNotHere
	}
	f := s.o.Operator.SignInFacts()
	return securityadvice.SignIns{Admins: f.Admins, SecondStep: f.SecondStep, LinksOpen: f.LinksOpen, Tokens: f.Tokens, TokensIdle: f.TokensIdle}, nil
}

func (s adviceSources) admins(context.Context) (securityadvice.Check, error) {
	facts, err := s.signIns()
	return securityadvice.CheckAdmins(facts), err
}

func (s adviceSources) apiTokens(context.Context) (securityadvice.Check, error) {
	facts, err := s.signIns()
	return securityadvice.CheckAPITokens(facts), err
}

func (s adviceSources) firewall(context.Context) (securityadvice.Check, error) {
	st, err := s.security()
	if err != nil {
		return securityadvice.Check{}, err
	}
	return securityadvice.CheckFirewall(st.Firewall.Installed, st.Firewall.Running), nil
}

func (s adviceSources) signInBlocking(context.Context) (securityadvice.Check, error) {
	st, err := s.security()
	if err != nil {
		return securityadvice.Check{}, err
	}
	b := st.Blocking
	return securityadvice.CheckSignInBlocking(b.Installed, b.On, b.Running, len(b.Jails)), nil
}

func (s adviceSources) webFirewall(ctx context.Context) (securityadvice.Check, error) {
	service := firewallService(ctx, s.o)
	if service == nil {
		return securityadvice.Check{}, errNotHere
	}
	f, err := service.Firewall(ctx)
	if err != nil {
		return securityadvice.Check{}, technicalError(err)
	}
	return securityadvice.CheckWebFirewall(f.Offered, f.Ready, f.Enabled, f.Mode == olsweb.WAFBlock), nil
}

// webServerVersion is where OpenLiteSpeed's package says its version. A
// variable for the tests.
var webServerVersion = "/usr/local/lsws/VERSION"

func (s adviceSources) webServer(context.Context) (securityadvice.Check, error) {
	installed, err := os.ReadFile(webServerVersion)
	if err != nil {
		return securityadvice.Check{}, err
	}
	return securityadvice.CheckWebServer(strings.TrimSpace(string(installed))), nil
}

func (s adviceSources) updates(context.Context) (securityadvice.Check, error) {
	if s.o.Releases == nil {
		return securityadvice.Check{}, errNotHere
	}
	installed := version.Current()
	kept, known := s.o.Releases.Kept()
	// A tag that is no release cannot be compared with the installed one.
	known = known && kept.Installable
	return securityadvice.CheckUpdates(installed.Release, known, newer(kept.Tag, installed), kept.Tag, kept.CheckedAt, s.now), nil
}

func (s adviceSources) panelCertificate(context.Context) (securityadvice.Check, error) {
	if s.o.PanelAddress == nil {
		return securityadvice.Check{}, errNotHere
	}
	report := panelAddressReport(*s.o.PanelAddress, s.now)
	if report.HTTPS == nil {
		return securityadvice.CheckPanelCertificate("", time.Time{}, s.now), nil
	}
	ends := report.HTTPS.Certificate.NotAfter
	if report.HTTPS.Serves == "lets_encrypt" && report.HTTPS.LetsEncrypt != nil {
		ends = report.HTTPS.LetsEncrypt.NotAfter
	}
	return securityadvice.CheckPanelCertificate(report.HTTPS.Serves, ends, s.now), nil
}

// websiteCertificates leaves suspended websites out: nobody renews theirs on
// purpose, and they show visitors only that they are suspended.
func (s adviceSources) websiteCertificates(context.Context) (securityadvice.Check, error) {
	websites, err := s.sites()
	if err != nil {
		return securityadvice.Check{}, err
	}
	var sites []securityadvice.CertifiedWebsite
	for _, a := range websites.settled {
		if a.State != "active" {
			continue
		}
		site := securityadvice.CertifiedWebsite{Website: adviceSite(a)}
		if a.Certificate.NotAfter > 0 {
			site.Ends = time.Unix(a.Certificate.NotAfter, 0)
		}
		sites = append(sites, site)
	}
	return securityadvice.CheckWebsiteCertificates(sites, s.now, websites.waiting...), nil
}

func (s adviceSources) phpVersions(context.Context) (securityadvice.Check, error) {
	websites, err := s.sites()
	if err != nil {
		return securityadvice.Check{}, err
	}
	var sites []securityadvice.PHPWebsite
	for _, a := range websites.settled {
		sites = append(sites, securityadvice.PHPWebsite{Website: adviceSite(a), Version: a.Web.PHPVersion})
	}
	return securityadvice.CheckPHPVersions(sites, s.now, websites.waiting...), nil
}

func (s adviceSources) backups(ctx context.Context) (securityadvice.Check, error) {
	if s.o.Backups == nil {
		return securityadvice.Check{}, errNotHere
	}
	status, err := s.o.Backups.Status(ctx)
	if err != nil {
		return securityadvice.Check{}, technicalError(err)
	}
	if !status.Configured {
		return securityadvice.CheckBackups(false, false, nil, s.now), nil
	}
	websites, err := s.sites()
	if err != nil {
		return securityadvice.Check{}, err
	}
	var sites []securityadvice.BackedUpWebsite
	for _, a := range websites.settled {
		if !sitebackups.TakesNightly(a) {
			continue
		}
		// Whether it waits is read first, as lastBackups does: a backup that
		// ends in between then shows as its last one.
		site := securityadvice.BackedUpWebsite{Website: adviceSite(a), Waits: s.o.Backups.WaitsFirstNightly(a, s.now)}
		if last := s.o.Backups.Site(a.ID).LastBackup; last != nil {
			site.Failed, site.At = last.Status != "succeeded", last.FinishedAt
		}
		sites = append(sites, site)
	}
	// Once found not locked, it stays so until a check finds it locked.
	notLocked := status.Lock != nil && status.Lock.CanDelete()
	return securityadvice.CheckBackups(true, notLocked, sites, s.now, websites.waiting...), nil
}

// malwareScanner: a weekly setting that cannot be read leaves the check
// unknown, unless the scanner is not there at all.
func (s adviceSources) malwareScanner(ctx context.Context) (securityadvice.Check, error) {
	service := malwareService(ctx, s.o)
	if service == nil {
		return securityadvice.Check{}, errNotHere
	}
	scanner, err := service.MalwareScanner(ctx)
	if err != nil {
		return securityadvice.Check{}, technicalError(err)
	}
	if !scanner.Installed || !scanner.Signatures {
		return securityadvice.CheckScanner(scanner.Installed, scanner.Signatures, false, scanner.SignaturesAt, s.now), nil
	}
	if s.o.MalwareWeekly == nil {
		return securityadvice.Check{}, errNotHere
	}
	weekly, err := s.o.MalwareWeekly.Status()
	if err != nil {
		return securityadvice.Check{}, err
	}
	return securityadvice.CheckScanner(true, true, weekly.Enabled, scanner.SignaturesAt, s.now), nil
}

// malwareFound reads each website's last scan, a few at a time. Those that
// do not answer before a moment ahead of ctx's end stay unread, so one file
// found elsewhere still shows.
func (s adviceSources) malwareFound(ctx context.Context) (securityadvice.Check, error) {
	service := malwareService(ctx, s.o)
	if service == nil {
		return securityadvice.Check{}, errNotHere
	}
	websites, err := s.sites()
	if err != nil {
		return securityadvice.Check{}, err
	}
	accounts := websites.all // what is known of one that waits still counts
	read := make([]chan securityadvice.ScannedWebsite, len(accounts))
	turns := make(chan struct{}, adviceScans)
	for i, a := range accounts {
		read[i] = make(chan securityadvice.ScannedWebsite, 1)
		go func() {
			select {
			case turns <- struct{}{}:
				defer func() { <-turns }()
			case <-ctx.Done():
				return
			}
			got, err := service.WebsiteMalware(ctx, a.ID)
			read[i] <- scannedWebsite(a, got, err)
		}()
	}
	wait := adviceWait
	if end, ok := ctx.Deadline(); ok {
		wait = time.Until(end) * 9 / 10
	}
	early := time.NewTimer(wait)
	defer early.Stop()
	over := false
	sites := make([]securityadvice.ScannedWebsite, len(accounts))
	for i, a := range accounts {
		sites[i] = securityadvice.ScannedWebsite{Website: adviceSite(a), Unread: true}
		if !over {
			select {
			case sites[i] = <-read[i]:
				continue
			case <-early.C:
				over = true
			}
		}
		select {
		case sites[i] = <-read[i]:
		default:
		}
	}
	return securityadvice.CheckMalwareFound(sites, s.now), nil
}

// scannedWebsite is a website's answer. A scan that is not over, failed, or
// did not read every file says nothing about the files it did not read, so
// the website counts as not scanned, unless a file is known: the findings of
// the last scan that ended stay on record (hostaccounts.MalwareScan).
func scannedWebsite(a hostaccounts.Account, got hostaccounts.WebsiteMalware, err error) securityadvice.ScannedWebsite {
	out := securityadvice.ScannedWebsite{Website: adviceSite(a)}
	if err != nil {
		out.Unread = true
		return out
	}
	if got.Scan == nil {
		return out
	}
	out.Scanned = got.Scan.State == "done" && !got.Scan.Incomplete && got.Scan.Skipped == 0
	out.At = got.Scan.FinishedAt
	for _, f := range got.Scan.Findings {
		if f.State == "found" {
			out.Open++
		}
	}
	return out
}

func (s adviceSources) alerts(context.Context) (securityadvice.Check, error) {
	if s.o.Alerts == nil {
		return securityadvice.Check{}, errNotHere
	}
	return securityadvice.CheckAlerts(s.alertEmail(), alertWebhook(s.o.Alerts.Store())), nil
}

// alertEmail: on, with a reader and an account to send from. It works when a
// reader got the last one or was never sent one; otherwise it is unsure when a
// reader may have got it, and fails when none did.
func (s adviceSources) alertEmail() securityadvice.AlertWay {
	store := s.o.Alerts.Email()
	if store == nil || s.o.Outmail == nil {
		return securityadvice.AlertWay{}
	}
	record, err := store.Read()
	if err != nil {
		return securityadvice.AlertWay{Unread: true}
	}
	if !record.Enabled || len(record.Readers) == 0 {
		return securityadvice.AlertWay{}
	}
	_, set, err := s.o.Outmail.Account()
	if err != nil {
		return securityadvice.AlertWay{Unread: true}
	}
	works := slices.ContainsFunc(record.Readers, func(r alerts.EmailReader) bool { return r.Last == nil || r.Last.Delivered })
	unsure := slices.ContainsFunc(record.Readers, func(r alerts.EmailReader) bool { return r.Last != nil && r.Last.Unknown })
	return securityadvice.AlertWay{On: set, Failed: !works && !unsure, Unsure: !works && unsure}
}

func alertWebhook(store *alerts.Store) securityadvice.AlertWay {
	if store == nil {
		return securityadvice.AlertWay{}
	}
	record, err := store.Read()
	if err != nil {
		return securityadvice.AlertWay{Unread: true}
	}
	return securityadvice.AlertWay{On: record.Enabled && record.Webhook != "", Failed: record.LastDelivery != nil && !record.LastDelivery.Delivered}
}
