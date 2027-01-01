//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode"

	"sifruno/internal/sitebackups"
	"sifruno/internal/wizard"
)

// The websites commands do what the panel's Websites page does, over the
// same routes: the panel checks every value and does every change.

const websitesUse = "usage: panelctl websites list|create|job|backup|backups|restore|suspend|resume|delete; run panelctl help"

// Variables so that a test need not wait, press Ctrl+C or own a terminal.
var (
	websitePoll      = 2 * time.Second // as the New website page
	backupPoll       = 5 * time.Second // as the Backups page
	websiteWaitLimit = 30 * time.Minute
	backupWaitLimit  = sitebackups.SiteLimit + 5*time.Minute
	// A restore makes a backup first.
	restoreWaitLimit = 2 * backupWaitLimit
	waitContext      = func() (context.Context, context.CancelFunc) {
		return signal.NotifyContext(context.Background(), os.Interrupt)
	}
	passwordInput = os.Stdin
	logoutWait    = 5 * time.Second
)

const (
	websiteReadWait = time.Minute
	// Starting a website lists accounts and asks the database first.
	websiteStartWait = 70 * time.Second
	// The panel waits up to three minutes for the storage's list of backups.
	backupReadWait = 3*time.Minute + 10*time.Second
	// What the list says of a website whose delete stopped half way.
	partlyDeleted = "partly_deleted"
	// A change applies the web server's settings and a delete removes a
	// database too: as long as the panel's own page waits for them.
	websiteChangeWait = 11*time.Minute + 30*time.Second
)

// websiteRow is what a command reads of api.Website.
type websiteRow struct {
	AccountID  string                    `json:"account_id"`
	Domain     string                    `json:"domain"`
	Kind       string                    `json:"kind"`
	State      string                    `json:"state"`
	Revision   uint64                    `json:"revision"`
	PHPVersion string                    `json:"php_version"`
	URL        string                    `json:"url"`
	LastBackup *sitebackups.BackupResult `json:"last_backup"`
	HTTPS      struct {
		On        bool `json:"on"`
		Temporary bool `json:"temporary"`
	} `json:"https"`
	Aliases []websiteAlias `json:"aliases"`
}

type websiteAlias struct {
	Name string `json:"name"`
}

// siteBackups is what a command reads of api.SiteBackups.
type siteBackups struct {
	Domain      string                    `json:"domain"`
	Configured  bool                      `json:"configured"`
	Running     *sitebackups.BackupJob    `json:"running"`
	LastBackup  *sitebackups.BackupResult `json:"last_backup"`
	LastRestore *sitebackups.BackupResult `json:"last_restore"`
	Snapshots   []struct {
		ID        string    `json:"id"`
		Time      time.Time `json:"time"`
		Bytes     uint64    `json:"bytes"`
		Files     uint64    `json:"files"`
		Databases []string  `json:"databases"`
	} `json:"snapshots"`
	SnapshotsError          string `json:"snapshots_error"`
	SnapshotsErrorTechnical string `json:"snapshots_error_technical"`
}

// panelRefusal is an answer that is not a success, in the panel's words.
type panelRefusal struct {
	status    int
	detail    string
	technical []string
}

func (e *panelRefusal) Error() string {
	text := e.detail
	if text == "" {
		text = fmt.Sprintf("The panel refused the request (HTTP %d) without saying why. Look at its log, then try again.", e.status)
	}
	if len(e.technical) > 0 {
		text += "\nTechnical details: " + strings.Join(e.technical, "; ")
	}
	return text
}

type websitesClient struct {
	*siteClient
	state  string
	secret string // a password this command sent, kept out of what it prints
}

func runWebsites(args []string, state, base string, out, errs io.Writer) error {
	if len(args) == 0 {
		return errors.New(websitesUse)
	}
	sub := args[0]
	for _, arg := range args[1:] {
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if strings.HasPrefix(arg, "-") && (name == "password" || name == "admin-password" || name == "database-password") {
			return errors.New("A password is never an option, because other users on this server can read a command's arguments. Nothing was done. Use --password-file or --database-password-file with a file only you can read, or - for standard input.")
		}
	}
	var domain, kind, php, plan, disk, title, adminUser, adminEmail, passwordFile, databaseFile, id, confirm, what, reason string
	var wait, asJSON, asIs bool
	f := flag.NewFlagSet("websites "+sub, flag.ContinueOnError)
	// The flag package would repeat a value it cannot read.
	f.SetOutput(io.Discard)
	text := func(into *string, names ...string) {
		for _, name := range names {
			f.StringVar(into, name, "", "")
		}
	}
	switch sub {
	case "list":
		f.BoolVar(&asJSON, "json", false, "")
	case "create":
		text(&domain, "domain")
		text(&kind, "type")
		text(&php, "php")
		text(&plan, "plan")
		text(&disk, "disk")
		text(&title, "title")
		text(&adminUser, "admin-user")
		text(&adminEmail, "admin-email")
		text(&passwordFile, "password-file")
		text(&databaseFile, "database-password-file")
		f.BoolVar(&wait, "wait", false, "")
		f.BoolVar(&asJSON, "json", false, "")
	case "job":
		text(&id, "id")
		f.BoolVar(&wait, "wait", false, "")
		f.BoolVar(&asJSON, "json", false, "")
	case "backup":
		text(&domain, "domain")
		f.BoolVar(&wait, "wait", false, "")
	case "backups":
		text(&domain, "domain")
		f.BoolVar(&asJSON, "json", false, "")
	case "restore":
		text(&domain, "domain")
		text(&id, "backup")
		text(&what, "what")
		text(&confirm, "confirm")
		f.BoolVar(&asIs, "no-backup-first", false, "")
		f.BoolVar(&wait, "wait", false, "")
	case "suspend":
		text(&domain, "domain")
		text(&reason, "reason")
	case "resume":
		text(&domain, "domain")
	case "delete":
		text(&domain, "domain")
		text(&confirm, "confirm")
		text(&id, "id")
	default:
		return errors.New(websitesUse)
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return fmt.Errorf("websites %s was given an option or word it does not take. Nothing was done. Run panelctl help for its options.", sub)
	}
	var endpoint, secret string
	var body map[string]any
	switch sub {
	case "create":
		if domain == "" || php == "" || (kind != "wordpress" && kind != "php") {
			return errors.New("create requires --domain, --type wordpress or php, and --php with a version such as 8.3")
		}
		body = map[string]any{"domain": domain, "php_version": php}
		if plan != "" && disk != "" {
			return errors.New("Give --plan or --disk, not both: a plan has its own disk limit. Nothing was started.")
		}
		if plan != "" {
			body["plan"] = plan
		}
		if disk != "" {
			mib := accountLimit(disk, 1024, 1<<20)
			if mib == 0 {
				return errors.New("--disk is a whole number of MiB from 1024 to 1048576")
			}
			body["quota_mib"] = mib
		}
		var err error
		if kind == "wordpress" {
			if title == "" || adminUser == "" || adminEmail == "" || passwordFile == "" || databaseFile != "" {
				return errors.New("a WordPress website requires --title, --admin-user, --admin-email and --password-file, and takes no --database-password-file: the panel makes its database itself")
			}
			if secret, err = readPassword(passwordFile); err != nil {
				return err
			}
			endpoint = "/api/v1/websites/wordpress"
			body["title"], body["admin_user"], body["admin_email"], body["admin_password"] = title, adminUser, adminEmail, secret
		} else {
			if title != "" || adminUser != "" || adminEmail != "" || passwordFile != "" {
				return errors.New("a PHP website has no WordPress title or admin account: leave out --title, --admin-user, --admin-email and --password-file")
			}
			endpoint = "/api/v1/websites/php"
			body["database"], body["database_password"] = "none", ""
			if databaseFile != "" {
				if secret, err = readPassword(databaseFile); err != nil {
					return err
				}
				body["database"], body["database_password"] = "create", secret
			}
		}
	case "job":
		if !wizard.ValidID(id) {
			return errors.New("job requires --id with the job ID that websites create printed: 32 letters a to f and digits")
		}
	case "backup", "backups", "restore", "suspend", "resume", "delete":
		if domain == "" {
			return fmt.Errorf("%s requires --domain with a website's domain as websites list shows it", sub)
		}
		if sub == "restore" && (!backupID.MatchString(id) || (what != "files" && what != "database" && what != "both")) {
			return errors.New("restore requires --backup with an ID as websites backups lists it, and --what files, database or both")
		}
		if sub == "restore" && confirm != domain {
			return fmt.Errorf("%s Nothing was done. Give --confirm with the website's domain again to do it.", restoreEffect[what])
		}
		if sub == "delete" && confirm != domain {
			return errors.New(confirmDelete)
		}
	}
	c, done, err := openPanel(state, base, secret)
	if err != nil {
		return err
	}
	defer done()
	switch sub {
	case "list":
		return c.list(asJSON, out)
	case "job":
		return c.job(id, wait, asJSON, out, errs)
	case "create":
		return c.create(endpoint, body, wait, asJSON, out, errs)
	}
	_, sites, err := c.sites()
	if err != nil {
		return err
	}
	var site websiteRow
	if sub == "delete" {
		site, err = c.pickToDelete(sites, domain, id)
	} else {
		site, err = c.pick(sites, domain)
	}
	if err != nil {
		return err
	}
	switch sub {
	case "backups":
		return c.backups(site, asJSON, out)
	case "restore":
		return c.restore(site, id, what, !asIs, wait, out, errs)
	case "suspend":
		given := false
		f.Visit(func(set *flag.Flag) { given = given || set.Name == "reason" })
		if !given {
			return c.setState(site, "suspended", nil, out, errs)
		}
		return c.setState(site, "suspended", &reason, out, errs)
	case "resume":
		return c.setState(site, "active", nil, out, errs)
	case "delete":
		return c.remove(site, out)
	}
	return c.backup(site, wait, out, errs)
}

// openPanel signs in to the panel with its access key. done signs out again.
func openPanel(state, base, secret string) (c *websitesClient, done func(), err error) {
	client, err := newSiteClient(base)
	if err != nil {
		return nil, nil, err
	}
	c = &websitesClient{siteClient: client, state: state, secret: secret}
	if err = c.signIn(context.Background()); err != nil {
		return nil, nil, err
	}
	// Bounded by itself: after a long wait was stopped, a stuck panel must
	// not hold the command for as long as a read may take.
	return c, func() {
		ctx, cancel := context.WithTimeout(context.Background(), logoutWait)
		defer cancel()
		_, _, _ = c.send(ctx, http.MethodPost, "/api/v1/session/logout", map[string]any{})
	}, nil
}

var backupID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// What a command that loses something says until the domain is given twice,
// as the panel's own dialogs ask.
var restoreEffect = map[string]string{
	"files":    "This restore replaces the website's files by the backup's copies. Files added since the backup stay.",
	"database": "This restore replaces the database by the backup's copy: what changed since, such as new posts and orders, is lost.",
	"both":     "This restore replaces the website's files and database by the backup's copies. Files added since the backup stay; what changed in the database since, such as new posts and orders, is lost.",
}

const confirmDelete = "Deleting a website removes its files, database, certificate, scheduled jobs and hosting account from this server, and it cannot be undone. Backups on the backup storage stay. Nothing was done. Give --confirm with the website's domain again to do it."

// readPassword takes a password from a file only its owner can read, or from
// standard input. No message repeats the path: someone may have typed the
// password where the path goes.
func readPassword(path string) (string, error) {
	var in io.Reader
	if path == "-" {
		if info, err := passwordInput.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
			return "", errors.New("Standard input is a terminal or empty device, where a typed password would show on screen. Nothing was started. Pipe the password in, or put it in a file only you can read.")
		}
		in = passwordInput
	} else {
		// A pipe by name would block the open until somebody wrote to it.
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", errors.New("The password file could not be read: it is missing, closed to you or not an ordinary file. Nothing was started. Check the path, or give - for standard input.")
		}
		file, err := os.Open(path)
		if err != nil {
			return "", errors.New("The password file could not be opened. Nothing was started. Check that you may read it.")
		}
		defer file.Close()
		if info, err = file.Stat(); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return "", errors.New("The password file can be read or written by others than its owner, so it was not used. Nothing was started. Run chmod 600 on it, and change the password if others may have read it.")
		}
		// Another user's file is that user's choice of password, not ours.
		if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Geteuid() {
			return "", errors.New("The password file belongs to another user than the one running panelctl, so it was not used. Nothing was started. Give the file to that user with chown, or give - and pipe the password to standard input.")
		}
		in = file
	}
	raw, err := io.ReadAll(io.LimitReader(in, 1025))
	if err != nil || len(raw) > 1024 {
		return "", errors.New("The password could not be read, or is longer than 1024 bytes. Nothing was started.")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if password == "" || strings.ContainsAny(password, "\r\n") {
		return "", errors.New("The password must be one line that is not empty. Nothing was started.")
	}
	// The panel's own minimum. Sent shorter, its refusal could repeat the
	// password inside a word, and hiding it there would show where.
	if len(password) < 12 {
		return "", errors.New("The password is shorter than 12 bytes, and the panel takes 12 to 128 characters. Nothing was started. Use a longer one.")
	}
	return password, nil
}

// plain makes the panel's text safe for a terminal, without the password.
func (c *websitesClient) plain(text string) string {
	if c.secret != "" {
		text = strings.ReplaceAll(text, c.secret, "[password]")
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
}

// call makes one request within wait and reads its answer into into.
func (c *websitesClient) call(ctx context.Context, wait time.Duration, method, path string, body, into any) error {
	c.client.Timeout = wait
	if transport, ok := c.client.Transport.(*http.Transport); ok {
		transport.ResponseHeaderTimeout = wait
	}
	status, raw, err := c.send(ctx, method, path, body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		var problem struct {
			Detail string `json:"detail"`
			Errors []struct {
				Message  string `json:"message"`
				Location string `json:"location"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(raw, &problem)
		refusal := &panelRefusal{status: status, detail: c.plain(problem.Detail)}
		for _, e := range problem.Errors {
			// One with a location only repeats which field was refused.
			if e.Location == "" && e.Message != "" {
				refusal.technical = append(refusal.technical, c.plain(e.Message))
			}
		}
		return refusal
	}
	if json.Unmarshal(raw, into) != nil {
		return errors.New("The panel's answer could not be read. Check that --panel-url is the panel's address and that panelctl is of the same release.")
	}
	return nil
}

func (c *websitesClient) signIn(ctx context.Context) error {
	key, err := readOperatorKey(c.state)
	if err != nil {
		return fmt.Errorf("%w. Run this as root or the panel's user, with --state naming the panel's state folder (/var/lib/sifpanel/state where the installer put it)", err)
	}
	c.csrf = ""
	var session struct {
		Authenticated bool   `json:"authenticated"`
		CSRF          string `json:"csrf_token"`
	}
	err = c.call(ctx, websiteReadWait, http.MethodPost, "/api/v1/session/login", map[string]string{"access_key": key}, &session)
	if errors.Is(err, errPanelNoAnswer) {
		return fmt.Errorf("The panel did not answer at %s. Check that it is running and that --panel-url is its address: %w", c.base, err)
	}
	var refusal *panelRefusal
	if errors.As(err, &refusal) {
		switch refusal.status {
		case http.StatusUnauthorized:
			return fmt.Errorf("The panel did not take the access key of --state. Check that it is the running panel's state folder: %w", err)
		case http.StatusTooManyRequests:
			return fmt.Errorf("The panel has had too many sign-ins in a short time, so nothing was done. Wait 3 seconds and run the command again; in a script that runs many, leave 3 seconds between them. The panel said: %w", err)
		}
	}
	if err != nil {
		return fmt.Errorf("The panel did not sign this command in, so nothing was done: %w", err)
	}
	if !session.Authenticated || session.CSRF == "" {
		return errors.New("panel operator session unavailable")
	}
	c.csrf = session.CSRF
	return nil
}

// unreachable is a failure that a later try may not meet: a panel that
// restarts, or one of the services behind it that did not answer.
func unreachable(err error) bool {
	var refusal *panelRefusal
	if errors.As(err, &refusal) {
		// A panel without the service answers 503 for as long as it runs.
		if strings.Contains(refusal.detail, "not set up on this server") {
			return false
		}
		return refusal.status == 429 || refusal.status >= 500
	}
	return errors.Is(err, errPanelNoAnswer)
}

// follow calls look until it says the job ended. again is the command that
// takes up the wait, or shows how the job ended.
func (c *websitesClient) follow(interval, limit time.Duration, again string, errs io.Writer, look func(context.Context) (bool, error)) error {
	ctx, stop := waitContext()
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	silent, last := false, error(nil)
	for {
		done, err := look(ctx)
		var refusal *panelRefusal
		if errors.As(err, &refusal) && refusal.status == http.StatusUnauthorized {
			// A restart can end the session.
			if err = c.signIn(ctx); err == nil {
				done, err = look(ctx)
			}
		}
		if err == nil && silent {
			fmt.Fprintln(errs, "The panel answers again.")
			silent, last = false, nil
		}
		switch {
		case done:
			return err
		case ctx.Err() != nil:
		case unreachable(err):
			if last = err; !silent {
				fmt.Fprintf(errs, "The panel cannot say how it goes just now; still waiting. %s\n", err)
				silent = true
			}
		case err != nil:
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(interval):
			continue
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if last != nil {
				return fmt.Errorf("Gave up waiting after %s: the panel last said %q. The job may still be running. Look again with: %s", limit, last.Error(), again)
			}
			return fmt.Errorf("Gave up waiting after %s. The job may still be running. Look again with: %s", limit, again)
		}
		return fmt.Errorf("Stopped waiting. The job goes on in the panel. Look again with: %s", again)
	}
}

func printJSON(out io.Writer, v any) error {
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

func (c *websitesClient) sites() (json.RawMessage, []websiteRow, error) {
	var raw json.RawMessage
	if err := c.call(context.Background(), websiteReadWait, http.MethodGet, "/api/v1/websites/sites", nil, &raw); err != nil {
		return nil, nil, err
	}
	var list struct {
		Sites []websiteRow `json:"sites"`
	}
	if json.Unmarshal(raw, &list) != nil || list.Sites == nil {
		return nil, nil, errors.New("The panel's list of websites could not be read. Check that panelctl is of the same release as the panel.")
	}
	return raw, list.Sites, nil
}

func (c *websitesClient) list(asJSON bool, out io.Writer) error {
	raw, sites, err := c.sites()
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(out, raw)
	}
	if len(sites) == 0 {
		_, err = fmt.Fprintln(out, "There are no websites. Make one with panelctl websites create.")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "DOMAIN\tTYPE\tSTATE\tPHP\tHTTPS\tLAST BACKUP")
	for _, s := range sites {
		https, backup := "off", "-"
		switch {
		case s.HTTPS.On:
			https = "on"
		case s.HTTPS.Temporary:
			https = "temporary"
		}
		if b := s.LastBackup; b != nil {
			backup = b.Status + " " + b.FinishedAt.UTC().Format("2006-01-02 15:04 UTC")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.plain(s.Domain), c.plain(s.Kind), c.plain(s.State), c.plain(s.PHPVersion), https, c.plain(backup))
	}
	return w.Flush()
}

// pick is the website whose own domain is exactly domain. A website whose
// delete stopped half way stays on the list, and its domain can have a new
// website by then: that one is meant.
func (c *websitesClient) pick(sites []websiteRow, domain string) (websiteRow, error) {
	var left *websiteRow
	for i, s := range sites {
		if s.Domain != domain {
			continue
		}
		if s.State != partlyDeleted {
			return s, nil
		}
		left = &sites[i]
	}
	if left != nil {
		return *left, nil
	}
	for _, s := range sites {
		if slices.Contains(s.Aliases, websiteAlias{domain}) {
			return websiteRow{}, fmt.Errorf("%s is another domain of the website %s. Nothing was done. Give the website's own domain, %s.", c.plain(domain), c.plain(s.Domain), c.plain(s.Domain))
		}
	}
	return websiteRow{}, fmt.Errorf("No website has the domain %s. Nothing was done. Run panelctl websites list and give a domain exactly as it is shown.", c.plain(domain))
}

// pickToDelete is pick for a delete, which must not guess: where the domain
// is on the list twice, id says which one goes.
func (c *websitesClient) pickToDelete(sites []websiteRow, domain, id string) (websiteRow, error) {
	var with []websiteRow
	for _, s := range sites {
		if s.Domain == domain {
			with = append(with, s)
		}
	}
	if id != "" {
		if i := slices.IndexFunc(with, func(s websiteRow) bool { return s.AccountID == id }); i >= 0 {
			return with[i], nil
		}
		return websiteRow{}, fmt.Errorf("No website with the domain %s has that --id. Nothing was done. If an earlier delete was to go on, it has ended: look with panelctl websites list.", c.plain(domain))
	}
	if len(with) < 2 {
		return c.pick(sites, domain)
	}
	text := fmt.Sprintf("%s is on the list %d times, because an earlier delete stopped half way. Nothing was done. Give --id with the one to delete:", c.plain(domain), len(with))
	for _, s := range with {
		text += fmt.Sprintf("\n  --id %s  %s", c.plain(s.AccountID), c.plain(s.State))
	}
	return websiteRow{}, errors.New(text)
}

// jobAnswer is the answer of the wizard's routes, and its job read.
type jobAnswer struct {
	raw json.RawMessage
	Job wizard.Job
}

func (c *websitesClient) readJob(ctx context.Context, wait time.Duration, method, path string, body any) (jobAnswer, error) {
	var answer jobAnswer
	if err := c.call(ctx, wait, method, path, body, &answer.raw); err != nil {
		return answer, err
	}
	var read struct {
		Job wizard.Job `json:"job"`
	}
	if json.Unmarshal(answer.raw, &read) != nil || !wizard.ValidID(read.Job.ID) {
		return answer, errors.New("The panel's answer about the job could not be read. Check that panelctl is of the same release as the panel.")
	}
	answer.Job = read.Job
	return answer, nil
}

func (c *websitesClient) create(endpoint string, body map[string]any, wait, asJSON bool, out, errs io.Writer) error {
	answer, err := c.readJob(context.Background(), websiteStartWait, http.MethodPost, endpoint, body)
	if err != nil {
		var refusal *panelRefusal
		if errors.As(err, &refusal) {
			return err
		}
		// No answer, or one that cannot be read: the job may have started.
		return fmt.Errorf("The website may or may not be being made. Look at Websites in the panel, or run panelctl websites list in a few minutes, before you create it again. What went wrong: %w", err)
	}
	progress := out
	if asJSON {
		progress = errs
	}
	fmt.Fprintf(progress, "Started %s. Job ID: %s\n", c.plain(answer.Job.Domain), answer.Job.ID)
	if wait {
		return c.waitJob(answer.Job.ID, asJSON, out, errs)
	}
	if asJSON {
		return printJSON(out, answer.raw)
	}
	_, err = fmt.Fprintf(out, "It is made in the background. Follow it with: panelctl websites job --id %s --wait\n", answer.Job.ID)
	return err
}

func (c *websitesClient) job(id string, wait, asJSON bool, out, errs io.Writer) error {
	if wait {
		return c.waitJob(id, asJSON, out, errs)
	}
	answer, err := c.readJob(context.Background(), websiteReadWait, http.MethodGet, "/api/v1/websites/jobs/"+id, nil)
	if err != nil {
		return err
	}
	if asJSON {
		if err = printJSON(out, answer.raw); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(out, "%s: %s\n", c.plain(answer.Job.Domain), c.plain(answer.Job.State))
		c.steps(out, answer.Job, map[string]string{})
		if answer.Job.State == wizard.StateSucceeded {
			c.result(out, answer.Job)
		}
	}
	// So that "job --id X && next" stops at a website that was not made.
	if answer.Job.State == wizard.StateFailed {
		return errors.New(c.failure(answer.Job))
	}
	return nil
}

// steps prints each step that began or ended since seen.
func (c *websitesClient) steps(out io.Writer, job wizard.Job, seen map[string]string) {
	for _, s := range job.Steps {
		if s.State == wizard.StepPending || seen[s.Name] == s.State {
			continue
		}
		seen[s.Name] = s.State
		line := s.Title + ": " + s.State
		// A failed step's words are in the job's failure.
		if s.Message != "" && s.State != wizard.StepFailed {
			line += ". " + s.Message
		}
		if s.Technical != "" {
			line += " (Technical details: " + s.Technical + ")"
		}
		fmt.Fprintln(out, c.plain(line))
	}
}

func (c *websitesClient) result(out io.Writer, job wizard.Job) {
	r := job.Result
	if r == nil {
		return
	}
	// A move succeeds once the copy is made, before it is compared.
	if job.Kind == wizard.KindMigration {
		fmt.Fprintf(out, "The copy from the old server is made: %s\nThe move is not finished: compare the copy with the old website before the domain points here. Open the move in the panel, under Websites, Move a website here.\n", c.plain(r.URL))
		return
	}
	fmt.Fprintf(out, "The website is ready: %s\n", c.plain(r.URL))
	if r.AdminURL != "" {
		admin := "WordPress admin"
		if job.App != nil {
			admin = c.plain(job.App.Name) + " admin"
		}
		fmt.Fprintf(out, "%s: %s\n", admin, c.plain(r.AdminURL))
	}
	if r.Database != "" {
		fmt.Fprintf(out, "Database and database user: %s\n", c.plain(r.Database))
	}
}

func (c *websitesClient) failure(job wizard.Job) string {
	f := job.Error
	if f == nil {
		return "The job failed without saying why. Look at Websites in the panel."
	}
	text := c.plain(f.What) + "\nWhy: " + c.plain(f.Why) + "\nWhat to do next: " + c.plain(f.Next)
	if f.Technical != "" {
		text += "\nTechnical details: " + c.plain(f.Technical)
	}
	return text
}

func (c *websitesClient) waitJob(id string, asJSON bool, out, errs io.Writer) error {
	progress := out
	if asJSON {
		progress = errs
	}
	seen := map[string]string{}
	var last jobAnswer
	err := c.follow(websitePoll, websiteWaitLimit, "panelctl websites job --id "+id+" --wait", errs, func(ctx context.Context) (bool, error) {
		answer, err := c.readJob(ctx, websiteReadWait, http.MethodGet, "/api/v1/websites/jobs/"+id, nil)
		if err != nil {
			return false, err
		}
		last = answer
		c.steps(progress, answer.Job, seen)
		return answer.Job.State != wizard.StateRunning, nil
	})
	if err != nil {
		return err
	}
	if asJSON {
		if err = printJSON(out, last.raw); err != nil {
			return err
		}
	}
	if last.Job.State != wizard.StateSucceeded {
		return errors.New(c.failure(last.Job))
	}
	if !asJSON {
		c.result(out, last.Job)
	}
	return nil
}

func (c *websitesClient) readBackups(ctx context.Context, site websiteRow) (json.RawMessage, siteBackups, error) {
	var raw json.RawMessage
	var read siteBackups
	if err := c.call(ctx, backupReadWait, http.MethodGet, "/api/v1/websites/sites/"+site.AccountID+"/backups", nil, &raw); err != nil {
		return nil, read, err
	}
	if json.Unmarshal(raw, &read) != nil || read.Domain == "" {
		return nil, read, errors.New("The panel's answer about the backups could not be read. Check that panelctl is of the same release as the panel.")
	}
	return raw, read, nil
}

func (c *websitesClient) backupFailure(b sitebackups.BackupResult) string {
	text := c.plain(b.Message)
	if b.Step != "" || b.Detail != "" {
		text += "\nTechnical details: " + c.plain(strings.TrimSpace(b.Step+" "+b.Detail))
	}
	return text
}

func (c *websitesClient) backups(site websiteRow, asJSON bool, out io.Writer) error {
	raw, read, err := c.readBackups(context.Background(), site)
	if err != nil {
		return err
	}
	var unread error
	if read.SnapshotsError != "" {
		unread = errors.New(c.plain(read.SnapshotsError))
		if read.SnapshotsErrorTechnical != "" {
			unread = fmt.Errorf("%w\nTechnical details: %s", unread, c.plain(read.SnapshotsErrorTechnical))
		}
	}
	if asJSON {
		if err = printJSON(out, raw); err != nil {
			return err
		}
		return unread
	}
	if read.Running != nil {
		fmt.Fprintf(out, "A %s is running since %s.\n", c.plain(read.Running.Kind), read.Running.StartedAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if b := read.LastBackup; b != nil {
		fmt.Fprintf(out, "Last backup %s at %s: %s\n", c.plain(b.Status), b.FinishedAt.UTC().Format("2006-01-02 15:04 UTC"), c.backupFailure(*b))
	}
	if r := read.LastRestore; r != nil {
		fmt.Fprintf(out, "Last restore %s at %s: %s\n", c.plain(r.Status), r.FinishedAt.UTC().Format("2006-01-02 15:04 UTC"), c.backupFailure(*r))
	}
	switch {
	case unread != nil:
		return unread
	case !read.Configured:
		_, err = fmt.Fprintln(out, "Backup storage is not set up, so there are no backups. Set it up under Backups in the panel.")
		return err
	case len(read.Snapshots) == 0:
		_, err = fmt.Fprintf(out, "%s has no backups yet. Make one with panelctl websites backup --domain %s.\n", c.plain(site.Domain), c.plain(site.Domain))
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "MADE\tFILES\tBYTES\tDATABASES\tID")
	for _, s := range read.Snapshots {
		databases := strings.Join(s.Databases, ",")
		if databases == "" {
			databases = "-"
		}
		fmt.Fprintf(w, "%s\t%d\t%d\t%s\t%s\n", s.Time.UTC().Format("2006-01-02 15:04 UTC"), s.Files, s.Bytes, c.plain(databases), c.plain(s.ID))
	}
	return w.Flush()
}

func (c *websitesClient) backup(site websiteRow, wait bool, out, errs io.Writer) error {
	var answer struct {
		Running sitebackups.BackupJob `json:"running"`
	}
	look := "panelctl websites backups --domain " + c.plain(site.Domain)
	err := c.call(context.Background(), websiteStartWait, http.MethodPost, "/api/v1/websites/sites/"+site.AccountID+"/backups", map[string]any{}, &answer)
	if err != nil {
		return unanswered(err, "The backup may or may not have started. Look before you ask again, with "+look+".")
	}
	return c.started(site, answer.Running, wait, look, out, errs, func(read siteBackups) *sitebackups.BackupResult { return read.LastBackup })
}

// restore puts one of the website's backups back, after a backup of the
// website as it is unless first is false.
func (c *websitesClient) restore(site websiteRow, id, what string, first, wait bool, out, errs io.Writer) error {
	var answer struct {
		Running sitebackups.BackupJob `json:"running"`
	}
	look := "panelctl websites backups --domain " + c.plain(site.Domain)
	err := c.call(context.Background(), backupReadWait+websiteStartWait, http.MethodPost, "/api/v1/websites/sites/"+site.AccountID+"/backups/restore",
		map[string]any{"snapshot": id, "what": what, "confirm_domain": site.Domain, "expected_revision": site.Revision, "backup_first": first}, &answer)
	if err != nil {
		return unanswered(err, "The restore may or may not have started. Look before you ask again, with "+look+".")
	}
	return c.started(site, answer.Running, wait, look, out, errs, func(read siteBackups) *sitebackups.BackupResult { return read.LastRestore })
}

// unanswered is err, with maybe in front when the panel gave no answer that
// says whether it did what was asked.
func unanswered(err error, maybe string) error {
	var refusal *panelRefusal
	if errors.As(err, &refusal) {
		return err
	}
	return fmt.Errorf("%s What went wrong: %w", maybe, err)
}

// setState suspends a website, or lets it answer again.
func (c *websitesClient) setState(site websiteRow, state string, reason *string, out, errs io.Writer) error {
	domain := c.plain(site.Domain)
	if state == "active" && site.State == "active" {
		_, err := fmt.Fprintf(out, "%s is not suspended. Nothing was changed.\n", domain)
		return err
	}
	body := map[string]any{"state": state, "expected_revision": site.Revision}
	if reason != nil {
		body["reason"] = *reason
	}
	var changed struct {
		State   string `json:"state"`
		Warning string `json:"suspension_warning"`
	}
	if err := c.call(context.Background(), websiteChangeWait, http.MethodPost, "/api/v1/websites/sites/"+site.AccountID+"/state", body, &changed); err != nil {
		return unanswered(err, "The website may or may not have changed. Look at its state with panelctl websites list before you ask again.")
	}
	if changed.State != state {
		return fmt.Errorf("The panel's answer says %s is %q. Look at its state with panelctl websites list.", domain, c.plain(changed.State))
	}
	if changed.Warning != "" {
		fmt.Fprintln(errs, c.plain(changed.Warning))
	}
	text := "%s is suspended: visitors get an error page, its PHP and scheduled jobs stop, and nobody can sign in to its hosting account or its mailboxes. Nothing is deleted. Undo it with panelctl websites resume --domain %[1]s.\n"
	if state == "active" {
		text = "%s is active again.\n"
	}
	_, err := fmt.Fprintf(out, text, domain)
	return err
}

// remove deletes a website, or goes on with a delete that ended half way.
func (c *websitesClient) remove(site websiteRow, out io.Writer) error {
	var done struct {
		Domain         string   `json:"domain"`
		Removed        []string `json:"removed"`
		Kept           []string `json:"kept"`
		SuspendedFirst bool     `json:"suspended_first"`
	}
	err := c.call(context.Background(), websiteChangeWait, http.MethodPost, "/api/v1/websites/sites/"+site.AccountID+"/delete",
		map[string]any{"confirm_domain": site.Domain, "expected_revision": site.Revision}, &done)
	if err != nil {
		return unanswered(err, "The website may or may not be deleted, or only in part. Look with panelctl websites list. If it is still there, run the same command again with --id "+c.plain(site.AccountID)+" and it goes on from there.")
	}
	if done.Domain != site.Domain {
		return errors.New("The panel's answer about the delete could not be read. Look with panelctl websites list.")
	}
	if done.SuspendedFirst {
		fmt.Fprintln(out, "Some of its processes kept running, so the panel suspended it first to stop them.")
	}
	// Nothing is left to remove when an earlier delete did it all and only
	// its answer was lost.
	removed := ""
	if len(done.Removed) > 0 {
		removed = " Removed: " + c.plain(strings.Join(done.Removed, ", ")) + "."
	}
	fmt.Fprintf(out, "%s is deleted.%s\n", c.plain(done.Domain), removed)
	if len(done.Kept) > 0 {
		fmt.Fprintf(out, "Left alone, because they are not registered to this website: %s.\n", c.plain(strings.Join(done.Kept, ", ")))
	}
	return nil
}

// started says which job began, and with wait follows it to its result,
// which ended reads.
func (c *websitesClient) started(site websiteRow, job sitebackups.BackupJob, wait bool, look string, out, errs io.Writer, ended func(siteBackups) *sitebackups.BackupResult) error {
	kind, limit := "backup", backupWaitLimit
	if job.Kind == "restore" {
		kind, limit = "restore", restoreWaitLimit
	}
	started := job.StartedAt
	if started.IsZero() {
		return fmt.Errorf("The panel's answer did not say which job it started. Look with: %s", look)
	}
	fmt.Fprintf(out, "%s of %s started.\n", strings.ToUpper(kind[:1])+kind[1:], c.plain(site.Domain))
	if !wait {
		_, err := fmt.Fprintf(out, "It runs in the background. See how it ends with: %s\n", look)
		return err
	}
	return c.follow(backupPoll, limit, look, errs, func(ctx context.Context) (bool, error) {
		_, read, err := c.readBackups(ctx, site)
		if err != nil {
			return false, err
		}
		switch last := ended(read); {
		case read.Running != nil && read.Running.StartedAt.Equal(started):
			return false, nil
		case last == nil || !last.StartedAt.Equal(started):
			// The panel keeps a running job in memory only.
			return true, fmt.Errorf("The panel no longer says this %s runs and has no record of how it ended, which happens when the panel restarts during one. Look with %s before you ask for it again.", kind, look)
		case last.Status != "succeeded":
			return true, errors.New(c.backupFailure(*last))
		default:
			fmt.Fprintln(out, c.plain(last.Message))
			return true, nil
		}
	})
}
