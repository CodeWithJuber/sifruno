package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const testPDNSKey = "TestKeyOnlyForTheseTests0123456789abcdef"

// pdnsFixture is a PowerDNS API on loopback that answers by path, and a
// client for it with a key file of the test's own user.
func pdnsFixture(t *testing.T, owned func() error, peer func(uint16) error, answer func(w http.ResponseWriter, r *http.Request)) (*pdnsHTTP, *atomic.Int32, string) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-API-Key") != testPDNSKey {
			w.WriteHeader(401)
			return
		}
		answer(w, r)
	}))
	t.Cleanup(server.Close)
	key := filepath.Join(t.TempDir(), "pdns-api.key")
	if err := os.WriteFile(key, []byte(testPDNSKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return newPDNSHTTP(strings.TrimPrefix(server.URL, "http://"), key, uint32(os.Getuid()), owned, peer), &calls, key
}

func TestPDNSClientSpeaksPowerDNSAPI(t *testing.T) {
	var patched string
	p, calls, _ := pdnsFixture(t, func() error { return nil }, func(uint16) error { return nil }, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == pdnsAPIBase+"/zones":
			io.WriteString(w, `[{"name":"fixture.test."},{"name":"other.test."}]`)
		case r.Method == "GET" && r.URL.Path == pdnsAPIBase+"/zones/fixture.test.":
			io.WriteString(w, `{"name":"fixture.test.","serial":7,"rrsets":[{"name":"fixture.test.","type":"A","ttl":300,"records":[{"content":"192.0.2.1","disabled":false}]}]}`)
		case r.Method == "GET":
			w.WriteHeader(404)
		case r.Method == "POST" && r.URL.Path == pdnsAPIBase+"/zones":
			w.WriteHeader(409)
		case r.Method == "PATCH":
			b, _ := io.ReadAll(r.Body)
			patched = string(b)
			if strings.Contains(patched, "CNAME") {
				w.WriteHeader(422)
				return
			}
			w.WriteHeader(204)
		case r.Method == "DELETE":
			w.WriteHeader(204)
		}
	})
	ctx := context.Background()
	if names, err := p.Zones(ctx); err != nil || len(names) != 2 || names[0] != "fixture.test." {
		t.Fatalf("%v %v", names, err)
	}
	if z, ok, err := p.Zone(ctx, "fixture.test."); err != nil || !ok || z.Serial != 7 || len(z.RRSets) != 1 {
		t.Fatalf("%+v %v %v", z, ok, err)
	}
	if _, ok, err := p.Zone(ctx, "nope.test."); err != nil || ok {
		t.Fatalf("%v %v", ok, err)
	}
	if err := p.CreateZone(ctx, pdnsZone{Name: "fixture.test."}); !errors.Is(err, ErrDNSZoneTaken) {
		t.Fatal(err)
	}
	set := pdnsRRSet{Name: "www.fixture.test.", Type: "A", TTL: 300, ChangeType: "REPLACE", Records: []pdnsRecord{{Content: "192.0.2.1"}}}
	if err := p.PatchZone(ctx, "fixture.test.", []pdnsRRSet{set}); err != nil || !strings.Contains(patched, `"changetype":"REPLACE"`) {
		t.Fatalf("%v %s", err, patched)
	}
	set.Type = "CNAME"
	if err := p.PatchZone(ctx, "fixture.test.", []pdnsRRSet{set}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err := p.DeleteZone(ctx, "fixture.test."); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 7 {
		t.Fatalf("%d calls", calls.Load())
	}
}

func TestPDNSClientRefusesASquattedPortBeforeSendingTheKey(t *testing.T) {
	p, calls, _ := pdnsFixture(t, func() error { return ErrUnavailable }, func(uint16) error { return nil }, func(w http.ResponseWriter, r *http.Request) {})
	if _, err := p.Zones(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("the request reached a listener the owner check refused")
	}
}

func TestPDNSClientRefusesAConnectionPDNSDidNotAccept(t *testing.T) {
	var seen uint16
	p, calls, _ := pdnsFixture(t, func() error { return nil }, func(port uint16) error { seen = port; return ErrUnavailable }, func(w http.ResponseWriter, r *http.Request) {})
	if _, err := p.Zones(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if seen == 0 || calls.Load() != 0 {
		t.Fatalf("peer check saw port %d; %d requests reached the server", seen, calls.Load())
	}
}

// The real table: the server's side of a loopback connection shows the
// accepting process's uid once accepted; before, 0 or the listener's.
func TestPeerUIDsFindTheAcceptedSocket(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	server, client := uint16(ln.Addr().(*net.TCPAddr).Port), uint16(conn.LocalAddr().(*net.TCPAddr).Port)
	read := func() []int {
		raw, err := os.ReadFile("/proc/net/tcp")
		if err != nil {
			t.Fatal(err)
		}
		uids, err := peerUIDs(raw, server, client)
		if err != nil {
			t.Fatal(err)
		}
		return uids
	}
	// Not yet accepted: the server's side shows with uid 0 on some kernels
	// and with the listener's uid on newer ones.
	if uids := read(); len(uids) != 1 || uids[0] != 0 && uids[0] != os.Getuid() {
		t.Fatalf("before accept: %v", uids)
	}
	accepted, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	if uids := read(); len(uids) != 1 || uids[0] != os.Getuid() {
		t.Fatalf("after accept: %v", uids)
	}
}

func TestPDNSKeyFileIsCheckedBeforeUse(t *testing.T) {
	p, calls, key := pdnsFixture(t, func() error { return nil }, func(uint16) error { return nil }, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `[]`) })
	ctx := context.Background()
	if _, err := p.Zones(ctx); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func() error{
		"group-readable": func() error { return os.Chmod(key, 0o640) },
		"short":          func() error { return os.WriteFile(key, []byte("short\n"), 0o600) },
		"not one line":   func() error { return os.WriteFile(key, []byte(testPDNSKey+"\nmore\n"), 0o600) },
		"a link": func() error {
			target := key + ".real"
			if err := os.WriteFile(target, []byte(testPDNSKey+"\n"), 0o600); err != nil {
				return err
			}
			if err := os.Remove(key); err != nil {
				return err
			}
			return os.Symlink(target, key)
		},
	} {
		if err := spoil(); err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		if _, err := p.Zones(ctx); !errors.Is(err, ErrUnavailable) || calls.Load() != before {
			t.Fatalf("%s: %v", name, err)
		}
		os.Remove(key)
		if err := os.WriteFile(key, []byte(testPDNSKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wrongOwner := *p
	wrongOwner.keyUID = uint32(os.Getuid()) + 1
	if _, err := wrongOwner.Zones(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	os.Remove(key)
	if _, err := p.Zones(ctx); !errors.Is(err, ErrDNSOff) {
		t.Fatal(err)
	}
}

// The broker reaches the API the installer sets up: the address and key
// path must be install.sh's.
func TestPDNSConstantsMatchTheInstaller(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"PDNS_API_LISTEN": pdnsAPIAddress, "PDNS_KEY": pdnsKeyPath} {
		m := regexp.MustCompile(`(?m)^(?:readonly )?` + name + `=([^\s]+)$`).FindSubmatch(raw)
		if m == nil || strings.Trim(string(m[1]), `"'`) != want {
			t.Fatalf("%s: installer has %q, broker %q", name, m, want)
		}
	}
	if !strings.HasSuffix(pdnsAPIAddress, ":18053") || pdnsAPIPort != 18053 {
		t.Fatal("the port and the address disagree")
	}
}

// Signing is one PUT, stopping another, and the keys come from the list: the
// request for one key, which PowerDNS answers with the private key, is never
// made, and a private key in the list all the same goes nowhere.
func TestPDNSClientSignsAndReadsPublicKeysOnly(t *testing.T) {
	var asked, bodies []string
	list := `[{"active":true,"algorithm":"ECDSAP256SHA256","bits":256,"dnskey":"257 3 13 ` + strings.Fields(testKey(7).DNSKey)[3] + `","ds":["50007 13 2 ` + strings.Repeat("07", 32) + `"],"flags":257,"id":1,"keytype":"csk","published":true,"type":"Cryptokey","privatekey":"Private-key-format: v1.2\nPrivateKey: SECRETSECRET"}]`
	p, _, _ := pdnsFixture(t, func() error { return nil }, func(uint16) error { return nil }, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+strings.TrimPrefix(r.URL.Path, pdnsAPIBase))
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		switch {
		case r.Method == "PUT" && r.URL.Path == pdnsAPIBase+"/zones/fixture.test.":
			w.WriteHeader(204)
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/zones/half.test."):
			// As 5.1.8 answers when it has made the key and cannot set NSEC3.
			w.WriteHeader(422)
			io.WriteString(w, `{"error": "NSEC3PARAMs provided for zone 'half.test.' are invalid."}`)
		case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/zones/broken.test."):
			w.WriteHeader(500)
		case r.Method == "PUT":
			w.WriteHeader(404)
		case strings.HasSuffix(r.URL.Path, "/zones/fixture.test./cryptokeys"):
			io.WriteString(w, list)
		default:
			w.WriteHeader(500)
		}
	})
	ctx := context.Background()
	if err := p.SignZone(ctx, "fixture.test.", true); err != nil {
		t.Fatal(err)
	}
	if err := p.SignZone(ctx, "fixture.test.", false); err != nil {
		t.Fatal(err)
	}
	// Not one of them says that nothing was changed: the zone may be signed.
	for _, name := range []string{"other.test.", "half.test.", "broken.test."} {
		if err := p.SignZone(ctx, name, true); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	listed, err := p.Keys(ctx, "fixture.test.")
	if err != nil || len(listed) != 1 {
		t.Fatalf("%+v %v", listed, err)
	}
	keys, err := dnsSigningKeys(listed)
	if err != nil || len(keys) != 1 || keys[0].KeyTag != 50007 {
		t.Fatalf("%+v %v", keys, err)
	}
	if all := fmt.Sprintf("%+v %+v", listed, keys); strings.Contains(all, "SECRET") || strings.Contains(all, "Private") {
		t.Fatalf("a private key passed: %s", all)
	}
	if _, err := p.Keys(ctx, "other.test."); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if want := []string{"PUT /zones/fixture.test.", "PUT /zones/fixture.test.", "PUT /zones/other.test.", "PUT /zones/half.test.", "PUT /zones/half.test.", "PUT /zones/broken.test.", "PUT /zones/broken.test.", "GET /zones/fixture.test./cryptokeys", "GET /zones/other.test./cryptokeys"}; !slices.Equal(asked, want) {
		t.Fatalf("asked %q", asked)
	}
	// A signing PowerDNS stopped half way is undone: half.test. and broken.test..
	sign, stop := `{"dnssec":true,"api_rectify":true,"nsec3param":"1 0 0 -"}`, `{"dnssec":false}`
	if want := []string{sign, stop, sign, sign, stop, sign, stop, "", ""}; !slices.Equal(bodies, want) {
		t.Fatalf("sent %q", bodies)
	}
}
