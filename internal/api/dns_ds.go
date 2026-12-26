package api

import (
	"cmp"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
	"sifruno/internal/hostaccounts"
)

// The DS record is DNSSEC's half at the registrar: it tells every resolver
// that checks signatures which key signs the domain. One that fits no key of
// the zone the domain is served from makes those resolvers answer SERVFAIL
// for every name in it, so the domain stops for much of the internet. It
// happens when a domain moves here with the DS record of its old host still
// at the registrar. "Check the name servers" therefore looks the domain's DS
// records up as well, for a zone that is not signed too.
//
// What the lookup says is advice. The page shows it and the panel's own
// refusals read it; the broker is never told.

// The states of a domain's DS records. not_checked is a name's.
const (
	dnsDSNone       = "none"
	dnsDSFits       = "fits"
	dnsDSDoesNotFit = "does_not_fit"
)

// WebsiteDNSDS is what DNS said about the DS records of a hosted zone's
// domain.
type WebsiteDNSDS struct {
	State string               `json:"state" enum:"none,fits,does_not_fit,not_checked" doc:"none: the domain has no DS record. fits: at least one of its DS records that count belongs to a key this zone is signed with; another that does not should still be removed, since a strict resolver can go by that one and refuse the zone. does_not_fit: it has DS records and none that counts belongs to such a key, so resolvers that check DNSSEC refuse this zone's answers. not_checked: the lookup did not answer in time or failed, or the resolver did not prove that there is none; problem says which. This is what this server's resolver sees, and it may hold an answer from before a change at the registrar."`
	Found []WebsiteDNSDSRecord `json:"found" doc:"The domain's DS records as this server's resolver gave them, at most 16."`
	// Only the registry's own time to live is given: a resolver's own
	// counts down from it, and would tell people to wait too little.
	TTL       uint32 `json:"ttl,omitempty" doc:"How long a resolver may keep these DS records after they are removed at the registrar, in seconds. Absent when the answer did not say."`
	Problem   string `json:"problem,omitempty" enum:"timeout,failed" doc:"With not_checked only, as for a name."`
	Technical string `json:"technical,omitempty" doc:"With not_checked only, as for a name."`
}

// WebsiteDNSDSRecord is one DS record at the registrar.
type WebsiteDNSDSRecord struct {
	KeyTag     uint16 `json:"key_tag" doc:"The number of the key it names."`
	Algorithm  uint8  `json:"algorithm" doc:"The key's algorithm number."`
	DigestType uint8  `json:"digest_type" doc:"How the digest was made: 2 is SHA-256."`
	Digest     string `json:"digest" doc:"The key's digest, in lowercase hexadecimal."`
	Fits       bool   `json:"fits" doc:"It belongs to a key this zone is signed with."`
	Ignored    bool   `json:"ignored,omitempty" doc:"It does not count, whether it fits or not: its digest is SHA-1 (digest type 1), and one with SHA-256 or SHA-384 is there, which resolvers use instead (RFC 4509)."`
}

// dsRecords are a name's DS records and how long resolvers may keep them,
// zero when the answer did not say.
type dsRecords struct {
	records []*dns.DS
	ttl     uint32
}

// systemDNS is this server's own resolver. Go's asks for addresses and name
// servers; it cannot ask for DS records, so those are asked of the same
// servers directly.
type systemDNS struct {
	*net.Resolver
	// config is the resolver's settings file, and port the one to ask at
	// when it is not the usual 53, for tests.
	config, port string
}

const (
	// dsTry is how long one resolver may take before the next is asked.
	dsTry = 1500 * time.Millisecond
	// dsUDPSize is the answer a resolver may send in one packet: what
	// crosses the internet unbroken. A larger one is asked for by TCP.
	dsUDPSize = 1232
)

// Why an answer proves nothing. A resolver that knows nothing of DS records
// may answer as if there were none, so "none" counts only with the parent
// zone's SOA record beside it, as a true answer has it (RFC 2308).
const (
	errDSNoProof  = "the answer has no DS record and no proof that there is none"
	errDSOwnZone  = "the answer came from the domain's own zone, which does not hold its DS record"
	errDSMismatch = "the answer is for another question"
)

// LookupDS asks for a name's DS records, in turn, the servers Go's resolver
// asks. None at all is an answer, not an error.
func (s systemDNS) LookupDS(ctx context.Context, name string) (dsRecords, error) {
	servers, port := []string{"127.0.0.1", "::1"}, "53"
	if conf, err := dns.ClientConfigFromFile(s.config); err == nil && len(conf.Servers) > 0 {
		servers = conf.Servers
	}
	if s.port != "" {
		port = s.port
	}
	var last error
	for _, server := range servers {
		if ctx.Err() != nil {
			break
		}
		found, err := askDS(ctx, net.JoinHostPort(server, port), name)
		if err == nil {
			return found, nil
		}
		last = err
	}
	if last == nil {
		last = &net.DNSError{Err: "i/o timeout", Name: name, IsTimeout: true}
	}
	return dsRecords{}, last
}

func askDS(ctx context.Context, server, name string) (dsRecords, error) {
	ctx, cancel := context.WithTimeout(ctx, dsTry)
	defer cancel()
	fail := func(why string) (dsRecords, error) {
		return dsRecords{}, &net.DNSError{Err: why, Name: name, Server: server}
	}
	question := new(dns.Msg)
	question.SetQuestion(dns.Fqdn(name), dns.TypeDS)
	// Signatures are asked for since they name the records' own time to
	// live; they are not checked here.
	question.SetEdns0(dsUDPSize, true)
	answer, _, err := (&dns.Client{Net: "udp"}).ExchangeContext(ctx, question, server)
	if err == nil && answer.Truncated {
		answer, _, err = (&dns.Client{Net: "tcp"}).ExchangeContext(ctx, question, server)
	}
	if err != nil {
		var timed net.Error
		timeout := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timed) && timed.Timeout()
		why := err.Error()
		// The dialer's own words name this server's address too.
		var op *net.OpError
		if errors.As(err, &op) {
			why = op.Err.Error()
		}
		if timeout {
			why = "i/o timeout"
		}
		return dsRecords{}, &net.DNSError{Err: why, Name: name, Server: server, IsTimeout: timeout}
	}
	if !answer.Response || len(answer.Question) != 1 || answer.Question[0].Qtype != dns.TypeDS || !strings.EqualFold(answer.Question[0].Name, question.Question[0].Name) {
		return fail(errDSMismatch)
	}
	if answer.Truncated || answer.Rcode != dns.RcodeSuccess && answer.Rcode != dns.RcodeNameError {
		why := dns.RcodeToString[answer.Rcode]
		if answer.Truncated || why == "" {
			why = "server misbehaving"
		}
		return fail(why)
	}
	var out dsRecords
	for _, rr := range answer.Answer {
		if !strings.EqualFold(rr.Header().Name, question.Question[0].Name) {
			continue
		}
		switch rr := rr.(type) {
		case *dns.DS:
			out.records = append(out.records, rr)
		case *dns.RRSIG:
			if rr.TypeCovered == dns.TypeDS {
				out.ttl = max(out.ttl, rr.OrigTtl)
			}
		}
	}
	if len(out.records) > 0 {
		return out, nil
	}
	for _, rr := range answer.Ns {
		if soa, ok := rr.(*dns.SOA); ok {
			switch owner := soa.Hdr.Name; {
			case strings.EqualFold(owner, question.Question[0].Name):
				return fail(errDSOwnZone)
			case dns.IsSubDomain(owner, question.Question[0].Name):
				return dsRecords{}, nil
			}
		}
	}
	return fail(errDSNoProof)
}

// websiteDNSKeys are a zone's keys as the page shows them.
func websiteDNSKeys(z hostaccounts.DNSZone) []WebsiteDNSKey {
	keys := make([]WebsiteDNSKey, 0, len(z.Keys))
	for _, k := range z.Keys {
		name := dns.AlgorithmToString[k.Algorithm]
		if name == "" {
			name = "algorithm " + strconv.Itoa(int(k.Algorithm))
		}
		keys = append(keys, WebsiteDNSKey{KeyTag: k.KeyTag, Algorithm: k.Algorithm, AlgorithmName: name, DigestType: dns.SHA256, Digest: k.Digest, Flags: k.Flags, PublicKey: k.PublicKey})
	}
	return keys
}

// zoneDNSKeys are a zone's keys as DNSKEY records, to make a DS record from.
// None for a zone that is not signed.
func zoneDNSKeys(z hostaccounts.DNSZone) []*dns.DNSKEY {
	keys := make([]*dns.DNSKEY, 0, len(z.Keys))
	for _, k := range z.Keys {
		keys = append(keys, &dns.DNSKEY{Hdr: dns.RR_Header{Name: z.Domain + ".", Rrtype: dns.TypeDNSKEY, Class: dns.ClassINET}, Flags: k.Flags, Protocol: 3, Algorithm: k.Algorithm, PublicKey: k.PublicKey})
	}
	return keys
}

// checkDS says what the domain's DS records mean for a zone signed with
// these keys: none for a zone that is not signed, so any DS record is wrong.
func checkDS(ctx context.Context, lookup DNSLookup, domain string, keys []*dns.DNSKEY, admin bool) *WebsiteDNSDS {
	found, err := lookup.LookupDS(ctx, domain+".")
	out := &WebsiteDNSDS{Found: []WebsiteDNSDSRecord{}}
	if why := dnsProblem(err); why != "" {
		out.State, out.Problem, out.Technical = dnsNotChecked, why, "DS record: "+dnsErrorText(err, admin)
		return out
	}
	stronger := slices.ContainsFunc(found.records, func(ds *dns.DS) bool { return ds.DigestType == dns.SHA256 || ds.DigestType == dns.SHA384 })
	fits := false
	for _, ds := range found.records {
		r := WebsiteDNSDSRecord{KeyTag: ds.KeyTag, Algorithm: ds.Algorithm, DigestType: ds.DigestType, Digest: strings.ToLower(ds.Digest), Fits: dsFits(ds, keys), Ignored: stronger && ds.DigestType == dns.SHA1}
		fits = fits || r.Fits && !r.Ignored
		out.Found = append(out.Found, r)
	}
	// Those that count and fit come first and those that do not count last,
	// so the bound never hides what the state says.
	rank := func(r WebsiteDNSDSRecord) int {
		switch {
		case r.Ignored:
			return 2
		case r.Fits:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out.Found, func(a, b WebsiteDNSDSRecord) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.KeyTag, b.KeyTag))
	})
	out.Found = out.Found[:min(len(out.Found), dnsCheckAddresses)]
	switch {
	case len(found.records) == 0:
		out.State = dnsDSNone
	case fits:
		out.State, out.TTL = dnsDSFits, found.ttl
	default:
		out.State, out.TTL = dnsDSDoesNotFit, found.ttl
	}
	return out
}

// dsFits says whether a DS record belongs to one of the keys: the digest is
// made again from the key, as a resolver does.
func dsFits(ds *dns.DS, keys []*dns.DNSKEY) bool {
	return slices.ContainsFunc(keys, func(key *dns.DNSKEY) bool {
		own := key.ToDS(ds.DigestType)
		return own != nil && own.KeyTag == ds.KeyTag && own.Algorithm == ds.Algorithm && strings.EqualFold(own.Digest, ds.Digest)
	})
}
