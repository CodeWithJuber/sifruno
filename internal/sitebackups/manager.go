// Package sitebackups is the panel's side of website backups. The broker
// does the work (restic, the database tools, the restore); this package
// decides when: a nightly backup of every live site at a fixed time in the
// server's timezone, a weekly prune and a weekly restore drill of one site
// in turn. The night begins with a copy of the server's own settings
// (server_copy.go). It also runs the jobs a person starts (back up now,
// restore, drill now), one job per site at a time, and keeps the last
// results.
package sitebackups

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"sifruno/internal/dbhost"
	"sifruno/internal/hostaccounts"
)

// Broker is the part of the broker client backups use.
type Broker interface {
	List(ctx context.Context) ([]hostaccounts.Account, error)
	hostaccounts.BackupService
}

// Databases names a site's databases: dbhost's registry is the authority.
type Databases interface {
	ListDatabases(ctx context.Context, owner string) ([]dbhost.Database, error)
}

// The nightly backup starts at 02:30 server time; the weekly prune and
// drill follow the first complete night of each ISO week.
const (
	NightlyHour   = 2
	NightlyMinute = 30
)

// SiteLimit bounds one site's scheduled backup or drill. The broker stops
// a backup of its own at two hours; this is a little longer, so the panel
// gives up only on a broker that stopped answering, and the next site goes
// on instead of waiting for it.
const SiteLimit = 2*time.Hour + 5*time.Minute

// BackupJob is the job a site has in progress.
type BackupJob struct {
	Kind      string    `json:"kind" enum:"backup,restore,drill,update,live" doc:"live: a test copy is being put live. Both the copy and the website it was made of have it."`
	StartedAt time.Time `json:"started_at"`
	Actor     string    `json:"actor"`
}

// BackupResult is a finished backup, restore, drill or WordPress update of
// one site. Message says what happened, why and what to do next; Step and
// Detail are the broker's words for "Technical details".
type BackupResult struct {
	Kind       string    `json:"kind" enum:"backup,restore,drill,update"`
	Status     string    `json:"status" enum:"succeeded,failed"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Actor      string    `json:"actor"`
	Snapshot   string    `json:"snapshot,omitempty"`
	What       string    `json:"what,omitempty" doc:"For a restore: files, database, both, or item for the one file or folder at path."`
	Path       string    `json:"path,omitempty" doc:"For a restore of one file or folder: where it is, relative to the website's home folder."`
	CopyAs     string    `json:"copy_as,omitempty" doc:"For a restore of one file or folder as a copy: the copy's name, in the same folder."`
	Version    string    `json:"version,omitempty" doc:"For a WordPress update: the core version installed after it, when it could be read."`
	Message    string    `json:"message"`
	Step       string    `json:"step,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	Old        bool      `json:"old,omitempty" doc:"For a restore: of a backup of a website that is not on this server, which is not in this website's list."`
	// Before and BeforeFailed are for a restore that backs the website up
	// as it is first (Restore's first): that backup's id, or that it failed,
	// so nothing was restored and Step and Detail are that backup's.
	Before       string `json:"before,omitempty" doc:"For a restore a customer started, or of one file or folder: the backup of the website as it was, made just before it. Restoring it goes back to that."`
	BeforeFailed bool   `json:"before_failed,omitempty" doc:"For the same restores: the backup of the website as it was could not be made, so nothing was restored."`
	// An older panel's state file has no such key, and an older panel passes
	// over it when it reads this one's.
	Unchanged bool `json:"unchanged,omitempty" doc:"For a WordPress update that failed: nothing of the website was updated, so there is nothing to put back. Left out when something was, or may have been."`
}

// RestoreDrill is the server's last restore drill.
type RestoreDrill struct {
	AccountID    string    `json:"account_id"`
	Domain       string    `json:"domain"`
	Passed       bool      `json:"passed"`
	CheckedAt    time.Time `json:"checked_at"`
	Snapshot     string    `json:"snapshot,omitempty"`
	SnapshotTime time.Time `json:"snapshot_time,omitzero"`
	Files        uint64    `json:"files"`
	Subset       string    `json:"subset,omitempty"`
	Message      string    `json:"message"`
	Step         string    `json:"step,omitempty"`
	Detail       string    `json:"detail,omitempty"`
}

// BackupPrune is the last weekly prune.
type BackupPrune struct {
	At      time.Time `json:"at"`
	Passed  bool      `json:"passed"`
	Removed int       `json:"removed"`
	Message string    `json:"message"`
	Step    string    `json:"step,omitempty"`
	Detail  string    `json:"detail,omitempty"`
}

type siteState struct {
	LastBackup  *BackupResult `json:"last_backup,omitempty"`
	LastRestore *BackupResult `json:"last_restore,omitempty"`
	LastUpdate  *BackupResult `json:"last_update,omitempty"`
	// CustomerUpdates is when the backups before its customers' WordPress
	// updates of the last day were made (UpdateWordPress).
	CustomerUpdates []time.Time `json:"customer_updates,omitempty"`
	// Live is a test copy on its way over this website, until the website
	// is whole again, and LastLive the last one that ended (put_live.go).
	Live     *liveState  `json:"live,omitempty"`
	LastLive *LiveResult `json:"last_live,omitempty"`
	// Nightly is the night (YYYY-MM-DD, server time) whose scheduled backup
	// of this site has ended, whether it succeeded or not, and NightlyEnded
	// when: the next night starts with the site that waited longest.
	Nightly      string    `json:"nightly,omitempty"`
	NightlyEnded time.Time `json:"nightly_ended,omitzero"`
}

type state struct {
	Version int `json:"version"`
	// LastNightly is the last night whose every site's backup has ended,
	// or that found no backup storage set up: either way the night is done.
	LastNightly string `json:"last_nightly"`
	// LastNightlyRun is the last night that ran with backup storage set up
	// and ended for every site. A night without storage backs up nothing,
	// so it leaves this as it was.
	LastNightlyRun string `json:"last_nightly_run,omitempty"`
	// NightStarted is the last night RunDue began with backup storage set
	// up, and NightStartedAt the instant it began: the first time that
	// night the broker listed the sites. A night RunDue goes on with after
	// a restart keeps its first start.
	NightStarted   string    `json:"night_started,omitempty"`
	NightStartedAt time.Time `json:"night_started_at,omitzero"`
	// LastNightlyRunStartedAt is when LastNightlyRun's night began
	// (NightStartedAt, copied when that night ended). Zero in a state file
	// from a panel older than it.
	LastNightlyRunStartedAt time.Time `json:"last_nightly_run_started_at,omitzero"`
	// NoStorageNight is the last night that found no backup storage set
	// up, until backup storage is set up (SetTarget) or a night finds it
	// set up. Until then no night backs anything up.
	NoStorageNight string `json:"no_storage_night,omitempty"`
	// ServerCopyNight is the last night whose copy of the server's own
	// settings has ended, whether it succeeded or not.
	ServerCopyNight string      `json:"server_copy_night,omitempty"`
	ServerCopy      *ServerCopy `json:"server_copy,omitempty"`
	GoodServerCopy  *ServerCopy `json:"good_server_copy,omitempty"`
	// LockCheckNight is the last night that checked add-only storage,
	// LockCheckTries how often it did, and LockCheckAgain when it tries
	// once more, nil when it has its answer or has given up.
	LockCheckNight string     `json:"lock_check_night,omitempty"`
	LockCheckTries int        `json:"lock_check_tries,omitempty"`
	LockCheckAgain *time.Time `json:"lock_check_again,omitempty"`
	// LastPruneWeek and LastDrillWeek are the last weeks whose clean-up and
	// restore drill have ended, whether they succeeded or not. PruneStarts
	// and DrillStarts count how often a week began one: a run that was cut
	// off is begun again the next night, weeklyStarts times at most.
	LastPruneWeek string                `json:"last_prune_week"`
	LastDrillWeek string                `json:"last_drill_week"`
	PruneStarts   weekStarts            `json:"prune_starts,omitzero"`
	DrillStarts   weekStarts            `json:"drill_starts,omitzero"`
	DrillAfter    string                `json:"drill_after"`
	LastDrill     *RestoreDrill         `json:"last_drill,omitempty"`
	LastPrune     *BackupPrune          `json:"last_prune,omitempty"`
	Sites         map[string]*siteState `json:"sites"`
}

// weeklyStarts is how often a week begins its clean-up, and its restore
// drill, when each time the server or the panel stops in the middle. It is not
// every night, in case the work itself is what the server cannot bear.
const weeklyStarts = 3

// weekStarts counts the starts of one week's work.
type weekStarts struct {
	Week  string `json:"week"`
	Count int    `json:"count"`
}

func (w weekStarts) more(week string) bool { return w.Week != week || w.Count < weeklyStarts }

func (w weekStarts) next(week string) weekStarts {
	if w.Week != week {
		return weekStarts{week, 1}
	}
	return weekStarts{week, w.Count + 1}
}

// Site is what a site's Backups section shows besides its snapshots.
type Site struct {
	Running     *BackupJob    `json:"running"`
	LastBackup  *BackupResult `json:"last_backup"`
	LastRestore *BackupResult `json:"last_restore"`
	LastUpdate  *BackupResult `json:"last_update" doc:"The site's last WordPress update from the panel, with the backup taken just before it."`
	LastDrill   *RestoreDrill `json:"last_drill" doc:"The server's last restore drill when it was of this site, else null."`
}

// Server is what the Backup storage page shows besides the broker's status.
type Server struct {
	NightlyAt            string        `json:"nightly_at" doc:"When the nightly backup starts, HH:MM in the server's timezone."`
	Timezone             string        `json:"timezone"`
	LastNightlyStartedAt *time.Time    `json:"last_nightly_started_at" doc:"When the last nightly backup that ran with backup storage set up and ended began: the instant it first listed the websites, RFC 3339. Null before one has."`
	LastDrill            *RestoreDrill `json:"last_drill"`
	LastPrune            *BackupPrune  `json:"last_prune"`
	ServerCopies         ServerCopies  `json:"server_copies"`
}

var (
	// ErrBusy means the site already has a backup, restore or drill running.
	ErrBusy = errors.New("this site already has a backup job running")
	// ErrNoDatabase means a database restore found none of the site's
	// databases in the backup.
	ErrNoDatabase = errors.New("the backup holds none of this site's databases")
)

// Manager keeps the state file and the running jobs.
type Manager struct {
	broker Broker
	dbs    Databases
	// own packs the panel's state for a server copy (SetServerState).
	own  ServerState
	path string
	now  func() time.Time
	loc  *time.Location
	// siteLimit is SiteLimit; a test shortens it.
	siteLimit time.Duration
	// home asks for a website's home page (LoopbackChanged), and homeWait is
	// the gap between its tries after an update; SetHomeCheck replaces both.
	// shortcut: the web server is asked on 127.0.0.1:80, as the migration
	// check asks it (cmd/sifruno); a server listening on one other address
	// only gets "not compared" results until this comes from its config.
	home     HomeCheck
	homeWait time.Duration
	// leftOut says which accounts the nights leave out (LeaveOut).
	leftOut func(hostaccounts.Account) bool
	// ended is told how a backup or restore ended (EndedWith).
	ended func(context.Context, hostaccounts.Account, BackupResult)
	// liveWaits replaces the package's in a test, and turnWait is turnWait.
	liveWaits []time.Duration
	turnWait  time.Duration

	mu      sync.Mutex
	st      state
	running map[string]BackupJob
	jobs    sync.WaitGroup
}

// LeaveOut has the nightly backups leave out the accounts is names: the
// previews of pull requests, which hold nothing but a commit of a repository.
// It is set before the first night.
func (m *Manager) LeaveOut(is func(hostaccounts.Account) bool) { m.leftOut = is }

// EndedWith sets who is told how each backup and restore ended, the backup
// before a restore, an update or a test copy that goes live among them. ctx
// has the values of the request that asked for it, where that matters. It is
// set before the first job.
func (m *Manager) EndedWith(ended func(ctx context.Context, a hostaccounts.Account, r BackupResult)) {
	m.mu.Lock()
	m.ended = ended
	m.mu.Unlock()
}

// tell is called without the lock, when the result is saved.
func (m *Manager) tell(ctx context.Context, a hostaccounts.Account, r BackupResult) {
	m.mu.Lock()
	ended := m.ended
	m.mu.Unlock()
	if ended != nil {
		ended(context.WithoutCancel(ctx), a, r)
	}
}

// Open reads the state file (0600) or starts an empty one.
func Open(path string, broker Broker, dbs Databases) (*Manager, error) {
	if broker == nil || dbs == nil {
		return nil, errors.New("site backups need the broker and the database registry")
	}
	m := &Manager{broker: broker, dbs: dbs, path: path, now: time.Now, loc: time.Local, siteLimit: SiteLimit, turnWait: turnWait, home: LoopbackChanged("127.0.0.1:80", "127.0.0.1:443"), homeWait: 5 * time.Second, running: map[string]BackupJob{}, st: state{Version: 1, Sites: map[string]*siteState{}}}
	raw, err := os.ReadFile(path)
	if err == nil {
		var st state
		if json.Unmarshal(raw, &st) != nil || st.Version != 1 {
			return nil, errors.New("the site backup state file " + path + " cannot be read")
		}
		if st.Sites == nil {
			st.Sites = map[string]*siteState{}
		}
		// A state file from a panel older than LastNightlyRun: its last night
		// ran with backup storage if a site's backup ended that night (a
		// night without storage backs up none). Otherwise the panel does
		// not know, and takes no night as run yet.
		if st.LastNightlyRun == "" && st.LastNightly != "" {
			for _, s := range st.Sites {
				if s != nil && s.Nightly == st.LastNightly {
					st.LastNightlyRun = st.LastNightly
					break
				}
			}
		}
		m.st = st
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, nil
}

// save writes the state beside itself and renames it into place. The
// caller holds mu.
func (m *Manager) save() error {
	raw, err := json.Marshal(m.st)
	if err != nil {
		return err
	}
	tmp := m.path + ".new"
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// Status is the broker's backup status: its key, readiness and target.
func (m *Manager) Status(ctx context.Context) (hostaccounts.BackupStatus, error) {
	return m.broker.BackupStatus(ctx)
}

// SetTarget points backups at an SFTP storage server. Once it is set up
// the next night backs up the sites, so they wait for it again
// (WaitsFirstNightly).
func (m *Manager) SetTarget(ctx context.Context, in hostaccounts.BackupTargetInput, actor string) (hostaccounts.BackupTargetResult, error) {
	before := m.target(ctx)
	res, err := m.broker.SetBackupTarget(ctx, in, actor)
	if err == nil {
		m.storageSetUp(res.Initialized || !samePlace(before, res.Status.Target))
	}
	return res, err
}

// target is where backups go now, nil when backup storage is not set up or
// the broker does not say.
func (m *Manager) target(ctx context.Context) *hostaccounts.BackupTarget {
	status, err := m.broker.BackupStatus(ctx)
	if err != nil {
		return nil
	}
	return status.Target
}

// samePlace is whether two targets are one storage folder. A changed host
// key does not make it another one.
func samePlace(a, b *hostaccounts.BackupTarget) bool {
	return a != nil && b != nil && a.Host == b.Host && a.Port == b.Port && a.User == b.User && a.Path == b.Path
}

// storageSetUp ends the wait of a night that found no backup storage. In
// other storage than before the copies of the server's own settings made so
// far are not there: the page then says there is none yet, and the next
// night makes one.
func (m *Manager) storageSetUp(other bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.NoStorageNight = ""
	if other {
		m.st.ServerCopy, m.st.GoodServerCopy, m.st.ServerCopyNight = nil, nil, ""
	}
	_ = m.save()
}

// ShowPassword reads the repository password again. The broker gives it
// only until the admin confirms it is saved; the panel keeps no copy.
func (m *Manager) ShowPassword(ctx context.Context, actor string) (hostaccounts.BackupPassword, error) {
	return m.broker.ShowBackupPassword(ctx, hostaccounts.BackupPasswordInput{Reason: "Shown again on the Backup storage page"}, actor)
}

// ConfirmPasswordSaved records that the admin saved the repository
// password; the broker does not give it again.
func (m *Manager) ConfirmPasswordSaved(ctx context.Context, actor string) (hostaccounts.BackupStatus, error) {
	return m.broker.ConfirmBackupPassword(ctx, hostaccounts.BackupPasswordInput{Reason: "Confirmed saved on the Backup storage page"}, actor)
}

// Snapshots lists one site's backups, newest first.
func (m *Manager) Snapshots(ctx context.Context, id string) ([]hostaccounts.Snapshot, error) {
	list, err := m.broker.ListBackups(ctx, id)
	if err == nil {
		m.backupSeen(ctx, id, list)
	}
	return list, err
}

// Schedule names when the nightly backup runs, and the server's timezone.
func (m *Manager) Schedule() (string, string) {
	return twoDigits(NightlyHour) + ":" + twoDigits(NightlyMinute), hostaccounts.ZoneName(m.loc, m.now())
}

// Server returns the server-wide results.
func (m *Manager) Server() Server {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, zone := m.Schedule()
	return Server{NightlyAt: at, Timezone: zone, LastNightlyStartedAt: m.lastNightlyStart(), LastDrill: m.st.LastDrill, LastPrune: m.st.LastPrune, ServerCopies: m.serverCopies()}
}

// lastNightlyStart is when the last night that ran with backup storage set
// up and ended (LastNightlyRun) began, in UTC: the instant RunDue first
// listed the sites that night. That is not always the nightly time on the
// night's date: RunDue starts at the first minute it finds the clock at or
// past it, which on the nights the clocks change is another instant, and
// later when the panel was not running then. A state file from a panel
// older than LastNightlyRunStartedAt has no instant, so it says the nightly
// time on the night's date. Nil before such a night has ended. The caller
// holds mu.
func (m *Manager) lastNightlyStart() *time.Time {
	if m.st.LastNightlyRun == "" {
		return nil
	}
	if !m.st.LastNightlyRunStartedAt.IsZero() {
		began := m.st.LastNightlyRunStartedAt.UTC()
		return &began
	}
	day, err := time.ParseInLocation("2006-01-02", m.st.LastNightlyRun, m.loc)
	if err != nil {
		return nil
	}
	began := time.Date(day.Year(), day.Month(), day.Day(), NightlyHour, NightlyMinute, 0, 0, m.loc).UTC()
	return &began
}

// WaitsFirstNightly says whether a site waits for its first nightly
// backup: the nightly backup takes it (TakesNightly), no backup of it has
// ended (a nightly one or Back up now, succeeded or failed), the last night
// did not find backup storage missing (NoStorageNight), and the nights are
// not late (nightlyLate). now is the time to judge it at.
//
// Why that is enough: a night ends only once every site in its last
// listing has a backup that ended (RunDue), so a site the nightly backup
// takes with no backup that ended was not in the listing of the last night
// that ended. It was made, or became one the nightly backup takes, since
// then, and the next night takes it. That holds only while the nights back
// sites up and end: a night without backup storage ends having listed none,
// and when the nights have stopped ending the panel cannot say a night will
// take the site. Then it does not wait, and the panel says it has no backup
// yet.
func (m *Manager) WaitsFirstNightly(a hostaccounts.Account, now time.Time) bool {
	if !TakesNightly(a) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.st.Sites[a.ID]; s != nil && s.LastBackup != nil {
		return false
	}
	return m.st.NoStorageNight == "" && !m.nightlyLate(now)
}

// nightlyLate says whether the nights are late at now: neither the night
// due last (the night of the most recent NightlyHour:NightlyMinute that
// has passed, on the server's clock, as RunDue counts it) nor the one
// before it has ended (LastNightly; a night that found no backup storage
// ends too). The one before still counts because a long night may run
// until the next one is due. A panel on which no night has ended yet
// (LastNightly empty) is not late: its first night is still to come. The
// caller holds mu.
func (m *Manager) nightlyLate(now time.Time) bool {
	if m.st.LastNightly == "" {
		return false
	}
	local := now.In(m.loc)
	// Noon of the day, so stepping back a day is not thrown off by a clock
	// change.
	due := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, m.loc)
	if local.Hour()*60+local.Minute() < NightlyHour*60+NightlyMinute {
		due = due.AddDate(0, 0, -1)
	}
	return m.st.LastNightly < due.AddDate(0, 0, -1).Format("2006-01-02")
}

// Site returns one site's running job and last results.
func (m *Manager) Site(id string) Site {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Site{LastDrill: m.st.LastDrill}
	if r, ok := m.running[id]; ok {
		out.Running = &r
	}
	if s := m.st.Sites[id]; s != nil {
		out.LastBackup, out.LastRestore, out.LastUpdate = s.LastBackup, s.LastRestore, s.LastUpdate
	}
	return out
}

// begin marks the site busy, or answers ErrBusy.
func (m *Manager) begin(id, kind, actor string) (BackupJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.running[id]; busy {
		return BackupJob{}, ErrBusy
	}
	r := BackupJob{Kind: kind, StartedAt: m.now().UTC(), Actor: actor}
	m.running[id] = r
	return r, nil
}

func (m *Manager) end(id string, record func(*state)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.running, id)
	if record != nil {
		record(&m.st)
		_ = m.save()
	}
}

func (m *Manager) site(st *state, id string) *siteState {
	if st.Sites[id] == nil {
		st.Sites[id] = &siteState{}
	}
	return st.Sites[id]
}

// siteDatabases names the site's databases from the registry, keeping only
// entries recorded for that owner.
func (m *Manager) siteDatabases(ctx context.Context, owner string) ([]string, error) {
	items, err := m.dbs.ListDatabases(ctx, owner)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, d := range items {
		if d.Owner == owner && strings.HasPrefix(d.Name, owner+"_") {
			names = append(names, d.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// A backup, a restore and the other work with the backup storage run one at a
// time on the server, and a test copy that is put live has that turn for hours.
// The broker answers a job that has to wait longer than a minute that it did not
// begin (step "wait"), and the job asks again every turnWait, for turnFor.
const (
	turnWait = 30 * time.Second
	turnFor  = 12 * time.Hour
)

// putOff: the broker had no turn for it, and nothing was begun.
func putOff(err error) bool {
	var failed *hostaccounts.BackupError
	return errors.As(err, &failed) && failed.Step == "wait"
}

// inTurn runs one job's request once it is its turn. The jobs that run by
// themselves do not wait here: they are due again with the next check.
func (m *Manager) inTurn(ctx context.Context, run func() error) error {
	for end := time.Now().Add(turnFor); ; {
		err := run()
		if !putOff(err) || time.Now().After(end) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(m.turnWait):
		}
	}
}

// runBackup runs one site's backup in its turn and answers its result,
// unrecorded. The caller has marked the site busy.
func (m *Manager) runBackup(ctx context.Context, a hostaccounts.Account, actor, reason string, started BackupJob) BackupResult {
	var result BackupResult
	_ = m.inTurn(ctx, func() (err error) {
		result, err = m.tryBackup(ctx, a, actor, reason, started)
		return err
	})
	return result
}

// tryBackup is runBackup that does not wait for its turn.
func (m *Manager) tryBackup(ctx context.Context, a hostaccounts.Account, actor, reason string, started BackupJob) (BackupResult, error) {
	result := BackupResult{Kind: "backup", StartedAt: started.StartedAt, Actor: actor}
	dbs, err := m.siteDatabases(ctx, a.Username)
	var snap hostaccounts.Snapshot
	if err == nil {
		snap, err = m.broker.BackupAccount(ctx, a.ID, hostaccounts.BackupInput{Databases: dbs, Reason: reason}, actor)
	} else {
		err = &registryError{err}
	}
	result.FinishedAt = m.now().UTC()
	if err != nil {
		result.Status = "failed"
		result.Message, result.Step, result.Detail = Explain(err, m.kindThere("backup"))
	} else {
		result.Status, result.Snapshot = "succeeded", snap.ID
		result.Message = "The site and its databases were backed up."
	}
	return result, err
}

// BackUpNow starts a backup of one site in the background. It does not stop
// with ctx.
func (m *Manager) BackUpNow(ctx context.Context, a hostaccounts.Account, actor string) (BackupJob, error) {
	started, err := m.begin(a.ID, "backup", actor)
	if err != nil {
		return BackupJob{}, err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		result := m.runBackup(context.Background(), a, actor, "Back up now on the website's page", started)
		m.end(a.ID, func(st *state) { m.site(st, a.ID).LastBackup = &result })
		m.tell(ctx, a, result)
	}()
	return started, nil
}

// Restore starts a restore of one site from one of its snapshots: what is
// files, database or both. A database restore names the snapshot's
// databases that are still the site's. With first, the site is backed up as
// it is before anything is restored, and nothing is restored when that
// backup fails: a customer restores with nobody beside it to ask whether it
// is the right backup, so there is always a way back. A website that is closed,
// half filled from its test copy, is no way back to anything: it is restored
// without.
func (m *Manager) Restore(ctx context.Context, a hostaccounts.Account, snap hostaccounts.Snapshot, what, actor string, first bool) (BackupJob, error) {
	in := hostaccounts.RestoreInput{ExpectedRevision: a.Revision, Snapshot: snap.ID, Files: what == "files" || what == "both", Databases: []string{}, Reason: "Restored on the website's page"}
	if what == "database" || what == "both" {
		own, err := m.siteDatabases(ctx, a.Username)
		if err != nil {
			return BackupJob{}, &registryError{err}
		}
		for _, db := range snap.Databases {
			if slices.Contains(own, db) {
				in.Databases = append(in.Databases, db)
			}
		}
		if len(in.Databases) == 0 {
			return BackupJob{}, ErrNoDatabase
		}
	}
	return m.startRestore(a, BackupResult{Snapshot: snap.ID, What: what}, actor, first, func() (string, error) {
		_, err := m.broker.RestoreAccount(context.Background(), a.ID, in, actor)
		return restoredMessage(what), err
	})
}

// BackupFiles lists one folder of one of a site's backups.
func (m *Manager) BackupFiles(ctx context.Context, id string, in hostaccounts.BackupFilesInput) (hostaccounts.BackupFiles, error) {
	files, ok := m.broker.(hostaccounts.BackupFilesService)
	if !ok {
		return hostaccounts.BackupFiles{}, hostaccounts.ErrUnavailable
	}
	return files.ListBackupFiles(ctx, id, in)
}

// RestoreFile starts a restore of one file or folder from one of the
// site's snapshots. In its old place it replaces what is there, so the
// site is backed up as it is first, whoever asks; as a copy, under the
// name copyAs, it replaces nothing.
func (m *Manager) RestoreFile(a hostaccounts.Account, snapshot, path, copyAs, actor string) (BackupJob, error) {
	files, ok := m.broker.(hostaccounts.BackupFilesService)
	if !ok {
		return BackupJob{}, hostaccounts.ErrUnavailable
	}
	in := hostaccounts.RestoreFileInput{ExpectedRevision: a.Revision, Snapshot: snapshot, Path: path, CopyAs: copyAs, Reason: "One file or folder restored on the website's page"}
	return m.startRestore(a, BackupResult{Snapshot: snapshot, What: "item", Path: path, CopyAs: copyAs}, actor, copyAs == "", func() (string, error) {
		got, err := files.RestoreBackupFile(context.Background(), a.ID, in, actor)
		return restoredItemMessage(got), err
	})
}

// startRestore runs one restore in the background and records its result.
// run restores, and says what was done.
func (m *Manager) startRestore(a hostaccounts.Account, result BackupResult, actor string, first bool, run func() (string, error)) (BackupJob, error) {
	started, err := m.begin(a.ID, "restore", actor)
	if err != nil {
		return BackupJob{}, err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		result.Kind, result.StartedAt, result.Actor = "restore", started.StartedAt, actor
		var before *BackupResult
		record := func() {
			result.FinishedAt = m.now().UTC()
			live := m.liveAfterRestore(context.Background(), a.ID, result)
			m.end(a.ID, func(st *state) {
				s := m.site(st, a.ID)
				s.LastRestore = &result
				live(s)
				if before != nil {
					s.LastBackup = before
				}
			})
			if before != nil {
				m.tell(context.Background(), a, *before)
			}
			m.tell(context.Background(), a, result)
		}
		if first {
			made := m.runBackup(context.Background(), a, actor, "Backup before a restore", started)
			if made.Step != "closed" {
				before = &made
			}
			if before != nil && made.Status != "succeeded" {
				result.Status, result.BeforeFailed = "failed", true
				result.Message, result.Step, result.Detail = beforeRestoreFailed+made.Message, made.Step, made.Detail
				record()
				return
			}
			result.Before = made.Snapshot
		}
		var done string
		err := m.inTurn(context.Background(), func() (err error) {
			done, err = run()
			return err
		})
		if err != nil {
			result.Status = "failed"
			result.Message, result.Step, result.Detail = Explain(err, m.kindThere("restore"))
			if words := itemStopped(&result); words != "" {
				result.Message = words + " Open Technical details for what stopped it."
			}
		} else {
			result.Status, result.Message = "succeeded", done
			if before != nil {
				result.Message += " " + restoredBefore
			}
		}
		record()
	}()
	return started, nil
}

// What a restore with a backup first adds: to a failure of that backup,
// before its own words, and to a restore that worked.
const (
	beforeRestoreFailed = "Nothing was restored, because the backup of the website as it is now, which is made first, failed. "
	restoredBefore      = "The website as it was just before is kept as a backup. Restoring that one puts back what this restore replaced; files and tables this restore added stay."
)

func restoredMessage(what string) string {
	switch what {
	case "files":
		return "The site's files were restored from the backup. Files added since the backup were kept."
	case "database":
		return "The site's database was restored from the backup."
	default:
		return "The site's files and database were restored from the backup. Files added since the backup were kept."
	}
}

func restoredItemMessage(got hostaccounts.RestoreFileResult) string {
	name := got.Path[strings.LastIndex(got.Path, "/")+1:]
	switch {
	case got.CopyAs != "":
		return "The " + got.Type + " " + name + " was restored from the backup as a copy named " + got.CopyAs + ", beside where it was. Nothing was replaced."
	case got.Type == "folder":
		return "The folder " + name + " was put back as it was in the backup. Files added to it since the backup were kept."
	}
	return "The file " + name + " was put back as it was in the backup."
}

// drill runs one site's restore drill and records it as the server's last. The
// weekly one does not wait for its turn: it answers false when it had none, or
// when the panel stopped in the middle of it, and records nothing.
func (m *Manager) drill(ctx context.Context, a hostaccounts.Account, actor, reason string, weekly bool) bool {
	d := RestoreDrill{AccountID: a.ID, Domain: a.Domain}
	var got hostaccounts.DrillResult
	run := func() (err error) {
		got, err = m.broker.DrillAccount(ctx, a.ID, hostaccounts.DrillInput{Reason: reason}, actor)
		return err
	}
	var err error
	if weekly {
		err = run()
	} else {
		err = m.inTurn(ctx, run)
	}
	switch {
	case weekly && (putOff(err) || err != nil && errors.Is(ctx.Err(), context.Canceled)):
		m.end(a.ID, nil)
		return false
	case err != nil:
		d.CheckedAt = m.now().UTC()
		d.Message, d.Step, d.Detail = Explain(err, m.kindThere("drill"))
	case got.Passed:
		d.Passed, d.CheckedAt, d.Snapshot, d.SnapshotTime, d.Files, d.Subset = true, got.CheckedAt, got.Snapshot, got.SnapshotTime, got.Files, got.Subset
		d.Message = "The latest backup restored completely and matched its file list, and the checked part of the stored data was sound."
	default:
		d.CheckedAt, d.Snapshot, d.SnapshotTime, d.Subset = got.CheckedAt, got.Snapshot, got.SnapshotTime, got.Subset
		d.Message, d.Step, d.Detail = Explain(&hostaccounts.BackupError{Step: got.Step, Detail: got.Detail}, m.kindThere("drill"))
	}
	m.end(a.ID, func(st *state) { st.LastDrill = &d })
	return true
}

// DrillNow starts a restore drill of one site in the background.
func (m *Manager) DrillNow(a hostaccounts.Account, actor string) (BackupJob, error) {
	started, err := m.begin(a.ID, "drill", actor)
	if err != nil {
		return BackupJob{}, err
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		m.drill(context.Background(), a, actor, "Restore drill on the website's page", false)
	}()
	return started, nil
}

// Wait waits for the jobs started so far.
func (m *Manager) Wait() { m.jobs.Wait() }

// Run checks once a minute whether the nightly or weekly work is due, and how the
// websites are that a test copy left half done. A night takes hours, so it has
// its own clock.
func (m *Manager) Run(ctx context.Context) {
	go everyMinute(ctx, func() { m.LiveDue(ctx, m.now()) })
	everyMinute(ctx, func() { m.RunDue(ctx, m.now()) })
}

func everyMinute(ctx context.Context, run func()) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		run()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func isoWeek(t time.Time) string {
	year, week := t.ISOWeek()
	return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006") + "-W" + twoDigits(week)
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

// TakesNightly says whether the nightly backup takes an account: an active
// or suspended one with a site, which the account service reports with its
// PHP version. One that needs a check (recovery_required) waits for it.
func TakesNightly(a hostaccounts.Account) bool {
	return a.Web.PHPVersion != "" && (a.State == "active" || a.State == "suspended")
}

// liveSites are the accounts the nightly backup takes, in ID order.
func liveSites(accounts []hostaccounts.Account) []hostaccounts.Account {
	out := []hostaccounts.Account{}
	for _, a := range accounts {
		if TakesNightly(a) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// nightlyOrder leaves out the sites whose backup tonight has ended and puts
// the rest in the order their last scheduled backup ended, never first and
// then oldest first, so a site a long or interrupted night did not reach
// goes first the next time.
func (m *Manager) nightlyOrder(sites []hostaccounts.Account, night string) []hostaccounts.Account {
	m.mu.Lock()
	defer m.mu.Unlock()
	ended := map[string]time.Time{}
	out := []hostaccounts.Account{}
	for _, a := range sites {
		s := m.st.Sites[a.ID]
		if s != nil && s.Nightly == night {
			continue
		}
		if s != nil {
			ended[a.ID] = s.NightlyEnded
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := ended[out[i].ID], ended[out[j].ID]; !a.Equal(b) {
			return a.Before(b)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// RunDue runs the nightly backups once a day after 02:30 server time, the
// copy of the server's own settings first, then,
// once per ISO week, the prune and a drill of the next site in turn. On
// add-only storage the night first has the lock checked, and nothing is
// pruned. A prune or drill that the server or the panel cut off runs again the
// next night. A site
// counts as done for the night when its backup has ended, failed or not,
// and the night when every site has: a panel restarted mid-run goes on with
// the sites not yet done. While a long restore, or a test copy on its way live,
// has the server's turn, nothing is recorded, and the next minute goes on. Each site has SiteLimit, so one that hangs does
// not hold up the rest. Nothing runs until backup storage is set up.
func (m *Manager) RunDue(ctx context.Context, now time.Time) {
	local := now.In(m.loc)
	today := local.Format("2006-01-02")
	m.mu.Lock()
	due := local.Hour()*60+local.Minute() >= NightlyHour*60+NightlyMinute && m.st.LastNightly != today
	m.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if !due {
		if m.lockCheckWaits(now, today) {
			m.nightlyLockCheck(ctx, m.target(ctx), now, today)
		}
		return
	}
	status, err := m.broker.BackupStatus(ctx)
	if err != nil {
		return // the broker did not answer: try again next minute
	}
	if !status.Configured {
		// Nothing to back up to: the night counts as done, so the broker
		// is asked once a day, not once a minute.
		m.mu.Lock()
		m.st.LastNightly, m.st.NoStorageNight = today, today
		_ = m.save()
		m.mu.Unlock()
		return
	}
	accounts, err := m.broker.List(ctx)
	if err != nil {
		return
	}
	// The night begins with its first listing: kept, so the Backup storage
	// page can say when it began once it ends (lastNightlyStart). Backup
	// storage is set up now, whatever an earlier night found.
	m.mu.Lock()
	if m.st.NightStarted != today || m.st.NoStorageNight != "" {
		if m.st.NightStarted != today {
			m.st.NightStarted, m.st.NightStartedAt = today, now.UTC()
		}
		m.st.NoStorageNight = ""
		_ = m.save()
	}
	m.mu.Unlock()
	m.nightlyLockCheck(ctx, status.Target, now, today)
	if !m.nightlyServerCopy(ctx, today) {
		return
	}
	sites := liveSites(accounts)
	if m.leftOut != nil {
		sites = slices.DeleteFunc(sites, m.leftOut)
	}
	for _, a := range m.nightlyOrder(sites, today) {
		if ctx.Err() != nil {
			return
		}
		started, err := m.begin(a.ID, "backup", "scheduler")
		if err != nil {
			continue // a job a person started is running: tried again next minute
		}
		site, cancel := context.WithTimeout(ctx, m.siteLimit)
		result, err := m.tryBackup(site, a, "scheduler", "Nightly backup", started)
		cancel()
		if putOff(err) {
			m.end(a.ID, nil)
			return
		}
		m.end(a.ID, func(st *state) { m.site(st, a.ID).LastBackup = &result })
		if ctx.Err() != nil {
			// The panel is stopping: this backup did not end here, so the
			// site is tried again when the panel is back.
			return
		}
		m.tell(ctx, a, result)
		m.mu.Lock()
		s := m.site(&m.st, a.ID)
		s.Nightly, s.NightlyEnded = today, m.now().UTC()
		_ = m.save()
		m.mu.Unlock()
	}
	m.mu.Lock()
	for _, a := range sites {
		if s := m.st.Sites[a.ID]; s == nil || s.Nightly != today {
			m.mu.Unlock()
			return // a site is still to do
		}
	}
	m.st.LastNightly, m.st.LastNightlyRun, m.st.LastNightlyRunStartedAt = today, today, m.st.NightStartedAt
	_ = m.save()
	m.mu.Unlock()
	week := isoWeek(local)
	// On add-only storage this server removes nothing: the clean-up runs on
	// the storage server. The week stays open, so that the first night on
	// other storage cleans up there. The storage may have been changed since
	// the night began.
	t := m.target(ctx)
	addOnly := t != nil && t.AppendOnly
	m.mu.Lock()
	prune, starts := m.st.LastPruneWeek != week && !addOnly && m.st.PruneStarts.more(week), m.st.PruneStarts
	if prune {
		m.st.PruneStarts = starts.next(week)
		_ = m.save()
	}
	m.mu.Unlock()
	if prune {
		p := BackupPrune{}
		got, err := m.broker.PruneBackups(ctx, hostaccounts.PruneInput{Reason: "Weekly prune: keep all of the last 7 days, 7 daily and 4 weekly"}, "scheduler")
		if err != nil && ctx.Err() != nil {
			// The panel is stopping: this clean-up did not end here, so the
			// next night begins it again.
			return
		}
		if putOff(err) {
			// The next night does it, and the drill with it.
			m.mu.Lock()
			m.st.PruneStarts = starts
			_ = m.save()
			m.mu.Unlock()
			return
		}
		p.At = m.now().UTC()
		if err != nil {
			p.Message, p.Step, p.Detail = Explain(err, "prune")
		} else {
			p.Passed, p.Removed = true, got.Removed
			p.Message = "Old backups were removed. Every one from the last 7 days is kept, and 4 weekly ones."
		}
		m.mu.Lock()
		m.st.LastPrune, m.st.LastPruneWeek = &p, week
		_ = m.save()
		m.mu.Unlock()
	}
	if ctx.Err() != nil {
		return // the panel is stopping: the drill waits for the next night
	}
	// DrillAfter moves on with the start: after a drill that was cut off the
	// next night takes the next site, so one site whose restore stops the
	// server does not keep the others from their turn.
	m.mu.Lock()
	drill, starts, after := m.st.LastDrillWeek != week && len(sites) > 0 && m.st.DrillStarts.more(week), m.st.DrillStarts, m.st.DrillAfter
	var next hostaccounts.Account
	if drill {
		next = sites[0]
		for _, a := range sites {
			if a.ID > m.st.DrillAfter {
				next = a
				break
			}
		}
	}
	m.mu.Unlock()
	if !drill {
		return
	}
	if _, err := m.begin(next.ID, "drill", "scheduler"); err != nil {
		return // a job a person started is running: the next night does it
	}
	m.mu.Lock()
	m.st.DrillStarts, m.st.DrillAfter = starts.next(week), next.ID
	_ = m.save()
	m.mu.Unlock()
	site, cancel := context.WithTimeout(ctx, m.siteLimit)
	ran := m.drill(site, next, "scheduler", "Weekly restore drill", true)
	cancel()
	m.mu.Lock()
	switch {
	case ran:
		m.st.LastDrillWeek = week
	case ctx.Err() == nil:
		m.st.DrillStarts, m.st.DrillAfter = starts, after
	}
	_ = m.save()
	m.mu.Unlock()
}

// StatePath is where the panel keeps the state file.
func StatePath(stateDir string) string { return filepath.Join(stateDir, "site-backups.json") }
