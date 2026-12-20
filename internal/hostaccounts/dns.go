package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// DNS zones (issue #159). With --dns the installer runs PowerDNS
// Authoritative with its HTTP API on pdnsAPIAddress and the API's key in
// pdnsKeyPath (root's, 0600). The broker is the key's only reader: the
// panel asks for one of four operations on one account's zone, whose name
// is always the account's own domain, never one the request names. A
// record set is typed (A, AAAA, CNAME, MX, TXT) and the broker writes
// PowerDNS's content strings itself. Each change is journaled in its own
// bounded bucket (who, which account, what); a zone changes no account
// record, so it is in no account's history.

const (
	// pdnsAPIAddress and pdnsKeyPath are install.sh's PDNS_API_LISTEN and
	// PDNS_KEY (a test checks they agree).
	pdnsAPIAddress = "127.0.0.1:18053"
	pdnsAPIPort    = 18053
	pdnsKeyPath    = "/etc/sifruno/pdns-api.key"
	pdnsAPIBase    = "/api/v1/servers/localhost"
	pdnsTimeout    = 15 * time.Second
	// maxPDNSResponse bounds what is read of one answer: a zone of
	// maxDNSRecordSets sets of the longest values fits.
	maxPDNSResponse = 4 << 20

	dnsMinTTL        = 60
	dnsMaxTTL        = 86400
	dnsDefaultTTL    = 3600
	maxDNSRecordSets = 500
	maxDNSValues     = 100
	// maxDNSText is a TXT value's longest text: a 4096-bit DKIM key fits.
	maxDNSText = 4000
	// maxDNSEvents bounds the journal; the oldest rows go first.
	maxDNSEvents    = 200
	recentDNSEvents = 10
)

// dnsTypes are the record types a request may set. Every other type a
// zone holds (SOA, NS) is shown but kept as the broker wrote it.
var dnsTypes = []string{"A", "AAAA", "CNAME", "MX", "TXT"}

// DNSRecordSet is every record of one name and type. Name is relative to
// the zone: "@" is the domain itself, "www", "_dmarc", "*". Values are in
// the form a person types: an address, a host name without its final dot,
// "10 mail.example.com" for MX, and a TXT record's text without quotes.
type DNSRecordSet struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	TTL    uint32   `json:"ttl"`
	Values []string `json:"values"`
}

// DNSZone is an account's zone. Available is false when this server has no
// DNS hosting (installed without --dns); Hosted says whether PowerDNS has a
// zone for the domain. Serial is the zone's SOA serial, which a change must
// name (DNSRecordsInput). Recent is the account's newest journal rows,
// oldest first.
type DNSZone struct {
	Available  bool           `json:"available"`
	Domain     string         `json:"domain"`
	Hosted     bool           `json:"hosted"`
	Serial     uint32         `json:"serial,omitempty"`
	RecordSets []DNSRecordSet `json:"record_sets"`
	Recent     []DNSEvent     `json:"recent"`
}

// EnableDNSInput makes the account's zone: the server's two name servers
// and the public IPv4 address its websites are served on, which the
// domain and its www name point at.
type EnableDNSInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Nameservers      []string `json:"nameservers"`
	Address          string   `json:"address"`
}

// DNSRecordsInput replaces one record set, or with no values removes it.
// The serial is the one the caller saw: a zone changed since is a
// conflict, so two people editing never overwrite each other unseen.
type DNSRecordsInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedSerial   uint32   `json:"expected_serial"`
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	TTL              uint32   `json:"ttl,omitempty"`
	Values           []string `json:"values,omitempty"`
}

// DisableDNSInput removes the account's zone with every record in it.
type DisableDNSInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial"`
}

// DNSEvent is one journal row: "enabled", "set" (the values after the
// change; none when the set was removed) or "disabled".
type DNSEvent struct {
	Sequence   uint64    `json:"sequence"`
	AccountID  string    `json:"account_id"`
	Domain     string    `json:"domain"`
	Action     string    `json:"action"`
	Name       string    `json:"name,omitempty"`
	Type       string    `json:"type,omitempty"`
	Values     []string  `json:"values,omitempty"`
	Actor      string    `json:"actor"`
	RecordedAt time.Time `json:"recorded_at"`
}

// ErrDNSOff: this server has no DNS hosting (no PowerDNS API key).
var ErrDNSOff = errors.New("DNS hosting is not installed")

// ErrDNSZoneTaken refuses a zone that PowerDNS already has, or one inside
// or around a zone it has or another account's domain: one account's zone
// never answers for another's names.
var ErrDNSZoneTaken = fmt.Errorf("%w: the zone or one around or inside it is taken", ErrConflict)

// ErrDNSNameTaken refuses a CNAME beside other records of its name, or
// another record beside a CNAME: DNS allows a CNAME alone at its name.
var ErrDNSNameTaken = fmt.Errorf("%w: a CNAME shares its name with nothing", ErrConflict)

// DNSService reads and changes account zones.
type DNSService interface {
	DNSZone(ctx context.Context, id string) (DNSZone, error)
	EnableDNS(ctx context.Context, id string, in EnableDNSInput, actor string) (DNSZone, error)
	SetDNSRecords(ctx context.Context, id string, in DNSRecordsInput, actor string) (DNSZone, error)
	DisableDNS(ctx context.Context, id string, in DisableDNSInput, actor string) (DNSZone, error)
}

// ---- PowerDNS's side ----------------------------------------------------

// pdnsZone and pdnsRRSet are PowerDNS's JSON (http-api/zone.html).
type pdnsZone struct {
	Name        string      `json:"name"`
	Kind        string      `json:"kind,omitempty"`
	Serial      uint32      `json:"serial,omitempty"`
	SOAEditAPI  string      `json:"soa_edit_api,omitempty"`
	Nameservers []string    `json:"nameservers"`
	RRSets      []pdnsRRSet `json:"rrsets"`
}

type pdnsRRSet struct {
	Name       string       `json:"name"`
	Type       string       `json:"type"`
	TTL        uint32       `json:"ttl,omitempty"`
	ChangeType string       `json:"changetype,omitempty"`
	Records    []pdnsRecord `json:"records"`
}

type pdnsRecord struct {
	Content  string `json:"content"`
	Disabled bool   `json:"disabled"`
}

// dnsSystem is PowerDNS's API; tests use a fake. Every call answers
// ErrDNSOff when the key file is not there.
type dnsSystem interface {
	// Zones lists every zone PowerDNS has, by absolute name.
	Zones(ctx context.Context) ([]string, error)
	// Zone reads one zone; false when PowerDNS has none of that name.
	Zone(ctx context.Context, name string) (pdnsZone, bool, error)
	// CreateZone answers ErrConflict when the zone is there already.
	CreateZone(ctx context.Context, z pdnsZone) error
	PatchZone(ctx context.Context, name string, sets []pdnsRRSet) error
	DeleteZone(ctx context.Context, name string) error
}

// listenerUIDs reads /proc/net/tcp or tcp6 and gives the owner of every
// socket listening on port, on any address.
func listenerUIDs(table []byte, port uint16) ([]int, error) {
	lines := strings.Split(strings.TrimSpace(string(table)), "\n")
	if len(lines) == 0 || !strings.Contains(lines[0], "local_address") {
		return nil, ErrUnavailable
	}
	want := fmt.Sprintf(":%04X", port)
	var uids []int
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) < 8 {
			return nil, ErrUnavailable
		}
		// f[1] is ADDRESS:PORT in hex, f[3] the state (0A: listen), f[7] the uid.
		if f[3] != "0A" || !strings.HasSuffix(f[1], want) {
			continue
		}
		uid, err := strconv.Atoi(f[7])
		if err != nil || uid < 0 {
			return nil, ErrUnavailable
		}
		uids = append(uids, uid)
	}
	return uids, nil
}

// apiOwned says whether the listeners on the API's port are all owner's,
// and there is one.
func apiOwned(uids []int, owner int) error {
	if len(uids) == 0 {
		return ErrUnavailable
	}
	for _, uid := range uids {
		if uid != owner {
			return ErrUnavailable
		}
	}
	return nil
}

// ---- Names and values ---------------------------------------------------

// validDNSLabel checks one label of a record name or a host: letters,
// digits, hyphens and the underscores of _dmarc and DKIM's _domainkey.
func validDNSLabel(l string) bool {
	if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for _, c := range l {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// dnsAbsolute is a record name relative to domain as PowerDNS names it,
// "www" -> "www.example.com."; false for a name that is not one.
func dnsAbsolute(name, domain string) (string, bool) {
	if name == "@" {
		return domain + ".", true
	}
	labels := strings.Split(name, ".")
	for i, l := range labels {
		if !(validDNSLabel(l) || i == 0 && l == "*") {
			return "", false
		}
	}
	abs := name + "." + domain + "."
	return abs, len(abs) <= 254
}

// dnsRelative is dnsAbsolute's reverse; false for a name outside the zone.
func dnsRelative(abs, domain string) (string, bool) {
	if abs == domain+"." {
		return "@", true
	}
	name, ok := strings.CutSuffix(abs, "."+domain+".")
	return name, ok && name != ""
}

// validDNSHost checks a host name a record points at: two labels or more.
func validDNSHost(h string) bool {
	labels := strings.Split(h, ".")
	if len(h) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !validDNSLabel(l) {
			return false
		}
	}
	return true
}

// dnsContent is a value as PowerDNS stores it; false for one that is not
// a value of that type.
func dnsContent(typ, value string) (string, bool) {
	switch typ {
	case "A", "AAAA":
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.String() != value || ip.Zone() != "" || ip.Is4() != (typ == "A") || ip.Is4In6() {
			return "", false
		}
		return value, true
	case "CNAME":
		return value + ".", validDNSHost(value)
	case "MX":
		prio, host, ok := strings.Cut(value, " ")
		n, err := strconv.Atoi(prio)
		if !ok || err != nil || n < 0 || n > 65535 || strconv.Itoa(n) != prio || !validDNSHost(host) {
			return "", false
		}
		return prio + " " + host + ".", true
	case "TXT":
		return dnsTXTContent(value)
	}
	return "", false
}

// dnsTXTContent quotes TXT text in strings of 255 bytes or fewer, with "
// and \ escaped. The text is printable ASCII, as SPF, DMARC, DKIM and
// verification records are.
func dnsTXTContent(text string) (string, bool) {
	if text == "" || len(text) > maxDNSText {
		return "", false
	}
	for i := 0; i < len(text); i++ {
		if text[i] < 0x20 || text[i] > 0x7e {
			return "", false
		}
	}
	var parts []string
	for rest := text; rest != ""; {
		n := min(len(rest), 255)
		part := rest[:n]
		rest = rest[n:]
		part = strings.ReplaceAll(part, `\`, `\\`)
		parts = append(parts, `"`+strings.ReplaceAll(part, `"`, `\"`)+`"`)
	}
	return strings.Join(parts, " "), true
}

// dnsTXTText is dnsTXTContent's reverse: the quoted strings joined, with
// \" and \\ and \DDD read; false for content in another form.
func dnsTXTText(content string) (string, bool) {
	var b strings.Builder
	quoted := 0
	for i := 0; i < len(content); {
		if content[i] == ' ' && quoted > 0 {
			i++
			continue
		}
		if content[i] != '"' {
			return "", false
		}
		quoted++
		for i++; ; i++ {
			if i >= len(content) {
				return "", false
			}
			c := content[i]
			if c == '"' {
				i++
				break
			}
			if c == '\\' {
				if i+3 < len(content) && isDigits(content[i+1:i+4]) {
					n, _ := strconv.Atoi(content[i+1 : i+4])
					if n > 255 {
						return "", false
					}
					b.WriteByte(byte(n))
					i += 3
					continue
				}
				if i+1 >= len(content) {
					return "", false
				}
				i++
				c = content[i]
			}
			b.WriteByte(c)
		}
	}
	return b.String(), true
}

func isDigits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(c rune) bool { return c < '0' || c > '9' })
}

// dnsValue is how a stored value is shown: dnsContent's reverse for the
// types a request sets, a host without its final dot for NS, and the
// content as it is for the rest.
func dnsValue(typ, content string) string {
	switch typ {
	case "CNAME", "NS", "MX":
		return strings.TrimSuffix(content, ".")
	case "TXT":
		if text, ok := dnsTXTText(content); ok {
			return text
		}
	}
	return content
}

// dnsRecordSets turns a zone's sets into the typed form, sorted by name
// and type; disabled records are left out.
func dnsRecordSets(z pdnsZone, domain string) []DNSRecordSet {
	out := []DNSRecordSet{}
	for _, set := range z.RRSets {
		name, ok := dnsRelative(set.Name, domain)
		if !ok {
			continue
		}
		values := []string{}
		for _, r := range set.Records {
			if !r.Disabled {
				values = append(values, dnsValue(set.Type, r.Content))
			}
		}
		if len(values) > 0 {
			out = append(out, DNSRecordSet{Name: name, Type: set.Type, TTL: set.TTL, Values: values})
		}
	}
	slices.SortFunc(out, func(a, b DNSRecordSet) int {
		return strings.Compare(a.Name+" "+a.Type, b.Name+" "+b.Type)
	})
	return out
}

// validEnableDNS checks the zone's start: two different name servers and a
// public IPv4 address (not loopback, private or link-local: the panel's
// --dns-ip is 127.0.0.1 until the admin sets it).
func validEnableDNS(in EnableDNSInput, actor string) bool {
	if in.ExpectedRevision == 0 || !validText(actor, 120) || len(in.Nameservers) != 2 || in.Nameservers[0] == in.Nameservers[1] {
		return false
	}
	for _, ns := range in.Nameservers {
		if !validDNSHost(ns) {
			return false
		}
	}
	ip, err := netip.ParseAddr(in.Address)
	return err == nil && ip.Is4() && ip.String() == in.Address && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

// dnsRecordsChange checks a change and gives PowerDNS's set for it.
func dnsRecordsChange(in DNSRecordsInput, actor, domain string) (pdnsRRSet, bool) {
	abs, ok := dnsAbsolute(in.Name, domain)
	if !ok || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) || !slices.Contains(dnsTypes, in.Type) {
		return pdnsRRSet{}, false
	}
	set := pdnsRRSet{Name: abs, Type: in.Type, ChangeType: "DELETE", Records: []pdnsRecord{}}
	if len(in.Values) == 0 {
		return set, in.TTL == 0
	}
	if in.TTL < dnsMinTTL || in.TTL > dnsMaxTTL || len(in.Values) > maxDNSValues ||
		in.Type == "CNAME" && (in.Name == "@" || len(in.Values) != 1) {
		return pdnsRRSet{}, false
	}
	set.ChangeType, set.TTL = "REPLACE", in.TTL
	seen := map[string]bool{}
	for _, v := range in.Values {
		content, ok := dnsContent(in.Type, v)
		if !ok || seen[content] {
			return pdnsRRSet{}, false
		}
		seen[content] = true
		set.Records = append(set.Records, pdnsRecord{Content: content})
	}
	return set, true
}

// dnsNameConflict says whether set may not stand in z beside the sets of
// its name: a CNAME stands alone.
func dnsNameConflict(z pdnsZone, set pdnsRRSet) bool {
	if set.ChangeType == "DELETE" {
		return false
	}
	for _, other := range z.RRSets {
		if other.Name == set.Name && other.Type != set.Type && (set.Type == "CNAME" || other.Type == "CNAME") {
			return true
		}
	}
	return false
}

// dnsNewZone is a new zone: its SOA (the first name server, hostmaster at
// the domain, serial set by PowerDNS), NS, and A for the domain and www.
func dnsNewZone(domain string, in EnableDNSInput) pdnsZone {
	zone := domain + "."
	ns1, ns2 := in.Nameservers[0]+".", in.Nameservers[1]+"."
	set := func(name, typ string, contents ...string) pdnsRRSet {
		s := pdnsRRSet{Name: name, Type: typ, TTL: dnsDefaultTTL, ChangeType: "REPLACE"}
		for _, c := range contents {
			s.Records = append(s.Records, pdnsRecord{Content: c})
		}
		return s
	}
	return pdnsZone{
		Name: zone, Kind: "Native", SOAEditAPI: "DEFAULT", Nameservers: []string{},
		RRSets: []pdnsRRSet{
			set(zone, "SOA", ns1+" hostmaster."+zone+" 0 10800 3600 604800 3600"),
			set(zone, "NS", ns1, ns2),
			set(zone, "A", in.Address),
			set("www."+zone, "A", in.Address),
		},
	}
}

// dnsZoneTaken says whether zone is, or is inside or around, a zone
// PowerDNS has, or holds another account's domain.
func dnsZoneTaken(zone string, hosted []string, domain, accountID string, items []record) bool {
	for _, z := range hosted {
		if z == zone || strings.HasSuffix(z, "."+zone) || strings.HasSuffix(zone, "."+z) {
			return true
		}
	}
	for _, r := range items {
		if r.Account.ID != accountID && (r.Account.Domain == domain || strings.HasSuffix(r.Account.Domain, "."+domain)) {
			return true
		}
	}
	return false
}

// ---- The store's operations ---------------------------------------------

// dnsAccount finds the account under the lock: for a change, one whose
// revision is the caller's (and active, when active is set), with every
// account settled; and every account, for the zone check.
func (s *store) dnsAccount(ctx context.Context, id string, revision uint64, change, active bool) (record, []record, error) {
	if !idPattern.MatchString(id) {
		return record{}, nil, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var items []record
	var err error
	if change {
		items, err = s.mutationReady(ctx)
	} else if s.healthy() != nil {
		err = ErrUnavailable
	} else {
		items, err = s.records()
	}
	if err != nil {
		return record{}, nil, err
	}
	for _, r := range items {
		if r.Account.ID != id {
			continue
		}
		if change && (r.Account.Revision != revision || active && r.Account.State != "active") {
			return record{}, nil, ErrConflict
		}
		return r, items, nil
	}
	return record{}, nil, ErrNotFound
}

func (s *store) dnsZone(ctx context.Context, id string) (DNSZone, error) {
	if ctx == nil {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return DNSZone{}, err
	}
	return s.readDNSZone(ctx, r)
}

// readDNSZone reads the account's zone and its journal rows.
func (s *store) readDNSZone(ctx context.Context, r record) (DNSZone, error) {
	domain := r.Account.Domain
	out := DNSZone{Domain: domain, RecordSets: []DNSRecordSet{}, Recent: []DNSEvent{}}
	events, err := s.dnsEvents(r.Account.ID)
	if err != nil {
		return DNSZone{}, err
	}
	out.Recent = events
	z, hosted, err := s.dns.Zone(ctx, domain+".")
	if errors.Is(err, ErrDNSOff) {
		return out, nil
	}
	if err != nil {
		return DNSZone{}, ErrUnavailable
	}
	out.Available, out.Hosted = true, hosted
	if hosted {
		out.Serial, out.RecordSets = z.Serial, dnsRecordSets(z, domain)
	}
	return out, nil
}

// enableDNS makes the account's zone. One zone change runs at a time
// (dnsMu), so the checks hold until PowerDNS has the zone.
func (s *store) enableDNS(ctx context.Context, id string, in EnableDNSInput, actor string) (DNSZone, error) {
	if ctx == nil || !validEnableDNS(in, actor) {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	r, items, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, true)
	if err != nil {
		return DNSZone{}, err
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	hosted, err := s.dns.Zones(work)
	if err != nil {
		return DNSZone{}, dnsError(err)
	}
	if dnsZoneTaken(domain+".", hosted, domain, id, items) {
		return DNSZone{}, ErrDNSZoneTaken
	}
	if err = s.dns.CreateZone(work, dnsNewZone(domain, in)); err != nil {
		return DNSZone{}, dnsError(err)
	}
	if err = s.appendDNSEvent(DNSEvent{AccountID: id, Domain: domain, Action: "enabled", Actor: actor}); err != nil {
		return DNSZone{}, ErrUnavailable
	}
	return s.readDNSZone(work, r)
}

// setDNSRecords replaces or removes one record set, when the zone's
// serial is still the caller's.
func (s *store) setDNSRecords(ctx context.Context, id string, in DNSRecordsInput, actor string) (DNSZone, error) {
	if ctx == nil {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, true)
	if err != nil {
		return DNSZone{}, err
	}
	domain := r.Account.Domain
	set, ok := dnsRecordsChange(in, actor, domain)
	if !ok {
		return DNSZone{}, ErrInvalid
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	z, err := s.hostedZone(work, domain, in.ExpectedSerial)
	if err != nil {
		return DNSZone{}, err
	}
	if dnsNameConflict(z, set) {
		return DNSZone{}, ErrDNSNameTaken
	}
	if set.ChangeType == "REPLACE" && len(z.RRSets) >= maxDNSRecordSets &&
		!slices.ContainsFunc(z.RRSets, func(o pdnsRRSet) bool { return o.Name == set.Name && o.Type == set.Type }) {
		return DNSZone{}, ErrInvalid
	}
	if err = s.dns.PatchZone(work, domain+".", []pdnsRRSet{set}); err != nil {
		return DNSZone{}, dnsError(err)
	}
	values := slices.Clone(in.Values)
	if err = s.appendDNSEvent(DNSEvent{AccountID: id, Domain: domain, Action: "set", Name: in.Name, Type: in.Type, Values: values, Actor: actor}); err != nil {
		return DNSZone{}, ErrUnavailable
	}
	return s.readDNSZone(work, r)
}

// disableDNS removes the account's zone. A suspended account's may go
// too: removing answers for a domain never serves anything.
func (s *store) disableDNS(ctx context.Context, id string, in DisableDNSInput, actor string) (DNSZone, error) {
	if ctx == nil || in.ExpectedRevision == 0 || in.ExpectedSerial == 0 || !validText(actor, 120) {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	r, _, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, false)
	if err != nil {
		return DNSZone{}, err
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	if _, err = s.hostedZone(work, domain, in.ExpectedSerial); err != nil {
		return DNSZone{}, err
	}
	if err = s.dns.DeleteZone(work, domain+"."); err != nil {
		return DNSZone{}, dnsError(err)
	}
	if err = s.appendDNSEvent(DNSEvent{AccountID: id, Domain: domain, Action: "disabled", Actor: actor}); err != nil {
		return DNSZone{}, ErrUnavailable
	}
	return s.readDNSZone(work, r)
}

// hostedZone reads the account's zone for a change: one PowerDNS has
// (ErrNotFound otherwise) whose serial is the caller's (ErrConflict).
func (s *store) hostedZone(ctx context.Context, domain string, serial uint32) (pdnsZone, error) {
	z, hosted, err := s.dns.Zone(ctx, domain+".")
	if err != nil {
		return pdnsZone{}, dnsError(err)
	}
	if !hosted {
		return pdnsZone{}, ErrNotFound
	}
	if z.Serial != serial {
		return pdnsZone{}, ErrConflict
	}
	return z, nil
}

// dnsError keeps the errors a caller acts on and makes the rest
// ErrUnavailable.
func dnsError(err error) error {
	for _, known := range []error{ErrDNSOff, ErrDNSZoneTaken, ErrInvalid} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrUnavailable
}

// ---- The journal ----------------------------------------------------------

var dnsBucket = []byte("hostbroker-dns-v1")

func (e DNSEvent) valid() bool {
	if e.Sequence == 0 || !idPattern.MatchString(e.AccountID) || !validDomain(e.Domain) || !validText(e.Actor, 120) || e.RecordedAt.IsZero() {
		return false
	}
	switch e.Action {
	case "enabled", "disabled":
		return e.Name == "" && e.Type == "" && e.Values == nil
	case "set":
		_, ok := dnsAbsolute(e.Name, e.Domain)
		return ok && slices.Contains(dnsTypes, e.Type) && len(e.Values) <= maxDNSValues
	}
	return false
}

// dnsEvents is the account's newest recentDNSEvents journal rows, oldest
// first. A row that does not read back as one the broker wrote is
// ErrUnavailable. Rows are keyed as the update journal's are (phpKey).
func (s *store) dnsEvents(accountID string) ([]DNSEvent, error) {
	out := []DNSEvent{}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(dnsBucket)
		if b == nil {
			return nil
		}
		n := 0
		return b.ForEach(func(k, v []byte) error {
			var e DNSEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if n++; n > maxDNSEvents+1 || d.Decode(&e) != nil || !e.valid() || !bytes.Equal(k, phpKey(e.Sequence)) {
				return ErrUnavailable
			}
			if e.AccountID == accountID {
				out = append(out, e)
			}
			return nil
		})
	})
	if len(out) > recentDNSEvents {
		out = out[len(out)-recentDNSEvents:]
	}
	return out, err
}

// appendDNSEvent journals one row after the newest, and drops the oldest
// rows past maxDNSEvents, in one transaction.
func (s *store) appendDNSEvent(e DNSEvent) error {
	e.RecordedAt = time.Now().UTC()
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(dnsBucket)
		if err != nil {
			return err
		}
		e.Sequence = 1
		if k, _ := b.Cursor().Last(); k != nil {
			if len(k) != 8 {
				return ErrUnavailable
			}
			e.Sequence = binary.BigEndian.Uint64(k) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err = b.Put(phpKey(e.Sequence), raw); err != nil {
			return err
		}
		var keys [][]byte
		c := b.Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			keys = append(keys, slices.Clone(k))
		}
		for len(keys) > maxDNSEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}
