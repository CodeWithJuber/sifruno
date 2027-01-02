package hostaccounts

import (
	"bytes"
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testStalwartKey = "API_TestKeyOnlyForTheseTests0123456789_-"

// testCA issues certificates for one test.
type testCA struct {
	cert *x509.Certificate
	key  crypto.Signer
	pem  []byte
}

func newTestCA(t *testing.T) testCA {
	t.Helper()
	ca := testCA{}
	ca.cert, ca.pem, ca.key = issue(t, nil, &x509.Certificate{Subject: pkix.Name{CommonName: "test mail CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign})
	return ca
}

func issue(t *testing.T, ca *testCA, template *x509.Certificate) (*x509.Certificate, []byte, crypto.Signer) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template.SerialNumber = big.NewInt(time.Now().UnixNano())
	template.NotBefore, template.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	parent, signer := template, crypto.Signer(key)
	if ca != nil {
		parent, signer = ca.cert, ca.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key
}

type fakeMailObject struct {
	id, name, kind, domain string
	quota, used            uint64
	password               string
	suspended              bool
	to                     []string // a mailing list's
	appPasswords           []fakeAppPassword
	samples                []string // what the spam filter learned from
}

type fakeAppPassword struct {
	id, secret string
	made       map[string]any
}

// fakeStalwart answers the JMAP calls the client makes, over TLS that
// requires the client certificate.
type fakeStalwart struct {
	mu       sync.Mutex
	next     int
	domains  map[string]string // id -> name
	accounts []*fakeMailObject
	keys     []*fakeMailObject
	lists    []*fakeMailObject
	catchAll map[string]string // domain id -> address
	newKeys  int
	// oldRole is a server whose setup had no forwarders.
	oldRole bool
	// calls are the methods received, in order.
	calls []string
	// hook answers one method instead, when it says so.
	hook func(method string, args map[string]any) (name string, result any, handled bool)
	// down makes every request fail; redirect answers each with one.
	down     bool
	redirect string
	// hashes are the password hashes it knows as such, with the password of
	// each. Any other text is itself the password, as in Stalwart.
	hashes map[string]string
	// signIn answers a mailbox's own request with this status, unless 0.
	signIn func(address, password string) int
	// What mailboxes do by themselves (mailsettings_test.go).
	fakeMailSettings
}

// opens is whether password opens the mailbox.
func (f *fakeStalwart) opens(a *fakeMailObject, password string) bool {
	if slices.ContainsFunc(a.appPasswords, func(k fakeAppPassword) bool { return k.secret == password }) {
		return true
	}
	if clear, hashed := f.hashes[a.password]; hashed {
		return password == clear
	}
	return a.password == password
}

// asMailbox answers a request signed in as a mailbox: it may call nothing
// but Core/echo and its own app passwords.
func (f *fakeStalwart) asMailbox(w http.ResponseWriter, r *http.Request, address, password string) {
	i := slices.IndexFunc(f.accounts, func(a *fakeMailObject) bool { return a.name+"@"+f.domains[a.domain] == address })
	status := 200
	switch {
	case i < 0 || !f.opens(f.accounts[i], password):
		status = 401
	case f.accounts[i].suspended:
		status = 403
	}
	if f.signIn != nil {
		status = cmp.Or(f.signIn(address, password), status)
	}
	if status != 200 {
		w.WriteHeader(status)
		return
	}
	a := f.accounts[i]
	var in struct {
		MethodCalls [][]any `json:"methodCalls"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.MethodCalls) != 1 {
		w.WriteHeader(400)
		return
	}
	call := in.MethodCalls[0]
	method, args := call[0].(string), call[1].(map[string]any)
	f.calls = append(f.calls, address+" "+method)
	var result any = map[string]any{}
	name, handled := method, false
	if f.hook != nil {
		if n, r, h := f.hook(method, args); h {
			name, result, handled = n, r, true
		}
	}
	create, _ := args["create"].(map[string]any)
	destroy, _ := args["destroy"].([]any)
	switch {
	case handled || method == "Core/echo":
	case method == "x:AppPassword/get" && args["ids"] == nil:
		list := []map[string]any{}
		for _, k := range a.appPasswords {
			list = append(list, map[string]any{"id": k.id, "description": k.made["description"]})
		}
		result = map[string]any{"list": list, "notFound": []string{"a"}}
	case method == "x:AppPassword/set" && create != nil:
		k := fakeAppPassword{id: f.id(), made: create["new"].(map[string]any)}
		k.secret = "app_OnlyForTheseTests0123456789" + k.id
		a.appPasswords = append(a.appPasswords, k)
		result = map[string]any{"created": map[string]any{"new": map[string]any{"id": k.id, "secret": k.secret}}}
	case method == "x:AppPassword/set" && destroy != nil:
		gone, not := []any{}, map[string]any{}
		for _, id := range destroy {
			if i := slices.IndexFunc(a.appPasswords, func(k fakeAppPassword) bool { return k.id == id }); i >= 0 {
				a.appPasswords, gone = slices.Delete(a.appPasswords, i, i+1), append(gone, id)
			} else {
				not[id.(string)] = map[string]any{"type": "notFound"}
			}
		}
		result = map[string]any{"destroyed": gone, "notDestroyed": not}
	case method == "x:SpamTrainingSample/query":
		// Stalwart answers all of them without a limit; pages of three here.
		at, _ := args["position"].(float64)
		page := a.samples[min(int(at), len(a.samples)):]
		result = map[string]any{"ids": page[:min(3, len(page))]}
	case method == "x:SpamTrainingSample/set" && len(destroy) > 500:
		name, result = "error", map[string]any{"type": "requestTooLarge"}
	case method == "x:SpamTrainingSample/set" && destroy != nil:
		gone, not := []any{}, map[string]any{}
		for _, id := range destroy {
			if i := slices.Index(a.samples, id.(string)); i >= 0 {
				a.samples, gone = slices.Delete(a.samples, i, i+1), append(gone, id)
			} else {
				not[id.(string)] = map[string]any{"type": "notFound"}
			}
		}
		result = map[string]any{"destroyed": gone, "notDestroyed": not}
	default:
		name, result = "error", map[string]any{"type": "forbidden"}
	}
	json.NewEncoder(w).Encode(map[string]any{"methodResponses": [][]any{{name, result, call[2]}}, "sessionState": "1"})
}

func (f *fakeStalwart) id() string { f.next++; return "o" + strconv.Itoa(f.next) }

func (f *fakeStalwart) addDomain(name string) string {
	id := f.id()
	f.domains[id] = name
	for n := 0; n < f.newKeys; n++ {
		f.keys = append(f.keys, &fakeMailObject{id: f.id(), domain: id})
	}
	return id
}

func (f *fakeStalwart) add(a fakeMailObject) *fakeMailObject {
	a.id = f.id()
	f.accounts = append(f.accounts, &a)
	return &a
}

func (f *fakeStalwart) addList(domain, name string, to ...string) *fakeMailObject {
	l := &fakeMailObject{id: f.id(), name: name, domain: domain, to: to}
	f.lists = append(f.lists, l)
	return l
}

// forwards is what the lists are, as "name>address,address", sorted.
func (f *fakeStalwart) forwards() string {
	var out []string
	for _, l := range f.lists {
		out = append(out, l.name+">"+strings.Join(slices.Sorted(slices.Values(l.to)), ","))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (f *fakeStalwart) domainID(name string) string {
	for id, n := range f.domains {
		if n == name {
			return id
		}
	}
	return ""
}

func (f *fakeStalwart) named(name string) *fakeMailObject {
	for _, a := range f.accounts {
		if a.name == name {
			return a
		}
	}
	return nil
}

// zoneText is a zone as Stalwart 1.3.2 and 1.4.0 write it, with keys DKIM keys.
func zoneText(domain string, keys int) string {
	zone := ""
	if keys > 0 {
		zone += "v1-ed25519-20261225._domainkey." + domain + ". IN TXT \"v=DKIM1; k=ed25519; h=sha256; p=SVavNP9h+nla+QspGbVPdw2d4mgsukDiLq/HMrDGJjI=\"\n"
	}
	if keys > 1 {
		zone += "v1-rsa-20261225._domainkey." + domain + ". IN TXT (\n    \"v=DKIM1; k=rsa; h=sha256; p=MIIBIjANBgkqhkiG9w0BAQEFAAOC\"\n    \"AQ8AMIIBCgKCAQEA+/w==\"\n)\n"
	}
	return zone + "_25._tcp.mail." + domain + ". IN TLSA 3 1 1 e582886f\nmail." + domain + ". IN TXT \"v=spf1 a -all\"\n" +
		domain + ". IN TXT \"v=spf1 mx -all\"\n" + domain + ". IN MX 10 mail." + domain + ".\n" +
		"_dmarc." + domain + ". IN TXT \"v=DMARC1; p=reject\"\n_imaps._tcp." + domain + ". IN SRV 0 1 993 mail." + domain + ".\n"
}

func (f *fakeStalwart) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The client closes the connection after each request. An answer given
	// before its body is read can then reach it as a broken pipe.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.redirect != "" {
		http.Redirect(w, r, f.redirect, http.StatusTemporaryRedirect)
		return
	}
	if r.URL.Path == exchangePath && !f.down {
		f.exchange(w, r)
		return
	}
	if address, password, ok := r.BasicAuth(); ok && !f.down && r.Method == "POST" && r.URL.Path == "/jmap/" {
		f.asMailbox(w, r, address, password)
		return
	}
	if r.Header.Get("Authorization") == "Bearer "+testSettingsKey && !f.down && r.Method == "POST" && r.URL.Path == "/jmap/" {
		f.withSettingsKey(w, r)
		return
	}
	if f.down || r.Method != "POST" || r.URL.Path != "/jmap/" || r.Header.Get("Authorization") != "Bearer "+testStalwartKey {
		w.WriteHeader(503)
		return
	}
	var in struct {
		MethodCalls [][]any `json:"methodCalls"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		w.WriteHeader(400)
		return
	}
	var out [][]any
	var ids []string
	for _, call := range in.MethodCalls {
		method, args := call[0].(string), call[1].(map[string]any)
		f.calls = append(f.calls, method)
		if f.hook != nil {
			if name, result, handled := f.hook(method, args); handled {
				out = append(out, []any{name, result, call[2]})
				continue
			}
		}
		object, verb, _ := strings.Cut(method, "/")
		if object == "x:MailingList" && f.oldRole || settingsObjects[object] {
			out = append(out, []any{"error", map[string]any{"type": "forbidden", "description": "a text of Stalwart's own"}, call[2]})
			continue
		}
		var result map[string]any
		switch verb {
		case "query":
			ids = f.query(object, args)
			result = map[string]any{"ids": ids}
		case "get":
			if given, ok := args["ids"].([]any); ok {
				ids = nil
				for _, id := range given {
					ids = append(ids, id.(string))
				}
				if len(ids) > stalwartObjects || len(in.MethodCalls) > stalwartCalls {
					out = append(out, []any{"error", map[string]any{"type": "requestTooLarge"}, call[2]})
					continue
				}
			}
			// As Stalwart does: the properties asked for, and the id.
			list := f.get(object, ids)
			asked, _ := args["properties"].([]any)
			for _, item := range list {
				maps.DeleteFunc(item, func(key string, _ any) bool { return key != "id" && !slices.Contains(asked, any(key)) })
			}
			result = map[string]any{"list": list}
		case "set":
			result = f.set(object, args)
		}
		out = append(out, []any{method, result, call[2]})
	}
	json.NewEncoder(w).Encode(map[string]any{"methodResponses": out, "sessionState": "1"})
}

func (f *fakeStalwart) objects(object string) *[]*fakeMailObject {
	switch object {
	case "x:DkimSignature":
		return &f.keys
	case "x:MailingList":
		return &f.lists
	}
	return &f.accounts
}

func (f *fakeStalwart) query(object string, args map[string]any) []string {
	// Stalwart has no domainId filter for mailing lists.
	filter, _ := args["filter"].(map[string]any)
	ids := []string{}
	if object == "x:Domain" {
		if id := f.domainID(filter["name"].(string)); id != "" {
			ids = append(ids, id)
		}
		return ids
	}
	for _, o := range *f.objects(object) {
		if object == "x:MailingList" && filter == nil || o.domain == filter["domainId"] && (filter["name"] == nil || filter["name"] == o.name) {
			ids = append(ids, o.id)
		}
	}
	ids = ids[min(int(args["position"].(float64)), len(ids)):]
	return ids[:min(int(args["limit"].(float64)), len(ids))]
}

func (f *fakeStalwart) get(object string, ids []string) []map[string]any {
	list := []map[string]any{}
	for _, id := range ids {
		if object == "x:Domain" {
			domain := map[string]any{"id": id, "name": f.domains[id], "dnsZoneFile": zoneText(f.domains[id], f.newKeys), "catchAllAddress": nil}
			if address := f.catchAll[id]; address != "" {
				domain["catchAllAddress"] = address
			}
			list = append(list, domain)
			continue
		}
		for _, o := range *f.objects(object) {
			if o.id == id {
				quotas := map[string]any{}
				if o.quota > 0 {
					quotas["maxDiskQuota"] = o.quota
				}
				recipients := map[string]bool{}
				for _, address := range o.to {
					recipients[address] = true
				}
				permissions := map[string]any{"@type": "Inherit"}
				if o.suspended {
					permissions = map[string]any{"@type": "Merge", "enabledPermissions": map[string]any{}, "disabledPermissions": map[string]any{"authenticate": true, "emailSend": true}}
				}
				list = append(list, map[string]any{"id": id, "@type": o.kind, "name": o.name, "domainId": o.domain, "quotas": quotas, "usedDiskQuota": o.used, "createdAt": "2026-12-25T20:00:00Z", "permissions": permissions, "recipients": recipients})
			}
		}
	}
	return list
}

func (f *fakeStalwart) set(object string, args map[string]any) map[string]any {
	refuse := func(list, id, typ, property string) map[string]any {
		why := map[string]any{"type": typ, "description": "a text of Stalwart's own"}
		if property != "" {
			why["properties"] = []string{property}
		}
		return map[string]any{list: map[string]any{id: why}}
	}
	// It knows the endings of domains, and reads a new list's addresses
	// before it looks for its domain.
	unknownEnding := func(recipients any) bool {
		return slices.ContainsFunc(slices.Collect(maps.Keys(recipients.(map[string]any))), func(address string) bool { return strings.HasSuffix(address, ".con") })
	}
	if create, ok := args["create"].(map[string]any); ok && object == "x:MailingList" {
		refused := map[string]any{}
		for key, value := range create {
			switch list := value.(map[string]any); {
			case unknownEnding(list["recipients"]):
				refused[key] = map[string]any{"type": "invalidPatch", "description": "a text of Stalwart's own", "properties": []string{"recipients"}}
			case f.domains[list["domainId"].(string)] == "":
				refused[key] = map[string]any{"type": "invalidForeignKey"}
			}
		}
		if len(refused) > 0 {
			return map[string]any{"notCreated": refused}
		}
	}
	if create, ok := args["create"].(map[string]any); ok {
		value := create["new"].(map[string]any)
		name := value["name"].(string)
		if object == "x:Domain" {
			if f.domainID(name) != "" {
				return refuse("notCreated", "new", "primaryKeyViolation", "name")
			}
			return map[string]any{"created": map[string]any{"new": map[string]any{"id": f.addDomain(name)}}}
		}
		domain := value["domainId"].(string)
		for kind, list := range map[string][]*fakeMailObject{"Account": f.accounts, "MailingList": f.lists} {
			if slices.ContainsFunc(list, func(a *fakeMailObject) bool { return a.name == name && a.domain == domain }) {
				why := refuse("notCreated", "new", "primaryKeyViolation", "email")
				why["notCreated"].(map[string]any)["new"].(map[string]any)["objectId"] = map[string]string{"object": kind, "id": "c"}
				return why
			}
		}
		if object == "x:MailingList" {
			l := f.addList(domain, name, slices.Collect(maps.Keys(value["recipients"].(map[string]any)))...)
			return map[string]any{"created": map[string]any{"new": map[string]any{"id": l.id}}}
		}
		secret := value["credentials"].(map[string]any)["0"].(map[string]any)["secret"].(string)
		if strings.HasPrefix(secret, "password") {
			return refuse("notCreated", "new", "invalidProperties", "secret")
		}
		a := f.add(fakeMailObject{name: name, kind: "User", domain: domain, password: secret, quota: uint64(value["quotas"].(map[string]any)["maxDiskQuota"].(float64))})
		return map[string]any{"created": map[string]any{"new": map[string]any{"id": a.id}}}
	}
	if update, ok := args["update"].(map[string]any); ok {
		updated := map[string]any{}
		for id, patch := range update {
			if object == "x:Domain" {
				address, _ := patch.(map[string]any)["catchAllAddress"].(string)
				f.catchAll[id], updated[id] = address, nil
				continue
			}
			if object == "x:MailingList" {
				l := slices.IndexFunc(f.lists, func(l *fakeMailObject) bool { return l.id == id })
				if l < 0 {
					return refuse("notUpdated", id, "notFound", "")
				}
				if unknownEnding(patch.(map[string]any)["recipients"]) {
					return refuse("notUpdated", id, "invalidPatch", "recipients")
				}
				f.lists[l].to, updated[id] = slices.Collect(maps.Keys(patch.(map[string]any)["recipients"].(map[string]any))), nil
				continue
			}
			i := slices.IndexFunc(f.accounts, func(a *fakeMailObject) bool { return a.id == id })
			if i < 0 {
				return refuse("notUpdated", id, "notFound", "")
			}
			for key, v := range patch.(map[string]any) {
				switch key {
				case "credentials/0/secret":
					if strings.HasPrefix(v.(string), "password") {
						return refuse("notUpdated", id, "invalidProperties", "secret")
					}
					f.accounts[i].password = v.(string)
				case "quotas":
					f.accounts[i].quota = uint64(v.(map[string]any)["maxDiskQuota"].(float64))
				case "permissions":
					f.accounts[i].suspended = v.(map[string]any)["@type"] == "Merge"
				}
			}
			updated[id] = nil
		}
		return map[string]any{"updated": updated}
	}
	destroyed := []string{}
	for _, raw := range args["destroy"].([]any) {
		id := raw.(string)
		if object == "x:Domain" {
			linked := func(o *fakeMailObject) bool { return o.domain == id }
			if slices.ContainsFunc(f.accounts, linked) || slices.ContainsFunc(f.keys, linked) || slices.ContainsFunc(f.lists, linked) {
				return refuse("notDestroyed", id, "objectIsLinked", "")
			}
			delete(f.domains, id)
		} else {
			list := f.objects(object)
			*list = slices.DeleteFunc(*list, func(o *fakeMailObject) bool { return o.id == id })
		}
		destroyed = append(destroyed, id)
	}
	return map[string]any{"destroyed": destroyed}
}

// stalwartFixture is the fake on loopback and a client with its files,
// owned by the test's user.
func stalwartFixture(t *testing.T) (*stalwartJMAP, *fakeStalwart) {
	t.Helper()
	ca := newTestCA(t)
	_, serverPEM, serverKey := issue(t, &ca, &x509.Certificate{DNSNames: []string{stalwartServerName}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	_, clientPEM, clientKey := issue(t, &ca, &x509.Certificate{DNSNames: []string{"broker.sifruno.internal"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	keyPEM := func(key crypto.Signer) []byte {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	pair, err := tls.X509KeyPair(serverPEM, keyPEM(serverKey))
	if err != nil {
		t.Fatal(err)
	}
	clients := x509.NewCertPool()
	clients.AddCert(ca.cert)
	f := &fakeStalwart{domains: map[string]string{}, catchAll: map[string]string{}, newKeys: 2}
	server := httptest.NewUnstartedServer(f)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	dir := t.TempDir()
	for name, content := range map[string][]byte{"api.key": []byte(testStalwartKey + "\n"), "ca.pem": ca.pem, "client.pem": clientPEM, "client.key": keyPEM(clientKey)} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &stalwartJMAP{server.Listener.Addr().String(), dir, uint32(os.Getuid())}, f
}

func TestStalwartClientRefusesBadFilesAndServers(t *testing.T) {
	ctx := context.Background()
	for name, spoil := range map[string]func(t *testing.T, p *stalwartJMAP){
		"no key":                          func(t *testing.T, p *stalwartJMAP) { os.Remove(filepath.Join(p.dir, "api.key")) },
		"key others can read":             func(t *testing.T, p *stalwartJMAP) { os.Chmod(filepath.Join(p.dir, "api.key"), 0o644) },
		"certificate key others can read": func(t *testing.T, p *stalwartJMAP) { os.Chmod(filepath.Join(p.dir, "client.key"), 0o640) },
		"another owner":                   func(t *testing.T, p *stalwartJMAP) { p.owner++ },
		"a linked key": func(t *testing.T, p *stalwartJMAP) {
			path := filepath.Join(p.dir, "api.key")
			os.Rename(path, path+".real")
			os.Symlink(path+".real", path)
		},
		"no client certificate": func(t *testing.T, p *stalwartJMAP) { os.Remove(filepath.Join(p.dir, "client.pem")) },
		"another CA": func(t *testing.T, p *stalwartJMAP) {
			os.WriteFile(filepath.Join(p.dir, "ca.pem"), newTestCA(t).pem, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, f := stalwartFixture(t)
			spoil(t, p)
			_, _, err := p.Domain(ctx, "fixture.test")
			want := ErrUnavailable
			if name == "no key" {
				want = ErrEmailOff
			}
			if err != want {
				t.Fatal(err)
			}
			if len(f.calls) != 0 {
				t.Fatal("a request reached the server")
			}
		})
	}
}

func TestStalwartClientTakesOnlyTheExpectedAnswers(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	d := f.addDomain("fixture.test")
	a := f.add(fakeMailObject{name: "info", kind: "User", domain: d, quota: 50 << 20})
	answer := func(name string, result any) {
		f.hook = func(method string, _ map[string]any) (string, any, bool) {
			if name == "" {
				name = method
			}
			return name, result, true
		}
	}
	read := func() error { _, err := p.Accounts(ctx, d); return err }
	change := func() error { return p.SetQuota(ctx, a.id, 60<<20) }
	for label, c := range map[string]struct {
		name   string
		result any
		do     func() error
	}{
		"a method error":      {"error", map[string]any{"type": "forbidden", "description": "secret text"}, read},
		"another method":      {"x:Other/get", map[string]any{}, read},
		"no list":             {"", map[string]any{}, read},
		"refused with 200":    {"", map[string]any{"notUpdated": map[string]any{a.id: map[string]any{"type": "forbidden"}}}, change},
		"refused and updated": {"", map[string]any{"updated": map[string]any{a.id: nil}, "notUpdated": map[string]any{"x": map[string]any{"type": "forbidden"}}}, change},
		"nothing updated":     {"", map[string]any{}, change},
		"nothing destroyed":   {"", map[string]any{}, func() error { return p.DestroyAccounts(ctx, []string{a.id}) }},
		"nothing created":     {"", map[string]any{}, func() error { return p.CreateDomain(ctx, "other.test") }},
		"too long an answer":  {"", map[string]any{"list": strings.Repeat("x", maxStalwartResponse)}, read},
	} {
		answer(c.name, c.result)
		if err := c.do(); err != ErrUnavailable {
			t.Errorf("%s: %v", label, err)
		}
	}
	f.hook = nil
	if err := read(); err != nil {
		t.Fatal(err)
	}
	if err := p.CreateDomain(ctx, "fixture.test"); err != ErrEmailDomainTaken {
		t.Fatal(err)
	}
	if err := p.CreateMailbox(ctx, d, "info", "Correct-horse-77-staple", 50<<20); err != ErrMailboxTaken {
		t.Fatal(err)
	}
	if err := p.CreateMailbox(ctx, d, "sales", "password1234", 50<<20); err != ErrMailboxPasswordWeak {
		t.Fatal(err)
	}
	if err := p.SetPassword(ctx, a.id, "password1234"); err != ErrMailboxPasswordWeak || !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

// A redirect is not followed: the key and the request go to Stalwart only.
func TestStalwartClientFollowsNoRedirect(t *testing.T) {
	p, f := stalwartFixture(t)
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer target.Close()
	f.redirect = target.URL
	if _, _, err := p.Domain(context.Background(), "fixture.test"); err != ErrUnavailable || followed {
		t.Fatal(err, followed)
	}
}

func TestStalwartClientPages(t *testing.T) {
	p, f := stalwartFixture(t)
	d := f.addDomain("fixture.test")
	for n := range 2*stalwartPage + 1 {
		f.add(fakeMailObject{name: "box" + strconv.Itoa(n), kind: "User", domain: d, quota: 50 << 20})
	}
	accounts, err := p.Accounts(context.Background(), d)
	if err != nil || len(accounts) != 2*stalwartPage+1 {
		t.Fatal(len(accounts), err)
	}
	var ids []string
	for _, a := range accounts {
		ids = append(ids, a.ID)
	}
	if err := p.SetSuspended(context.Background(), ids, true); err != nil || !f.accounts[2*stalwartPage].suspended {
		t.Fatal(err)
	}
	if err := p.DestroyAccounts(context.Background(), ids); err != nil || len(f.accounts) != 0 {
		t.Fatal(err)
	}
}

// Stalwart answers at most 5,000 ids and 500 objects.
func TestStalwartClientLists(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	d, other := f.addDomain("fixture.test"), f.addDomain("other.test")
	f.addList(d, "first", "b@else.test", "a@else.test")
	for n := range stalwartIDs + stalwartObjects {
		f.addList(other, "l"+strconv.Itoa(n), "info@fixture.test")
	}
	f.addList(d, "last", "c@else.test")
	lists, err := p.Lists(ctx)
	if err != nil || len(lists) != stalwartIDs+stalwartObjects+2 {
		t.Fatal(len(lists), err)
	}
	lists = domainLists(lists, d)
	slices.SortFunc(lists, func(a, b stalwartList) int { return strings.Compare(a.Name, b.Name) })
	if len(lists) != 2 || lists[0].Name != "first" || !slices.Equal(lists[0].To, []string{"a@else.test", "b@else.test"}) || lists[1].Name != "last" {
		t.Fatal(lists)
	}
	if err = p.CreateList(ctx, d, "last", []string{"a@else.test"}); err != ErrForwarderTaken {
		t.Fatal(err)
	}
	if err = p.CreateMailbox(ctx, d, "last", testMailPassword, 50<<20); err != ErrForwarderTaken {
		t.Fatal(err)
	}
	f.add(fakeMailObject{name: "info", kind: "User", domain: d, quota: 50 << 20})
	if err = p.CreateList(ctx, d, "info", []string{"a@else.test"}); err != ErrMailboxTaken {
		t.Fatal(err)
	}
	f.oldRole = true
	if _, err = p.Lists(ctx); err != errStalwartForbidden || !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	f.oldRole = false
	for name, result := range map[string]any{
		"no ids":            map[string]any{},
		"too many ids":      map[string]any{"ids": make([]string, stalwartIDs+1)},
		"another's list":    map[string]any{"ids": []string{"a"}, "list": []any{map[string]any{"id": "b", "domainId": d}}},
		"an id that is not": map[string]any{"ids": []string{"a/b"}, "list": []any{map[string]any{"id": "a/b", "domainId": d}}},
	} {
		f.hook = func(method string, _ map[string]any) (string, any, bool) { return method, result, true }
		if _, err := p.Lists(ctx); err != ErrUnavailable {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Stalwart takes sixteen questions in one request.
func TestStalwartClientFindsAddresses(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	want := map[string]foundAddress{"anna@else.test": {}, "bob@else.test": {}}
	for n := range 2*stalwartCalls + 1 {
		name := "d" + strconv.Itoa(n) + ".test"
		id := f.addDomain(name)
		f.add(fakeMailObject{name: "info", kind: "User", domain: id})
		f.addList(id, "sales", "anna@else.test")
		want["info@"+name], want["info+shop@"+name] = foundAddress{id, true}, foundAddress{id, true}
		want["inf@"+name], want["sales@"+name] = foundAddress{id, false}, foundAddress{id, false}
	}
	got, err := p.Addresses(ctx, slices.Collect(maps.Keys(want)))
	if err != nil || !maps.Equal(got, want) {
		t.Fatal(got, err)
	}
	f.calls = nil
	if got, err = p.Addresses(ctx, nil); err != nil || len(got) != 0 || len(f.calls) != 0 {
		t.Fatal(got, err, f.calls)
	}
	// An answer that names another object proves nothing.
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		return method, map[string]any{"ids": []string{f.domainID("d1.test")}}, method == "x:Domain/query"
	}
	if got, err = p.Addresses(ctx, []string{"info@d2.test"}); err != nil || got["info@d2.test"] != (foundAddress{}) {
		t.Fatal(got, err)
	}
}

func TestStalwartClientNamesTheAddressItRefused(t *testing.T) {
	ctx := context.Background()
	p, f := stalwartFixture(t)
	d := f.addDomain("fixture.test")
	to := []string{"anna@else.test", "bob@else.con"}
	refused := func(err error) {
		t.Helper()
		at := (*ForwardAddressError)(nil)
		if !errors.As(err, &at) || at.Address != "bob@else.con" || !errors.Is(err, ErrForwardRefused) || !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "@") {
			t.Fatal(err)
		}
	}
	refused(p.CreateList(ctx, d, "sales", to))
	l := f.addList(d, "sales", "anna@else.test")
	refused(p.SetListRecipients(ctx, l.id, to))
	if got := f.forwards(); got != "sales>anna@else.test" {
		t.Fatal(got)
	}
	// The second question fails: the refusal stands without the address.
	calls := 0
	f.hook = func(method string, _ map[string]any) (string, any, bool) {
		calls++
		return "error", map[string]any{"type": "serverFail"}, calls == 2
	}
	if err := p.CreateList(ctx, d, "more", to); err != ErrForwardRefused {
		t.Fatal(err)
	}
}

func TestEmailRecordsTakeOnlyTheMXAndDKIM(t *testing.T) {
	host, records, ok := emailRecords(zoneText("fixture.test", 2), "fixture.test")
	want := []DNSRecordSet{
		{"@", "MX", 3600, []string{"10 mail.fixture.test"}},
		{"@", "TXT", 3600, []string{"v=spf1 mx ~all"}},
		{"_dmarc", "TXT", 3600, []string{"v=DMARC1; p=none"}},
		{"v1-ed25519-20261225._domainkey", "TXT", 3600, []string{"v=DKIM1; k=ed25519; h=sha256; p=SVavNP9h+nla+QspGbVPdw2d4mgsukDiLq/HMrDGJjI="}},
		{"v1-rsa-20261225._domainkey", "TXT", 3600, []string{"v=DKIM1; k=rsa; h=sha256; p=MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEA+/w=="}},
	}
	got, _ := json.Marshal(records)
	expected, _ := json.Marshal(want)
	if !ok || host != "mail.fixture.test" || string(got) != string(expected) {
		t.Fatalf("%v %s %s", ok, host, got)
	}
	// Lines that are not the MX or a key change nothing, whatever they say.
	noise := "other.test. IN MX 10 evil.test.\nevil._domainkey.other.test. IN TXT \"v=DKIM1; p=AAAA\"\nsub.fixture.test. IN MX 1 evil.test.\n  fixture.test. IN MX 1 evil.test.\n"
	if h, r, ok := emailRecords(noise+zoneText("fixture.test", 2), "fixture.test"); !ok || h != host || len(r) != len(want) {
		t.Fatal(ok, h, r)
	}
	mx := "fixture.test. IN MX 10 mail.fixture.test.\n"
	key := "s._domainkey.fixture.test. IN TXT "
	for name, zone := range map[string]string{
		"no MX":                "",
		"a second mail host":   mx + "fixture.test. IN MX 20 evil.test.\n",
		"a relative host":      "fixture.test. IN MX 10 mail\n",
		"a host with spaces":   "fixture.test. IN MX 10 mail.test. ; x.\n",
		"not DKIM":             mx + key + "\"v=spf1 +all\"\n",
		"more after the key":   mx + key + "\"v=DKIM1; k=rsa; p=AAAA; <script>\"\n",
		"unquoted":             mx + key + "v=DKIM1; p=AAAA\n",
		"an unfinished string": mx + key + "\"v=DKIM1; p=AAAA\n",
		"an open parenthesis":  mx + key + "(\n \"v=DKIM1; p=AAAA\"\n",
		"a key twice":          mx + key + "\"v=DKIM1; p=AAAA\"\n" + key + "\"v=DKIM1; p=BBBB\"\n",
		"a wildcard selector":  mx + "*._domainkey.fixture.test. IN TXT \"v=DKIM1; p=AAAA\"\n",
		"a bad selector":       mx + "a;b._domainkey.fixture.test. IN TXT \"v=DKIM1; p=AAAA\"\n",
		"too long":             mx + key + "\"v=DKIM1; p=" + strings.Repeat("A", maxDNSText) + "\"\n",
		"too many keys": mx + func() (s string) {
			for n := range maxEmailRecords {
				s += "k" + strconv.Itoa(n) + "._domainkey.fixture.test. IN TXT \"v=DKIM1; p=AAAA\"\n"
			}
			return s
		}(),
	} {
		if _, _, ok := emailRecords(zone, "fixture.test"); ok {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestStalwartClientReloadsCertificates(t *testing.T) {
	p, f := stalwartFixture(t)
	answer := map[string]any{"created": map[string]any{"new": map[string]any{"id": "a"}}}
	f.hook = func(method string, args map[string]any) (string, any, bool) {
		value := args["create"].(map[string]any)["new"].(map[string]any)
		if method != "x:Action/set" || value["@type"] != "ReloadTlsCertificates" || len(value) != 1 {
			t.Fatal(method, args)
		}
		return method, answer, true
	}
	if err := p.ReloadCertificates(context.Background()); err != nil {
		t.Fatal(err)
	}
	answer = map[string]any{"notCreated": map[string]any{"new": map[string]any{"type": "forbidden"}}}
	if err := p.ReloadCertificates(context.Background()); err != ErrUnavailable {
		t.Fatal(err)
	}
}
