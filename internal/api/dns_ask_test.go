package api

import (
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/miekg/dns"
)

// The name server's answer counts only when it answers for the name itself;
// a referral or a cached answer does not. Without a name server, the
// resolvers are asked in turn, and never /etc/hosts.
func TestLookupAtAsksTheNameServerItself(t *testing.T) {
	// Set here, read by the server's goroutine.
	var authoritative, recursion atomic.Bool
	var rcode atomic.Int64
	server := startDSServer(t, "127.0.0.1:0", func(_ string, q *dns.Msg) *dns.Msg {
		recursion.Store(q.RecursionDesired)
		var answer []string
		switch q.Question[0].Qtype {
		case dns.TypeTXT:
			answer = []string{`example.com. 300 IN TXT "v=spf1 " "mx ~all"`}
		case dns.TypePTR:
			answer = []string{"10.113.0.203.in-addr.arpa. 300 IN PTR mail.host.test."}
		}
		m := dsAnswer(q, int(rcode.Load()), answer, nil)
		m.Authoritative = authoritative.Load()
		return m
	})
	lookup := resolverAt(t, server.port, "127.0.0.1")
	at := netip.MustParseAddr("127.0.0.1")
	authoritative.Store(true)
	records, err := lookup.LookupAt(t.Context(), at, "example.com.", dns.TypeTXT)
	if err != nil || len(records) != 1 || strings.Join(records[0].(*dns.TXT).Txt, "") != "v=spf1 mx ~all" || recursion.Load() {
		t.Fatal(records, err, recursion.Load())
	}
	authoritative.Store(false)
	if _, err = lookup.LookupAt(t.Context(), at, "example.com.", dns.TypeTXT); dnsProblem(err) != dnsFailed || !strings.Contains(err.Error(), errAskNotAuthoritative) {
		t.Fatal(err)
	}
	// This server's resolvers may answer from their cache, and are asked to
	// find the answer.
	if records, err = lookup.LookupAt(t.Context(), netip.Addr{}, "example.com.", dns.TypeTXT); err != nil || len(records) != 1 || !recursion.Load() {
		t.Fatal(records, err, recursion.Load())
	}
	names, err := lookup.LookupAddr(t.Context(), "203.0.113.10")
	if err != nil || !slices.Equal(names, []string{"mail.host.test."}) {
		t.Fatal(names, err)
	}
	authoritative.Store(true)
	rcode.Store(dns.RcodeNameError)
	if _, err = lookup.LookupAt(t.Context(), at, "example.com.", dns.TypeTXT); err == nil || dnsProblem(err) != "" {
		t.Fatal(err)
	}
	rcode.Store(dns.RcodeRefused)
	if _, err = lookup.LookupAt(t.Context(), at, "example.com.", dns.TypeTXT); dnsProblem(err) != dnsFailed || !strings.Contains(err.Error(), "REFUSED") {
		t.Fatal(err)
	}
	if _, err = lookup.LookupAddr(t.Context(), "not an address"); err == nil {
		t.Fatal("an address that is none")
	}
}
