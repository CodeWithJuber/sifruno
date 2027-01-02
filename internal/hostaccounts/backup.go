package hostaccounts

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Website backups with restic, kept off the server on an SFTP storage
// server. The broker holds everything secret: the repository password, the
// SSH key it signs in with and the storage server's host key. The panel only
// names the target, the account and its databases.
const (
	// The installer puts restic 0.20.0 here (restic_0.20.0_linux_amd64.bz2,
	// sha256 0ccd9fa7...7f7 from the release's SHA256SUMS, decompressed).
	// The broker checks the decompressed binary against this before every
	// run, as it does WP-CLI.
	resticPath   = "/usr/local/lib/sifruno/restic"
	resticSHA256 = "c109579d3a1a4d26094bef5400ac5645fceb1043414c05f51b8fb48272001c72"
	maxRestic    = 64 << 20

	sshPath         = "/usr/bin/ssh"
	mariadbPath     = "/usr/bin/mariadb"
	mariadbDumpPath = "/usr/bin/mariadb-dump"
	cpPath          = "/usr/bin/cp"
	// xargs runs chmod (wordpress_linux.go) as the site user to take back
	// the group bits staging added (stagedModes).
	xargsPath = "/usr/bin/xargs"
	// mariadbSocket is the AlmaLinux MariaDB socket; root signs in over it
	// with unix_socket authentication, as the installer does.
	mariadbSocket = "/var/lib/mysql/mysql.sock"

	// restoreRoot holds each restore's staging folder. It is outside every
	// home and outside the broker's 0700 state, because the site user must
	// reach its own staging folder to copy from it: root-owned 0711, and each
	// folder in it root:<site group> 0750 while the copy runs.
	restoreRoot = "/var/lib/sifruno-restore"

	// backupHost is the host name every snapshot carries, so snapshots stay
	// together if the server's own name changes.
	backupHost = "sifruno"
	// hostKeyAlias is the name ssh checks the storage server's key under, so
	// the known_hosts file does not depend on how the host and port are
	// spelled.
	hostKeyAlias = "sifruno-backup-target"

	// Retention, pruned weekly: every snapshot of a site from the seven days
	// before its newest, so that two restores on one day both keep the
	// backup made before them; then its last 7 days that have one, and 4
	// weekly.
	keepAllWithin = "7d"
	keepDaily     = 7
	keepWeekly    = 4
	// The drill reads one eighth of the repository's data each week, so all
	// of it is read every eight weeks.
	drillSubsets = 8

	maxBackupDatabases = 16
	maxHostKeys        = 8
	maxSnapshots       = 512

	// Disk space. A restore's or drill's staging folder and the database
	// dumps are written to the server's own disk, usually the filesystem
	// that also holds the broker's state and MariaDB, and restic's cache and
	// temporary packs live beside the dumps. Each write must leave this
	// much free: 5% of the filesystem, which XFS (unlike ext4) does not
	// reserve for root, and never less than 2 GiB, room for MariaDB's
	// temporary tables and logs and for the broker's and panel's state on a
	// small disk.
	minFreeBytes   = 2 << 30
	freeMarginPart = 20
	// maxDumpBytes stops one database's dump at 32 GiB, far above a
	// WordPress or shop database, so one tenant's database cannot take the
	// server's free space even when it has more than that.
	maxDumpBytes = 32 << 30
)

// Timeouts do not follow the caller, so a client that gives up does not
// cut a step in half.
const (
	backupTimeout       = 2 * time.Hour
	backupTargetTimeout = 3 * time.Minute
	backupListTimeout   = 2 * time.Minute
)

// ErrBackupFailed means a backup step failed: the storage server could not
// be reached, restic or a database tool reported an error, or a check found
// a difference. BackupError says which step.
var ErrBackupFailed = errors.New("backup step failed")

// BackupError names the failed step with the end of what it printed
// (printable ASCII only, secrets removed, at most 512 bytes).
type BackupError struct {
	Step   string `json:"step"`
	Detail string `json:"detail"`
}

func (e *BackupError) Error() string        { return "backup " + e.Step + " failed" }
func (e *BackupError) Is(target error) bool { return target == ErrBackupFailed }

// The steps a BackupError can name. The panel explains each one. "wait": other
// backup operations had the lock, and nothing was begun (takeBackupLock).
// "closed": the website answers 503, half filled from its test copy.
var backupSteps = []string{"target", "in_use", "connect", "password", "repository", "database", "space", "dump", "state", "backup", "snapshot", "restore", "copy", "import", "objects", "config", "compare", "check", "prune", "place", "locked", "not_locked", "plain", "wait", "closed"}

// BackupTargetInput names the SFTP storage server. KnownHosts is the
// server's host key as ssh-keyscan prints it: one or more lines of
// "[host] type base64"; lines starting with # are skipped. There is no trust
// on first use: ssh accepts only these keys.
//
// AppendOnly asks for storage this server can only add to (backup_lock.go):
// it is refused when this server could delete there.
type BackupTargetInput struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Path       string `json:"path"`
	AppendOnly bool   `json:"append_only,omitempty"`
	KnownHosts string `json:"known_hosts"`
	Reason     string `json:"reason"`
}

// BackupTarget is the configured storage server. HostKeys are canonical
// "type base64" lines. AppendOnly is left out when false, so an SFTP
// target reads and is written exactly as before there was a choice.
type BackupTarget struct {
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	User       string   `json:"user"`
	Path       string   `json:"path"`
	AppendOnly bool     `json:"append_only,omitempty"`
	HostKeys   []string `json:"host_keys"`
}

// BackupStatus is what the Backup storage page shows. PublicKey is the
// broker's own key, to install on the storage server; Ready says restic is
// installed and matches its pin. PasswordSaved says the admin confirmed
// saving the repository password; it never carries the password. Lock is
// what the last check of an append-only target found, nil for any other.
type BackupStatus struct {
	Ready         bool          `json:"ready"`
	PublicKey     string        `json:"public_key"`
	Configured    bool          `json:"configured"`
	Target        *BackupTarget `json:"target,omitempty"`
	PasswordSaved bool          `json:"password_saved"`
	Lock          *BackupLock   `json:"lock,omitempty"`
}

// BackupTargetResult answers a target change. Password is the repository
// password, filled in until the admin confirms it is saved. Without it the
// backups cannot be restored anywhere else.
type BackupTargetResult struct {
	Status      BackupStatus `json:"status"`
	Initialized bool         `json:"initialized"`
	Password    string       `json:"password,omitempty"`
}

// BackupPasswordInput asks for the repository password again, or confirms
// the admin saved it.
type BackupPasswordInput struct {
	Reason string `json:"reason"`
}

// BackupPassword is the repository password, given only while a target is
// set and the admin has not yet confirmed saving it.
type BackupPassword struct {
	Password string `json:"password"`
}

// BackupOpenInput opens a repository made with another password, such as
// this server's own from before it was rebuilt. Password is the repository
// password the admin saved then. Replace is needed when backup storage is
// already set up with another password: this server's own is not kept.
type BackupOpenInput struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Path       string `json:"path"`
	AppendOnly bool   `json:"append_only,omitempty"`
	KnownHosts string `json:"known_hosts"`
	Password   string `json:"password"`
	Replace    bool   `json:"replace"`
	Reason     string `json:"reason"`
}

func (in BackupOpenInput) target() BackupTargetInput {
	return BackupTargetInput{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, AppendOnly: in.AppendOnly, KnownHosts: in.KnownHosts, Reason: in.Reason}
}

// BackupInput backs up an account's home and the databases the panel names.
type BackupInput struct {
	Databases []string `json:"databases"`
	Reason    string   `json:"reason"`
}

// Snapshot is one backup of one account.
type Snapshot struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Bytes     uint64    `json:"bytes"`
	Files     uint64    `json:"files"`
	Databases []string  `json:"databases"`
}

// RestoreInput restores an account's files, its databases, or both, from
// one of its own snapshots.
type RestoreInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Snapshot         string   `json:"snapshot"`
	Files            bool     `json:"files"`
	Databases        []string `json:"databases"`
	Reason           string   `json:"reason"`

	// beforeCopy is the broker's own: it ends what writes into the home, just
	// before the files go there. After an error nothing goes there.
	beforeCopy func() error
	// clear, when set, runs after that: what a closed website has of its test
	// copy goes before the first file is written, so both never have to fit.
	clear func() error
	// copied runs once the files are in the home, whatever comes after them.
	copied func()
	// back is the broker's own too: a website goes back to how it was before a
	// test copy was put live (undoWordPressLive).
	back *websiteBack
}

// websiteBack is a restore of public_html alone, over a website that answers
// 503: nothing else of the home is unpacked, and public_html/wp-config.php, which
// opens the website, is left to the caller. keep are folders of public_html that
// stay as they are. need is what the staged files take.
type websiteBack struct {
	keep []string
	need uint64
}

// RestoreResult says what was restored.
type RestoreResult struct {
	Snapshot  string   `json:"snapshot"`
	Files     bool     `json:"files"`
	Databases []string `json:"databases"`
}

// DrillInput asks for a restore drill of an account's latest snapshot.
type DrillInput struct {
	Reason string `json:"reason"`
}

// DrillResult is one restore drill. A drill that could not run, or found a
// difference, is Passed false with the step and its detail.
type DrillResult struct {
	AccountID    string    `json:"account_id"`
	Snapshot     string    `json:"snapshot"`
	SnapshotTime time.Time `json:"snapshot_time"`
	CheckedAt    time.Time `json:"checked_at"`
	Passed       bool      `json:"passed"`
	Files        uint64    `json:"files"`
	Subset       string    `json:"subset"`
	Step         string    `json:"step,omitempty"`
	Detail       string    `json:"detail,omitempty"`
}

// PruneInput applies the retention rule to every site's snapshots.
type PruneInput struct {
	Reason string `json:"reason"`
}

// PruneResult counts the snapshots the retention rule removed.
type PruneResult struct {
	Removed int `json:"removed"`
}

// BackupService is the broker's backup surface, implemented by the client.
// It is separate from Service so existing Service implementations keep
// compiling; callers that need backups assert for it.
type BackupService interface {
	BackupStatus(ctx context.Context) (BackupStatus, error)
	SetBackupTarget(ctx context.Context, in BackupTargetInput, actor string) (BackupTargetResult, error)
	OpenBackupTarget(ctx context.Context, in BackupOpenInput, actor string) (BackupStatus, error)
	CheckBackupLock(ctx context.Context, in BackupLockInput, actor string) (BackupStatus, error)
	ShowBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupPassword, error)
	ConfirmBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupStatus, error)
	BackupAccount(ctx context.Context, id string, in BackupInput, actor string) (Snapshot, error)
	ListBackups(ctx context.Context, id string) ([]Snapshot, error)
	RestoreAccount(ctx context.Context, id string, in RestoreInput, actor string) (RestoreResult, error)
	OldWebsites(ctx context.Context) ([]OldWebsite, error)
	RestoreOldWebsite(ctx context.Context, id string, in OldRestoreInput, actor string) (OldRestoreResult, error)
	DrillAccount(ctx context.Context, id string, in DrillInput, actor string) (DrillResult, error)
	PruneBackups(ctx context.Context, in PruneInput, actor string) (PruneResult, error)
	BackupServer(ctx context.Context, in ServerCopyInput, actor string) (ServerCopy, error)
}

var (
	backupUserPattern  = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	backupHostPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	backupPathPattern  = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)
	snapshotIDPattern  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	restoreUserPattern = regexp.MustCompile(`^sifruno_rst_[a-f0-9]{16}$`)
	// repositoryPasswordPattern is the only form of repository password the
	// broker makes (32 random bytes, base64url), and so takes back.
	repositoryPasswordPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	restoreSecretPattern      = regexp.MustCompile(`^[a-f0-9]{32}$`)
	resticSafeArgumentSet     = regexp.MustCompile(`^[A-Za-z0-9._/=:@,-]+$`)
)

// validBackupHost accepts a lowercase DNS name or an IP address; it never
// starts with "-", so ssh cannot read it as an option.
func validBackupHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.String() == s && !ip.IsUnspecified()
	}
	return backupHostPattern.MatchString(s)
}

// validBackupPath accepts an absolute, clean path of plain characters:
// restic splits the sftp command on spaces and quotes, and the path is part
// of the repository location.
func validBackupPath(s string) bool {
	if len(s) > 512 || !backupPathPattern.MatchString(s) || path.Clean(s) != s {
		return false
	}
	for _, part := range strings.Split(s[1:], "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// parseHostKeys reads ssh-keyscan output: each non-comment line is
// "type base64" or "host type base64". A host field must name the target
// (plain or "[host]:port") or be hashed. Keys go through the same check as
// account keys; their comments are dropped.
func parseHostKeys(text, host string, port int) ([]string, bool) {
	if len(text) > 8<<10 || strings.ContainsAny(text, "\x00\r") {
		return nil, false
	}
	keys := []string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && !sshKeyTypes[fields[0]] {
			named := fields[0]
			ok := strings.HasPrefix(named, "|1|") || named == host || named == "["+host+"]:"+strconv.Itoa(port) || named == hostKeyAlias
			if !ok {
				return nil, false
			}
			fields = fields[1:]
		}
		if len(fields) < 2 {
			return nil, false
		}
		canonical, _, ok := normalizeSSHKey(fields[0] + " " + fields[1])
		if !ok || seen[canonical] {
			return nil, false
		}
		seen[canonical] = true
		keys = append(keys, canonical)
	}
	if len(keys) == 0 || len(keys) > maxHostKeys {
		return nil, false
	}
	return keys, true
}

// sshKeyTypes are the key types normalizeSSHKey admits.
var sshKeyTypes = map[string]bool{"ssh-ed25519": true, "ecdsa-sha2-nistp256": true, "ecdsa-sha2-nistp384": true, "ecdsa-sha2-nistp521": true, "ssh-rsa": true}

// validBackupTarget checks the form and returns the target with canonical
// host keys.
func validBackupTarget(in BackupTargetInput, actor string) (BackupTarget, bool) {
	if !validBackupHost(in.Host) || in.Port < 1 || in.Port > 65535 || !backupUserPattern.MatchString(in.User) || !validBackupPath(in.Path) || !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupTarget{}, false
	}
	keys, ok := parseHostKeys(in.KnownHosts, in.Host, in.Port)
	if !ok {
		return BackupTarget{}, false
	}
	return BackupTarget{Host: in.Host, Port: in.Port, User: in.User, Path: in.Path, AppendOnly: in.AppendOnly, HostKeys: keys}, true
}

// validBackupOpen checks the form of an existing repository's address and
// password.
func validBackupOpen(in BackupOpenInput, actor string) (BackupTarget, bool) {
	if !repositoryPasswordPattern.MatchString(in.Password) {
		return BackupTarget{}, false
	}
	return validBackupTarget(in.target(), actor)
}

// validStoredTarget rechecks a target read back from the broker's state.
func validStoredTarget(t BackupTarget) bool {
	if !validBackupHost(t.Host) || t.Port < 1 || t.Port > 65535 || !backupUserPattern.MatchString(t.User) || !validBackupPath(t.Path) || len(t.HostKeys) == 0 || len(t.HostKeys) > maxHostKeys {
		return false
	}
	for _, k := range t.HostKeys {
		if c, _, ok := normalizeSSHKey(k); !ok || c != k || strings.Count(k, " ") != 1 {
			return false
		}
	}
	return true
}

// knownHostsFile is the broker's known_hosts for the target: every key
// under the alias ssh is told to check.
func knownHostsFile(t BackupTarget) []byte {
	var b strings.Builder
	for _, k := range t.HostKeys {
		b.WriteString(hostKeyAlias + " " + k + "\n")
	}
	return []byte(b.String())
}

// accountDatabases checks the databases named for an account: each carries
// the account's "<username>_" prefix, passes dbhost's identifier rule, and
// does not fall inside another account's prefix (bob's bob_x_wp would be
// inside account bob_x's). They come back sorted, without repeats.
func accountDatabases(names []string, username string, others []string) ([]string, bool) {
	if len(names) > maxBackupDatabases {
		return nil, false
	}
	prefix := username + "_"
	out := []string{}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || !strings.HasPrefix(name, prefix) || len(name) == len(prefix) || !validDatabaseName(name) {
			return nil, false
		}
		for _, other := range others {
			if other != username && strings.HasPrefix(name, other+"_") {
				return nil, false
			}
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out, true
}

// sshCommand is the ssh command restic starts for its connection to the
// storage. It is one string because restic takes it as an option and splits
// it into arguments itself, then starts the program directly: no shell runs
// it. Every part is a fixed word or a value checked to hold no space, quote
// or backslash, so the split gives back exactly args.
func sshCommand(args []string) (string, bool) {
	for _, a := range args {
		if !resticSafeArgumentSet.MatchString(a) {
			return "", false
		}
	}
	return strings.Join(args, " "), true
}

// sshArgs is the exact argument list up to the host: no configuration file
// but these options, only the broker's key, only the host keys in the
// broker's known_hosts under a fixed alias, no agent, no password prompt, no
// forwarding. knownHosts is the file in dir that holds the target's keys:
// known_hosts, or the candidate known_hosts.next while a new target is
// tried. "--" ends ssh's options before the host.
func sshArgs(dir, knownHosts string, t BackupTarget, more ...string) []string {
	return append([]string{sshPath,
		"-F", "/dev/null",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + dir + "/" + knownHosts,
		"-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "HostKeyAlias=" + hostKeyAlias,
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
		"-p", strconv.Itoa(t.Port),
		"-l", t.User,
	}, more...)
}

// sftpArgs asks the host for its SFTP service.
func sftpArgs(dir, knownHosts string, t BackupTarget) []string {
	return sshArgs(dir, knownHosts, t, "-s", "--", t.Host, "sftp")
}

// resticGlobal is what every restic run starts with: the repository, the
// ssh command, the broker's cache, and a wait for another run's lock.
//
// On an append-only target restic speaks its REST protocol over ssh with
// the rclone that the key's own line on the storage server starts. restic
// adds its repository's name to the command as the remote word; sshd puts
// it aside for the line's command. It asks for no limit of its own: that
// this server can only add has to come from the storage server.
func resticGlobal(dir, knownHosts string, t BackupTarget) ([]string, bool) {
	args, repo, option := sftpArgs(dir, knownHosts, t), "sftp::"+t.Path, "sftp.command="
	if t.AppendOnly {
		args, repo, option = sshArgs(dir, knownHosts, t, "--", t.Host), "rclone:"+lockRemoteWord, "rclone.program="
	}
	command, ok := sshCommand(args)
	if !ok {
		return nil, false
	}
	global := []string{"--repo", repo, "--option", option + command}
	if t.AppendOnly {
		// restic's own arguments for rclone: none.
		global = append(global, "--option", "rclone.args=")
	}
	return append(global, "--cache-dir", dir+"/cache", "--retry-lock", "10m"), true
}

// resticEnv holds no secret: the password is a file in dir only root can
// read, the broker's own or the one being tried (passwordNext).
func resticEnv(dir, password string) []string {
	return []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "HOME=" + dir, "TMPDIR=" + dir + "/tmp", "RESTIC_PASSWORD_FILE=" + dir + "/" + password}
}

// The broker's files for a target, and what they are called while a new
// one is tried: they take the place of the old only when it opens.
const (
	passwordFile   = "password"
	passwordNext   = "password.next"
	knownHosts     = "known_hosts"
	knownHostsNext = "known_hosts.next"
)

// openArgs prove that a password opens a repository, and change nothing
// there: not even a lock is written.
func openArgs() []string { return []string{"cat", "config", "--no-lock"} }

func accountTag(id string) string  { return "acct-" + id }
func databaseTag(db string) string { return "db-" + db }

// dumpDir is where an account's database dumps wait for restic. The path is
// fixed per account so restic finds the previous snapshot as its parent.
func dumpDir(dir, id string) string { return dir + "/dump/" + id }

// backupArgs leaves out the image of an app in a container: it is downloaded
// again. What the app keeps is in app-data, which is in. It also leaves out
// how the cron jobs' last runs ended, which is true only of now and here.
func backupArgs(a Account, dumps string, dbs []string) []string {
	tags := []string{"sifruno", accountTag(a.ID), siteTag(a.Domain)}
	for _, db := range dbs {
		tags = append(tags, databaseTag(db))
	}
	return []string{"backup", "--json", "--host", backupHost, "--tag", strings.Join(tags, ","), "--one-file-system", "--exclude", a.Home + "/" + containerFolder, "--exclude", a.Home + "/" + cronRunsFolder, a.Home, dumps}
}

func snapshotsArgs(id string) []string {
	return []string{"snapshots", "--json", "--no-lock", "--host", backupHost, "--tag", accountTag(id)}
}

// forgetOneArgs removes snapshots by their full IDs, as forgetArgs would.
func forgetOneArgs(ids []string) []string {
	return append([]string{"forget", "--json", "--prune"}, ids...)
}

// pruneList is what restic answers that forgetArgs would remove, by full ID.
func pruneList(out []byte) ([]string, bool) {
	var groups []struct {
		Remove []struct {
			ID string `json:"id"`
		} `json:"remove"`
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil, true // restic says nothing when there is no backup at all
	}
	start := strings.Index(string(out), "[")
	if start < 0 || json.NewDecoder(strings.NewReader(string(out[start:]))).Decode(&groups) != nil {
		return nil, false
	}
	var ids []string
	for _, g := range groups {
		for _, s := range g.Remove {
			if !snapshotIDPattern.MatchString(s.ID) {
				return nil, false
			}
			ids = append(ids, s.ID)
		}
	}
	return ids, true
}

func forgetArgs() []string {
	return []string{"forget", "--json", "--host", backupHost, "--keep-within", keepAllWithin, "--keep-daily", strconv.Itoa(keepDaily), "--keep-weekly", strconv.Itoa(keepWeekly), "--prune"}
}

// drillSubset names the week's share of the repository the drill reads.
func drillSubset(now time.Time) string {
	_, week := now.UTC().ISOWeek()
	return fmt.Sprintf("%d/%d", week%drillSubsets+1, drillSubsets)
}

// dumpArgs dumps one database as root over the socket. No option file is
// read. Tables and rows only: --skip-triggers, routines and events are off
// by default, and each view is left out by name; they go into a file of
// their own (backup_objects.go).
func dumpArgs(db string, views []string) []string {
	args := []string{"--no-defaults", "--protocol=socket", "--socket=" + mariadbSocket, "--user=root",
		"--single-transaction", "--skip-triggers", "--hex-blob", "--default-character-set=utf8mb4"}
	for _, view := range views {
		args = append(args, "--ignore-table="+db+"."+view)
	}
	return append(args, "--", db)
}

// rootSQLArgs runs SQL from stdin as root over the socket, no option file.
func rootSQLArgs() []string {
	return []string{"--no-defaults", "--protocol=socket", "--socket=" + mariadbSocket, "--user=root", "--batch", "--skip-column-names", "--raw"}
}

// importArgs loads a dump as the temporary user, from its own option file,
// into exactly one database. --binary-mode turns off the client's own
// commands (such as \! for a shell) while reading the dump. The connection
// starts as utf8mb4, the character set every dump made here is written in
// (dumpArgs): a dump with no SET NAMES line of its own (mysqldump --compact,
// a hand-made file) would otherwise be read in the client's own default,
// which refuses a 4-byte character. A dump that has the line keeps its own.
func importArgs(cnf, db string) []string {
	return []string{"--defaults-file=" + cnf, "--default-character-set=utf8mb4", "--binary-mode", "--batch", "--one-database", db}
}

// copyArgs copies the staged home into the account's home as the site user:
// recursive, links kept as links, mode (with ACLs), times and hard links
// kept, and an existing file replaced rather than written through.
func copyArgs(from, to string) []string {
	return []string{"-R", "-P", "--preserve=mode,timestamps,links", "--remove-destination", "-T", "--", from, to}
}

// validDatabaseName is dbhost.ValidateIdentifier's rule for a database
// (1 to 64 of [a-zA-Z0-9_]). The broker does not import dbhost, which is
// Linux-only, so this package keeps building for the client on every
// system; a test holds the two rules equal.
func validDatabaseName(s string) bool { return databaseNamePattern.MatchString(s) }

var databaseNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{1,64}$`)

// grantDatabase names exactly one database in a GRANT: "_" and "%" are
// wildcards there, so they are escaped, as dbhost.GrantDatabase does (a
// test holds the two equal), and the name is backquoted.
func grantDatabase(db string) string {
	return "`" + strings.NewReplacer("`", "``", `\`, `\\`, `_`, `\_`, `%`, `\%`).Replace(db) + "`"
}

func sqlString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// objectWords names, in plain plural words, the kinds dbObjectsSQL and
// cpsource.ObjectsSQL found ("view", "trigger", "routine", "event") or a
// backup holds (objectKinds, where a routine is a function or procedure):
// "views and triggers".
func objectWords(kinds []string) string {
	names := []string{}
	for _, k := range []struct{ kind, words string }{{"view", "views"}, {"trigger", "triggers"}, {"routine", "stored routines"}, {"function", "stored functions"}, {"procedure", "stored procedures"}, {"event", "events"}} {
		if slices.Contains(kinds, k.kind) {
			names = append(names, k.words)
		}
	}
	if len(names) == 0 {
		return "objects other than tables"
	}
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// dbObjectsSQL lists what a table-and-rows export would leave out, and
// whether the database exists at all. A backup keeps these too and lists
// them itself (listObjectsSQL).
func dbObjectsSQL(db string) string {
	q := sqlString(db)
	return "SELECT 'missing' FROM DUAL WHERE NOT EXISTS (SELECT 1 FROM information_schema.SCHEMATA WHERE SCHEMA_NAME=" + q + ")" +
		" UNION ALL SELECT 'view' FROM information_schema.VIEWS WHERE TABLE_SCHEMA=" + q +
		" UNION ALL SELECT 'trigger' FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=" + q +
		" UNION ALL SELECT 'routine' FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=" + q +
		" UNION ALL SELECT 'event' FROM information_schema.EVENTS WHERE EVENT_SCHEMA=" + q + ";\n"
}

// databaseContentsSQL lists a database's tables and views, the name in hex: it
// may hold any character.
func databaseContentsSQL(db string) string {
	return "SELECT IF(TABLE_TYPE='VIEW','view','table'), HEX(TABLE_NAME) FROM information_schema.TABLES WHERE TABLE_SCHEMA=" + sqlString(db) + " ORDER BY TABLE_NAME;\n"
}

// dropContentsSQL drops what databaseContentsSQL listed, for a client whose user
// may change that one database only.
func dropContentsSQL(listed string) (string, error) {
	var out strings.Builder
	out.WriteString("SET FOREIGN_KEY_CHECKS=0;\n")
	for line := range strings.Lines(listed) {
		kind, coded, _ := strings.Cut(strings.TrimSpace(line), "\t")
		name, err := hex.DecodeString(coded)
		if err != nil || len(name) == 0 || !utf8.Valid(name) || bytes.IndexByte(name, 0) >= 0 || kind != "table" && kind != "view" {
			return "", ErrUnavailable
		}
		out.WriteString("DROP " + strings.ToUpper(kind) + " IF EXISTS `" + strings.ReplaceAll(string(name), "`", "``") + "`;\n")
	}
	out.WriteString("SET FOREIGN_KEY_CHECKS=1;\n")
	return out.String(), nil
}

// restoreArgs restores a snapshot, or one folder of it, into target. The
// SELinux label of each file is not restored: the staged files take the
// staging folder's, and the copy gives the home's files the home's.
// --sparse writes runs of zeros as holes: a tenant's sparse file costs
// almost nothing under its quota and in the repository, and without it the
// restore would write it out in full on the server's own disk.
func restoreArgs(source, target string, verify bool) []string {
	args := []string{"restore", "--json", "--sparse", "--exclude-xattr", "security.selinux"}
	if verify {
		args = append(args, "--verify")
	}
	return append(args, source, "--target", target)
}

// restoreSizeArgs asks restic how much a whole snapshot restores to: every
// file at its full length and how many entries it holds.
func restoreSizeArgs(snapshot string) []string {
	return []string{"stats", "--json", "--mode", "restore-size", snapshot}
}

// parseRestoreSize reads restic stats --json. In this mode restic counts
// every file, folder and link as an entry, and leaves the count out when
// it is zero.
func parseRestoreSize(out []byte) (size, entries uint64, ok bool) {
	var s struct {
		TotalSize      *uint64 `json:"total_size"`
		TotalFileCount uint64  `json:"total_file_count"`
	}
	if json.Unmarshal(out, &s) != nil || s.TotalSize == nil {
		return 0, 0, false
	}
	return *s.TotalSize, s.TotalFileCount, true
}

// freeMargin is what must stay free on a filesystem of total bytes.
func freeMargin(total uint64) uint64 { return max(minFreeBytes, total/freeMarginPart) }

// roomLeft is how much may still be written to a filesystem with avail
// bytes free before its margin is reached.
func roomLeft(avail, total uint64) uint64 {
	if margin := freeMargin(total); avail > margin {
		return avail - margin
	}
	return 0
}

// restoreNeed is the disk a restore of size bytes in entries entries may
// take: every file at its full length, though --sparse writes only a sparse
// file's data, and one block more per entry for rounding up, so the
// estimate errs on the side of refusing.
func restoreNeed(size, entries, block uint64) uint64 {
	extra := entries * block
	if block != 0 && extra/block != entries || size+extra < size {
		return ^uint64(0)
	}
	return size + extra
}

// spaceForRestore refuses a restore or drill that would not leave the
// margin free on the staging filesystem.
func spaceForRestore(need, avail, total uint64) error {
	if need <= roomLeft(avail, total) {
		return nil
	}
	return &BackupError{Step: "space", Detail: "The backup needs up to " + byteSize(need) + " of disk to restore, and the server has " + byteSize(avail) + " free, of which " + byteSize(freeMargin(total)) + " must stay free for the server itself. Free up disk space on the server, then try again."}
}

// byteSize writes a size for a person: 1.5 GiB, 300 MiB, 12 KiB.
func byteSize(n uint64) string {
	units := []string{"bytes", "KiB", "MiB", "GiB", "TiB", "PiB"}
	value, unit := float64(n), 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatUint(n, 10) + " bytes"
	}
	return strconv.FormatFloat(value, 'f', 1, 64) + " " + units[unit]
}

// restorePrivileges are what a table-and-rows dump needs: no TRIGGER, no
// routine, event or view privilege, and nothing beyond the one database.
// Without SUPER or SET USER the user cannot name another DEFINER either.
const restorePrivileges = "SELECT, INSERT, UPDATE, DELETE, CREATE, DROP, ALTER, INDEX, LOCK TABLES, REFERENCES"

// temporaryUserLimit ends the CREATE USER of the broker's temporary database
// users. Each serves one client, which opens one connection.
const temporaryUserLimit = " WITH MAX_USER_CONNECTIONS 5"

// databaseExistsSQL counts the databases of exactly that name: 1 or 0.
func databaseExistsSQL(db string) string {
	return "SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME=" + sqlString(db) + ";\n"
}

// createRestoreUserSQL makes a temporary user granted only on the
// database. It never makes the database: the broker cannot tell whose a
// database it does not see would be, so a restore into one that is gone is
// refused before this runs. The statement travels on stdin, never in an
// argument.
func createRestoreUserSQL(db, user, password string) string {
	return "CREATE USER " + sqlString(user) + "@'localhost' IDENTIFIED BY " + sqlString(password) + temporaryUserLimit + ";\n" +
		"GRANT " + restorePrivileges + " ON " + grantDatabase(db) + ".* TO " + sqlString(user) + "@'localhost';\n"
}

func dropRestoreUserSQL(user string) string {
	return "DROP USER IF EXISTS " + sqlString(user) + "@'localhost';\n"
}

// restoreClientConfig is the temporary user's option file. The values are
// fixed-form (checked by the patterns above), so no escaping is needed.
func restoreClientConfig(user, password string) []byte {
	return []byte("[client]\nuser=" + user + "\npassword=" + password + "\nprotocol=socket\nsocket=" + mariadbSocket + "\n")
}

// resticSnapshot is restic's JSON for one snapshot.
type resticSnapshot struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Summary  struct {
		TotalFiles uint64 `json:"total_files_processed"`
		TotalBytes uint64 `json:"total_bytes_processed"`
	} `json:"summary"`
}

// parseSnapshots keeps the account's own snapshots, newest first. A
// snapshot counts only with this server's host name, the account's tag and
// exactly the account's two paths.
func parseSnapshots(out []byte, id, home, dumps string) ([]Snapshot, error) {
	var raw []resticSnapshot
	if json.Unmarshal(out, &raw) != nil || len(raw) > maxSnapshots {
		return nil, &BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}
	}
	items := []Snapshot{}
	for _, s := range raw {
		if !snapshotIDPattern.MatchString(s.ID) || s.Hostname != backupHost || !slices.Contains(s.Tags, accountTag(id)) {
			continue
		}
		paths := slices.Clone(s.Paths)
		sort.Strings(paths)
		want := []string{home, dumps}
		sort.Strings(want)
		if !slices.Equal(paths, want) {
			continue
		}
		items = append(items, snapshotOf(s))
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Time.After(items[j].Time) })
	return items, nil
}

// backupSummary is the last line restic backup --json prints.
type backupSummary struct {
	MessageType string    `json:"message_type"`
	SnapshotID  string    `json:"snapshot_id"`
	BackupStart time.Time `json:"backup_start"`
	TotalFiles  uint64    `json:"total_files_processed"`
	TotalBytes  uint64    `json:"total_bytes_processed"`
}

func parseBackupSummary(out []byte) (backupSummary, bool) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var s backupSummary
		if json.Unmarshal([]byte(lines[i]), &s) == nil && s.MessageType == "summary" {
			return s, snapshotIDPattern.MatchString(s.SnapshotID)
		}
	}
	return backupSummary{}, false
}

// parsePruneRemoved counts what restic forget removed across all groups.
func parsePruneRemoved(out []byte) int {
	var groups []struct {
		Remove []json.RawMessage `json:"remove"`
	}
	start := strings.Index(string(out), "[")
	if start < 0 || json.NewDecoder(strings.NewReader(string(out[start:]))).Decode(&groups) != nil {
		return 0
	}
	n := 0
	for _, g := range groups {
		n += len(g.Remove)
	}
	return n
}

// lsNode is one entry of restic ls --json.
type lsNode struct {
	MessageType string `json:"message_type"`
	Type        string `json:"type"`
	Path        string `json:"path"`
	Size        uint64 `json:"size"`
	LinkTarget  string `json:"linktarget"`
	ModTime     string `json:"mtime"`
}

func validBackupInput(in BackupInput, actor string) bool {
	return validText(in.Reason, 500) && validText(actor, 120) && len(in.Databases) <= maxBackupDatabases
}

func validRestoreInput(in RestoreInput, actor string) bool {
	return in.ExpectedRevision != 0 && snapshotIDPattern.MatchString(in.Snapshot) && (in.Files || len(in.Databases) > 0) && len(in.Databases) <= maxBackupDatabases && validText(in.Reason, 500) && validText(actor, 120)
}

// backupDetail is installDetail under the backup name: the end of a step's
// output, printable ASCII, secrets removed, at most 512 bytes.
func backupDetail(out []byte, secrets ...string) string { return installDetail(out, secrets...) }

func backupFailed(step string, out []byte, secrets ...string) error {
	return &BackupError{Step: step, Detail: backupDetail(out, secrets...)}
}

// errNotItsBackup: the storage answered, and has no such snapshot of the account.
var errNotItsBackup = &BackupError{Step: "snapshot", Detail: "That backup is not one of this site's backups."}

// alsoFailed is one error for two parts of a restore that may both have
// failed: the first one's step, and what both say.
func alsoFailed(first, second error) error {
	if first == nil {
		return second
	}
	var a, b *BackupError
	if errors.As(first, &a) && errors.As(second, &b) {
		return &BackupError{Step: a.Step, Detail: backupDetail([]byte(a.Detail + " Also: " + strings.TrimPrefix(b.Detail, restoredBut)))}
	}
	return first
}
