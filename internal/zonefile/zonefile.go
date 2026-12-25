// Package zonefile reads the text of a DNS zone file (RFC 1035's master
// file, as BIND, cPanel and Cloudflare write one) into record sets a person
// can choose from (issue #159). The text is untrusted: someone pasted it, or
// an old server sent it. It is bounded, opens no other file ($INCLUDE) and
// makes no records of its own ($GENERATE). Nothing here judges whether a
// record may be written; internal/api does (website_dns_import.go), and the
// root broker again.
package zonefile

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

const (
	// MaxBytes bounds the text: a zone of 2,000 records takes about half.
	MaxBytes = 256 << 10
	// MaxRecords bounds the records read. A zone here holds 500 record
	// sets at most (hostaccounts).
	MaxRecords = 2000
	// defaultTTL is the time to live of a record in a file that gives none.
	defaultTTL = 3600
	// maxNear bounds how much of a line SyntaxError quotes.
	maxNear = 60
)

// Set is every record of one name and type in the file.
type Set struct {
	// Name is relative to the domain: "@" for the domain itself, "www". For
	// a name outside the domain (Outside) it is the full name.
	Name string
	// Type is the record type, "A" or "SRV"; "CH TXT" for a record of
	// another class than the internet's.
	Type string
	// TTL is the lowest its records give.
	TTL uint32
	// Values, each once, are in the form hostaccounts.DNSRecordSet has for
	// A, AAAA, CNAME, MX, NS and TXT, and the file's own for other types. A
	// text's strings are joined, as SPF and DKIM readers join them.
	Values  []string
	Outside bool
	// Broken says that a record of it holds what DNS cannot carry, such as
	// a text of more than 64 KiB; Values then show the file's own words.
	Broken bool
}

var (
	// ErrEmpty: the text holds no record.
	ErrEmpty = errors.New("the zone file holds no record")
	// ErrTooLarge: the text is longer than MaxBytes.
	ErrTooLarge = errors.New("the zone file is larger than 256 KiB")
	// ErrTooMany: the text holds more than MaxRecords records.
	ErrTooMany = fmt.Errorf("the zone file holds more than %d records", MaxRecords)
	// ErrDirective: the text says $INCLUDE or $GENERATE.
	ErrDirective = errors.New("the zone file uses $INCLUDE or $GENERATE")
)

// SyntaxError is the first line that is not a record. Near is what stands
// there, shortened.
type SyntaxError struct {
	Line int
	Near string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("line %d of the zone file is not a record, near %q", e.Line, e.Near)
}

// OtherZoneError: the file's own SOA record says it is another domain's
// zone. Its short names, such as "mail", would be read as names of this one.
type OtherZoneError struct{ Zone string }

func (e *OtherZoneError) Error() string { return "the zone file is the zone of " + e.Zone }

// Read reads text as the zone file of domain, a lowercase name without its
// final dot, into record sets in the file's order. A file of a domain above
// it (example.com's for shop.example.com) is read as that zone, whose other
// names are then Outside.
func Read(text, domain string) ([]Set, error) {
	if len(text) > MaxBytes {
		return nil, ErrTooLarge
	}
	// What Windows editors put before a file's first character.
	text = strings.TrimPrefix(text, "\ufeff")
	if hasDirective(text) {
		return nil, ErrDirective
	}
	zone := domain + "."
	records, soa, err := parse(text, zone)
	switch {
	case err != nil:
		return nil, err
	case len(records) == 0:
		return nil, ErrEmpty
	case soa == "" || soa == zone || soa == zone+zone: // the last lacks its final dot in the file
	case strings.HasSuffix(zone, "."+soa):
		if records, _, err = parse(text, soa); err != nil {
			return nil, err
		}
	default:
		return nil, &OtherZoneError{Zone: strings.TrimSuffix(soa, ".")}
	}
	return group(records, zone), nil
}

// hasDirective says whether text may use $INCLUDE or $GENERATE. The parser
// drops carriage returns, parentheses and line ends inside those even in the
// middle of a word, so they are dropped here first. A comment that only
// names one counts too: that refuses a file, and never lets one through.
func hasDirective(text string) bool {
	plain := strings.ToUpper(strings.NewReplacer("\r", "", "\n", "", "(", "", ")", "").Replace(text))
	return strings.Contains(plain, "$INCLUDE") || strings.Contains(plain, "$GENERATE")
}

// parse reads the records with origin, an absolute name, and gives the
// owner of the first SOA, "" for none. The parser stops at its first error,
// and so does this: a file read by halves would hide what is missing.
func parse(text, origin string) ([]dns.RR, string, error) {
	p := dns.NewZoneParser(strings.NewReader(text), origin, "")
	p.SetDefaultTTL(defaultTTL)
	var records []dns.RR
	soa := ""
	for rr, ok := p.Next(); ok; rr, ok = p.Next() {
		if len(records) == MaxRecords {
			return nil, "", ErrTooMany
		}
		records = append(records, rr)
		if h := rr.Header(); soa == "" && h.Rrtype == dns.TypeSOA && h.Class == dns.ClassINET {
			soa = strings.ToLower(h.Name)
		}
	}
	if err := p.Err(); err != nil {
		return nil, "", syntaxError(err)
	}
	return records, soa, nil
}

// parseErrorText is dns.ParseError's own: its fields are not exported.
var parseErrorText = regexp.MustCompile(`(?s): ("(?:[^"\\]|\\.)*") at line: ([0-9]+):[0-9]+$`)

func syntaxError(err error) error {
	e := &SyntaxError{Line: 1}
	if m := parseErrorText.FindStringSubmatch(err.Error()); m != nil {
		e.Line, _ = strconv.Atoi(m[2])
		near, _ := strconv.Unquote(m[1])
		near = strings.TrimSpace(near)
		if r := []rune(near); len(r) > maxNear {
			near = string(r[:maxNear]) + "…"
		}
		e.Near = near
	}
	return e
}

// group makes record sets of records, each name and type once.
func group(records []dns.RR, zone string) []Set {
	var sets []Set
	at := map[string]int{}
	seen := map[string]bool{}
	buffer := make([]byte, 1<<16+512) // one record: its data, and its name before it
	for _, rr := range records {
		value, name, broken := read(rr, buffer)
		h := rr.Header()
		typ := dns.Type(h.Rrtype).String()
		if h.Class != dns.ClassINET {
			typ = dns.Class(h.Class).String() + " " + typ
		}
		name, outside := relative(name, zone)
		key := name + " " + typ
		if outside {
			key = "outside " + key
		}
		i, ok := at[key]
		if !ok {
			i = len(sets)
			at[key] = i
			sets = append(sets, Set{Name: name, Type: typ, TTL: h.Ttl, Outside: outside})
		}
		sets[i].TTL = min(sets[i].TTL, h.Ttl)
		sets[i].Broken = sets[i].Broken || broken
		if !seen[key+" "+value] {
			seen[key+" "+value] = true
			sets[i].Values = append(sets[i].Values, value)
		}
	}
	return sets
}

// read gives a record's value and owner. Both are read from the record as
// DNS carries it, so that an escaped letter (\119ww) is the letter it stands
// for and a text is its own bytes.
func read(rr dns.RR, buffer []byte) (value, name string, broken bool) {
	end, err := dns.PackRR(rr, buffer, 0, nil, false)
	if err != nil {
		return words(rr), lower(rr.Header().Name), true
	}
	data := buffer[end-int(rr.Header().Rdlength) : end]
	carried, _, err := dns.UnpackRR(buffer[:end], 0)
	if err != nil {
		return words(rr), lower(rr.Header().Name), true
	}
	name = lower(carried.Header().Name)
	if strings.Contains(name, `\`) {
		// A letter of no host name: shown as the file has it.
		name = lower(rr.Header().Name)
	}
	switch r := carried.(type) {
	case *dns.A:
		return address(r.A), name, false
	case *dns.AAAA:
		return address(r.AAAA), name, false
	case *dns.CNAME:
		return host(r.Target), name, false
	case *dns.NS:
		return host(r.Ns), name, false
	case *dns.MX:
		return strconv.Itoa(int(r.Preference)) + " " + host(r.Mx), name, false
	case *dns.TXT:
		return joined(data), name, false
	}
	return words(carried), name, false
}

// address is an address as Go writes it, "" for a record without one.
func address(ip []byte) string {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return ""
	}
	return a.String()
}

// host is a name a record points at, without its final dot; "." is the
// root, as in a null MX.
func host(name string) string {
	if name = strings.TrimSuffix(lower(name), "."); name == "" {
		return "."
	}
	return name
}

// joined joins the strings of a TXT record's data, each after its length.
func joined(data []byte) string {
	var b strings.Builder
	for len(data) > 0 {
		n := min(int(data[0]), len(data)-1)
		b.Write(data[1 : 1+n])
		data = data[1+n:]
	}
	return b.String()
}

// words is a record's data as the file writes it.
func words(rr dns.RR) string {
	fields := strings.SplitN(rr.String(), "\t", 5) // name, time to live, class, type
	return fields[len(fields)-1]
}

func lower(name string) string { return strings.ToLower(name) }

// relative is an absolute name relative to zone, or the full name of one
// outside it. It goes by labels: a\.example.com is a name of com.
func relative(name, zone string) (string, bool) {
	if name == zone {
		return "@", false
	}
	if dns.IsSubDomain(zone, name) {
		return name[:len(name)-len(zone)-1], false
	}
	return host(name), true
}

// Find is the set of name and type inside the domain, false when the file
// has none.
func Find(sets []Set, name, typ string) (Set, bool) {
	i := slices.IndexFunc(sets, func(s Set) bool { return !s.Outside && s.Name == name && s.Type == typ })
	if i < 0 {
		return Set{}, false
	}
	return sets[i], true
}
