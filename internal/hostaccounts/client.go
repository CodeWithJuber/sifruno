package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type client struct {
	socket     string
	http       *http.Client
	slow       *http.Client // the WordPress install, which takes minutes
	long       *http.Client // backups, restores, drills and prunes: up to two hours
	configured bool
}

func NewClient(socket string) Service {
	c := &client{socket: socket, configured: runtime.GOOS == "linux" && validSocketName(socket)}
	c.http = &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return connectBroker(ctx, c.socket) }}}
	slow := *c.http
	slow.Timeout = wordpressTimeout + 2*time.Minute
	c.slow = &slow
	long := *c.http
	long.Timeout = backupTimeout + 2*time.Minute
	c.long = &long
	return c
}
func validSocketName(s string) bool {
	return s != "" && len(s) <= 100 && filepath.IsAbs(s) && filepath.Clean(s) == s && !strings.ContainsAny(s, "\x00\r\n")
}
func (c *client) Capability(ctx context.Context) (Capability, error) {
	if ctx == nil {
		return Capability{}, ErrInvalid
	}
	if !c.configured {
		return unavailable("linux_broker_not_configured"), nil
	}
	var out Capability
	err := c.request(ctx, "GET", "/v1/capability", nil, &out)
	if err != nil {
		return unavailable("linux_broker_unavailable"), nil
	}
	return out, nil
}
func (c *client) List(ctx context.Context) ([]Account, error) {
	var out struct {
		Items []Account `json:"items"`
	}
	err := c.requestBounded(ctx, "GET", "/v1/accounts", nil, &out, maxListResponseBytes)
	if err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []Account{}
	}
	if len(out.Items) > MaxAccounts {
		return nil, ErrUnavailable
	}
	return out.Items, nil
}
func (c *client) Create(ctx context.Context, in CreateInput, actor string) (Account, error) {
	if !validCreate(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// A create writes the account's slice limits and may reload systemd,
	// which can take minutes on a busy host, so it has the slow limit.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts", struct {
		Input CreateInput `json:"input"`
		Actor string      `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}
func (c *client) SetState(ctx context.Context, id string, in StateInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validState(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// Suspending or resuming an account with a live site rewrites the web
	// server's config, which can take minutes on a busy host. A 422
	// web_rejected answer means that config failed its test and was restored:
	// the account is unchanged.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/state", struct {
		Input StateInput `json:"input"`
		Actor string     `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}
func (c *client) SetPlan(ctx context.Context, id string, in PlanInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validPlan(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// New limits for an account with a live site rewrite the web server's
	// config, which can take minutes on a busy host. A 422 web_rejected
	// answer means that config failed its test and was restored, and 503
	// unavailable that the limits could not be applied: either way the
	// account is unchanged.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/plan", struct {
		Input PlanInput `json:"input"`
		Actor string    `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}
func (c *client) Delete(ctx context.Context, id string, in DeleteInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validDelete(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	// A delete first rewrites the web server's config, which can take
	// minutes on a busy host. A 409 delete_busy answer means the account's
	// processes kept running, so nothing was removed: ErrDeleteBusy.
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/delete", struct {
		Input DeleteInput `json:"input"`
		Actor string      `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// AbandonCreate asks the broker to remove what an unfinished create made
// and end it. A 409 abandon_refused answer comes back as an
// *AbandonRefusedError naming why: nothing was removed. It runs userdel and
// may wait on the account's processes, so it has the slow limit.
func (c *client) AbandonCreate(ctx context.Context, id string, in AbandonCreateInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validAbandon(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/abandon-create", struct {
		Input AbandonCreateInput `json:"input"`
		Actor string             `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// FinishDelete asks the broker to finish a delete that no start could
// finish. A 409 delete_refused answer comes back as a *DeleteRefusedError
// naming why: nothing was removed. It runs userdel and may wait on the
// account's processes, so it has the slow limit.
func (c *client) FinishDelete(ctx context.Context, id string, in FinishDeleteInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validFinish(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/finish-delete", struct {
		Input FinishDeleteInput `json:"input"`
		Actor string            `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// AdoptPublicHTML asks the broker to record the account's current
// public_html as its site folder. A 409 conflict answer means the folder is
// missing, a link, or not the account's, or the revision moved; 503
// recovery means what only root controls changed too. Either way nothing
// changed.
func (c *client) AdoptPublicHTML(ctx context.Context, id string, in AdoptInput, actor string) (Account, error) {
	if !idPattern.MatchString(id) || !validAdopt(in, actor) {
		return Account{}, ErrInvalid
	}
	var out Account
	err := c.request(ctx, "POST", "/v1/accounts/"+id+"/public-html", struct {
		Input AdoptInput `json:"input"`
		Actor string     `json:"actor"`
	}{in, actor}, &out)
	return out, err
}

// maxResponseBytes bounds every broker answer except the account list, whose
// size grows with the inventory: one account is well under 16 KiB of JSON,
// with its site's aliases and its certificate's domains (up to 16 names of
// 253 bytes each).
const maxResponseBytes = 256 << 10
const maxListResponseBytes = MaxAccounts * (16 << 10)

func (c *client) SSHKeys(ctx context.Context, id string) (SSHKeysResult, error) {
	if !idPattern.MatchString(id) {
		return SSHKeysResult{}, ErrInvalid
	}
	var out SSHKeysResult
	err := c.request(ctx, "GET", "/v1/accounts/"+id+"/ssh-keys", nil, &out)
	return out, err
}

func (c *client) SetSSHKeys(ctx context.Context, id string, in SSHKeysInput, actor string) (SSHKeysResult, error) {
	if _, _, ok := normalizeSSHKeys(in.Keys); !ok || !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(in.Reason, 500) || !validText(actor, 120) {
		return SSHKeysResult{}, ErrInvalid
	}
	if in.Keys == nil {
		in.Keys = []string{}
	}
	var out SSHKeysResult
	err := c.request(ctx, "POST", "/v1/accounts/"+id+"/ssh-keys", struct {
		Input SSHKeysInput `json:"input"`
		Actor string       `json:"actor"`
	}{in, actor}, &out)
	return out, err
}

// SetWeb asks the broker to make the account's site live. A 422
// web_rejected answer means the new config failed its test and was restored:
// the account is unchanged.
func (c *client) SetWeb(ctx context.Context, id string, in WebInput, actor string) (WebResult, error) {
	if !idPattern.MatchString(id) || !validWebState(WebState{PHPVersion: in.PHPVersion, QuotaMiB: in.QuotaMiB}) || in.ExpectedRevision == 0 || !validText(in.Reason, 500) || !validText(actor, 120) {
		return WebResult{}, ErrInvalid
	}
	var out WebResult
	// The apply can take minutes on a busy host (the broker allows four).
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/web", struct {
		Input WebInput `json:"input"`
		Actor string   `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// SetCertificate asks the broker to install a certificate and key for the
// account's live site. A 422 certificate_rejected answer means the leaf does
// not name the account's domain, names one the site does not have, or is
// not valid now; 422 web_rejected means the config with it failed its test
// and was restored. Either way the account is unchanged.
func (c *client) SetCertificate(ctx context.Context, id string, in CertificateInput, actor string) (CertificateResult, error) {
	if !idPattern.MatchString(id) || !validCertificateInput(in, actor) {
		return CertificateResult{}, ErrInvalid
	}
	var out CertificateResult
	// The install runs the web apply, which can take minutes on a busy host.
	err := c.exchange(ctx, c.slow, "POST", "/v1/accounts/"+id+"/certificate", struct {
		Input CertificateInput `json:"input"`
		Actor string           `json:"actor"`
	}{in, actor}, maxCertificateRequestBytes, &out, maxResponseBytes)
	return out, err
}

// InstallWordPress asks the broker to install WordPress into the account's
// live site. A failed WP-CLI step comes back as an *InstallError.
func (c *client) InstallWordPress(ctx context.Context, id string, in WordPressInput, actor string) (WordPressResult, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validSecret(in.AdminPassword) || !validSecret(in.DBPassword) || !validText(actor, 120) {
		return WordPressResult{}, ErrInvalid
	}
	var out WordPressResult
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/wordpress", struct {
		Input WordPressInput `json:"input"`
		Actor string         `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// InstallApp asks the broker to install a listed app into the account's
// live, empty site.
func (c *client) InstallApp(ctx context.Context, id string, in AppInput, actor string) (AppResult, error) {
	if !idPattern.MatchString(id) || !validText(actor, 120) || in.ExpectedRevision == 0 || !validSecret(in.AdminPassword) || !validSecret(in.DBPassword) {
		return AppResult{}, ErrInvalid
	}
	if _, ok := AppByID(in.App); !ok {
		return AppResult{}, ErrInvalid
	}
	long := *c.slow
	long.Timeout = appTimeout + 2*time.Minute
	var out AppResult
	err := c.send(ctx, &long, "POST", "/v1/accounts/"+id+"/app", struct {
		Input AppInput `json:"input"`
		Actor string   `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// WordPressUpdates asks the broker to check the account's live WordPress
// site for updates. What comes back is checked again here: a list with an
// entry this check would not have kept means the answer is not one to show.
func (c *client) WordPressUpdates(ctx context.Context, id string, in WordPressUpdatesInput, actor string) (WordPressUpdates, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(actor, 120) {
		return WordPressUpdates{}, ErrInvalid
	}
	var out WordPressUpdates
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/wordpress-updates", struct {
		Input WordPressUpdatesInput `json:"input"`
		Actor string                `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return WordPressUpdates{}, err
	}
	if !validWordPressUpdates(out) {
		return WordPressUpdates{}, ErrUnavailable
	}
	return out, nil
}

// UpdateWordPress asks the broker to update the parts named in the
// account's live WordPress site. The input is checked here too, so a bad
// name never reaches the broker.
func (c *client) UpdateWordPress(ctx context.Context, id string, in UpdateWordPressInput, actor string) (UpdateWordPressResult, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(actor, 120) || !validUpdateWordPress(in) {
		return UpdateWordPressResult{}, ErrInvalid
	}
	var out UpdateWordPressResult
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/wordpress-update", struct {
		Input UpdateWordPressInput `json:"input"`
		Actor string               `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return UpdateWordPressResult{}, err
	}
	if out.Version != "" && !wpVersionPattern.MatchString(out.Version) {
		return UpdateWordPressResult{}, ErrUnavailable
	}
	return out, nil
}

// WordPressLogin asks the broker for one sign-in to the account's live
// WordPress. The broker gets the secret's SHA-256, never the secret. What
// comes back is checked again here: a sign-in page or a list to choose from.
func (c *client) WordPressLogin(ctx context.Context, id string, in WordPressLoginInput, actor string) (WordPressLogin, error) {
	if !idPattern.MatchString(id) || !validWordPressLogin(in) || !validText(actor, 120) {
		return WordPressLogin{}, ErrInvalid
	}
	var out WordPressLogin
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/wordpress-login", struct {
		Input WordPressLoginInput `json:"input"`
		Actor string              `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return WordPressLogin{}, err
	}
	if !validWordPressLoginAnswer(out) {
		return WordPressLogin{}, ErrUnavailable
	}
	return out, nil
}

// InstallPlaceholder asks the broker to put the placeholder page into the
// account's live site if its public_html is empty. A failed PHP run comes
// back as an *InstallError for the "placeholder" step.
func (c *client) InstallPlaceholder(ctx context.Context, id string, in PlaceholderInput, actor string) (PlaceholderResult, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || !validText(actor, 120) {
		return PlaceholderResult{}, ErrInvalid
	}
	var out PlaceholderResult
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/placeholder", struct {
		Input PlaceholderInput `json:"input"`
		Actor string           `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// BackupStatus reads the broker's backup key, readiness and target. The
// first call makes the key pair and the repository password.
// PHPStatus lists the PHP versions installed here, those the broker can
// install, a running install and the newest journal rows.
func (c *client) PHPStatus(ctx context.Context) (PHPStatus, error) {
	var out PHPStatus
	err := c.request(ctx, "GET", "/v1/php", nil, &out)
	return out, err
}

// InstallPHP installs one version from the list. A failed dnf run comes
// back as a *PHPInstallError with the end of its output; another install
// running is ErrConflict.
func (c *client) InstallPHP(ctx context.Context, in PHPInstallInput, actor string) (PHPInstallResult, error) {
	if !validPHPInstall(in, actor) {
		return PHPInstallResult{}, ErrInvalid
	}
	var out PHPInstallResult
	err := c.send(ctx, c.slow, "POST", "/v1/php/install", struct {
		Input PHPInstallInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// DNSZone reads the account's zone. What comes back is checked again
// here, as the WordPress check's is.
func (c *client) DNSZone(ctx context.Context, id string) (DNSZone, error) {
	if !idPattern.MatchString(id) {
		return DNSZone{}, ErrInvalid
	}
	var out DNSZone
	if err := c.send(ctx, c.slow, "GET", "/v1/accounts/"+id+"/dns", nil, &out, dnsResponseBytes); err != nil {
		return DNSZone{}, err
	}
	return checkedDNSZone(out, id)
}

// EnableDNS makes the account's zone with its first records.
func (c *client) EnableDNS(ctx context.Context, id string, in EnableDNSInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || !validEnableDNS(in, actor) {
		return DNSZone{}, ErrInvalid
	}
	return c.dnsChange(ctx, id, "enable", in, actor, MaxRequestBytes)
}

// SetDNSRecords replaces one record set of the account's zone, or with no
// values removes it. The broker checks the set against the zone's domain.
func (c *client) SetDNSRecords(ctx context.Context, id string, in DNSRecordsInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) || !slices.Contains(dnsTypes, in.Type) || !validDNSRecordsCustomer(in) {
		return DNSZone{}, ErrInvalid
	}
	// Checked here as well as in the broker: a set far over the bound is
	// also over the size of a request, which is refused unread as invalid.
	if dnsSetBytes(in.Type, in.Values) > maxDNSSetBytes {
		return DNSZone{}, ErrDNSSetTooLarge
	}
	return c.dnsChange(ctx, id, "records", in, actor, maxDNSRecordsRequestBytes)
}

// SetDNSNameservers makes the account's zone name the two name servers.
func (c *client) SetDNSNameservers(ctx context.Context, id string, in DNSNameserversInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || !validDNSNameserversInput(in, actor) {
		return DNSZone{}, ErrInvalid
	}
	return c.dnsChange(ctx, id, "nameservers", in, actor, MaxRequestBytes)
}

// SignDNS signs the account's zone with DNSSEC.
func (c *client) SignDNS(ctx context.Context, id string, in SignDNSInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) {
		return DNSZone{}, ErrInvalid
	}
	return c.dnsChange(ctx, id, "sign", in, actor, MaxRequestBytes)
}

// UnsignDNS stops signing the account's zone and deletes its keys.
func (c *client) UnsignDNS(ctx context.Context, id string, in UnsignDNSInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) {
		return DNSZone{}, ErrInvalid
	}
	return c.dnsChange(ctx, id, "unsign", in, actor, MaxRequestBytes)
}

// DisableDNS removes the account's zone with every record in it.
func (c *client) DisableDNS(ctx context.Context, id string, in DisableDNSInput, actor string) (DNSZone, error) {
	if !idPattern.MatchString(id) || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) {
		return DNSZone{}, ErrInvalid
	}
	return c.dnsChange(ctx, id, "disable", in, actor, MaxRequestBytes)
}

func (c *client) dnsChange(ctx context.Context, id, op string, in any, actor string, inputLimit int) (DNSZone, error) {
	var out DNSZone
	err := c.exchange(ctx, c.slow, "POST", "/v1/accounts/"+id+"/dns/"+op, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{in, actor}, inputLimit, &out, dnsResponseBytes)
	if err != nil {
		return DNSZone{}, err
	}
	return checkedDNSZone(out, id)
}

// checkedDNSZone refuses an answer the broker would not have given: a bad
// domain, a name outside the zone, a value past the bounds, a key that is
// none, a journal row of another account.
func checkedDNSZone(z DNSZone, id string) (DNSZone, error) {
	if !validDomain(z.Domain) || z.RecordSets == nil || z.Recent == nil || len(z.RecordSets) > maxDNSRecordSets ||
		!z.Available && (z.Hosted || len(z.RecordSets) > 0) || !z.Hosted && (z.Serial != 0 || len(z.RecordSets) > 0) || z.Unanswered && z.Hosted || !validDNSSigning(z) {
		return DNSZone{}, ErrUnavailable
	}
	for _, set := range z.RecordSets {
		if _, ok := dnsAbsolute(set.Name, z.Domain); !ok || set.Type == "" || len(set.Type) > 10 || len(set.Values) == 0 || len(set.Values) > maxDNSValues {
			return DNSZone{}, ErrUnavailable
		}
		for _, v := range set.Values {
			if v == "" || len(v) > maxDNSText*2 || !utf8.ValidString(v) {
				return DNSZone{}, ErrUnavailable
			}
		}
	}
	for _, e := range z.Recent {
		if !e.valid() || e.AccountID != id || e.Domain != z.Domain {
			return DNSZone{}, ErrUnavailable
		}
	}
	return z, nil
}

// UpdateStatus reads the running or last update of Sifruno.
func (c *client) UpdateStatus(ctx context.Context) (UpdateStatus, error) {
	var out UpdateStatus
	err := c.request(ctx, "GET", "/v1/update", nil, &out)
	return out, err
}

// StartUpdate starts the update to one release and answers the status
// once the updater runs. One that did not start comes back as an
// *UpdateStartError; one already running is ErrConflict; a release not
// newer than the broker's is ErrUpdateNotNewer.
func (c *client) StartUpdate(ctx context.Context, in UpdateInput, actor string) (UpdateStatus, error) {
	if !validUpdate(in, actor) {
		return UpdateStatus{}, ErrInvalid
	}
	var out UpdateStatus
	err := c.request(ctx, "POST", "/v1/update", struct {
		Input UpdateInput `json:"input"`
		Actor string      `json:"actor"`
	}{in, actor}, &out)
	return out, err
}

func (c *client) BackupStatus(ctx context.Context) (BackupStatus, error) {
	var out BackupStatus
	err := c.request(ctx, "GET", "/v1/backup", nil, &out)
	return out, err
}

// SetBackupTarget points backups at an SFTP storage server. A failed step
// (the server not reached, a repository the password does not open) comes
// back as a *BackupError, with nothing changed.
func (c *client) SetBackupTarget(ctx context.Context, in BackupTargetInput, actor string) (BackupTargetResult, error) {
	if _, ok := validBackupTarget(in, actor); !ok {
		return BackupTargetResult{}, ErrInvalid
	}
	var out BackupTargetResult
	err := c.send(ctx, c.slow, "POST", "/v1/backup/target", struct {
		Input BackupTargetInput `json:"input"`
		Actor string            `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// OpenBackupTarget points backups at a repository made with another
// password, which the broker proves first. A refusal or a failed step comes
// back as a *BackupError, with nothing changed; no answer carries the
// password.
func (c *client) OpenBackupTarget(ctx context.Context, in BackupOpenInput, actor string) (BackupStatus, error) {
	if _, ok := validBackupOpen(in, actor); !ok {
		return BackupStatus{}, ErrInvalid
	}
	var out BackupStatus
	err := c.send(ctx, c.slow, "POST", "/v1/backup/open", struct {
		Input BackupOpenInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// CheckBackupLock asks an append-only storage now whether this server could
// delete there. The answer is in the status's Lock, also when the storage
// was not reached; an SFTP storage is a *BackupError.
func (c *client) CheckBackupLock(ctx context.Context, in BackupLockInput, actor string) (BackupStatus, error) {
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupStatus{}, ErrInvalid
	}
	var out BackupStatus
	err := c.send(ctx, c.slow, "POST", "/v1/backup/lock-check", struct {
		Input BackupLockInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// ShowBackupPassword reads the repository password again. The broker gives
// it only while a target is set and the admin has not confirmed saving it;
// after that it answers ErrConflict.
func (c *client) ShowBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupPassword, error) {
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupPassword{}, ErrInvalid
	}
	var out BackupPassword
	err := c.send(ctx, c.http, "POST", "/v1/backup/password", struct {
		Input BackupPasswordInput `json:"input"`
		Actor string              `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// ConfirmBackupPassword records that the admin saved the repository
// password; no later answer carries it.
func (c *client) ConfirmBackupPassword(ctx context.Context, in BackupPasswordInput, actor string) (BackupStatus, error) {
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return BackupStatus{}, ErrInvalid
	}
	var out BackupStatus
	err := c.send(ctx, c.http, "POST", "/v1/backup/password-saved", struct {
		Input BackupPasswordInput `json:"input"`
		Actor string              `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// BackupAccount backs up the account's home and the named databases.
func (c *client) BackupAccount(ctx context.Context, id string, in BackupInput, actor string) (Snapshot, error) {
	if !idPattern.MatchString(id) || !validBackupInput(in, actor) {
		return Snapshot{}, ErrInvalid
	}
	if in.Databases == nil {
		in.Databases = []string{}
	}
	var out Snapshot
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/backup", struct {
		Input BackupInput `json:"input"`
		Actor string      `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// ListBackups lists the account's snapshots, newest first.
func (c *client) ListBackups(ctx context.Context, id string) ([]Snapshot, error) {
	if !idPattern.MatchString(id) {
		return nil, ErrInvalid
	}
	var out struct {
		Items []Snapshot `json:"items"`
	}
	err := c.send(ctx, c.slow, "GET", "/v1/accounts/"+id+"/backups", nil, &out, maxResponseBytes)
	if err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []Snapshot{}
	}
	return out.Items, nil
}

// RestoreAccount restores the account's files, databases or both from one
// of its snapshots.
func (c *client) RestoreAccount(ctx context.Context, id string, in RestoreInput, actor string) (RestoreResult, error) {
	if !idPattern.MatchString(id) || !validRestoreInput(in, actor) {
		return RestoreResult{}, ErrInvalid
	}
	if in.Databases == nil {
		in.Databases = []string{}
	}
	var out RestoreResult
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/restore", struct {
		Input RestoreInput `json:"input"`
		Actor string       `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// ListBackupFiles lists one folder of one of the account's snapshots.
func (c *client) ListBackupFiles(ctx context.Context, id string, in BackupFilesInput) (BackupFiles, error) {
	if !idPattern.MatchString(id) || !validBackupFiles(in) {
		return BackupFiles{}, ErrInvalid
	}
	var out BackupFiles
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/backup-files", struct {
		Input BackupFilesInput `json:"input"`
		Actor string           `json:"actor"`
	}{in, "panel"}, &out, maxBackupFilesAnswer)
	if err == nil && out.Entries == nil {
		out.Entries = []BackupFile{}
	}
	return out, err
}

// RestoreBackupFile restores one file or folder from one of the account's
// snapshots, where it was or as a copy beside it.
func (c *client) RestoreBackupFile(ctx context.Context, id string, in RestoreFileInput, actor string) (RestoreFileResult, error) {
	if !idPattern.MatchString(id) || !validRestoreFile(in, actor) {
		return RestoreFileResult{}, ErrInvalid
	}
	var out RestoreFileResult
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/restore-file", struct {
		Input RestoreFileInput `json:"input"`
		Actor string           `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// OldWebsites lists the backups in the storage of accounts not on this
// server, by website.
func (c *client) OldWebsites(ctx context.Context) ([]OldWebsite, error) {
	var out struct {
		Items []OldWebsite `json:"items"`
	}
	if err := c.send(ctx, c.slow, "GET", "/v1/backup/old-websites", nil, &out, maxOldWebsitesAnswer); err != nil {
		return nil, err
	}
	if out.Items == nil {
		out.Items = []OldWebsite{}
	}
	return out.Items, nil
}

// RestoreOldWebsite restores a former account's snapshot into the account
// id: its files and the databases named.
func (c *client) RestoreOldWebsite(ctx context.Context, id string, in OldRestoreInput, actor string) (OldRestoreResult, error) {
	if !idPattern.MatchString(id) || !validOldRestore(in, actor) {
		return OldRestoreResult{}, ErrInvalid
	}
	if in.Databases == nil {
		in.Databases = []OldDatabase{}
	}
	var out OldRestoreResult
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/restore-old", struct {
		Input OldRestoreInput `json:"input"`
		Actor string          `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// DrillAccount runs a restore drill of the account's latest snapshot.
func (c *client) DrillAccount(ctx context.Context, id string, in DrillInput, actor string) (DrillResult, error) {
	if !idPattern.MatchString(id) || !validText(in.Reason, 500) || !validText(actor, 120) {
		return DrillResult{}, ErrInvalid
	}
	var out DrillResult
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/drill", struct {
		Input DrillInput `json:"input"`
		Actor string     `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

// PruneBackups applies the retention rule (all of the last 7 days,
// 7 daily, 4 weekly) to every site's snapshots.
func (c *client) PruneBackups(ctx context.Context, in PruneInput, actor string) (PruneResult, error) {
	if !validText(in.Reason, 500) || !validText(actor, 120) {
		return PruneResult{}, ErrInvalid
	}
	var out PruneResult
	err := c.send(ctx, c.long, "POST", "/v1/backup/prune", struct {
		Input PruneInput `json:"input"`
		Actor string     `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	return out, err
}

func (c *client) request(ctx context.Context, method, path string, input, output any) error {
	return c.requestBounded(ctx, method, path, input, output, maxResponseBytes)
}

func (c *client) requestBounded(ctx context.Context, method, path string, input, output any, limit int64) error {
	return c.send(ctx, c.http, method, path, input, output, limit)
}

func (c *client) send(ctx context.Context, h *http.Client, method, path string, input, output any, limit int64) error {
	return c.exchange(ctx, h, method, path, input, MaxRequestBytes, output, limit)
}

// exchange is send with its own bound on the request body.
func (c *client) exchange(ctx context.Context, h *http.Client, method, path string, input any, inputLimit int, output any, limit int64) error {
	if ctx == nil {
		return ErrInvalid
	}
	if !c.configured {
		return ErrUnavailable
	}
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil || len(b) > inputLimit {
			return ErrInvalid
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, body)
	if err != nil {
		return ErrInvalid
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.answer(h, req, output, limit)
}

// exchangeStream sends body, of exactly length bytes, as
// application/octet-stream and reads the answer as exchange does.
func (c *client) exchangeStream(ctx context.Context, h *http.Client, path string, body io.Reader, length int64, output any, limit int64) error {
	if ctx == nil || body == nil || length <= 0 {
		return ErrInvalid
	}
	if !c.configured {
		return ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix"+path, body)
	if err != nil {
		return ErrInvalid
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = length
	return c.answer(h, req, output, limit)
}

// answer sends req and reads the broker's answer into output, or its
// error as the package's errors.
func (c *client) answer(h *http.Client, req *http.Request, output any, limit int64) error {
	response, err := h.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	b, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return ErrUnavailable
	}
	if response.StatusCode != 200 {
		var failure struct {
			Error     string   `json:"error"`
			Step      string   `json:"step"`
			Detail    string   `json:"detail"`
			Output    string   `json:"output"`
			Installed bool     `json:"wordpress_installed"`
			Reason    string   `json:"reason"`
			Address   string   `json:"address"`
			NamedBy   *NamedBy `json:"named_by"`
			Mailbox   string   `json:"mailbox"`
			Ports     []int    `json:"ports"`
			Home      string   `json:"home"`
			Need      uint64   `json:"need"`
			Free      uint64   `json:"free"`
			Live      bool     `json:"live"`
		}
		if json.Unmarshal(b, &failure) != nil {
			return ErrUnavailable
		}
		switch failure.Error {
		case "invalid":
			return ErrInvalid
		case "conflict":
			return ErrConflict
		case "cron_running":
			return ErrCronRunning
		case "busy":
			return ErrBusy
		case "delete_busy":
			return ErrDeleteBusy
		case "backup_list_busy":
			return ErrBackupListBusy
		case "domain_taken":
			return ErrDomainTaken
		case "protection_refused":
			if err := readProtectionError(failure.Reason, failure.Detail); err != nil {
				return err
			}
			return ErrUnavailable
		case "malware_refused":
			if err := readMalwareError(failure.Reason, failure.Detail); err != nil {
				return err
			}
			return ErrUnavailable
		case "mail_host_name":
			return ErrMailHostName
		case "dns_zone_hosted":
			return ErrDNSZoneHosted
		case "dns_unchecked":
			return ErrDNSUnchecked
		case "dns_zone_taken":
			return ErrDNSZoneTaken
		case "dns_name_taken":
			return ErrDNSNameTaken
		case "dns_name_kept":
			return ErrDNSNameKept
		case "dns_set_too_large":
			return ErrDNSSetTooLarge
		case "dns_off":
			return ErrDNSOff
		case "email_off":
			return ErrEmailOff
		case "email_not_hosted":
			return ErrEmailNotHosted
		case "email_domain_taken":
			return ErrEmailDomainTaken
		case "mailbox_taken":
			return mailboxError(ErrMailboxTaken, failure.Mailbox)
		case "mailbox_not_found":
			return ErrMailboxNotFound
		case "webmail_data":
			return mailboxError(ErrWebmailData, failure.Mailbox)
		case "forwarder_taken":
			return mailboxError(ErrForwarderTaken, failure.Mailbox)
		case "forwarder_not_found":
			return ErrForwarderNotFound
		case "forwarder_limit":
			return ErrForwarderLimit
		case "forwarder_named":
			return forwarderNamedError(failure.NamedBy)
		case "forward_to":
			return forwardAddressError(ErrForwardTo, failure.Address)
		case "forward_to_forwarder":
			return forwardAddressError(ErrForwardToForwarder, failure.Address)
		case "forward_refused":
			return forwardAddressError(ErrForwardRefused, failure.Address)
		case "email_stale":
			return ErrEmailStale
		case "forwarders_off":
			return ErrForwardersOff
		case "mail_queue_old":
			return ErrMailQueueOld
		case "mail_settings_off":
			return ErrMailSettingsOff
		case "mail_exchange_on":
			return ErrExchangeOn
		case "reply_days":
			return ErrReplyDays
		case "mailbox_limit":
			return ErrMailboxLimit
		case "email_allowance":
			return ErrEmailAllowance
		case "mailbox_password_weak":
			return mailboxError(ErrMailboxPasswordWeak, failure.Mailbox)
		case "mail_move_ended":
			return ErrMailMoveEnded
		case "mail_move_changed":
			return mailboxError(ErrMailMoveChanged, failure.Mailbox)
		case "mail_copy_busy":
			return mailboxError(ErrMailCopyBusy, failure.Mailbox)
		case "mail_copy_not_ready":
			return ErrMailCopyNotReady
		case "mail_finish_key":
			return mailboxError(ErrMailFinishKey, failure.Mailbox)
		case "mail_finish_state":
			return mailboxError(ErrMailFinishState, failure.Mailbox)
		case "mail_move_not_started":
			return ErrMailMoveNotStarted
		case "mail_move_unsaved":
			return mailboxError(ErrMailMoveUnsaved, failure.Mailbox)
		case "mail_move_stopped":
			return mailboxError(ErrMailMoveStopped, failure.Mailbox)
		case "email_hosted":
			return ErrEmailHosted
		case "email_unchecked":
			return ErrEmailUnchecked
		case "delete_stopped":
			return ErrDeleteStopped
		case "not_found":
			return ErrNotFound
		case "recovery":
			if failure.Home != "" {
				return homesError(failure.Home)
			}
			return ErrRecovery
		case "web_rejected":
			return ErrWebRejected
		case "php_missing":
			return ErrPHPMissing
		case "php_install_failed":
			return &PHPInstallError{Detail: installDetail([]byte(failure.Detail))}
		case "update_not_started":
			return &UpdateStartError{Detail: installDetail([]byte(failure.Detail))}
		case "update_not_newer":
			return ErrUpdateNotNewer
		case "service_busy":
			if !validServiceBusy(failure.Detail) {
				return ErrUnavailable
			}
			return &ServiceBusyError{By: failure.Detail}
		case "service_failed":
			if !validServiceStep(failure.Step) {
				return ErrUnavailable
			}
			return &ServiceRestartError{Step: failure.Step, Detail: installDetail([]byte(failure.Detail))}
		case "security_refused":
			if !slices.Contains(securityRefusals, failure.Reason) {
				return ErrUnavailable
			}
			return &SecurityRefusedError{Reason: failure.Reason}
		case "security_failed":
			if !slices.Contains(securitySteps, failure.Step) {
				return ErrUnavailable
			}
			return &SecurityFailedError{Step: failure.Step, Detail: installDetail([]byte(failure.Detail))}
		case "certificate_rejected":
			return ErrCertificateRejected
		case "not_wordpress":
			return ErrNotWordPress
		case "wordpress_check_failed":
			return &WordPressCheckError{Detail: installDetail([]byte(failure.Detail))}
		case "wordpress_update_failed":
			if !validWordPressUpdateStep(failure.Step) {
				return ErrUnavailable
			}
			return &WordPressUpdateError{Step: failure.Step, Detail: installDetail([]byte(failure.Detail))}
		case "wordpress_login_failed":
			if !slices.Contains(wordPressLoginReasons, failure.Reason) {
				return ErrUnavailable
			}
			return &WordPressLoginError{Reason: failure.Reason, Detail: installDetail([]byte(failure.Detail))}
		case "wordpress_copy_failed":
			return readWordPressCopyError(failure.Reason, failure.Detail, failure.Need, failure.Free)
		case "wordpress_live_failed":
			return readWordPressLiveError(failure.Reason, failure.Detail, failure.Need, failure.Free, failure.Live)
		case "containers_off":
			return ErrContainersOff
		case "firewall_off":
			return ErrFirewallOff
		case "firewall_missing":
			return ErrFirewallMissing
		case "container_failed":
			if !slices.Contains(containerSteps, failure.Step) {
				return ErrUnavailable
			}
			return &ContainerError{Step: failure.Step, Detail: containerDetail(failure.Detail), Ports: failure.Ports}
		case "install_failed":
			return &InstallError{Step: failure.Step, Detail: installDetail([]byte(failure.Detail)), Installed: failure.Installed}
		case "backup_failed":
			return &BackupError{Step: backupDetail([]byte(failure.Step)), Detail: backupDetail([]byte(failure.Detail))}
		case "migration_failed":
			return &MigrationError{Step: installDetail([]byte(failure.Step)), Detail: installDetail([]byte(failure.Detail)), Output: installDetail([]byte(failure.Output))}
		case "abandon_refused":
			if !abandonReasonPattern.MatchString(failure.Reason) {
				return ErrUnavailable
			}
			return &AbandonRefusedError{Reason: failure.Reason}
		case "delete_refused":
			if !abandonReasonPattern.MatchString(failure.Reason) {
				return ErrUnavailable
			}
			return &DeleteRefusedError{Reason: failure.Reason}
		default:
			return ErrUnavailable
		}
	}
	if json.Unmarshal(b, output) != nil {
		return ErrUnavailable
	}
	return nil
}
