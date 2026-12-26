package wizard

import (
	"strings"
	"testing"
)

func TestPlanQuota(t *testing.T) {
	plan := &Plan{Name: "Starter", DiskMiB: 4096}
	if q, about := planQuota(nil, 100, 2048); q != 2048 || about != "" {
		t.Fatalf("no plan: %d %q", q, about)
	}
	// The plan's disk, even below the old server's limit, when the website
	// uses less.
	if q, about := planQuota(plan, 3000, 10240); q != 4096 || about != "" {
		t.Fatalf("fits: %d %q", q, about)
	}
	if q, about := planQuota(plan, 5000, 0); q != migrationQuota(5000, 0) || !strings.Contains(about, "uses 5000 MiB") {
		t.Fatalf("too small: %d %q", q, about)
	}
}
