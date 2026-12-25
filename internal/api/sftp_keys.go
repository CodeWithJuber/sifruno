package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// A website's SFTP access, on its Files tab: where to connect, and the
// public keys that open it. The hosting account service (the root broker)
// writes the key file, behind its own SFTP-only options; the panel checks
// each key with the broker's own rules first, so a refusal names the key
// and what is wrong with it. The set is replaced whole at the revision the
// page read, as the cron jobs are, so a change made meanwhile is refused
// instead of lost. The routes sit under /api/v1/websites/, so the wizard's
// admission applies, with the PUT's body checked by prepareSFTPKeysJSON.

// WebsiteSFTP is a website's SFTP access.
type WebsiteSFTP struct {
	Host     string           `json:"host" doc:"The host name to connect to: the one the panel was reached at, or its first panel host name, which point at this server; the website's domain when the panel has none."`
	Port     int              `json:"port" doc:"SSH's standard port. The installer leaves sshd's port as it is, so a server whose SSH was moved listens elsewhere."`
	Username string           `json:"username" doc:"The hosting account's user, which SFTP signs in as."`
	Folder   string           `json:"folder" doc:"The website's own folder in that user's home."`
	Keys     []WebsiteSFTPKey `json:"keys"`
	MaxKeys  int              `json:"max_keys" doc:"How many keys a website may have."`
	Revision uint64           `json:"revision" doc:"The hosting account's revision. A change sends it back as expected_revision."`
	State    string           `json:"state" doc:"The hosting account's state. A suspended account cannot sign in."`
}

// WebsiteSFTPKey is one key that opens SFTP.
type WebsiteSFTPKey struct {
	Type        string `json:"type" doc:"ssh-ed25519, ecdsa-sha2-nistp256, -nistp384, -nistp521 or ssh-rsa."`
	Fingerprint string `json:"fingerprint" doc:"SHA256: and the key's hash, as ssh-keygen -l prints it."`
	Comment     string `json:"comment" doc:"The text after the key, often who it belongs to; may be empty."`
	Line        string `json:"line" doc:"The public key line. A change sends the lines of the keys to keep."`
}

// WebsiteSFTPBody replaces the website's whole key set. The middleware has
// already checked its shape.
type WebsiteSFTPBody struct {
	Keys             []string `json:"keys" maxItems:"10" doc:"The whole set, one public key line each, as in a .pub file: type, key and an optional comment. No options in front. An empty list ends SFTP access."`
	ExpectedRevision uint64   `json:"expected_revision" minimum:"1" doc:"The revision the website's entry had."`
}

type websiteSFTPOutput struct{ Body WebsiteSFTP }
type websiteSFTPInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteSFTPBody
}

const (
	sftpKeysMissing = "This server does not offer SSH keys for SFTP access, so they cannot be shown or changed."
	sftpKeysDamaged = "This website's saved SSH keys do not check out, so none are shown. Ask whoever runs this server to check the hosting account."
	// The same for an admin, who is the one to check it.
	sftpKeysDamagedAdmin = "This website's saved SSH keys do not check out, so none are shown. Check the hosting account under Hosting accounts; the service log says what is wrong (journalctl -u sifruno-broker)."
	sftpKeysNotWritten   = "The SSH keys could not be saved, or the server did not answer, so the panel cannot tell whether they changed. Reload the page to see the keys as they are now."
	sftpKeysChanged      = "SFTP keys changed on the website's Files page"
	sftpKeysBodyLimit    = 32 << 10
	sftpPort             = 22
	sftpFolder           = "public_html"
)

var sftpKeysPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/sftp-keys$`)

// allowedSFTPKeysMutation is the keys' PUT.
func allowedSFTPKeysMutation(r *http.Request) bool {
	return r.Method == http.MethodPut && sftpKeysPath.MatchString(r.URL.Path)
}

// tokenRefusedSFTPKeys is true on the keys routes, which an API token may
// neither read nor change. A key is a way to sign in to the website's files,
// which a billing system never needs.
func tokenRefusedSFTPKeys(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 2 && parts[1] == "sftp-keys"
}

// prepareSFTPKeysJSON bounds and checks the keys' body before Huma decodes
// it: JSON, at most 32 KiB, one object with exactly keys and
// expected_revision, the revision a whole number, and keys an array of at
// most MaxSSHKeys strings. Keys are compared exactly, since Go's decoder
// would take another case. Nothing from the body is echoed: a private key
// pasted by mistake must not come back.
func prepareSFTPKeysJSON(w http.ResponseWriter, r *http.Request) bool {
	fail := func(status int, message string) bool {
		operator.WriteError(w, status, "invalid_request", message)
		return false
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "application/json" || (params["charset"] != "" && !strings.EqualFold(params["charset"], "utf-8")) {
		return fail(415, "Send the request as JSON.")
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(io.LimitReader(r.Body, sftpKeysBodyLimit+1))
	if err != nil {
		return fail(400, "The request could not be read.")
	}
	if len(raw) > sftpKeysBodyLimit {
		return fail(413, "The request is larger than 32 KiB.")
	}
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return fail(400, "The request must be one JSON object.")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return fail(400, "The request must be one JSON object.")
	}
	seen := map[string]bool{}
	for d.More() {
		t, _ := d.Token()
		key, _ := t.(string)
		if key != "keys" && key != "expected_revision" {
			return fail(422, "The request has a field this form does not use. Send only keys and expected_revision.")
		}
		if seen[key] {
			return fail(422, "The request has the field "+key+" more than once.")
		}
		seen[key] = true
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return fail(400, "The request must be one JSON object.")
		}
		if key == "expected_revision" {
			if !wholeNumber.Match(bytes.TrimSpace(value)) {
				return fail(422, "expected_revision must be a whole number.")
			}
			continue
		}
		if message := sftpKeysShape(value); message != "" {
			return fail(422, message)
		}
	}
	if len(seen) != 2 {
		return fail(422, "The request needs keys and expected_revision.")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	r.ContentLength = int64(len(raw))
	return true
}

// sftpKeysShape checks the keys array's shape; "" when it is right.
func sftpKeysShape(raw json.RawMessage) string {
	const shape = "keys must be a list of at most 10 public key lines, each text."
	var items []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &items) != nil {
		return shape
	}
	for _, item := range items {
		var line string
		if json.Unmarshal(item, &line) != nil {
			return shape
		}
	}
	if len(items) > hostaccounts.MaxSSHKeys {
		return sftpKeysLimit
	}
	return ""
}

var sftpKeysLimit = fmt.Sprintf("A website can have at most %d SSH keys. Remove one before you add another.", hostaccounts.MaxSSHKeys)

// sftpKeysProblem checks a whole set with the broker's own rules and says
// which key is wrong and why; "" when the broker will admit it.
func sftpKeysProblem(lines []string) string {
	if len(lines) > hostaccounts.MaxSSHKeys {
		return sftpKeysLimit
	}
	first := map[string]int{}
	for i, line := range lines {
		key, problem := hostaccounts.SSHKeyProblem(line)
		if problem != "" {
			return fmt.Sprintf("Key %d: %s", i+1, problem)
		}
		// The same key under another comment is still the same key.
		if j, ok := first[key.Fingerprint]; ok {
			return fmt.Sprintf("Key %d is the same key as key %d. A key opens SFTP once; remove the copy.", i+1, j+1)
		}
		first[key.Fingerprint] = i
	}
	return ""
}

func registerSFTPKeys(a huma.API, o Options) {
	path := "/api/v1/websites/sites/{account_id}/sftp-keys"
	keys := func(ctx context.Context, id string) (hostaccounts.SSHKeyService, Website, hostaccounts.Account, error) {
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, Website{}, hostaccounts.Account{}, err
		}
		if site.State == partlyDeleted {
			return nil, Website{}, hostaccounts.Account{}, huma.Error409Conflict(websitePartly)
		}
		s, ok := o.Accounts.(hostaccounts.SSHKeyService)
		if !ok {
			return nil, Website{}, hostaccounts.Account{}, huma.Error503ServiceUnavailable(sftpKeysMissing, errors.New("account service: no SSH key operations; update Sifruno, then restart the account service (sifruno-broker)"))
		}
		return s, site, account, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-sftp-keys", Method: http.MethodGet, Path: path, SkipValidateParams: true}, func(ctx context.Context, in *websiteInput) (*websiteSFTPOutput, error) {
		s, site, account, err := keys(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		res, err := s.SSHKeys(ctx, account.ID)
		if err != nil {
			damaged := sftpKeysDamaged
			if mayNameOthers(ctx) {
				damaged = sftpKeysDamagedAdmin
			}
			return nil, siteToolsReadError(err, damaged)
		}
		return &websiteSFTPOutput{Body: websiteSFTP(ctx, o, site, res)}, nil
	})
	huma.Register(a, huma.Operation{OperationID: "set-website-sftp-keys", Method: http.MethodPut, Path: path, MaxBodyBytes: sftpKeysBodyLimit, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true}, func(ctx context.Context, in *websiteSFTPInput) (*websiteSFTPOutput, error) {
		s, site, account, err := keys(ctx, in.AccountID)
		if err != nil {
			return nil, err
		}
		switch {
		case in.Body.ExpectedRevision == 0:
			return nil, huma.Error422UnprocessableEntity(websiteNoRevision)
		case in.Body.ExpectedRevision != account.Revision:
			return nil, huma.Error409Conflict(websiteStale)
		case account.State == "recovery_required":
			return nil, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		}
		if problem := sftpKeysProblem(in.Body.Keys); problem != "" {
			return nil, huma.Error422UnprocessableEntity(problem)
		}
		lines := in.Body.Keys
		if lines == nil {
			lines = []string{}
		}
		res, err := s.SetSSHKeys(ctx, account.ID, hostaccounts.SSHKeysInput{Keys: lines, ExpectedRevision: in.Body.ExpectedRevision, Reason: sftpKeysChanged}, siteActor(ctx))
		if err != nil {
			if errors.Is(err, hostaccounts.ErrUnavailable) {
				return nil, huma.Error503ServiceUnavailable(sftpKeysNotWritten, errors.New("account service: "+err.Error()))
			}
			return nil, websiteChangeError(err, "")
		}
		return &websiteSFTPOutput{Body: websiteSFTP(ctx, o, site, res)}, nil
	})
}

// websiteSFTP joins the broker's answer with where to connect. The host is
// the panel's own name, which points at this server; without one, the
// website's domain, which does once its DNS does.
func websiteSFTP(ctx context.Context, o Options, site Website, res hostaccounts.SSHKeysResult) WebsiteSFTP {
	host := phpMyAdminHost(ctx, o)
	if host == "" {
		host = site.Domain
	}
	out := WebsiteSFTP{Host: host, Port: sftpPort, Username: res.Account.Username, Folder: sftpFolder, Keys: make([]WebsiteSFTPKey, 0, len(res.Keys)), MaxKeys: hostaccounts.MaxSSHKeys, Revision: res.Account.Revision, State: res.Account.State}
	for _, k := range res.Keys {
		out.Keys = append(out.Keys, WebsiteSFTPKey{Type: k.Type, Fingerprint: k.Fingerprint, Comment: k.Comment, Line: k.Line})
	}
	return out
}
