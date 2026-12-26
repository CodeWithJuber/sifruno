package hostaccounts

import (
	"testing"

	"sifruno/internal/plans"
)

// A named plan's bounds (internal/plans) are the broker's own, so a plan
// that saves can be applied.
func TestPlanBoundsAreTheBrokers(t *testing.T) {
	low := AccountLimits{plans.MinProcesses, plans.MinMemoryMiB, plans.MinCPUPercent, plans.MinIOMiB, plans.MinIOPS}
	high := AccountLimits{plans.MaxProcesses, plans.MaxMemoryMiB, plans.MaxCPUPercent, plans.MaxIOMiB, plans.MaxIOPS}
	if !validLimits(low) || !validLimits(high) {
		t.Fatal("the broker refuses a plan's bound")
	}
	if low != (AccountLimits{minLimitProcesses, minLimitMemoryMiB, minLimitCPUPercent, minLimitIOMiB, minLimitIOPS}) ||
		high != (AccountLimits{maxLimitProcesses, maxLimitMemoryMiB, maxLimitCPUPercent, maxLimitIOMiB, maxLimitIOPS}) {
		t.Fatal("a plan's bounds differ from the broker's")
	}
	if plans.MinDiskMiB < minQuotaMiB || plans.MaxDiskMiB > maxQuotaMiB {
		t.Fatal("a plan's disk bounds are outside the broker's")
	}
}
