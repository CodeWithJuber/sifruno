package api

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"

	"github.com/miekg/dns"
)

// Asking DNS for one type of record, without Go's resolver: for Mail health
// (website_mail_health.go), which must see what the rest of the internet
// sees. Go's resolver reads /etc/hosts first, where a server often gives its
// own name its own address, and that would pass for a reverse name that DNS
// does not have. So the reverse name and the addresses that must lead back
// to it are asked of the servers /etc/resolv.conf names, as LookupDS asks
// them. A domain's own records are asked of one of its name servers itself,
// without recursion, so that the answer is the one it gives now and not one
// a resolver kept from before a change.

// askTry is how long one server may take before the next is asked, as for
// DS records.
const askTry = dsTry

// Why an answer is not one to go on.
const (
	errAskNotAuthoritative = "the name server does not answer for this name itself"
	errAskMismatch         = "the answer is for another question"
)

// LookupAt asks for a name's records of one type. With a valid at, of that
// name server itself on port 53, without recursion: only its own
// (authoritative) answer counts. Without one, of this server's resolvers in
// turn, with recursion, and never /etc/hosts. A name that does not exist is a
// *net.DNSError with IsNotFound; a name without records of the type gives
// none and no error. The answer's records come back as they are, a CNAME
// among them, for the caller to choose from.
func (s systemDNS) LookupAt(ctx context.Context, at netip.Addr, name string, qtype uint16) ([]dns.RR, error) {
	port := "53"
	if s.port != "" {
		port = s.port
	}
	if at.IsValid() {
		return askAt(ctx, net.JoinHostPort(at.String(), port), name, qtype, false)
	}
	servers := []string{"127.0.0.1", "::1"}
	if conf, err := dns.ClientConfigFromFile(s.config); err == nil && len(conf.Servers) > 0 {
		servers = conf.Servers
	}
	var last error
	for _, server := range servers {
		if ctx.Err() != nil {
			break
		}
		found, err := askAt(ctx, net.JoinHostPort(server, port), name, qtype, true)
		if err == nil || dnsProblem(err) == "" {
			return found, err
		}
		last = err
	}
	if last == nil {
		last = &net.DNSError{Err: "i/o timeout", Name: name, IsTimeout: true}
	}
	return nil, last
}

// LookupAddr gives the names an address's PTR records name, asked of this
// server's resolvers and not of /etc/hosts (LookupAt). The names keep their
// final dot, as *net.Resolver's do.
func (s systemDNS) LookupAddr(ctx context.Context, addr string) ([]string, error) {
	reverse, err := dns.ReverseAddr(addr)
	if err != nil {
		return nil, &net.DNSError{Err: "unrecognized address", Name: addr}
	}
	records, err := s.LookupAt(ctx, netip.Addr{}, reverse, dns.TypePTR)
	var names []string
	for _, rr := range records {
		if ptr, ok := rr.(*dns.PTR); ok && strings.EqualFold(ptr.Hdr.Name, reverse) {
			names = append(names, ptr.Ptr)
		}
	}
	return names, err
}

// askAt asks one server one question. recursive: it is a resolver, asked to
// find the answer; otherwise a name server asked for its own.
func askAt(ctx context.Context, server, name string, qtype uint16, recursive bool) ([]dns.RR, error) {
	ctx, cancel := context.WithTimeout(ctx, askTry)
	defer cancel()
	fail := func(why string) ([]dns.RR, error) {
		return nil, &net.DNSError{Err: why, Name: name, Server: server}
	}
	question := new(dns.Msg)
	question.SetQuestion(dns.Fqdn(name), qtype)
	question.RecursionDesired = recursive
	question.SetEdns0(dsUDPSize, false)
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
		return nil, &net.DNSError{Err: why, Name: name, Server: server, IsTimeout: timeout}
	}
	if !answer.Response || len(answer.Question) != 1 || answer.Question[0].Qtype != qtype || !strings.EqualFold(answer.Question[0].Name, question.Question[0].Name) {
		return fail(errAskMismatch)
	}
	switch {
	case answer.Truncated:
		return fail("server misbehaving")
	case answer.Rcode != dns.RcodeSuccess && answer.Rcode != dns.RcodeNameError:
		why := dns.RcodeToString[answer.Rcode]
		if why == "" {
			why = "server misbehaving"
		}
		return fail(why)
	// A name server that passes the question on (a referral), or answers
	// from a cache, is not the one that holds the zone.
	case !recursive && !answer.Authoritative:
		return fail(errAskNotAuthoritative)
	case answer.Rcode == dns.RcodeNameError:
		return nil, &net.DNSError{Err: "no such host", Name: name, Server: server, IsNotFound: true}
	}
	return answer.Answer, nil
}
