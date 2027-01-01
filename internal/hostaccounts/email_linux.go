package hostaccounts

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// Stalwart's management listener, the name its certificate has, and the
	// folder of the installer's files: the CA, the broker's client
	// certificate and key, and the API key.
	stalwartAddress    = "127.0.0.1:18054"
	stalwartServerName = "stalwart.sifruno.internal"
	stalwartURL        = "https://" + stalwartServerName + ":18054"
	stalwartDir        = "/etc/sifruno/mail"
	stalwartTimeout    = 15 * time.Second
	// maxStalwartResponse bounds what is read of one answer, and
	// stalwartPage what one request asks for or changes; maxStalwartPages
	// bounds how many pages of one domain's objects are read. An answer
	// holds stalwartObjects mailing lists, and one made by hand may be long.
	maxStalwartResponse = 16 << 20
	stalwartPage        = 100
	maxStalwartPages    = 20
	// Stalwart answers at most stalwartIDs ids to a query, and at most
	// stalwartObjects objects to a get.
	stalwartIDs     = 5000
	stalwartObjects = 500
	// stalwartCalls is how many calls Stalwart takes in one request.
	stalwartCalls = 16
	// noStalwartDomain is an id Stalwart gives to no domain: it counts them
	// up from the first letters.
	noStalwartDomain = "zzzzzzzz"
)

// errStalwartForbidden: the broker's key may not make this call, since its
// role is an older release's (stalwart-setup.py).
var errStalwartForbidden = fmt.Errorf("%w: the API key may not do this", ErrUnavailable)

// stalwartID is an object id as Stalwart writes one.
var stalwartID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// newLinuxEmail is Stalwart's management API on this server, with root's
// files.
func newLinuxEmail() *stalwartJMAP { return &stalwartJMAP{stalwartAddress, stalwartDir, 0} }

// stalwartJMAP talks JMAP to Stalwart. The server is known by its
// certificate, signed by the CA in dir alone, so whoever else listens on
// the port is sent nothing; the server knows the broker by its client
// certificate and the API key. owner is the files' required owner (root;
// tests their own user). No error carries Stalwart's text or a secret.
type stalwartJMAP struct {
	address, dir string
	owner        uint32
}

// file reads one of the installer's files: the owner's regular 0600 file.
func (p *stalwartJMAP) file(name string) ([]byte, error) {
	path := filepath.Join(p.dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || !ok || st.Uid != p.owner || info.Size() > 64<<10 {
		return nil, ErrUnavailable
	}
	return os.ReadFile(path)
}

// credentials reads the API key, ErrEmailOff when there is none, and the
// TLS settings.
func (p *stalwartJMAP) credentials() (string, *tls.Config, error) {
	return p.keyFile("api.key", ErrEmailOff)
}

// keyFile reads the API key in this file, missing when there is none, and
// the TLS settings.
func (p *stalwartJMAP) keyFile(name string, missing error) (string, *tls.Config, error) {
	raw, err := p.file(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, missing
	}
	if err != nil {
		return "", nil, ErrUnavailable
	}
	key := strings.TrimSuffix(string(raw), "\n")
	if !stalwartSecret(key) {
		return "", nil, ErrUnavailable
	}
	ca, err1 := p.file("ca.pem")
	cert, err2 := p.file("client.pem")
	certKey, err3 := p.file("client.key")
	if err1 != nil || err2 != nil || err3 != nil {
		return "", nil, ErrUnavailable
	}
	pool := x509.NewCertPool()
	pair, err := tls.X509KeyPair(cert, certKey)
	if err != nil || !pool.AppendCertsFromPEM(ca) {
		return "", nil, ErrUnavailable
	}
	return key, &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: stalwartServerName, Certificates: []tls.Certificate{pair}}, nil
}

// stalwartSecret is an API key or an app password as Stalwart writes one.
func stalwartSecret(s string) bool {
	return len(s) >= 20 && len(s) <= 256 && !strings.ContainsFunc(s, func(c rune) bool { return c <= ' ' || c > '~' })
}

type jmapCall struct {
	method string
	args   any
}

// call is ask for the calls every role of the broker's may make.
func (p *stalwartJMAP) call(ctx context.Context, calls ...jmapCall) ([]json.RawMessage, error) {
	answers, err := p.ask(ctx, calls...)
	if err == errStalwartForbidden {
		err = ErrUnavailable
	}
	return answers, err
}

// ask sends the method calls in one request, call n named "n", and returns
// each call's answer. A method answered with another name, "error" among
// them, is ErrUnavailable; one the key may not call, errStalwartForbidden.
func (p *stalwartJMAP) ask(ctx context.Context, calls ...jmapCall) ([]json.RawMessage, error) {
	key, tlsConfig, err := p.credentials()
	if err != nil {
		return nil, err
	}
	status, raw, err := p.post(ctx, tlsConfig, "Bearer "+key, calls)
	if err != nil || status != 200 {
		return nil, ErrUnavailable
	}
	return jmapAnswers(raw, calls)
}

// post sends the method calls with this Authorization, and returns the
// status and the body, which is under its bound.
func (p *stalwartJMAP) post(ctx context.Context, tlsConfig *tls.Config, authorization string, calls []jmapCall) (int, []byte, error) {
	methods := make([][]any, len(calls))
	for i, c := range calls {
		methods[i] = []any{c.method, c.args, string(rune('0' + i))}
	}
	using := []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"}
	if slices.ContainsFunc(calls, func(c jmapCall) bool { return strings.HasPrefix(c.method, vacationObject+"/") }) {
		using = append(using, "urn:ietf:params:jmap:vacationresponse")
	}
	payload, err := json.Marshal(struct {
		Using       []string `json:"using"`
		MethodCalls [][]any  `json:"methodCalls"`
	}{using, methods})
	if err != nil {
		return 0, nil, ErrUnavailable
	}
	return p.send(ctx, tlsConfig, "/jmap/", authorization, "application/json", payload)
}

// send posts a body to a path of Stalwart's, and returns what post does.
func (p *stalwartJMAP) send(ctx context.Context, tlsConfig *tls.Config, path, authorization, contentType string, body []byte) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, stalwartTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", stalwartURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, ErrUnavailable
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	req.Header.Set("Content-Type", contentType)
	client := &http.Client{
		Transport: &http.Transport{
			// No proxy from the environment: the key goes to loopback only.
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp4", p.address)
			},
			TLSClientConfig:   tlsConfig,
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, ErrUnavailable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxStalwartResponse+1))
	if err != nil || len(raw) > maxStalwartResponse {
		return 0, nil, ErrUnavailable
	}
	return resp.StatusCode, raw, nil
}

// jmapAnswers takes the calls' answers from a body, as ask returns them.
func jmapAnswers(raw []byte, calls []jmapCall) ([]json.RawMessage, error) {
	var out struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	if json.Unmarshal(raw, &out) != nil || len(out.MethodResponses) != len(calls) {
		return nil, ErrUnavailable
	}
	answers := make([]json.RawMessage, len(calls))
	for i, m := range out.MethodResponses {
		var method, id string
		var why jmapRefusal
		if len(m) == 3 && json.Unmarshal(m[0], &method) == nil && method == "error" && json.Unmarshal(m[1], &why) == nil && why.Type == "forbidden" {
			return nil, errStalwartForbidden
		}
		if len(m) != 3 || json.Unmarshal(m[0], &method) != nil || json.Unmarshal(m[2], &id) != nil || method != calls[i].method || id != string(rune('0'+i)) {
			return nil, ErrUnavailable
		}
		answers[i] = m[1]
	}
	return answers, nil
}

// jmapRefusal is why Stalwart did not make one object's change.
type jmapRefusal struct {
	Type       string   `json:"type"`
	Properties []string `json:"properties"`
	// ObjectID is the object that stands in the way.
	ObjectID struct {
		Object string `json:"object"`
	} `json:"objectId"`
}

func (r jmapRefusal) is(typ, property string) bool {
	return r.Type == typ && slices.Equal(r.Properties, []string{property})
}

type jmapSet struct {
	Created map[string]struct {
		ID string `json:"id"`
	} `json:"created"`
	Updated      map[string]json.RawMessage `json:"updated"`
	Destroyed    []string                   `json:"destroyed"`
	NotCreated   map[string]jmapRefusal     `json:"notCreated"`
	NotUpdated   map[string]jmapRefusal     `json:"notUpdated"`
	NotDestroyed map[string]jmapRefusal     `json:"notDestroyed"`
}

// set runs one /set call. Stalwart answers 200 for a refused change too, so
// the three "not" lists are read; a refusal the caller does not name is
// ErrUnavailable.
func (p *stalwartJMAP) set(ctx context.Context, object string, args any, refused func(jmapRefusal) error) (jmapSet, error) {
	answers, err := p.call(ctx, jmapCall{object + "/set", args})
	if err != nil {
		return jmapSet{}, err
	}
	var out jmapSet
	if json.Unmarshal(answers[0], &out) != nil {
		return jmapSet{}, ErrUnavailable
	}
	for _, list := range []map[string]jmapRefusal{out.NotCreated, out.NotUpdated, out.NotDestroyed} {
		for _, why := range list {
			if refused != nil {
				if err := refused(why); err != nil {
					return jmapSet{}, err
				}
			}
			return jmapSet{}, ErrUnavailable
		}
	}
	return out, nil
}

func (p *stalwartJMAP) create(ctx context.Context, object string, value any, refused func(jmapRefusal) error) error {
	out, err := p.set(ctx, object, map[string]any{"create": map[string]any{"new": value}}, refused)
	if err == nil && !stalwartID.MatchString(out.Created["new"].ID) {
		return ErrUnavailable
	}
	return err
}

// update applies the same patch to every id, a page at a time.
func (p *stalwartJMAP) update(ctx context.Context, object string, ids []string, patch any, refused func(jmapRefusal) error) error {
	for page := range slices.Chunk(ids, stalwartPage) {
		changes := map[string]any{}
		for _, id := range page {
			changes[id] = patch
		}
		out, err := p.set(ctx, object, map[string]any{"update": changes}, refused)
		if err != nil {
			return err
		}
		for _, id := range page {
			if _, ok := out.Updated[id]; !ok {
				return ErrUnavailable
			}
		}
	}
	return nil
}

func (p *stalwartJMAP) destroy(ctx context.Context, object string, ids []string) error {
	for page := range slices.Chunk(ids, stalwartPage) {
		out, err := p.set(ctx, object, map[string]any{"destroy": page}, nil)
		if err != nil {
			return err
		}
		for _, id := range page {
			if !slices.Contains(out.Destroyed, id) {
				return ErrUnavailable
			}
		}
	}
	return nil
}

// jmapObject is the fields this client asks of a domain, an account, a
// mailing list or a key.
// Stalwart answers only the properties asked for, "@type" among them.
type jmapObject struct {
	ID       string `json:"id"`
	Type     string `json:"@type"`
	Name     string `json:"name"`
	DomainID string `json:"domainId"`
	ZoneFile string `json:"dnsZoneFile"`
	CatchAll string `json:"catchAllAddress"`
	// Recipients is a set: {"info@example.com": true}.
	Recipients map[string]bool `json:"recipients"`
	Quotas     struct {
		MaxDiskQuota uint64 `json:"maxDiskQuota"`
	} `json:"quotas"`
	UsedDiskQuota uint64    `json:"usedDiskQuota"`
	CreatedAt     time.Time `json:"createdAt"`
	Permissions   struct {
		Type     string          `json:"@type"`
		Disabled map[string]bool `json:"disabledPermissions"`
	} `json:"permissions"`
}

// suspended is what SetSuspended leaves: neither signing in nor sending.
func (o jmapObject) suspended() bool {
	return o.Permissions.Type == "Merge" && o.Permissions.Disabled["authenticate"] && o.Permissions.Disabled["emailSend"]
}

// query reads one page of the objects filter matches, in one request: their
// ids, then exactly those objects.
func (p *stalwartJMAP) query(ctx context.Context, object string, filter map[string]any, position int, properties []string) ([]jmapObject, error) {
	answers, err := p.call(ctx,
		jmapCall{object + "/query", map[string]any{"filter": filter, "position": position, "limit": stalwartPage}},
		jmapCall{object + "/get", map[string]any{
			"#ids":       map[string]string{"resultOf": "0", "name": object + "/query", "path": "/ids"},
			"properties": properties,
		}})
	if err != nil {
		return nil, err
	}
	var found struct {
		IDs []string `json:"ids"`
	}
	var got struct {
		List []jmapObject `json:"list"`
	}
	if json.Unmarshal(answers[0], &found) != nil || json.Unmarshal(answers[1], &got) != nil || found.IDs == nil || got.List == nil ||
		len(found.IDs) > stalwartPage || len(got.List) != len(found.IDs) {
		return nil, ErrUnavailable
	}
	for _, o := range got.List {
		i := slices.Index(found.IDs, o.ID)
		if i < 0 || !stalwartID.MatchString(o.ID) {
			return nil, ErrUnavailable
		}
		found.IDs[i] = "" // each once
	}
	return got.List, nil
}

// inDomain reads every object of the domain, checking each one says so
// itself: nothing of another domain is ever handed on to be changed.
func (p *stalwartJMAP) inDomain(ctx context.Context, object, domainID string, properties []string) ([]jmapObject, error) {
	var out []jmapObject
	seen := map[string]bool{}
	for page := 0; page < maxStalwartPages; page++ {
		list, err := p.query(ctx, object, map[string]any{"domainId": domainID}, len(out), properties)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			if o.DomainID != domainID || seen[o.ID] {
				return nil, ErrUnavailable
			}
			seen[o.ID] = true
		}
		out = append(out, list...)
		if len(list) < stalwartPage {
			return out, nil
		}
	}
	return nil, ErrUnavailable
}

func (p *stalwartJMAP) Domain(ctx context.Context, name string) (stalwartDomain, bool, error) {
	list, err := p.query(ctx, "x:Domain", map[string]any{"name": name}, 0, []string{"name", "dnsZoneFile", "catchAllAddress"})
	if err != nil {
		return stalwartDomain{}, false, err
	}
	for _, o := range list {
		if o.Name == name {
			return stalwartDomain{ID: o.ID, Name: o.Name, ZoneFile: o.ZoneFile, CatchAll: o.CatchAll}, true, nil
		}
	}
	// A full page without the name might hide it on the next.
	if len(list) == stalwartPage {
		return stalwartDomain{}, false, ErrUnavailable
	}
	return stalwartDomain{}, false, nil
}

func (p *stalwartJMAP) DomainNames(ctx context.Context, ids []string) (map[string]string, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	out := map[string]string{}
	err := p.byID(ctx, "x:Domain", slices.Compact(ids), []string{"name"}, func(o jmapObject) { out[o.ID] = o.Name })
	return out, err
}

func (p *stalwartJMAP) CreateDomain(ctx context.Context, name string) error {
	manual := map[string]string{"@type": "Manual"}
	return p.create(ctx, "x:Domain", map[string]any{
		"name": name, "aliases": map[string]any{}, "certificateManagement": manual,
		"dkimManagement": map[string]string{"@type": "Automatic"}, "dnsManagement": manual,
	}, func(why jmapRefusal) error {
		if why.is("primaryKeyViolation", "name") {
			return ErrEmailDomainTaken
		}
		return nil
	})
}

func (p *stalwartJMAP) DestroyDomain(ctx context.Context, id string) error {
	return p.destroy(ctx, "x:Domain", []string{id})
}

func (p *stalwartJMAP) Accounts(ctx context.Context, domainID string) ([]stalwartAccount, error) {
	list, err := p.inDomain(ctx, "x:Account", domainID, []string{"@type", "name", "domainId", "quotas", "usedDiskQuota", "createdAt", "permissions"})
	if err != nil {
		return nil, err
	}
	out := make([]stalwartAccount, 0, len(list))
	for _, o := range list {
		if o.Type != "User" && o.Type != "Group" {
			return nil, ErrUnavailable
		}
		out = append(out, stalwartAccount{ID: o.ID, Name: o.Name, Type: o.Type, QuotaBytes: o.Quotas.MaxDiskQuota, UsedBytes: o.UsedDiskQuota, CreatedAt: o.CreatedAt, Suspended: o.suspended()})
	}
	return out, nil
}

// Lists reads the server's mailing lists: Stalwart has no question for those
// of one domain, or for those that name an address.
func (p *stalwartJMAP) Lists(ctx context.Context) ([]stalwartList, error) {
	var ids []string
	for page := 0; ; page++ {
		answers, err := p.ask(ctx, jmapCall{"x:MailingList/query", map[string]any{"position": page * stalwartIDs, "limit": stalwartIDs}})
		if err != nil {
			return nil, err
		}
		found, err := foundIDs(answers[0], stalwartIDs)
		if err != nil || page == maxStalwartPages {
			return nil, ErrUnavailable
		}
		ids = append(ids, found...)
		if len(found) < stalwartIDs {
			break
		}
	}
	// One made while the pages were read moves the others to the next.
	slices.Sort(ids)
	ids = slices.Compact(ids)
	out := make([]stalwartList, 0, len(ids))
	err := p.byID(ctx, "x:MailingList", ids, []string{"name", "domainId", "recipients"}, func(o jmapObject) {
		list := stalwartList{ID: o.ID, DomainID: o.DomainID, Name: o.Name}
		for address, in := range o.Recipients {
			if in {
				list.To = append(list.To, address)
			}
		}
		slices.Sort(list.To)
		out = append(out, list)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// foundIDs are the ids of a query's answer, at most limit.
func foundIDs(answer json.RawMessage, limit int) ([]string, error) {
	var found struct {
		IDs []string `json:"ids"`
	}
	if json.Unmarshal(answer, &found) != nil || found.IDs == nil || len(found.IDs) > limit {
		return nil, ErrUnavailable
	}
	return found.IDs, nil
}

// Addresses finds each address's domain and account by name, and takes both
// from the objects themselves.
func (p *stalwartJMAP) Addresses(ctx context.Context, addresses []string) (map[string]foundAddress, error) {
	var names []any
	seen := map[string]bool{}
	for _, address := range addresses {
		if _, domain, _ := strings.Cut(address, "@"); !seen[domain] {
			seen[domain] = true
			names = append(names, map[string]string{"name": domain})
		}
	}
	domains := map[string]string{}
	err := p.find(ctx, "x:Domain", names, []string{"name"}, func(o jmapObject) { domains[o.Name] = o.ID })
	if err != nil {
		return nil, err
	}
	names = nil
	out := make(map[string]foundAddress, len(addresses))
	for _, address := range addresses {
		_, domain, _ := strings.Cut(address, "@")
		id := domains[domain]
		out[address] = foundAddress{DomainID: id}
		if id != "" {
			names = append(names, map[string]string{"name": emailLocal(address, domain), "domainId": id})
		}
	}
	accounts := map[string]bool{}
	err = p.find(ctx, "x:Account", names, []string{"name", "domainId"}, func(o jmapObject) { accounts[o.Name+"@"+o.DomainID] = true })
	if err != nil {
		return nil, err
	}
	for address, at := range out {
		_, domain, _ := strings.Cut(address, "@")
		at.Account = at.DomainID != "" && accounts[emailLocal(address, domain)+"@"+at.DomainID]
		out[address] = at
	}
	return out, nil
}

// find reads the objects that any of the filters matches.
func (p *stalwartJMAP) find(ctx context.Context, object string, filters []any, properties []string, each func(jmapObject)) error {
	var ids []string
	for some := range slices.Chunk(filters, stalwartCalls) {
		calls := make([]jmapCall, len(some))
		for i, filter := range some {
			calls[i] = jmapCall{object + "/query", map[string]any{"filter": filter, "position": 0, "limit": stalwartPage}}
		}
		answers, err := p.call(ctx, calls...)
		if err != nil {
			return err
		}
		for _, answer := range answers {
			// A full page might hide another.
			found, err := foundIDs(answer, stalwartPage-1)
			if err != nil {
				return err
			}
			ids = append(ids, found...)
		}
	}
	slices.Sort(ids)
	return p.byID(ctx, object, slices.Compact(ids), properties, each)
}

// byID reads the objects with these ids; one deleted meanwhile is not there.
func (p *stalwartJMAP) byID(ctx context.Context, object string, ids []string, properties []string, each func(jmapObject)) error {
	for page := range slices.Chunk(ids, stalwartObjects) {
		answers, err := p.ask(ctx, jmapCall{object + "/get", map[string]any{"ids": page, "properties": properties}})
		if err != nil {
			return err
		}
		var got struct {
			List []jmapObject `json:"list"`
		}
		if json.Unmarshal(answers[0], &got) != nil || got.List == nil || len(got.List) > len(page) {
			return ErrUnavailable
		}
		for _, o := range got.List {
			if !stalwartID.MatchString(o.ID) || !slices.Contains(page, o.ID) {
				return ErrUnavailable
			}
			each(o)
		}
	}
	return nil
}

// addressRefused is Stalwart's refusal of an address that is a mailbox's or
// a mailing list's.
func addressRefused(why jmapRefusal) error {
	switch {
	case !why.is("primaryKeyViolation", "email"):
		return nil
	case why.ObjectID.Object == "MailingList":
		return ErrForwarderTaken
	}
	return ErrMailboxTaken
}

func recipients(to []string) map[string]bool {
	set := make(map[string]bool, len(to))
	for _, address := range to {
		set[address] = true
	}
	return set
}

func (p *stalwartJMAP) CreateList(ctx context.Context, domainID, name string, to []string) error {
	err := p.create(ctx, "x:MailingList", map[string]any{"name": name, "domainId": domainID, "recipients": recipients(to)}, func(why jmapRefusal) error {
		if err := addressRefused(why); err != nil {
			return err
		}
		return recipientsRefused(why)
	})
	return p.refusedAddress(ctx, err, to)
}

func (p *stalwartJMAP) SetListRecipients(ctx context.Context, listID string, to []string) error {
	err := p.update(ctx, "x:MailingList", []string{listID}, map[string]any{"recipients": recipients(to)}, recipientsRefused)
	return p.refusedAddress(ctx, err, to)
}

// recipientsRefused is Stalwart's refusal of a list for one of its
// addresses, whose ending it does not know. It does not say which.
func recipientsRefused(why jmapRefusal) error {
	if why.is("invalidPatch", "recipients") {
		return ErrForwardRefused
	}
	return nil
}

// refusedAddress names the address behind ErrForwardRefused. It asks for a
// list of each address alone, in a domain that does not exist: Stalwart
// reads the addresses first, and makes none of them.
func (p *stalwartJMAP) refusedAddress(ctx context.Context, refused error, to []string) error {
	if refused != ErrForwardRefused {
		return refused
	}
	lists := map[string]any{}
	for i, address := range to {
		lists[strconv.Itoa(i)] = map[string]any{"name": "probe", "domainId": noStalwartDomain, "recipients": recipients([]string{address})}
	}
	answers, err := p.call(ctx, jmapCall{"x:MailingList/set", map[string]any{"create": lists}})
	var out jmapSet
	if err != nil || json.Unmarshal(answers[0], &out) != nil {
		return refused
	}
	for i, address := range to {
		if recipientsRefused(out.NotCreated[strconv.Itoa(i)]) != nil {
			return &ForwardAddressError{refused, address}
		}
	}
	return refused
}

func (p *stalwartJMAP) DestroyLists(ctx context.Context, ids []string) error {
	return p.destroy(ctx, "x:MailingList", ids)
}

func (p *stalwartJMAP) SetCatchAll(ctx context.Context, domainID, address string) error {
	var value any
	if address != "" {
		value = address
	}
	return p.update(ctx, "x:Domain", []string{domainID}, map[string]any{"catchAllAddress": value}, nil)
}

// passwordRefused is Stalwart's refusal of a guessable password.
func passwordRefused(why jmapRefusal) error {
	if why.is("invalidProperties", "secret") {
		return ErrMailboxPasswordWeak
	}
	return nil
}

func (p *stalwartJMAP) CreateMailbox(ctx context.Context, domainID, name, password string, size uint64) error {
	return p.create(ctx, "x:Account", map[string]any{
		"@type": "User", "name": name, "domainId": domainID,
		"credentials": map[string]any{"0": map[string]string{"@type": "Password", "secret": password}},
		"quotas":      map[string]uint64{"maxDiskQuota": size},
	}, func(why jmapRefusal) error {
		if err := addressRefused(why); err != nil {
			return err
		}
		return passwordRefused(why)
	})
}

func (p *stalwartJMAP) SetPassword(ctx context.Context, accountID, password string) error {
	return p.update(ctx, "x:Account", []string{accountID}, map[string]string{"credentials/0/secret": password}, passwordRefused)
}

func (p *stalwartJMAP) SetQuota(ctx context.Context, accountID string, size uint64) error {
	return p.update(ctx, "x:Account", []string{accountID}, map[string]any{"quotas": map[string]uint64{"maxDiskQuota": size}}, nil)
}

func (p *stalwartJMAP) SetSuspended(ctx context.Context, accountIDs []string, suspended bool) error {
	permissions := map[string]any{"@type": "Inherit"}
	if suspended {
		permissions = map[string]any{"@type": "Merge", "enabledPermissions": map[string]bool{},
			"disabledPermissions": map[string]bool{"authenticate": true, "emailSend": true}}
	}
	return p.update(ctx, "x:Account", accountIDs, map[string]any{"permissions": permissions}, nil)
}

func (p *stalwartJMAP) DestroyAccounts(ctx context.Context, ids []string) error {
	return p.destroy(ctx, "x:Account", ids)
}

func (p *stalwartJMAP) DKIMKeys(ctx context.Context, domainID string) ([]string, error) {
	list, err := p.inDomain(ctx, "x:DkimSignature", domainID, []string{"domainId"})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(list))
	for _, o := range list {
		ids = append(ids, o.ID)
	}
	return ids, nil
}

func (p *stalwartJMAP) DestroyDKIMKeys(ctx context.Context, ids []string) error {
	return p.destroy(ctx, "x:DkimSignature", ids)
}

// ReloadCertificates makes Stalwart read its certificate files again.
func (p *stalwartJMAP) ReloadCertificates(ctx context.Context) error {
	return p.create(ctx, "x:Action", map[string]string{"@type": "ReloadTlsCertificates"}, nil)
}
