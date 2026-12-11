package alerts

import (
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The whole path on this machine: the evaluator with a disk at 91%, a
// local HTTPS receiver (a test certificate; loopback allowed by the
// test-only option), the JSON the receiver got, then the "resolved"
// message once the disk drops to 40%. Run with -v to see the bodies.
func TestDeliveryEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, raw)
		mu.Unlock()
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	sender := newSender(senderOptions{allowLoopback: true, roots: roots})

	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(srv.URL+"/services/SYNTHETIC"), 0); err != nil {
		t.Fatal(err)
	}
	disk := &fakeMonitor{percent: 91}
	clock := now
	e := NewEvaluator(s, []Check{DiskCheck{Monitor: disk}}, sender, "proof-host.example.test", func(l string) { t.Log(l) })
	e.now = func() time.Time { return clock }

	e.RunOnce(t.Context())
	clock = clock.Add(Interval)
	e.RunOnce(t.Context()) // the same finding: nothing sent
	disk.percent, clock = 40, clock.Add(Interval)
	e.RunOnce(t.Context())

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("received %d messages", len(bodies))
	}
	var first, second Message
	if json.Unmarshal(bodies[0], &first) != nil || json.Unmarshal(bodies[1], &second) != nil {
		t.Fatal("not JSON")
	}
	if len(first.New) != 1 || first.New[0].Title != "Volume 1 is 91% full" || len(second.Resolved) != 1 || len(second.New) != 0 {
		t.Fatalf("%+v %+v", first, second)
	}
	for i, raw := range bodies {
		if strings.Contains(string(raw), "SYNTHETIC") {
			t.Fatal("the message holds the address")
		}
		var pretty map[string]any
		_ = json.Unmarshal(raw, &pretty)
		out, _ := json.MarshalIndent(pretty, "", "  ")
		t.Logf("message %d received by the HTTPS receiver:\n%s", i+1, out)
	}
	r, _ := s.Read()
	t.Logf("last delivery kept: delivered=%v status=%d reason=%q", r.LastDelivery.Delivered, r.LastDelivery.Status, r.LastDelivery.Reason)
}
