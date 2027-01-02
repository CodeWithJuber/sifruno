package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// WebsiteLastBackup is one website's last backup as the Backups page lists
// it. It comes from the panel's own record of each website's backup jobs
// (sitebackups.Manager), never from the backup storage, so the page reads
// every website's at once. A failed one says what happened and why in plain
// words (sitebackups.WebsiteResult), what the admin does next, and the rest
// for Technical details. State and CreatedAt are the Websites list's (website
// in websites.go). Nightly is the nightly run's own rule
// (sitebackups.TakesNightly), so the page does not work it out from the
// state. WaitsFirstNightly (sitebackups.Manager.WaitsFirstNightly) tells a
// website waiting for its first nightly backup from one never backed up
// that a night should have taken; the Websites list and the website's own
// backups answer carry the same.
type WebsiteLastBackup struct {
	AccountID         string     `json:"account_id" doc:"The website's hosting account. Its Backups page is /websites/sites/{account_id}/backups."`
	Domain            string     `json:"domain"`
	State             string     `json:"state" doc:"The hosting account's state, as the Websites list sends it: active, suspended or recovery_required. One that is recovery_required waits for a check: the nightly backup skips it, and Back up now refuses it until then. A partly deleted website is not listed: its hosting account is gone, so there is nothing to back up."`
	Nightly           bool       `json:"nightly" doc:"Whether the nightly backup takes the website, by the rule the nightly run uses: its hosting account is active or suspended and the Panel helper reports its PHP version. False for one that is recovery_required."`
	WaitsFirstNightly bool       `json:"waits_first_nightly" doc:"True when the website is waiting for its first nightly backup: the nightly backup takes it (see nightly), no backup of it has ended yet, nightly or Back up now, and the nightly backups are on time, so the next one backs it up. False once a backup of it has ended, for a website the nightly backup does not take, after a night that found no backup storage set up (until it is set up), and while the nightly backups are late (neither the night due last nor the one before it has finished): then the website has no backup and none is sure to come."`
	CreatedAt         string     `json:"created_at" doc:"When the wizard job that made the website started, RFC 3339, as the Websites list sends it."`
	Status            string     `json:"status" enum:"failed,succeeded,never" doc:"How the website's last backup ended. never: no backup of it has ended yet."`
	FinishedAt        *time.Time `json:"finished_at" doc:"When the last backup ended. Null when never."`
	Actor             string     `json:"actor" doc:"Who started the last backup: scheduler for the nightly backup. Empty when never."`
	Reason            string     `json:"reason" doc:"For a failed backup: what happened and why, in plain words. Empty otherwise."`
	Next              string     `json:"next" doc:"For a failed backup: what the admin does next. Empty otherwise."`
	Technical         string     `json:"technical" doc:"For a failed backup, for Technical details: the step, the admin's step in the internal names and the Panel helper's own words. Empty otherwise."`
}

// Why the Backups page cannot list the websites' last backups.
const (
	backupWebsitesUnread   = "The list of websites could not be read, so the panel cannot say which websites' last backups failed."
	backupWebsitesRecovery = "The hosting accounts wait for a check after an unfinished change, so the panel cannot say which websites' last backups failed."
	backupWebsitesSlow     = "The list of websites did not come in time, likely because a change to a website is still running, so the panel cannot say which websites' last backups failed."
)

// backupWebsitesWait is how long the Backup storage page waits for the list
// of websites. The account service answers a list only after the change it
// is making (a web server change can take minutes), and the panel waits 30
// seconds for the whole page: past this, the storage comes without the
// websites, and websites_error says why.
const backupWebsitesWait = 5 * time.Second

// lastBackups lists each website with its last backup, failed first, then
// those never backed up, then those that succeeded, each by domain. The
// websites are the Websites page's (a hosting account a kept New website
// job made), each with its hosting account's state and its newest job's
// created_at, as listWebsites gives them. A partly deleted website, which
// listWebsites keeps from its job alone, is left out: its hosting account
// is gone, so neither the nightly backup (liveSites in sitebackups) nor
// Back up now (backupSite: 409) can back it up. The last backup is the
// panel's record (Manager.Site), so no backup storage is read. When the
// websites cannot be read, or not within backupWebsitesWait, it answers
// why, and the account service's words for Technical details. addOnly is
// whether the storage in use is one this server can only add to.
func lastBackups(ctx context.Context, o Options, addOnly bool) (list []WebsiteLastBackup, reason, technical string) {
	list = []WebsiteLastBackup{}
	if o.Backups == nil || o.Accounts == nil || o.Wizard == nil {
		return list, backupWebsitesUnread, websitesNotSetUpNote.Error()
	}
	listCtx, cancel := context.WithTimeout(ctx, backupWebsitesWait)
	defer cancel()
	accounts, err := o.Accounts.List(listCtx)
	if err != nil && ctx.Err() == nil && errors.Is(listCtx.Err(), context.DeadlineExceeded) {
		return list, backupWebsitesSlow, "account service: no list within " + backupWebsitesWait.String() + ": " + err.Error()
	}
	if errors.Is(err, hostaccounts.ErrBusy) {
		return list, backupWebsitesSlow, "account service: " + err.Error()
	}
	if errors.Is(err, hostaccounts.ErrRecovery) {
		return list, backupWebsitesRecovery, "account service: " + err.Error() + "; it refuses to list until it is checked: check its log (journalctl -u sifruno-broker), put it right, then reload"
	}
	if err != nil {
		return list, backupWebsitesUnread, "account service: " + err.Error()
	}
	byID := make(map[string]hostaccounts.Account, len(accounts))
	for _, a := range accounts {
		byID[a.ID] = a
	}
	listed := map[string]bool{}
	now := time.Now()
	// Newest job first, as listWebsites takes them: the first job of an
	// account gives its created_at.
	for _, j := range o.Wizard.Succeeded() {
		if j.Result == nil {
			continue
		}
		id := j.Result.AccountID
		a, live := byID[id]
		if !live || listed[id] {
			continue
		}
		listed[id] = true
		// Whether it waits first: a backup that ends in between then shows
		// as its last backup, not as one never taken.
		waits := o.Backups.WaitsFirstNightly(a, now)
		list = append(list, websiteLastBackup(a, j, lastBackupRecord(o, id), waits, addOnly))
	}
	rank := map[string]int{"failed": 0, "never": 1, "succeeded": 2}
	slices.SortStableFunc(list, func(a, b WebsiteLastBackup) int {
		return cmp.Or(cmp.Compare(rank[a.Status], rank[b.Status]), cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.AccountID, b.AccountID))
	})
	return list, "", ""
}

// websiteLastBackup is one website's entry: its hosting account, the job
// that made it, its last backup's record, and whether it waits for its
// first nightly backup.
func websiteLastBackup(a hostaccounts.Account, j wizard.Job, last *sitebackups.BackupResult, waits, addOnly bool) WebsiteLastBackup {
	out := WebsiteLastBackup{AccountID: a.ID, Domain: a.Domain, State: a.State, Nightly: sitebackups.TakesNightly(a), WaitsFirstNightly: waits, CreatedAt: j.CreatedAt, Status: "never"}
	if last == nil {
		return out
	}
	finished := last.FinishedAt.UTC()
	out.FinishedAt, out.Actor = &finished, last.Actor
	if last.Status != "failed" {
		out.Status = "succeeded"
		return out
	}
	// The plain reason a website's Backups page gives, and its Technical
	// details; the record keeps the step and the account service's words.
	plain := sitebackups.WebsiteResult(last)
	out.Status, out.Reason, out.Next = "failed", plain.Message, backupNextStep(last.Step, last.Detail, addOnly)
	var technical []string
	if last.Step != "" {
		technical = append(technical, "step: "+last.Step)
	}
	if plain.Detail != "" {
		technical = append(technical, plain.Detail)
	}
	out.Technical = strings.Join(technical, "\n")
	return out
}

// backupNextStep is what the admin does next about a website whose last
// backup failed, by the step it failed at and the account service's words
// that its record keeps (sitebackups.Explain). The Backups page shows it
// after the plain reason; the internal names stay under Technical details.
func backupNextStep(step, detail string, addOnly bool) string {
	const again = ", then back up the website again."
	// The account service's words are a sentence for a person, as
	// sitebackups reads them: they name the database and what to change.
	sentence := strings.HasPrefix(detail, "The ") || strings.HasPrefix(detail, "That ") || strings.HasPrefix(detail, "This ")
	switch step {
	case "target":
		return "Set up backup storage on this page" + again
	case "connect":
		if addOnly {
			return "Check the storage server's address, user and host key on this page. On the storage server, check that rclone is at /usr/bin/rclone and that this server's key has the line this page shows" + again
		}
		return "Check the storage server's address, user and host key on this page, and that this server's backup key is installed for that user" + again
	case "password":
		return "Change the backup storage to an empty folder, or to the folder this server's own backups are in" + again
	case "repository":
		return "Check the backup folder on the storage server (Technical details has the backup program's message)" + again
	case "space":
		return "Free up disk space on this server" + again
	case "backup":
		return "Check that the storage server answers and has free space" + again
	case "snapshot":
		return "Check that the storage server answers" + again
	case "database":
		if sentence {
			return "Technical details names the database and what is wrong with it. Put that right" + again
		}
		return "Check that the database server is running" + again
	case "dump":
		if sentence {
			return "Make that database smaller (Technical details names it)" + again
		}
		return "Check that the database server is running" + again
	case "registry":
		return "Check that the database server is running" + again
	case "":
		switch {
		case strings.Contains(detail, hostaccounts.ErrConflict.Error()):
			return "Wait a few minutes" + again
		case strings.Contains(detail, hostaccounts.ErrRecovery.Error()):
			return "The hosting account has an unfinished change: check it first (Technical details says where to look)" + again
		case strings.Contains(detail, hostaccounts.ErrUnavailable.Error()):
			return "Run the installer again; it installs the backup tools the panel needs. Then back up the website again."
		case strings.Contains(detail, hostaccounts.ErrInvalid.Error()):
			return "Run the installer again, so the panel and its services are the same version" + again
		case strings.Contains(detail, hostaccounts.ErrNotFound.Error()):
			return "Reload this page: the website may have been deleted."
		}
	}
	return "Back up the website again. If it fails again, open Technical details for what to check."
}
