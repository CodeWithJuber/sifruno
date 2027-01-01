package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
)

// registerOldWebsites adds what brings a lost server's websites back: the
// storage opened with its saved password, the backups in it of websites
// that are not here, and the restore of one into a website here. All of it
// is the admin's alone (customer_routes.go), and no API token reaches it
// (tokenRefused in sites.go).
func registerOldWebsites(a huma.API, o Options, op func(id, method, path string, status int) huma.Operation, page func(context.Context, hostaccounts.BackupStatus) BackupStorage) {
	huma.Register(a, op("open-backup-storage", http.MethodPost, "/api/v1/websites/backup-storage/open", http.StatusOK), func(ctx context.Context, in *backupStorageOpenInput) (*backupStorageOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		b := in.Body
		ctx, cancel := context.WithTimeout(ctx, backupStorageWait-30*time.Second)
		defer cancel()
		status, err := o.Backups.OpenTarget(ctx, hostaccounts.BackupOpenInput{Host: strings.TrimSpace(b.Host), Port: b.Port, User: strings.TrimSpace(b.User), Path: strings.TrimSpace(b.Path), KnownHosts: b.KnownHosts, AppendOnly: b.AppendOnly, Password: strings.TrimSpace(b.Password), Replace: b.Replace, Reason: "Old backups opened on the Backup storage page"}, siteActor(ctx))
		if errors.Is(err, hostaccounts.ErrConflict) {
			return nil, huma.Error409Conflict(backupStorageBusy, errors.New("account service: "+err.Error()))
		}
		if err != nil {
			return nil, backupError(err, storageKind("open", b.AppendOnly), backupOpenRule)
		}
		return &backupStorageOutput{Body: page(ctx, status)}, nil
	})
	huma.Register(a, op("list-old-websites", http.MethodGet, "/api/v1/websites/backup-storage/old-websites", http.StatusOK), func(ctx context.Context, _ *struct{}) (*oldWebsitesOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		list, cancel := context.WithTimeout(ctx, backupListWait)
		defer cancel()
		old, err := o.Backups.OldWebsites(list)
		if err != nil {
			return nil, backupError(err, "old", websiteRefused)
		}
		targets, err := oldWebsiteTargets(ctx, o)
		if err != nil {
			return nil, err
		}
		return &oldWebsitesOutput{Body: OldWebsites{OldWebsites: old, Websites: targets}}, nil
	})
	huma.Register(a, op("restore-old-website", http.MethodPost, "/api/v1/websites/backup-storage/old-websites/restore", http.StatusAccepted), func(ctx context.Context, in *oldWebsiteRestoreInput) (*websiteBackupStartedOutput, error) {
		b := in.Body
		if !websiteAccountID.MatchString(b.AccountID) || !websiteAccountID.MatchString(b.OldAccountID) {
			return nil, huma.Error422UnprocessableEntity("account_id and old_account_id must be as the list gives them: 32 lowercase hexadecimal characters.")
		}
		site, account, err := backupReadySite(ctx, o, b.AccountID)
		if err != nil {
			return nil, err
		}
		noteActivityID(ctx, "account_id", account.ID)
		switch {
		case !backupSnapshotID.MatchString(b.Snapshot):
			return nil, huma.Error422UnprocessableEntity("snapshot must be a backup's id as the list gives it: 64 lowercase hexadecimal characters.")
		case b.ConfirmDomain != site.Domain:
			return nil, huma.Error422UnprocessableEntity("Type the website's domain, " + site.Domain + ", exactly to confirm the restore. Nothing changed.")
		case b.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case b.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		list, cancel := context.WithTimeout(ctx, backupListWait)
		defer cancel()
		old, err := o.Backups.OldWebsites(list)
		if err != nil {
			return nil, backupError(err, "old", websiteRefused)
		}
		// Only a backup in that list: the account service leaves out every
		// website that is on this server, and refuses one that is itself.
		for _, from := range old {
			for _, snap := range from.Snapshots {
				if from.AccountID != b.OldAccountID || snap.ID != b.Snapshot {
					continue
				}
				started, err := o.Backups.RestoreOld(ctx, account, from, snap, siteActor(ctx))
				var missing *sitebackups.MissingDatabasesError
				if errors.As(err, &missing) {
					return nil, huma.Error422UnprocessableEntity(missingDatabases(site.Domain, missing.Names))
				}
				if err != nil {
					return nil, backupStartError(err)
				}
				return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
			}
		}
		return nil, huma.Error404NotFound(oldWebsiteGone)
	})
}

// missingDatabases says which databases the website needs first.
func missingDatabases(domain string, names []string) string {
	what, it := "a database", "it"
	if len(names) > 1 {
		what, it = "databases", "them"
	}
	return "The backup holds " + what + " that " + domain + " does not have yet, so nothing was restored. Make " + it + " on that website's Databases page, with a database user that has every right on " + it + ", then restore again: " + strings.Join(names, ", ") + "."
}

// oldWebsiteTargets are the websites here an old backup can go into, by
// domain: those the Websites page lists, but one that waits for a check or
// is partly deleted.
func oldWebsiteTargets(ctx context.Context, o Options) ([]OldWebsiteTarget, error) {
	sites, err := listWebsites(ctx, o)
	if err != nil {
		return nil, err
	}
	out := []OldWebsiteTarget{}
	for _, s := range sites {
		if s.State == "active" || s.State == "suspended" {
			out = append(out, OldWebsiteTarget{AccountID: s.AccountID, Domain: s.Domain, Username: s.Username, Revision: s.Revision})
		}
	}
	slices.SortFunc(out, func(a, b OldWebsiteTarget) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}
