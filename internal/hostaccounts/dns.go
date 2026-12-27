package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// panel asks for one of seven operations on one account's zone, whose name
// is always the account's own domain, never one the request names. A
// record set is typed (A, AAAA, CNAME, MX, TXT) and the broker writes
// PowerDNS's content strings itself; signing the zone and stopping are in
// dnssec.go. Each change is journaled in its own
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
	// maxDNSPanelHosts bounds the panel's own names in a request: the 16
	// sites the broker serves for them (olsweb.MaxDomainsPerSite), each
	// also with its www name.
	maxDNSPanelHosts = 32
	// maxDNSText is a TXT value's longest text: a 4096-bit DKIM key fits.
	maxDNSText = 4000
	// maxDNSSetBytes bounds one record set as a DNS answer carries it
	// (dnsSetBytes). An answer holds the whole set in at most 65,535 bytes,
	// and one far smaller already needs TCP; four TXT values of maxDNSText
	// fit.
	maxDNSSetBytes = 16 << 10
	// maxDNSRecordsRequestBytes fits a set of maxDNSSetBytes as JSON, where
	// encoding/json writes <, > and & in six bytes, with its keys and actor.
	maxDNSRecordsRequestBytes = 128 << 10
	// maxDNSZoneJSON bounds one zone's record sets as the broker answers
	// them (encodeDNS), so a zone always reads back whole.
	maxDNSZoneJSON = 512 << 10
	// dnsResponseBytes is the client's bound on one answer: a full zone and
	// recentDNSEvents rows, each at most twice maxDNSSetBytes and its keys
	// (encodeDNS escapes only quotes, backslashes and control characters).
	dnsResponseBytes = 1 << 20
	// maxDNSEvents bounds each account's journal; its oldest rows go first.
	maxDNSEvents    = 50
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
// oldest first. Unanswered says that PowerDNS did not answer a read, and
// that Hosted is false by the journal alone: the account never had a zone
// here, or its zone was turned off. Signed says that PowerDNS signs the zone
// (DNSSEC), and Keys are the keys a DS record at the registrar may name.
type DNSZone struct {
	Available  bool           `json:"available"`
	Domain     string         `json:"domain"`
	Hosted     bool           `json:"hosted"`
	Serial     uint32         `json:"serial,omitempty"`
	RecordSets []DNSRecordSet `json:"record_sets"`
	Recent     []DNSEvent     `json:"recent"`
	Unanswered bool           `json:"unanswered,omitempty"`
	Signed     bool           `json:"signed,omitempty"`
	Keys       []DNSKey       `json:"keys,omitempty"`
}

// EnableDNSInput makes the account's zone: the server's two name servers,
// the public IPv4 address its websites are served on, and the panel's own
// host names (--panel-host) that lie in the zone. Every name that already
// works on this server points at the address from the start (dnsStartNames).
type EnableDNSInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	Nameservers      []string `json:"nameservers"`
	Address          string   `json:"address"`
	PanelHosts       []string `json:"panel_hosts,omitempty"`
}

// DNSRecordsInput replaces one record set, or with no values removes it.
// The serial is the one the caller saw: a zone changed since is a
// conflict, so two people editing never overwrite each other unseen.
// Customer says the change is a customer's, or an admin's viewing as one:
// the names the host keeps are then refused (DNSKept). With it, and only
// with it, go the panel's own names (--panel-host) and the name servers it
// is set to (--dns-ns1 and --dns-ns2) that lie in the zone, whether or not
// the zone names those, and Address, the server's public IPv4 address
// (--dns-ip): the one address a customer may give a domain of its website
// that has none.
type DNSRecordsInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedSerial   uint32   `json:"expected_serial"`
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	TTL              uint32   `json:"ttl,omitempty"`
	Values           []string `json:"values,omitempty"`
	Customer         bool     `json:"customer,omitempty"`
	PanelHosts       []string `json:"panel_hosts,omitempty"`
	Nameservers      []string `json:"nameservers,omitempty"`
	Address          string   `json:"address,omitempty"`
}

// DNSNameserversInput makes the zone name the server's two name servers as
// a new zone would: its NS set, its SOA's first name server, and the
// address of a name server inside the zone that has no A record. Nothing
// else in the zone changes.
type DNSNameserversInput struct {
	ExpectedRevision uint64   `json:"expected_revision"`
	ExpectedSerial   uint32   `json:"expected_serial"`
	Nameservers      []string `json:"nameservers"`
	Address          string   `json:"address"`
}

// DisableDNSInput removes the account's zone with every record in it.
type DisableDNSInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial"`
}

// DNSEvent is one journal row, written before PowerDNS is asked:
// "enabled", "set" (the values after the change; none when the set was
// removed), "nameservers" (the values are the two name servers), "signed",
// "unsigned" or "disabled"; and "failed" after one PowerDNS did not confirm, naming the
// set when it was a "set".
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

// ErrDNSNameKept refuses a customer's change to a record the host keeps
// (DNSKept).
var ErrDNSNameKept = fmt.Errorf("%w: the host keeps this record", ErrConflict)

// ErrDNSSetTooLarge refuses a record set whose values together are larger
// than maxDNSSetBytes. It is an invalid input too: errors.Is(err,
// ErrInvalid) holds.
var ErrDNSSetTooLarge = fmt.Errorf("%w: the record set is larger than one DNS answer should carry", ErrInvalid)

// ErrDNSZoneHosted refuses to delete an account whose zone PowerDNS still
// has: the zone would outlive its account and keep answering for the
// domain. Removing the zone first (disableDNS) lets the delete go ahead.
var ErrDNSZoneHosted = fmt.Errorf("%w: the account's DNS zone is still hosted", ErrConflict)

// ErrDNSUnchecked refuses to delete an account when PowerDNS did not say
// whether it still has the account's zone.
var ErrDNSUnchecked = fmt.Errorf("%w: PowerDNS did not say whether the account's zone is hosted", ErrUnavailable)

// DNSService reads and changes account zones.
type DNSService interface {
	DNSZone(ctx context.Context, id string) (DNSZone, error)
	EnableDNS(ctx context.Context, id string, in EnableDNSInput, actor string) (DNSZone, error)
	SetDNSRecords(ctx context.Context, id string, in DNSRecordsInput, actor string) (DNSZone, error)
	SetDNSNameservers(ctx context.Context, id string, in DNSNameserversInput, actor string) (DNSZone, error)
	SignDNS(ctx context.Context, id string, in SignDNSInput, actor string) (DNSZone, error)
	UnsignDNS(ctx context.Context, id string, in UnsignDNSInput, actor string) (DNSZone, error)
	DisableDNS(ctx context.Context, id string, in DisableDNSInput, actor string) (DNSZone, error)
}

// ---- PowerDNS's side ----------------------------------------------------

// pdnsZone and pdnsRRSet are PowerDNS's JSON (http-api/zone.html). DNSSEC
// says that the zone has a key that signs; it is read, never sent.
type pdnsZone struct {
	Name        string      `json:"name"`
	Kind        string      `json:"kind,omitempty"`
	Serial      uint32      `json:"serial,omitempty"`
	SOAEditAPI  string      `json:"soa_edit_api,omitempty"`
	DNSSEC      bool        `json:"dnssec,omitempty"`
	Nameservers []string    `json:"nameservers"`
	RRSets      []pdnsRRSet `json:"rrsets"`
	// Catalog and TransferKeys (TSIG-ALLOW-AXFR) are set only with a second
	// name server (dns_second.go).
	Catalog      string   `json:"catalog,omitempty"`
	TransferKeys []string `json:"master_tsig_key_ids,omitempty"`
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
	// SignZone signs the zone with a key PowerDNS makes, or stops and
	// deletes its keys.
	SignZone(ctx context.Context, name string, sign bool) error
	// Transfer sets a zone's kind, the catalog it is listed in ("" leaves
	// that as it is) and the one key a transfer of it takes. No record
	// changes.
	Transfer(ctx context.Context, name, kind, catalog string) error
	// Keys lists the zone's keys, public parts only.
	Keys(ctx context.Context, name string) ([]pdnsKey, error)
}

// tcpRow is one socket of /proc/net/tcp or tcp6: its local and remote
// ports, its state (0A listen, 01 established) and its owner.
type tcpRow struct {
	local, remote uint16
	state         string
	uid           int
}

// tcpRows reads a kernel socket table; anything not in its form is
// ErrUnavailable.
func tcpRows(table []byte) ([]tcpRow, error) {
	lines := strings.Split(strings.TrimSpace(string(table)), "\n")
	if len(lines) == 0 || !strings.Contains(lines[0], "local_address") {
		return nil, ErrUnavailable
	}
	var rows []tcpRow
	for _, line := range lines[1:] {
		// f[1] and f[2] are ADDRESS:PORT in hex, f[3] the state, f[7] the uid.
		f := strings.Fields(line)
		if len(f) < 8 {
			return nil, ErrUnavailable
		}
		local, okLocal := hexPort(f[1])
		remote, okRemote := hexPort(f[2])
		uid, err := strconv.Atoi(f[7])
		if !okLocal || !okRemote || err != nil || uid < 0 {
			return nil, ErrUnavailable
		}
		rows = append(rows, tcpRow{local: local, remote: remote, state: f[3], uid: uid})
	}
	return rows, nil
}

func hexPort(address string) (uint16, bool) {
	i := strings.LastIndexByte(address, ':')
	if i < 0 || len(address)-i-1 != 4 {
		return 0, false
	}
	port, err := strconv.ParseUint(address[i+1:], 16, 16)
	return uint16(port), err == nil
}

// listenerUIDs gives the owner of every socket listening on port, on any
// address.
func listenerUIDs(table []byte, port uint16) ([]int, error) {
	rows, err := tcpRows(table)
	if err != nil {
		return nil, err
	}
	var uids []int
	for _, r := range rows {
		if r.state == "0A" && r.local == port {
			uids = append(uids, r.uid)
		}
	}
	return uids, nil
}

// peerUIDs gives the owner of the server's side of a connection from
// clientPort to serverPort: the socket the listener accepted, owned as the
// listener was.
func peerUIDs(table []byte, serverPort, clientPort uint16) ([]int, error) {
	rows, err := tcpRows(table)
	if err != nil {
		return nil, err
	}
	var uids []int
	for _, r := range rows {
		if r.state == "01" && r.local == serverPort && r.remote == clientPort {
			uids = append(uids, r.uid)
		}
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
	if len(h) > 253 || len(labels) < 2 || isDigits(labels[len(labels)-1]) {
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

// validEnableDNS checks the zone's start: two different name servers, a
// public IPv4 address (not loopback, private or link-local: the panel's
// --dns-ip is 127.0.0.1 until the admin sets it) and the panel's own names.
// Whether those lie in the zone is checked once its domain is known
// (dnsPanelHostsIn).
func validEnableDNS(in EnableDNSInput, actor string) bool {
	return in.ExpectedRevision != 0 && validText(actor, 120) && validDNSNameservers(in.Nameservers) && ValidDNSZoneAddress(in.Address) && validDNSPanelHosts(in.PanelHosts)
}

// validDNSNameserversInput checks a zone's name servers as validEnableDNS
// does a new one's.
func validDNSNameserversInput(in DNSNameserversInput, actor string) bool {
	return in.ExpectedRevision != 0 && in.ExpectedSerial != 0 && validText(actor, 120) && validDNSNameservers(in.Nameservers) && ValidDNSZoneAddress(in.Address)
}

// validDNSNameservers is a zone's two different name servers.
func validDNSNameservers(names []string) bool {
	return len(names) == 2 && names[0] != names[1] && ValidDNSNameserver(names[0]) && ValidDNSNameserver(names[1])
}

// validDNSPanelHosts checks the panel's own names in a request: at most
// maxDNSPanelHosts host names, each once.
func validDNSPanelHosts(hosts []string) bool {
	if len(hosts) > maxDNSPanelHosts {
		return false
	}
	for i, h := range hosts {
		if !validDNSHost(h) || slices.Contains(hosts[:i], h) {
			return false
		}
	}
	return true
}

// validDNSRecordsCustomer checks who a record change is for: the server's
// own names and address are well formed, and come only with a customer's
// change.
func validDNSRecordsCustomer(in DNSRecordsInput) bool {
	if !in.Customer {
		return len(in.PanelHosts) == 0 && len(in.Nameservers) == 0 && in.Address == ""
	}
	return validDNSPanelHosts(in.PanelHosts) && len(in.Nameservers) <= 2 && validDNSPanelHosts(in.Nameservers) &&
		(in.Address == "" || ValidDNSZoneAddress(in.Address))
}

// dnsPanelHostsIn is whether every one of the panel's names in a request is
// the zone's domain or inside it, as the panel sends them.
func dnsPanelHostsIn(hosts []string, domain string) bool {
	return !slices.ContainsFunc(hosts, func(h string) bool { return !dnsUnder(h, domain) })
}

// ValidDNSNameserver is whether EnableDNS takes h as one of the zone's name
// servers. The panel asks it before it offers to turn DNS hosting on.
func ValidDNSNameserver(h string) bool { return validDNSHost(h) }

// ValidDNSZoneAddress is whether EnableDNS takes address for the zone's A
// records: a public IPv4 address written as Go writes it.
func ValidDNSZoneAddress(address string) bool {
	ip, err := netip.ParseAddr(address)
	return err == nil && ip.Is4() && ip.String() == address && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!slices.ContainsFunc(nonPublicIPv4, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// nonPublicIPv4 are ranges netip calls global unicast that the internet
// does not route to a server: this network, shared (CGNAT), IETF protocol
// assignments, benchmarking and reserved.
var nonPublicIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"),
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

// dnsSetBytes is the size of a set's records in a DNS answer: for each, 12
// bytes (the name as a pointer to the question, type, class, time to live
// and length) and its data, with no host name in it compressed. values are
// in the typed form, checked by dnsContent.
func dnsSetBytes(typ string, values []string) int {
	host := func(h string) int { return len(h) + 2 } // a length byte per label, and the root
	size := 0
	for _, v := range values {
		size += 12
		switch typ {
		case "A":
			size += 4
		case "AAAA":
			size += 16
		case "CNAME":
			size += host(v)
		case "MX":
			_, server, _ := strings.Cut(v, " ")
			size += 2 + host(server)
		default: // TXT: strings of 255 bytes or fewer, each with a length byte
			size += len(v) + (len(v)+254)/255
		}
	}
	return size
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

// dnsStartNames are the names that already work on this server and so point
// at it from the zone's start, sorted: the domain, its www name, a name
// server inside the zone (nobody could look it up without its address), the
// account's own recorded aliases inside the zone, and the panel's own names
// there. None is another account's: dnsZoneTaken refuses a zone that would
// hold one.
func dnsStartNames(domain string, in EnableDNSInput, aliases []string) []string {
	names := []string{domain, "www." + domain}
	for _, n := range slices.Concat(in.Nameservers, aliases, in.PanelHosts) {
		if dnsUnder(n, domain) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// dnsNewZone is a new zone: its SOA (the first name server, hostmaster at
// the domain, serial set by PowerDNS), NS, and A for each of dnsStartNames.
func dnsNewZone(domain string, in EnableDNSInput, aliases []string, second DNSSecond) pdnsZone {
	zone := domain + "."
	ns1, ns2 := in.Nameservers[0]+".", in.Nameservers[1]+"."
	set := func(name, typ string, contents ...string) pdnsRRSet {
		s := pdnsRRSet{Name: name, Type: typ, TTL: dnsDefaultTTL, ChangeType: "REPLACE"}
		for _, c := range contents {
			s.Records = append(s.Records, pdnsRecord{Content: c})
		}
		return s
	}
	z := pdnsZone{
		Name: zone, Kind: "Native", SOAEditAPI: "DEFAULT", Nameservers: []string{},
		RRSets: []pdnsRRSet{
			set(zone, "SOA", ns1+" hostmaster."+zone+" 0 10800 3600 604800 3600"),
			set(zone, "NS", ns1, ns2),
		},
	}
	for _, name := range dnsStartNames(domain, in, aliases) {
		address := in.Address
		if second.names(name, domain, slices.Concat(aliases, in.PanelHosts)) && slices.Contains(in.Nameservers, name) {
			address = second.Address
		}
		z.RRSets = append(z.RRSets, set(name+".", "A", address))
	}
	return z
}

// dnsNameserverSets are the sets that make z name the two name servers,
// and none when it does already: the NS set (its time to live kept), the
// SOA with only its first field changed (PowerDNS raises the serial it
// holds), and an A record at address for a name server inside the zone that
// has none. The second name server's name gets that server's address, also
// over another one. false for a zone whose SOA is not in the form a zone
// here has.
func dnsNameserverSets(z pdnsZone, domain string, in DNSNameserversInput, aliases []string, second DNSSecond) ([]pdnsRRSet, bool) {
	zone := domain + "."
	find := func(name, typ string) (pdnsRRSet, bool) {
		i := slices.IndexFunc(z.RRSets, func(s pdnsRRSet) bool { return s.Name == name && s.Type == typ })
		if i < 0 {
			return pdnsRRSet{Name: name, Type: typ, TTL: dnsDefaultTTL}, false
		}
		return z.RRSets[i], true
	}
	replace := func(set pdnsRRSet, contents ...string) pdnsRRSet {
		out := pdnsRRSet{Name: set.Name, Type: set.Type, TTL: set.TTL, ChangeType: "REPLACE"}
		for _, c := range contents {
			out.Records = append(out.Records, pdnsRecord{Content: c})
		}
		return out
	}
	soa, _ := find(zone, "SOA")
	if len(soa.Records) != 1 {
		return nil, false
	}
	fields := strings.Fields(soa.Records[0].Content)
	if len(fields) != 7 {
		return nil, false
	}
	var sets []pdnsRRSet
	first, other := in.Nameservers[0]+".", in.Nameservers[1]+"."
	if fields[0] != first {
		fields[0] = first
		sets = append(sets, replace(soa, strings.Join(fields, " ")))
	}
	named := func(r pdnsRecord) bool { return !r.Disabled && (r.Content == first || r.Content == other) }
	if ns, _ := find(zone, "NS"); len(ns.Records) != 2 || !named(ns.Records[0]) || !named(ns.Records[1]) || ns.Records[0].Content == ns.Records[1].Content {
		sets = append(sets, replace(ns, first, other))
	}
	for _, n := range in.Nameservers {
		a, has := find(n+".", "A")
		switch {
		case second.names(n, domain, aliases):
			if !has || len(a.Records) != 1 || a.Records[0].Content != second.Address {
				sets = append(sets, replace(a, second.Address))
			}
		case !has && dnsUnder(n, domain):
			sets = append(sets, replace(a, in.Address))
		}
	}
	return sets, true
}

// dnsZoneTaken says whether zone is, or is inside or around, a zone
// PowerDNS has, or holds a name of another account.
func dnsZoneTaken(zone string, hosted []string, domain, accountID string, items []record) bool {
	for _, z := range hosted {
		z = strings.ToLower(z)
		if z == zone || strings.HasSuffix(z, "."+zone) || strings.HasSuffix(zone, "."+z) {
			return true
		}
	}
	return slices.ContainsFunc(otherAccountNames(items, accountID), func(n string) bool { return dnsUnder(n, domain) })
}

// otherAccountNames are every name the other accounts serve: the domain,
// recorded and pending aliases, and the domains of redirects.
func otherAccountNames(items []record, accountID string) []string {
	var names []string
	for _, r := range items {
		if r.Account.ID == accountID {
			continue
		}
		names = append(names, r.Account.Domain)
		sets := []string{r.Domains}
		if r.Pending != nil && r.Pending.Action == "domains" {
			sets = append(sets, r.DomainsNext)
		}
		for _, raw := range sets {
			d, ok := decodeSiteDomains(raw)
			if !ok {
				continue
			}
			names = append(names, d.Aliases...)
			for _, redirect := range d.Redirects {
				if redirect.Domain != "" {
					names = append(names, redirect.Domain)
				}
			}
		}
	}
	return names
}

// dnsUnder says whether name is base or a name inside it.
func dnsUnder(name, base string) bool {
	return name == base || strings.HasSuffix(name, "."+base)
}

// dnsNameTakenByOther says whether a set at abs would answer for a name
// another account serves: that name or one inside it, or a wildcard whose
// base is at or above it (a wildcard answers for names without records of
// their own). A zone made after such an account exists never reaches here
// (dnsZoneTaken); one made before it does.
func dnsNameTakenByOther(abs, domain string, items []record, accountID string) bool {
	return dnsNameOf(strings.TrimSuffix(abs, "."), domain, otherAccountNames(items, accountID))
}

// dnsNameOf is dnsNameTakenByOther for name, without its final dot, and the
// other accounts' names.
func dnsNameOf(name, domain string, others []string) bool {
	base, wildcard := strings.CutPrefix(name, "*.")
	return slices.ContainsFunc(others, func(n string) bool {
		// A name above the zone (example.com over this a.example.com) owns
		// nothing the zone's own names could take.
		if n != domain && dnsUnder(domain, n) {
			return false
		}
		return dnsUnder(name, n) || wildcard && dnsUnder(n, base)
	})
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

// dnsZone reads the account's zone. While PowerDNS does not answer, an
// account whose journal says it has no zone is answered so (Unanswered): a
// zone is only ever made after its row is journaled (dnsJournaled), and a
// "disabled" row that nothing follows is a zone that PowerDNS removed. Only
// a broker stopped between that row and the removal leaves such a zone, and
// it shows again once PowerDNS answers. A delete needs more
// (dnsZoneGone), and a change's own re-read keeps its error.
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
	z, err := s.readDNSZone(ctx, r)
	if err != nil {
		if events, e := s.dnsEvents(id); e == nil && (len(events) == 0 || events[len(events)-1].Action == "disabled") {
			return DNSZone{Available: true, Domain: r.Account.Domain, RecordSets: []DNSRecordSet{}, Recent: events, Unanswered: true}, nil
		}
		return DNSZone{}, err
	}
	return z, nil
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
	if out.Signed = hosted && z.DNSSEC; out.Signed {
		listed, err := s.dns.Keys(ctx, domain+".")
		if err != nil {
			return DNSZone{}, ErrUnavailable
		}
		if out.Keys, err = dnsSigningKeys(listed); err != nil {
			return DNSZone{}, err
		}
	}
	return out, nil
}

// enableDNS makes the account's zone. One zone change runs at a time
// (dnsMu). The accounts checked are those of the moment the change began:
// an account made meanwhile inside the zone is as one made after it, whose
// names setDNSRecords keeps from the zone's owner.
func (s *store) enableDNS(ctx context.Context, id string, in EnableDNSInput, actor string) (DNSZone, error) {
	if ctx == nil || !validEnableDNS(in, actor) {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	// dnsMu before the account, as in delete: an account deleted while
	// this waited is not found, so no zone outlives its account.
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	r, items, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, true)
	if err != nil {
		return DNSZone{}, err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	if !dnsPanelHostsIn(in.PanelHosts, domain) {
		return DNSZone{}, ErrInvalid
	}
	hosted, err := s.dns.Zones(work)
	if err != nil {
		return DNSZone{}, dnsError(err)
	}
	if dnsZoneTaken(domain+".", hosted, domain, id, items) {
		return DNSZone{}, ErrDNSZoneTaken
	}
	event := DNSEvent{AccountID: id, Domain: domain, Action: "enabled", Actor: actor}
	if err = s.dnsJournaled(event, func() error {
		return s.dns.CreateZone(work, dnsNewZone(domain, in, recordSiteDomains(r).Aliases, s.second))
	}); err != nil {
		return DNSZone{}, err
	}
	s.shareZone(work, domain+".")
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
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	r, items, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, true)
	if err != nil {
		return DNSZone{}, err
	}
	domain := r.Account.Domain
	set, ok := dnsRecordsChange(in, actor, domain)
	if !ok || !validDNSRecordsCustomer(in) || !dnsPanelHostsIn(in.PanelHosts, domain) || !dnsPanelHostsIn(in.Nameservers, domain) {
		return DNSZone{}, ErrInvalid
	}
	if dnsSetBytes(in.Type, in.Values) > maxDNSSetBytes {
		return DNSZone{}, ErrDNSSetTooLarge
	}
	// Setting a record may take another account's name; removing one never
	// does, but a customer may not remove what such a name answers with.
	if set.ChangeType == "REPLACE" && dnsNameTakenByOther(set.Name, domain, items, id) {
		return DNSZone{}, ErrDNSZoneTaken
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	z, err := s.hostedZone(work, domain, in.ExpectedSerial)
	if err != nil {
		return DNSZone{}, err
	}
	if in.Customer {
		sets, change := dnsRecordSets(z, domain), DNSRecordSet{Name: in.Name, Type: in.Type, TTL: in.TTL, Values: in.Values}
		if dnsOthersKept(sets, domain, otherAccountNames(items, id), change) {
			return DNSZone{}, ErrDNSZoneTaken
		}
		keep := DNSKeep{Aliases: recordSiteDomains(r).Aliases, Server: slices.Concat(in.PanelHosts, in.Nameservers), Address: in.Address}
		if DNSKept(sets, domain, keep, change) != "" {
			return DNSZone{}, ErrDNSNameKept
		}
	}
	if dnsNameConflict(z, set) {
		return DNSZone{}, ErrDNSNameTaken
	}
	if set.ChangeType == "REPLACE" && !dnsZoneFits(z, domain, set) {
		return DNSZone{}, ErrInvalid
	}
	event := DNSEvent{AccountID: id, Domain: domain, Action: "set", Name: in.Name, Type: in.Type, Values: slices.Clone(in.Values), Actor: actor}
	if err = s.dnsJournaled(event, func() error { return s.dns.PatchZone(work, domain+".", []pdnsRRSet{set}) }); err != nil {
		return DNSZone{}, err
	}
	return s.readDNSZone(work, r)
}

// setDNSNameservers makes the zone name the server's two name servers
// again, when the zone's serial is still the caller's. A suspended
// account's zone may be repaired too: it still answers for its domain, and
// its name servers serve no website. A zone that names them already is
// answered as it is, with no change and no journal row.
func (s *store) setDNSNameservers(ctx context.Context, id string, in DNSNameserversInput, actor string) (DNSZone, error) {
	if ctx == nil || !validDNSNameserversInput(in, actor) {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	r, items, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, false)
	if err != nil {
		return DNSZone{}, err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	z, err := s.hostedZone(work, domain, in.ExpectedSerial)
	if err != nil {
		return DNSZone{}, err
	}
	sets, ok := dnsNameserverSets(z, domain, in, recordSiteDomains(r).Aliases, s.second)
	if !ok || !dnsZoneFits(z, domain, sets...) {
		return DNSZone{}, ErrInvalid
	}
	if len(sets) == 0 {
		return s.readDNSZone(work, r)
	}
	for _, set := range sets {
		if set.Type == "A" && dnsNameTakenByOther(set.Name, domain, items, id) {
			return DNSZone{}, ErrDNSZoneTaken
		}
		if dnsNameConflict(z, set) {
			return DNSZone{}, ErrDNSNameTaken
		}
	}
	event := DNSEvent{AccountID: id, Domain: domain, Action: "nameservers", Values: slices.Clone(in.Nameservers), Actor: actor}
	if err = s.dnsJournaled(event, func() error { return s.dns.PatchZone(work, domain+".", sets) }); err != nil {
		return DNSZone{}, err
	}
	return s.readDNSZone(work, r)
}

// dnsZoneFits says whether z holds at most maxDNSRecordSets sets, and
// its sets encode in at most maxDNSZoneJSON, once each of sets replaces the
// set of its name and type.
func dnsZoneFits(z pdnsZone, domain string, sets ...pdnsRRSet) bool {
	after := pdnsZone{Name: z.Name, RRSets: slices.Clone(sets)}
	for _, other := range z.RRSets {
		if !slices.ContainsFunc(sets, func(set pdnsRRSet) bool { return other.Name == set.Name && other.Type == set.Type }) {
			after.RRSets = append(after.RRSets, other)
		}
	}
	var size dnsByteCount
	return len(after.RRSets) <= maxDNSRecordSets && encodeDNS(&size, dnsRecordSets(after, domain)) == nil && size <= maxDNSZoneJSON
}

type dnsByteCount int

func (c *dnsByteCount) Write(p []byte) (int, error) {
	*c += dnsByteCount(len(p))
	return len(p), nil
}

// encodeDNS writes a DNS answer as JSON with only the escapes JSON needs:
// the default's \u003c for <, > and & would make TXT text up to six times
// its size, past what dnsZoneFits and the client allow.
func encodeDNS(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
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
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	r, _, err := s.dnsAccount(ctx, id, in.ExpectedRevision, true, false)
	if err != nil {
		return DNSZone{}, err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	if _, err = s.hostedZone(work, domain, in.ExpectedSerial); err != nil {
		return DNSZone{}, err
	}
	event := DNSEvent{AccountID: id, Domain: domain, Action: "disabled", Actor: actor}
	if err = s.dnsJournaled(event, func() error { return s.dns.DeleteZone(work, domain+".") }); err != nil {
		return DNSZone{}, err
	}
	return s.readDNSZone(work, r)
}

// dnsJournaled journals a change, then makes it: a change that cannot be
// journaled is not made. One PowerDNS did not confirm is followed by a
// "failed" row; PowerDNS may still have made it when the answer was lost.
func (s *store) dnsJournaled(e DNSEvent, change func() error) error {
	if s.appendDNSEvent(e) != nil {
		return ErrUnavailable
	}
	err := change()
	if err == nil {
		return nil
	}
	failed := DNSEvent{AccountID: e.AccountID, Domain: e.Domain, Action: "failed", Actor: e.Actor}
	if e.Action == "set" {
		failed.Name, failed.Type = e.Name, e.Type
	}
	if s.appendDNSEvent(failed) != nil {
		return ErrUnavailable
	}
	return dnsError(err)
}

// dnsZoneGone is delete's check, made holding dnsMu and not s.mu, so no
// network call waits under the account lock and no zone change runs until
// the delete ends: nil when the server hosts no DNS or PowerDNS has no zone
// for the account's domain (an account's domain never changes);
// ErrDNSZoneHosted when it has one; ErrDNSUnchecked when PowerDNS did not
// answer, unless the account has no DNS journal rows: a zone is only ever
// made after its row is journaled (dnsJournaled), so such an account has
// none, and a create's own rollback still goes while PowerDNS is down. An
// account that cannot be read is left to the delete, which refuses it with
// its own error.
func (s *store) dnsZoneGone(ctx context.Context, id string) error {
	if s.dns == nil {
		return nil
	}
	r, _, err := s.dnsAccount(ctx, id, 0, false, false)
	if err != nil {
		return nil
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout)
	defer cancel()
	_, hosted, err := s.dns.Zone(work, r.Account.Domain+".")
	switch {
	case errors.Is(err, ErrDNSOff):
		return nil
	case err != nil:
		if events, e := s.dnsEvents(id); e == nil && len(events) == 0 {
			return nil
		}
		return ErrDNSUnchecked
	case hosted:
		return ErrDNSZoneHosted
	}
	return nil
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

// dnsBucket keys rows by account, as the history bucket does:
// "<account id>/" then the account's sequence, 8 bytes big-endian. Each
// account keeps its own newest maxDNSEvents rows, so no account's changes
// push out another's.
var dnsBucket = []byte("hostbroker-dns-v1")

func dnsEventKey(accountID string, sequence uint64) []byte {
	return binary.BigEndian.AppendUint64([]byte(accountID+"/"), sequence)
}

func (e DNSEvent) valid() bool {
	if e.Sequence == 0 || !idPattern.MatchString(e.AccountID) || !validDomain(e.Domain) || !validText(e.Actor, 120) || e.RecordedAt.IsZero() {
		return false
	}
	switch e.Action {
	case "enabled", "disabled", "signed", "unsigned":
		return e.Name == "" && e.Type == "" && e.Values == nil
	case "nameservers":
		return e.Name == "" && e.Type == "" && validDNSNameservers(e.Values)
	case "failed":
		_, named := dnsAbsolute(e.Name, e.Domain)
		return e.Values == nil && (e.Name == "" && e.Type == "" || named && slices.Contains(dnsTypes, e.Type))
	case "set":
		_, ok := dnsAbsolute(e.Name, e.Domain)
		return ok && slices.Contains(dnsTypes, e.Type) && len(e.Values) <= maxDNSValues
	}
	return false
}

// dnsEvents is the account's newest recentDNSEvents journal rows, oldest
// first. A row that does not read back as one the broker wrote is
// ErrUnavailable.
func (s *store) dnsEvents(accountID string) ([]DNSEvent, error) {
	out := []DNSEvent{}
	prefix := []byte(accountID + "/")
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(dnsBucket)
		if b == nil {
			return nil
		}
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			var e DNSEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if len(out) >= maxDNSEvents+1 || d.Decode(&e) != nil || !e.valid() || e.AccountID != accountID || !bytes.Equal(k, dnsEventKey(accountID, e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
		}
		return nil
	})
	if len(out) > recentDNSEvents {
		out = out[len(out)-recentDNSEvents:]
	}
	return out, err
}

// appendDNSEvent journals one row after the account's newest, and drops
// its oldest rows past maxDNSEvents, in one transaction.
func (s *store) appendDNSEvent(e DNSEvent) error {
	e.RecordedAt = time.Now().UTC()
	prefix := []byte(e.AccountID + "/")
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(dnsBucket)
		if err != nil {
			return err
		}
		var keys [][]byte
		c := b.Cursor()
		for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			if len(k) != len(prefix)+8 {
				return ErrUnavailable
			}
			keys = append(keys, slices.Clone(k))
		}
		e.Sequence = 1
		if len(keys) > 0 {
			e.Sequence = binary.BigEndian.Uint64(keys[len(keys)-1][len(prefix):]) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		key := dnsEventKey(e.AccountID, e.Sequence)
		if err = b.Put(key, raw); err != nil {
			return err
		}
		keys = append(keys, key)
		for len(keys) > maxDNSEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}
