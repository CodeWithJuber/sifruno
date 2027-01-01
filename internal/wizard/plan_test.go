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
	if q, about := planQuota(plan, 5000, 0); q != migrationQuota(5000, 0) || !strings.Contains(about, "uses 5000 MB") {
		t.Fatalf("too small: %d %q", q, about)
	}
	// 3687 MiB leaves less than a tenth of 4096 free: a website that uses that
	// much gets more, even when its old limit was the same.
	if q, about := planQuota(plan, 3686, 0); q != 4096 || about != "" {
		t.Fatalf("just fits: %d %q", q, about)
	}
	if q, about := planQuota(plan, 3687, 4096); q != 2*3687+256 || !strings.Contains(about, "uses 3687 MB") {
		t.Fatalf("less than a tenth free: %d %q", q, about)
	}
}
