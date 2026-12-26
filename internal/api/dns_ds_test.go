package api

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// dsServer is a DNS server on 127.0.0.1, by UDP and TCP on one port, that
// answers each DS question with what the test gives, and counts them by
// network. A nil answer is silence.
type dsServer struct {
	port     string
	udp, tcp atomic.Int32
}

// listenBoth takes one port for UDP and TCP. For port 0 the system picks one
// that is free for UDP; when another program has it for TCP, it is asked for
// another.
func listenBoth(t *testing.T, address string) (net.PacketConn, net.Listener) {
	t.Helper()
	for tries := 1; ; tries++ {
		packets, err := net.ListenPacket("udp", address)
		if err == nil {
			var listener net.Listener
			if listener, err = net.Listen("tcp", packets.LocalAddr().String()); err == nil {
				return packets, listener
			}
			_ = packets.Close()
		}
		if tries == 50 || !strings.HasSuffix(address, ":0") {
			t.Fatal(err)
		}
	}
}

func startDSServer(t *testing.T, address string, answer func(network string, q *dns.Msg) *dns.Msg) *dsServer {
	t.Helper()
	packets, listener := listenBoth(t, address)
	s := &dsServer{}
	_, s.port, _ = net.SplitHostPort(packets.LocalAddr().String())
	handle := func(network string, asked *atomic.Int32) dns.HandlerFunc {
		return func(w dns.ResponseWriter, q *dns.Msg) {
			asked.Add(1)
			if m := answer(network, q); m != nil {
				_ = w.WriteMsg(m)
			}
		}
	}
	for _, server := range []*dns.Server{{PacketConn: packets, Handler: handle("udp", &s.udp)}, {Listener: listener, Handler: handle("tcp", &s.tcp)}} {
		ready := make(chan struct{})
		server.NotifyStartedFunc = func() { close(ready) }
		go func() { _ = server.ActivateAndServe() }()
		<-ready
		t.Cleanup(func() { _ = server.Shutdown() })
	}
	return s
}

func dsAnswer(q *dns.Msg, rcode int, answer, authority []string) *dns.Msg {
	m := new(dns.Msg)
	m.SetRcode(q, rcode)
	records := func(lines []string) (out []dns.RR) {
		for _, line := range lines {
			rr, err := dns.NewRR(line)
			if err != nil {
				panic(err)
			}
			out = append(out, rr)
		}
		return out
	}
	m.Answer, m.Ns = records(answer), records(authority)
	return m
}

func resolverAt(t *testing.T, port string, servers ...string) systemDNS {
	t.Helper()
	file := filepath.Join(t.TempDir(), "resolv.conf")
	text := "# test\n"
	for _, s := range servers {
		text += "nameserver " + s + "\n"
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return systemDNS{config: file, port: port}
}

const (
	testDS    = "example.com. 100 IN DS 12345 13 2 2D711642B726B04401627CA9FBAC32F5C8530FB1903CC4DB02258717921A4881"
	testDSSig = "example.com. 100 IN RRSIG DS 13 2 86400 20270107000000 20261217000000 59481 com. AAAA"
	comSOA    = "com. 900 IN SOA a.gtld-servers.net. nstld.verisign-grs.com. 1 1800 900 604800 900"
)

// What counts as an answer: DS records of the name itself, with the
// registry's time to live when the signature gives it, or none with the
// parent zone's proof. Everything else is "the panel cannot tell", never
// "none": a resolver that drops DS records would otherwise pass for a domain
// that has none.
func TestLookupDSReadsOnlyAProvenAnswer(t *testing.T) {
	for _, c := range []struct {
		name              string
		rcode             int
		answer, authority []string
		records           int
		ttl               uint32
		fails             string
	}{
		{name: "one, signed", answer: []string{testDS, testDSSig}, records: 1, ttl: 86400},
		{name: "one, without its signature", answer: []string{testDS}, records: 1},
		{name: "in another case", answer: []string{strings.Replace(testDS, "example.com.", "Example.COM.", 1)}, records: 1},
		{name: "none, proven", authority: []string{comSOA}},
		{name: "no such name, proven", rcode: dns.RcodeNameError, authority: []string{comSOA}},
		{name: "none, by the root", rcode: dns.RcodeNameError, authority: []string{strings.Replace(comSOA, "com. 900", ". 900", 1)}},
		{name: "nothing at all", fails: errDSNoProof},
		{name: "no such name and no proof", rcode: dns.RcodeNameError, fails: errDSNoProof},
		{name: "another name's record", answer: []string{strings.Replace(testDS, "example.com.", "example.net.", 1)}, fails: errDSNoProof},
		{name: "another zone's proof", authority: []string{strings.Replace(comSOA, "com. 900", "net. 900", 1)}, fails: errDSNoProof},
		{name: "the domain's own zone", authority: []string{strings.Replace(comSOA, "com. 900", "example.com. 900", 1)}, fails: errDSOwnZone},
		{name: "SERVFAIL", rcode: dns.RcodeServerFailure, authority: []string{comSOA}, fails: "SERVFAIL"},
		{name: "REFUSED", rcode: dns.RcodeRefused, fails: "REFUSED"},
	} {
		t.Run(c.name, func(t *testing.T) {
			questions := make(chan *dns.Msg, 1)
			s := startDSServer(t, "127.0.0.1:0", func(_ string, q *dns.Msg) *dns.Msg {
				questions <- q.Copy()
				return dsAnswer(q, c.rcode, c.answer, c.authority)
			})
			got, err := resolverAt(t, s.port, "127.0.0.1").LookupDS(t.Context(), "example.com.")
			if c.fails == "" {
				if err != nil || len(got.records) != c.records || got.ttl != c.ttl {
					t.Fatalf("%+v %v", got, err)
				}
			} else {
				var dnsErr *net.DNSError
				if !errors.As(err, &dnsErr) || dnsErr.Err != c.fails || dnsErr.Server != "127.0.0.1:"+s.port || dnsProblem(err) != dnsFailed || len(got.records) != 0 {
					t.Fatalf("%+v %v", got, err)
				}
				if text := dnsErrorText(err, false); text != "lookup example.com.: "+c.fails {
					t.Fatalf("a customer reads %q", text)
				}
			}
			asked := <-questions
			if edns := asked.IsEdns0(); !asked.RecursionDesired || edns == nil || !edns.Do() || edns.UDPSize() != dsUDPSize {
				t.Fatalf("asked %v", asked)
			}
		})
	}
}

// An answer too long for one packet is asked for again by TCP.
func TestLookupDSAsksATruncatedAnswerAgainByTCP(t *testing.T) {
	s := startDSServer(t, "127.0.0.1:0", func(network string, q *dns.Msg) *dns.Msg {
		if network == "udp" {
			m := dsAnswer(q, dns.RcodeSuccess, nil, []string{comSOA})
			m.Truncated = true
			return m
		}
		return dsAnswer(q, dns.RcodeSuccess, []string{testDS}, nil)
	})
	got, err := resolverAt(t, s.port, "127.0.0.1").LookupDS(t.Context(), "example.com.")
	if err != nil || len(got.records) != 1 || s.udp.Load() != 1 || s.tcp.Load() != 1 {
		t.Fatalf("%+v %v, udp %d tcp %d", got, err, s.udp.Load(), s.tcp.Load())
	}
}

// A resolver that is silent, or proves nothing, is passed over for the next
// one; when none answers in the check's time, that is a timeout.
func TestLookupDSAsksTheNextResolver(t *testing.T) {
	good := startDSServer(t, "127.0.0.2:0", func(_ string, q *dns.Msg) *dns.Msg { return dsAnswer(q, dns.RcodeSuccess, []string{testDS}, nil) })
	empty := startDSServer(t, "127.0.0.3:"+good.port, func(_ string, q *dns.Msg) *dns.Msg { return dsAnswer(q, dns.RcodeSuccess, nil, nil) })
	silent := startDSServer(t, "127.0.0.4:"+good.port, func(string, *dns.Msg) *dns.Msg { return nil })
	got, err := resolverAt(t, good.port, "127.0.0.4", "127.0.0.3", "127.0.0.2").LookupDS(t.Context(), "example.com.")
	if err != nil || len(got.records) != 1 || silent.udp.Load() != 1 || empty.udp.Load() != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	// The last to prove nothing says why.
	if _, err = resolverAt(t, good.port, "127.0.0.3").LookupDS(t.Context(), "example.com."); dnsProblem(err) != dnsFailed {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = resolverAt(t, good.port, "127.0.0.4", "127.0.0.4", "127.0.0.4").LookupDS(ctx, "example.com.")
	if took := time.Since(start); dnsProblem(err) != dnsTimeout || took > 2*time.Second {
		t.Fatalf("%v after %v", err, took)
	}
	if text := dnsErrorText(err, false); text != "lookup example.com.: i/o timeout" {
		t.Fatalf("a customer reads %q", text)
	}
	// Nothing listens there: refused at once, and the server is named to an
	// admin only.
	if _, err = resolverAt(t, good.port, "127.0.0.9").LookupDS(t.Context(), "example.com."); err == nil || strings.Contains(dnsErrorText(err, false), "127.0.0.9") || !strings.Contains(dnsErrorText(err, true), "127.0.0.9") {
		t.Fatal(err)
	}
	// An answer to another question is none.
	other := startDSServer(t, "127.0.0.5:"+good.port, func(_ string, q *dns.Msg) *dns.Msg {
		m := dsAnswer(q, dns.RcodeSuccess, []string{testDS}, nil)
		m.Question[0].Name = "example.net."
		return m
	})
	if got, err = resolverAt(t, other.port, "127.0.0.5").LookupDS(t.Context(), "example.com."); err == nil || !strings.Contains(err.Error(), errDSMismatch) {
		t.Fatalf("%+v %v", got, err)
	}
	// Without a settings file, Go's resolver asks this machine; so does this.
	if _, err = (systemDNS{config: filepath.Join(t.TempDir(), "none"), port: good.port}).LookupDS(t.Context(), "example.com."); err == nil {
		t.Fatal("no resolver answered")
	}
}
