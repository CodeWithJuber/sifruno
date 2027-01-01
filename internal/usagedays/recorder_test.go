package usagedays

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"sifruno/internal/hostaccounts"
)

const (
	alpha = "0123456789abcdef0123456789abcdef"
	beta  = "fedcba9876543210fedcba9876543210"
	mib   = 1 << 20
)

// server is the Panel helper's answer and the server's clock.
type server struct {
	t     *testing.T
	now   time.Time
	items []hostaccounts.SiteUsage
	err   error
	log   []string
	dir   string
	r     *Recorder
}

func (s *server) UsageAll(context.Context) ([]hostaccounts.SiteUsage, error) {
	return slices.Clone(s.items), s.err
}

func (s *server) open() {
	s.t.Helper()
	if s.r != nil {
		s.r.Close()
	}
	r, err := Open(Config{Dir: s.dir, Usage: s, Log: func(line string) { s.log = append(s.log, line) }, Now: func() time.Time { return s.now }})
	if err != nil {
		s.t.Fatal(err)
	}
	s.r = r
}

// use is what one website uses: disk in MiB, traffic in bytes.
func use(id string, diskMiB, traffic int64, month string, complete bool) hostaccounts.SiteUsage {
	return hostaccounts.SiteUsage{AccountID: id, DiskUsedKiB: diskMiB << 10, TrafficMonth: month, TrafficBytes: traffic, TrafficComplete: complete}
}

func (s *server) at(when string, items ...hostaccounts.SiteUsage) {
	s.t.Helper()
	now, err := time.ParseInLocation("2006-01-02 15:04", when, s.now.Location())
	if err != nil {
		s.t.Fatal(err)
	}
	s.now, s.items = now, items
	if !s.r.Record(context.Background()) {
		s.t.Fatalf("%s was not recorded: %v", when, s.log)
	}
}

func (s *server) read(id string) History {
	s.t.Helper()
	h, err := s.r.Read(id)
	if err != nil {
		s.t.Fatal(err)
	}
	return h
}

func newServer(t *testing.T) *server {
	t.Helper()
	// A server east of UTC: its days begin before UTC's.
	s := &server{t: t, now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.FixedZone("PKT", 5*3600)), dir: filepath.Join(t.TempDir(), "usage-days")}
	if real, err := filepath.EvalSymlinks(filepath.Dir(s.dir)); err == nil {
		s.dir = filepath.Join(real, "usage-days")
	}
	s.open()
	t.Cleanup(func() { s.r.Close() })
	return s
}

// traffic gives the days as "date bytes flags".
func days(h History) []string {
	out := []string{}
	for _, d := range h.Days {
		line := d.Date + " "
		if d.TrafficBytes == nil {
			line += "unknown"
		} else {
			line += time.Duration(*d.TrafficBytes).String()
		}
		if d.Part {
			line += " part"
		}
		if d.IncludesEarlier {
			line += " earlier"
		}
		out = append(out, line)
	}
	return out
}

func want(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestDaysAndMonths(t *testing.T) {
	s := newServer(t)
	if h := s.read(alpha); h.Today != "2026-12-30" || h.Days != nil || h.Months != nil {
		t.Fatalf("before a reading: %+v", h)
	}
	// What the month had before the first reading is not the day's.
	s.at("2026-12-30 09:00", use(alpha, 100, 5000, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part"})
	s.at("2026-12-30 23:50", use(alpha, 120, 5300, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 300ns part"})
	// The new day begins on the server's clock, not UTC's; the disk goes down.
	s.at("2026-12-31 00:05", use(alpha, 110, 5310, "2026-12", true))
	s.at("2026-12-31 23:59", use(alpha, 90, 5400, "2026-12", true))
	// A month starts at 0.
	s.at("2027-01-01 00:14", use(alpha, 90, 7, "2027-01", true))
	s.at("2027-01-01 01:00", use(alpha, 91, 20, "2027-01", true))
	h := s.read(alpha)
	want(t, days(h), []string{"2026-12-30 300ns part", "2026-12-31 100ns", "2027-01-01 20ns"})
	if h.Since != "2026-12-30" {
		t.Fatalf("known since %q", h.Since)
	}
	if h.Today != "2027-01-01" || h.Days[0].DiskBytes != 120*mib || h.Days[1].DiskBytes != 90*mib || h.Days[2].DiskBytes != 91*mib {
		t.Fatalf("disk: %+v", h.Days)
	}
	if !reflect.DeepEqual(h.Months, []Month{{"2026-12", 120 * mib, 5400}, {"2027-01", 91 * mib, 20}}) {
		t.Fatalf("months: %+v", h.Months)
	}
	// Opened again, it goes on where it was.
	s.open()
	s.at("2027-01-01 01:15", use(alpha, 91, 25, "2027-01", true))
	want(t, days(s.read(alpha))[2:], []string{"2027-01-01 25ns"})
}

func TestTrafficStillBeingCounted(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-30 09:00", use(alpha, 1, 1000, "2026-12", false))
	s.at("2026-12-30 09:15", use(alpha, 1, 90000, "2026-12", false))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part"})
	s.at("2026-12-31 00:05", use(alpha, 1, 200000, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part", "2026-12-31 unknown part"})
	// From here on a reading that did not reach the end is only late.
	s.at("2026-12-31 00:20", use(alpha, 1, 200400, "2026-12", false))
	s.at("2026-12-31 00:35", use(alpha, 1, 200500, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part", "2026-12-31 500ns part"})
}

func TestWebsiteMadeWhileRecording(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-30 09:00", use(alpha, 1, 10, "2026-12", true))
	s.at("2026-12-30 09:15", use(alpha, 1, 10, "2026-12", true), use(beta, 1, 70, "2026-12", true))
	want(t, days(s.read(beta)), []string{"2026-12-30 70ns"})
}

func TestPanelOffForDays(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-28 09:00", use(alpha, 1, 100, "2026-12", true))
	s.at("2026-12-28 12:00", use(alpha, 1, 150, "2026-12", true))
	s.open()
	s.at("2026-12-31 10:00", use(alpha, 1, 950, "2026-12", true))
	s.open()
	s.at("2027-01-03 10:00", use(alpha, 1, 60, "2027-01", true))
	s.at("2027-01-04 00:00", use(alpha, 1, 60, "2027-01", true))
	// Nothing was sent meanwhile: nothing to say.
	want(t, days(s.read(alpha)), []string{"2026-12-28 50ns part", "2026-12-31 800ns earlier", "2027-01-03 60ns earlier", "2027-01-04 0s"})
	// The month is a new one, so nothing of the days before is in its first.
	s.at("2027-02-01 10:00", use(alpha, 1, 30, "2027-02", true))
	want(t, days(s.read(alpha)), []string{"2027-01-03 60ns earlier", "2027-01-04 0s", "2027-02-01 30ns"})
}

// The logs are counted again, in parts: that is no traffic of today.
func TestCountedAgainInParts(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-29 23:00", use(alpha, 1, 9000, "2026-12", true))
	s.at("2026-12-30 09:00", use(alpha, 1, 9200, "2026-12", true))
	s.at("2026-12-30 09:15", use(alpha, 1, 4000, "2026-12", false))
	s.at("2026-12-30 09:30", use(alpha, 1, 8000, "2026-12", false))
	s.at("2026-12-30 09:45", use(alpha, 1, 9300, "2026-12", true))
	s.at("2026-12-30 10:00", use(alpha, 1, 9350, "2026-12", true))
	h := s.read(alpha)
	want(t, days(h), []string{"2026-12-29 unknown part", "2026-12-30 250ns part earlier"})
	if h.Months[0].TrafficBytes != 9350 {
		t.Fatalf("the month: %+v", h.Months)
	}
}

// What could not be written down the first time is not today's traffic later.
func TestFirstWriteFails(t *testing.T) {
	s := newServer(t)
	// A folder in the file's place: it cannot be written, as on a full disk.
	blocked := filepath.Join(s.dir, alpha+".tmp")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0700); err != nil {
		t.Fatal(err)
	}
	s.at("2026-12-30 09:00", use(alpha, 1, 9000, "2026-12", true))
	if len(s.log) == 0 {
		t.Fatal("a write that failed was not logged")
	}
	if err := os.RemoveAll(blocked); err != nil {
		t.Fatal(err)
	}
	s.at("2026-12-30 09:15", use(alpha, 1, 9100, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part"})
	// Nor after a file was lost while the panel ran.
	s.at("2026-12-30 09:30", use(alpha, 1, 9200, "2026-12", true))
	if err := os.Remove(filepath.Join(s.dir, alpha)); err != nil {
		t.Fatal(err)
	}
	s.at("2026-12-30 09:45", use(alpha, 1, 9300, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part"})
}

// A damaged slot is lost, and does not spoil what is counted after it.
func TestOneSlotDamaged(t *testing.T) {
	damage := func(s *server, place int) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(s.dir, alpha), os.O_RDWR, 0)
		if err == nil {
			_, err = f.WriteAt([]byte{0xff, 0xff}, int64(place+17))
		}
		if err = errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	begin := func() *server {
		s := newServer(t)
		s.at("2026-12-31 23:00", use(alpha, 1, 9000, "2026-12", true))
		s.at("2027-01-01 01:00", use(alpha, 1, 1000, "2027-01", true))
		return s
	}
	s := begin()
	damage(s, monthRing.place(monthKey(s.now)))
	s.at("2027-01-01 01:15", use(alpha, 1, 1010, "2027-01", true))
	s.at("2027-01-01 01:30", use(alpha, 1, 1030, "2027-01", true))
	h := s.read(alpha)
	want(t, days(h)[1:], []string{"2027-01-01 1.02µs part"})
	if h.Months[1].TrafficBytes != 1030 {
		t.Fatalf("the month: %+v", h.Months)
	}
	s = begin()
	damage(s, dayRing.place(dayKey(s.now)))
	s.at("2027-01-01 01:15", use(alpha, 1, 1010, "2027-01", true))
	h = s.read(alpha)
	want(t, days(h)[1:], []string{"2027-01-01 10ns part"})
	if h.Months[1].TrafficBytes != 1010 {
		t.Fatalf("the month: %+v", h.Months)
	}
}

func TestNeverBelowZero(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-30 09:00", use(alpha, 1, 1000, "2026-12", true))
	s.at("2026-12-30 09:15", use(alpha, 1, 1500, "2026-12", true))
	// Counted again from the logs, and less of it is left.
	s.at("2026-12-30 09:30", use(alpha, 1, 200, "2026-12", true))
	s.at("2026-12-30 09:45", use(alpha, 1, 210, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 510ns part"})
	// A clock that was a month ahead for a while.
	s.at("2027-01-30 09:50", use(alpha, 1, 5, "2027-01", true))
	s.at("2026-12-30 10:00", use(alpha, 1, 230, "2026-12", true))
	h := s.read(alpha)
	want(t, days(h), []string{"2026-12-30 530ns part"})
	// A month has all its days had.
	if len(h.Months) != 1 || h.Months[0].TrafficBytes != 1530 {
		t.Fatalf("months after the clock was put right: %+v", h.Months)
	}
	// Answers that make no sense change nothing, and take nothing away.
	s.at("2026-12-30 10:15", use(alpha, 1, -5, "2026-12", true), use("../x", 1, 5, "2026-12", true), use(beta, 1, 5, "soon", true), use(beta, -1, 5, "2026-12", true))
	want(t, days(s.read(alpha)), []string{"2026-12-30 530ns part"})
	if got := s.read("../x"); got.Days != nil {
		t.Fatal("a name that is no account was read")
	}
}

func TestLongHistoryKeepsItsSize(t *testing.T) {
	s := newServer(t)
	start := time.Date(2025, 1, 1, 12, 0, 0, 0, s.now.Location())
	total, month := int64(0), ""
	for i := range 500 {
		at := start.AddDate(0, 0, i)
		if m := at.Format("2006-01"); m != month {
			month, total = m, 0
		}
		total += 10
		s.at(at.Format("2006-01-02 15:04"), use(alpha, int64(i+1), total, month, true))
	}
	h := s.read(alpha)
	if len(h.Days) != ShownDays || len(h.Months) != ShownMonths {
		t.Fatalf("%d days and %d months", len(h.Days), len(h.Months))
	}
	if h.Since != "2025-01-01" {
		t.Fatalf("known since %s", h.Since)
	}
	if last := h.Days[ShownDays-1]; last.Date != h.Today || *last.TrafficBytes != 10 || last.DiskBytes != 500*mib {
		t.Fatalf("the newest day: %+v", last)
	}
	if first := h.Months[0]; first.Month != "2025-06" || first.TrafficBytes != 300 {
		t.Fatalf("the oldest month: %+v", first)
	}
	if info, err := os.Stat(filepath.Join(s.dir, alpha)); err != nil || info.Size() != int64(FileSize) || info.Mode().Perm() != 0600 {
		t.Fatalf("the file: %v %v", info, err)
	}
	// A month not read for long: what its place in the ring holds is another
	// one's, and is not shown.
	s.now = s.now.AddDate(3, 0, 0)
	if h := s.read(alpha); h.Days != nil || h.Months != nil {
		t.Fatalf("years later: %+v", h)
	}
}

func TestDamagedAndDeleted(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-29 09:00", use(alpha, 1, 100, "2026-12", true), use(beta, 1, 100, "2026-12", true))
	s.at("2026-12-29 10:00", use(alpha, 1, 130, "2026-12", true), use(beta, 1, 130, "2026-12", true))
	s.at("2026-12-30 09:00", use(alpha, 1, 200, "2026-12", true), use(beta, 1, 200, "2026-12", true))
	file := filepath.Join(s.dir, alpha)
	// One damaged day is dropped, the rest stays.
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	raw[dayRing.place(dayKey(s.now))+17] ^= 1
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	want(t, days(s.read(alpha)), []string{"2026-12-29 30ns part"})
	// Another kind of file, and a link, are not read; the next reading puts a
	// history in their place.
	for _, damage := range []func() error{
		func() error { return os.WriteFile(file, []byte("half a file"), 0600) },
		func() error { return errors.Join(os.Remove(file), os.Symlink("/etc/passwd", file)) },
	} {
		if err := damage(); err != nil {
			t.Fatal(err)
		}
		if h := s.read(alpha); h.Days != nil {
			t.Fatalf("read from a damaged file: %+v", h)
		}
		s.at("2026-12-30 11:00", use(alpha, 1, 300, "2026-12", true), use(beta, 1, 300, "2026-12", true))
		want(t, days(s.read(alpha)), []string{"2026-12-30 unknown part"})
	}
	// A deleted website's file goes, with a half-written one; what is not
	// ours stays.
	if err := errors.Join(os.WriteFile(file+".tmp", []byte("half"), 0600), os.WriteFile(filepath.Join(s.dir, "note.txt"), []byte("x"), 0600)); err != nil {
		t.Fatal(err)
	}
	s.at("2026-12-30 11:15", use(beta, 1, 300, "2026-12", true))
	items, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, item := range items {
		names = append(names, item.Name())
	}
	want(t, names, []string{".sifruno-state", beta, "note.txt"})
	if len(s.log) != 0 {
		t.Fatalf("logged: %v", s.log)
	}
}

func TestHelperDoesNotAnswer(t *testing.T) {
	s := newServer(t)
	s.at("2026-12-30 09:00", use(alpha, 1, 100, "2026-12", true))
	s.items, s.err = nil, errors.New("connection refused")
	for range 3 {
		if s.r.Record(context.Background()) {
			t.Fatal("a reading that failed counts as one")
		}
	}
	if len(s.log) != 1 || !strings.Contains(s.log[0], "connection refused") {
		t.Fatalf("logged: %v", s.log)
	}
	if h := s.read(alpha); len(h.Days) != 1 {
		t.Fatalf("the history went with the failed reading: %+v", h)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.r.Run(ctx) // ends at once
}
