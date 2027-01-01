package hostaccounts

import (
	"context"
	"io"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
)

// Export: the way back (docs/migration-design.md, Export). The broker
// writes one website's account as a cPanel account backup,
// cpmove-USER.tar.gz, with cpmove.Write, into a root-only folder of its
// own, and serves it to the panel once. The file holds the home, each
// database the panel names (dumped as the site's user through a temporary
// MariaDB user that may only read it), those databases' users with their
// password hashes and grants, the scheduled jobs, the domain and its
// aliases, the PHP version and, only when the person asks, the certificate
// with its private key.
//
// An export changes no account and no tenant file, so like a backup it is
// not written to the accounts' operation journal; its own record in the
// broker's database names it before anything is made (who asked, why, the
// staging folder), so a broker stopped half way removes what it left at
// start. The file is removed once the panel has passed all of it on, or
// after 24 hours.
const (
	// exportTimeout bounds one export: dumps, files and compression.
	exportTimeout = 2 * time.Hour
	// exportLifetime is how long a finished file waits for its download.
	exportLifetime = 24 * time.Hour
	// maxExportBytes bounds the file to what a move into Sifruno takes back
	// (maxArchiveBytes), so an export can always come home again.
	maxExportBytes = maxArchiveBytes
	// exportDownloadTimeout bounds one download of the file.
	exportDownloadTimeout = 2 * time.Hour
	// dumpPrivileges are what a table-and-rows dump with
	// --single-transaction reads with: nothing that changes the database.
	dumpPrivileges = "SELECT, LOCK TABLES"
	// maxExportUsers bounds the database users read for one export.
	maxExportUsers = 64
)

// nativeHashPattern is a mysql_native_password hash: "*" and 40 hex digits.
var nativeHashPattern = regexp.MustCompile(`^\*[0-9A-F]{40}$`)

// exportBucket holds each account's export record, keyed by account ID.
var exportBucket = []byte("hostbroker-export-v1")

// ExportInput asks for one website's backup file. Databases are the site's
// own (the panel's registry names them, as for a backup); IncludeKey puts
// the certificate and its private key into the file.
type ExportInput struct {
	Databases  []string `json:"databases"`
	IncludeKey bool     `json:"include_key"`
	Reason     string   `json:"reason"`
}

// ExportDeleteInput removes a finished file.
type ExportDeleteInput struct {
	Reason string `json:"reason"`
}

// Export states.
const (
	ExportNone    = "none"
	ExportRunning = "running"
	ExportReady   = "ready"
)

// Export steps while one runs.
const (
	ExportStepDatabases = "databases"
	ExportStepFiles     = "files"
)

// ExportStatus is an account's export: none, one running (its step and the
// bytes written so far) or a finished file waiting for its download.
type ExportStatus struct {
	AccountID string `json:"account_id"`
	State     string `json:"state"`
	Step      string `json:"step,omitempty"`
	// Bytes is what is written so far while one runs, and the file's size
	// once it is ready.
	Bytes       int64     `json:"bytes"`
	Name        string    `json:"name,omitempty"`
	Databases   []string  `json:"databases"`
	Certificate bool      `json:"certificate"`
	StartedAt   time.Time `json:"started_at,omitzero"`
	ExpiresAt   time.Time `json:"expires_at,omitzero"`
}

// ExportService is implemented by the client; the broker serves it from
// its store.
type ExportService interface {
	ExportAccount(ctx context.Context, id string, in ExportInput, actor string) (ExportStatus, error)
	ExportStatus(ctx context.Context, id string) (ExportStatus, error)
	// ExportFile opens the finished file; the caller closes it.
	ExportFile(ctx context.Context, id string) (ExportStatus, io.ReadCloser, error)
	DeleteExport(ctx context.Context, id string, in ExportDeleteInput, actor string) (ExportStatus, error)
}

// exportRecord is an export as the broker's database keeps it. A running
// record found at start belongs to a broker that stopped half way.
type exportRecord struct {
	Op          string    `json:"op"`
	State       string    `json:"state"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	Databases   []string  `json:"databases"`
	Certificate bool      `json:"certificate"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	StartedAt   time.Time `json:"started_at"`
	ExpiresAt   time.Time `json:"expires_at,omitzero"`
}

func (e exportRecord) valid() bool {
	if !idPattern.MatchString(e.Op) || (e.State != ExportRunning && e.State != ExportReady) || len(e.Databases) > maxBackupDatabases || e.Size < 0 || e.Size > maxExportBytes || !validText(e.Actor, 120) || !validText(e.Reason, 500) {
		return false
	}
	for _, db := range e.Databases {
		if !validDatabaseName(db) {
			return false
		}
	}
	return exportNamePattern.MatchString(e.Name) && (e.State == ExportRunning || !e.ExpiresAt.IsZero())
}

// exportNamePattern is exportName's form for an account's user name.
var exportNamePattern = regexp.MustCompile(`^cpmove-[a-z][a-z0-9_]{2,31}\.tar\.gz$`)

// exportJob is what one export writes.
type exportJob struct {
	Record    record
	Databases []string
	// Others are the other accounts' user names: a database user inside
	// another account's prefix is not this account's.
	Others     []string
	Cron       []CronJob
	Aliases    []string
	IncludeKey bool
	Now        time.Time
}

// exportProgress is a running export's step and the bytes written so far.
type exportProgress struct {
	mu    sync.Mutex
	step  string
	bytes int64
}

// set starts a step; its bytes count from zero.
func (p *exportProgress) set(step string) {
	p.mu.Lock()
	p.step, p.bytes = step, 0
	p.mu.Unlock()
}

func (p *exportProgress) add(n int64) {
	p.mu.Lock()
	p.bytes += n
	p.mu.Unlock()
}

func (p *exportProgress) read() (string, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.step, p.bytes
}

// exportEngine writes and serves export files. The Linux engine is the
// real one; tests use a fake.
type exportEngine interface {
	// Dumps dumps each database as the site's user through the
	// leftover's temporary MariaDB users, into the account's fresh export
	// folder, and reads the database users that go into the file. The
	// caller holds backupMu and has recorded the leftover.
	Dumps(ctx context.Context, job exportJob, l backupLeftover, p *exportProgress) ([]cpsource.DatabaseUser, error)
	// Archive writes the file from the home, the dumps and the rest of the
	// job, removes the dumps, and answers the file's size and whether a
	// certificate went in.
	Archive(ctx context.Context, job exportJob, users []cpsource.DatabaseUser, p *exportProgress) (size int64, certificate bool, err error)
	// Open opens the account's finished file.
	Open(id, name string) (io.ReadCloser, int64, error)
	// Remove removes the account's export folder; it is safe to repeat.
	Remove(id string) error
	// Folders lists the account folders there are.
	Folders() ([]string, error)
}

func validExportInput(in ExportInput, actor string) bool {
	return validText(in.Reason, 500) && validText(actor, 120) && len(in.Databases) <= maxBackupDatabases
}

// exportUsersSQL lists the account's database users at localhost with their
// authentication, then each one's grants on single databases, as tab
// separated rows: "user", name, plugin, hash; "grant", name, database as
// mysql.db stores it, then Y or N for each of exportPrivileges.
func exportUsersSQL(username string) string {
	like := sqlString(strings.ReplaceAll(username, "_", `\_`) + `\_%`)
	cols := make([]string, len(exportPrivileges))
	for i, p := range exportPrivileges {
		cols[i] = p.column
	}
	return "SELECT 'user', User, plugin, authentication_string FROM mysql.user WHERE Host='localhost' AND User LIKE " + like + " ORDER BY User;\n" +
		"SELECT 'grant', User, Db, " + strings.Join(cols, ", ") + " FROM mysql.db WHERE Host='localhost' AND User LIKE " + like + " ORDER BY User, Db;\n"
}

// exportPrivileges are the database-level privileges a cPanel backup's
// mysql.sql names (cpmove's list), with mysql.db's column for each.
var exportPrivileges = []struct{ column, name string }{
	{"Select_priv", "SELECT"}, {"Insert_priv", "INSERT"}, {"Update_priv", "UPDATE"}, {"Delete_priv", "DELETE"},
	{"Create_priv", "CREATE"}, {"Drop_priv", "DROP"}, {"References_priv", "REFERENCES"}, {"Index_priv", "INDEX"},
	{"Alter_priv", "ALTER"}, {"Create_tmp_table_priv", "CREATE TEMPORARY TABLES"}, {"Lock_tables_priv", "LOCK TABLES"},
	{"Create_view_priv", "CREATE VIEW"}, {"Show_view_priv", "SHOW VIEW"}, {"Create_routine_priv", "CREATE ROUTINE"},
	{"Alter_routine_priv", "ALTER ROUTINE"}, {"Execute_priv", "EXECUTE"}, {"Event_priv", "EVENT"}, {"Trigger_priv", "TRIGGER"},
}

// parseExportUsers reads exportUsersSQL's rows into the users that go into
// the file: the account's own (its prefix, not inside another account's),
// each with its mysql_native_password hash when it has one, and its grants
// on the exported databases only. Every other row is left out.
func parseExportUsers(out []byte, username string, others, dbs []string) ([]cpsource.DatabaseUser, bool) {
	ownName := func(name string) bool {
		_, ok := accountDatabases([]string{name}, username, others)
		return ok
	}
	users := map[string]*cpsource.DatabaseUser{}
	var order []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		switch {
		case f[0] == "user" && len(f) == 4:
			if !ownName(f[1]) || users[f[1]] != nil {
				continue
			}
			if len(users) >= maxExportUsers {
				return nil, false
			}
			u := &cpsource.DatabaseUser{Name: f[1], Grants: []cpsource.Grant{}}
			if (f[2] == "mysql_native_password" || f[2] == "") && nativeHashPattern.MatchString(f[3]) {
				u.Hash = f[3]
			}
			users[f[1]] = u
			order = append(order, f[1])
		case f[0] == "grant" && len(f) == 3+len(exportPrivileges):
			u := users[f[1]]
			db := strings.NewReplacer(`\_`, "_", `\%`, "%").Replace(f[2])
			if u == nil || !slices.Contains(dbs, db) {
				continue
			}
			var privs []string
			for i, p := range exportPrivileges {
				if f[3+i] == "Y" {
					privs = append(privs, p.name)
				}
			}
			switch {
			case len(privs) == len(exportPrivileges):
				privs = []string{"ALL PRIVILEGES"}
			case len(privs) == 0:
				continue
			}
			u.Grants = append(u.Grants, cpsource.Grant{Database: db, Privileges: privs})
		default:
			return nil, false
		}
	}
	sort.Strings(order)
	list := make([]cpsource.DatabaseUser, 0, len(order))
	for _, name := range order {
		list = append(list, *users[name])
	}
	return list, true
}

// createDumpUserSQL makes a temporary user that may only read the one
// database, for a dump that runs as the site's user. The statement travels
// on stdin, never in an argument.
func createDumpUserSQL(db, user, password string) string {
	return "CREATE USER " + sqlString(user) + "@'localhost' IDENTIFIED BY " + sqlString(password) + temporaryUserLimit + ";\n" +
		"GRANT " + dumpPrivileges + " ON " + grantDatabase(db) + ".* TO " + sqlString(user) + "@'localhost';\n"
}

// exportDumpArgs dumps one database as the temporary user from its option
// file: tables and rows only, as a backup's dump (dumpArgs). A statement limit
// above zero ends each statement of the dump that runs longer, waiting for a
// table's lock included: MariaDB's max_statement_time, in whole seconds.
// mariadb-dump 10.11 has no option for the lock wait alone.
func exportDumpArgs(cnf, db string, statement time.Duration) []string {
	args := []string{"--defaults-file=" + cnf, "--single-transaction", "--skip-triggers", "--hex-blob", "--no-tablespaces", "--default-character-set=utf8mb4"}
	if seconds := int64(statement / time.Second); seconds > 0 {
		args = append(args, "--max-statement-time="+strconv.FormatInt(seconds, 10))
	}
	return append(args, "--", db)
}

// exportCron is the account's jobs as cpmove writes them.
func exportCron(jobs []CronJob) []cpsource.CronLine {
	lines := make([]cpsource.CronLine, 0, len(jobs))
	for _, j := range jobs {
		lines = append(lines, cpsource.CronLine{Schedule: j.Schedule, Command: j.Command})
	}
	return lines
}

// exportName is the file's name: what cPanel's restorepkg finds it by.
func exportName(username string) string { return cpmove.ExportName(username) }

// countingWriter counts what passes into a running export's progress.
type countingWriter struct {
	w io.Writer
	p *exportProgress
}

func (c countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.p.add(int64(n))
	return n, err
}
