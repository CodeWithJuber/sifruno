package siteuse

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

const (
	// Interval is how often every account is read.
	Interval = time.Minute
	// flushEvery is how often the history is written.
	flushEvery = 5 * time.Minute
	// maxGap is the longest time between two readings that still gives a
	// rate: past it the readings say nothing about any one minute.
	maxGap = 5 * time.Minute
	// freshFor is how old the last reading may be and still be "now".
	freshFor = 3 * Interval
	// markFor is how long a website stays marked in the list after it was
	// held back or ran out of memory.
	markFor = time.Hour
	// MaxAccounts bounds the memory and disk the record takes: 4096 files
	// of FileSize bytes are about 70 MB.
	MaxAccounts = 4096
	// maxPending bounds the finished buckets kept while the disk refuses
	// writes.
	maxPending = 48
	// throttledPeriodsPerSecond: the CPU limit is counted in periods of
	// 100ms (systemd's default), ten a second. A reading counts as held
	// back when at least one period in ten since the last one was: a single
	// short burst is normal for PHP and slows nobody.
	throttledPeriodsPerSecond = 1.0
)

var accountName = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Accounts lists the hosting accounts (hostaccounts.Service).
type Accounts interface {
	List(ctx context.Context) ([]hostaccounts.Account, error)
}

// Config is what a Monitor needs. Dir "" keeps no history on disk.
type Config struct {
	Root     string
	Dir      string
	Accounts Accounts
	Log      func(string)
	Now      func() time.Time
}

// Reading is what one account used at one time.
type Reading struct {
	At time.Time
	// Running is false when the account has no slice: nothing of it runs.
	Running bool
	// CPUPercent is the average since the reading before, 100 for one CPU's
	// full time; nil when there was none to compare with.
	CPUPercent *float64
	Memory     uint64 // bytes, file cache left out
	Cache      uint64 // bytes of file cache the limit also counts
	Processes  uint64
	HeldBack   bool
}

// Point is one bucket of the history.
type Point struct {
	Start          time.Time
	CPUAverage     *float64
	CPUHighest     *float64
	MemoryAverage  uint64
	MemoryHighest  uint64
	HeldBackMinute int
	OOMKills       int
}

// Series is a day or a week of points, oldest first. A time without a point
// was not measured: the panel was not running.
type Series struct {
	Step            time.Duration
	Points          []Point
	HeldBackMinutes int
	OOMKills        int
}

// Use is everything known about one account.
type Use struct {
	// Available is false on a server without cgroup v2: nothing is measured.
	Available bool
	Now       *Reading
	Day, Week Series
}

type account struct {
	uid int
	// prev is the last reading, if prevAt is set; a slice that was not
	// there reads as all zeros, so the next reading counts from zero.
	prev          counters
	prevAt        time.Time
	now           *Reading
	day, week     bucket
	done          []placed // finished buckets not yet written
	held, outOfIt time.Time
}

// Monitor samples every account and keeps the record.
type Monitor struct {
	config Config
	root   *os.Root // the history folder, nil when it is not used

	mu       sync.Mutex
	accounts map[string]*account
	listed   map[string]bool // nil until the account list was read once
	// told holds the problems already logged, so each is logged once until
	// it goes away.
	told map[string]bool
}

// New makes a Monitor. An error says the history cannot be kept; the Monitor
// is usable all the same and keeps what it can in memory.
func New(config Config) (*Monitor, error) {
	if config.Root == "" {
		config.Root = DefaultRoot
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Log == nil {
		config.Log = func(string) {}
	}
	m := &Monitor{config: config, accounts: map[string]*account{}, told: map[string]bool{}}
	if config.Dir == "" {
		return m, nil
	}
	dir, err := securestate.Dir(config.Dir)
	if err != nil {
		return m, err
	}
	if m.root, err = os.OpenRoot(dir); err != nil {
		m.root = nil
		return m, err
	}
	return m, nil
}

// Run reads every account each Interval and writes the history now and then,
// and once more when ctx ends, until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	written := m.config.Now()
	for {
		m.Sample(ctx)
		if m.config.Now().Sub(written) >= flushEvery {
			m.Flush()
			written = m.config.Now()
		}
		select {
		case <-ctx.Done():
			m.Flush()
			return
		case <-tick.C:
		}
	}
}

// problem logs a line once for as long as the problem lasts.
func (m *Monitor) problem(key string, err error, line string) {
	if err == nil {
		delete(m.told, key)
		return
	}
	if !m.told[key] {
		m.told[key] = true
		m.config.Log("CPU and memory record: " + line + ": " + err.Error())
	}
}

// Sample reads every account once.
func (m *Monitor) Sample(ctx context.Context) {
	if !available(m.config.Root) {
		m.mu.Lock()
		m.problem("cgroup", errors.New(m.config.Root+" is not a cgroup v2 hierarchy"), "nothing is measured")
		m.mu.Unlock()
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := m.config.Accounts.List(listCtx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	m.problem("list", err, "the hosting accounts could not be listed")
	if err != nil {
		return
	}
	// The files are small and in the kernel's memory, so one pass over every
	// account is quick enough to hold the lock.
	listed := make(map[string]bool, len(list))
	var unread error
	for _, a := range list {
		if len(listed) == MaxAccounts {
			break
		}
		if !accountName.MatchString(a.ID) || a.UID <= 0 {
			continue
		}
		listed[a.ID] = true
		c, err := readSlice(m.config.Root, a.UID)
		if err != nil && !errors.Is(err, errNotLoaded) {
			unread = err
			continue
		}
		m.record(a.ID, a.UID, c, err == nil, m.config.Now())
	}
	m.problem("read", unread, "an account's use could not be read")
	m.listed = listed
	for id := range m.accounts {
		if !listed[id] {
			delete(m.accounts, id)
			m.remove(id)
		}
	}
}

func (m *Monitor) remove(name string) {
	if m.root == nil {
		return
	}
	err := m.root.Remove(name)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	m.problem("remove", err, "a deleted website's history could not be removed")
}

// entry is the account's record, made from its file when it is new here, so a
// restarted panel goes on filling the bucket it was filling.
func (m *Monitor) entry(id string, uid int, at time.Time) *account {
	a := m.accounts[id]
	if a != nil && a.uid == uid {
		return a
	}
	a = &account{uid: uid}
	m.accounts[id] = a
	if m.root == nil {
		return a
	}
	raw, err := load(m.root, id)
	if err != nil {
		return a
	}
	for _, b := range dayRing.buckets(raw) {
		if b.start == startOf(at, dayStep) {
			a.day = b
		}
	}
	for _, b := range weekRing.buckets(raw) {
		if b.start == startOf(at, weekStep) {
			a.week = b
		}
	}
	return a
}

func startOf(at time.Time, step int) uint32 {
	s := at.Unix()
	return uint32(s - s%int64(step))
}

// grown is how much a counter rose. One that fell belongs to a slice made
// again since the last reading, and counts from zero.
func grown(before, after uint64) uint64 {
	if after < before {
		return after
	}
	return after - before
}

func (m *Monitor) record(id string, uid int, c counters, running bool, at time.Time) {
	a := m.entry(id, uid, at)
	r := &Reading{At: at, Running: running, Memory: c.memory, Cache: c.cache, Processes: c.processes}
	var cpu *float64
	var oom uint64
	elapsed := at.Sub(a.prevAt)
	switch {
	case !a.prevAt.IsZero() && elapsed > 0 && elapsed <= maxGap:
		if running {
			v := float64(grown(a.prev.cpuUsec, c.cpuUsec)) / float64(elapsed.Microseconds()) * 100
			cpu = &v
			oom = grown(a.prev.oomKills, c.oomKills)
			periods := grown(a.prev.throttled, c.throttled)
			r.HeldBack = periods > 0 && float64(periods) >= elapsed.Seconds()*throttledPeriodsPerSecond
		} else {
			cpu = new(float64)
		}
	case !running:
		cpu = new(float64)
	}
	r.CPUPercent = cpu
	a.now, a.prev, a.prevAt = r, c, at
	if r.HeldBack {
		a.held = at
	}
	if oom > 0 {
		a.outOfIt = at
	}
	add := func(b *bucket, ring ring) {
		start := startOf(at, ring.step)
		if b.start != start {
			if b.samples > 0 && m.root != nil {
				a.done = append(a.done, placed{ring, *b})
				if len(a.done) > maxPending {
					a.done = a.done[len(a.done)-maxPending:]
				}
			}
			*b = bucket{start: start}
		}
		if b.samples == math.MaxUint16 {
			return
		}
		b.samples++
		kib := min(c.memory>>10, math.MaxUint32)
		b.memSum += kib
		b.memMax = max(b.memMax, uint32(kib))
		if cpu != nil {
			tenths := uint32(min(max(*cpu*10, 0)+0.5, 1e6))
			b.cpuN++
			b.cpuSum += tenths
			b.cpuMax = max(b.cpuMax, tenths)
		}
		if r.HeldBack {
			b.held++
		}
		b.oom = uint16(min(uint64(b.oom)+oom, math.MaxUint16))
	}
	// Without a folder the finished buckets have nowhere to stay, and only
	// the current ones are known.
	add(&a.day, dayRing)
	add(&a.week, weekRing)
}

// Flush writes what changed to the history and removes the files of accounts
// that no longer exist. It never fails the caller: a disk that refuses is
// logged, and the finished buckets are kept for the next time.
func (m *Monitor) Flush() {
	if m.root == nil {
		return
	}
	type job struct {
		id    string
		items []placed
		done  int
	}
	m.mu.Lock()
	jobs := make([]job, 0, len(m.accounts))
	for id, a := range m.accounts {
		j := job{id: id, items: slices.Clone(a.done), done: len(a.done)}
		for _, p := range []placed{{dayRing, a.day}, {weekRing, a.week}} {
			if p.b.samples > 0 {
				j.items = append(j.items, p)
			}
		}
		jobs = append(jobs, j)
	}
	listed := m.listed
	m.mu.Unlock()
	var failed error
	written := map[string]int{}
	for _, j := range jobs {
		if err := store(m.root, j.id, j.items); err != nil {
			failed = err
			continue
		}
		written[j.id] = j.done
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.problem("write", failed, "the history could not be written")
	for id, n := range written {
		if a := m.accounts[id]; a != nil {
			a.done = a.done[min(n, len(a.done)):]
		} else {
			m.remove(id) // deleted while it was being written
		}
	}
	// Files of accounts deleted while the panel was not running. Only after
	// the account list was read: without it every file would look orphaned.
	if listed == nil {
		return
	}
	dir, err := m.root.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		id := strings.TrimSuffix(name, ".tmp")
		if accountName.MatchString(id) && (!listed[id] || name != id) {
			m.remove(name)
		}
	}
}

// Use is what is known about one account. It reads the account's file without
// the lock, so a slow disk delays only the caller.
func (m *Monitor) Use(id string) Use {
	now := m.config.Now()
	u := Use{Available: available(m.config.Root)}
	day, week := map[uint32]bucket{}, map[uint32]bucket{}
	if !accountName.MatchString(id) {
		return u
	}
	if m.root != nil {
		if raw, err := load(m.root, id); err == nil {
			for _, b := range dayRing.buckets(raw) {
				day[b.start] = b
			}
			for _, b := range weekRing.buckets(raw) {
				week[b.start] = b
			}
		}
	}
	m.mu.Lock()
	if a := m.accounts[id]; a != nil {
		if a.now != nil && now.Sub(a.now.At) <= freshFor {
			reading := *a.now
			u.Now = &reading
		}
		for _, p := range a.done {
			if p.ring == dayRing {
				day[p.b.start] = p.b
			} else {
				week[p.b.start] = p.b
			}
		}
		if a.day.samples > 0 {
			day[a.day.start] = a.day
		}
		if a.week.samples > 0 {
			week[a.week.start] = a.week
		}
	}
	m.mu.Unlock()
	u.Day = series(day, now, dayStep, daySlots)
	u.Week = series(week, now, weekStep, shownWeek)
	return u
}

// series are the buckets of the last count steps, oldest first.
func series(buckets map[uint32]bucket, now time.Time, step, count int) Series {
	out := Series{Step: time.Duration(step) * time.Second, Points: []Point{}}
	last := startOf(now, step)
	for i := count - 1; i >= 0; i-- {
		b, ok := buckets[last-uint32(i*step)]
		if !ok {
			continue
		}
		p := Point{
			Start:         time.Unix(int64(b.start), 0).UTC(),
			MemoryAverage: b.memSum / uint64(b.samples) << 10, MemoryHighest: uint64(b.memMax) << 10,
			HeldBackMinute: int(b.held), OOMKills: int(b.oom),
		}
		if b.cpuN > 0 {
			average, highest := float64(b.cpuSum)/float64(b.cpuN)/10, float64(b.cpuMax)/10
			p.CPUAverage, p.CPUHighest = &average, &highest
		}
		out.HeldBackMinutes += p.HeldBackMinute
		out.OOMKills += p.OOMKills
		out.Points = append(out.Points, p)
	}
	return out
}

// Marks says whether the account was held back by its CPU limit, or had a
// process stopped for memory, within the last hour. It reads no file.
func (m *Monitor) Marks(id string) (cpu, memory bool) {
	now := m.config.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[id]
	if a == nil {
		return false, false
	}
	return !a.held.IsZero() && now.Sub(a.held) <= markFor, !a.outOfIt.IsZero() && now.Sub(a.outOfIt) <= markFor
}
