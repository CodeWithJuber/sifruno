// Package securityadvice is the checklist "How safe is this server" on the
// Security page: what each check says about what the panel read, and the
// checks an admin has set aside (store.go). It reads nothing itself; the
// panel's API hands it what it already reads (internal/api,
// security_advice.go). A source that could not be read makes its check
// Unknown, never Good.
package securityadvice

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"sifruno/internal/version"
)

// State is what a check found.
type State string

const (
	Good    State = "good"
	Bad     State = "bad"
	Unknown State = "unknown"
)

// The checks, in the order they are listed: what lets somebody in first.
const (
	Admins              = "admins"
	Firewall            = "firewall"
	SignInBlocking      = "signin_blocking"
	MalwareFound        = "malware_found"
	PHPVersions         = "php_versions"
	WebServer           = "web_server"
	Updates             = "updates"
	WebFirewall         = "web_firewall"
	WebsiteCertificates = "website_certificates"
	PanelCertificate    = "panel_certificate"
	Backups             = "backups"
	MalwareScanner      = "malware_scanner"
	APITokens           = "api_tokens"
	Alerts              = "alerts"
)

// IDs are every check.
var IDs = []string{Admins, Firewall, SignInBlocking, MalwareFound, PHPVersions, WebServer, Updates, WebFirewall, WebsiteCertificates, PanelCertificate, Backups, MalwareScanner, APITokens, Alerts}

// Unread is the code of a check whose source could not be read.
const Unread = "unread"

// maxWebsites is how many websites a check names; Count says how many there
// are.
const maxWebsites = 5

// Website is a website a check is about.
type Website struct {
	AccountID string
	Domain    string
}

// Check is one check's answer. Code says which of its findings it is, in a
// word the panel has sentences for (web/src/lib/security-advice.ts); Count
// of Total is how many things it is about. Technical is for a check that
// could not be read.
type Check struct {
	ID        string
	State     State
	Code      string
	Count     int
	Total     int
	Websites  []Website
	Version   string
	Technical string
}

// CouldNotRead is the check when its source did not answer.
func CouldNotRead(id, technical string) Check {
	return Check{ID: id, State: Unknown, Code: Unread, Technical: technical}
}

func good(id, code string) Check    { return Check{ID: id, State: Good, Code: code} }
func bad(id, code string) Check     { return Check{ID: id, State: Bad, Code: code} }
func unknown(id, code string) Check { return Check{ID: id, State: Unknown, Code: code} }

// about adds how many of total a check is about, and names the first.
func (c Check) about(sites []Website, total int) Check {
	c.Count, c.Total = len(sites), total
	c.Websites = slices.Clone(sites[:min(len(sites), maxWebsites)])
	return c
}

func (c Check) counting(count, total int) Check {
	c.Count, c.Total = count, total
	return c
}

// ---- Signing in ---------------------------------------------------------------

// SignIns counts the admin logins and API tokens (operator.SignInFacts).
type SignIns struct {
	Admins, SecondStep, LinksOpen int
	Tokens, TokensIdle            int
}

// CheckAdmins: every admin signs in with a second step, and no setup link
// still waits for whoever opens it.
func CheckAdmins(s SignIns) Check {
	switch {
	case s.SecondStep < s.Admins:
		return bad(Admins, "no_second_step").counting(s.Admins-s.SecondStep, s.Admins)
	case s.LinksOpen > 0:
		return bad(Admins, "link_open").counting(s.LinksOpen, s.Admins+s.LinksOpen)
	case s.Admins == 0:
		return bad(Admins, "no_admin")
	}
	return good(Admins, "second_step").counting(s.Admins, s.Admins)
}

// CheckAPITokens: no token that works has been unused for a long time. A
// token without an end cannot be made, so there is nothing to look for.
func CheckAPITokens(s SignIns) Check {
	switch {
	case s.Tokens == 0:
		return good(APITokens, "none")
	case s.TokensIdle > 0:
		return bad(APITokens, "idle").counting(s.TokensIdle, s.Tokens)
	}
	return good(APITokens, "in_use").counting(s.Tokens, s.Tokens)
}

// ---- The server ---------------------------------------------------------------

func CheckFirewall(installed, running bool) Check {
	switch {
	case !installed:
		return bad(Firewall, "not_installed")
	case !running:
		return bad(Firewall, "off")
	}
	return good(Firewall, "on")
}

// CheckSignInBlocking: turned on is not enough, fail2ban has to run with
// Sifruno's jails.
func CheckSignInBlocking(installed, on, running bool, jails int) Check {
	switch {
	case !installed:
		return bad(SignInBlocking, "not_installed")
	case !on:
		return bad(SignInBlocking, "off")
	case !running || jails == 0:
		return bad(SignInBlocking, "stopped")
	}
	return good(SignInBlocking, "on")
}

func CheckWebFirewall(offered, ready, enabled, blocks bool) Check {
	switch {
	case !offered:
		return bad(WebFirewall, "not_set_up")
	case !ready:
		return bad(WebFirewall, "files_missing")
	case !enabled:
		return bad(WebFirewall, "off")
	case !blocks:
		return bad(WebFirewall, "detects_only")
	}
	return good(WebFirewall, "blocks")
}

// webServerFixed is the oldest OpenLiteSpeed without a hole its release log
// calls critical (openlitespeed.org/release-log/version-1-9-x, 1.9.5 of
// 2026-11-26); CVE-2026-163990 was closed before it, in 1.9.3. The installer
// leaves a web server that is already there as it is, so an old one stays
// until an admin updates it.
const webServerFixed = "1.9.5"

// CheckWebServer takes the version as OpenLiteSpeed's own VERSION file has it.
func CheckWebServer(installed string) Check {
	order, ok := version.Compare("v"+installed, "v"+webServerFixed)
	if !ok {
		return CouldNotRead(WebServer, "OpenLiteSpeed's VERSION file does not say a version as 1.2.3")
	}
	c := good(WebServer, "fixed")
	if order < 0 {
		c = bad(WebServer, "old")
	}
	c.Version = installed
	return c
}

// releaseKept is how long "this is the newest release" stays believable
// without asking again. A newer release stays one however old the answer is.
const releaseKept = 7 * 24 * time.Hour

// CheckUpdates compares the installed release with the last one the panel
// heard of. release is false for a build that is no release, which no
// release is newer than.
func CheckUpdates(release, known, newer bool, tag string, heard, now time.Time) Check {
	switch {
	case !release:
		return unknown(Updates, "not_a_release")
	case !known:
		return unknown(Updates, "not_asked")
	case newer:
		c := bad(Updates, "newer")
		c.Version = tag
		return c
	case now.Sub(heard) > releaseKept:
		return unknown(Updates, "asked_long_ago")
	}
	return good(Updates, "newest")
}

// CheckPanelCertificate takes what the panel serves at its first name:
// "lets_encrypt", "operator" (the admin's own file) or "self_signed", and ""
// when it answers on this server only.
func CheckPanelCertificate(serves string, ends, now time.Time) Check {
	switch {
	case serves == "":
		return good(PanelCertificate, "this_server_only")
	case serves == "self_signed":
		return bad(PanelCertificate, "self_signed")
	case serves != "lets_encrypt" && serves != "operator":
		return CouldNotRead(PanelCertificate, "the panel serves a certificate this check does not know")
	case !now.Before(ends):
		return bad(PanelCertificate, "ended")
	case serves == "operator":
		return good(PanelCertificate, "own")
	}
	return good(PanelCertificate, "trusted")
}

// AlertWay is one way alerts leave the server. Unsure: the last one was handed
// over and nobody said that it arrived. Unread: its setting could not be read.
type AlertWay struct{ On, Failed, Unsure, Unread bool }

// CheckAlerts: one way that works is enough. Otherwise a way that could not
// be read, or whose last alert may have arrived, might be the one that works.
func CheckAlerts(email, webhook AlertWay) Check {
	works := func(w AlertWay) bool { return w.On && !w.Failed && !w.Unsure && !w.Unread }
	switch {
	case works(email):
		return good(Alerts, "email")
	case works(webhook):
		return good(Alerts, "webhook")
	case email.Unread || webhook.Unread:
		return CouldNotRead(Alerts, "the saved alert settings could not be read")
	case email.On && email.Unsure || webhook.On && webhook.Unsure:
		return unknown(Alerts, "not_confirmed")
	case email.On || webhook.On:
		return bad(Alerts, "not_delivered")
	}
	return bad(Alerts, "off")
}

// ---- The websites ---------------------------------------------------------------

// signaturesFresh is how long the scanner's list of known malware may go
// without a change. Freshclam's timer looks for a new one every day and ClamAV
// brings one out nearly every day, so a week without is no gap between two:
// the downloads have stopped, and a scan misses what is new.
const signaturesFresh = 7 * 24 * time.Hour

// CheckScanner: ClamAV is there with its signatures, which changed last at
// changed, and every website is scanned each week.
func CheckScanner(installed, signatures, weekly bool, changed, now time.Time) Check {
	switch {
	case !installed:
		return bad(MalwareScanner, "not_installed")
	case !signatures:
		return bad(MalwareScanner, "no_signatures")
	case now.Sub(changed) > signaturesFresh:
		return bad(MalwareScanner, "old_signatures")
	case !weekly:
		return bad(MalwareScanner, "not_weekly")
	}
	return good(MalwareScanner, "weekly")
}

// scanRecent is how long a scan that found nothing vouches for a website: two
// rounds of the weekly scan (malwareweekly.Week). So one round that failed for
// a website, or waited long in the queue, does not take its answer away.
const scanRecent = 14 * 24 * time.Hour

// ScannedWebsite is a website's last scan. Open is how many files are known
// that are still where they were and that nobody marked as checked. Scanned
// says that the last scan ended and read every file, and At when; Unread that
// the website's answer did not come.
type ScannedWebsite struct {
	Website
	Scanned, Unread bool
	At              time.Time
	Open            int
}

// CheckMalwareFound: a file that was found counts however long ago that was,
// and when other websites could not be read. Nothing found is good only when
// every website was scanned not long ago.
func CheckMalwareFound(sites []ScannedWebsite, now time.Time) Check {
	var found, unread, unscanned []Website
	for _, s := range sites {
		switch {
		case s.Open > 0:
			found = append(found, s.Website)
		case s.Unread:
			unread = append(unread, s.Website)
		case !s.Scanned || now.Sub(s.At) > scanRecent:
			unscanned = append(unscanned, s.Website)
		}
	}
	switch {
	case len(sites) == 0:
		return good(MalwareFound, "no_websites")
	case len(found) > 0:
		return bad(MalwareFound, "found").about(found, len(sites))
	case len(unread) > 0:
		c := unknown(MalwareFound, "some_unread").about(unread, len(sites))
		c.Technical = "the last scan of " + strconv.Itoa(len(unread)) + " of " + strconv.Itoa(len(sites)) + " websites was not answered in time"
		return c
	case len(unscanned) > 0:
		return unknown(MalwareFound, "not_scanned").about(unscanned, len(sites))
	}
	return good(MalwareFound, "nothing_found").counting(len(sites), len(sites))
}

// The three checks below take the websites they can speak for, and apart from them
// those that wait for a check of their own (recovery_required): a change to
// one did not finish, so what is on record about it may not be what is there.
// What is wrong elsewhere still shows; without that, the check is not known,
// since it would say "every website".

// CertifiedWebsite is an active website and when its certificate ends; zero:
// it has none that browsers trust.
type CertifiedWebsite struct {
	Website
	Ends time.Time
}

func CheckWebsiteCertificates(sites []CertifiedWebsite, now time.Time, waiting ...Website) Check {
	total := len(sites) + len(waiting)
	var missing, ended []Website
	for _, s := range sites {
		switch {
		case s.Ends.IsZero():
			missing = append(missing, s.Website)
		case !now.Before(s.Ends):
			ended = append(ended, s.Website)
		}
	}
	switch {
	case total == 0:
		return good(WebsiteCertificates, "no_websites")
	case len(ended) > 0 && len(missing) > 0:
		return bad(WebsiteCertificates, "ended_or_missing").about(append(ended, missing...), total)
	case len(ended) > 0:
		return bad(WebsiteCertificates, "ended").about(ended, total)
	case len(missing) > 0:
		return bad(WebsiteCertificates, "missing").about(missing, total)
	case len(waiting) > 0:
		return unknown(WebsiteCertificates, "needs_check").about(waiting, total)
	}
	return good(WebsiteCertificates, "in_place").counting(len(sites), len(sites))
}

// phpEnds is the last day PHP's makers fix security problems in a version,
// from https://www.php.net/supported-versions.php and eol.php (read
// 2027-01-01). A new version the panel offers (websitePHP in internal/api)
// needs its line here; until then its websites read as not known. The panel's
// pages have the same table in web/src/lib/websites-api.ts.
var phpEnds = map[string]string{
	"7.4": "2022-11-28",
	"8.0": "2023-11-26",
	"8.1": "2025-12-31",
	"8.2": "2026-12-31",
	"8.3": "2027-12-31",
	"8.4": "2028-12-31",
	"8.5": "2029-12-31",
	"8.6": "2030-12-31",
}

// PHPListed reports whether the table has the version.
func PHPListed(v string) bool { return phpEnds[v] != "" }

// PHPEnded reports whether the version's last day is over at now.
func PHPEnded(v string, now time.Time) bool {
	last, err := time.Parse(time.DateOnly, phpEnds[v])
	return err == nil && !now.UTC().Before(last.AddDate(0, 0, 1))
}

// PHPWebsite is a website and its PHP version, such as 8.3.
type PHPWebsite struct {
	Website
	Version string
}

func CheckPHPVersions(sites []PHPWebsite, now time.Time, waiting ...Website) Check {
	total := len(sites) + len(waiting)
	var ended, unlisted []Website
	var versions []string
	for _, s := range sites {
		switch {
		case PHPEnded(s.Version, now):
			ended, versions = append(ended, s.Website), append(versions, s.Version)
		case !PHPListed(s.Version):
			unlisted = append(unlisted, s.Website)
		}
	}
	switch {
	case total == 0:
		return good(PHPVersions, "no_websites")
	case len(ended) > 0:
		c := bad(PHPVersions, "ended").about(ended, total)
		slices.SortFunc(versions, comparePHP)
		c.Version = strings.Join(slices.Compact(versions), ", ")
		return c
	case len(unlisted) > 0:
		return unknown(PHPVersions, "not_known").about(unlisted, total)
	case len(waiting) > 0:
		return unknown(PHPVersions, "needs_check").about(waiting, total)
	}
	return good(PHPVersions, "supported").counting(len(sites), len(sites))
}

// comparePHP orders 8.3 before 8.10.
func comparePHP(a, b string) int {
	part := func(v string) (int, int) {
		major, minor, _ := strings.Cut(v, ".")
		x, _ := strconv.Atoi(major)
		y, _ := strconv.Atoi(minor)
		return x, y
	}
	am, an := part(a)
	bm, bn := part(b)
	return cmp.Or(cmp.Compare(am, bm), cmp.Compare(an, bn))
}

// backupRecent is how old the last backup of a website may be. The nightly
// backup runs once a day, and a long night may take until the next one.
const backupRecent = 48 * time.Hour

// BackedUpWebsite is a website the nightly backup takes, and its last one.
// Waits: it is new, and its first night is still to come.
type BackedUpWebsite struct {
	Website
	Failed, Waits bool
	At            time.Time // when the last one ended; zero: never
}

// CheckBackups: storage away from this server is set up, which starts the
// nightly backups, and every website's last one worked and is recent.
// notLocked: the storage should only take new backups, and the last check
// found that this server can delete there. Ordinary storage is not held
// against the server: the panel does not say there that it is locked.
func CheckBackups(storage, notLocked bool, sites []BackedUpWebsite, now time.Time, waiting ...Website) Check {
	total := len(sites) + len(waiting)
	if !storage {
		return bad(Backups, "no_storage")
	}
	var failed, old, waits []Website
	for _, s := range sites {
		switch {
		case s.Failed:
			failed = append(failed, s.Website)
		case s.At.IsZero() && s.Waits:
			waits = append(waits, s.Website)
		case s.At.IsZero() || now.Sub(s.At) > backupRecent:
			old = append(old, s.Website)
		}
	}
	switch {
	case notLocked && len(failed) == 0 && len(old) == 0:
		return bad(Backups, "not_locked")
	case total == 0:
		return good(Backups, "no_websites")
	case len(failed) > 0:
		return bad(Backups, "failed").about(failed, total)
	case len(old) > 0:
		return bad(Backups, "old").about(old, total)
	case len(waiting) > 0:
		return unknown(Backups, "needs_check").about(waiting, total)
	case len(waits) == len(sites):
		return unknown(Backups, "first_night_to_come")
	case len(waits) > 0:
		return good(Backups, "recent_some_new").counting(len(sites)-len(waits), len(sites))
	}
	return good(Backups, "recent").counting(len(sites), len(sites))
}

// ---- The score ------------------------------------------------------------------

// Score is how many of the counted checks are good. A check that is unknown
// counts neither way, and so does one that is set aside.
type Score struct{ Good, Counted, Unknown int }

func Count(checks []Check, aside map[string]Aside) Score {
	var s Score
	for _, c := range checks {
		if _, out := aside[c.ID]; out {
			continue
		}
		switch c.State {
		case Good:
			s.Good++
			s.Counted++
		case Bad:
			s.Counted++
		default:
			s.Unknown++
		}
	}
	return s
}
