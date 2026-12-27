package dnssecond

import (
	"context"
	"net"
	"slices"
	"sync"
	"testing"

	"github.com/miekg/dns"
)

// server is a name server on loopback that answers the SOA of the zones it
// holds, with their serials, and drops its first drop questions.
type server struct {
	mu      sync.Mutex
	serials map[string]uint32
	drop    int
	address string
}

func start(t *testing.T, serials map[string]uint32) *server {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{serials: serials, address: conn.LocalAddr().String()}
	up := make(chan struct{})
	running := &dns.Server{PacketConn: conn, NotifyStartedFunc: func() { close(up) }, Handler: dns.HandlerFunc(s.answer)}
	go running.ActivateAndServe()
	<-up
	t.Cleanup(func() { running.Shutdown() })
	return s
}

func (s *server) answer(w dns.ResponseWriter, q *dns.Msg) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drop > 0 {
		s.drop--
		return
	}
	m := new(dns.Msg)
	m.SetReply(q)
	name := q.Question[0].Name
	if serial, ok := s.serials[name]; ok {
		m.Authoritative = true
		m.Answer = append(m.Answer, &dns.SOA{Hdr: dns.RR_Header{Name: name, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 60},
			Ns: "ns1.example.test.", Mbox: "hostmaster.example.test.", Serial: serial})
	} else {
		m.Rcode = dns.RcodeRefused
	}
	w.WriteMsg(m)
}

func check(t *testing.T, local, second map[string]uint32, domains ...string) Reading {
	t.Helper()
	a, b := start(t, local), start(t, second)
	c := New("198.51.100.20", func(context.Context) ([]string, error) { return domains, nil })
	c.local, c.second = a.address, b.address
	status, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func TestSerialsDecideWhetherTheSecondServerIsInStep(t *testing.T) {
	local := map[string]uint32{"a.test.": 5, "b.test.": 7}
	got := check(t, local, map[string]uint32{catalog: 1, "a.test.": 5, "b.test.": 7}, "a.test", "b.test", "nozone.test")
	if got.State != InStep || got.Zones != 2 || len(got.Behind) != 0 || !got.Listed {
		t.Fatalf("%+v", got)
	}
	// b has an older copy, a is not there, gone.test is still answered
	// though this server hosts no zone for it.
	got = check(t, local, map[string]uint32{catalog: 1, "b.test.": 6, "gone.test.": 3}, "gone.test", "b.test", "a.test")
	if got.State != Behind || !slices.Equal(got.Behind, []string{"a.test", "b.test", "gone.test"}) {
		t.Fatalf("%+v", got)
	}
	// Without the list of zones it is behind, also with no zone yet.
	got = check(t, map[string]uint32{}, map[string]uint32{})
	if got.State != Behind || got.Listed {
		t.Fatalf("%+v", got)
	}
}

func TestOneLostPacketSaysNothing(t *testing.T) {
	a := start(t, map[string]uint32{"a.test.": 5})
	b := start(t, map[string]uint32{catalog: 1, "a.test.": 5})
	b.drop = 1
	c := New("198.51.100.20", func(context.Context) ([]string, error) { return []string{"a.test"}, nil })
	c.local, c.second = a.address, b.address
	got, err := c.Status(context.Background())
	if err != nil || got.State != InStep {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestASilentServerDoesNotAnswer(t *testing.T) {
	a := start(t, map[string]uint32{"a.test.": 5})
	b := start(t, map[string]uint32{})
	b.drop = 1000
	c := New("198.51.100.20", func(context.Context) ([]string, error) { return []string{"a.test"}, nil })
	c.local, c.second = a.address, b.address
	got, err := c.Status(context.Background())
	if err != nil || got.State != NoAnswer || got.Address != "198.51.100.20" {
		t.Fatalf("%+v %v", got, err)
	}
	// The reading is kept: no new questions.
	b.mu.Lock()
	b.drop = 0
	b.mu.Unlock()
	if again, _ := c.Status(context.Background()); again.State != NoAnswer {
		t.Fatalf("%+v", again)
	}
}

func TestThisServerNotAnsweringIsNoReading(t *testing.T) {
	a := start(t, map[string]uint32{})
	a.drop = 1000
	b := start(t, map[string]uint32{catalog: 1})
	c := New("198.51.100.20", func(context.Context) ([]string, error) { return []string{"a.test"}, nil })
	c.local, c.second = a.address, b.address
	if got, err := c.Status(context.Background()); err == nil {
		t.Fatalf("%+v", got)
	}
}
