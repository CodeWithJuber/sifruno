package alerts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
)

func openLimits(t *testing.T) *LimitStore {
	t.Helper()
	s, err := OpenLimits(filepath.Join(realTempDir(t), "alerts"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLimitsAreKept(t *testing.T) {
	s := openLimits(t)
	if r, err := s.Read(); err != nil || r.Revision != 0 || r.Limits != (Limits{85, 80, 80}) {
		t.Fatalf("at first: %+v %v", r, err)
	}
	mine := Limits{Disk: 70, WebsiteDisk: 90, WebsiteTraffic: 99}
	if r, err := s.Save(mine, 0); err != nil || r.Revision != 1 || r.Limits != mine {
		t.Fatalf("saved: %+v %v", r, err)
	}
	again, err := OpenLimits(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := again.Read(); err != nil || r.Revision != 1 || r.Limits != mine || again.InUse() != mine {
		t.Fatalf("after a restart: %+v %v", r, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(s.Path()); err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%v %v", info, err)
		}
	}
	if r, err := s.Save(StandardLimits(), 0); !errors.Is(err, ErrStale) || r.Limits != mine {
		t.Fatalf("stale: %+v %v", r, err)
	}
	for field, l := range map[string]Limits{"disk": {49, 80, 80}, "website_disk": {85, 100, 80}, "website_traffic": {85, 80, 0}} {
		var wrong *LimitError
		if _, err := s.Save(l, 1); !errors.As(err, &wrong) || wrong.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
	if r, _ := s.Read(); r.Revision != 1 || r.Limits != mine {
		t.Fatalf("a refused save changed them: %+v", r)
	}
}

// A damaged file never silences an alert: the checks go by the standard
// limits, and the file is left for the admin to look at.
func TestDamagedLimits(t *testing.T) {
	s := openLimits(t)
	for _, raw := range []string{"{", `{"version":2,"disk":85,"website_disk":80,"website_traffic":80,"revision":1}`, `{"version":1,"disk":5,"website_disk":80,"website_traffic":80,"revision":1}`, `{"version":1,"disk":85,"website_disk":80,"website_traffic":80,"revision":1,"more":1}`, `{"version":1}`} {
		if err := os.WriteFile(s.Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", raw, err)
		}
		if _, err := s.Save(StandardLimits(), 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("saved over %s: %v", raw, err)
		}
		if s.InUse() != StandardLimits() {
			t.Errorf("%s: %+v in use", raw, s.InUse())
		}
		if kept, _ := os.ReadFile(s.Path()); string(kept) != raw {
			t.Errorf("replaced: %s", kept)
		}
	}
}

func keysFrom(t *testing.T, c Check) []string {
	t.Helper()
	found, err := c.Run(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, f := range found {
		keys = append(keys, f.Key)
	}
	return keys
}

func TestChecksGoByTheLimits(t *testing.T) {
	s := openLimits(t)
	save := func(l Limits) {
		t.Helper()
		r, err := s.Read()
		if err == nil {
			_, err = s.Save(l, r.Revision)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, append([]string{}, want...)) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	var sites []Website
	usage := &fakeUsage{}
	for id, percent := range map[string]int64{"a60": 60, "b85": 85, "c100": 100} {
		sites = append(sites, Website{ID: id, Domain: id + ".example.com", Plan: "Starter"})
		usage.items = append(usage.items, hostaccounts.SiteUsage{AccountID: id, DiskUsedKiB: percent << 14, DiskLimitKiB: 100 << 14, TrafficBytes: percent << 30})
	}
	slices.SortFunc(sites, func(a, b Website) int { return slices.Compare([]byte(a.ID), []byte(b.ID)) })
	var seen []WebsiteSpace
	volume := DiskCheck{Monitor: &fakeMonitor{percent: 80}, Limits: s}
	disk := WebsiteDiskCheck{Websites: &fakeWebsites{sites: sites}, Usage: usage, Limits: s, Seen: func(read []WebsiteSpace) { seen = read }}
	traffic := WebsiteTrafficCheck{Websites: &fakeWebsites{sites: sites}, Usage: usage, Limits: s, Plans: fakePlans{saved: plans.Saved{Plans: []plans.Plan{{Name: "Starter", Most: plans.Counts{TrafficGiB: 100}}}}}}

	expect("standard volume", keysFrom(t, volume))
	expect("standard disk", keysFrom(t, disk), "website-disk:b85:near", "website-disk:c100:full")
	expect("standard traffic", keysFrom(t, traffic), "website-traffic:b85:near", "website-traffic:c100:over")
	customers := slices.Clone(seen)

	save(Limits{Disk: 80, WebsiteDisk: 60, WebsiteTraffic: 60})
	expect("lower volume", keysFrom(t, volume), "disk:disk-1")
	expect("lower disk", keysFrom(t, disk), "website-disk:a60:near", "website-disk:b85:near", "website-disk:c100:full")
	expect("lower traffic", keysFrom(t, traffic), "website-traffic:a60:near", "website-traffic:b85:near", "website-traffic:c100:over")
	if !slices.Equal(seen, customers) {
		t.Errorf("lower limits changed what customers are told: %+v", seen)
	}

	save(Limits{Disk: 81, WebsiteDisk: 99, WebsiteTraffic: 99})
	expect("higher volume", keysFrom(t, volume))
	expect("higher disk", keysFrom(t, disk), "website-disk:c100:full")
	expect("higher traffic", keysFrom(t, traffic), "website-traffic:c100:over")
	if !slices.Equal(seen, customers) {
		t.Errorf("higher limits changed what customers are told: %+v", seen)
	}

	// Full is a finding at every limit, also where the last megabyte that
	// cannot be used is more than the limit leaves.
	disk.Websites = &fakeWebsites{sites: []Website{{ID: "small", Domain: "small.example.com"}}}
	disk.Usage = &fakeUsage{items: []hostaccounts.SiteUsage{{AccountID: "small", DiskUsedKiB: 20*1024 - 1000, DiskLimitKiB: 20 * 1024}}}
	expect("a small full one", keysFrom(t, disk), "website-disk:small:full")
}
