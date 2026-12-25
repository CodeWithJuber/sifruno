package hostaccounts

import (
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strings"

	"sifruno/internal/sitesource"
)

// Backups of websites whose hosting account is not on this server: those of
// a server that was lost, once its storage is opened here with its saved
// password, and those of a website deleted here. Only an admin sees them
// (the panel's Backup storage page), and the broker never lists or restores
// a snapshot of an account that is on this server this way: that one's
// backups belong to its own website.

// maxOldSnapshots bounds one listing of the whole storage: 11 snapshots a
// website, for about 1,800 websites.
const (
	maxOldSnapshots     = 20000
	maxOldSnapshotsList = 64 << 20
	// maxOldWebsitesAnswer is the client's limit for the same list.
	maxOldWebsitesAnswer = 16 << 20
)

// OldWebsite is one such website, with its backups, newest first. AccountID
// is the account it had. Domain is empty for backups made before Sifruno
// wrote the website's address on them.
type OldWebsite struct {
	AccountID string     `json:"account_id"`
	Username  string     `json:"username"`
	Domain    string     `json:"domain,omitempty"`
	Snapshots []Snapshot `json:"snapshots"`
}

// OldDatabase is a database of the backup and the one here it is loaded
// into, which must exist already.
type OldDatabase struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// OldRestoreInput restores a snapshot of another, former account into this
// account: its files, and the databases it names.
type OldRestoreInput struct {
	ExpectedRevision uint64        `json:"expected_revision"`
	AccountID        string        `json:"account_id"`
	Snapshot         string        `json:"snapshot"`
	Databases        []OldDatabase `json:"databases"`
	Reason           string        `json:"reason"`
}

// What a restore found out about how the website's files name their
// database (OldRestoreResult.Config).
const (
	// ConfigNone: no wp-config.php, so no WordPress website the broker can
	// point at its database.
	ConfigNone = "none"
	// ConfigWordPress: wp-config.php names the database here, and its user
	// here has the password it holds.
	ConfigWordPress = "wordpress"
	// ConfigUnread: a wp-config.php that names its database in a way the
	// broker does not read, or names one that was not restored here.
	ConfigUnread = "unread"
)

// OldRestoreResult says what was restored.
type OldRestoreResult struct {
	Snapshot  string        `json:"snapshot"`
	Databases []OldDatabase `json:"databases"`
	Config    string        `json:"config"`
}

// oldBackup is where the engine finds what a restore reads when the
// snapshot is a former account's: that account, and for each database here
// its name in the backup.
type oldBackup struct {
	account string
	names   map[string]string
}

// name is the database's name in the backup: its own, unless the backup is
// a former account's.
func (o *oldBackup) name(db string) string {
	if o == nil {
		return db
	}
	return o.names[db]
}

// renamed gives the new name of each database that is called something else
// here, by its name in the backup.
func (o *oldBackup) renamed() map[string]string {
	names := map[string]string{}
	if o != nil {
		for db, name := range o.names {
			if name != db {
				names[name] = db
			}
		}
	}
	return names
}

// siteTag carries the website's address on its snapshots, so an admin can
// find them when the account is gone.
func siteTag(domain string) string { return "site-" + domain }

// oldSnapshotsArgs lists every snapshot Sifruno made in the storage.
func oldSnapshotsArgs() []string {
	return []string{"snapshots", "--json", "--no-lock", "--host", backupHost, "--tag", "sifruno"}
}

// snapshotAccount reads whose snapshot this is and where in it the home and
// the dumps are. A snapshot not in the form backupArgs gives is no
// website's.
func snapshotAccount(s resticSnapshot) (id, home, dumps string, ok bool) {
	if !snapshotIDPattern.MatchString(s.ID) || s.Hostname != backupHost || len(s.Paths) != 2 {
		return "", "", "", false
	}
	for _, tag := range s.Tags {
		if account, found := strings.CutPrefix(tag, "acct-"); found {
			if id != "" || !idPattern.MatchString(account) {
				return "", "", "", false
			}
			id = account
		}
	}
	if id == "" {
		return "", "", "", false
	}
	for _, p := range s.Paths {
		switch {
		case !validBackupPath(p):
			return "", "", "", false
		case strings.HasSuffix(p, "/backup/dump/"+id):
			dumps = p
		case validUsername(path.Base(p)):
			home = p
		}
	}
	return id, home, dumps, home != "" && dumps != ""
}

func snapshotOf(s resticSnapshot) Snapshot {
	dbs := []string{}
	for _, tag := range s.Tags {
		if db, ok := strings.CutPrefix(tag, "db-"); ok && validDatabaseName(db) {
			dbs = append(dbs, db)
		}
	}
	sort.Strings(dbs)
	return Snapshot{ID: s.ID, Time: s.Time.UTC(), Bytes: s.Summary.TotalBytes, Files: s.Summary.TotalFiles, Databases: dbs}
}

// parseOldSnapshots groups the storage's snapshots by the account they were
// made of, leaving out every account that is on this server (here). The
// user name and address are the newest snapshot's that has them. Websites
// come by address, then user name.
func parseOldSnapshots(out []byte, here []string) ([]OldWebsite, error) {
	var raw []resticSnapshot
	if json.Unmarshal(out, &raw) != nil || len(raw) > maxOldSnapshots {
		return nil, &BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}
	}
	sort.SliceStable(raw, func(i, j int) bool { return raw[i].Time.After(raw[j].Time) })
	sites := map[string]*OldWebsite{}
	for _, s := range raw {
		id, home, _, ok := snapshotAccount(s)
		if !ok || slices.Contains(here, id) {
			continue
		}
		site := sites[id]
		if site == nil {
			site = &OldWebsite{AccountID: id, Username: path.Base(home)}
			sites[id] = site
		}
		for _, tag := range s.Tags {
			if domain, found := strings.CutPrefix(tag, "site-"); found && site.Domain == "" && validDomain(domain) {
				site.Domain = domain
			}
		}
		site.Snapshots = append(site.Snapshots, snapshotOf(s))
	}
	items := make([]OldWebsite, 0, len(sites))
	for _, site := range sites {
		items = append(items, *site)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if (a.Domain == "") != (b.Domain == "") {
			return a.Domain != ""
		}
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Username != b.Username {
			return a.Username < b.Username
		}
		return a.AccountID < b.AccountID
	})
	return items, nil
}

// findOldSnapshot finds a former account's snapshot by its full ID, with
// the folders in it to restore from.
func findOldSnapshot(out []byte, account, id string) (snap Snapshot, home, dumps string, err error) {
	var raw []resticSnapshot
	if json.Unmarshal(out, &raw) != nil || len(raw) > maxOldSnapshots {
		return Snapshot{}, "", "", &BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}
	}
	for _, s := range raw {
		if s.ID != id {
			continue
		}
		if owner, h, d, ok := snapshotAccount(s); ok && owner == account {
			return snapshotOf(s), h, d, nil
		}
	}
	return Snapshot{}, "", "", &BackupError{Step: "snapshot", Detail: "That backup is not in the backup storage any more, or is not a backup of that website."}
}

func validOldRestore(in OldRestoreInput, actor string) bool {
	if in.ExpectedRevision == 0 || !idPattern.MatchString(in.AccountID) || !snapshotIDPattern.MatchString(in.Snapshot) || len(in.Databases) > maxBackupDatabases || !validText(in.Reason, 500) || !validText(actor, 120) {
		return false
	}
	from, to := map[string]bool{}, map[string]bool{}
	for _, d := range in.Databases {
		if !validDatabaseName(d.From) || !validDatabaseName(d.To) || from[d.From] || to[d.To] {
			return false
		}
		from[d.From], to[d.To] = true, true
	}
	return true
}

// siteConfig is a restored wp-config.php the broker points at the database
// here: the database and user it is to name, that user's present password
// hash, and the hash of the password the file holds.
type siteConfig struct {
	db, user, hash, password string
}

// oldConfig matches a wp-config.php to a database the restore loads: the
// one it names in the backup. ok is false when it names none of them on
// this server's MariaDB, or holds no password.
func oldConfig(c sitesource.WPConfig, old *oldBackup) (siteConfig, bool) {
	if !c.LocalDatabase() || c.Password == "" {
		return siteConfig{}, false
	}
	for db, name := range old.names {
		if name == c.Name {
			return siteConfig{db: db, password: c.NativeHash()}, true
		}
	}
	return siteConfig{}, false
}
