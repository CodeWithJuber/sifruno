package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/operator"
	"sifruno/internal/wizard"
)

// WordPressCreateBody is the wizard's request for a WordPress site.
type WordPressCreateBody struct {
	Domain        string `json:"domain" maxLength:"253" doc:"Lowercase domain name, such as example.com."`
	Title         string `json:"title" maxLength:"200" doc:"Site title, 1 to 200 bytes."`
	AdminUser     string `json:"admin_user" pattern:"^[A-Za-z0-9_.@][A-Za-z0-9_.@-]{0,59}$" doc:"WordPress admin username."`
	AdminEmail    string `json:"admin_email" maxLength:"100" doc:"WordPress admin email, a plain address."`
	AdminPassword string `json:"admin_password" minLength:"12" maxLength:"128" format:"password" writeOnly:"true" doc:"WordPress admin password. Held only in memory, never stored or returned; the job drops its reference when it ends, after the install step or after undoing a failed job."`
	PHPVersion    string `json:"php_version" enum:"8.1,8.2,8.3,8.4" doc:"PHP version for the site."`
	QuotaMiB      int    `json:"quota_mib,omitempty" minimum:"1024" maximum:"1048576" default:"1024" doc:"Initial disk limit in MiB. Omit for 1024 MiB, or to take the plan's."`
	Plan          string `json:"plan,omitempty" doc:"The ID or name of the plan the website is put on, which then gives its disk and other limits. Leave quota_mib out with it. Left out: no plan. A reseller always gives one of its own, by ID."`
	Customer      string `json:"customer,omitempty" doc:"For a reseller: the username of its customer the website is for. Left out: the website is on the reseller's own list alone. An admin leaves it out."`
}

type wordpressCreateInput struct{ Body WordPressCreateBody }

// PHPSiteCreateBody is the wizard's request for a PHP site: an empty site
// with its own PHP version, a placeholder page and, if asked, a database.
type PHPSiteCreateBody struct {
	Domain           string `json:"domain" maxLength:"253" doc:"Lowercase domain name, such as example.com."`
	PHPVersion       string `json:"php_version" enum:"8.1,8.2,8.3,8.4" doc:"PHP version for the site."`
	Database         string `json:"database" enum:"none,create" doc:"create also makes a database and its user, both named <username>_wp, with every privilege on that database."`
	DatabasePassword string `json:"database_password" maxLength:"128" format:"password" writeOnly:"true" doc:"The database user's password when database is create: 12 to 128 bytes, no control characters, no space at the start or end. Empty or left out otherwise. Held only in memory, never stored or returned."`
	QuotaMiB         int    `json:"quota_mib,omitempty" minimum:"1024" maximum:"1048576" default:"1024" doc:"Initial disk limit in MiB. Omit for 1024 MiB, or to take the plan's."`
	Plan             string `json:"plan,omitempty" doc:"The ID or name of the plan the website is put on, which then gives its disk and other limits. Leave quota_mib out with it. Left out: no plan. A reseller always gives one of its own, by ID."`
	Customer         string `json:"customer,omitempty" doc:"For a reseller: the username of its customer the website is for. Left out: the website is on the reseller's own list alone. An admin leaves it out."`
}

type phpSiteCreateInput struct{ Body PHPSiteCreateBody }
type websiteJobInput struct {
	ID string `path:"id"`
}
type websiteJobBody struct {
	Job wizard.Job `json:"job"`
}
type websiteJobOutput struct{ Body websiteJobBody }
type websiteJobListBody struct {
	Jobs []wizard.Job `json:"jobs"`
}
type websiteJobListOutput struct{ Body websiteJobListBody }

const wizardUnavailable = "Website creation is not set up on this server"

// wizardFields are each POST's keys under /api/v1/websites, exactly as the
// contract spells them and in its order: the wizard's request, and the site
// page's changes by action. A key is text unless it is whole, a flag or rows.
type wizardField struct {
	name          string
	whole         bool // a whole number, as a revision is
	flag          bool // true or false, as a switch is
	rows          bool // a list of objects that hold text only
	texts         bool // a list of texts
	objects       bool // a list, whose objects the caller checks
	optionalLimit bool // a positive integer with a default only when omitted
	optional      bool // named with "optionally with"
}

var createQuota = wizardField{name: "quota_mib", whole: true, optionalLimit: true}

var wizardFields = map[string][]wizardField{
	"wordpress": {{name: "domain"}, {name: "title"}, {name: "admin_user"}, {name: "admin_email"}, {name: "admin_password"}, {name: "php_version"}, createQuota, {name: "plan", optional: true}, {name: "customer", optional: true}},
	"php-site":  {{name: "domain"}, {name: "php_version"}, {name: "database"}, {name: "database_password"}, createQuota, {name: "plan", optional: true}, {name: "customer", optional: true}},
	"app-site":  {{name: "domain"}, {name: "app"}, {name: "title"}, {name: "admin_user"}, {name: "admin_email"}, {name: "admin_password"}, {name: "php_version"}, createQuota, {name: "plan", optional: true}, {name: "customer", optional: true}},
	"php":       {{name: "php_version"}, {name: "expected_revision", whole: true}},
	"disk":      {{name: "quota_mib", whole: true}, {name: "expected_revision", whole: true}},
	// Named plans (plans.go).
	"plan":        {{name: "plan"}, {name: "expected_revision", whole: true}, {name: "expected_plans_revision", whole: true}},
	"plan-save":   {{name: "name"}, {name: "disk_mib", whole: true}, {name: "processes", whole: true}, {name: "memory_mib", whole: true}, {name: "cpu_percent", whole: true}, {name: "io_mib_per_second", whole: true}, {name: "iops", whole: true}, {name: "tools_off", texts: true, optional: true}, {name: "max_mailboxes", whole: true, optional: true}, {name: "max_databases", whole: true, optional: true}, {name: "max_domains", whole: true, optional: true}, {name: "traffic_gib", whole: true, optional: true}, {name: "expected_revision", whole: true}},
	"plan-delete": {{name: "expected_revision", whole: true}},
	"state":       {{name: "state"}, {name: "expected_revision", whole: true}, {name: "reason"}},
	"folder":      {{name: "expected_revision", whole: true}},
	"note":        {{name: "note"}, {name: "expected_note_revision", whole: true}},
	"delete":      {{name: "confirm_domain"}, {name: "expected_revision", whole: true}},
	// What a customer asks its host for (customer_requests.go).
	"request-send":     {{name: "kind"}, {name: "text"}},
	"request-withdraw": {{name: "request_id"}},
	// A test copy of a WordPress website (website_copy.go).
	"copy": {{name: "domain"}, {name: "expected_revision", whole: true}},
	// A test copy over the website it was made of (website_put_live.go).
	"put-live":      {{name: "copy_account_id"}, {name: "what"}, {name: "confirm_domain"}, {name: "expected_revision", whole: true}, {name: "expected_copy_revision", whole: true}},
	"put-live-undo": {{name: "confirm_domain"}, {name: "expected_revision", whole: true}, {name: "expected_website"}, {name: "keep", flag: true, optional: true}},
	// The site page's domains and redirects.
	"domain-add":      {{name: "domain"}, {name: "expected_revision", whole: true}},
	"domain-remove":   {{name: "domain"}, {name: "expected_revision", whole: true}},
	"redirect-add":    {{name: "from"}, {name: "to"}, {name: "status", whole: true}, {name: "expected_revision", whole: true}},
	"redirect-remove": {{name: "from"}, {name: "expected_revision", whole: true}},
	"always-https":    {{name: "always_https", flag: true}, {name: "expected_revision", whole: true}},
	// A website's own certificate (own_certificate.go).
	"own-certificate":  {{name: "certificate"}, {name: "private_key"}, {name: "expected_revision", whole: true}},
	"free-certificate": {{name: "expected_revision", whole: true}},
	// Protected folders and blocked addresses (website_protection.go).
	"protection": {{name: "change"}, {name: "expected_revision", whole: true}, {name: "folder", optional: true}, {name: "user", optional: true}, {name: "password", optional: true}, {name: "address", optional: true}, {name: "note", optional: true}, {name: "confirm_own_address", flag: true, optional: true}},
	// The web application firewall (firewall.go): the server's, and one
	// website's. rules_off is a list of numbers, checked by the handler.
	"firewall-server": {{name: "enabled", flag: true}, {name: "mode"}, {name: "customers_may_change", flag: true, optional: true}, {name: "expected_revision", whole: true}},
	"firewall":        {{name: "off", flag: true}, {name: "rules_off", objects: true}, {name: "wordpress", flag: true, optional: true}, {name: "expected_revision", whole: true}},
	// A one-time sign-in link for the website's customer (website_sign_in.go).
	"sign-in-link": {},
	// The customer login a website's client signs in with (website_login.go).
	"customer-login": {{name: "username"}, {name: "name"}, {name: "email"}},
	// Move a website here (migrations.go).
	"migration-source":        {{name: "host"}, {name: "port", whole: true}, {name: "via"}},
	"migration-install-key":   {{name: "password"}, {name: "private_key"}, {name: "passphrase"}},
	"migration-whm":           {{name: "address"}, {name: "token"}, {name: "password"}, {name: "ssh_port", whole: true}, {name: "tls_fingerprint"}},
	"migration-login":         {{name: "token"}, {name: "password"}, {name: "port", whole: true}, {name: "tls_fingerprint"}},
	"migration-host-key":      {{name: "fingerprint"}},
	"migration-cancel":        {},
	"migration-stale-cleared": {},
	"migration-archive":       {}, // the backup file's bytes, read as a stream

	"migration": {{name: "source"}, {name: "username"}, {name: "site"}, {name: "php"}, {name: "database_name"}, {name: "database_user"}, {name: "database_password"}, {name: "plan"}},
	// Install a PHP version (php_versions.go).
	"php-install":      {{name: "version"}},
	"migration-verify": {},
	"migration-accept": {{name: "reason"}},
	"migration-ready":  {},

	// Malware scanning (website_malware.go): the scanner's install and the
	// weekly scan, an admin's; a website's scan and its files.
	"malware-install":    {},
	"malware-weekly":     {{name: "enabled", flag: true}, {name: "expected_revision", whole: true}},
	"malware-scan":       {{name: "expected_revision", whole: true}},
	"malware-quarantine": {{name: "path"}, {name: "expected_revision", whole: true}},
	"malware-keep":       {{name: "path"}, {name: "expected_revision", whole: true}},
	"malware-put-back":   {{name: "item"}, {name: "expected_revision", whole: true}},
}

var wholeNumber = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)

// wizardRoute names the POST a request is, as wizardFields keys it, or "".
func wizardRoute(r *http.Request) string {
	if r.Method != http.MethodPost {
		return ""
	}
	switch r.URL.Path {
	case "/api/v1/websites/wordpress":
		return "wordpress"
	case "/api/v1/websites/php":
		return "php-site"
	case appSitesPath:
		return "app-site"
	case phpInstallPath:
		return "php-install"
	case malwareScannerPath:
		return "malware-install"
	case malwareWeeklyPath:
		return "malware-weekly"
	case firewallPath:
		return "firewall-server"
	}
	if route := planRoute(r.URL.Path); route != "" {
		return route
	}
	if route := migrationRoute(r.URL.Path); route != "" {
		return route
	}
	return websiteAction(r.URL.Path)
}

func wizardError(err error) error {
	var refusal *wizard.Refusal
	if !errors.As(err, &refusal) {
		return huma.Error503ServiceUnavailable("The panel could not start the job. Try again.")
	}
	// The form shows a refusal at the field it names.
	var at []error
	if refusal.Field != "" {
		at = append(at, &huma.ErrorDetail{Location: "body." + refusal.Field, Message: refusal.Field + " was refused"})
	}
	switch {
	case errors.Is(err, wizard.ErrInvalid):
		return huma.Error422UnprocessableEntity(refusal.Detail, at...)
	case errors.Is(err, wizard.ErrConflict):
		return huma.Error409Conflict(refusal.Detail, at...)
	default:
		return huma.Error503ServiceUnavailable(refusal.Detail)
	}
}

func registerWizard(a huma.API, o Options) {
	runner := o.Wizard
	registerWebsiteAllowance(a, o)
	op := func(id, method, path string, status int) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: path, DefaultStatus: status, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}
	}
	huma.Register(a, op("create-wordpress-website", http.MethodPost, "/api/v1/websites/wordpress", http.StatusAccepted), func(ctx context.Context, in *wordpressCreateInput) (*websiteJobOutput, error) {
		// The handler drops its references to the password when it returns,
		// and the job drops its own when it ends, after the install step or
		// after undoing a failed job. Go strings cannot be zeroed, so this
		// lets the memory be reused; it does not erase it.
		defer func() { in.Body.AdminPassword = "" }()
		if runner == nil {
			return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
		}
		b := in.Body
		out, err := startWebsite(ctx, o, wizard.Input{Domain: b.Domain, Title: b.Title, AdminUser: b.AdminUser, AdminEmail: b.AdminEmail, AdminPassword: b.AdminPassword, PHPVersion: b.PHPVersion, QuotaMiB: b.QuotaMiB}, b.Plan, b.Customer)
		b.AdminPassword = ""
		if err != nil {
			return nil, err
		}
		// The record of changes names the website this started to make.
		noteActivityID(ctx, "domain", out.Body.Job.Domain)
		return out, nil
	})
	huma.Register(a, op("create-php-website", http.MethodPost, "/api/v1/websites/php", http.StatusAccepted), func(ctx context.Context, in *phpSiteCreateInput) (*websiteJobOutput, error) {
		// As for WordPress: the handler drops its references to the
		// database password when it returns, the job after the database step
		// or after undoing a failed job.
		defer func() { in.Body.DatabasePassword = "" }()
		if runner == nil {
			return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
		}
		b := in.Body
		database := false
		switch b.Database {
		case "create":
			database = true
		case "none":
		default:
			return nil, huma.Error422UnprocessableEntity("database must be none or create.")
		}
		out, err := startWebsite(ctx, o, wizard.Input{Kind: wizard.KindPHP, Domain: b.Domain, PHPVersion: b.PHPVersion, Database: database, DBPassword: b.DatabasePassword, QuotaMiB: b.QuotaMiB}, b.Plan, b.Customer)
		b.DatabasePassword = ""
		if err != nil {
			return nil, err
		}
		noteActivityID(ctx, "domain", out.Body.Job.Domain)
		return out, nil
	})
	registerWebsiteApps(a, o, op)
	huma.Register(a, op("get-website-job", http.MethodGet, "/api/v1/websites/jobs/{id}", http.StatusOK), func(ctx context.Context, in *websiteJobInput) (*websiteJobOutput, error) {
		if runner == nil {
			return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
		}
		if !wizard.ValidID(in.ID) {
			return nil, huma.Error404NotFound("That website job was not found. The panel keeps the newest 50 jobs.")
		}
		var job wizard.Job
		var ok bool
		// A reseller reads its own jobs: another's is one that does not exist.
		if p, _ := requestPrincipal(ctx); p.Restricted() {
			job, ok = runner.JobFor(madeFor(p), in.ID)
		} else {
			job, ok = runner.Get(in.ID)
		}
		if !ok {
			return nil, huma.Error404NotFound("That website job was not found. The panel keeps the newest 50 jobs.")
		}
		return &websiteJobOutput{Body: websiteJobBody{Job: job}}, nil
	})
	huma.Register(a, op("list-website-jobs", http.MethodGet, "/api/v1/websites/jobs", http.StatusOK), func(ctx context.Context, _ *struct{}) (*websiteJobListOutput, error) {
		if runner == nil {
			return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
		}
		if p, _ := requestPrincipal(ctx); p.Restricted() {
			return &websiteJobListOutput{Body: websiteJobListBody{Jobs: runner.JobsFor(madeFor(p))}}, nil
		}
		return &websiteJobListOutput{Body: websiteJobListBody{Jobs: runner.List()}}, nil
	})
}

func isWizardPath(p string) bool {
	return p == "/api/v1/websites" || strings.HasPrefix(p, "/api/v1/websites/")
}

func allowedWizardMutation(r *http.Request) bool { return wizardRoute(r) != "" }

// prepareWizardJSON checks a body under /api/v1/websites (the wizard's
// request, or one of the site page's changes) before Huma decodes it.
func prepareWizardJSON(w http.ResponseWriter, r *http.Request) bool {
	route := wizardRoute(r)
	if route == "migration-install-key" {
		// A private key in PEM form is larger than the other bodies.
		return prepareStrictJSONWithin(w, r, wizardFields[route], maxInstallKeyBody)
	}
	if route == "note" {
		return prepareStrictJSONWithin(w, r, wizardFields[route], maxNoteBody)
	}
	if route == "request-send" {
		return prepareStrictJSONWithin(w, r, wizardFields[route], maxRequestBody)
	}
	if route == ownCertificateAction {
		// A certificate chain and its key are larger than the other bodies.
		return prepareStrictJSONWithin(w, r, wizardFields[route], maxOwnCertificateBody)
	}
	return prepareStrictJSON(w, r, wizardFields[route])
}

// prepareStrictJSON bounds and checks a POST body before Huma decodes it:
// JSON content type, at most 4 KiB, one object holding only the request's
// own fields, each once, each a string, a whole number or a boolean as declared.
// Go's decoder would accept a key in another case, so keys are compared
// exactly. Nothing from the body is echoed back.
func prepareStrictJSON(w http.ResponseWriter, r *http.Request, fields []wizardField) bool {
	return prepareStrictJSONWithin(w, r, fields, 4096)
}

// prepareStrictJSONWithin is prepareStrictJSON with its own size bound,
// for a body that carries a file's text.
func prepareStrictJSONWithin(w http.ResponseWriter, r *http.Request, fields []wizardField, limit int64) bool {
	allowed := make(map[string]wizardField, len(fields))
	for _, field := range fields {
		allowed[field.name] = field
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		operator.WriteError(w, 415, "invalid_request", "Send the request as JSON.")
		return false
	}
	// A file's text takes longer to arrive than a form's few fields.
	wait, size := 5*time.Second, strconv.FormatInt(limit>>10, 10)+" KB"
	if limit > 64<<10 {
		wait = 30 * time.Second
	}
	if limit >= 1<<20 {
		size = strconv.FormatInt(limit>>20, 10) + " MB"
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(wait))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		operator.WriteError(w, 400, "invalid_request", "The request could not be read.")
		return false
	}
	if int64(len(raw)) > limit {
		operator.WriteError(w, 413, "invalid_request", "The request is larger than "+size+".")
		return false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' || !utf8.Valid(raw) || !json.Valid(raw) {
		operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err = d.Token(); err != nil {
		operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
			return false
		}
		field, ok := allowed[key]
		if !ok {
			operator.WriteError(w, 422, "invalid_request", "The request has a field this form does not use. Send only "+wizardFieldNames(fields)+".")
			return false
		}
		if seen[key] {
			operator.WriteError(w, 422, "invalid_request", "The request has the field "+key+" more than once.")
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			operator.WriteError(w, 400, "invalid_request", "The request must be one JSON object.")
			return false
		}
		v := bytes.TrimSpace(value)
		if field.flag {
			if string(v) != "true" && string(v) != "false" {
				operator.WriteError(w, 422, "invalid_request", key+" must be true or false.")
				return false
			}
			continue
		}
		if field.rows {
			var rows []map[string]string
			if v[0] != '[' || json.Unmarshal(v, &rows) != nil {
				operator.WriteError(w, 422, "invalid_request", key+" must be a list of objects that hold text.")
				return false
			}
			continue
		}
		if field.whole {
			// Also one too large for the field it goes to, signed or not:
			// Huma's answer to it would not name the field.
			if _, err := strconv.ParseInt(string(v), 10, 64); err != nil || !wholeNumber.Match(v) {
				operator.WriteError(w, 422, "invalid_request", key+" must be a whole number.")
				return false
			}
		}
		if field.optionalLimit {
			// Huma fills in a default for zero and can echo the request on
			// integer overflow. Refuse both before it decodes the body.
			if limit, err := strconv.Atoi(string(v)); err != nil || limit <= 0 {
				operator.WriteError(w, 422, "invalid_request", key+" must be a positive whole number.")
				return false
			}
		}
		if field.objects {
			if v[0] != '[' {
				operator.WriteError(w, 422, "invalid_request", key+" must be a list.")
				return false
			}
			continue
		}
		if field.texts {
			var list []json.RawMessage
			if v[0] != '[' || json.Unmarshal(v, &list) != nil || slices.ContainsFunc(list, func(e json.RawMessage) bool { return e[0] != '"' }) {
				operator.WriteError(w, 422, "invalid_request", key+" must be a list of texts.")
				return false
			}
			continue
		}
		if !field.whole && (len(v) == 0 || v[0] != '"') {
			operator.WriteError(w, 422, "invalid_request", key+" must be text.")
			return false
		}
	}
	if seen["plan"] && seen["quota_mib"] {
		operator.WriteError(w, 422, "invalid_request", "Give a plan or a disk limit, not both: the plan has its own disk limit. Nothing was started.")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

func wizardFieldNames(fields []wizardField) string {
	var names, optional []string
	for _, field := range fields {
		if field.optionalLimit || field.optional {
			optional = append(optional, field.name)
		} else {
			names = append(names, field.name)
		}
	}
	only := strings.Join(names, "")
	if n := len(names); n > 1 {
		only = strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	}
	if len(optional) > 0 {
		only += ", optionally with " + strings.Join(optional, ", ")
	}
	return only
}
