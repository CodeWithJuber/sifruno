package hostaccounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// newLinuxDNS is PowerDNS's API on this server, with root's key, reached
// only while the pdns user alone listens on its port.
func newLinuxDNS() dnsSystem {
	return newPDNSHTTP(pdnsAPIAddress, pdnsKeyPath, 0, pdnsListenerOwned, pdnsPeerOwned)
}

func pdnsUID() (int, error) {
	u, err := user.Lookup("pdns")
	if err != nil {
		return 0, ErrUnavailable
	}
	owner, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, ErrUnavailable
	}
	return owner, nil
}

// pdnsListenerOwned reads the kernel's socket tables: every socket that
// listens on the API's port, on any address and either family, must be
// the pdns user's, and one must listen. A table that cannot be read
// refuses the connection.
func pdnsListenerOwned() error {
	owner, err := pdnsUID()
	if err != nil {
		return err
	}
	var uids []int
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		raw, err := os.ReadFile(table)
		if err != nil {
			return ErrUnavailable
		}
		found, err := listenerUIDs(raw, pdnsAPIPort)
		if err != nil {
			return ErrUnavailable
		}
		uids = append(uids, found...)
	}
	return apiOwned(uids, owner)
}

// pdnsPeerOwned checks the connection made, before anything is sent on
// it: the server's side must be the pdns user's. It closes the window
// between pdnsListenerOwned and the dial, in which pdns could stop and
// another user take the port. The server's side shows the listener's uid
// (newer kernels) or 0 until its process accepts it (older ones), so it
// is read again until it shows an owner; pdns never runs as root.
func pdnsPeerOwned(clientPort uint16) error {
	owner, err := pdnsUID()
	if err != nil {
		return err
	}
	for try := 0; try < 100; try++ {
		raw, err := os.ReadFile("/proc/net/tcp")
		if err != nil {
			return ErrUnavailable
		}
		uids, err := peerUIDs(raw, pdnsAPIPort, clientPort)
		if err != nil {
			return ErrUnavailable
		}
		if len(uids) > 0 && !slices.Contains(uids, 0) {
			return apiOwned(uids, owner)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return ErrUnavailable
}

// pdnsHTTP talks to PowerDNS's API. owned runs before every connection and
// refuses one unless the pdns user, and nobody else, listens on the API's
// port: any local user may listen on a port above 1024, and one that got
// there first would be handed the key. peer runs on the connection made,
// with its local port, and refuses it unless pdns accepted it. keyUID is
// the key file's required owner (root; tests their own user).
type pdnsHTTP struct {
	client  *http.Client
	address string
	keyPath string
	keyUID  uint32
}

func newPDNSHTTP(address, keyPath string, keyUID uint32, owned func() error, peer func(clientPort uint16) error) *pdnsHTTP {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &pdnsHTTP{
		address: address, keyPath: keyPath, keyUID: keyUID,
		client: &http.Client{
			Timeout: pdnsTimeout,
			Transport: &http.Transport{
				// No proxy from the environment: the key goes to loopback only.
				Proxy: nil,
				DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					if err := owned(); err != nil {
						return nil, err
					}
					conn, err := dialer.DialContext(ctx, "tcp4", address)
					if err != nil {
						return nil, err
					}
					local, ok := conn.LocalAddr().(*net.TCPAddr)
					if !ok || peer(uint16(local.Port)) != nil {
						conn.Close()
						return nil, ErrUnavailable
					}
					return conn, nil
				},
				DisableKeepAlives: true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// key reads the API key: root's regular 0600 file of one line, or
// ErrDNSOff when there is none. The key is never put in an error.
func (p *pdnsHTTP) key() (string, error) {
	info, err := os.Lstat(p.keyPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrDNSOff
	}
	if err != nil {
		return "", ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || !ok || st.Uid != p.keyUID || info.Size() > 256 {
		return "", ErrUnavailable
	}
	b, err := os.ReadFile(p.keyPath)
	if err != nil {
		return "", ErrUnavailable
	}
	key := strings.TrimSuffix(string(b), "\n")
	if len(key) < 20 || strings.ContainsFunc(key, func(c rune) bool { return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') }) {
		return "", ErrUnavailable
	}
	return key, nil
}

// do sends one request and reads its answer into out (nil: none). It
// returns PowerDNS's status; a status other than 2xx is no error here.
func (p *pdnsHTTP) do(ctx context.Context, method, path string, body, out any) (int, error) {
	key, err := p.key()
	if err != nil {
		return 0, err
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, ErrInvalid
		}
		payload = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(ctx, pdnsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+p.address+pdnsAPIBase+path, payload)
	if err != nil {
		return 0, ErrInvalid
	}
	req.Header.Set("X-API-Key", key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPDNSResponse+1))
	if err != nil || len(raw) > maxPDNSResponse {
		return 0, ErrUnavailable
	}
	if out != nil && resp.StatusCode/100 == 2 && json.Unmarshal(raw, out) != nil {
		return 0, ErrUnavailable
	}
	return resp.StatusCode, nil
}

// pdnsStatus is the error for PowerDNS's status: 422 is data it refused.
func pdnsStatus(status int, want ...int) error {
	if slices.Contains(want, status) {
		return nil
	}
	if status == 422 {
		return ErrInvalid
	}
	return ErrUnavailable
}

func (p *pdnsHTTP) Zones(ctx context.Context) ([]string, error) {
	var zones []struct {
		Name string `json:"name"`
	}
	status, err := p.do(ctx, "GET", "/zones", nil, &zones)
	if err != nil {
		return nil, err
	}
	if err = pdnsStatus(status, 200); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(zones))
	for _, z := range zones {
		names = append(names, z.Name)
	}
	return names, nil
}

func (p *pdnsHTTP) Zone(ctx context.Context, name string) (pdnsZone, bool, error) {
	var z pdnsZone
	status, err := p.do(ctx, "GET", "/zones/"+name, nil, &z)
	if err != nil {
		return pdnsZone{}, false, err
	}
	if status == 404 {
		return pdnsZone{}, false, nil
	}
	if err = pdnsStatus(status, 200); err != nil {
		return pdnsZone{}, false, err
	}
	if z.Name != name {
		return pdnsZone{}, false, ErrUnavailable
	}
	return z, true, nil
}

func (p *pdnsHTTP) CreateZone(ctx context.Context, z pdnsZone) error {
	status, err := p.do(ctx, "POST", "/zones", z, nil)
	if err != nil {
		return err
	}
	if status == 409 {
		return ErrDNSZoneTaken
	}
	return pdnsStatus(status, 201)
}

func (p *pdnsHTTP) PatchZone(ctx context.Context, name string, sets []pdnsRRSet) error {
	status, err := p.do(ctx, "PATCH", "/zones/"+name, struct {
		RRSets []pdnsRRSet `json:"rrsets"`
	}{sets}, nil)
	if err != nil {
		return err
	}
	return pdnsStatus(status, 204)
}

func (p *pdnsHTTP) DeleteZone(ctx context.Context, name string) error {
	status, err := p.do(ctx, "DELETE", "/zones/"+name, nil, nil)
	if err != nil {
		return err
	}
	return pdnsStatus(status, 204)
}

// SignZone is one request either way. api_rectify keeps the signed zone's
// proofs of absence right after each record change.
//
// PowerDNS makes the key first, then sets NSEC3 and api_rectify, and one of
// those may still fail: its 422 or 500 leaves a zone that is signed without
// them (measured on 5.1.8), whose proofs of absence go wrong with the next
// record. The key is new, so no registrar has a DS record of it: the zone is
// unsigned again. That may fail too, so 422 is no refusal here as it is
// elsewhere, and any answer but success is ErrUnavailable: not confirmed,
// read it again.
func (p *pdnsHTTP) SignZone(ctx context.Context, name string, sign bool) error {
	stop := struct {
		DNSSEC bool `json:"dnssec"`
	}{false}
	var body any = stop
	if sign {
		body = struct {
			DNSSEC     bool   `json:"dnssec"`
			APIRectify bool   `json:"api_rectify"`
			NSEC3Param string `json:"nsec3param"`
		}{true, true, dnsSigningNSEC3}
	}
	status, err := p.do(ctx, "PUT", "/zones/"+name, body, nil)
	if err != nil {
		return err
	}
	if status == 204 {
		return nil
	}
	if sign && status != 404 {
		_, _ = p.do(ctx, "PUT", "/zones/"+name, stop, nil)
	}
	return ErrUnavailable
}

func (p *pdnsHTTP) Transfer(ctx context.Context, name, kind, catalog string) error {
	status, err := p.do(ctx, "PUT", "/zones/"+name, struct {
		Kind         string   `json:"kind"`
		Catalog      string   `json:"catalog,omitempty"`
		TransferKeys []string `json:"master_tsig_key_ids"`
	}{kind, catalog, []string{dnsTransferKey}}, nil)
	if err != nil {
		return err
	}
	return pdnsStatus(status, 204)
}

// Keys reads the list, which holds no private key. The path never goes on to
// one key's number: that answer would.
func (p *pdnsHTTP) Keys(ctx context.Context, name string) ([]pdnsKey, error) {
	var keys []pdnsKey
	status, err := p.do(ctx, "GET", "/zones/"+name+"/cryptokeys", nil, &keys)
	if err != nil {
		return nil, err
	}
	if err = pdnsStatus(status, 200); err != nil {
		return nil, err
	}
	return keys, nil
}
