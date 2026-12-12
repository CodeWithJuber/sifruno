package alerts

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitebackups"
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

// hostingSources are the three new checks' sources, each set to need
// attention: shop.example.com near its disk limit, its hosting account
// waiting for a check, and the last restore test failed on it.
type hostingSources struct {
	websites *fakeWebsites
	usage    *fakeUsage
	accounts *fakeAccounts
	tests    *fakeRestoreTests
}

func newHostingSources() (hostingSources, []Check) {
	id := site('a')
	s := hostingSources{
		websites: &fakeWebsites{sites: []Website{{ID: id, Domain: "shop.example.com"}}},
		usage:    &fakeUsage{items: []hostaccounts.SiteUsage{{AccountID: id, DiskUsedKiB: 870 << 10, DiskLimitKiB: gibKiB}}},
		accounts: &fakeAccounts{list: []hostaccounts.Account{{ID: id, Domain: "shop.example.com", State: "recovery_required"}}},
		tests: &fakeRestoreTests{last: &sitebackups.RestoreDrill{AccountID: id, Domain: "shop.example.com", CheckedAt: now.Add(-9 * time.Hour),
			Message: "The drill could not restore the latest backup. The backup may be damaged or out of reach. Make a new backup and run the drill again; open Technical details for restic's message."}},
	}
	return s, []Check{WebsiteDiskCheck{Websites: s.websites, Usage: s.usage}, RecoveryCheck{Accounts: s.accounts, Jobs: fakeJobs{id}}, RestoreTestCheck{Tests: s.tests}}
}

func keysOf(fs []Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Key)
	}
	sort.Strings(out)
	return out
}

// The evaluator with the three new checks: one message for what appears,
// nothing while a source cannot be read (the earlier findings are kept),
// news when a website goes from near to full, and one message when all
// clears.
func TestHostingChecksThroughTheEvaluator(t *testing.T) {
	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(secretHook), 0); err != nil {
		t.Fatal(err)
	}
	src, checks := newHostingSources()
	id := site('a')
	clock := now
	d := &recorder{}
	var lines []string
	e := NewEvaluator(s, checks, d, "host1", func(l string) { lines = append(lines, l) })
	e.now = func() time.Time { return clock }

	e.RunOnce(t.Context())
	want := []string{"recovery:" + id, "restore-test:" + id, "website-disk:" + id + ":near"}
	if d.count() != 1 || !reflect.DeepEqual(keysOf(d.last().New), want) || len(d.last().Resolved) != 0 {
		t.Fatalf("first: %d %+v", d.count(), d.sent)
	}

	// Each source fails or is gone: the findings are kept, nothing is sent.
	src.usage.err = errors.New("the account service did not answer")
	src.accounts.err = errors.New("the account service did not answer")
	clock = clock.Add(Interval)
	e.RunOnce(t.Context())
	if r, _ := s.Read(); d.count() != 1 || !reflect.DeepEqual(keysOf(r.Current), want) {
		t.Fatalf("kept: %d %+v", d.count(), r.Current)
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "website-disk check") || !strings.Contains(lines[1], "recovery check") {
		t.Fatalf("log: %q", lines)
	}

	// Back, and the website is now full: news, under a new key.
	src.usage.err, src.accounts.err = nil, nil
	src.usage.items[0].DiskUsedKiB = gibKiB
	clock = clock.Add(Interval)
	e.RunOnce(t.Context())
	if d.count() != 2 || !reflect.DeepEqual(keysOf(d.last().New), []string{"website-disk:" + id + ":full"}) || !reflect.DeepEqual(keysOf(d.last().Resolved), []string{"website-disk:" + id + ":near"}) {
		t.Fatalf("full: %+v", d.last())
	}
	r, _ := s.Read()
	for _, f := range r.Current {
		if f.Kind == KindRecovery && !f.Since.Equal(now) {
			t.Fatalf("the recovery finding's since moved: %+v", f)
		}
	}

	// Space freed, the account checked, a later restore test passed.
	src.usage.items[0].DiskUsedKiB = gibKiB / 4
	src.accounts.list[0].State = "active"
	src.tests.last = &sitebackups.RestoreDrill{AccountID: id, Domain: "shop.example.com", Passed: true, CheckedAt: clock}
	clock = clock.Add(Interval)
	e.RunOnce(t.Context())
	if d.count() != 3 || len(d.last().New) != 0 || !reflect.DeepEqual(keysOf(d.last().Resolved), []string{"recovery:" + id, "restore-test:" + id, "website-disk:" + id + ":full"}) ||
		!strings.HasPrefix(d.last().Text, "Sifruno on host1: 3 things no longer need attention.") {
		t.Fatalf("resolved: %+v", d.last())
	}
}

// The new findings reach a real HTTPS receiver in the same body as every
// other finding: text, server, new and resolved, and in new each finding's
// key, kind, title, detail, since and website. Run with -v to see it.
func TestHostingFindingsReachTheWebhookInTheSameShape(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, raw)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	sender := newSender(senderOptions{allowLoopback: true, roots: roots})

	s := openStore(t)
	if _, err := s.SaveSettings(true, ptr(srv.URL+"/services/SYNTHETIC"), 0); err != nil {
		t.Fatal(err)
	}
	_, checks := newHostingSources()
	e := NewEvaluator(s, checks, sender, "proof-host.example.test", func(l string) { t.Log(l) })
	e.now = func() time.Time { return now }
	e.RunOnce(t.Context())

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("received %d messages", len(bodies))
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(bodies[0], &top); err != nil {
		t.Fatal(err)
	}
	if got := sortedKeys(top); !reflect.DeepEqual(got, []string{"new", "resolved", "server", "text"}) || string(top["resolved"]) != "[]" {
		t.Fatalf("top-level keys: %v", got)
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(top["new"], &items); err != nil || len(items) != 3 {
		t.Fatalf("new: %s %v", top["new"], err)
	}
	kinds := map[string]bool{}
	for _, item := range items {
		if got := sortedKeys(item); !reflect.DeepEqual(got, []string{"detail", "key", "kind", "since", "title", "website"}) {
			t.Fatalf("finding keys: %v", got)
		}
		var kind string
		_ = json.Unmarshal(item["kind"], &kind)
		kinds[kind] = true
	}
	if !kinds[KindWebsiteDisk] || !kinds[KindRecovery] || !kinds[KindRestoreTest] {
		t.Fatalf("kinds: %v", kinds)
	}
	var m Message
	_ = json.Unmarshal(bodies[0], &m)
	for _, title := range []string{"- Needs attention: shop.example.com has used 84% of its disk space", "- Needs attention: The hosting account of shop.example.com needs a check", "- Needs attention: The last restore test failed on shop.example.com"} {
		if !strings.Contains(m.Text, title) {
			t.Fatalf("text lacks %q: %q", title, m.Text)
		}
	}
	if !strings.HasPrefix(m.Text, "Sifruno on proof-host.example.test: 3 things need attention.") || strings.Contains(string(bodies[0]), "SYNTHETIC") {
		t.Fatalf("text: %q", m.Text)
	}
	var pretty map[string]any
	_ = json.Unmarshal(bodies[0], &pretty)
	out, _ := json.MarshalIndent(pretty, "", "  ")
	t.Logf("message received by the HTTPS receiver:\n%s", out)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
