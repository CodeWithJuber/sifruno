//go:build linux

package hostaccounts

import (
	"fmt"
	"slices"
	"testing"
)

// What root's xfs_quota is asked: a disk limit has no soft limit under it,
// and taking an earlier one off names nothing else, so it cannot change a
// disk limit.
func TestDiskLimitHasNoSoftLimit(t *testing.T) {
	if got, want := setQuotaArgs(20001, 200, "/home"), []string{"-x", "-c", "limit -u bsoft=0 bhard=200m 20001", "/home"}; !slices.Equal(got, want) {
		t.Fatalf("argv %q", got)
	}
	if got := removeSoftQuotasArgs(nil, "/home"); got != nil {
		t.Fatalf("no websites: %q", got)
	}
	for _, c := range []struct{ users, runs int }{{1, 1}, {softQuotaBatch, 1}, {softQuotaBatch + 1, 2}} {
		var uids []int
		var want [][]string
		for i := range c.users {
			uids = append(uids, 20001+i)
			if i%softQuotaBatch == 0 {
				want = append(want, []string{"-x"})
			}
			want[len(want)-1] = append(want[len(want)-1], "-c", fmt.Sprintf("limit -u bsoft=0 %d", 20001+i))
		}
		for i := range want {
			want[i] = append(want[i], "/home")
		}
		got := removeSoftQuotasArgs(uids, "/home")
		if len(got) != c.runs || !slices.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Fatalf("%d users: %d runs, argv %q", c.users, len(got), got)
		}
	}
}
