package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/whmsource"
	"sifruno/internal/wizard"
)

// "Move a website here": migration v1 from a cPanel server over root SSH
// (hostaccounts README, Migration). The routes sit under
// /api/v1/websites/migrations, so the wizard's admission applies (an admin
// session, and for a change also Origin and CSRF), and an API token may not
// use them (tokenRefused): a migration holds a key to another server's root.
// The default way in is the old server's WHM login (D-0005, POST
// .../migrations/whm): the panel lists the accounts and adds the broker's
// public key for root through WHM's API, holding the login in memory for
// that connection only (whmsource.Sessions); it is never stored, logged
// or returned. Signing in again gives an open connection its login back (POST
// .../sources/{id}/login). Copying a command to the old server is the other
// way in.

const (
	migrationsUnavailable = "Moving websites is not set up on this server."
	migrationReason       = "Move a website here"
	// migrationWait is the response deadline of a route that reads the old
	// server: its account list or the removal of the key.
	migrationWait = 4 * time.Minute
)

var (
	migrationStalePath  = regexp.MustCompile(`^/api/v1/websites/migrations/stale-keys/[a-f0-9]{32}/cleared$`)
	migrationSourcePath = regexp.MustCompile(`^/api/v1/websites/migrations/sources/[a-f0-9]{32}/(host-key|cancel|install-key|login)$`)
	migrationJobPath    = regexp.MustCompile(`^/api/v1/websites/migrations/[a-f0-9]{32}/(verify|accept|ready)$`)
	migrationReadPath   = regexp.MustCompile(`^/api/v1/websites/migrations/sources/[a-f0-9]{32}/(accounts|sites)$`)
)

// migrationRoute names a migration POST as wizardFields keys it, or "".
func migrationRoute(p string) string {
	switch p {
	case "/api/v1/websites/migrations/sources":
		return "migration-source"
	case "/api/v1/websites/migrations/whm":
		return "migration-whm"
	case "/api/v1/websites/migrations":
		return "migration"
	case migrationArchivePath:
		return "migration-archive"
	}
	if migrationStalePath.MatchString(p) {
		return "migration-stale-cleared"
	}
	if m := migrationSourcePath.FindStringSubmatch(p); m != nil {
		return "migration-" + m[1]
	}
	if m := migrationJobPath.FindStringSubmatch(p); m != nil {
		return "migration-" + m[1]
	}
	return ""
}

// isMigrationSlow is a route that talks to the old server.
func isMigrationSlow(r *http.Request) bool {
	route := migrationRoute(r.URL.Path)
	return migrationReadPath.MatchString(r.URL.Path) || route == "migration-source" || route == "migration-whm" || route == "migration-login" || route == "migration-cancel" || route == "migration-install-key"
}

// MigrationSource is the old server as the page shows it: the key line the
// admin adds there and the host keys whose fingerprint they confirm.
type MigrationSource struct {
	ID             string                          `json:"id"`
	Host           string                          `json:"host"`
	Port           int                             `json:"port"`
	KeyLine        string                          `json:"key_line" doc:"The line root's authorized_keys on the old server gets; it ends with the migration's name."`
	InstallCommand string                          `json:"install_command" doc:"Run as root on the old server to add the key line."`
	HostKeys       []hostaccounts.MigrationHostKey `json:"host_keys"`
	Pinned         string                          `json:"pinned_fingerprint" doc:"The confirmed fingerprint; empty until the admin confirms one."`
	Via            string                          `json:"via" doc:"whm when connected with the old server's WHM login, archive for an uploaded cPanel, DirectAdmin, CyberPanel or Plesk backup file, server for another Linux server (Apache or nginx), mail_file for the mail out of a backup file (a website's Email page; no website can be moved from it), empty for the cPanel SSH path."`
	Archive        *hostaccounts.MigrationArchive  `json:"archive,omitempty" doc:"For an uploaded backup file: the account, domain and databases it holds, and what will not move."`
	PHP            *MigrationPHP                   `json:"php,omitempty" doc:"For an uploaded backup file: the PHP version the copy runs, and whether it is installed here."`
	MailFile       *hostaccounts.MigrationMailFile `json:"mail_file,omitempty" doc:"For the mail out of a backup file: the account and domain, and the date of the newest message."`
	ExpiresAt      time.Time                       `json:"expires_at"`
}

func migrationSource(m hostaccounts.Migration) MigrationSource {
	out := MigrationSource{ID: m.ID, Host: m.Host, Port: m.Port, KeyLine: m.PublicKey, InstallCommand: m.InstallCommand, HostKeys: m.HostKeys, Pinned: m.Pinned, Via: m.Via, Archive: m.Archive, MailFile: m.MailFile, ExpiresAt: m.ExpiresAt}
	if m.Archive != nil {
		php := migrationPHP(cpsource.PHPVersion(m.Archive.PHPSource))
		out.PHP = &php
	}
	return out
}

// MigrationPHP is the PHP version the copy of a site runs, said before
// anything is made (docs/migration-design.md, PHP versions). When it is
// not installed here, the move asks: install it, so the site keeps its
// version (php install, the default), or run the nearest installed
// version, which may break the site (php nearest).
type MigrationPHP struct {
	PHP          string `json:"php" doc:"The PHP version the copy keeps: the old site's when this server can run it (7.4 to 8.4), else the nearest of those."`
	PHPExact     bool   `json:"php_exact" doc:"php is the old site's own version."`
	PHPInstalled bool   `json:"php_installed" doc:"php is installed on this server."`
	PHPNearest   string `json:"php_nearest" doc:"The installed version the copy runs when the move is started with php nearest; empty when no version is installed."`
}

// migrationPHP is a site's MigrationPHP, as the versions installed here
// are now.
func migrationPHP(version string, exact bool) MigrationPHP {
	installed := installedPHP()
	return MigrationPHP{PHP: version, PHPExact: exact, PHPInstalled: slices.Contains(installed, version), PHPNearest: wizard.NearestPHP(version, installed)}
}

// migrationWHMInput is the WHM login form. The token and the password are
// used in memory for this connection only, and never echoed.
type migrationWHMInput struct {
	Body struct {
		Address        string `json:"address" maxLength:"2048" doc:"WHM's address on the old server, such as https://server1.example.com:2087 (https; port 2087 unless given)."`
		Token          string `json:"token" maxLength:"128" doc:"A WHM API token for root. Kept in memory for this connection only; never stored, logged or returned."`
		Password       string `json:"password" maxLength:"1024" doc:"Root's password, instead of a token. Kept in memory for this connection only; never stored, logged or returned."`
		SSHPort        int    `json:"ssh_port" doc:"The old server's SSH port for the copy; 22 when left out."`
		TLSFingerprint string `json:"tls_fingerprint" maxLength:"95" doc:"The SHA-256 fingerprint of WHM's certificate the admin confirmed, when this server does not trust it."`
	}
}
type migrationWHMOutput struct {
	Body struct {
		// ConfirmCertificate is a step of the connection, not a failure:
		// cPanel's own self-signed certificate is common.
		ConfirmCertificate bool                  `json:"confirm_certificate" doc:"true: this server does not trust WHM's certificate, so nothing was sent to WHM and there is no source yet. Compare certificate.fingerprint with WHM's own certificate and, if it is the same, send the request again with it as tls_fingerprint."`
		Source             *MigrationSource      `json:"source,omitempty" doc:"The connection to the old server. Left out while confirm_certificate is true."`
		Accounts           []MigrationAccount    `json:"accounts" doc:"The hosting accounts WHM lists; empty while confirm_certificate is true."`
		Certificate        whmsource.Certificate `json:"certificate" doc:"WHM's certificate as this server read it."`
	}
}

// migrationLoginInput is the WHM login for a connection that is open already.
// It names no server: that is the connection's own.
type migrationLoginInput struct {
	ID   string `path:"id"`
	Body struct {
		Token          string `json:"token" maxLength:"128" doc:"A WHM API token for root. Kept in memory for this connection only; never stored, logged or returned."`
		Password       string `json:"password" maxLength:"1024" doc:"Root's password, instead of a token. Kept in memory for this connection only; never stored, logged or returned."`
		Port           int    `json:"port" doc:"WHM's HTTPS port on the connection's server; 2087 when left out."`
		TLSFingerprint string `json:"tls_fingerprint" maxLength:"95" doc:"The SHA-256 fingerprint of WHM's certificate the admin confirmed, when this server does not trust it."`
	}
}
type migrationLoginOutput struct {
	Body struct {
		ConfirmCertificate bool                  `json:"confirm_certificate" doc:"true: this server does not trust WHM's certificate, so nothing was sent to WHM. Compare certificate.fingerprint with WHM's own certificate and, if it is the same, send the request again with it as tls_fingerprint."`
		Source             *MigrationSource      `json:"source,omitempty" doc:"The connection, which has its login again. Left out while confirm_certificate is true."`
		Certificate        whmsource.Certificate `json:"certificate" doc:"WHM's certificate as this server read it."`
	}
}

func migrationAccounts(items []cpsource.Account) []MigrationAccount {
	out := make([]MigrationAccount, 0, len(items))
	for _, a := range items {
		out = append(out, MigrationAccount{User: a.User, Domain: a.Domain, DiskUsedMiB: a.DiskUsedMiB, DiskLimitMiB: a.DiskLimitMiB, Suspended: a.Suspended, Problem: a.Problem, PHPSource: a.PHPSource,
			MigrationPHP: migrationPHP(cpsource.PHPVersion(a.PHPSource))})
	}
	return out
}

type migrationSourceBody struct {
	Host string `json:"host" maxLength:"253" doc:"The old server's host name or IPv4 address."`
	Port int    `json:"port" minimum:"1" maximum:"65535" doc:"Its SSH port, usually 22."`
	Via  string `json:"via,omitempty" maxLength:"16" doc:"server for another Linux server (Apache or nginx), whose websites are read from its web server; empty for a cPanel server."`
}
type migrationSourceInput struct{ Body migrationSourceBody }
type migrationSourceIDInput struct {
	ID string `path:"id"`
}
type migrationHostKeyInput struct {
	ID   string `path:"id"`
	Body struct {
		Fingerprint string `json:"fingerprint" maxLength:"64" doc:"The SHA256 fingerprint the old server shows for its key."`
	}
}
type migrationEmptyInput struct {
	ID   string `path:"id"`
	Body struct{}
}
type migrationSourceOutput struct {
	Body struct {
		Source MigrationSource `json:"source"`
	}
}

// MigrationAccount is one account on the old server; Problem says why it
// cannot move, or is empty.
type MigrationAccount struct {
	User         string `json:"user"`
	Domain       string `json:"domain"`
	DiskUsedMiB  int64  `json:"disk_used_mib"`
	DiskLimitMiB int64  `json:"disk_limit_mib" doc:"0 means unlimited."`
	Suspended    bool   `json:"suspended"`
	Problem      string `json:"problem,omitempty"`
	PHPSource    string `json:"php_source,omitempty" doc:"The PHP package of the account's main domain on the old server, such as ea-php74; left out when the old server did not say."`
	MigrationPHP
}

type migrationAccountsOutput struct {
	Body struct {
		Accounts []MigrationAccount `json:"accounts"`
	}
}
type migrationCancelOutput struct {
	Body hostaccounts.MigrationFinishResult
}

// StaleKey is a migration key line that may still be in root's
// authorized_keys on an old server: the broker could not prove it removed.
type StaleKey struct {
	ID     string    `json:"id"`
	Host   string    `json:"host"`
	Port   int       `json:"port"`
	Line   string    `json:"line" doc:"The line ends with this text."`
	Detail string    `json:"detail"`
	Since  time.Time `json:"since"`
}
type staleKeysOutput struct {
	Body struct {
		Keys []StaleKey `json:"keys"`
	}
}
type staleClearedOutput struct {
	Body struct {
		Cleared string `json:"cleared"`
	}
}

type migrationStartInput struct {
	Body struct {
		Source   string `json:"source" pattern:"^[a-f0-9]{32}$" doc:"The old server's migration ID."`
		Username string `json:"username" maxLength:"32" doc:"The account to move; it keeps this name here. For another Linux server, the account name the website gets here."`
		Site     string `json:"site,omitempty" maxLength:"253" doc:"For another Linux server only: the domain of the website to move, as its web server names it."`
		PHP      string `json:"php,omitempty" enum:"install,nearest" doc:"When the site's PHP version is not installed here: install, to install it first so the site keeps its version (the default), or nearest, to run the nearest installed version, which may break the site."`
		Plan     string `json:"plan,omitempty" doc:"The ID or name of the plan the moved website is put on. Its disk limit is the plan's when the old website uses less than that; else it is sized from the old website and the move says so. Left out: no plan."`
		// The database of a website on another Linux server that is not
		// WordPress, as the admin typed it: all three or none.
		DatabaseName     string `json:"database_name,omitempty" maxLength:"64" doc:"For another Linux server only, a website that is not WordPress: its database's name there. With database_user and database_password, the server signs in to check the database is the website's, then copies it under the account's name."`
		DatabaseUser     string `json:"database_user,omitempty" maxLength:"64" doc:"The database user the website signs in with on the old server."`
		DatabasePassword string `json:"database_password,omitempty" maxLength:"1024" format:"password" writeOnly:"true" doc:"That user's password. Held only in memory for the move's plan and the database's copy, never stored or returned; the job drops its reference when it ends."`
	}
}
type migrationAcceptInput struct {
	ID   string `path:"id"`
	Body struct {
		Reason string `json:"reason" maxLength:"500" doc:"Why the red lines are accepted; the activity log keeps it."`
	}
}

// siteKind is what a website is: a moved one is WordPress or a PHP site by
// what its files hold.
func siteKind(j wizard.Job) string {
	if j.Kind != wizard.KindMigration {
		return j.Kind
	}
	if j.Migration != nil && j.Migration.WordPress {
		return wizard.KindWordPress
	}
	return wizard.KindPHP
}

// migrationProblem is a migration route's problem answer: detail says why,
// next is the next step for that case, and technical what the old server
// printed, which the page shows under Technical details only (D-0006).
type migrationProblem struct {
	huma.ErrorModel
	Next      string `json:"next"`
	Technical string `json:"technical,omitempty"`
	Code      string `json:"code,omitempty" doc:"Names a refusal the page acts on (website_email_move.go), such as signed_out: sign in to WHM again."`
}

func newMigrationProblem(status int, why, next, technical string) *migrationProblem {
	return &migrationProblem{ErrorModel: huma.ErrorModel{Status: status, Title: http.StatusText(status), Detail: why}, Next: next, Technical: technical}
}

// migrationAgain is how the person retries on the Move a website here page,
// and migrationUploadAgain where a backup file goes up: its button keeps its
// name after a failure.
const (
	migrationAgain       = "press Try again"
	migrationUploadAgain = "press Upload"
)

// migrationBrokerError explains the broker's answers in plain words.
func migrationBrokerError(err error) error { return migrationBrokerErrorAgain(err, migrationAgain) }

// migrationBrokerErrorAgain is migrationBrokerError where the page's button
// has another name.
func migrationBrokerErrorAgain(err error, again string) error {
	var failed *hostaccounts.MigrationError
	switch {
	case errors.As(err, &failed):
		e := wizard.ExplainMigration(failed, again)
		return newMigrationProblem(http.StatusUnprocessableEntity, e.Why, e.Next, e.Technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return newMigrationProblem(http.StatusNotFound, "That connection to the old server has ended (it lasts 24 hours), so Sifruno no longer holds its key.", "Connect to the old server again.", "")
	case errors.Is(err, hostaccounts.ErrInvalid):
		return newMigrationProblem(http.StatusUnprocessableEntity, "The old server's address must be a host name or IPv4 address and its SSH port 1 to 65535.", "Correct the address or the port, then press Connect again.", "")
	case errors.Is(err, hostaccounts.ErrConflict):
		return newMigrationProblem(http.StatusConflict, "Too many connections to old servers are open (16 at most), or this one changed meanwhile.", "Finish a move or press Stop and remove the key on another one, then "+again+". One whose page is gone ends by itself after 24 hours.", "")
	}
	return newMigrationProblem(http.StatusServiceUnavailable, "The Panel helper, which holds the migration key, is not answering.", "Check that the sifruno-broker service is running on this server, then "+again+".", "")
}

// migrationAccountsError is migrationBrokerError for the list of hosting
// accounts. Without the WHM login, or with one that WHM takes no more, the
// connection and its key are as good as before: the code tells the page to ask
// for the login alone (signInWHM).
func migrationAccountsError(err error) error {
	var failed *hostaccounts.MigrationError
	if !errors.As(err, &failed) {
		return migrationBrokerError(err)
	}
	e := wizard.ExplainMigration(failed, "sign in to WHM again")
	switch failed.Step {
	case "whm_session":
		e.Next = "Sign in to WHM again."
	case "whm_login", "whm_tls":
	default:
		return migrationBrokerError(err)
	}
	p := newMigrationProblem(http.StatusUnprocessableEntity, e.Why, e.Next, e.Technical)
	p.Code = emailMoveSignedOut
	return p
}

func registerMigrations(a huma.API, o Options) {
	op := func(id, method, path string, status int) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: path, DefaultStatus: status, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	broker := func() (hostaccounts.MigrationService, error) {
		if o.Migrations == nil || o.Wizard == nil {
			return nil, huma.Error503ServiceUnavailable(migrationsUnavailable)
		}
		return o.Migrations, nil
	}
	huma.Register(a, op("open-migration-source", http.MethodPost, "/api/v1/websites/migrations/sources", http.StatusOK), func(ctx context.Context, in *migrationSourceInput) (*migrationSourceOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		if in.Body.Via != "" && in.Body.Via != hostaccounts.ViaServer {
			return nil, newMigrationProblem(http.StatusUnprocessableEntity, "The way of moving must be empty (a cPanel server) or server (another Linux server).", "Reload the page, then press Connect again.", "")
		}
		m, err := b.OpenMigration(ctx, hostaccounts.MigrationOpenInput{Host: in.Body.Host, Port: in.Body.Port, Via: in.Body.Via, Reason: migrationReason}, siteActor(ctx))
		if err != nil {
			return nil, migrationBrokerError(err)
		}
		out := &migrationSourceOutput{}
		out.Body.Source = migrationSource(m)
		return out, nil
	})
	huma.Register(a, op("connect-migration-whm", http.MethodPost, "/api/v1/websites/migrations/whm", http.StatusOK), func(ctx context.Context, in *migrationWHMInput) (*migrationWHMOutput, error) {
		// The handler drops its references to the login when it returns;
		// the client keeps its own in memory until the move ends.
		defer func() { in.Body.Token, in.Body.Password = "", "" }()
		b, err := broker()
		if err != nil {
			return nil, err
		}
		return connectWHM(ctx, b, o.MigrationLogins, in, siteActor(ctx))
	})
	huma.Register(a, op("sign-in-migration-whm", http.MethodPost, "/api/v1/websites/migrations/sources/{id}/login", http.StatusOK), func(ctx context.Context, in *migrationLoginInput) (*migrationLoginOutput, error) {
		defer func() { in.Body.Token, in.Body.Password = "", "" }()
		b, err := broker()
		if err != nil {
			return nil, err
		}
		return signInWHM(ctx, b, o.MigrationLogins, in)
	})
	huma.Register(a, op("get-migration-source", http.MethodGet, "/api/v1/websites/migrations/sources/{id}", http.StatusOK), func(ctx context.Context, in *migrationSourceIDInput) (*migrationSourceOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		m, err := b.GetMigration(ctx, in.ID)
		if err != nil {
			return nil, migrationBrokerError(err)
		}
		out := &migrationSourceOutput{}
		out.Body.Source = migrationSource(m)
		return out, nil
	})
	huma.Register(a, op("confirm-migration-host-key", http.MethodPost, "/api/v1/websites/migrations/sources/{id}/host-key", http.StatusOK), func(ctx context.Context, in *migrationHostKeyInput) (*migrationSourceOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		m, err := b.PinMigrationHostKey(ctx, in.ID, hostaccounts.MigrationPinInput{Fingerprint: in.Body.Fingerprint, Reason: migrationReason}, siteActor(ctx))
		if err != nil {
			var failed *hostaccounts.MigrationError
			if errors.As(err, &failed) && failed.Step == "host_key" {
				return nil, newMigrationProblem(http.StatusUnprocessableEntity, "That fingerprint is not one the old server showed, so it was not confirmed.", "Compare it again with ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub on the old server; if it does not match any, stop: something else answered at that address.", "")
			}
			return nil, migrationBrokerError(err)
		}
		out := &migrationSourceOutput{}
		out.Body.Source = migrationSource(m)
		return out, nil
	})
	huma.Register(a, op("list-migration-accounts", http.MethodGet, "/api/v1/websites/migrations/sources/{id}/accounts", http.StatusOK), func(ctx context.Context, in *migrationSourceIDInput) (*migrationAccountsOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		var items []cpsource.Account
		if o.MigrationLogins.Has(in.ID) {
			// A WHM migration's accounts come through WHM's API.
			items, err = o.MigrationLogins.Accounts(ctx, in.ID)
		} else if m, gerr := b.GetMigration(ctx, in.ID); gerr == nil && m.Via == hostaccounts.ViaWHM {
			items, err = o.MigrationLogins.Accounts(ctx, in.ID)
		} else {
			items, err = b.MigrationAccounts(ctx, in.ID)
		}
		if err != nil {
			return nil, migrationAccountsError(err)
		}
		out := &migrationAccountsOutput{}
		out.Body.Accounts = migrationAccounts(items)
		return out, nil
	})
	huma.Register(a, op("cancel-migration-source", http.MethodPost, "/api/v1/websites/migrations/sources/{id}/cancel", http.StatusOK), func(ctx context.Context, in *migrationEmptyInput) (*migrationCancelOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		res, err := o.MigrationLogins.Finish(ctx, in.ID, b, hostaccounts.MigrationFinishInput{Reason: migrationReason}, siteActor(ctx))
		if err != nil {
			return nil, migrationBrokerError(err)
		}
		return &migrationCancelOutput{Body: res}, nil
	})
	huma.Register(a, op("list-stale-migration-keys", http.MethodGet, "/api/v1/websites/migrations/stale-keys", http.StatusOK), func(ctx context.Context, _ *struct{}) (*staleKeysOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		items, err := b.StaleMigrationKeys(ctx)
		if err != nil {
			return nil, migrationBrokerError(err)
		}
		out := &staleKeysOutput{}
		out.Body.Keys = make([]StaleKey, 0, len(items))
		for _, k := range items {
			out.Body.Keys = append(out.Body.Keys, StaleKey{ID: k.ID, Host: k.Host, Port: k.Port, Line: k.Comment, Detail: k.Detail, Since: k.At})
		}
		return out, nil
	})
	huma.Register(a, op("clear-stale-migration-key", http.MethodPost, "/api/v1/websites/migrations/stale-keys/{id}/cleared", http.StatusOK), func(ctx context.Context, in *migrationEmptyInput) (*staleClearedOutput, error) {
		b, err := broker()
		if err != nil {
			return nil, err
		}
		if err = b.ClearStaleMigrationKey(ctx, in.ID, hostaccounts.MigrationFinishInput{Reason: "The admin removed the key line by hand"}, siteActor(ctx)); err != nil {
			if errors.Is(err, hostaccounts.ErrNotFound) {
				return nil, huma.Error404NotFound("That key line is not listed any more.")
			}
			return nil, migrationBrokerError(err)
		}
		out := &staleClearedOutput{}
		out.Body.Cleared = in.ID
		return out, nil
	})
	huma.Register(a, op("start-migration", http.MethodPost, "/api/v1/websites/migrations", http.StatusAccepted), func(ctx context.Context, in *migrationStartInput) (*websiteJobOutput, error) {
		if _, err := broker(); err != nil {
			return nil, err
		}
		// As for a new website's database: the handler drops its references
		// to the password when it returns, the job when it ends.
		defer func() { in.Body.DatabasePassword = "" }()
		b := in.Body
		var database *hostaccounts.TypedDatabase
		switch {
		case b.DatabaseName != "" && b.DatabaseUser != "" && b.DatabasePassword != "":
			database = &hostaccounts.TypedDatabase{Name: b.DatabaseName, User: b.DatabaseUser, Password: b.DatabasePassword}
		case b.DatabaseName != "" || b.DatabaseUser != "" || b.DatabasePassword != "":
			return nil, huma.Error422UnprocessableEntity("Type the database's name, its user and the user's password, all three, or none to move the website without a database.")
		}
		switch {
		case len(b.DatabaseName) > 64 || len(b.DatabaseUser) > 64:
			return nil, huma.Error422UnprocessableEntity("The database's name and its user are at most 64 characters each.")
		case len(b.DatabasePassword) > 1024:
			return nil, huma.Error422UnprocessableEntity("The database password is longer than 1 KB, more than Sifruno hands to the old server's database.")
		}
		b.DatabasePassword = ""
		plan, err := newSitePlan(o, b.Plan)
		if err != nil {
			database = nil
			return nil, err
		}
		job, err := o.Wizard.StartMigration(ctx, wizard.MigrationInput{Plan: plan, Source: b.Source, Username: b.Username, Site: b.Site, PHP: b.PHP, Database: database}, siteActor(ctx))
		database = nil
		if err != nil {
			return nil, wizardError(err)
		}
		return &websiteJobOutput{Body: websiteJobBody{Job: job}}, nil
	})
	change := func(id, action string, run func(context.Context, string, string, string) (wizard.Job, error)) {
		huma.Register(a, op(id, http.MethodPost, "/api/v1/websites/migrations/{id}/"+action, http.StatusOK), func(ctx context.Context, in *migrationAcceptInput) (*websiteJobOutput, error) {
			if _, err := broker(); err != nil {
				return nil, err
			}
			job, err := run(ctx, in.ID, in.Body.Reason, siteActor(ctx))
			if err != nil {
				if errors.Is(err, wizard.ErrNotFound) {
					return nil, huma.Error404NotFound(err.Error())
				}
				return nil, wizardError(err)
			}
			if job.Result != nil {
				noteActivityID(ctx, "account_id", job.Result.AccountID)
			}
			return &websiteJobOutput{Body: websiteJobBody{Job: job}}, nil
		})
	}
	change("verify-migration", "verify", func(ctx context.Context, id, _, actor string) (wizard.Job, error) {
		return o.Wizard.VerifyMigration(ctx, id, actor)
	})
	change("accept-migration", "accept", func(ctx context.Context, id, reason, actor string) (wizard.Job, error) {
		return o.Wizard.AcceptMigration(ctx, id, reason, actor)
	})
	change("ready-migration", "ready", func(ctx context.Context, id, _, actor string) (wizard.Job, error) {
		return o.Wizard.ReadyMigration(ctx, id, actor)
	})
	registerServerMigrations(a, op, broker)
}

// connectWHM is D-0005's connection (steps 1 and 2, and the host key's
// reading for step 3): WHM's certificate checked, the accounts listed with
// the login, the broker's migration opened (its key made, the old server's
// SSH host keys read), and its public key added for root through WHM's
// API. A certificate this server does not trust is answered with its
// fingerprint and confirm_certificate before any login is sent (a step the
// page expects, so 200, not an HTTP error); the admin confirms it and sends
// it back as tls_fingerprint, and only that certificate is then accepted.
// No documented WHM API 1 function returns the SSH host key, so the page
// shows the one the broker read and the admin confirms it with one button.
func connectWHM(ctx context.Context, b hostaccounts.MigrationService, logins *whmsource.Sessions, in *migrationWHMInput, actor string) (*migrationWHMOutput, error) {
	if logins == nil {
		return nil, huma.Error503ServiceUnavailable(migrationsUnavailable)
	}
	again := "then press Connect again."
	address, err := whmsource.ParseAddress(in.Body.Address)
	if err != nil {
		return nil, newMigrationProblem(http.StatusUnprocessableEntity, "WHM's address must be https with the old server's host name or IPv4 address, such as https://server1.example.com:2087 (port 2087 unless you give another).", "Correct the address, "+again, "")
	}
	login, err := whmLogin(in.Body.Token, in.Body.Password, again)
	if err != nil {
		return nil, err
	}
	port := in.Body.SSHPort
	if port == 0 {
		port = 22
	}
	pinned := in.Body.TLSFingerprint
	if port < 1 || port > 65535 || (pinned != "" && !whmsource.ValidFingerprint(pinned)) {
		return nil, newMigrationProblem(http.StatusUnprocessableEntity, "The SSH port must be 1 to 65535, and a confirmed certificate fingerprint 32 pairs of hex digits.", "Correct it, "+again, "")
	}
	cert, err := whmCertificate(ctx, address, pinned)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	if !cert.Trusted && pinned == "" {
		out := &migrationWHMOutput{}
		out.Body.ConfirmCertificate = true
		out.Body.Accounts = []MigrationAccount{}
		out.Body.Certificate = cert
		return out, nil
	}
	client, err := whmClient(address, login, pinned, cert)
	if err != nil {
		return nil, newMigrationProblem(http.StatusUnprocessableEntity, "The WHM address or login could not be used.", "Check both, "+again, "")
	}
	items, err := client.Accounts(ctx)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	m, err := b.OpenMigration(ctx, hostaccounts.MigrationOpenInput{Host: address.Host, Port: port, Via: hostaccounts.ViaWHM, Reason: migrationReason}, actor)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	logins.Put(m.ID, client, m.PublicKey, m.ExpiresAt)
	if err = client.AuthorizeKey(ctx, m.PublicKey, m.ID); err != nil {
		// End the migration at once: its key goes from this server, and
		// from the old one as far as WHM can remove it.
		_, _ = logins.Finish(context.WithoutCancel(ctx), m.ID, b, hostaccounts.MigrationFinishInput{Reason: migrationReason}, actor)
		return nil, migrationBrokerError(err)
	}
	out := &migrationWHMOutput{}
	source := migrationSource(m)
	out.Body.Source = &source
	out.Body.Accounts = migrationAccounts(items)
	out.Body.Certificate = cert
	return out, nil
}

// whmLogin is the login of a request, one of the two.
func whmLogin(token, password, again string) (whmsource.Login, error) {
	login := whmsource.Login{Token: strings.TrimSpace(token), Password: password}
	if !login.Valid() {
		return whmsource.Login{}, newMigrationProblem(http.StatusUnprocessableEntity, "Give either a WHM API token for root (letters and digits) or root's password, not both and not neither.", "Enter one of them, "+again, "")
	}
	return login, nil
}

// whmCertificate reads WHM's certificate before a login goes there. One this
// server does not trust has to be pinned, the fingerprint the admin confirmed;
// without that the caller asks for it and sends nothing.
func whmCertificate(ctx context.Context, address whmsource.Address, pinned string) (whmsource.Certificate, error) {
	cert, err := whmsource.Probe(ctx, address)
	if err == nil && !cert.Trusted && pinned != "" && pinned != cert.Fingerprint {
		err = &hostaccounts.MigrationError{Step: "whm_tls", Detail: "WHM at " + address.String() + " now presents another certificate than the one you confirmed. Your login was not sent."}
	}
	return cert, err
}

// whmClient holds to pinned unless this server trusts the certificate itself.
func whmClient(address whmsource.Address, login whmsource.Login, pinned string, cert whmsource.Certificate) (*whmsource.Client, error) {
	if cert.Trusted {
		pinned = ""
	}
	return whmsource.New(address, login, pinned)
}

// signInWHM gives a connection made with the WHM login its login back, after a
// restart of the panel or once WHM refused the old one. The connection stays
// what it is: its key, its record and a copy that is on. The host is the one in
// the broker's record; the request has WHM's port alone, which is kept nowhere.
//
// WHM must list the connection's own key among root's before the login is kept.
// That is only for root to ask, and it tells another server at the same address
// from the one the key was put on. It does not tell a clone, whose root has the
// same keys: WHM's words would then come from the clone, and the files from the
// server whose SSH key was confirmed.
func signInWHM(ctx context.Context, b hostaccounts.MigrationService, logins *whmsource.Sessions, in *migrationLoginInput) (*migrationLoginOutput, error) {
	if logins == nil {
		return nil, huma.Error503ServiceUnavailable(migrationsUnavailable)
	}
	m, err := b.GetMigration(ctx, in.ID)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	if m.Via != hostaccounts.ViaWHM {
		return nil, newMigrationProblem(http.StatusConflict, "This connection was not made with the WHM login, so it needs none.", "Reload the page.", "")
	}
	again := "then sign in again."
	login, err := whmLogin(in.Body.Token, in.Body.Password, again)
	if err != nil {
		return nil, err
	}
	address, pinned := whmsource.Address{Host: m.Host, Port: in.Body.Port}, in.Body.TLSFingerprint
	if address.Port == 0 {
		address.Port = whmsource.DefaultPort
	}
	if address.Port < 1 || address.Port > 65535 || (pinned != "" && !whmsource.ValidFingerprint(pinned)) {
		return nil, newMigrationProblem(http.StatusUnprocessableEntity, "WHM's port must be 1 to 65535, and a confirmed certificate fingerprint 32 pairs of hex digits.", "Correct it, "+again, "")
	}
	cert, err := whmCertificate(ctx, address, pinned)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	out := &migrationLoginOutput{}
	out.Body.Certificate = cert
	if !cert.Trusted && pinned == "" {
		out.Body.ConfirmCertificate = true
		return out, nil
	}
	client, err := whmClient(address, login, pinned, cert)
	if err != nil {
		return nil, newMigrationProblem(http.StatusUnprocessableEntity, "The WHM port or login could not be used.", "Check both, "+again, "")
	}
	ours, err := client.HoldsKey(ctx, m.PublicKey, m.ID)
	if err != nil {
		return nil, migrationBrokerError(err)
	}
	if !ours {
		return nil, newMigrationProblem(http.StatusConflict, "WHM on "+m.Host+" took the login, but Sifruno's key for this connection is not among root's SSH keys there, so the login was not kept. Another server may answer at that address now, or somebody deleted the key.",
			"Check which server answers there. If it is the right one, press Disconnect, then connect again.", "")
	}
	logins.Put(m.ID, client, m.PublicKey, m.ExpiresAt)
	// Closed while WHM was asked, it would leave the login in memory for a day.
	if m, err = b.GetMigration(ctx, m.ID); err != nil {
		logins.Forget(in.ID)
		return nil, migrationBrokerError(err)
	}
	source := migrationSource(m)
	out.Body.Source = &source
	return out, nil
}
