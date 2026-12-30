package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/rsynclist"
	"sifruno/internal/sitemodel"
)

// Migration v1 (README, Migration): the broker reads one website account
// from a cPanel server over root SSH and copies it into a Sifruno account
// of the same name. Every source access is one of these fixed operations.
// The broker holds the migration's private key and the source's pinned host
// key; the panel only names the server, the fingerprint the admin
// confirmed, the account, and the database to copy.
const (
	migrateHostKeyAlias = "sifruno-migration-source"
	sshKeyscanPath      = "/usr/bin/ssh-keyscan"
	rsyncPath           = "/usr/bin/rsync"
	// The source's own programs, for the sender of a copy: util-linux's
	// runuser and rsync, where RHEL-family and Ubuntu servers keep them.
	sourceRunuserPath = "/usr/sbin/runuser"
	sourceRsyncPath   = "/usr/bin/rsync"

	// A migration's key lives this long. Past it every operation refuses
	// the migration and its folder is removed.
	migrationLifetime = 24 * time.Hour
	maxMigrations     = 16

	migrateScanTimeout   = 30 * time.Second
	migrateRemoteTimeout = 2 * time.Minute
	migrateFinishTimeout = time.Minute
)

// ErrMigrationFailed is a migration step that failed: the source could not
// be reached or refused the key, or a tool reported an error. MigrationError
// says which step.
var ErrMigrationFailed = errors.New("migration step failed")

// MigrationError names the failed step. Detail is the broker's own words
// (it may name an account, a database or a file); Output is the end of
// what the program or the old server printed on its error output
// (printable ASCII, at most 512 bytes), which the panel shows only under
// Technical details.
type MigrationError struct {
	Step   string `json:"step"`
	Detail string `json:"detail"`
	Output string `json:"output"`
}

func (e *MigrationError) Error() string        { return "migration " + e.Step + " failed" }
func (e *MigrationError) Is(target error) bool { return target == ErrMigrationFailed }

// The steps a MigrationError can name. The panel explains each one (D-0006):
// SSH that did not reach the old server (unreachable), was refused the
// migration key (key_refused) or met another host key (host_key_changed),
// or failed otherwise (connect); a cPanel tool on the old server that
// failed (cpanel_tool) or printed what is not its documented JSON
// (cpanel_output); an account the old server does not have
// (account_missing); a WHM answer the panel did not send (whm_output);
// and the copy's own steps, among them a database holding what a copy of
// tables and rows leaves out (database_objects). A move of mailboxes
// (mailmove.go) can end at mail_domain, when the old server does not have the
// domain, at mail_list, when cPanel does not list its mailboxes, and at
// no_answer, when a command there did not end in time; one from a backup file
// at mail_file, when nothing can be brought from it (mailfile.go). One that
// reads and is not moved fails at archive_refused, with the reader's words.
var migrationSteps = []string{"unreachable", "key_refused", "host_key_changed", "connect", "host_key", "cpanel_tool", "cpanel_output", "whm_output", "account_missing", "source", "tier", "space", "fetch", "copy", "reload", "database", "database_objects", "dump", "import", "compare", "remove_key", "archive", "archive_refused", "mail_domain", "mail_list", "no_answer", "mail_file"}

func migrationFailed(step string, out []byte) error {
	return &MigrationError{Step: step, Output: installDetail(out)}
}

// databaseObjects refuses a database for what cpsource.ObjectsSQL found in
// it: missing (MariaDB has no such database) or its views, triggers,
// stored routines and events, which run as a named MariaDB user, so a copy
// of tables and rows leaves them out. where is "on the old server" or "in
// the backup file"; missing says in words which server lacks it.
func databaseObjects(db, where, missing string, kinds []string) error {
	if slices.Contains(kinds, "missing") {
		return &MigrationError{Step: "database", Detail: missing}
	}
	return &MigrationError{Step: "database_objects", Detail: "The database " + db + " " + where + " has " + objectWords(kinds) + ". This version does not copy them: they run as a named MariaDB user, and it copies tables and rows only."}
}

// sshFailures are ssh's own messages (OpenSSH, run with LANG=C.UTF-8) for
// each way a sign-in fails, checked in this order.
var sshFailures = []struct {
	step  string
	marks []string
}{
	{"host_key_changed", []string{"Host key verification failed", "REMOTE HOST IDENTIFICATION HAS CHANGED", "host key is known for"}},
	{"key_refused", []string{"Permission denied"}},
	{"unreachable", []string{"Connection refused", "Connection timed out", "Operation timed out", "No route to host", "Network is unreachable", "Could not resolve hostname", "Name or service not known", "Connection closed by", "Connection reset", "kex_exchange_identification", "banner exchange"}},
}

// sshFailure names how an SSH sign-in to the old server failed, from what
// ssh printed; fallback is the step when ssh said nothing this knows.
func sshFailure(fallback string, out []byte) error {
	for _, f := range sshFailures {
		for _, mark := range f.marks {
			if bytes.Contains(out, []byte(mark)) {
				return migrationFailed(f.step, out)
			}
		}
	}
	return migrationFailed(fallback, out)
}

// MigrationOpenInput names the source server. Host is a lowercase DNS name
// or an IPv4 address; the user is always root. Via is "whm" when the admin
// connected with the old server's WHM login: the panel then answers what
// the copy asks of cPanel from WHM's API (CPanelAnswers), and the broker
// runs no cPanel tool over SSH for this migration (D-0005). Empty is the
// SSH path, where whmapi1 and uapi run over SSH.
type MigrationOpenInput struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Via    string `json:"via,omitempty"`
	Reason string `json:"reason"`
}

// ViaWHM is a migration connected with the old server's WHM login.
const ViaWHM = "whm"

// ViaArchive is a migration from a cPanel, DirectAdmin, CyberPanel or Plesk backup
// file the admin uploaded (migrate_archive.go): no server, no key; the file is the source.
const ViaArchive = "archive"

// MigrationArchive is what an uploaded backup file holds, as the broker
// read it: the account, its domain, its databases, the file's size, and
// what does not move. It never holds a hash or a key.
type MigrationArchive struct {
	User       string           `json:"user"`
	Domain     string           `json:"domain"`
	Databases  []string         `json:"databases"`
	Bytes      int64            `json:"bytes"`
	HomeBytes  int64            `json:"home_bytes"`
	NotCarried []sitemodel.Item `json:"not_carried"`
	// Home is the home the old server gave the account (userdata), where
	// its .htaccess files' AuthUserFile lines point.
	Home string `json:"home"`
	// PHPSource is the site's PHP package as userdata names it, such as
	// "ea-php74"; "" when it names none.
	PHPSource string `json:"php_source,omitempty"`
	// WWW says the site answered for www.<Domain> too (userdata's
	// serveralias, or a Sifruno site's www. alias), so the summary says so.
	WWW bool `json:"www"`
	// Panel is PanelDirectAdmin, PanelCyberPanel or PanelPlesk, as the file's contents
	// say; "" for a cPanel one.
	Panel string `json:"panel,omitempty"`
	// WordPress is the one database a CyberPanel or Plesk backup's site takes under a
	// new name, which its wp-config.php is changed to.
	WordPress *ArchiveWordPress `json:"wordpress,omitempty"`
}

// ArchiveWordPress is a database renamed on the way in: Source is its name
// in the backup, Database and User the names here. Source and Database are
// the same when only the user takes a new name.
type ArchiveWordPress struct {
	Source   string `json:"source"`
	Database string `json:"database"`
	User     string `json:"user"`
}

// MigrationArchiveInput is an upload's framing line: the file's exact
// size, then the bytes.
type MigrationArchiveInput struct {
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

// CPanelAnswers are WHM API 1's answers for one account, which the panel
// fetched over HTTPS with the old server's WHM login: listaccts for that
// account, domainuserdata for its domain, php_get_vhost_versions for its
// virtual host, and UAPI Mysql::list_databases and Mysql::list_users as
// uapi --output=json prints them ({"result": ...}). The broker reads them
// with the parsers and checks it uses for the same answers over SSH: they
// are the old server's word either way. SSL is fetch_vhost_ssl_components
// for the site's virtual host alone, with its private key: the panel
// fetches it only for the certificate copy (MigrateCertificate) and sends
// it with no other request.
//
// Those from Mailboxes on are UAPI's of module Email, in the same form, for a
// move of mailboxes (mailmove.go), which gets them and Site alone: list_pops_with_disk,
// and what each part of OldForwarding is read from.
type CPanelAnswers struct {
	Accounts      json.RawMessage `json:"listaccts,omitempty"`
	Site          json.RawMessage `json:"domainuserdata,omitempty"`
	PHP           json.RawMessage `json:"php_get_vhost_versions,omitempty"`
	Databases     json.RawMessage `json:"list_databases,omitempty"`
	DatabaseUsers json.RawMessage `json:"list_users,omitempty"`
	SSL           json.RawMessage `json:"fetch_vhost_ssl_components,omitempty"`

	Mailboxes       json.RawMessage `json:"list_pops_with_disk,omitempty"`
	Forwarders      json.RawMessage `json:"list_forwarders,omitempty"`
	DefaultAddress  json.RawMessage `json:"list_default_address,omitempty"`
	DomainForwarder json.RawMessage `json:"list_domain_forwarders,omitempty"`
	Autoresponders  json.RawMessage `json:"list_auto_responders,omitempty"`
	MailingLists    json.RawMessage `json:"list_lists,omitempty"`
}

// maxCPanelRequest bounds a request that carries CPanelAnswers.
const maxCPanelRequest = 1 << 20

// MigrationHostKey is one host key the source offered, by type and SHA-256
// fingerprint as ssh-keygen -l prints it ("SHA256:...").
type MigrationHostKey struct {
	Type        string `json:"type"`
	Fingerprint string `json:"fingerprint"`
}

// Migration is one source session. PublicKey is the line the admin adds to
// root's authorized_keys on the source (InstallCommand does it); HostKeys
// are what the source offered, and Pinned the fingerprint the admin
// confirmed, empty until then.
type Migration struct {
	ID             string             `json:"id"`
	Host           string             `json:"host"`
	Port           int                `json:"port"`
	PublicKey      string             `json:"public_key"`
	InstallCommand string             `json:"install_command"`
	HostKeys       []MigrationHostKey `json:"host_keys"`
	Pinned         string             `json:"pinned_fingerprint"`
	Via            string             `json:"via"`
	// Archive is the uploaded backup file's contents for a migration from
	// one; Host, Port, the keys and the command are empty then.
	Archive *MigrationArchive `json:"archive,omitempty"`
	// MailFile is the same for one that is a domain's mail out of a backup
	// file (mailfile.go).
	MailFile  *MigrationMailFile `json:"mail_file,omitempty"`
	CreatedAt time.Time          `json:"created_at"`
	ExpiresAt time.Time          `json:"expires_at"`
}

// MigrationPinInput confirms one of the offered host keys.
type MigrationPinInput struct {
	Fingerprint string `json:"fingerprint"`
	Reason      string `json:"reason"`
}

// MigrationPlanInput names the source account to read. CPanel is required
// for a WHM migration and refused for an SSH one. For a migration from
// another Linux server, Site is the domain of the website to read and
// Username the account name it gets here; TypedDatabase is the database
// the admin typed in for a site that is not WordPress.
type MigrationPlanInput struct {
	Username      string         `json:"username"`
	Site          string         `json:"site,omitempty"`
	CPanel        *CPanelAnswers `json:"cpanel,omitempty"`
	TypedDatabase *TypedDatabase `json:"typed_database,omitempty"`
	Reason        string         `json:"reason"`
}

// TypedDatabase is the database of a website on another Linux server that
// is not WordPress, as the admin typed it in the panel: its name there, the
// database user the website signs in with, and that user's password. The
// broker proves the database is the website's with them, as it does with
// what a WordPress site's wp-config.php gives (serverDatabaseOwned), and
// copies it under the account's prefix; the website's own configuration is
// not changed. Password is a credential: the panel holds it in memory for
// the move only and sends it with the plan and the database's copy, and the
// broker hands it to the old server's database on standard input only. It
// is never logged, stored, or put in a plan, an error or a command.
type TypedDatabase struct {
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// validTypedDatabase bounds a typed database's request: absent, or
// strings of a size the plan reads. What the plan then refuses (a name or
// user with other characters, the server's own schema, root, a password
// that does not sign in) it refuses in words.
func validTypedDatabase(d *TypedDatabase) bool {
	return d == nil || len(d.Name) <= 256 && len(d.User) <= 256 && len(d.Password) <= 4096 && utf8.ValidString(d.Name) && utf8.ValidString(d.User) && utf8.ValidString(d.Password)
}

// MigrationProbe is a URL from the converted .htaccess rules that verify
// checks on both sites: 401 (auth), 403 (deny), 200 for a file a closed
// folder leaves open to everyone (allow), or a folder open to some
// addresses only (hosts), whose rule it carries: Hosts (only or except),
// Networks and Realm. Verify works out from that rule what each site must
// answer the address it sees verify come from.
type MigrationProbe struct {
	Path     string   `json:"path"`
	Kind     string   `json:"kind"`
	Hosts    string   `json:"hosts,omitempty"`
	Networks []string `json:"networks,omitempty"`
	Realm    bool     `json:"realm,omitempty"`
}

// MigrationPlan is what the source holds for one account. Users' hashes are
// credentials: the panel passes them to its database service and records
// none of them.
type MigrationPlan struct {
	Username      string                  `json:"username"`
	Domain        string                  `json:"domain"`
	Aliases       []string                `json:"aliases"`
	WWW           bool                    `json:"www"`
	PHPSource     string                  `json:"php_source"`
	DiskUsedMiB   int64                   `json:"disk_used_mib"`
	DiskLimitMiB  int64                   `json:"disk_limit_mib"`
	Databases     []cpsource.Database     `json:"databases"`
	Users         []cpsource.DatabaseUser `json:"users"`
	GrantsSkipped []string                `json:"grants_skipped"`
	Cron          []cpsource.CronLine     `json:"cron"`
	CronSkipped   []string                `json:"cron_skipped"`
	Tier          string                  `json:"tier"`
	TierCauses    []string                `json:"tier_causes"`
	// Converted lists the .htaccess files whose access rules were converted
	// for OpenLiteSpeed (Native includes them); TierRefusals says, line by
	// line, why a site is not Native: "<file> line N (<directive>):
	// <reason>", with paths relative to public_html.
	Converted    []MigrationFolder `json:"converted"`
	TierRefusals []string          `json:"tier_refusals"`
	// TierAccess says a refusal concerns an access rule, which OpenLiteSpeed
	// would leave open; TierFix names the lines to change ("<file> line N
	// (<directive>)"): the access rules when TierAccess, else every refused
	// line.
	TierAccess bool     `json:"tier_access"`
	TierFix    []string `json:"tier_fix"`
	// TierWarnings are the lines of a Native site a person checks before
	// cutover: PHP settings OpenLiteSpeed does not apply, and handlers for
	// another PHP version than the site's.
	TierWarnings []string         `json:"tier_warnings"`
	Probes       []MigrationProbe `json:"probes"`
	Htaccess     int              `json:"htaccess_files"`
	// ClientAddress is the address the source sees this server's
	// connections come from (its SSH_CONNECTION), or empty when it did not
	// say: verify needs it for folders open to some addresses only.
	ClientAddress string `json:"client_address"`
	// NotCarried is what a backup file or another Linux server holds that
	// does not move, each with its reason (sitemodel); a cPanel server's
	// skipped grants and cron lines are listed above.
	NotCarried []sitemodel.Item `json:"not_carried,omitempty"`
	// DNSZone is the domain's DNS zone on the old cPanel server, or in the
	// backup file, as text of at most cpsource.MaxZone bytes, for the panel
	// to keep with the move and offer its records later. The broker does
	// not read it any further, and no record is written from it here. It is
	// empty when there is none or it could not be had, which NotCarried
	// says, and for a move with the WHM login, whose panel asks WHM itself.
	DNSZone string `json:"dns_zone,omitempty"`
	// Site is the website read from another Linux server: its folder and
	// owner there, its web server and the database wp-config.php names;
	// nil for cPanel.
	Site *MigrationSite `json:"site,omitempty"`
}

// MigrateFilesInput copies the source account of the same name into the
// account's home.
type MigrateFilesInput struct {
	Migration        string         `json:"migration"`
	ExpectedRevision uint64         `json:"expected_revision"`
	CPanel           *CPanelAnswers `json:"cpanel,omitempty"`
	Reason           string         `json:"reason"`
}

// MigrateFilesResult says whether the copy holds a WordPress site
// (wp-config.php in public_html or the home), which protected folders its
// .htaccess files were converted to, now in the site's web server config,
// and the URLs verify checks for them, open files among them. Revision is
// the account's revision after the copy: protected folders going live
// raise it, and the panel's next step for the account sends this one.
type MigrateFilesResult struct {
	WordPress bool              `json:"wordpress"`
	Folders   []MigrationFolder `json:"folders"`
	Probes    []MigrationProbe  `json:"probes"`
	Revision  uint64            `json:"revision"`
}

// MigrateDatabaseInput copies one source database of the account into the
// database of the same name, which must already exist here. For a website
// from another Linux server whose database the admin typed in, the plan's
// TypedDatabase comes again: the copy proves it is the website's once more.
type MigrateDatabaseInput struct {
	Migration        string         `json:"migration"`
	Database         string         `json:"database"`
	ExpectedRevision uint64         `json:"expected_revision"`
	CPanel           *CPanelAnswers `json:"cpanel,omitempty"`
	TypedDatabase    *TypedDatabase `json:"typed_database,omitempty"`
	Reason           string         `json:"reason"`
}

// MigrationTable compares one table's rows on the source, counted after the
// dump, with the copy.
type MigrationTable struct {
	Table  string `json:"table"`
	Source int64  `json:"source"`
	Copy   int64  `json:"copy"`
}

// MigrateDatabaseResult is the database's tables, compared.
type MigrateDatabaseResult struct {
	Database string           `json:"database"`
	Tables   []MigrationTable `json:"tables"`
}

// MigrationFinishInput ends a migration.
type MigrationFinishInput struct {
	Reason string `json:"reason"`
}

// MigrationFinishResult says whether the key's line left the source's
// authorized_keys, proved in the sign-in that removed it by a count of the
// lines that still hold the key. The local key is removed either way.
type MigrationFinishResult struct {
	RemovedFromSource bool   `json:"removed_from_source"`
	Detail            string `json:"detail"`
}

// MigrationService is the broker's migration surface, implemented by the
// client.
type MigrationService interface {
	OpenMigration(context.Context, MigrationOpenInput, string) (Migration, error)
	OpenArchiveMigration(context.Context, MigrationArchiveInput, io.Reader, string) (Migration, error)
	GetMigration(context.Context, string) (Migration, error)
	PinMigrationHostKey(context.Context, string, MigrationPinInput, string) (Migration, error)
	MigrationAccounts(context.Context, string) ([]cpsource.Account, error)
	MigrationSites(context.Context, string) ([]MigrationSite, error)
	PlanMigration(context.Context, string, MigrationPlanInput, string) (MigrationPlan, error)
	MigrateFiles(context.Context, string, MigrateFilesInput, string) (MigrateFilesResult, error)
	MigrateDatabase(context.Context, string, MigrateDatabaseInput, string) (MigrateDatabaseResult, error)
	MigrateCertificate(context.Context, string, MigrateCertificateInput, string) (MigrateCertificateResult, error)
	FinishMigration(context.Context, string, MigrationFinishInput, string) (MigrationFinishResult, error)
	StaleMigrationKeys(context.Context) ([]StaleMigrationKey, error)
	ClearStaleMigrationKey(context.Context, string, MigrationFinishInput, string) error
}

// validMigrationHost is a lowercase DNS name or an IPv4 address: rsync
// names the source as host:path, which an IPv6 address would need brackets
// for, so v1 leaves IPv6 out.
func validMigrationHost(s string) bool {
	if ip := net.ParseIP(s); ip != nil {
		return ip.To4() != nil && ip.String() == s && !ip.IsUnspecified() && !ip.IsLoopback()
	}
	return validBackupHost(s) && strings.Contains(s, ".")
}

func validMigrationOpen(in MigrationOpenInput, actor string) bool {
	return validMigrationHost(in.Host) && in.Port >= 1 && in.Port <= 65535 && validServerVia(in.Via) && validText(in.Reason, 500) && validText(actor, 120)
}

// validServerVia is a migration that reads a server over SSH: cPanel over
// SSH (""), cPanel through WHM, or another Linux server.
func validServerVia(via string) bool { return via == "" || via == ViaWHM || via == ViaServer }

func validMigrationPin(in MigrationPinInput, actor string) bool {
	return strings.HasPrefix(in.Fingerprint, "SHA256:") && len(in.Fingerprint) <= 64 && resticSafeArgumentSet.MatchString(strings.ReplaceAll(in.Fingerprint, "+", "-")) && validText(in.Reason, 500) && validText(actor, 120)
}

func validMigrationPlan(in MigrationPlanInput, actor string) bool {
	return validUsername(in.Username) && (in.Site == "" || cpsource.ValidDomain(in.Site)) && validTypedDatabase(in.TypedDatabase) && (in.TypedDatabase == nil || in.Site != "" && in.CPanel == nil) &&
		validText(in.Reason, 500) && validText(actor, 120)
}

func validMigrateFiles(in MigrateFilesInput, actor string) bool {
	return idPattern.MatchString(in.Migration) && in.ExpectedRevision > 0 && validText(in.Reason, 500) && validText(actor, 120)
}

func validMigrateDatabase(in MigrateDatabaseInput, actor string) bool {
	return idPattern.MatchString(in.Migration) && validDatabaseName(in.Database) && in.ExpectedRevision > 0 && validTypedDatabase(in.TypedDatabase) && (in.TypedDatabase == nil || in.CPanel == nil) &&
		validText(in.Reason, 500) && validText(actor, 120)
}

// migrationRecord is the broker's own record of a migration: the source,
// the host keys it offered, the one the admin confirmed, and the public
// half of the migration's key. The private key and known_hosts are files in
// the migration's folder.
type migrationRecord struct {
	ID        string    `json:"id"`
	Host      string    `json:"host"`
	Port      int       `json:"port"`
	PublicKey string    `json:"public_key"`
	HostKeys  []string  `json:"host_keys"`
	Pinned    string    `json:"pinned"`
	Via       string    `json:"via,omitempty"`
	Actor     string    `json:"actor"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	// Archive is set for a migration from an uploaded backup file only.
	Archive *MigrationArchive `json:"archive,omitempty"`
	// MailFile is set for the mail out of a backup file only (ViaMailFile).
	MailFile *MigrationMailFile `json:"mail_file,omitempty"`
}

// ofFile is whether the migration came from an uploaded file, of either kind:
// there is no server behind it, and no key to remove from one.
func (m migrationRecord) ofFile() bool { return m.Via == ViaArchive || m.Via == ViaMailFile }

func (m migrationRecord) valid() bool {
	if m.ofFile() {
		if !idPattern.MatchString(m.ID) || m.Host != "" || m.Port != 0 || len(m.HostKeys) != 0 || m.PublicKey != "" || m.Pinned != "" || m.CreatedAt.IsZero() {
			return false
		}
		if m.Via == ViaMailFile {
			return m.Archive == nil && m.MailFile.valid()
		}
		return m.MailFile == nil && validArchive(m.Archive)
	}
	if !idPattern.MatchString(m.ID) || !validMigrationHost(m.Host) || m.Port < 1 || m.Port > 65535 || len(m.HostKeys) == 0 || len(m.HostKeys) > maxHostKeys || m.CreatedAt.IsZero() || !validServerVia(m.Via) || m.Archive != nil || m.MailFile != nil {
		return false
	}
	if _, _, ok := normalizeSSHKey(m.PublicKey); !ok {
		return false
	}
	pinned := m.Pinned == ""
	for _, k := range m.HostKeys {
		canonical, _, ok := normalizeSSHKey(k)
		if !ok || canonical != k {
			return false
		}
		pinned = pinned || k == m.Pinned
	}
	return pinned
}

func (m migrationRecord) expired(now time.Time) bool {
	return now.Sub(m.CreatedAt) >= migrationLifetime || now.Before(m.CreatedAt.Add(-time.Hour))
}

// fingerprint is a key line's SHA-256 fingerprint and type.
func fingerprint(line string) (MigrationHostKey, bool) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return MigrationHostKey{}, false
	}
	return MigrationHostKey{Type: key.Type(), Fingerprint: ssh.FingerprintSHA256(key)}, true
}

func (m migrationRecord) view() Migration {
	if m.Via == ViaMailFile {
		f := *m.MailFile
		return Migration{ID: m.ID, HostKeys: []MigrationHostKey{}, Via: ViaMailFile, MailFile: &f, CreatedAt: m.CreatedAt, ExpiresAt: m.CreatedAt.Add(migrationLifetime)}
	}
	if m.Via == ViaArchive {
		a := *m.Archive
		a.Databases = slices.Clone(a.Databases)
		a.NotCarried = slices.Clone(a.NotCarried)
		return Migration{ID: m.ID, HostKeys: []MigrationHostKey{}, Via: ViaArchive, Archive: &a, CreatedAt: m.CreatedAt, ExpiresAt: m.CreatedAt.Add(migrationLifetime)}
	}
	out := Migration{ID: m.ID, Host: m.Host, Port: m.Port, PublicKey: cpsource.KeyLine(m.PublicKey, m.ID), InstallCommand: cpsource.InstallKeyCommand(m.PublicKey, m.ID), HostKeys: []MigrationHostKey{}, Via: m.Via, CreatedAt: m.CreatedAt, ExpiresAt: m.CreatedAt.Add(migrationLifetime)}
	for _, k := range m.HostKeys {
		if fp, ok := fingerprint(k); ok {
			out.HostKeys = append(out.HostKeys, fp)
			if k == m.Pinned {
				out.Pinned = fp.Fingerprint
			}
		}
	}
	return out
}

// migrateSSHArgs is ssh's option list for one migration: no configuration
// file but these options, only the migration's key, only the pinned host
// key under a fixed alias, no agent, no password prompt, no forwarding, no
// terminal, always as root. dir is the migration's folder.
func migrateSSHArgs(dir string, port int) []string {
	return []string{
		"-F", "/dev/null",
		"-T",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + dir + "/known_hosts",
		"-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "HostKeyAlias=" + migrateHostKeyAlias,
		"-o", "UpdateHostKeys=no",
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityAgent=none",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=30",
		"-o", "ServerAliveCountMax=4",
		"-i", dir + "/ssh_key",
		"-p", strconv.Itoa(port),
		"-l", "root",
	}
}

// migrateRemoteArgs runs one command on the source. The command is one
// string, as ssh sends it to the source's shell; cpsource builds it from
// fixed words and checked names only.
func migrateRemoteArgs(dir string, m migrationRecord, command string) ([]string, bool) {
	if command == "" || strings.ContainsAny(command, "\x00\r\n") || !validMigrationHost(m.Host) {
		return nil, false
	}
	return append(migrateSSHArgs(dir, m.Port), "--", m.Host, command), true
}

// migrateRsh is the --rsh value rsync starts ssh with. rsync splits it on
// spaces and runs the program directly, then appends the host and its own
// server command; every word is checked to hold no space, quote or
// backslash, so the split gives back exactly migrateSSHArgs.
func migrateRsh(dir string, port int) (string, bool) {
	words := append([]string{sshPath}, migrateSSHArgs(dir, port)...)
	for _, w := range words {
		if !resticSafeArgumentSet.MatchString(w) {
			return "", false
		}
	}
	return strings.Join(words, " "), true
}

// migrateExcludes are the parts of a cPanel home that are not the website:
// mail and its settings stay on the old server in v1, logs and caches are
// the old server's, .ssh would carry old keys (SFTP keys here are the
// broker's), ssl holds the old server's private keys, and www is a link to
// public_html. Anchored at the home.
var migrateExcludes = []string{
	"/mail/", "/etc/", "/.cpanel/", "/.cphorde/", "/logs/", "/tmp/", "/access-logs", "/www",
	"/.trash/", "/ssl/", "/.ssh/", "/.cagefs/", "/.cl.selector/", "/.softaculous/", "/.spamassassin/",
	"/.razor/", "/.lastlogin", "/.bash_history", "/public_ftp/", "/.gnupg/",
}

// senderPath is rsync's --rsync-path for a copy from the source: the
// source's rsync, run as the account that owns the home, never as root. The
// account's tree is the tenant's, and a root sender could be raced into
// reading through a link or hard link the tenant swaps in (/root, another
// account's wp-config.php); as the account it reads only what the account
// itself may read. rsync hands this value to the source's shell as it is
// (rsync(1), --rsync-path: "PROGRAM is run with the help of a shell"), so
// every word is fixed or the account name, which must match the home's last
// part and the account name rule. runuser -u runs the program directly,
// not through the account's own shell, so a nologin or jailed shell does
// not stop it.
func senderPath(home string) (string, bool) {
	user := path.Base(home)
	if !validUsername(user) || home != path.Clean(home) || !strings.HasPrefix(home, "/") {
		return "", false
	}
	return sourceRunuserPath + " -u " + user + " -- " + sourceRsyncPath, true
}

// fetchArgs copies the source user's home into dest: the sender runs as
// the account (senderPath), the receiver as root; recursive, links as
// links, modes without setuid or setgid bits, times, devices and special
// files left out, one filesystem, the excludes above. Owners are not
// copied: the staged files are root's until groupStaged gives them the
// site's group. Groups mark one thing only: an entry whose group on the
// source is the old web server's (nobody on cPanel, apache on a plain
// Apache) gets webMark, every other one group 0 (rsync's --groupmap
// matches the source's group names, and "*" the rest, nameless ones
// included), so webGroupEntries can find what that web server read
// through the group (D-0001).
func fetchArgs(rsh, host, home, dest string, webMark int) ([]string, bool) {
	sender, ok := senderPath(home)
	if !ok || webMark <= 0 {
		return nil, false
	}
	mark := strconv.Itoa(webMark)
	args := []string{"--rsh=" + rsh, "--rsync-path=" + sender, "-rlptg", "--groupmap=nobody:" + mark + ",apache:" + mark + ",*:0", "--sparse", "--chmod=ug-s", "--one-file-system", "--timeout=600"}
	for _, x := range migrateExcludes {
		args = append(args, "--exclude="+x)
	}
	return append(args, "--", host+":"+home+"/", dest+"/"), true
}

// htaccessArgs copies only the .htaccess files of the home and its
// public_html, and public_html's own .user.ini, into dest, keeping the
// folders, so the scan sees the site's tree of rules and what the old
// server's PHP ran before every script. The sender runs as the account, as
// for the copy; files stay root's in the root-only staging folder.
func htaccessArgs(rsh, host, home, dest string) ([]string, bool) {
	sender, ok := senderPath(home)
	if !ok {
		return nil, false
	}
	return []string{"--rsh=" + rsh, "--rsync-path=" + sender, "-rlt", "--prune-empty-dirs", "--one-file-system", "--timeout=300",
		"--include=/public_html/", "--include=/public_html/**/", "--include=.htaccess", "--include=/public_html/.user.ini", "--exclude=*",
		"--", host + ":" + home + "/", dest + "/"}, true
}

// listArgs lists the source user's home as the copy reads it (fetchArgs):
// the same sender as the account, the same filesystem and excludes, links
// as links, and --list-only where the copy names its destination. -8
// leaves bytes past ASCII as they are, so rsync escapes only a control
// byte, and a backslash before "#", as "\#" and three octal digits: each
// entry is one line (homeListing).
func listArgs(rsh, host, home string) ([]string, bool) {
	sender, ok := senderPath(home)
	if !ok {
		return nil, false
	}
	args := []string{"--rsh=" + rsh, "--rsync-path=" + sender, "-rl", "-8", "--list-only", "--one-file-system", "--timeout=300"}
	for _, x := range migrateExcludes {
		args = append(args, "--exclude="+x)
	}
	return append(args, "--", host+":"+home+"/"), true
}

// An old server's home, as its listing reads into a model for its links
// (homeListing), is bounded as a backup file's is, scaled to what a home
// on a live server may hold: at most a million entries, a listing of 128
// MiB, and 2^30 units of the model's work, which a home of a million
// entries some 100 bytes long, six folders deep, stays well under.
const (
	maxHomeEntries = 1_000_000
	maxHomeListing = 128 << 20
	maxHomeCost    = 1 << 30
	// maxListedLine bounds one line: a 4,096-byte name and a link text as
	// long, every byte escaped.
	maxListedLine = 48 << 10
)

// errListing is a listing this does not read as rsync's.
var errListing = errors.New("the home's listing could not be read")

// listedEntry is one line of rsync's --list-only, as rsync 3 prints it
// (list_file_entry): the entry's type and permissions, its size with
// commas (a link's is its text's length in bytes), its time, then its
// name, and for a link " -> " and its text.
var listedEntry = regexp.MustCompile(`^([-dlpscbD])[^ ]{9} +([0-9,]+) +-?[0-9]+/[0-9]{2}/[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} (.*)$`)

// homeListing reads rsync's listing of a home (listArgs) into a model of
// it (cpmove.Home) as it arrives, within the bounds above. A line it
// cannot read, or a bound passed, stops the write with the error, which it
// keeps; rsync then stops too.
type homeListing struct {
	home *cpmove.Home
	part []byte
	read int
	err  error
}

func newHomeListing() *homeListing {
	return &homeListing{home: cpmove.NewHome(maxHomeEntries, maxHomeCost)}
}

func (l *homeListing) Write(p []byte) (int, error) {
	if l.err != nil {
		return 0, l.err
	}
	if l.read += len(p); l.read > maxHomeListing {
		l.err = cpmove.ErrLimit
		return 0, l.err
	}
	for rest := p; ; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			if l.part = append(l.part, rest...); len(l.part) > maxListedLine {
				l.err = errListing
				return 0, l.err
			}
			return len(p), nil
		}
		line := rest[:i]
		if len(l.part) > 0 {
			line = append(l.part, line...)
			l.part = l.part[:0]
		}
		if len(line) > maxListedLine {
			l.err = errListing
		} else {
			l.err = l.entry(string(line))
		}
		if l.err != nil {
			return 0, l.err
		}
		rest = rest[i+1:]
	}
}

// close is the listing's end: every line ended, and no error kept.
func (l *homeListing) close() error {
	if l.err == nil && len(l.part) > 0 {
		l.err = errListing
	}
	return l.err
}

// entry reads one line into the model. The home itself (".") is the
// model's root; a device, pipe or socket is one the copy leaves out (it
// has no -D), so the model does not hold it.
func (l *homeListing) entry(line string) error {
	m := listedEntry.FindStringSubmatch(line)
	if m == nil {
		return errListing
	}
	kind, rest := m[1], m[3]
	switch kind {
	case "d", "-":
		name, ok := rsynclist.Unescape(rest)
		switch {
		case !ok:
			return errListing
		case name == "." && kind == "d":
			return nil
		case kind == "d":
			return l.home.Add(name, cpmove.EntryFolder, "")
		}
		return l.home.Add(name, cpmove.EntryFile, "")
	case "l":
		// " -> " may be in the name and in the text too, but the text is
		// as many bytes as the size says: the last of what follows the
		// time, once its escapes are undone.
		size, err := strconv.Atoi(strings.ReplaceAll(m[2], ",", ""))
		whole, ok := rsynclist.Unescape(rest)
		// The size is compared, never added to: the digits may be any.
		if err != nil || !ok || size < 1 || size > len(whole)-len(" -> ") || whole[len(whole)-size-len(" -> "):len(whole)-size] != " -> " {
			return errListing
		}
		return l.home.Add(whole[:len(whole)-size-len(" -> ")], cpmove.EntryLink, whole[len(whole)-size:])
	}
	return nil
}

// migrateKeyscanArgs reads the source's host keys.
func migrateKeyscanArgs(host string, port int) []string {
	return []string{"-T", "10", "-p", strconv.Itoa(port), "-t", "ed25519,ecdsa,rsa", "--", host}
}
