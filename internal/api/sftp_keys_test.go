package api

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// keysBroker adds the SFTP key operations to the sites fake. It keeps each
// account's lines and admits a set as the broker does: every line through
// hostaccounts.SSHKeyProblem, no key twice, at most MaxSSHKeys, at the
// account's revision.
type keysBroker struct {
	*sitesBroker
	mu     sync.Mutex
	lines  map[string][]string
	sets   []hostaccounts.SSHKeysInput
	actors []string
	setErr error
	getErr error // what a read of the keys answers instead
}

func (b *keysBroker) answer(a hostaccounts.Account, lines []string) hostaccounts.SSHKeysResult {
	res := hostaccounts.SSHKeysResult{Account: a, Keys: []hostaccounts.SSHKey{}}
	for _, line := range lines {
		key, _ := hostaccounts.SSHKeyProblem(line)
		res.Keys = append(res.Keys, key)
	}
	return res
}

func (b *keysBroker) SSHKeys(ctx context.Context, id string) (hostaccounts.SSHKeysResult, error) {
	if b.getErr != nil {
		return hostaccounts.SSHKeysResult{}, b.getErr
	}
	accounts, _ := b.List(ctx)
	for _, a := range accounts {
		if a.ID == id {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.answer(a, b.lines[id]), nil
		}
	}
	return hostaccounts.SSHKeysResult{}, hostaccounts.ErrNotFound
}

func (b *keysBroker) SetSSHKeys(_ context.Context, id string, in hostaccounts.SSHKeysInput, actor string) (hostaccounts.SSHKeysResult, error) {
	b.mu.Lock()
	b.sets = append(b.sets, in)
	b.actors = append(b.actors, actor)
	err := b.setErr
	b.mu.Unlock()
	if err != nil {
		return hostaccounts.SSHKeysResult{}, err
	}
	seen := map[string]bool{}
	canonical := []string{}
	for _, line := range in.Keys {
		key, problem := hostaccounts.SSHKeyProblem(line)
		if problem != "" || seen[key.Fingerprint] || len(in.Keys) > hostaccounts.MaxSSHKeys {
			return hostaccounts.SSHKeysResult{}, hostaccounts.ErrInvalid
		}
		seen[key.Fingerprint] = true
		canonical = append(canonical, key.Line)
	}
	a, err := b.changed("ssh-keys "+id, id, in.ExpectedRevision, func(*hostaccounts.Account) {})
	if err != nil {
		return hostaccounts.SSHKeysResult{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines[id] = canonical
	return b.answer(a, canonical), nil
}

func (b *keysBroker) setCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.sets)
}

// sftpFixture is a server with two websites, the panel at the name
// panel.example.org, and the key operations.
func sftpFixture(t *testing.T) (siteFixture, *keysBroker, Website, Website) {
	t.Helper()
	f, runner, broker, _, site := actionsFixture(t)
	other := makeSite(t, runner, "other.example", "8.3")
	keys := &keysBroker{sitesBroker: broker, lines: map[string][]string{}}
	f.handler = New(Options{Operator: f.manager, Accounts: keys, Wizard: runner, PanelHosts: []string{"panel.example.org"}, AllowedOrigins: []string{"http://127.0.0.1:8080"}})
	broker.mu.Lock()
	broker.changes = nil
	otherAccount := broker.accounts[1]
	broker.mu.Unlock()
	return f, keys, site, website(otherAccount, other, nil)
}

func ed25519PublicLine(t *testing.T, comment string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return authorizedLine(t, pub, comment)
}

func rsaPublicLine(t *testing.T, bits int) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return authorizedLine(t, &key.PublicKey, "")
}

func authorizedLine(t *testing.T, pub any, comment string) string {
	t.Helper()
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if comment != "" {
		line += " " + comment
	}
	return line
}

func decodeSFTP(t *testing.T, w *httptest.ResponseRecorder) WebsiteSFTP {
	t.Helper()
	var got WebsiteSFTP
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("SFTP answer %d: %s", w.Code, w.Body.String())
	}
	return got
}

func putKeys(lines []string, revision uint64) map[string]any {
	return map[string]any{"keys": lines, "expected_revision": revision}
}

// An admin reads the way in and the keys, adds one, adds a second that
// keeps the first, removes one of two, and puts it back: each change sends
// the whole set at the revision the page read.
func TestWebsiteSFTPKeysThroughTheHandler(t *testing.T) {
	f, broker, site, _ := sftpFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "sftp-keys")

	got := decodeSFTP(t, websiteRequest(f.handler, "GET", path, nil, cookie, ""))
	if got.Host != "panel.example.org" || got.Port != 22 || got.Username != site.Username || got.Folder != "public_html" || len(got.Keys) != 0 || got.MaxKeys != 10 || got.Revision != site.Revision || got.State != "active" {
		t.Fatalf("empty SFTP access %+v", got)
	}
	if w := websiteRequest(f.handler, "GET", path, nil, cookie, ""); !strings.Contains(w.Body.String(), `"keys":[]`) {
		t.Fatalf("no keys must be an empty list: %s", w.Body.String())
	}

	laptop, ci := ed25519PublicLine(t, "dev@laptop"), rsaPublicLine(t, 2048)
	got = decodeSFTP(t, websiteRequest(f.handler, "PUT", path, putKeys([]string{laptop}, got.Revision), cookie, csrf))
	if len(got.Keys) != 1 || got.Keys[0].Line != laptop || got.Keys[0].Type != "ssh-ed25519" || got.Keys[0].Comment != "dev@laptop" || !strings.HasPrefix(got.Keys[0].Fingerprint, "SHA256:") || got.Revision != site.Revision+1 {
		t.Fatalf("one key %+v", got)
	}
	if in := broker.sets[0]; in.Reason != sftpKeysChanged || in.ExpectedRevision != site.Revision || broker.actors[0] == "" {
		t.Fatalf("broker call %+v %q", in, broker.actors[0])
	}
	got = decodeSFTP(t, websiteRequest(f.handler, "PUT", path, putKeys([]string{got.Keys[0].Line, ci}, got.Revision), cookie, csrf))
	if len(got.Keys) != 2 || got.Keys[0].Line != laptop || got.Keys[1].Line != ci || got.Keys[1].Type != "ssh-rsa" {
		t.Fatalf("a second key must keep the first: %+v", got)
	}
	before := got.Keys
	got = decodeSFTP(t, websiteRequest(f.handler, "PUT", path, putKeys([]string{ci}, got.Revision), cookie, csrf))
	if len(got.Keys) != 1 || got.Keys[0].Line != ci {
		t.Fatalf("removing one of two %+v", got)
	}
	got = decodeSFTP(t, websiteRequest(f.handler, "PUT", path, putKeys([]string{before[0].Line, before[1].Line}, got.Revision), cookie, csrf))
	if len(got.Keys) != 2 || got.Keys[0].Fingerprint != before[0].Fingerprint {
		t.Fatalf("undo puts the key back: %+v", got)
	}
	// Removing every key ends SFTP access.
	got = decodeSFTP(t, websiteRequest(f.handler, "PUT", path, putKeys([]string{}, got.Revision), cookie, csrf))
	if len(got.Keys) != 0 || len(broker.lines[site.AccountID]) != 0 {
		t.Fatalf("remove all %+v", got)
	}
}

// Refused before the broker: each answer says what is wrong with which key
// and never quotes it. A stale revision is a conflict, not a lost change.
func TestWebsiteSFTPKeysRefusals(t *testing.T) {
	f, broker, site, _ := sftpFixture(t)
	cookie, csrf := websiteSignIn(t, f)
	path := sitePath(site, "sftp-keys")
	rev := site.Revision
	good := ed25519PublicLine(t, "")
	_, private, _ := ed25519.GenerateKey(rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(private)
	privatePEM := string(pem.EncodeToMemory(&pem.Block{Type: "OPENSSH PRIVATE KEY", Bytes: der}))
	privateBody := strings.Split(privatePEM, "\n")[1]
	fields := strings.Fields(good)
	eleven := []string{}
	for range 11 {
		eleven = append(eleven, ed25519PublicLine(t, ""))
	}
	for name, c := range map[string]struct {
		body   any
		status int
		detail string
	}{
		"private key":    {putKeys([]string{good, privatePEM}, rev), 422, "Key 2: This is a private key, so it was not saved."},
		"options prefix": {putKeys([]string{`restrict,command="id" ` + good}, rev), 422, "Key 1: Remove what comes before the key type"},
		"rsa 1024":       {putKeys([]string{rsaPublicLine(t, 1024)}, rev), 422, "Key 1: This RSA key has 1024 bits. The server accepts RSA keys of 2048 to 4096 bits"},
		"duplicate":      {putKeys([]string{good, fields[0] + " " + fields[1] + " other-comment"}, rev), 422, "Key 2 is the same key as key 1."},
		"too many":       {putKeys(eleven, rev), 422, "A website can have at most 10 SSH keys."},
		"empty line":     {putKeys([]string{""}, rev), 422, "Key 1: Paste a public key"},
		"stale":          {putKeys([]string{good}, 1), 409, websiteStale},
		"no revision":    {putKeys([]string{good}, 0), 422, websiteNoRevision},
		"extra field":    {`{"keys":[],"expected_revision":1,"user":"root"}`, 422, "The request has a field this form does not use."},
		"case alias":     {`{"Keys":[],"expected_revision":1}`, 422, "The request has a field this form does not use."},
		"twice":          {`{"keys":[],"keys":[],"expected_revision":1}`, 422, "The request has the field keys more than once."},
		"not text":       {`{"keys":[7],"expected_revision":1}`, 422, "keys must be a list of at most 10 public key lines, each text."},
		"null keys":      {`{"keys":null,"expected_revision":1}`, 422, "keys must be a list"},
		"too many items": {`{"keys":[` + strings.TrimSuffix(strings.Repeat(`"x",`, 11), ",") + `],"expected_revision":1}`, 422, "A website can have at most 10 SSH keys."},
		"revision text":  {`{"keys":[],"expected_revision":"2"}`, 422, "expected_revision must be a whole number."},
		"missing":        {`{"keys":[]}`, 422, "The request needs keys and expected_revision."},
		"not an object":  {`[]`, 400, "The request must be one JSON object."},
	} {
		w := websiteRequest(f.handler, "PUT", path, c.body, cookie, csrf)
		if w.Code != c.status || !strings.HasPrefix(problemDetail(t, w), c.detail) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), privateBody[:16]) || strings.Contains(w.Body.String(), fields[1][:16]) {
			t.Errorf("%s: the answer quotes a key: %s", name, w.Body.String())
		}
	}
	if n := broker.setCount(); n != 0 {
		t.Fatalf("a refused request reached the account service %d times", n)
	}
	// The broker's own refusals and silences, explained.
	for name, c := range map[string]struct {
		err    error
		status int
		detail string
	}{
		"busy":        {hostaccounts.ErrConflict, 409, websiteBusy},
		"recovery":    {hostaccounts.ErrRecovery, 503, websiteRecovery},
		"unavailable": {hostaccounts.ErrUnavailable, 503, sftpKeysNotWritten},
	} {
		broker.setErr = c.err
		w := websiteRequest(f.handler, "PUT", path, putKeys([]string{good}, rev), cookie, csrf)
		if w.Code != c.status || problemDetail(t, w) != c.detail {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
	broker.setErr = nil
	// Admission: a change needs the CSRF token; a read needs a session.
	if w := websiteRequest(f.handler, "PUT", path, putKeys([]string{good}, rev), cookie, ""); w.Code != 403 {
		t.Fatalf("without CSRF %d", w.Code)
	}
	if w := websiteRequest(f.handler, "GET", path, nil, nil, ""); w.Code != 401 {
		t.Fatalf("without a session %d", w.Code)
	}
	// Only PUT changes the set.
	if w := websiteRequest(f.handler, "POST", path, putKeys([]string{good}, rev), cookie, csrf); w.Code != 405 {
		t.Fatalf("POST %d", w.Code)
	}
	if w := websiteRequest(f.handler, "GET", "/api/v1/websites/sites/"+strings.Repeat("0", 32)+"/sftp-keys", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("unknown site %d", w.Code)
	}
}

// A customer, over the HTTPS listener as from its own computer, manages its
// own website's keys and gets the same answer for another customer's
// website as for one that does not exist. An API token may neither read nor
// change keys: a key is a way to sign in.
func TestWebsiteSFTPKeysAdmission(t *testing.T) {
	f, broker, site, other := sftpFixture(t)
	remote := operator.Remote(f.handler, []string{"panel.example.test"})
	request := func(method, path string, body any, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		return remoteRequest(remote, method, path, body, cookie, csrf)
	}
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, csrf := customerSession(t, f, adminCookie, adminCSRF, "alice", request, site.AccountID)
	own, theirs := sitePath(site, "sftp-keys"), sitePath(other, "sftp-keys")
	line := ed25519PublicLine(t, "alice")

	// The host is the name the panel was reached at.
	got := decodeSFTP(t, request("GET", own, nil, cookie, ""))
	if got.Host != "panel.example.test" || got.Username != site.Username {
		t.Fatalf("customer's way in %+v", got)
	}
	got = decodeSFTP(t, request("PUT", own, putKeys([]string{line}, got.Revision), cookie, csrf))
	if len(got.Keys) != 1 || got.Keys[0].Line != line || !slices.Equal(broker.lines[site.AccountID], []string{line}) {
		t.Fatalf("customer's own key %+v", got)
	}
	missing := sitePath(Website{AccountID: strings.Repeat("d", 32)}, "sftp-keys")
	for _, method := range []string{"GET", "PUT"} {
		body := any(nil)
		if method == "PUT" {
			body = putKeys([]string{line}, other.Revision)
		}
		a, b := request(method, theirs, body, cookie, csrf), request(method, missing, body, cookie, csrf)
		if a.Code != 404 || problem(a) != "website_not_found" || a.Body.String() != b.Body.String() {
			t.Fatalf("%s another customer's website: %d %s / %s", method, a.Code, a.Body.String(), b.Body.String())
		}
	}
	if len(broker.lines[other.AccountID]) != 0 || broker.setCount() != 1 {
		t.Fatal("another customer's website changed")
	}
	// The admin reaches both websites.
	if w := websiteRequest(f.handler, "GET", theirs, nil, adminCookie, ""); w.Code != 200 {
		t.Fatalf("admin on the other website %d", w.Code)
	}
	// An API token is refused before anything is read.
	w := websiteRequest(f.handler, "POST", "/api/v1/session/tokens", map[string]any{"name": "WHMCS", "expires_in_days": 30}, adminCookie, adminCSRF)
	var created operator.CreatedToken
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("token %d %s", w.Code, w.Body.String())
	}
	for _, method := range []string{"GET", "PUT"} {
		if w := clientRequest(f.handler, false, method, own, created.Token, putKeys([]string{}, got.Revision)); w.Code != 403 || problemError(t, w) != "token_not_allowed" {
			t.Fatalf("%s by an API token, status %d %s", method, w.Code, w.Body.String())
		}
	}
	if broker.setCount() != 1 {
		t.Fatal("a token's request reached the account service")
	}
}

// Without the key operations (an older account service) the routes say so.
func TestWebsiteSFTPKeysNeedTheAccountService(t *testing.T) {
	f, runner, _ := sitesFixture(t)
	site := makeSite(t, runner, "example.com", "8.3")
	cookie, csrf := websiteSignIn(t, f)
	path := "/api/v1/websites/sites/" + site.Result.AccountID + "/sftp-keys"
	for _, method := range []string{"GET", "PUT"} {
		w := websiteRequest(f.handler, method, path, fmt.Sprintf(`{"keys":[],"expected_revision":%d}`, 1), cookie, csrf)
		// The reason in plain words for both readers; the admin's step, to
		// update and restart the account service, under Technical details.
		if w.Code != 503 || problemDetail(t, w) != sftpKeysMissing || !strings.Contains(problemTechnical(t, w), "restart the account service") {
			t.Errorf("%s: %d %s", method, w.Code, w.Body.String())
		}
	}
}

// Saved keys that do not check out: an admin reads the step, a customer
// reads who to ask.
func TestWebsiteSFTPKeysDamagedFitsTheReader(t *testing.T) {
	f, broker, site, _ := sftpFixture(t)
	adminCookie, adminCSRF := websiteSignIn(t, f)
	cookie, _ := customerSession(t, f, adminCookie, adminCSRF, "alice", loopback(f), site.AccountID)
	broker.getErr = hostaccounts.ErrRecovery
	for who, c := range map[string]struct {
		cookie *http.Cookie
		want   string
	}{"admin": {adminCookie, sftpKeysDamagedAdmin}, "customer": {cookie, sftpKeysDamaged}} {
		if w := websiteRequest(f.handler, "GET", sitePath(site, "sftp-keys"), nil, c.cookie, ""); w.Code != 503 || problemDetail(t, w) != c.want {
			t.Errorf("%s: %d %s", who, w.Code, w.Body.String())
		}
	}
}
