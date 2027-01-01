package hostaccounts

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Server copies: the panel's and the broker's own state in the backup
// storage, for the day the server is lost (docs/installation.md, "Rebuild on
// a new server"). A copy is one snapshot of a folder made for it:
//
//	accounts.json      what each website was, to make it again by hand
//	panel-state.tar    the panel's state, as the panel packed it
//	broker/            hostaccounts.db and the marker files
//	install-options    the installer's options, when it saved any
//
// It never holds the storage password, the broker's SSH key or any
// website's files.

const (
	// PanelStatePath is the panel's state folder, fixed by the installer.
	PanelStatePath = "/var/lib/sifpanel/state"
	// PanelCopyName is the file in it the panel packs its state into before
	// it asks for a server copy, and removes afterwards. It is the one file
	// of the panel's the broker reads, so root never walks a folder the
	// panel's user can change under it.
	PanelCopyName = "server-copy.tar"
	// MaxPanelCopyBytes bounds that file.
	MaxPanelCopyBytes = 1 << 30

	installOptionsPath = "/etc/sifruno/install-options"
	maxInstallOptions  = 64 << 10

	serverCopyTag      = "server-state"
	serverCopyAccounts = "accounts.json"
	serverCopyPanel    = "panel-state.tar"
	serverCopyBroker   = "broker"
	serverCopyOptions  = "install-options"
)

// ServerCopyInput asks for a copy of the panel's and the broker's state.
type ServerCopyInput struct {
	Reason string `json:"reason"`
}

// ServerCopy is one copy in the storage. ThisServer says this server made
// it; another server's copies stay beside it in the same storage.
type ServerCopy struct {
	ID         string    `json:"id"`
	Time       time.Time `json:"time"`
	Files      uint64    `json:"files"`
	Bytes      uint64    `json:"bytes"`
	ThisServer bool      `json:"this_server"`
}

// serverCopyAccount is a website in a copy's accounts.json: what an admin
// needs to make it again, all of it already shown in the panel.
type serverCopyAccount struct {
	Username   string         `json:"username"`
	Domain     string         `json:"domain"`
	State      string         `json:"state"`
	Plan       string         `json:"plan"`
	Limits     AccountLimits  `json:"limits"`
	PHPVersion string         `json:"php_version,omitempty"`
	QuotaMiB   int            `json:"quota_mib,omitempty"`
	PlainHTTP  bool           `json:"plain_http,omitempty"`
	Aliases    []string       `json:"aliases,omitempty"`
	Redirects  []SiteRedirect `json:"redirects,omitempty"`
	// Protected are the folders with a password, whose users get new ones on
	// the new server, and Blocked the addresses the website refuses.
	Protected []ProtectedFolder `json:"protected_folders,omitempty"`
	Blocked   []BlockedNetwork  `json:"blocked_addresses,omitempty"`
	SSHKeys   []string          `json:"ssh_keys,omitempty"`
	Cron      []CronJob         `json:"cron,omitempty"`
}

// serverState is what the store gives a copy.
type serverState struct {
	// panelUID owns the panel's packed file.
	panelUID uint32
	accounts []byte
	// broker calls take with the broker's database, size bytes long, as one
	// transaction reads it, while no account can change.
	broker func(take func(database io.WriterTo, size int64) error) error
}

func validServerCopy(in ServerCopyInput, actor string) bool {
	return validText(in.Reason, 500) && validText(actor, 120)
}

// serverCopyDir is the folder a copy is made in and restic records. The
// server's own ID is part of it, so restic forget counts each server's
// copies by themselves and a new server never takes the old one's place.
func serverCopyDir(dir, server string) string { return dir + "/server/" + server }

func serverCopyArgs(folder string) []string {
	return []string{"backup", "--json", "--host", backupHost, "--tag", "sifruno," + serverCopyTag, folder}
}

func serverCopiesArgs() []string {
	return []string{"snapshots", "--json", "--no-lock", "--host", backupHost, "--tag", serverCopyTag}
}

var serverIDPattern = regexp.MustCompile(`^[a-f0-9]{16}$`)

// serverCopyOf reads which server's copy a snapshot is. One not in the form
// serverCopyArgs gives is no server's copy.
func serverCopyOf(s resticSnapshot) (server string, ok bool) {
	if !snapshotIDPattern.MatchString(s.ID) || s.Hostname != backupHost || !slices.Contains(s.Tags, serverCopyTag) || len(s.Paths) != 1 || !validBackupPath(s.Paths[0]) {
		return "", false
	}
	parent, server, found := strings.Cut(s.Paths[0], "/backup/server/")
	return server, found && parent != "" && serverIDPattern.MatchString(server)
}

// parseServerCopies lists the server copies, newest first. server is this
// server's ID.
func parseServerCopies(out []byte, server string) ([]ServerCopy, error) {
	var raw []resticSnapshot
	if json.Unmarshal(out, &raw) != nil {
		return nil, &BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}
	}
	items := []ServerCopy{}
	for _, s := range raw {
		from, ok := serverCopyOf(s)
		if !ok {
			continue
		}
		shot := snapshotOf(s)
		items = append(items, ServerCopy{ID: shot.ID, Time: shot.Time, Files: shot.Files, Bytes: shot.Bytes, ThisServer: from == server})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Time.After(items[j].Time) })
	return items, nil
}

// serverCopySource names the folder of one server copy for restic restore,
// so the copy's own files come out and not the folders above them. Any other
// snapshot is refused.
func serverCopySource(out []byte, id string) (string, error) {
	var raw []resticSnapshot
	if json.Unmarshal(out, &raw) != nil {
		return "", &BackupError{Step: "snapshot", Detail: "restic's snapshot list could not be read"}
	}
	for _, s := range raw {
		if _, ok := serverCopyOf(s); ok && s.ID == id {
			return id + ":" + s.Paths[0], nil
		}
	}
	return "", ErrNotFound
}

// BackupServer copies the panel's and the broker's state to the storage. The
// panel packs its own state first (PanelCopyName).
func (c *client) BackupServer(ctx context.Context, in ServerCopyInput, actor string) (ServerCopy, error) {
	if !validServerCopy(in, actor) {
		return ServerCopy{}, ErrInvalid
	}
	var out ServerCopy
	err := c.send(ctx, c.long, "POST", "/v1/backup/server", struct {
		Input ServerCopyInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}
