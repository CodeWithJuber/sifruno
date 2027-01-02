package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
	"sifruno/internal/sitefiles"
)

// BackupStorage is the Backup storage page: the broker's key to install on
// the storage server, the target, the schedule, the last drill and prune,
// and each website's last backup, so the page can name a website whose
// backup failed. It never carries the repository password.
type BackupStorage struct {
	Ready                  bool                      `json:"ready" doc:"restic is installed and is the version the panel was built for."`
	PublicKey              string                    `json:"public_key" doc:"This server's backup key. Install it for the storage user on the storage server."`
	Configured             bool                      `json:"configured"`
	Target                 *BackupStorageTarget      `json:"target"`
	Lock                   *BackupStorageLock        `json:"lock" doc:"Whether this server can delete the backups on storage it should only add to: what the last check found. Null for ordinary SFTP storage, where it can."`
	PasswordSaved          bool                      `json:"password_saved" doc:"The admin confirmed saving the repository password. Until then a signed-in admin can show it again."`
	NightlyAt              string                    `json:"nightly_at" doc:"When the nightly backup of every site starts, HH:MM in the server's timezone."`
	Timezone               string                    `json:"timezone"`
	LastNightlyStartedAt   *time.Time                `json:"last_nightly_started_at" doc:"When the last nightly backup that ran with backup storage set up and finished began, RFC 3339: the moment it first listed the websites, at or after nightly_at on the server's clock that night. Null until such a night has finished: a night without backup storage backs up nothing. Whether a website waits for its first nightly backup is its own waits_first_nightly."`
	LastDrill              *sitebackups.RestoreDrill `json:"last_drill"`
	LastPrune              *sitebackups.BackupPrune  `json:"last_prune"`
	ServerCopies           sitebackups.ServerCopies  `json:"server_copies" doc:"The copies of the server's own settings (its customers, sign-ins and settings, and the Panel helper's records) in the backup storage."`
	Websites               []WebsiteLastBackup       `json:"websites" nullable:"false" doc:"Each website with its last backup: failed first, then never backed up, then succeeded, each by domain. Read from the panel's own record of its backup jobs, never from the backup storage. Empty when websites_error says why the websites could not be read."`
	WebsitesError          string                    `json:"websites_error" doc:"Why the websites could not be read, or not within 5 seconds, in plain words, or empty."`
	WebsitesErrorTechnical string                    `json:"websites_error_technical,omitempty" doc:"What websites_error leaves out, for Technical details."`
}

// BackupStorageTarget is the configured storage server.
type BackupStorageTarget struct {
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	User       string   `json:"user"`
	Path       string   `json:"path"`
	AppendOnly bool     `json:"append_only" doc:"Set up as storage this server can only add to. lock says whether that was found to be so."`
	HostKeys   []string `json:"host_keys"`
}

func storageTarget(t *hostaccounts.BackupTarget) *BackupStorageTarget {
	if t == nil {
		return nil
	}
	return &BackupStorageTarget{Host: t.Host, Port: t.Port, User: t.User, Path: t.Path, AppendOnly: t.AppendOnly, HostKeys: t.HostKeys}
}

// BackupStorageLock is the last check of add-only storage. Only state
// "locked" means that every attempt to delete or change a file there was
// refused; a check that failed is "unknown".
type BackupStorageLock struct {
	State       string                     `json:"state" enum:"locked,not_locked,unknown"`
	Message     string                     `json:"message" doc:"What was found, why, and what to do next, in plain words."`
	Technical   string                     `json:"technical,omitempty" doc:"The storage server's words, for Technical details."`
	CheckedAt   *time.Time                 `json:"checked_at" doc:"When the last check ended. Null before the first."`
	LockedAt    *time.Time                 `json:"locked_at" doc:"The last check that found it locked. Null when none did."`
	NotLockedAt *time.Time                 `json:"not_locked_at" doc:"The last check that found it not locked, when none since has found it locked. Null otherwise. An unknown state with this set still needs work."`
	Stored      *hostaccounts.BackupStored `json:"stored" doc:"How much the storage held when it was last read. overdue counts the backups that the clean-up on the storage server would have removed more than a week ago. Null until it was read."`
}

func storageLock(l *hostaccounts.BackupLock) *BackupStorageLock {
	if l == nil {
		return nil
	}
	out := &BackupStorageLock{State: l.State, CheckedAt: l.CheckedAt, LockedAt: l.LockedAt, NotLockedAt: l.NotLockedAt, Stored: l.Stored}
	out.Message, out.Technical = sitebackups.ExplainLock(*l)
	return out
}

// storageKind is the kind for sitebackups.Explain of storage being set up.
func storageKind(appendOnly bool) string {
	if appendOnly {
		return "storage" + sitebackups.AddOnly
	}
	return "backup"
}

// openKind is the same for storage that already holds backups.
func openKind(appendOnly bool) string {
	if appendOnly {
		return "open" + sitebackups.AddOnly
	}
	return "open"
}

// BackupStorageBody sets the storage server. The middleware has already
// checked that it holds exactly these keys, text, and the port as a whole
// number.
type BackupStorageBody struct {
	Host       string `json:"host" maxLength:"253" doc:"The storage server's DNS name or IP address."`
	Port       int    `json:"port" doc:"Its SSH port, 1 to 65535."`
	User       string `json:"user" maxLength:"32" doc:"The SFTP user on the storage server."`
	Path       string `json:"path" maxLength:"512" doc:"The absolute folder on the storage server that holds the backups."`
	KnownHosts string `json:"known_hosts" maxLength:"3500" doc:"The storage server's host key, as ssh-keyscan prints it."`
	AppendOnly bool   `json:"append_only,omitempty" doc:"Storage this server can only add to: its key's line on the storage server starts rclone serve restic --append-only. It is checked, and not saved when this server can delete there."`
}

// BackupStorageSaved answers a saved target. Password is the repository
// password, filled in until the admin confirms saving it.
type BackupStorageSaved struct {
	BackupStorage
	Initialized bool   `json:"initialized" doc:"A new repository was made; false when an existing one was opened."`
	Password    string `json:"password,omitempty" doc:"Given until the admin confirms saving it. Without it the backups cannot be restored on another server."`
}

// BackupStoragePassword is the repository password, shown again to a
// signed-in admin until they confirm saving it.
type BackupStoragePassword struct {
	Password string `json:"password" doc:"The repository password. Keep it in a password manager, away from this server."`
}

// SiteBackups is a site's Backups section. A failed last_backup,
// last_restore or last_update says what happened in its message, in plain
// words for the website's customer as well as an admin, and keeps the
// admin's step and the account service's words in detail
// (sitebackups.WebsiteResult).
type SiteBackups struct {
	Configured bool   `json:"configured"`
	Ready      bool   `json:"ready"`
	Domain     string `json:"domain"`
	Revision   uint64 `json:"revision" doc:"The hosting account's revision. A restore sends it back as expected_revision."`
	NightlyAt  string `json:"nightly_at"`
	Timezone   string `json:"timezone"`
	// WaitsFirstNightly is this website's alone (sitebackups.Manager): its
	// customer reads this answer too.
	WaitsFirstNightly bool `json:"waits_first_nightly" doc:"True when the website is waiting for its first nightly backup: the nightly backup takes it (its hosting account is active or suspended and the Panel helper reports its PHP version), no backup of it has ended yet, nightly or Back up now, and the nightly backups are on time, so the next one backs it up. False once a backup of it has ended, for a website the nightly backup does not take, after a night that found no backup storage set up (until it is set up), and while the nightly backups are late (neither the night due last nor the one before it has finished): then the website has no backup and none is sure to come."`
	StorageCleansUp   bool `json:"storage_cleans_up" doc:"True when this server can only add to the backup storage, so old backups are removed by the storage server's own clean-up and how long they are kept is set there."`
	Suspended         bool `json:"suspended" doc:"True while the website is suspended. Its customer's session then sees its backups but may not restore one."`
	sitebackups.Site
	Snapshots               []hostaccounts.Snapshot `json:"snapshots" doc:"The site's backups, newest first."`
	SnapshotsError          string                  `json:"snapshots_error" doc:"Why the list could not be read, or empty."`
	SnapshotsErrorTechnical string                  `json:"snapshots_error_technical,omitempty" doc:"What snapshots_error leaves out, for Technical details: the step, the admin's step and the Panel helper's words."`
}

// SiteBackupRestoreBody restores a site from one of its backups.
type SiteBackupRestoreBody struct {
	Snapshot         string `json:"snapshot" doc:"The backup's id, as the list gives it."`
	What             string `json:"what" enum:"files,database,both"`
	ConfirmDomain    string `json:"confirm_domain" maxLength:"253" doc:"The site's domain, typed by the person to confirm."`
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision the site had when the page loaded."`
	BackupFirst      bool   `json:"backup_first,omitempty" doc:"Back the site up as it is first, and restore nothing when that fails. A customer's restore always does."`
}

// SiteBackupRestoreFileBody restores one file or folder of a site's backup.
type SiteBackupRestoreFileBody struct {
	Snapshot         string `json:"snapshot" doc:"The backup's id, as the list gives it."`
	Path             string `json:"path" maxLength:"1024" doc:"The file or folder in the backup, relative to the website's home folder."`
	CopyAs           string `json:"copy_as" maxLength:"255" doc:"Empty puts it back where it was: a file there is replaced, a folder there keeps the files the backup does not have, and the website is backed up as it is first. A name restores it as a copy with that name, in the same folder; the name must be free."`
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision the site had when the page loaded."`
}

// BackupStorageOpenBody opens storage that already holds backups made with
// another password: this server's from before it was rebuilt, or another
// server's.
type BackupStorageOpenBody struct {
	BackupStorageBody
	Password string `json:"password" maxLength:"64" doc:"The backup password the admin saved when those backups were set up. The panel never answers it."`
	Replace  bool   `json:"replace" doc:"Use this storage in place of the one set up now, whose password this server then no longer keeps."`
}

// OldWebsites are the backups in the storage of websites that are not on
// this server, and the websites here one of them can be restored into.
type OldWebsites struct {
	OldWebsites []hostaccounts.OldWebsite `json:"old_websites" nullable:"false" doc:"By domain. domain is missing for backups made before Sifruno wrote the address on them; username is then the way to tell them apart."`
	Websites    []OldWebsiteTarget        `json:"websites" nullable:"false" doc:"The websites on this server, by domain."`
}

// OldWebsiteTarget is a website an old backup can be restored into.
type OldWebsiteTarget struct {
	AccountID string `json:"account_id"`
	Domain    string `json:"domain"`
	Username  string `json:"username"`
	Revision  uint64 `json:"revision" doc:"The hosting account's revision. A restore sends it back as expected_revision."`
}

// OldWebsiteRestoreBody restores an old website's backup into one here.
type OldWebsiteRestoreBody struct {
	OldAccountID     string `json:"old_account_id" doc:"The old website's account_id, as the list gives it."`
	Snapshot         string `json:"snapshot" doc:"The backup's id, as the list gives it."`
	AccountID        string `json:"account_id" doc:"The website here that the backup goes into."`
	ConfirmDomain    string `json:"confirm_domain" maxLength:"253" doc:"That website's domain, typed by the person to confirm."`
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision that website had when the list was read."`
}

type backupStorageOpenInput struct{ Body BackupStorageOpenBody }
type oldWebsitesOutput struct{ Body OldWebsites }
type oldWebsiteRestoreInput struct{ Body OldWebsiteRestoreBody }
type backupStorageOutput struct{ Body BackupStorage }
type backupStorageSavedOutput struct{ Body BackupStorageSaved }
type backupStoragePasswordOutput struct{ Body BackupStoragePassword }
type backupStorageInput struct{ Body BackupStorageBody }
type websiteBackupsInput struct {
	AccountID string `path:"account_id"`
}
type websiteBackupsOutput struct{ Body SiteBackups }
type websiteBackupRestoreInput struct {
	AccountID string `path:"account_id"`
	Body      SiteBackupRestoreBody
}
type websiteBackupFilesInput struct {
	AccountID string `path:"account_id"`
	Snapshot  string `query:"snapshot"`
	Path      string `query:"path"`
}
type websiteBackupFilesOutput struct{ Body hostaccounts.BackupFiles }
type websiteBackupRestoreFileInput struct {
	AccountID string `path:"account_id"`
	Body      SiteBackupRestoreFileBody
}
type websiteBackupStartedBody struct {
	Running sitebackups.BackupJob `json:"running"`
}
type websiteBackupStartedOutput struct{ Body websiteBackupStartedBody }

const (
	backupsNotSetUp   = "Backups are not set up on this server, so the panel cannot show or make them."
	backupsNoStorage  = "Backup storage is not set up, so nothing was started. Set it up under Backups first."
	backupsNoneYet    = "Backups are not set up on this server, so nothing was restored. Whoever runs this server can set them up."
	backupsBusy       = "This site already has a backup, restore or drill running. Wait for it to finish, then try again."
	backupsNoAnswer   = "The server did not answer, so the panel cannot show the backups. Reload the page to try again."
	backupStorageBusy = "A backup, restore, drill or copy of the server's own settings is running, so the backup storage was not changed. Try again when it has finished."
	serverCopyBusy    = "A copy of the server's own settings is running already, so another was not started. Wait for it to finish, then reload the page."
	lockCheckBusy     = "The storage is being checked already, or it was changed during the check, so there is no new answer. Reload the page in a minute to see what was found."
	// A customer's own restore: refused while the website is suspended, as
	// its other changes are.
	backupsSuspended  = "This website is suspended, so its backups can be looked at but not restored. They can be restored again once whoever runs this server resumes it. Nothing changed."
	backupNotFound    = "That backup was not found among this site's backups. It may have been removed by the weekly clean-up. Reload the page to see the backups there are now."
	backupStorageRule = "Check the fields: the host is a DNS name or IP address, the port 1 to 65535, the user lowercase letters, digits, _ . or -, the folder an absolute path of letters, digits and . _ - /, and the host key one or more lines from ssh-keyscan for that host."
	backupOpenRule    = "Check the fields: the password is the 43 characters the panel showed when those backups were set up. " + backupStorageRule
	oldWebsiteGone    = "That backup was not found among the old websites' backups, so nothing was restored. The weekly clean-up may have removed it, or its website is on this server now and has it on its own Backups page. Reload the page to see the backups there are now."
	backupBadSnapshot = "snapshot must be a backup's id as the list gives it: 64 lowercase hexadecimal characters."
	backupWholeFolder = "The home folder and public_html are restored whole: use Restore beside the backup and choose Files. Everything inside public_html can be restored by itself, except the web server's own .lsns folder. Nothing was restored."
	backupCopyName    = "That name cannot be used for the copy, so nothing was restored. Use another name than the file or folder has, of at most 255 bytes, without / or control characters."
	backupFilesBusy   = "The server is still reading the files of other backups, or another folder of this website's backups, so this folder was not listed."
	backupFilesRetry  = 10 * time.Second
	backupStorageWait = 5 * time.Minute // the broker allows three for opening or making a repository
	backupListWait    = 2 * time.Minute
	// An answer that waits for the storage's list also reads the websites,
	// before it or after it.
	backupListAnswerWait = backupListWait + time.Minute
)

// What the Backup storage page's password routes answer.
const (
	backupPasswordRefused = "The Panel helper refused the request as invalid, so nothing changed. Reload the page and try again."
	backupPasswordGone    = "The backup password was already marked as saved, so the panel no longer shows it. Use the copy you saved. Nothing changed."
)

var backupSnapshotID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// backupMutationKeys answers the fields a backup POST's body takes; ok is
// false for every other request.
func backupMutationKeys(r *http.Request) (fields []wizardField, ok bool) {
	if r.Method != http.MethodPost {
		return nil, false
	}
	switch r.URL.Path {
	case "/api/v1/websites/backup-storage":
		return []wizardField{{name: "host"}, {name: "port", whole: true}, {name: "user"}, {name: "path"}, {name: "known_hosts"}, {name: "append_only", flag: true, optional: true}}, true
	case "/api/v1/websites/backup-storage/open":
		return []wizardField{{name: "host"}, {name: "port", whole: true}, {name: "user"}, {name: "path"}, {name: "known_hosts"}, {name: "password"}, {name: "replace", flag: true}, {name: "append_only", flag: true, optional: true}}, true
	case "/api/v1/websites/backup-storage/old-websites/restore":
		return []wizardField{{name: "old_account_id"}, {name: "snapshot"}, {name: "account_id"}, {name: "confirm_domain"}, {name: "expected_revision", whole: true}}, true
	case "/api/v1/websites/backup-storage/password", "/api/v1/websites/backup-storage/password-saved", "/api/v1/websites/backup-storage/server-copy", "/api/v1/websites/backup-storage/lock-check":
		return []wizardField{}, true
	}
	rest, found := strings.CutPrefix(r.URL.Path, "/api/v1/websites/sites/")
	if !found {
		return nil, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || !websiteAccountID.MatchString(parts[0]) || parts[1] != "backups" {
		return nil, false
	}
	switch p := parts[2:]; {
	case len(p) == 0:
		return []wizardField{}, true
	case len(p) == 1 && p[0] == "drill":
		return []wizardField{}, true
	case len(p) == 1 && p[0] == "export":
		return []wizardField{{name: "include_key", flag: true}}, true
	case len(p) == 1 && p[0] == "restore-file":
		return []wizardField{{name: "snapshot"}, {name: "path"}, {name: "copy_as"}, {name: "expected_revision", whole: true}}, true
	case len(p) == 1 && p[0] == "restore":
		return []wizardField{{name: "snapshot"}, {name: "what"}, {name: "confirm_domain"}, {name: "expected_revision", whole: true}, {name: "backup_first", flag: true}}, true
	}
	return nil, false
}

func allowedBackupMutation(r *http.Request) bool {
	_, ok := backupMutationKeys(r)
	return ok
}

// prepareBackupJSON applies the wizard's body rules with this route's
// fields.
func prepareBackupJSON(w http.ResponseWriter, r *http.Request) bool {
	fields, _ := backupMutationKeys(r)
	return prepareStrictJSON(w, r, fields)
}

// backupWait is how long a backup POST's answer may take: saving or opening
// the storage waits for the broker to open or make the repository, a check
// of its lock for what the storage answers, and a
// restore for the list of the storage's backups.
func backupWait(r *http.Request) time.Duration {
	switch path := r.URL.Path; {
	case path == "/api/v1/websites/backup-storage", path == "/api/v1/websites/backup-storage/open", path == "/api/v1/websites/backup-storage/lock-check":
		return backupStorageWait
	case strings.HasSuffix(path, "/restore"), strings.HasSuffix(path, "/restore-file"):
		return backupListAnswerWait
	}
	return 60 * time.Second
}

var websiteBackupsPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/backups(/files)?$`)

// isBackupListRead is a GET that waits for the list of the storage's
// backups, longer than a page's usual minute.
func isBackupListRead(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/api/v1/websites/backup-storage/old-websites" || websiteBackupsPath.MatchString(r.URL.Path))
}

// registerSiteBackups adds the Backup storage page and a site's Backups
// section. They sit under /api/v1/websites/, so the wizard's admission
// applies: an admin session, and for a POST also Origin, CSRF and the
// strict body check.
func registerSiteBackups(a huma.API, o Options) {
	op := func(id, method, path string, status int) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: path, DefaultStatus: status, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	page := func(ctx context.Context, status hostaccounts.BackupStatus) BackupStorage {
		server := o.Backups.Server()
		out := BackupStorage{Ready: status.Ready, PublicKey: status.PublicKey, Configured: status.Configured, PasswordSaved: status.PasswordSaved, NightlyAt: server.NightlyAt, Timezone: server.Timezone, LastNightlyStartedAt: server.LastNightlyStartedAt, LastDrill: server.LastDrill, LastPrune: server.LastPrune, ServerCopies: server.ServerCopies}
		out.Target, out.Lock = storageTarget(status.Target), storageLock(status.Lock)
		out.Websites, out.WebsitesError, out.WebsitesErrorTechnical = lastBackups(ctx, o, status.Target != nil && status.Target.AppendOnly)
		return out
	}
	storage := func(ctx context.Context) (BackupStorage, error) {
		status, err := o.Backups.Status(ctx)
		if err != nil {
			return BackupStorage{}, huma.Error503ServiceUnavailable(backupsNoAnswer, errors.New("account service: "+err.Error()))
		}
		return page(ctx, status), nil
	}
	huma.Register(a, op("get-backup-storage", http.MethodGet, "/api/v1/websites/backup-storage", http.StatusOK), func(ctx context.Context, _ *struct{}) (*backupStorageOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp, errors.New("the panel runs without the Panel helper or the database service, which backups need"))
		}
		out, err := storage(ctx)
		if err != nil {
			return nil, err
		}
		return &backupStorageOutput{Body: out}, nil
	})
	huma.Register(a, op("set-backup-storage", http.MethodPost, "/api/v1/websites/backup-storage", http.StatusOK), func(ctx context.Context, in *backupStorageInput) (*backupStorageSavedOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		b := in.Body
		ctx, cancel := context.WithTimeout(ctx, backupStorageWait-30*time.Second)
		defer cancel()
		res, err := o.Backups.SetTarget(ctx, hostaccounts.BackupTargetInput{Host: strings.TrimSpace(b.Host), Port: b.Port, User: strings.TrimSpace(b.User), Path: strings.TrimSpace(b.Path), KnownHosts: b.KnownHosts, AppendOnly: b.AppendOnly, Reason: "Backup storage set on the Backup storage page"}, siteActor(ctx))
		if errors.Is(err, hostaccounts.ErrConflict) {
			return nil, huma.Error409Conflict(backupStorageBusy, errors.New("account service: "+err.Error()))
		}
		if err != nil {
			return nil, backupError(err, storageKind(b.AppendOnly), backupStorageRule)
		}
		out, err := storage(ctx)
		if err != nil {
			// The target is saved; show what the broker answered, and the
			// panel's own schedule and results (no last nightly here would
			// read as none yet).
			out = page(ctx, res.Status)
			out.Configured = true
		}
		if res.Status.Target != nil {
			out.Target, out.Lock = storageTarget(res.Status.Target), storageLock(res.Status.Lock)
		}
		return &backupStorageSavedOutput{Body: BackupStorageSaved{BackupStorage: out, Initialized: res.Initialized, Password: res.Password}}, nil
	})
	// A storage that did not answer is no error here: the answer's lock says
	// that it is not known, and why.
	huma.Register(a, op("check-backup-storage-lock", http.MethodPost, "/api/v1/websites/backup-storage/lock-check", http.StatusOK), func(ctx context.Context, _ *struct{}) (*backupStorageOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		ctx, cancel := context.WithTimeout(ctx, backupStorageWait-30*time.Second)
		defer cancel()
		status, err := o.Backups.CheckLock(ctx, siteActor(ctx))
		if errors.Is(err, hostaccounts.ErrConflict) {
			return nil, huma.Error409Conflict(lockCheckBusy, errors.New("account service: "+err.Error()))
		}
		if err != nil {
			return nil, backupError(err, "lock", backupPasswordRefused)
		}
		return &backupStorageOutput{Body: page(ctx, status)}, nil
	})
	registerOldWebsites(a, o, op, page)
	// The copy holds every customer's sign-in and the panel's own keys, so
	// only an admin starts one, and no answer carries any of it.
	huma.Register(a, op("copy-server-settings", http.MethodPost, "/api/v1/websites/backup-storage/server-copy", http.StatusAccepted), func(ctx context.Context, _ *struct{}) (*backupStorageOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		status, err := o.Backups.Status(ctx)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(backupsNoAnswer, errors.New("account service: "+err.Error()))
		}
		if !status.Configured {
			return nil, huma.Error409Conflict(backupsNoStorage)
		}
		switch err := o.Backups.CopyServerNow(siteActor(ctx)); {
		case errors.Is(err, sitebackups.ErrBusy):
			return nil, huma.Error409Conflict(serverCopyBusy)
		case err != nil:
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp, err)
		}
		// The copy runs now, whatever a second look at the storage would say.
		return &backupStorageOutput{Body: page(ctx, status)}, nil
	})
	// The password again, for a signed-in admin only (the token fence
	// refuses everything under backup-storage), until they confirm saving
	// it. A POST, so Origin and CSRF are checked and nothing caches it.
	huma.Register(a, op("show-backup-password", http.MethodPost, "/api/v1/websites/backup-storage/password", http.StatusOK), func(ctx context.Context, _ *struct{}) (*backupStoragePasswordOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		got, err := o.Backups.ShowPassword(ctx, siteActor(ctx))
		if errors.Is(err, hostaccounts.ErrConflict) {
			return nil, huma.Error409Conflict(backupPasswordGone)
		}
		if err != nil {
			return nil, backupError(err, "password", backupPasswordRefused)
		}
		return &backupStoragePasswordOutput{Body: BackupStoragePassword{Password: got.Password}}, nil
	})
	huma.Register(a, op("confirm-backup-password-saved", http.MethodPost, "/api/v1/websites/backup-storage/password-saved", http.StatusOK), func(ctx context.Context, _ *struct{}) (*backupStorageOutput, error) {
		if o.Backups == nil {
			return nil, huma.Error503ServiceUnavailable(backupsNotSetUp)
		}
		if _, err := o.Backups.ConfirmPasswordSaved(ctx, siteActor(ctx)); err != nil {
			return nil, backupError(err, "password", backupPasswordRefused)
		}
		out, err := storage(ctx)
		if err != nil {
			return nil, err
		}
		return &backupStorageOutput{Body: out}, nil
	})
	huma.Register(a, op("get-website-backups", http.MethodGet, "/api/v1/websites/sites/{account_id}/backups", http.StatusOK), func(ctx context.Context, in *websiteBackupsInput) (*websiteBackupsOutput, error) {
		site, account, err := backupSite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		status, err := o.Backups.Status(ctx)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable(backupsNoAnswer, errors.New("account service: "+err.Error()))
		}
		at, zone := o.Backups.Schedule()
		jobs := o.Backups.Site(account.ID)
		// The website's customer reads its last backup, restore and update as
		// well as an admin: a failure in plain words, the admin's step and the
		// internal names in detail, for Technical details.
		jobs.LastBackup, jobs.LastRestore = sitebackups.WebsiteResult(jobs.LastBackup), sitebackups.WebsiteResult(jobs.LastRestore)
		jobs.LastUpdate = sitebackups.WebsiteResult(jobs.LastUpdate)
		// The server's last restore test is shown here only when it was of
		// this website.
		if jobs.LastDrill != nil && jobs.LastDrill.AccountID != account.ID {
			jobs.LastDrill = nil
		}
		out := SiteBackups{Configured: status.Configured, Ready: status.Ready, Domain: site.Domain, Revision: account.Revision, NightlyAt: at, Timezone: zone, WaitsFirstNightly: o.Backups.WaitsFirstNightly(account, time.Now()), StorageCleansUp: status.Target != nil && status.Target.AppendOnly, Suspended: account.State == "suspended", Site: jobs, Snapshots: []hostaccounts.Snapshot{}}
		if status.Configured {
			wait := backupListWait
			if mcpAsked(ctx) {
				wait = mcpListWait
			}
			list, cancel := context.WithTimeout(ctx, wait)
			defer cancel()
			items, err := o.Backups.Snapshots(list, account.ID)
			if err != nil {
				out.SnapshotsError, out.SnapshotsErrorTechnical = sitebackups.ExplainList(err)
			} else if items != nil {
				// The Backups page requires a list, so none stays [].
				out.Snapshots = items
			}
		}
		return &websiteBackupsOutput{Body: out}, nil
	})
	huma.Register(a, op("back-up-website", http.MethodPost, "/api/v1/websites/sites/{account_id}/backups", http.StatusAccepted), func(ctx context.Context, in *websiteBackupsInput) (*websiteBackupStartedOutput, error) {
		_, account, err := backupReadySite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		started, err := o.Backups.BackUpNow(ctx, account, siteActor(ctx))
		if err != nil {
			return nil, backupStartError(err)
		}
		return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
	})
	huma.Register(a, op("drill-website-backup", http.MethodPost, "/api/v1/websites/sites/{account_id}/backups/drill", http.StatusAccepted), func(ctx context.Context, in *websiteBackupsInput) (*websiteBackupStartedOutput, error) {
		_, account, err := backupReadySite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		started, err := o.Backups.DrillNow(account, siteActor(ctx))
		if err != nil {
			return nil, backupStartError(err)
		}
		return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
	})
	huma.Register(a, op("list-website-backup-files", http.MethodGet, "/api/v1/websites/sites/{account_id}/backups/files", http.StatusOK), func(ctx context.Context, in *websiteBackupFilesInput) (*websiteBackupFilesOutput, error) {
		_, account, err := backupReadySite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		if !backupSnapshotID.MatchString(in.Snapshot) {
			return nil, huma.Error422UnprocessableEntity(backupBadSnapshot)
		}
		if _, ok := sitefiles.SplitPath(in.Path); !ok {
			return nil, huma.Error422UnprocessableEntity(filesBadPath)
		}
		list, cancel := context.WithTimeout(ctx, backupListWait)
		defer cancel()
		got, err := o.Backups.BackupFiles(list, account.ID, hostaccounts.BackupFilesInput{Snapshot: in.Snapshot, Path: in.Path})
		if err != nil {
			return nil, backupFilesError(err)
		}
		return &websiteBackupFilesOutput{Body: got}, nil
	})
	// One file or folder, for the website's customer as well as an admin:
	// where it was, with the website backed up first, or as a copy beside
	// it. The broker looks at the backup and at what is there now.
	huma.Register(a, op("restore-website-backup-file", http.MethodPost, "/api/v1/websites/sites/{account_id}/backups/restore-file", http.StatusAccepted), func(ctx context.Context, in *websiteBackupRestoreFileInput) (*websiteBackupStartedOutput, error) {
		_, account, err := backupReadySite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		principal, admitted := requestPrincipal(ctx)
		customer := !admitted || principal.Restricted()
		b := in.Body
		_, okPath := sitefiles.SplitPath(b.Path)
		switch {
		case customer && account.State == "suspended":
			return nil, huma.Error409Conflict(backupsSuspended)
		case !backupSnapshotID.MatchString(b.Snapshot):
			return nil, huma.Error422UnprocessableEntity(backupBadSnapshot)
		case !okPath:
			return nil, huma.Error422UnprocessableEntity(filesBadPath)
		case !hostaccounts.RestorablePath(b.Path):
			return nil, huma.Error422UnprocessableEntity(backupWholeFolder)
		case b.CopyAs != "" && !hostaccounts.ValidCopyName(b.Path, b.CopyAs):
			return nil, huma.Error422UnprocessableEntity(backupCopyName)
		case b.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case b.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		started, err := o.Backups.RestoreFile(account, b.Snapshot, b.Path, b.CopyAs, siteActor(ctx))
		if errors.Is(err, sitebackups.ErrBusy) {
			return nil, huma.Error409Conflict(backupsBusy)
		}
		if err != nil {
			return nil, backupFilesError(err)
		}
		return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
	})
	// The website's customer may restore it as well as an admin. For a
	// customer (or an admin viewing as one) the website is backed up as it
	// is first, and a suspended website is refused. The page also asks for
	// that backup when its dialog promised it, so that an admin who has
	// ended viewing as a customer in another tab gets what was said.
	huma.Register(a, op("restore-website-backup", http.MethodPost, "/api/v1/websites/sites/{account_id}/backups/restore", http.StatusAccepted), func(ctx context.Context, in *websiteBackupRestoreInput) (*websiteBackupStartedOutput, error) {
		site, account, err := backupReadySite(ctx, o, in.AccountID)
		if err != nil {
			return nil, err
		}
		principal, admitted := requestPrincipal(ctx)
		customer := !admitted || principal.Restricted()
		b := in.Body
		switch {
		case customer && account.State == "suspended":
			return nil, huma.Error409Conflict(backupsSuspended)
		case b.What != "files" && b.What != "database" && b.What != "both":
			return nil, huma.Error422UnprocessableEntity("what must be files, database or both.")
		case !backupSnapshotID.MatchString(b.Snapshot):
			return nil, huma.Error422UnprocessableEntity(backupBadSnapshot)
		case b.ConfirmDomain != site.Domain:
			return nil, huma.Error422UnprocessableEntity("Type the site's domain, " + site.Domain + ", exactly to confirm the restore. Nothing changed.")
		case b.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case b.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		}
		list, cancel := context.WithTimeout(ctx, backupListWait)
		defer cancel()
		items, err := o.Backups.Snapshots(list, account.ID)
		if err != nil && customer {
			return nil, customerRestoreError(sitebackups.ExplainList(err))
		}
		if err != nil {
			return nil, backupError(err, "restore", websiteRefused)
		}
		var snap *hostaccounts.Snapshot
		for i := range items {
			if items[i].ID == b.Snapshot {
				snap = &items[i]
			}
		}
		if snap == nil {
			return nil, huma.Error404NotFound(backupNotFound)
		}
		started, err := o.Backups.Restore(ctx, account, *snap, b.What, siteActor(ctx), customer || b.BackupFirst)
		if err != nil && customer && !errors.Is(err, sitebackups.ErrBusy) && !errors.Is(err, sitebackups.ErrNoDatabase) {
			_, step, detail := sitebackups.Explain(err, "restore")
			return nil, customerRestoreError(sitebackups.JobFailure("restore", step, detail))
		}
		if err != nil {
			return nil, backupStartError(err)
		}
		return &websiteBackupStartedOutput{Body: websiteBackupStartedBody{Running: started}}, nil
	})
}

// lastBackupRecord is a website's last backup as the panel's record keeps
// it (the admin's words, the step and the account service's words), or nil
// when none has ended or the panel runs without backups. It is held in
// memory, so it asks the account service and the backup storage nothing,
// and a list can carry it for every website at once.
func lastBackupRecord(o Options, id string) *sitebackups.BackupResult {
	if o.Backups == nil {
		return nil
	}
	return o.Backups.Site(id).LastBackup
}

// backupSite is the site in the address with its account: 404 for one that
// is not a listed website, 409 for a partly deleted one.
func backupSite(ctx context.Context, o Options, id string) (Website, hostaccounts.Account, error) {
	if o.Backups == nil {
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(backupsNotSetUp)
	}
	site, account, err := findWebsite(ctx, o, id)
	if err != nil {
		return Website{}, hostaccounts.Account{}, err
	}
	if site.State == partlyDeleted {
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
	}
	return site, account, nil
}

// backupReadySite is backupSite for a job: the account must be active or
// suspended and the storage set up.
func backupReadySite(ctx context.Context, o Options, id string) (Website, hostaccounts.Account, error) {
	return backupReadySiteOr(ctx, o, id, backupsNoneYet)
}

// backupReadySiteOr is backupReadySite for a job other than a restore: noneYet
// is what a customer reads when there is no storage.
func backupReadySiteOr(ctx context.Context, o Options, id, noneYet string) (Website, hostaccounts.Account, error) {
	site, account, err := backupSite(ctx, o, id)
	if err != nil {
		return Website{}, hostaccounts.Account{}, err
	}
	if account.State == "recovery_required" {
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
	}
	status, err := o.Backups.Status(ctx)
	if err != nil {
		return Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(backupsNoAnswer, errors.New("account service: "+err.Error()))
	}
	if !status.Configured && !mayNameOthers(ctx) {
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(noneYet)
	}
	if !status.Configured {
		return Website{}, hostaccounts.Account{}, huma.Error409Conflict(backupsNoStorage)
	}
	return site, account, nil
}

// backupError explains a broker answer: the message says what happened,
// why and what next; the step and the broker's words ride along for
// "Technical details".
func backupError(err error, kind, invalid string) error {
	if errors.Is(err, hostaccounts.ErrInvalid) {
		return huma.Error422UnprocessableEntity(invalid, errors.New("account service: "+err.Error()))
	}
	message, step, detail := sitebackups.Explain(err, kind)
	kind = strings.TrimSuffix(kind, sitebackups.AddOnly)
	var technical []error
	if step != "" {
		technical = append(technical, errors.New("step: "+step))
	}
	if detail != "" {
		technical = append(technical, errors.New(detail))
	}
	switch {
	case errors.Is(err, hostaccounts.ErrBackupFailed):
		return huma.Error422UnprocessableEntity(message, technical...)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(message, technical...)
	case errors.Is(err, hostaccounts.ErrNotFound) && kind != "open" && kind != "old" && kind != "lock": // those: an older account service
		return huma.Error404NotFound(message, technical...)
	default:
		return huma.Error503ServiceUnavailable(message, technical...)
	}
}

// customerRestoreError is a restore that did not start as the website's
// customer reads it: the reason in words true for it as well as an admin,
// and the admin's step with the internal names for Technical details.
func customerRestoreError(reason, details string) error {
	return huma.Error503ServiceUnavailable(reason+" Nothing was restored.", errors.New(details))
}

// backupFilesError says why a folder of a backup was not listed, or a file's
// restore did not start, in words for the website's customer as well as an
// admin.
func backupFilesError(err error) error {
	var failed *hostaccounts.BackupError
	if errors.As(err, &failed) && failed.Step == "snapshot" && strings.HasPrefix(failed.Detail, "That ") {
		return huma.Error404NotFound(failed.Detail)
	}
	if errors.Is(err, hostaccounts.ErrBackupListBusy) {
		return huma.ErrorWithHeaders(huma.Error429TooManyRequests(backupFilesBusy), http.Header{"Retry-After": {retryAfter(backupFilesRetry)}})
	}
	reason, details := sitebackups.ExplainList(err)
	return huma.Error503ServiceUnavailable(reason, errors.New(details))
}

func backupStartError(err error) error {
	switch {
	case errors.Is(err, sitebackups.ErrBusy):
		return huma.Error409Conflict(backupsBusy)
	case errors.Is(err, sitebackups.ErrNoDatabase):
		return huma.Error422UnprocessableEntity("That backup holds none of this site's current databases, so there is no database to restore. Restore the files only, or choose another backup.")
	default:
		message, _, detail := sitebackups.Explain(err, "restore")
		return huma.Error503ServiceUnavailable(message, errors.New(detail))
	}
}
