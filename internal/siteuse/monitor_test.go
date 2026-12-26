package siteuse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

const (
	alpha = "0123456789abcdef0123456789abcdef"
	beta  = "fedcba9876543210fedcba9876543210"
)

type accounts struct {
	list  []hostaccounts.Account
	err   error
	calls int
}

func (a *accounts) List(context.Context) ([]hostaccounts.Account, error) {
	a.calls++
	return slices.Clone(a.list), a.err
}

// slice writes the files of one user slice as a 5.14 kernel writes them.
type slice struct {
	usage, throttled, oom, hit, anon, shmem, file, reclaimable, kernel, pids uint64
}

func write(t *testing.T, root string, uid int, s slice) {
	t.Helper()
	dir := sliceDir(root, uid)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// memory.stat's "file" holds shmem too, which is on the anon LRU lists.
	current := s.anon + s.shmem + s.file + s.reclaimable + s.kernel
	for name, text := range map[string]string{
		"cpu.stat":       fmt.Sprintf("usage_usec %d\nuser_usec %d\nsystem_usec 0\nnr_periods 9000\nnr_throttled %d\nthrottled_usec %d\n", s.usage, s.usage, s.throttled, s.throttled*40000),
		"memory.current": fmt.Sprintf("%d\n", current),
		"memory.stat":    fmt.Sprintf("anon %d\nfile %d\nkernel_stack 16384\nshmem %d\ninactive_anon %d\nactive_anon 0\ninactive_file %d\nactive_file %d\nslab_reclaimable %d\nslab_unreclaimable 4096\n", s.anon, s.file+s.shmem, s.shmem, s.anon+s.shmem, s.file-s.file/2, s.file/2, s.reclaimable),
		"memory.events":  fmt.Sprintf("low 0\nhigh 0\nmax 7\noom %d\noom_kill %d\n", s.hit, s.oom),
		"pids.current":   fmt.Sprintf("%d\n", s.pids),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func cgroupRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.controllers"), []byte("cpu memory pids\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return root
}

type lab struct {
	t        *testing.T
	root     string
	dir      string
	at       time.Time
	accounts *accounts
	logged   []string
	m        *Monitor
}

func newLab(t *testing.T) *lab {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := &lab{t: t, root: cgroupRoot(t), dir: filepath.Join(base, "resource-use"),
		at:       time.Date(2026, 12, 26, 10, 0, 10, 0, time.UTC),
		accounts: &accounts{list: []hostaccounts.Account{{ID: alpha, UID: 20000}, {ID: beta, UID: 20001}}}}
	l.open()
	return l
}

func (l *lab) open() {
	m, err := New(Config{Root: l.root, Dir: l.dir, Accounts: l.accounts, Now: func() time.Time { return l.at }, Log: func(s string) { l.logged = append(l.logged, s) }})
	if err != nil {
		l.t.Fatal(err)
	}
	l.m = m
}

func (l *lab) minute() {
	l.at = l.at.Add(time.Minute)
	l.m.Sample(context.Background())
}

func (l *lab) now(id string) Reading {
	l.t.Helper()
	u := l.m.Use(id)
	if u.Now == nil {
		l.t.Fatalf("no reading for %s", id)
	}
	return *u.Now
}

func percent(t *testing.T, r Reading) float64 {
	t.Helper()
	if r.CPUPercent == nil {
		t.Fatal("no CPU rate")
	}
	return *r.CPUPercent
}

func TestReadsASlice(t *testing.T) {
	root := cgroupRoot(t)
	write(t, root, 20000, slice{usage: 123456, throttled: 7, oom: 2, hit: 1, anon: 100 << 20, shmem: 8 << 20, file: 300 << 20, reclaimable: 4 << 20, kernel: 2 << 20, pids: 5})
	got, err := readSlice(root, 20000)
	if err != nil {
		t.Fatal(err)
	}
	want := counters{cpuUsec: 123456, throttled: 7, oomKills: 2, limitHits: 1, memory: 110 << 20, cache: 304 << 20, processes: 5}
	if got != want {
		t.Fatalf("read %+v, want %+v", got, want)
	}
	if _, err := readSlice(root, 20001); !errors.Is(err, errNotLoaded) {
		t.Fatalf("a missing slice: %v", err)
	}
	// A file that is not what the kernel writes is not zero use.
	if err := os.WriteFile(filepath.Join(sliceDir(root, 20000), "memory.current"), []byte("max\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSlice(root, 20000); err == nil || errors.Is(err, errNotLoaded) {
		t.Fatalf("a damaged file: %v", err)
	}
}

func TestRatesAndMarks(t *testing.T) {
	l := newLab(t)
	s := slice{usage: 5e6, anon: 50 << 20, pids: 2}
	write(t, l.root, 20000, s)
	l.m.Sample(context.Background())
	if l.now(alpha).CPUPercent != nil {
		t.Fatal("the first reading of a running slice has nothing to compare with")
	}
	if r := l.now(beta); r.Running || percent(t, r) != 0 || r.Memory != 0 {
		t.Fatalf("an account with no slice: %+v", r)
	}
	// Half a CPU for a minute, held back in 120 periods, one process killed.
	s.usage, s.throttled, s.oom, s.hit = s.usage+30e6, 120, 1, 1
	write(t, l.root, 20000, s)
	l.minute()
	r := l.now(alpha)
	if percent(t, r) != 50 || !r.HeldBack || r.Memory != 50<<20 {
		t.Fatalf("after a busy minute: %+v", r)
	}
	if marks := l.m.Marks(alpha); marks != (Marks{CPU: true, Memory: true}) {
		t.Fatal("not marked", marks)
	}
	if l.m.Marks(beta) != (Marks{}) {
		t.Fatal("the other website is marked")
	}
	// A short burst is not "held back".
	s.usage, s.throttled = s.usage+6e6, s.throttled+3
	write(t, l.root, 20000, s)
	l.minute()
	if r = l.now(alpha); percent(t, r) != 10 || r.HeldBack {
		t.Fatalf("a short burst: %+v", r)
	}
	// The slice was unloaded and made again: the counters start from 0.
	write(t, l.root, 20000, slice{usage: 12e6, anon: 1 << 20, pids: 1})
	l.minute()
	if r = l.now(alpha); percent(t, r) != 20 {
		t.Fatalf("counter gone backwards: %v", *r.CPUPercent)
	}
	if err := os.RemoveAll(sliceDir(l.root, 20000)); err != nil {
		t.Fatal(err)
	}
	l.minute()
	if r = l.now(alpha); r.Running || percent(t, r) != 0 {
		t.Fatalf("unloaded: %+v", r)
	}
	// What a slice has counted when it comes back, it used since that reading.
	write(t, l.root, 20000, slice{usage: 24e6, oom: 1, hit: 1, pids: 1})
	l.minute()
	if r = l.now(alpha); percent(t, r) != 40 {
		t.Fatalf("loaded again: %v", *r.CPUPercent)
	}
	// 120 and 3 periods of 100ms.
	day := l.m.Use(alpha).Day
	if day.OOMKills != 2 || day.ServerOOMKills != 0 || day.HeldBack != 12300*time.Millisecond {
		t.Fatalf("day: %d kills, held %v", day.OOMKills, day.HeldBack)
	}
	l.at = l.at.Add(2 * time.Hour)
	if l.m.Marks(alpha) != (Marks{}) {
		t.Fatal("a mark stayed past its hour")
	}
	// Too long since the last reading: no rate, not an average of two hours.
	l.m.Sample(context.Background())
	if l.now(alpha).CPUPercent != nil {
		t.Fatal("a rate across a gap")
	}
}

func TestServerShortOfMemoryIsNotTheLimit(t *testing.T) {
	l := newLab(t)
	s := slice{pids: 3}
	write(t, l.root, 20000, s)
	l.m.Sample(context.Background())
	s.oom = 2 // killed, and no limit of the slice was reached
	write(t, l.root, 20000, s)
	l.minute()
	day := l.m.Use(alpha).Day
	if day.OOMKills != 0 || day.ServerOOMKills != 2 || l.m.Marks(alpha) != (Marks{ServerMemory: true}) {
		t.Fatalf("%+v %+v", day, l.m.Marks(alpha))
	}
	l.m.Flush()
	l.open()
	if got := l.m.Use(alpha).Week; got.ServerOOMKills != 2 || got.OOMKills != 0 {
		t.Fatalf("not kept apart in the file: %+v", got)
	}
}

// What the kernel counted is kept across a gap of any length, in the time it
// was held back and not one minute a reading.
func TestCountsAcrossAGap(t *testing.T) {
	l := newLab(t)
	s := slice{pids: 1}
	write(t, l.root, 20000, s)
	l.m.Sample(context.Background())
	s.throttled, s.oom, s.hit = 90, 4, 2
	write(t, l.root, 20000, s)
	l.at = l.at.Add(time.Hour)
	l.m.Sample(context.Background())
	if day := l.m.Use(alpha).Day; day.OOMKills != 4 || day.HeldBack != 9*time.Second {
		t.Fatalf("%d kills, held %v", day.OOMKills, day.HeldBack)
	}
	if r := l.now(alpha); r.CPUPercent != nil || r.HeldBack {
		t.Fatalf("a rate across a gap: %+v", r)
	}
}

func TestASliceWithNothingInItIsNotRunning(t *testing.T) {
	l := newLab(t)
	write(t, l.root, 20000, slice{usage: 1e6, file: 1 << 20})
	l.m.Sample(context.Background())
	if l.now(alpha).Running {
		t.Fatal("an empty slice is called running")
	}
}

func TestAccountListIsAskedSparinglyAndKept(t *testing.T) {
	l := newLab(t)
	write(t, l.root, 20000, slice{pids: 1})
	for range 11 {
		l.minute()
	}
	if l.accounts.calls != 3 {
		t.Fatal("asked", l.accounts.calls, "times in 11 minutes")
	}
	// The account service fails: the last good list goes on.
	l.accounts.err = errors.New("no broker")
	for range 10 {
		l.minute()
	}
	if l.now(alpha).At != l.at {
		t.Fatal("sampling stopped with the account list")
	}
	// A website made meanwhile is asked for, and the list is read again.
	l.accounts.err = nil
	l.accounts.list = append(l.accounts.list, hostaccounts.Account{ID: strings.Repeat("a", 32), UID: 20002})
	l.minute()
	l.accounts.list = append(l.accounts.list, hostaccounts.Account{ID: strings.Repeat("b", 32), UID: 20003})
	l.m.Use(strings.Repeat("b", 32))
	l.minute()
	if l.m.Use(strings.Repeat("b", 32)).Now == nil {
		t.Fatal("a new website waits for the next list")
	}
}

// Nothing on the disk is touched while the list of websites would wait.
func TestDiskWorkHoldsNoLockMarksNeeds(t *testing.T) {
	l := newLab(t)
	touched := 0
	l.m.beforeDisk = func() {
		touched++
		if !l.m.mu.TryLock() {
			t.Fatal("the disk is touched under the lock Marks takes")
		}
		l.m.mu.Unlock()
	}
	l.m.Sample(context.Background())
	l.m.Flush()
	l.m.Use(alpha)
	l.accounts.list = l.accounts.list[:1]
	l.at = l.at.Add(listEvery)
	l.m.Sample(context.Background())
	if touched < 6 {
		t.Fatal(touched)
	}
}

func TestABucketWrittenWhileItIsReadIsNotLost(t *testing.T) {
	l := newLab(t)
	l.m.Sample(context.Background())
	l.at = l.at.Add(5 * time.Minute)
	l.m.Sample(context.Background()) // the first bucket is finished, not written
	l.m.beforeDisk = func() {
		l.m.beforeDisk = nil
		l.m.Flush()
	}
	if n := len(l.m.Use(alpha).Day.Points); n != 2 {
		t.Fatal(n, "points")
	}
}

func TestAnEmptyMarkerIsMadeAgain(t *testing.T) {
	l := newLab(t)
	marker := filepath.Join(l.dir, ".sifruno-state")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	l.open()
	if raw, err := os.ReadFile(marker); err != nil || len(raw) == 0 {
		t.Fatal("not made again", err)
	}
	// With something else in the folder it is left to be looked at.
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.dir, "other"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Root: l.root, Dir: l.dir, Accounts: l.accounts}); err == nil {
		t.Fatal("a folder with other things in it was taken over")
	}
}

func TestHistorySurvivesARestart(t *testing.T) {
	l := newLab(t)
	s := slice{anon: 10 << 20, pids: 1}
	write(t, l.root, 20000, s)
	l.m.Sample(context.Background())
	for i := range 8 {
		s.usage += 6e6 * uint64(i%2+1)
		write(t, l.root, 20000, s)
		l.minute()
	}
	before := l.m.Use(alpha)
	l.m.Flush()
	l.open()
	after := l.m.Use(alpha)
	if after.Now != nil {
		t.Fatal("a restarted panel has no reading yet")
	}
	if len(before.Day.Points) != 2 || len(after.Day.Points) != 2 || len(after.Week.Points) != 1 {
		t.Fatalf("points: %d before, %d after, %d week", len(before.Day.Points), len(after.Day.Points), len(after.Week.Points))
	}
	p := after.Week.Points[0]
	if p.CPUAverage == nil || *p.CPUAverage != 15 || *p.CPUHighest != 20 || p.MemoryHighest != 10<<20 || p.MemoryAverage != 10<<20 {
		t.Fatalf("hour: %+v %v", p, *p.CPUAverage)
	}
	// The restarted panel goes on with the bucket it was filling.
	l.minute()
	if got := l.m.Use(alpha).Week.Points[0]; *got.CPUAverage != 15 || got.Start != p.Start {
		t.Fatalf("after one more reading with no rate: %v", *got.CPUAverage)
	}
	l.m.Flush()
	if raw, err := load(l.m.root, alpha); err != nil || weekRing.buckets(raw)[0].samples != 10 {
		t.Fatalf("the hour's samples: %v", err)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{l.dir: 0700, filepath.Join(l.dir, alpha): 0600} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode {
				t.Fatalf("%s: %v %v", path, info.Mode(), err)
			}
		}
	}
}

func TestHistoryIsBounded(t *testing.T) {
	l := newLab(t)
	l.m.Sample(context.Background())
	// Ten days of readings, one a bucket, written as they go.
	for i := range 10 * 24 * 12 {
		l.at = l.at.Add(5 * time.Minute)
		l.m.Sample(context.Background())
		if i%40 == 0 {
			l.m.Flush()
		}
	}
	l.m.Flush()
	info, err := os.Stat(filepath.Join(l.dir, alpha))
	if err != nil || info.Size() != int64(FileSize) {
		t.Fatal("size", info.Size(), err)
	}
	u := l.m.Use(alpha)
	if len(u.Day.Points) != daySlots || len(u.Week.Points) != shownWeek {
		t.Fatalf("%d day points, %d week points", len(u.Day.Points), len(u.Week.Points))
	}
	for i := 1; i < len(u.Day.Points); i++ {
		if !u.Day.Points[i].Start.After(u.Day.Points[i-1].Start) {
			t.Fatal("not in order of time")
		}
	}
	// A week later nothing of it is drawn.
	l.at = l.at.Add(9 * 24 * time.Hour)
	if u = l.m.Use(alpha); len(u.Day.Points)+len(u.Week.Points) != 0 {
		t.Fatal("old buckets drawn")
	}
}

func TestNumberOfAccountsIsBounded(t *testing.T) {
	l := newLab(t)
	l.accounts.list = nil
	for i := range MaxAccounts + 5 {
		l.accounts.list = append(l.accounts.list, hostaccounts.Account{ID: fmt.Sprintf("%032x", i), UID: 20000 + i})
	}
	l.m.Sample(context.Background())
	if len(l.m.accounts) != MaxAccounts {
		t.Fatal(len(l.m.accounts))
	}
}

func TestDamagedHistory(t *testing.T) {
	l := newLab(t)
	write(t, l.root, 20000, slice{anon: 1 << 20, pids: 1})
	for _, damage := range []string{"", "not a history", magic + strings.Repeat("x", FileSize-len(magic)), strings.Repeat("\x00", FileSize+1)} {
		if err := os.WriteFile(filepath.Join(l.dir, alpha), []byte(damage), 0600); err != nil {
			t.Fatal(err)
		}
		l.open()
		if u := l.m.Use(alpha); len(u.Day.Points)+len(u.Week.Points) != 0 {
			t.Fatal("drew a damaged file")
		}
		l.minute()
		l.m.Flush()
		if u := l.m.Use(alpha); len(u.Day.Points) == 0 {
			t.Fatal("a damaged file was not replaced")
		}
		l.open()
		if u := l.m.Use(alpha); len(u.Day.Points) != 1 {
			t.Fatal("the new file does not hold the reading")
		}
		l.at = l.at.Add(time.Hour)
	}
	// One damaged bucket costs that bucket only.
	l.open()
	l.minute()
	l.at = l.at.Add(5 * time.Minute)
	l.m.Sample(context.Background())
	l.m.Flush()
	path := filepath.Join(l.dir, alpha)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	points := len(l.m.Use(alpha).Day.Points)
	raw[dayRing.place(startOf(l.at, dayStep))+12]++
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	l.open()
	if got := len(l.m.Use(alpha).Day.Points); got != points-1 {
		t.Fatalf("%d points, want %d", got, points-1)
	}
}

func TestDeletedAccountLosesItsHistory(t *testing.T) {
	l := newLab(t)
	l.m.Sample(context.Background())
	l.m.Flush()
	there := func(id string) bool { _, err := os.Stat(filepath.Join(l.dir, id)); return err == nil }
	if !there(alpha) || !there(beta) {
		t.Fatal("no files")
	}
	// A list that cannot be read deletes nothing.
	l.accounts.err = errors.New("the broker is restarting")
	l.open()
	l.minute()
	l.m.Flush()
	if !there(alpha) || !there(beta) {
		t.Fatal("history lost without an account list")
	}
	l.accounts.err = nil
	l.minute()
	l.accounts.list = l.accounts.list[:1]
	// Until the list is asked for again the file stays; a failed ask keeps it.
	l.accounts.err = errors.New("no broker")
	l.at = l.at.Add(listEvery)
	l.minute()
	l.m.Flush()
	if !there(beta) {
		t.Fatal("history lost without an account list")
	}
	l.accounts.err = nil
	l.minute()
	l.m.Flush()
	if there(beta) || !there(alpha) {
		t.Fatal("a deleted account keeps its history, or another lost it")
	}
	// Deleted while the panel was not running.
	l.accounts.list = nil
	l.open()
	l.minute()
	l.m.Flush()
	if there(alpha) {
		t.Fatal("an orphan file stayed")
	}
	if _, err := os.Stat(filepath.Join(l.dir, ".sifruno-state")); err != nil {
		t.Fatal("the folder's marker was removed")
	}
}

func TestADiskThatRefusesFailsNothing(t *testing.T) {
	l := newLab(t)
	// A folder where the account's file goes: nothing can be written there,
	// also by root.
	if err := os.MkdirAll(filepath.Join(l.dir, alpha, "x"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, l.root, 20000, slice{anon: 1 << 20, pids: 1})
	l.m.Sample(context.Background())
	for range 100 {
		l.at = l.at.Add(time.Hour)
		l.m.Sample(context.Background())
		l.m.Flush()
	}
	if n := len(l.m.accounts[alpha].done); n != maxPending {
		t.Fatal("kept", n)
	}
	if len(l.logged) != 1 {
		t.Fatalf("logged %d lines: %v", len(l.logged), l.logged)
	}
	if u := l.m.Use(alpha); u.Now == nil || len(u.Week.Points) == 0 {
		t.Fatal("what is in memory is still shown")
	}
}

func TestNoCgroupTwoIsNotZeroUse(t *testing.T) {
	l := newLab(t)
	if err := os.Remove(filepath.Join(l.root, "cgroup.controllers")); err != nil {
		t.Fatal(err)
	}
	l.m.Sample(context.Background())
	if u := l.m.Use(alpha); u.Available || u.Now != nil {
		t.Fatalf("%+v", u)
	}
}

func TestAStaleReadingIsNotNow(t *testing.T) {
	l := newLab(t)
	l.m.Sample(context.Background())
	l.at = l.at.Add(10 * time.Minute)
	if l.m.Use(alpha).Now != nil {
		t.Fatal("a ten minute old reading is shown as now")
	}
}

func TestRunWritesWhenItStops(t *testing.T) {
	l := newLab(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); l.m.Run(ctx) }()
	for start := time.Now(); l.m.Use(alpha).Now == nil; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("never sampled")
		}
	}
	cancel()
	<-done
	if _, err := os.Stat(filepath.Join(l.dir, alpha)); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkSample2000(b *testing.B) {
	root := b.TempDir()
	_ = os.WriteFile(filepath.Join(root, "cgroup.controllers"), nil, 0644)
	list := &accounts{}
	for i := range 2000 {
		list.list = append(list.list, hostaccounts.Account{ID: fmt.Sprintf("%032x", i), UID: 20000 + i})
		dir := sliceDir(root, 20000+i)
		_ = os.MkdirAll(dir, 0755)
		for name, text := range map[string]string{"cpu.stat": "usage_usec 1\n", "memory.current": "1\n", "memory.stat": "anon 1\n", "memory.events": "oom_kill 0\n", "pids.current": "1\n"} {
			_ = os.WriteFile(filepath.Join(dir, name), []byte(text), 0644)
		}
	}
	base, _ := filepath.EvalSymlinks(b.TempDir())
	m, err := New(Config{Root: root, Dir: filepath.Join(base, "h"), Accounts: list})
	if err != nil {
		b.Fatal(err)
	}
	b.Run("sample", func(b *testing.B) {
		for b.Loop() {
			m.Sample(context.Background())
		}
	})
	b.Run("flush", func(b *testing.B) {
		for b.Loop() {
			m.Flush()
		}
	})
}
