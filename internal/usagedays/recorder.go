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
	// between the last reading of a month and the month's end is lost: minutes
	// as a rule, and days when the panel was off.
	Interval = 15 * time.Minute
	// retryAfter is how soon a reading that failed is tried again, such as
	// the first one while the server starts.
	retryAfter = 2 * time.Minute
	// longGap is a time without a reading after which a new day's traffic is
	// said to include that of days before it.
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
	// Part: not the whole day's, because counting began during it or had to
	// begin again.
	Part bool
	// IncludesEarlier: the panel was off before, so days before it, of the
	// same month, are counted in this one.
	IncludesEarlier bool
}

// Month is one month of a website.
type Month struct {
	Month            string // YYYY-MM
	HighestDiskBytes int64
	TrafficBytes     int64 // up to its last reading, also from before the first one
}

// History is what is known about one website, oldest first. A day or month
// without a reading is left out.
type History struct {
	Today string // YYYY-MM-DD, on the server's clock
	// Since is the first day something is known of, also one before the days
	// and months given here: the day itself, or the first of its month. Empty
	// when nothing is known.
	Since  string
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
	before   map[string]bool // the websites it listed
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
	// The Panel helper's client sets its own time limit.
	items, err := r.config.Usage.UsageAll(ctx)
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
		if !accountName.MatchString(u.AccountID) {
			continue
		}
		listed[u.AccountID] = true // whatever its numbers say, it is there
		month, err := time.Parse("2006-01", u.TrafficMonth)
		if err != nil || u.DiskUsedKiB < 0 || u.TrafficBytes < 0 {
			continue
		}
		if err := r.add(u, monthKey(month), now); err != nil {
			unwritten = err
		}
	}
	r.problem("write", unwritten, "a website's use could not be written down")
	r.problem("remove", r.sweep(listed), "a deleted website's history could not be removed")
	r.recorded, r.before = now, listed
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
		// Every reading writes a day and a month. When only one of them has the
		// last reading, the other was lost: how far the month was counted is
		// not known then, or not what today had.
		if kept := dayRing.upTo(raw, today, daySlots); len(kept) > 0 && kept[len(kept)-1].readAt > last.readAt {
			last = slot{readAt: kept[len(kept)-1].readAt}
		} else if day.key == 0 && last.readAt != 0 && dayKey(time.Unix(last.readAt, 0).In(now.Location())) == today {
			day = slot{key: today, flags: flagPart}
		}
	case errors.Is(err, fs.ErrNotExist) && r.before != nil && !r.before[u.AccountID]:
		// A website made since the last reading: all it sent was since then.
		// One that was there before and has no file is another matter: the file
		// was lost, or could not be written.
		last = slot{key: month, flags: flagCounted, readAt: r.recorded.Unix()}
	case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errDamaged):
		return err
	}
	day, last = next(day, last, u, month, now)
	return store(r.root, u.AccountID, day, last)
}

// next is the day and the month after one more reading. day is this day's
// slot so far and last the newest month's, each empty when there is none.
//
// The Panel helper gives the month's total, and starts it at 0 with every
// month. What was added since the last reading is this day's, but only after
// a reading that had counted all there was: before that, the total still
// grows by traffic of the days before.
func next(day, last slot, u hostaccounts.SiteUsage, month uint32, now time.Time) (slot, slot) {
	total, disk, today, at := uint64(u.TrafficBytes), uint64(u.DiskUsedKiB), dayKey(now), now.Unix()
	counted := last.has(flagCounted)
	// since is when what is new began to be sent. The rest of an earlier month
	// is not in the total any more.
	since := time.Unix(last.readAt, 0).In(now.Location())
	if first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()); month > last.key && since.Before(first) {
		since = first
	}
	var added uint64
	switch {
	case !counted:
	case month > last.key:
		added = total
	case month == last.key && total > last.total:
		added = total - last.total
	}
	d := day
	if d.key != today {
		d = slot{key: today}
		if added > 0 && now.Sub(since) > longGap && dayKey(since) != today {
			d.flags |= flagEarlier
		}
	}
	d.disk, d.traffic, d.readAt = disk, d.traffic+added, at
	if counted {
		d.flags |= flagCounted
	} else {
		// Nothing says what this day had before this reading.
		d.flags |= flagPart
	}
	m := last
	if m.key != month {
		m = slot{key: month, flags: last.flags & flagCounted}
	}
	switch {
	case u.TrafficComplete:
		m.flags |= flagCounted
	case month == last.key && total < last.total:
		// Counted again from the logs, in parts: until that is done, what the
		// total grows by was sent before.
		m.flags &^= flagCounted
	}
	if counted {
		m.traffic += added
	} else {
		m.traffic = max(m.traffic, total)
	}
	m.disk, m.total, m.readAt = max(m.disk, disk), total, at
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
	if kept := dayRing.upTo(raw, dayKey(now), daySlots); len(kept) > 0 {
		out.Since = dayOf(kept[0].key)
	}
	if kept := monthRing.upTo(raw, monthKey(now), monthSlots); len(kept) > 0 {
		if first := monthOf(kept[0].key); out.Since == "" || first < out.Since[:len(first)] {
			out.Since = first + "-01"
		}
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
