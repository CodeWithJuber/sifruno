// Package whmtest is a fake WHM API 1 for tests: an HTTPS server with a
// self-signed certificate that answers, in the shapes cPanel documents,
// listaccts, domainuserdata, php_get_vhost_versions, uapi_cpanel (Mysql
// list_databases and list_users, and what Mail has of Email), fetch_vhost_ssl_components (for every
// virtual host, whatever filter it is sent, as a WHM that ignored it
// would), export_zone_files, importsshkey, authorizesshkey, deletesshkey and listsshkeys, and
// refuses a wrong login. Only tests import it.
package whmtest

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"sifruno/internal/whmsource"
)

// Key is one of root's SSH keys as the fake keeps it.
type Key struct {
	Text       string
	Authorized bool
	Options    string
}

// Server is the fake WHM.
type Server struct {
	*httptest.Server
	Token    string
	Password string

	mu sync.Mutex
	// Calls are the functions called, in order, with a login the fake took.
	Calls []string
	// Keys are root's keys by file name (<name>.pub).
	Keys map[string]*Key
	// Broken, when set, is printed instead of JSON for every call, as a
	// cPanel whose own processes are hijacked might.
	Broken string
	// Failing names functions that answer metadata.result 0.
	Failing map[string]string
	// Mail is the data uapi_cpanel answers for each function of UAPI Email, as
	// JSON. One that is "" is refused by UAPI itself: status 0.
	Mail map[string]string
	// MailCalls are the functions of UAPI Email called, each with its own
	// parameters.
	MailCalls []string
	// Added is another domain of the account, which its web server serves under
	// a name below the main one's.
	Added string
	// Drops is the function of UAPI Email at which the connection is cut.
	Drops string
	// Seen are the Authorization headers received, to check what was sent.
	Seen []string
	// queries are the last query of each function.
	queries map[string]url.Values
}

// The made-up components fetch_vhost_ssl_components answers for the fake's
// virtual host, and another site's key it answers too.
const (
	SSLCertificate = "-----BEGIN CERTIFICATE-----\nU0hPUA==\n-----END CERTIFICATE-----\n"
	SSLKey         = "-----BEGIN PRIVATE KEY-----\nU0hPUEtFWQ==\n-----END PRIVATE KEY-----\n"
	SSLBundle      = "-----BEGIN CERTIFICATE-----\nQ0E=\n-----END CERTIFICATE-----\n"
	OtherSSLKey    = "-----BEGIN PRIVATE KEY-----\nT1RIRVJLRVk=\n-----END PRIVATE KEY-----\n"
)

// Zone is the zone file export_zone_files answers for the fake's domain: the
// records a cPanel account starts with, and one of its owner's.
const Zone = "; cPanel first:11.140.0.0 latest:11.140.0.0\n$TTL 14400\n" +
	"shop.example.test.\t86400\tIN\tSOA\tns1.old.example.test.\troot.old.example.test.\t(\n\t\t2026122501 ;Serial Number\n\t\t3600 ;refresh\n\t\t1800 ;retry\n\t\t1209600 ;expire\n\t\t86400 )\n" +
	"shop.example.test.\t86400\tIN\tNS\tns1.old.example.test.\n" +
	"shop.example.test.\t14400\tIN\tA\t192.0.2.10\n" +
	"shop.example.test.\t14400\tIN\tMX\t0\tshop.example.test.\n" +
	"mail\t14400\tIN\tCNAME\tshop.example.test.\n" +
	"www\t14400\tIN\tCNAME\tshop.example.test.\n" +
	"cpanel\t14400\tIN\tA\t192.0.2.10\n" +
	"status\t3600\tIN\tCNAME\tpages.example.net.\n"

// Query is the last query the fake took for function.
func (s *Server) Query(function string) url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queries[function]
}

// The fake's one account.
const (
	User   = "shopone"
	Domain = "shop.example.test"
)

// New starts the fake with a token and a password for root.
func New() *Server {
	whmsource.AllowLoopbackForTesting()
	s := &Server{Token: "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345", Password: "fixture root password", Keys: map[string]*Key{}, Failing: map[string]string{}, Mail: map[string]string{}}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	return s
}

// Address is the fake's address for whmsource.
func (s *Server) Address() whmsource.Address {
	host, port, _ := net.SplitHostPort(s.Listener.Addr().String())
	n, _ := strconv.Atoi(port)
	return whmsource.Address{Host: host, Port: n}
}

// Fingerprint is the fake's certificate fingerprint as whmsource shows it.
func (s *Server) Fingerprint() string { return whmsource.Fingerprint(s.Certificate().Raw) }

// CallList copies Calls.
func (s *Server) CallList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Calls...)
}

// Headers copies Seen.
func (s *Server) Headers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.Seen...)
}

// Authorized reports whether root's keys hold this text, authorized.
func (s *Server) Authorized(text string) (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.Keys {
		if k.Text == text && k.Authorized {
			return true, k.Options
		}
	}
	return false, ""
}

func (s *Server) loginOK(header string) bool {
	if header == "whm root:"+s.Token {
		return true
	}
	if raw, ok := strings.CutPrefix(header, "Basic "); ok {
		decoded, err := base64.StdEncoding.DecodeString(raw)
		return err == nil && string(decoded) == "root:"+s.Password
	}
	return false
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Seen = append(s.Seen, r.Header.Get("Authorization"))
	function, ok := strings.CutPrefix(r.URL.Path, "/json-api/")
	if !ok || r.URL.Query().Get("api.version") != "1" {
		http.NotFound(w, r)
		return
	}
	if !s.loginOK(r.Header.Get("Authorization")) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("Access denied"))
		return
	}
	s.Calls = append(s.Calls, function)
	if s.queries == nil {
		s.queries = map[string]url.Values{}
	}
	s.queries[function] = r.URL.Query()
	if s.Broken != "" {
		_, _ = w.Write([]byte(s.Broken))
		return
	}
	if reason, failing := s.Failing[function]; failing {
		answer(w, function, 0, reason, nil)
		return
	}
	q := r.URL.Query()
	switch function {
	case "listaccts":
		acct := []map[string]any{{"user": User, "domain": Domain, "diskused": "40M", "disklimit": "unlimited", "suspended": 0, "owner": "root"}}
		if q.Get("search") != "" && (q.Get("searchtype") != "user" || q.Get("searchmethod") != "exact" || q.Get("search") != User) {
			acct = []map[string]any{}
		}
		answer(w, function, 1, "OK", map[string]any{"acct": acct})
	case "domainuserdata":
		if s.Added != "" && q.Get("domain") == s.Added {
			answer(w, function, 1, "OK", map[string]any{"userdata": map[string]any{"user": User, "homedir": "/home/" + User, "documentroot": "/home/" + User + "/" + s.Added, "servername": "added." + Domain, "serveralias": s.Added + " www." + s.Added + " www.added." + Domain}})
			return
		}
		if q.Get("domain") != Domain {
			answer(w, function, 0, "No userdata for that domain", nil)
			return
		}
		answer(w, function, 1, "OK", map[string]any{"userdata": map[string]any{"user": User, "homedir": "/home/" + User, "documentroot": "/home/" + User + "/public_html", "servername": Domain, "serveralias": "www." + Domain}})
	case "php_get_vhost_versions":
		answer(w, function, 1, "OK", map[string]any{"versions": []map[string]any{
			{"vhost": Domain, "account": User, "version": "ea-php82"},
			{"vhost": "other.example.test", "account": "other", "version": "ea-php74"},
		}})
	case "uapi_cpanel":
		if q.Get("cpanel.user") == User && q.Get("cpanel.module") == "Email" {
			s.email(w, q)
			return
		}
		if q.Get("cpanel.user") != User || q.Get("cpanel.module") != "Mysql" {
			answer(w, function, 0, "Unknown user or module", nil)
			return
		}
		var data any
		switch q.Get("cpanel.function") {
		case "list_databases":
			data = []map[string]any{{"database": User + "_wp", "disk_usage": 0, "users": []string{User + "_wpu"}}}
		case "list_users":
			data = []map[string]any{{"user": User + "_wpu", "shortuser": "wpu", "databases": []string{User + "_wp"}}}
		default:
			answer(w, function, 0, "Unknown function", nil)
			return
		}
		answer(w, function, 1, "OK", map[string]any{"uapi": map[string]any{"data": data, "status": 1, "errors": nil, "messages": nil, "warnings": nil, "metadata": map[string]any{}}})
	case "fetch_vhost_ssl_components":
		answer(w, function, 1, "OK", map[string]any{"components": []map[string]any{
			{"servername": "other.example.test", "certificate": SSLCertificate, "key": OtherSSLKey, "cabundle": nil, "certificate_id": "other", "key_id": "other", "cabundle_id": nil},
			{"servername": Domain, "certificate": SSLCertificate, "key": SSLKey, "cabundle": SSLBundle, "certificate_id": "shop", "key_id": "shop", "cabundle_id": "ca"},
		}})
	case "export_zone_files":
		if q.Get("zone") != Domain {
			answer(w, function, 0, "The zone does not exist", nil)
			return
		}
		answer(w, function, 1, "OK", map[string]any{"payload": []map[string]any{{"zone": Domain, "text_b64": base64.StdEncoding.EncodeToString([]byte(Zone))}}})
	case "importsshkey":
		name, key := q.Get("name"), q.Get("key")
		if name == "" || key == "" || strings.Contains(name, "/") {
			answer(w, function, 0, "Invalid key or name", nil)
			return
		}
		s.Keys[name+".pub"] = &Key{Text: key}
		answer(w, function, 1, "Key imported", nil)
	case "authorizesshkey":
		text, file := q.Get("text"), q.Get("file")
		k := s.Keys[file]
		if text != "" {
			if k == nil {
				k = &Key{Text: text}
				s.Keys[file] = k
			}
			k.Text = text
		}
		if k == nil {
			answer(w, function, 0, "The key file does not exist", nil)
			return
		}
		k.Authorized, k.Options = q.Get("authorize") == "1", q.Get("options")
		authorized := 0
		if k.Authorized {
			authorized = 1
		}
		answer(w, function, 1, "OK", map[string]any{"file": file, "authorized": authorized})
	case "deletesshkey":
		file := q.Get("file")
		k := s.Keys[file]
		if k == nil {
			answer(w, function, 0, "The key file does not exist", nil)
			return
		}
		// With leave_authorized=1, the default, the line would stay in
		// authorized_keys; the fake keeps such a key listed.
		if q.Get("leave_authorized") == "0" || !k.Authorized {
			delete(s.Keys, file)
		}
		answer(w, function, 1, "OK", map[string]any{"file": "/root/.ssh/" + file})
	case "listsshkeys":
		keys := []map[string]any{}
		for file, k := range s.Keys {
			authorized := 0
			if k.Authorized {
				authorized = 1
			}
			keys = append(keys, map[string]any{"file": file, "authorized": authorized, "text": k.Text, "comment": "", "private": 0})
		}
		answer(w, function, 1, "OK", map[string]any{"keys": keys})
	default:
		answer(w, function, 0, "Unknown function "+function, nil)
	}
}

// email answers UAPI Email. As the reference has it, those about a domain need
// that parameter, and an unknown function or a missing parameter is UAPI's own
// refusal, with status 0 inside of an answer that succeeded.
func (s *Server) email(w http.ResponseWriter, q url.Values) {
	function := q.Get("cpanel.function")
	own := url.Values{}
	for name, values := range q {
		if name != "api.version" && !strings.HasPrefix(name, "cpanel.") {
			own[name] = values
		}
	}
	s.MailCalls = append(s.MailCalls, strings.TrimSpace(function+" "+own.Encode()))
	if function == s.Drops {
		panic(http.ErrAbortHandler)
	}
	if reason, failing := s.Failing[function]; failing {
		answer(w, "uapi_cpanel", 0, reason, nil)
		return
	}
	data, known := s.Mail[function]
	if !known || data == "" || function != "list_pops_with_disk" && own.Get("domain") == "" {
		answer(w, "uapi_cpanel", 1, "OK", map[string]any{"uapi": map[string]any{"data": nil, "status": 0, "errors": []string{"The function failed."}, "messages": nil, "warnings": nil, "metadata": map[string]any{}}})
		return
	}
	answer(w, "uapi_cpanel", 1, "OK", map[string]any{"uapi": map[string]any{"data": json.RawMessage(data), "status": 1, "errors": nil, "messages": nil, "warnings": nil, "metadata": map[string]any{}}})
}

// MailCallList copies MailCalls.
func (s *Server) MailCallList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.MailCalls...)
}

func answer(w http.ResponseWriter, function string, result int, reason string, data any) {
	body := map[string]any{"metadata": map[string]any{"command": function, "version": 1, "result": result, "reason": reason}}
	if data != nil {
		body["data"] = data
	}
	w.Header().Set("Content-Type", "application/json")
	e := json.NewEncoder(w)
	// As text: only Go writes < with six characters by itself.
	e.SetEscapeHTML(false)
	_ = e.Encode(body)
}
