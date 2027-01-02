package sitebackups

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
)

// ErrNoWordPressUpdate means the account service has no WordPress update:
// a broker older than the panel.
var ErrNoWordPressUpdate = errors.New("the Panel helper cannot update WordPress")

// TooManyUpdatesError means the website's customers have made as many backups
// before WordPress updates as they may in a day; the next may start after Left.
type TooManyUpdatesError struct{ Left time.Duration }

func (e *TooManyUpdatesError) Error() string {
	return "the website's customers updated its WordPress too often in a day"
}

// updatesDay is the time UpdateWordPress's aDay counts in.
const updatesDay = 24 * time.Hour

// refusedWithin is the longest an update may take for ErrUnavailable to mean
// that the account service ran nothing. It answers so at once when PHP or
// WP-CLI is missing, but the client also says so when the service went away
// while an update ran.
const refusedWithin = time.Second

// WordPressParts names what a WordPress update changes: core, and plugins
// and themes by their folder names (hostaccounts.UpdateWordPressInput).
type WordPressParts struct {
	Core    bool
	Plugins []string
	Themes  []string
}

// HomeCheck asks for a website's home page and answers its HTTP status.
type HomeCheck func(ctx context.Context, domain string) (int, error)

// LoopbackSite asks the web server at connect (this machine's port 80) for
// http://<domain>/, as a visitor's browser would. A redirect of the domain, or
// its www name, to its own https page is followed once, to the web server at
// secure (this machine's port 443), since the redirect alone says nothing about
// the website. Any other redirect is an answer. It connects to those two
// addresses only, whatever a redirect says.
func LoopbackSite(connect, secure string) HomeCheck {
	return loopbackSite(connect, secure, "Sifruno website check", false)
}

// LoopbackChanged is LoopbackSite for a website that is asked before and after
// a change. This server may have no certificate for it, when something in front
// of it, such as a CDN, has: where no https connection comes about, the change
// is not the reason, and the redirect is the answer.
func LoopbackChanged(connect, secure string) HomeCheck {
	return loopbackSite(connect, secure, "Sifruno WordPress update check", true)
}

func loopbackSite(connect, secure, agent string, redirectCounts bool) HomeCheck {
	plain, encrypted := loopbackPage(connect, agent), loopbackPage(secure, agent)
	return func(ctx context.Context, domain string) (int, error) {
		redirect, to, err := plain(ctx, url.URL{Scheme: "http", Host: domain, Path: "/"})
		if err != nil || to == nil || to.Scheme != "https" || to.Port() != "" || strings.TrimPrefix(strings.ToLower(to.Hostname()), "www.") != strings.TrimPrefix(strings.ToLower(domain), "www.") {
			return redirect, err
		}
		connected := false
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected = true }})
		status, _, err := encrypted(ctx, url.URL{Scheme: "https", Host: to.Hostname(), Path: to.Path, RawPath: to.RawPath, RawQuery: to.RawQuery})
		if err != nil && !connected && ctx.Err() == nil && redirectCounts {
			return redirect, nil
		}
		return status, err
	}
}

// loopbackPage asks the web server at connect for a page and answers its
// status and where it redirects to, if it does.
func loopbackPage(connect, agent string) func(ctx context.Context, page url.URL) (int, *url.URL, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, connect)
			},
			// This machine's own web server is asked whether a page answers,
			// not who it is: a website may still have the temporary
			// certificate. Nothing is sent that is worth reading.
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, // #nosec G402 -- this machine's own web server
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context, page url.URL) (int, *url.URL, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, page.String(), nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", agent)
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		to, _ := resp.Location() // nil without a redirect
		return resp.StatusCode, to, nil
	}
}

// SetHomeCheck replaces how an update asks for a website's home page and
// the wait between tries after it: for tests, which have no web server.
func (m *Manager) SetHomeCheck(check HomeCheck, wait time.Duration) {
	m.home, m.homeWait = check, wait
}

// HomeUp is a home page that answers: a page or a redirect.
func HomeUp(status int, err error) bool { return err == nil && status >= 200 && status < 400 }

// homeAfter asks for the home page after an update, a few times: WordPress
// answers 503 for a moment while its .maintenance file is in place.
func (m *Manager) homeAfter(ctx context.Context, domain string) (status int, err error) {
	for try := 0; try < 3; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return status, err
			case <-time.After(m.homeWait):
			}
		}
		if status, err = m.home(ctx, domain); HomeUp(status, err) {
			return status, err
		}
	}
	return status, err
}

// homeWords is the home page's answer for a sentence; homeDetail adds the
// error, for Technical details.
func homeWords(status int, err error) string {
	if err != nil {
		return "no answer"
	}
	return fmt.Sprintf("HTTP %d", status)
}

func homeDetail(status int, err error) string {
	if err != nil {
		return "no answer: " + technical(err.Error())
	}
	return fmt.Sprintf("HTTP %d", status)
}

// UpdateWordPress starts a WordPress update of one site in the background:
// a backup first, then the update, then the home page asked again. The site
// is busy throughout, so no backup, restore, drill or nightly backup runs
// beside it. Nothing is updated unless the backup succeeded.
//
// aDay, for a customer's start, is how many of them may make their backup in
// 24 hours, each of which fills the storage for a week; more get a
// TooManyUpdatesError. Only an update whose backup was made counts, whatever
// came of it. 0, for an admin's, is no limit, and is not counted.
//
// The update does not stop with ctx.
func (m *Manager) UpdateWordPress(ctx context.Context, a hostaccounts.Account, parts WordPressParts, actor string, aDay int) (BackupJob, error) {
	if _, ok := m.broker.(hostaccounts.UpdateWordPressService); !ok {
		return BackupJob{}, ErrNoWordPressUpdate
	}
	started, err := m.begin(a.ID, "update", actor)
	if err != nil {
		return BackupJob{}, err
	}
	// The place is taken, so no update can end and be counted meanwhile.
	if left := m.updatesLeft(a.ID, aDay); left > 0 {
		m.end(a.ID, nil)
		return BackupJob{}, &TooManyUpdatesError{Left: left}
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		m.update(context.WithoutCancel(ctx), a, parts, actor, aDay > 0, started)
	}()
	return started, nil
}

// updatesLeft is how long a website's customers wait for the next of their
// aDay updates in 24 hours; 0 when it may start now.
func (m *Manager) updatesLeft(id string, aDay int) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st.Sites[id]
	if aDay <= 0 || s == nil {
		return 0
	}
	recent := lastDay(s.CustomerUpdates, m.now())
	if len(recent) < aDay {
		return 0
	}
	return updatesDay - m.now().Sub(recent[len(recent)-aDay])
}

// lastDay keeps the times of the 24 hours before now, oldest first. One after
// now, from a clock that was set back, is not kept: it would count for longer.
func lastDay(times []time.Time, now time.Time) []time.Time {
	var out []time.Time
	for _, at := range times {
		if ago := now.Sub(at); ago >= 0 && ago < updatesDay {
			out = append(out, at)
		}
	}
	return out
}

func (m *Manager) update(ctx context.Context, a hostaccounts.Account, parts WordPressParts, actor string, counted bool, started BackupJob) {
	result := BackupResult{Kind: "update", StartedAt: started.StartedAt, Actor: actor}
	before, beforeErr := m.home(ctx, a.Domain)
	backup := m.runBackup(ctx, a, actor, "Backup before a WordPress update", started)
	record := func() {
		result.FinishedAt = m.now().UTC()
		m.end(a.ID, func(st *state) {
			s := m.site(st, a.ID)
			s.LastBackup, s.LastUpdate = &backup, &result
			if counted && result.Snapshot != "" {
				s.CustomerUpdates = append(lastDay(s.CustomerUpdates, m.now()), backup.FinishedAt)
			}
		})
		m.tell(ctx, a, backup)
	}
	if backup.Status != "succeeded" {
		result.Status, result.Unchanged = "failed", true
		result.Message = beforeUpdateFailed + backup.Message
		result.Step, result.Detail = backup.Step, backup.Detail
		record()
		return
	}
	result.Snapshot = backup.Snapshot
	updater := m.broker.(hostaccounts.UpdateWordPressService)
	asked := m.now()
	got, err := updater.UpdateWordPress(ctx, a.ID, hostaccounts.UpdateWordPressInput{ExpectedRevision: a.Revision, Core: parts.Core, Plugins: parts.Plugins, Themes: parts.Themes}, actor)
	if err != nil {
		result.Status = "failed"
		result.Unchanged = updatedNothing(err, m.now().Sub(asked))
		result.Message, result.Step, result.Detail = explainUpdate(err, result.Unchanged)
		record()
		return
	}
	result.Version = got.Version
	updated := updatedWords(parts, got.Version)
	if !HomeUp(before, beforeErr) {
		// Nothing to compare with, so the home page is not asked again.
		result.Status = "succeeded"
		result.Message = updated + ". The home page did not answer before the update either (" + homeWords(before, beforeErr) + "), so it was not compared; open the website to check it."
		result.Step, result.Detail = "home page", "before the update: "+homeDetail(before, beforeErr)
		record()
		return
	}
	after, afterErr := m.homeAfter(ctx, a.Domain)
	if HomeUp(after, afterErr) {
		result.Status = "succeeded"
		result.Message = updated + ", and the home page answers as it did before."
	} else {
		result.Status = "failed"
		result.Message = updated + ", but the home page no longer answers (" + homeWords(after, afterErr) + "). Restore the backup taken just before the update to put the website back as it was."
		result.Step, result.Detail = "home page", "before the update: "+homeDetail(before, beforeErr)+"; after it: "+homeDetail(after, afterErr)
	}
	record()
}

// updatedWords says what an update that ran to its end updated. version is
// WordPress's own after it, "" when unknown: also an update of the plugins
// alone answers it, so it is named only when WordPress itself was a part.
func updatedWords(parts WordPressParts, version string) string {
	count := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %ss", n, one)
	}
	var rest []string
	if n := len(parts.Plugins); n > 0 {
		rest = append(rest, count(n, "plugin"))
	}
	if n := len(parts.Themes); n > 0 {
		rest = append(rest, count(n, "theme"))
	}
	if !parts.Core {
		verb := " were updated"
		if len(parts.Plugins)+len(parts.Themes) == 1 {
			verb = " was updated"
		}
		return strings.Join(rest, " and ") + verb
	}
	updated := "WordPress was updated"
	if version != "" {
		updated += " to " + version
	}
	if len(rest) > 0 {
		updated += ", with " + strings.Join(rest, " and ")
	}
	return updated
}

// beforeUpdateFailed begins what an update says whose backup failed.
const beforeUpdateFailed = "Nothing was updated, because the backup before the update failed. "

// updatedNothing says whether an update that failed after took left the website
// as it was: the account service refused it before WP-CLI wrote anything.
func updatedNothing(err error, took time.Duration) bool {
	return errors.Is(err, hostaccounts.ErrBusy) || errors.Is(err, hostaccounts.ErrNotWordPress) || errors.Is(err, hostaccounts.ErrConflict) || errors.Is(err, hostaccounts.ErrInvalid) ||
		errors.Is(err, hostaccounts.ErrUnavailable) && took < refusedWithin
}

// explainUpdate says what a failed update did: which step stopped and that
// the backup taken before it can put the site back, unless nothing was
// updated (unchanged, from updatedNothing). The website's customer
// reads it as well as an admin, so what only the admin can do is said of
// "whoever runs this server".
func explainUpdate(err error, unchanged bool) (message, step, detail string) {
	var failed *hostaccounts.WordPressUpdateError
	switch {
	case errors.As(err, &failed):
		part := map[string]string{"core": "WordPress itself", "database": "WordPress's database upgrade", "plugins": "the plugins", "themes": "the themes"}[failed.Step]
		if part == "" {
			part = failed.Step
		}
		return "The update stopped while updating " + part + ". Anything listed before it was updated. If the website does not work, restore the backup taken just before the update.", failed.Step, failed.Detail
	case errors.Is(err, hostaccounts.ErrNotWordPress):
		return "WP-CLI found no WordPress in this website, so nothing was updated. If WordPress is in a folder of its own, update it in WordPress itself.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrBusy):
		return "The server was busy with other work and did not get to the update in time, so nothing was updated. Try again in a few minutes.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrConflict):
		return "The website was busy or changed since the page was loaded, so nothing was updated. Reload the page and try again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the update as invalid, so nothing was updated. Reload the page and check for updates again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrUnavailable) && unchanged:
		return "The server could not run WP-CLI with this website's PHP, so nothing was updated. Whoever runs this server can put that right by running the installer again.", "", "account service: " + err.Error()
	default:
		return "The server did not answer, so the panel cannot tell how far the update got. Open the website to check it, and restore the backup taken just before the update if it does not work.", "", technical(err.Error())
	}
}
