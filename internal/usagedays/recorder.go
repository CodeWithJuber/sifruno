// Package usagedays records how much disk space and traffic each website
// uses day by day and month by month. The Panel helper counts a month's
// traffic and forgets the month before it; the panel asks for every
// website's use now and then, and writes down what was added since.
package usagedays

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/securestate"
)

const (
	// Interval is how often every website is read. What a website sends
	// between the last reading of a month and the month's end is lost.
	Interval = 15 * time.Minute
	// retryAfter is how soon a reading that failed is tried again, such as
	// the first one while the server starts.
	retryAfter = 2 * time.Minute
	readWait   = 2 * time.Minute
	// longGap is a time without a reading after which a new day's traffic is
	// said to include that of the days before it.
	longGap = 2 * time.Hour

	// ShownDays and ShownMonths are how much Read gives, this day and this
	// month included.
	ShownDays   = 30
	ShownMonths = 12
)

var accountName = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Usage reads every website's use in one request
// (hostaccounts.SiteToolsService).
type Usage interface {
	UsageAll(ctx context.Context) ([]hostaccounts.SiteUsage, error)
}

// Config is what a Recorder needs.
type Config struct {
	Dir   string
	Usage Usage
	Log   func(string)
	Now   func() time.Time // on the server's clock, whose days and months count
}

// Day is one day of a website.
type Day struct {
	Date      string // YYYY-MM-DD
	DiskBytes int64  // at the day's last reading
	// TrafficBytes is what the website sent that day; nil when it is not
	// known, because the traffic before the first reading was still being
	// counted.
	TrafficBytes *int64
	// Part: counting began during the day, so the day had more.
	Part bool
	// IncludesEarlier: the panel was off before, so the days before it are
	// counted in this one.
	IncludesEarlier bool
}

// Month is one month of a website.
type Month struct {
	Month            string // YYYY-MM
	HighestDiskBytes int64
	TrafficBytes     int64 // the whole month's, also from before the first reading
}

// History is what is known about one website, oldest first. A day or month
// without a reading is left out.
type History struct {
	Today  string // YYYY-MM-DD, on the server's clock
	Days   []Day
	Months []Month
}

// Recorder keeps the history.
type Recorder struct {
	config Config
	root   *os.Root

	// mu is held while files are read or changed, never while the Panel
	// helper is asked.
	mu sync.Mutex

	// Record's own.
	recorded time.Time       // the last one that worked, since the panel started
	told     map[string]bool // problems already logged
}

// Open makes a Recorder over the folder config.Dir.
func Open(config Config) (*Recorder, error) {
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Log == nil {
		config.Log = func(string) {}
	}
	dir, err := securestate.Dir(config.Dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Recorder{config: config, root: root, told: map[string]bool{}}, nil
}

// Run records every Interval until ctx ends.
func (r *Recorder) Run(ctx context.Context) {
	for {
		wait := Interval
		if !r.Record(ctx) {
			wait = retryAfter
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// problem logs a line once for as long as the problem lasts. Called by Record
// only.
func (r *Recorder) problem(key string, err error, line string) {
	if err == nil {
		delete(r.told, key)
		return
	}
	if !r.told[key] {
		r.told[key] = true
		r.config.Log("disk and traffic record: " + line + ": " + err.Error())
	}
}

// Record reads every website once, and says whether that worked. It is not
// for several callers at once.
func (r *Recorder) Record(ctx context.Context) bool {
	readCtx, cancel := context.WithTimeout(ctx, readWait)
	defer cancel()
	items, err := r.config.Usage.UsageAll(readCtx)
	if ctx.Err() != nil {
		return false
	}
	r.problem("read", err, "the websites' use could not be read")
	if err != nil {
		return false
	}
	now := r.config.Now()
	listed := make(map[string]bool, len(items))
	var unwritten error
	for _, u := range items {
		month, err := time.Parse("2006-01", u.TrafficMonth)
		if !accountName.MatchString(u.AccountID) || err != nil || u.DiskUsedKiB < 0 || u.TrafficBytes < 0 {
			continue
		}
		listed[u.AccountID] = true
		if err := r.add(u, monthKey(month), now); err != nil {
			unwritten = err
		}
	}
	r.problem("write", unwritten, "a website's use could not be written down")
	r.problem("remove", r.sweep(listed), "a deleted website's history could not be removed")
	r.recorded = now
	return true
}

// add writes one reading down.
func (r *Recorder) add(u hostaccounts.SiteUsage, month uint32, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	today := dayKey(now)
	var day, last slot
	raw, err := load(r.root, u.AccountID)
	switch {
	case err == nil:
		day, _ = dayRing.get(raw, today)
		if kept := monthRing.upTo(raw, month, monthSlots); len(kept) > 0 {
			last = kept[len(kept)-1]
		}
	case errors.Is(err, fs.ErrNotExist) && !r.recorded.IsZero():
		// A website made since the last reading: all it sent was since then.
		last = slot{key: month, flags: flagCounted, readAt: r.recorded.Unix()}
	case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errDamaged):
		return err
	}
	day, last = next(day, last, u, today, month, now.Unix())
	return store(r.root, u.AccountID, day, last)
}

// next is the day and the month after one more reading. day is this day's
// slot so far and last the newest month's, each empty when there is none.
//
// The Panel helper gives the month's total, and starts it at 0 with every
// month. What was added since the last reading is this day's, but only after
// a reading that had counted all there was: before that, the total still
// grows by traffic of the days before.
func next(day, last slot, u hostaccounts.SiteUsage, today, month uint32, at int64) (slot, slot) {
	total, disk := uint64(u.TrafficBytes), uint64(u.DiskUsedKiB)
	var added uint64
	switch {
	case !last.has(flagCounted):
	case month > last.key:
		added = total
	case month == last.key && total > last.traffic:
		// A total that fell was counted again from the logs.
		added = total - last.traffic
	}
	d := day
	if d.key != today {
		d = slot{key: today}
		if gap := at - last.readAt; added > 0 && gap > int64(longGap/time.Second) {
			d.flags |= flagEarlier
		}
	}
	d.disk, d.traffic, d.readAt = disk, d.traffic+added, at
	m := last
	if m.key != month {
		m = slot{key: month, flags: last.flags & flagCounted}
	}
	if u.TrafficComplete {
		m.flags |= flagCounted
	}
	if last.has(flagCounted) {
		d.flags |= flagCounted
	} else {
		// Nothing says what this day had before this reading.
		d.flags |= flagPart
	}
	m.disk, m.traffic, m.readAt = max(m.disk, disk), total, at
	return d, m
}

// sweep removes the files of websites that are no longer there.
func (r *Recorder) sweep(listed map[string]bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	dir, err := r.root.Open(".")
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return err
	}
	var failed error
	for _, name := range names {
		id := strings.TrimSuffix(name, ".tmp")
		if !accountName.MatchString(id) || listed[id] && id == name {
			continue
		}
		if err := r.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = err
		}
	}
	return failed
}

// Read gives one website's history. An account without a reading has none.
func (r *Recorder) Read(id string) (History, error) {
	now := r.config.Now()
	out := History{Today: now.Format("2006-01-02")}
	if !accountName.MatchString(id) {
		return out, nil
	}
	r.mu.Lock()
	raw, err := load(r.root, id)
	r.mu.Unlock()
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errDamaged) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for _, s := range dayRing.upTo(raw, dayKey(now), ShownDays) {
		d := Day{Date: dayOf(s.key), DiskBytes: int64(s.disk) << 10, Part: s.has(flagPart), IncludesEarlier: s.has(flagEarlier)}
		if s.has(flagCounted) {
			d.TrafficBytes = new(int64(s.traffic))
		}
		out.Days = append(out.Days, d)
	}
	for _, s := range monthRing.upTo(raw, monthKey(now), ShownMonths) {
		out.Months = append(out.Months, Month{Month: monthOf(s.key), HighestDiskBytes: int64(s.disk) << 10, TrafficBytes: int64(s.traffic)})
	}
	return out, nil
}

// Close lets the folder go.
func (r *Recorder) Close() error { return r.root.Close() }
