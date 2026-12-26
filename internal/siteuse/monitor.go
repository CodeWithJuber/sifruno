package siteuse

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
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
	// listEvery is how often the account list is asked for again: the
	// account service checks every account to answer it.
	listEvery = 5 * time.Minute
	// flushEvery is how often the history is written.
	flushEvery = 5 * time.Minute
	// maxGap is the longest time between two readings that still gives a
	// CPU rate: past it the readings say nothing about any one minute. What
	// is counted (held back, stopped) is kept across any gap.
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
	// The CPU limit is counted in periods of 100ms (systemd's default).
	throttledPeriod = 100 * time.Millisecond
	// A reading says "held back" when at least one period in ten since the
	// last one was, one a second: a single short burst is normal for PHP and
	// slows nobody.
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
	Start         time.Time
	CPUAverage    *float64
	CPUHighest    *float64
	MemoryAverage uint64
	MemoryHighest uint64
	HeldBack      time.Duration
	// OOMKills were stopped at the website's memory limit, ServerOOMKills
	// because the server ran short.
	OOMKills       int
	ServerOOMKills int
}

// Series is a day or a week of points, oldest first. A time without a point
// was not measured: the panel was not running.
type Series struct {
	Step           time.Duration
	Points         []Point
	HeldBack       time.Duration
	OOMKills       int
	ServerOOMKills int
}

// Marks is what happened to an account within the last hour.
type Marks struct{ CPU, Memory, ServerMemory bool }

// Use is everything known about one account.
type Use struct {
	// Available is false on a server without cgroup v2: nothing is measured.
	Available bool
	// At is the time the answer was made, on the server's clock.
	At        time.Time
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
	serverShort   time.Time
}

// Monitor samples every account and keeps the record.
type Monitor struct {
	config Config
	root   *os.Root // the history folder, nil when it is not used

	// work is held by Sample and Flush, which do all the disk work and are
	// the only ones to change what is below. mu is held only to change it or
	// to read it from Use and Marks, never across a file: the list of
	// websites waits for Marks.
	work     sync.Mutex
	mu       sync.Mutex
	accounts map[string]*account
	listed   map[string]bool // nil until the account list was read once
	wanted   bool            // an account not in the list was asked about
	list     []hostaccounts.Account
	listedAt time.Time
	// told holds the problems already logged, so each is logged once until
	// it goes away.
	told map[string]bool
	// beforeDisk is called before the history folder is touched; tests only.
	beforeDisk func()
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
	if err := dropEmptyMarker(config.Dir); err != nil {
		return m, err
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

// dropEmptyMarker removes the folder's marker when a disk that was full left
// it empty and nothing else is in the folder, so that it is made again.
func dropEmptyMarker(dir string) error {
	marker := filepath.Join(dir, ".sifruno-state")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 || securestate.CheckPath(marker) != nil {
		return nil // securestate.Dir says what is wrong, if anything
	}
	if items, err := os.ReadDir(dir); err != nil || len(items) != 1 {
		return nil
	}
	return os.Remove(marker)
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

// accountList is the account list, asked for again only now and then. When
// that fails, the last good one is used. Called with work held.
func (m *Monitor) accountList(ctx context.Context) []hostaccounts.Account {
	m.mu.Lock()
	wanted := m.wanted
	m.wanted = false
	m.mu.Unlock()
	if m.list != nil && !wanted && m.config.Now().Sub(m.listedAt) < listEvery {
		return m.list
	}
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	list, err := m.config.Accounts.List(listCtx)
	if ctx.Err() != nil {
		return nil
	}
	m.problem("list", err, "the hosting accounts could not be listed")
	if err == nil {
		m.list, m.listedAt = slices.Clip(list), m.config.Now()
		if m.list == nil {
			m.list = []hostaccounts.Account{}
		}
	}
	return m.list
}

// Sample reads every account once.
func (m *Monitor) Sample(ctx context.Context) {
	m.work.Lock()
	defer m.work.Unlock()
	if !available(m.config.Root) {
		m.problem("cgroup", errors.New(m.config.Root+" is not a cgroup v2 hierarchy"), "nothing is measured")
		return
	}
	list := m.accountList(ctx)
	if list == nil {
		return
	}
	type reading struct {
		id     string
		c      counters
		loaded bool
		at     time.Time
		fresh  *account // made from its file, for an account new here
	}
	listed := make(map[string]bool, len(list))
	readings := make([]reading, 0, len(list))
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
		r := reading{id: a.ID, c: c, loaded: err == nil, at: m.config.Now()}
		if old := m.accounts[a.ID]; old == nil || old.uid != a.UID {
			r.fresh = m.entry(a.ID, a.UID, r.at)
		}
		readings = append(readings, r)
	}
	m.problem("read", unread, "an account's use could not be read")
	var gone []string
	m.mu.Lock()
	for _, r := range readings {
		if r.fresh != nil {
			m.accounts[r.id] = r.fresh
		}
		m.record(m.accounts[r.id], r.c, r.loaded, r.at)
	}
	m.listed = listed
	for id := range m.accounts {
		if !listed[id] {
			delete(m.accounts, id)
			gone = append(gone, id)
		}
	}
	m.mu.Unlock()
	for _, id := range gone {
		m.remove(id)
	}
}

func (m *Monitor) disk() {
	if m.beforeDisk != nil {
		m.beforeDisk()
	}
}

func (m *Monitor) remove(name string) {
	if m.root == nil {
		return
	}
	m.disk()
	err := m.root.Remove(name)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	m.problem("remove", err, "a deleted website's history could not be removed")
}

// entry is a new record for an account, made from its file, so a restarted
// panel goes on filling the bucket it was filling.
func (m *Monitor) entry(id string, uid int, at time.Time) *account {
	a := &account{uid: uid}
	if m.root == nil {
		return a
	}
	m.disk()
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

// record adds one reading to an account. loaded is whether the slice exists;
// one that does not reads as all zeros. Called with mu held.
func (m *Monitor) record(a *account, c counters, loaded bool, at time.Time) {
	// A slice can stay for a while with nothing left in it.
	r := &Reading{At: at, Running: loaded && c.processes > 0, Memory: c.memory, Cache: c.cache, Processes: c.processes}
	var cpu *float64
	var periods, kills, serverKills uint64
	elapsed := at.Sub(a.prevAt)
	since := !a.prevAt.IsZero() && elapsed > 0
	if since && loaded {
		periods = grown(a.prev.throttled, c.throttled)
		// A kill is the website's limit only when that limit was reached.
		if n := grown(a.prev.oomKills, c.oomKills); grown(a.prev.limitHits, c.limitHits) > 0 {
			kills = n
		} else {
			serverKills = n
		}
	}
	switch {
	case since && elapsed <= maxGap && loaded:
		v := float64(grown(a.prev.cpuUsec, c.cpuUsec)) / float64(elapsed.Microseconds()) * 100
		cpu = &v
		r.HeldBack = periods > 0 && float64(periods) >= elapsed.Seconds()*throttledPeriodsPerSecond
	case !loaded:
		cpu = new(float64)
	}
	r.CPUPercent = cpu
	a.now, a.prev, a.prevAt = r, c, at
	if r.HeldBack {
		a.held = at
	}
	if kills > 0 {
		a.outOfIt = at
	}
	if serverKills > 0 {
		a.serverShort = at
	}
	sum := func(have uint16, more uint64) uint16 {
		return uint16(min(uint64(have)+min(more, math.MaxUint16), math.MaxUint16))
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
		b.held, b.oom, b.oomHost = sum(b.held, periods), sum(b.oom, kills), sum(b.oomHost, serverKills)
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
	m.work.Lock()
	defer m.work.Unlock()
	var failed error
	for id, a := range m.accounts {
		items := slices.Clone(a.done)
		for _, p := range []placed{{dayRing, a.day}, {weekRing, a.week}} {
			if p.b.samples > 0 {
				items = append(items, p)
			}
		}
		m.disk()
		if err := store(m.root, id, items); err != nil {
			failed = err
			continue
		}
		m.mu.Lock()
		a.done = nil
		m.mu.Unlock()
	}
	m.problem("write", failed, "the history could not be written")
	// Files of accounts deleted while the panel was not running. Only after
	// the account list was read: without it every file would look orphaned.
	if m.listed == nil {
		return
	}
	m.disk()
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
		if accountName.MatchString(id) && (!m.listed[id] || name != id) {
			m.remove(name)
		}
	}
}

// Use is what is known about one account. It reads the account's file without
// a lock, so a slow disk delays only the caller. What is in memory is copied
// first: a bucket written and forgotten meanwhile is then in the file.
func (m *Monitor) Use(id string) Use {
	now := m.config.Now()
	u := Use{Available: available(m.config.Root), At: now}
	if !accountName.MatchString(id) {
		return u
	}
	var held []placed
	m.mu.Lock()
	if a := m.accounts[id]; a != nil {
		if a.now != nil && now.Sub(a.now.At) <= freshFor {
			reading := *a.now
			u.Now = &reading
		}
		held = append(slices.Clone(a.done), placed{dayRing, a.day}, placed{weekRing, a.week})
	} else if m.listed != nil && !m.listed[id] {
		m.wanted = true // a website made since the list was read
	}
	m.mu.Unlock()
	day, week := map[uint32]bucket{}, map[uint32]bucket{}
	if m.root != nil {
		m.disk()
		if raw, err := load(m.root, id); err == nil {
			for _, b := range dayRing.buckets(raw) {
				day[b.start] = b
			}
			for _, b := range weekRing.buckets(raw) {
				week[b.start] = b
			}
		}
	}
	for _, p := range held {
		switch {
		case p.b.samples == 0:
		case p.ring == dayRing:
			day[p.b.start] = p.b
		default:
			week[p.b.start] = p.b
		}
	}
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
			HeldBack: time.Duration(b.held) * throttledPeriod, OOMKills: int(b.oom), ServerOOMKills: int(b.oomHost),
		}
		if b.cpuN > 0 {
			average, highest := float64(b.cpuSum)/float64(b.cpuN)/10, float64(b.cpuMax)/10
			p.CPUAverage, p.CPUHighest = &average, &highest
		}
		out.HeldBack += p.HeldBack
		out.OOMKills += p.OOMKills
		out.ServerOOMKills += p.ServerOOMKills
		out.Points = append(out.Points, p)
	}
	return out
}

// Marks says what happened to the account within the last hour. It reads no
// file.
func (m *Monitor) Marks(id string) Marks {
	now := m.config.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[id]
	if a == nil {
		return Marks{}
	}
	within := func(t time.Time) bool { return !t.IsZero() && now.Sub(t) <= markFor }
	return Marks{CPU: within(a.held), Memory: within(a.outOfIt), ServerMemory: within(a.serverShort)}
}
