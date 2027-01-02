package activitylog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// openTest is a store in a fresh folder whose reports are kept.
func openTest(t *testing.T) (*Store, *[]string) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "activity"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	reports := &[]string{}
	s.logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		*reports = append(*reports, fmt.Sprintf(format, args...))
	}
	return s, reports
}

func change(status int, id string) Entry {
	return Entry{At: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC), Actor: "local-operator", Operation: "website-state", Method: "POST",
		Route: "/api/v1/websites/sites/{account_id}/state", IDs: map[string]string{"account_id": id}, Status: status}
}

func seqs(items []Entry) []uint64 {
	out := []uint64{}
	for _, e := range items {
		out = append(out, e.Seq)
	}
	return out
}

func TestAppendAndReadNewestFirst(t *testing.T) {
	s, reports := openTest(t)
	if page, err := s.List(Query{}); err != nil || len(page.Items) != 0 || page.Next != 0 {
		t.Fatalf("empty: %+v %v", page, err)
	}
	for i := 0; i < 5; i++ {
		s.Record(change(200, fmt.Sprintf("site%d", i)))
	}
	s.Sync()
	page, err := s.List(Query{})
	if err != nil || fmt.Sprint(seqs(page.Items)) != "[5 4 3 2 1]" || page.Next != 0 {
		t.Fatalf("%v %v", seqs(page.Items), err)
	}
	if got := page.Items[0]; got.IDs["account_id"] != "site4" || got.Actor != "local-operator" || got.Status != 200 || got.At.Location() != time.UTC {
		t.Fatalf("newest: %+v", got)
	}
	if len(*reports) != 0 {
		t.Fatalf("reports: %v", *reports)
	}
}

func TestPagingAndOnlyFailed(t *testing.T) {
	s, _ := openTest(t)
	for i := 1; i <= 450; i++ {
		status := 200
		if i%3 == 0 {
			status = 403
		}
		s.Record(change(status, fmt.Sprint(i)))
	}
	s.Sync()
	first, _ := s.List(Query{})
	if len(first.Items) != PageMax || first.Items[0].Seq != 450 || first.Next != 251 {
		t.Fatalf("first page: %d items, next %d", len(first.Items), first.Next)
	}
	second, _ := s.List(Query{Before: first.Next})
	if len(second.Items) != PageMax || second.Items[0].Seq != 250 || second.Next != 51 {
		t.Fatalf("second page: %d, %d, next %d", len(second.Items), second.Items[0].Seq, second.Next)
	}
	third, _ := s.List(Query{Before: second.Next})
	if len(third.Items) != 50 || third.Items[49].Seq != 1 || third.Next != 0 {
		t.Fatalf("last page: %d next %d", len(third.Items), third.Next)
	}
	failed, _ := s.List(Query{Failed: true, Limit: 10})
	if len(failed.Items) != 10 || failed.Items[0].Seq != 450 || failed.Items[1].Seq != 447 || failed.Next != 423 {
		t.Fatalf("failed: %v next %d", seqs(failed.Items), failed.Next)
	}
	for _, e := range failed.Items {
		if !e.Failed() {
			t.Fatalf("%+v is not failed", e)
		}
	}
}

// When the current file is full it becomes the previous one, and the
// previous one's entries are lost: the newest between perFile and
// 2*perFile entries are kept.
func TestBoundAndRotation(t *testing.T) {
	s, _ := openTest(t)
	s.perFile = 10
	for i := 0; i < 35; i++ {
		s.Record(change(200, fmt.Sprint(i)))
	}
	s.Sync()
	page, _ := s.List(Query{})
	if len(page.Items) != 15 || page.Items[0].Seq != 35 || page.Items[14].Seq != 21 {
		t.Fatalf("kept %v", seqs(page.Items))
	}
	names, _ := os.ReadDir(s.dir)
	var files []string
	for _, n := range names {
		files = append(files, n.Name())
	}
	if fmt.Sprint(files) != "[.sifruno-state activity.1.jsonl activity.jsonl]" {
		t.Fatalf("files %v", files)
	}
	// A new store on the same folder carries on counting.
	again, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	again.perFile = 10
	again.Record(change(200, "b"))
	again.Sync()
	page, _ = again.List(Query{})
	if page.Items[0].Seq != 36 || len(page.Items) != 16 {
		t.Fatalf("after reopen %v", seqs(page.Items))
	}
}

// Match picks entries beside Before and Failed. The pages of what it finds are
// full while there is more, and it is asked once for each line that is kept,
// however few it says yes to.
func TestMatchPages(t *testing.T) {
	s, _ := openTest(t)
	s.perFile = 60
	for i := 1; i <= 75; i++ {
		status := 200
		if i%2 == 0 {
			status = 409
		}
		id := "other"
		if i%5 == 0 {
			id = "mine"
		}
		// The actor makes each its own line: a repeat would fold.
		e := change(status, id)
		e.Actor = fmt.Sprintf("admin%d", i)
		s.Record(e)
	}
	s.Sync()
	asked := 0
	mine := func(e Entry) bool { asked++; return e.IDs["account_id"] == "mine" }
	read := func(q Query) (out []uint64, pages []int) {
		t.Helper()
		for q.Match = mine; ; {
			asked = 0
			page, err := s.List(q)
			if err != nil || asked > 2*s.perFile {
				t.Fatalf("asked %d times: %v", asked, err)
			}
			out, pages = append(out, seqs(page.Items)...), append(pages, len(page.Items))
			if q.Before = page.Next; page.Next == 0 {
				return out, pages
			}
			// What is recorded meanwhile changes no older page.
			s.Record(change(200, "mine"))
			s.Record(change(200, "other"))
			s.Sync()
		}
	}
	// 75 lines over two files, all kept: every fifth is mine.
	if got, pages := read(Query{Limit: 4}); fmt.Sprint(got) != "[75 70 65 60 55 50 45 40 35 30 25 20 15 10 5]" || fmt.Sprint(pages) != "[4 4 4 3]" {
		t.Fatalf("%v in pages of %v", got, pages)
	}
	if got, _ := read(Query{Limit: 3, Failed: true, Before: 76}); fmt.Sprint(got) != "[70 60 50 40 30 20 10]" {
		t.Fatalf("failed: %v", got)
	}
	// Exactly a page, and no more: no cursor to an empty one.
	if page, _ := s.List(Query{Limit: 2, Before: 11, Match: mine}); fmt.Sprint(seqs(page.Items)) != "[10 5]" || page.Next != 0 {
		t.Fatalf("the last page: %v next %d", seqs(page.Items), page.Next)
	}
	if page, _ := s.List(Query{Match: func(Entry) bool { return false }}); page.Items == nil || len(page.Items) != 0 || page.Next != 0 {
		t.Fatalf("nothing matches: %+v", page)
	}
}

func TestManyAtOnce(t *testing.T) {
	s, reports := openTest(t)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s.Record(change(200, fmt.Sprintf("s%d", i)))
		}(i)
	}
	wg.Wait()
	s.Sync()
	page, _ := s.List(Query{})
	if len(page.Items) != 64 || page.Items[0].Seq != 64 || page.Items[63].Seq != 1 {
		t.Fatalf("%d entries", len(page.Items))
	}
	ids := map[string]bool{}
	for _, e := range page.Items {
		ids[e.IDs["account_id"]] = true
	}
	if len(ids) != 64 || len(*reports) != 0 {
		t.Fatalf("%d distinct, reports %v", len(ids), *reports)
	}
}

func TestDamagedLinesSkipped(t *testing.T) {
	s, _ := openTest(t)
	s.Record(change(200, "first"))
	s.Sync()
	f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Not JSON, an unknown key, a missing actor, an overlong line, and a
	// line cut short (no line break) at the end.
	f.WriteString("not json\n")
	f.WriteString(`{"seq":7,"at":"2026-12-11T12:00:00Z","actor":"x","operation":"o","method":"POST","route":"/r","status":200,"body":"secret"}` + "\n")
	f.WriteString(`{"seq":8,"at":"2026-12-11T12:00:00Z","operation":"o","method":"POST","route":"/r","status":200}` + "\n")
	f.WriteString(strings.Repeat("x", 3*maxLine) + "\n")
	f.WriteString(`{"seq":9,"at":"2026-12`)
	f.Close()
	page, err := s.List(Query{})
	if err != nil || fmt.Sprint(seqs(page.Items)) != "[1]" {
		t.Fatalf("%v %v", seqs(page.Items), err)
	}
	// A new store starts, writes after the cut line on a line of its own,
	// and reads both good entries.
	again, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	again.Record(change(500, "second"))
	again.Sync()
	page, err = again.List(Query{})
	if err != nil || fmt.Sprint(seqs(page.Items)) != "[2 1]" || page.Items[0].IDs["account_id"] != "second" {
		t.Fatalf("%v %v", seqs(page.Items), err)
	}
}

func TestModes(t *testing.T) {
	s, _ := openTest(t)
	s.Record(change(200, "a"))
	s.Sync()
	dir, _ := os.Stat(s.dir)
	file, _ := os.Stat(filepath.Join(s.dir, currentFile))
	if dir.Mode().Perm() != 0o700 || file.Mode().Perm() != 0o600 {
		t.Fatalf("folder %v file %v", dir.Mode().Perm(), file.Mode().Perm())
	}
	// A file left with wider permissions is narrowed when a store starts.
	if err := os.Chmod(filepath.Join(s.dir, currentFile), 0o644); err != nil {
		t.Fatal(err)
	}
	again, _ := Open(s.dir)
	again.Sync()
	file, _ = os.Stat(filepath.Join(s.dir, currentFile))
	if file.Mode().Perm() != 0o600 {
		t.Fatalf("file %v", file.Mode().Perm())
	}
}

// A write that fails loses its entry, does not panic, and is reported once
// until a write works again. A directory where the file should be fails
// even for root.
func TestFailedWriteReportedOnce(t *testing.T) {
	s, reports := openTest(t)
	if err := os.Mkdir(filepath.Join(s.dir, currentFile), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		s.Record(change(200, "lost"))
	}
	s.Sync()
	if len(*reports) != 1 || !strings.Contains((*reports)[0], "a change was not recorded") {
		t.Fatalf("reports %v", *reports)
	}
	if _, err := s.List(Query{}); err == nil {
		t.Fatal("a folder in place of the file read as a record")
	}
	os.Remove(filepath.Join(s.dir, currentFile))
	s.Record(change(200, "kept"))
	s.Sync()
	page, err := s.List(Query{})
	if err != nil || len(page.Items) != 1 || page.Items[0].IDs["account_id"] != "kept" {
		t.Fatalf("%+v %v", page, err)
	}
	os.Remove(filepath.Join(s.dir, currentFile))
	os.Mkdir(filepath.Join(s.dir, currentFile), 0o700)
	s.Record(change(200, "lost again"))
	s.Sync()
	if len(*reports) != 2 {
		t.Fatalf("reports after working again %v", *reports)
	}
}

// A full queue drops the entry at once, reported once; Record never waits.
func TestFullQueueDropsWithoutWaiting(t *testing.T) {
	s, reports := openTest(t)
	// Hold the files so the writer cannot drain the queue.
	s.Sync()
	s.files.Lock()
	start := time.Now()
	for i := 0; i < QueueSize+50; i++ {
		s.Record(change(200, fmt.Sprint(i)))
	}
	elapsed := time.Since(start)
	s.files.Unlock()
	s.Sync()
	// The limit is generous so a busy machine does not fail it; a Record
	// that waited for the writer would never return.
	if elapsed > 5*time.Second {
		t.Fatalf("recording took %v", elapsed)
	}
	if len(*reports) != 1 || !strings.Contains((*reports)[0], "already waiting") {
		t.Fatalf("reports %v", *reports)
	}
	page, _ := s.List(Query{Limit: 1})
	if page.Items[0].Seq < QueueSize || page.Items[0].Seq > QueueSize+1 {
		t.Fatalf("written %d", page.Items[0].Seq)
	}
}

func TestNilStore(t *testing.T) {
	var s *Store
	s.Record(change(200, "a"))
	s.Sync()
}

// ---- Repeats are one line ---------------------------------------------------

func at(d time.Duration) time.Time { return time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC).Add(d) }

// upload is one file uploaded by a customer, at a moment.
func upload(actor string, when time.Time) Entry {
	return Entry{At: when, Actor: actor, Operation: "upload-website-file", Method: "POST",
		Route: "/api/v1/websites/sites/{account_id}/files/upload", IDs: map[string]string{"account_id": "shop"}, Status: 200}
}

// lines is the current file's non-empty lines.
func lines(t *testing.T, s *Store) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, currentFile))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(strings.TrimSpace(string(b)))
}

func TestRepeatsAreOneLine(t *testing.T) {
	s, reports := openTest(t)
	for i := 0; i < 3000; i++ {
		s.Record(upload("local-operator", at(time.Duration(i)*time.Millisecond)))
		if i%500 == 0 {
			s.Sync()
		}
	}
	s.Sync()
	if got := lines(t, s); len(got) != 1 {
		t.Fatalf("%d lines", len(got))
	}
	page, err := s.List(Query{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	e := page.Items[0]
	if e.Seq != 1 || e.Count != 3000 || e.Times() != 3000 || !e.Since.Equal(at(0)) || !e.At.Equal(at(2999*time.Millisecond)) {
		t.Fatalf("%+v", e)
	}
	if len(*reports) != 0 {
		t.Fatalf("reports %v", *reports)
	}
	// One more of something else starts its own line with the next Seq.
	other := upload("local-operator", at(time.Second))
	other.Status = 403
	s.Record(other)
	s.Sync()
	page, _ = s.List(Query{})
	if fmt.Sprint(seqs(page.Items)) != "[2 1]" || page.Items[0].Count != 0 || !page.Items[0].Since.IsZero() {
		t.Fatalf("%v %+v", seqs(page.Items), page.Items[0])
	}
}

func TestADifferentChangeBreaksTheRun(t *testing.T) {
	s, _ := openTest(t)
	a, b := upload("customer:bakery", at(0)), upload("customer:bakery", at(time.Second))
	b.IDs = map[string]string{"account_id": "other"}
	for _, e := range []Entry{a, a, b, a, a, a} {
		s.Record(e)
	}
	// Each field that makes it another change: a token, a variant, a status.
	tok := a
	tok.Token = true
	variant := a
	variant.Variant = "suspended"
	refused := a
	refused.Status = 403
	for _, e := range []Entry{tok, variant, refused} {
		s.Record(e)
	}
	s.Sync()
	page, _ := s.List(Query{})
	var counts []int
	for _, e := range page.Items {
		counts = append(counts, e.Times())
	}
	if fmt.Sprint(counts) != "[1 1 1 3 1 2]" {
		t.Fatalf("counts newest first %v", counts)
	}
}

func TestARunLastsAnHour(t *testing.T) {
	s, _ := openTest(t)
	s.Record(upload("local-operator", at(0)))
	s.Record(upload("local-operator", at(59*time.Minute)))
	s.Record(upload("local-operator", at(59*time.Minute+59*time.Second)))
	// An hour after the run began: a new line, though the last repeat was
	// a second ago.
	s.Record(upload("local-operator", at(time.Hour)))
	s.Record(upload("local-operator", at(time.Hour+time.Minute)))
	s.Sync()
	page, _ := s.List(Query{})
	if len(page.Items) != 2 || page.Items[1].Count != 3 || page.Items[0].Count != 2 || !page.Items[0].Since.Equal(at(time.Hour)) {
		t.Fatalf("%+v", page.Items)
	}
}

// A restart starts a new run: a store does not fold into a line it did not
// write. So does a rotation.
func TestRestartAndRotationStartANewRun(t *testing.T) {
	s, _ := openTest(t)
	s.Record(upload("local-operator", at(0)))
	s.Record(upload("local-operator", at(time.Second)))
	s.Sync()
	again, _ := Open(s.dir)
	again.Record(upload("local-operator", at(2*time.Second)))
	again.Sync()
	page, _ := again.List(Query{})
	if fmt.Sprint(seqs(page.Items)) != "[2 1]" || page.Items[1].Count != 2 || page.Items[0].Count != 0 {
		t.Fatalf("%+v", page.Items)
	}

	r, _ := openTest(t)
	r.perFile = 2
	r.Record(change(200, "x"))
	r.Record(upload("local-operator", at(0)))
	r.Record(upload("local-operator", at(time.Second)))
	r.Sync()
	// The current file is full; the next different line rotates, and its
	// repeat folds in the new file.
	r.Record(change(200, "y"))
	r.Record(change(200, "y"))
	r.Sync()
	page, _ = r.List(Query{})
	if fmt.Sprint(seqs(page.Items)) != "[3 2 1]" || page.Items[0].Count != 2 || page.Items[1].Count != 2 {
		t.Fatalf("%v %+v", seqs(page.Items), page.Items)
	}
	if got := lines(t, r); len(got) != 1 {
		t.Fatalf("current file %v", got)
	}
}

// A rewrite that fails loses that repeat only and is reported once; the old
// line is put back, and the next change starts on a line of its own.
func TestARewriteThatFails(t *testing.T) {
	s, reports := openTest(t)
	s.Record(upload("local-operator", at(0)))
	s.Record(upload("local-operator", at(time.Second)))
	s.Sync()
	fails := 1
	s.writeAt = func(f *os.File, b []byte, off int64) (int, error) {
		if fails > 0 {
			fails--
			n, _ := f.WriteAt(b[:len(b)/2], off)
			return n, fmt.Errorf("disk full")
		}
		return f.WriteAt(b, off)
	}
	s.Record(upload("local-operator", at(2*time.Second)))
	s.Record(change(200, "after"))
	s.Sync()
	page, err := s.List(Query{})
	if err != nil || fmt.Sprint(seqs(page.Items)) != "[2 1]" || page.Items[1].Count != 2 || page.Items[0].IDs["account_id"] != "after" {
		t.Fatalf("%v %+v %v", seqs(page.Items), page.Items, err)
	}
	if len(*reports) != 1 || !strings.Contains((*reports)[0], "disk full") {
		t.Fatalf("reports %v", *reports)
	}
	if got := lines(t, s); len(got) != 2 {
		t.Fatalf("lines %q", got)
	}
}

// When even putting the old line back fails, the half line is a damaged
// line: reading skips it, and the next change is on its own line.
func TestAHalfRewriteIsSkipped(t *testing.T) {
	s, _ := openTest(t)
	s.Record(change(200, "before"))
	s.Record(upload("local-operator", at(0)))
	s.Record(upload("local-operator", at(time.Second)))
	s.Sync()
	// Every write over the line breaks it and fails, the one putting the
	// old line back too.
	s.writeAt = func(f *os.File, b []byte, off int64) (int, error) {
		n, _ := f.WriteAt([]byte("#"), off)
		return n, fmt.Errorf("disk full")
	}
	s.Record(upload("local-operator", at(2*time.Second)))
	s.Sync()
	s.writeAt = (*os.File).WriteAt
	s.Record(change(200, "after"))
	s.Sync()
	page, err := s.List(Query{})
	if err != nil || fmt.Sprint(seqs(page.Items)) != "[3 1]" || page.Items[0].IDs["account_id"] != "after" {
		t.Fatalf("%v %+v %v", seqs(page.Items), page.Items, err)
	}
	// A new store reads the same, and carries on after the last Seq.
	again, _ := Open(s.dir)
	again.Record(change(200, "later"))
	again.Sync()
	page, _ = again.List(Query{})
	if fmt.Sprint(seqs(page.Items)) != "[4 3 1]" {
		t.Fatalf("%v", seqs(page.Items))
	}
}

// Reading while repeats are rewritten (run with -race) sees one whole line.
func TestReadingWhileRewriting(t *testing.T) {
	s, _ := openTest(t)
	s.Record(upload("local-operator", at(0)))
	s.Sync()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var bad []string
	var mu sync.Mutex
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				page, err := s.List(Query{})
				if err != nil || len(page.Items) != 1 || page.Items[0].Seq != 1 {
					mu.Lock()
					bad = append(bad, fmt.Sprintf("%+v %v", page, err))
					mu.Unlock()
				}
			}
		}()
	}
	for i := 1; i < 2000; i++ {
		s.Record(upload("local-operator", at(time.Duration(i)*time.Millisecond)))
		if i%500 == 0 {
			s.Sync()
		}
	}
	s.Sync()
	close(stop)
	wg.Wait()
	if len(bad) > 0 {
		t.Fatalf("%d bad reads, first %s", len(bad), bad[0])
	}
	page, _ := s.List(Query{})
	if page.Items[0].Count != 2000 {
		t.Fatalf("%+v", page.Items[0])
	}
}

// ---- A customer's budget ------------------------------------------------------

// clock is a store's injected clock.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) get() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func budgetTest(t *testing.T) (*Store, *clock) {
	s, _ := openTest(t)
	c := &clock{now: at(0)}
	s.now = c.get
	return s, c
}

// distinct is the i-th of a run of different changes by actor.
func distinct(actor string, i int) Entry {
	e := change(200, fmt.Sprintf("site%d", i))
	e.Actor = actor
	return e
}

func record(s *Store, entries ...Entry) {
	for i, e := range entries {
		s.Record(e)
		if i%500 == 499 {
			s.Sync()
		}
	}
	s.Sync()
}

func TestACustomersBudget(t *testing.T) {
	s, c := budgetTest(t)
	var flood []Entry
	for i := 0; i < Burst+40; i++ {
		flood = append(flood, distinct("customer:bakery", i))
	}
	record(s, flood...)
	page, _ := s.List(Query{})
	if len(page.Items) != PageMax || page.Items[0].Seq != Burst {
		t.Fatalf("written up to %d", page.Items[0].Seq)
	}
	// One Refill later one more line: it carries the 40 not written.
	c.add(Refill)
	record(s, distinct("customer:bakery", 1000), distinct("customer:bakery", 1001))
	page, _ = s.List(Query{Limit: 2})
	if page.Items[0].Seq != Burst+1 || page.Items[0].Skipped != 40 || page.Items[0].IDs["account_id"] != "site1000" {
		t.Fatalf("%+v", page.Items)
	}
	// The one after it found the budget empty again; it is carried by the
	// next line, two and a half Refills on (two more allowed).
	c.add(2*Refill + Refill/2)
	record(s, distinct("customer:bakery", 2000), distinct("customer:bakery", 2001), distinct("customer:bakery", 2002))
	page, _ = s.List(Query{Limit: 3})
	if fmt.Sprint(seqs(page.Items)) != fmt.Sprint([]uint64{Burst + 3, Burst + 2, Burst + 1}) || page.Items[1].Skipped != 1 || page.Items[0].Skipped != 0 {
		t.Fatalf("%v %+v", seqs(page.Items), page.Items)
	}
}

// Another customer, an admin, an API token and an admin viewing as the
// customer are not held back by one customer's flood.
func TestAFloodLeavesOthersAlone(t *testing.T) {
	s, _ := budgetTest(t)
	var all []Entry
	for i := 0; i < Burst*3; i++ {
		all = append(all, distinct("customer:bakery", i))
		if i%10 == 0 {
			tok := distinct("local-operator", i)
			tok.Token = true
			all = append(all, distinct("local-operator", i), distinct("admin:local-operator as customer:bakery", i), tok, distinct("customer:florist", i))
		}
	}
	record(s, all...)
	count := map[string]int{}
	for before := uint64(0); ; {
		page, _ := s.List(Query{Before: before})
		for _, e := range page.Items {
			key := e.Actor
			if e.Token {
				key = "token"
			}
			count[key]++
		}
		if before = page.Next; before == 0 {
			break
		}
	}
	if count["customer:bakery"] != Burst || count["local-operator"] != 90 || count["token"] != 90 || count["admin:local-operator as customer:bakery"] != 90 || count["customer:florist"] != 90 {
		t.Fatalf("%v", count)
	}
}

// A repeat folded into the last line costs nothing.
func TestARepeatCostsNothing(t *testing.T) {
	s, _ := budgetTest(t)
	var all []Entry
	for i := 0; i < 2000; i++ {
		all = append(all, upload("customer:bakery", at(time.Duration(i)*time.Millisecond)))
	}
	for i := 0; i < Burst; i++ {
		all = append(all, distinct("customer:bakery", i))
	}
	record(s, all...)
	page, _ := s.List(Query{Before: 3})
	if len(page.Items) != 2 || page.Items[1].Count != 2000 {
		t.Fatalf("%+v", page.Items)
	}
	page, _ = s.List(Query{Limit: 1})
	// The run used one line of the budget, so the last distinct one is
	// not written.
	if page.Items[0].Seq != Burst || page.Items[0].IDs["account_id"] != fmt.Sprintf("site%d", Burst-2) {
		t.Fatalf("%+v", page.Items[0])
	}
}

func TestBudgetsAreBounded(t *testing.T) {
	s, c := budgetTest(t)
	var all []Entry
	for i := 0; i < maxBudgets+50; i++ {
		all = append(all, distinct(fmt.Sprintf("customer:c%d", i), 0))
	}
	record(s, all...)
	if n := len(s.budgets); n > maxBudgets {
		t.Fatalf("%d budgets", n)
	}
	// Once they have refilled, a full budget owing nothing is let go.
	c.add(time.Hour)
	record(s, distinct("customer:new", 0))
	s.files.RLock()
	n := len(s.budgets)
	s.files.RUnlock()
	if n != 1 {
		t.Fatalf("%d budgets after refill", n)
	}
}
