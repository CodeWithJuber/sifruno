package mailcopy

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

// records is a Disk in memory that checks its own rules.
type records struct {
	t         testing.TB
	intent    *Intent
	kept      []byte
	log       []string
	notCopied []NotCopied
	folders   []FolderNote
	stop      bool
	fail      string
}

var errDisk = errors.New("the disk is full")

func (r *records) step(name string) error {
	r.log = append(r.log, name)
	if r.fail == name {
		return errDisk
	}
	return nil
}

func (r *records) Stopped() bool { return r.stop }

func (r *records) Announce(i Intent) error {
	if r.intent != nil {
		r.t.Error("a second intent while one stands")
	}
	if !i.valid() {
		r.t.Errorf("intent %+v", i)
	}
	if err := r.step("announce"); err != nil {
		return err
	}
	r.intent = &i
	return nil
}

func (r *records) Keep(b []byte) error {
	if len(b)%recordBytes != 0 {
		r.t.Errorf("%d bytes are no records", len(b))
	}
	for c := range slices.Chunk(b, recordBytes) {
		e := Entry(c[1:])
		if r.intent != nil && !slices.ContainsFunc(r.intent.Messages, func(m Message) bool { return m.Entry == e }) {
			r.t.Error("an entry of no announced batch was kept")
		}
	}
	if err := r.step("keep"); err != nil {
		return err
	}
	r.kept = append(r.kept, b...)
	r.intent = nil
	return nil
}

func (r *records) Doubtful(n int) error {
	if r.intent == nil || n != len(r.intent.Messages) {
		r.t.Errorf("%d messages in doubt, and the batch is %+v", n, r.intent)
	}
	return r.step("doubtful")
}

func (r *records) NotCopied(n NotCopied) error {
	r.clean(n.Folder)
	r.notCopied = append(r.notCopied, n)
	return r.step("not copied")
}

func (r *records) Folder(n FolderNote) error {
	r.clean(n.Folder)
	r.clean(n.Here)
	r.folders = append(r.folders, n)
	return r.step("folder")
}

func (r *records) clean(name string) {
	if name == "" || len(name) > maxShownName+3 || name != shown(name) || strings.ContainsAny(name, "\n\r\x00\u202e") {
		r.t.Errorf("name for the page: %q", name)
	}
}

type sink struct {
	bytes.Buffer
	closed bool
}

func (s *sink) Close() error { s.closed = true; return nil }

func entry(name, content string) (e Entry) {
	n, c := sha256.Sum256([]byte(name)), sha256.Sum256([]byte(content))
	copy(e[:16], n[:])
	copy(e[16:], c[:])
	return e
}

func lines(t testing.TB, all ...any) string {
	t.Helper()
	var b strings.Builder
	for _, l := range all {
		if s, ok := l.(string); ok {
			b.WriteString(s + "\n")
			continue
		}
		line, err := encodeLine(l)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
	}
	return b.String()
}

var (
	e1, e2, e3 = entry("1", "one"), entry("2", "two"), entry("3", "three")
	before     = Status{Validity: 7, Next: 10, Messages: 9, Size: 900}
	pair       = Intent{Folder: "Work", Before: before, Messages: []Message{{e1, 100}, {e2, 200}}}
	batch      = said{Say: "batch", Batch: &pair}
	added      = said{Say: "added"}
	done       = said{Say: "done", Ended: &ended{}}
)

func found(next, messages uint32, size int64) said {
	return said{Say: "found", Found: &Status{Validity: 7, Next: next, Messages: messages, Size: size}}
}

func TestTheBrokerWritesTheIntentBeforeGoAndTheEntriesBeforeItIsGone(t *testing.T) {
	r, in := &records{t: t}, &sink{}
	a, err := Add(in, strings.NewReader(lines(t, batch, added, done)), AddRun{Messages: 2}, r)
	if err != nil || a.Copied != 2 || a.Bytes != 300 || a.Unanswered || a.Junk {
		t.Errorf("added = %+v, %v", a, err)
	}
	if !slices.Equal(r.log, []string{"announce", "keep"}) || !bytes.Equal(r.kept, copiedRecords(pair.Messages)) || r.intent != nil {
		t.Errorf("log = %v, kept %d bytes", r.log, len(r.kept))
	}
	if sent := strings.Split(in.String(), "\n"); len(sent) != 3 || sent[1] != `{"say":"go"}` || !in.closed {
		t.Errorf("the broker said %q", in.String())
	}
	// No go without the intent on the disk.
	r, in = &records{t: t, fail: "announce"}, &sink{}
	a, err = Add(in, strings.NewReader(lines(t, batch, added, done)), AddRun{Messages: 2}, r)
	if !errors.Is(err, errDisk) || strings.Contains(in.String(), "go") || a.Copied != 0 || a.Unanswered || !in.closed {
		t.Errorf("added = %+v, %v, said %q", a, err, in.String())
	}
	// Not kept, so still unanswered.
	r, in = &records{t: t, fail: "keep"}, &sink{}
	if a, err = Add(in, strings.NewReader(lines(t, batch, added, done)), AddRun{Messages: 2}, r); !errors.Is(err, errDisk) || a.Copied != 0 || !a.Unanswered {
		t.Errorf("added = %+v, %v", a, err)
	}
}

func TestTheBrokerDecidesWhatArrived(t *testing.T) {
	three := Intent{Folder: "Work", Before: before, Messages: []Message{{e1, 100}, {e2, 200}, {e3, 300}}}
	one := Intent{Folder: "Work", Before: before, Messages: []Message{{e1, 100}}}
	other := func(validity, next, messages uint32, size int64) *Status {
		return &Status{Validity: validity, Next: next, Messages: messages, Size: size}
	}
	for _, c := range []struct {
		name    string
		intent  Intent
		now     *Status
		arrived int
		certain bool
	}{
		{"nothing", three, other(7, 10, 9, 900), 0, true},
		{"all", three, other(7, 13, 12, 1500), 3, true},
		{"the first", three, other(7, 11, 10, 1000), 1, true},
		{"the first two", three, other(7, 12, 11, 1200), 2, true},
		{"nothing, one was deleted here", three, other(7, 10, 8, 800), 0, true},
		{"the folder is gone", three, nil, 0, true},
		{"another folder of that name", three, other(8, 13, 12, 1500), 0, true},
		{"one came by port 25 instead", one, other(7, 11, 10, 950), 0, false},
		{"it came, and one was deleted", one, other(7, 11, 9, 900), 0, false},
		{"it came, and one by port 25", one, other(7, 12, 11, 1050), 0, false},
		{"more than the batch", three, other(7, 14, 13, 1600), 0, false},
		{"as many of other sizes", three, other(7, 13, 12, 1501), 0, false},
		{"counted backwards", three, other(7, 9, 9, 900), 0, false},
		{"it did not come, one came and one was deleted, and the sizes fit", one, other(7, 11, 9, 1000), 0, false},
		{"a number was used for nothing", one, other(7, 11, 9, 900), 0, false},
		{"the largest numbers", one, other(7, 1<<32-1, 1<<32-1, 1<<62), 0, false},
	} {
		if n, certain := c.intent.arrived(c.now); n != c.arrived || certain != c.certain {
			t.Errorf("%s: %d, %v; want %d, %v", c.name, n, certain, c.arrived, c.certain)
		}
	}
}

func TestTheBrokerAnswersFound(t *testing.T) {
	again := said{Say: "batch", Batch: &Intent{Folder: "Work", Before: before, Messages: pair.Messages[1:]}}
	for _, c := range []struct {
		name    string
		say     []any
		pending *Intent
		copied  int
		doubt   int
		answer  string
	}{
		{"refused, nothing there", []any{batch, found(10, 9, 900), batch, added, done}, nil, 2, 0, `{"say":"in"}`},
		{"the first is there", []any{batch, found(11, 10, 1000), again, added, done}, nil, 2, 0, `{"say":"in","in":1}`},
		{"all are there", []any{batch, found(12, 11, 1200), done}, nil, 2, 0, `{"say":"in","in":2}`},
		{"the folder is gone", []any{batch, said{Say: "found"}, batch, added, done}, nil, 2, 0, `{"say":"in"}`},
		{"unclear", []any{batch, found(12, 11, 1201), batch, added, done}, nil, 2, 2, `{"say":"in"}`},
		{"an earlier run's, there", []any{found(12, 11, 1200), said{Say: "done", Ended: &ended{Same: 2}}}, &pair, 2, 0, `{"say":"in","in":2}`},
		{"an earlier run's, not there", []any{found(10, 9, 900), batch, added, done}, &pair, 2, 0, `{"say":"in"}`},
	} {
		r, in := &records{t: t, intent: c.pending}, &sink{}
		a, err := Add(in, strings.NewReader(lines(t, c.say...)), AddRun{Messages: 2, Pending: c.pending}, r)
		if err != nil || a.Copied != c.copied || a.Same != strings.Count(c.name, ", there")*2 || a.Doubtful != c.doubt || !strings.Contains(in.String(), "\n"+c.answer+"\n") {
			t.Errorf("%s: %+v, %v, said %q", c.name, a, err, in.String())
		}
	}
	// The doubt is on the disk before the batch is forgotten.
	r := &records{t: t}
	if _, err := Add(&sink{}, strings.NewReader(lines(t, batch, found(12, 11, 1201), batch, added, done)), AddRun{Messages: 2}, r); err != nil || !slices.Equal(r.log, []string{"announce", "doubtful", "keep", "announce", "keep"}) {
		t.Errorf("%v, %v", r.log, err)
	}
	r = &records{t: t, fail: "doubtful"}
	if _, err := Add(&sink{}, strings.NewReader(lines(t, batch, found(12, 11, 1201), batch, added, done)), AddRun{Messages: 2}, r); err != errDisk || r.intent == nil {
		t.Errorf("a doubt that could not be written: %v, intent %v", err, r.intent)
	}
}

func TestTheBrokerRefusesAProgramThatBreaksTheDialog(t *testing.T) {
	with := func(change func(*Intent)) said {
		i := pair
		i.Messages = slices.Clone(pair.Messages)
		change(&i)
		return said{Say: "batch", Batch: &i}
	}
	note := func(change func(*NotCopied)) said {
		n := NotCopied{ID: strings.Repeat("ab", 16), Folder: "Work", Size: 1, Reason: Refused}
		change(&n)
		return said{Say: "not_copied", NotCopied: &n}
	}
	many := with(func(i *Intent) {
		i.Messages = nil
		for n := range MaxBatchMessages + 1 {
			i.Messages = append(i.Messages, Message{entry(fmt.Sprint(n), ""), 1})
		}
	})
	move := said{Say: "moved", Moved: []Move{{From: entry("old", "one"), To: e1}}}
	for name, say := range map[string][]any{
		"added without a batch":              {added},
		"found without a batch":              {found(10, 9, 900)},
		"a second batch in the air":          {batch, batch},
		"a note with a batch in the air":     {batch, note(func(*NotCopied) {})},
		"moved with a batch in the air":      {batch, move},
		"done with a batch in the air":       {batch, done},
		"a batch of nothing":                 {with(func(i *Intent) { i.Messages = nil })},
		"101 messages":                       {many},
		"one entry twice":                    {with(func(i *Intent) { i.Messages[1] = i.Messages[0] })},
		"more messages than the round has":   {batch, added, with(func(i *Intent) { i.Messages = []Message{{e3, 1}, {entry("4", ""), 1}} })},
		"two large ones together":            {with(func(i *Intent) { i.Messages[0].Size = MaxBatchBytes })},
		"one of 60 MB":                       {with(func(i *Intent) { i.Messages = []Message{{e1, 60 << 20}} })},
		"a size below zero":                  {with(func(i *Intent) { i.Messages[0].Size = -1 })},
		"no folder":                          {with(func(i *Intent) { i.Folder = "" })},
		"a line end in the folder":           {with(func(i *Intent) { i.Folder = "a\nb" })},
		"a folder of 3,000 bytes":            {with(func(i *Intent) { i.Folder = strings.Repeat("a", 3000) })},
		"a move of other bytes":              {said{Say: "moved", Moved: []Move{{From: e2, To: e1}}}},
		"a move to itself":                   {said{Say: "moved", Moved: []Move{{From: e1, To: e1}}}},
		"one entry answers for two":          {said{Say: "moved", Moved: []Move{{entry("old", "one"), e1}, {entry("old", "one"), entry("x", "one")}}}},
		"no moves":                           {`{"say":"moved","moved":[]}`},
		"a reason of its own":                {note(func(n *NotCopied) { n.Reason = "secret subject" })},
		"a folder's reason for a message":    {note(func(n *NotCopied) { n.Reason = TooDeep })},
		"an ID that is a path":               {note(func(n *NotCopied) { n.ID = "../../etc/passwd" })},
		"a date in the future":               {note(func(n *NotCopied) { n.Date = 1 << 40 })},
		"stopped for a reason of its own":    {said{Say: "stopped", Ended: &ended{Reason: "Password was hunter2"}}},
		"the server's words as detail":       {said{Say: "stopped", Ended: &ended{Reason: MailboxFull, Detail: "NO [OVERQUOTA] full of secrets"}}},
		"words after the end":                {batch, added, done, done},
		"done, and a message is unaccounted": {done},
		"done with too many":                 {said{Say: "done", Ended: &ended{Missing: 3}}},
		"more names than are missing":        {said{Say: "done", Ended: &ended{Missing: 1, Same: 1, Missed: []string{idA, idB}}}},
		"one that is missing, twice":         {said{Say: "done", Ended: &ended{Missing: 2, Missed: []string{idA, idA}}}},
		"a missing one that is a path":       {said{Say: "done", Ended: &ended{Missing: 2, Missed: []string{"../../etc/passwd"}}}},
		"done with less than none":           {said{Say: "done", Ended: &ended{Missing: 3, Same: -1}}},
		"an unknown word":                    {`{"say":"open","name":"L2V0Yy9wYXNzd2Q="}`},
		"an unknown field":                   {`{"say":"added","path":"/etc/passwd"}`},
		"two fields":                         {`{"say":"batch","batch":{"folder":"a","junk":false,"before":{"validity":1,"next":1,"messages":0,"size":0},"messages":[]},"moved":[]}`},
		"two objects in a line":              {`{"say":"added"}{"say":"added"}`},
		"no JSON":                            {"hello"},
		"a short entry":                      {`{"say":"moved","moved":[{"from":"AAAA","to":"AAAA"}]}`},
		"a line that does not end":           {strings.Repeat("a", maxLine+1)},
		"a name of the other half's dialog":  {said{Say: "name", Name: []byte("cur/1")}},
	} {
		r, in := &records{t: t}, &sink{}
		_, err := Add(in, strings.NewReader(lines(t, say...)), AddRun{Messages: 2}, r)
		if !errors.Is(err, ErrDialog) || !in.closed {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The round has room for it, but the entry is here already.
	for name, say := range map[string][]any{"copied twice": {batch, added, batch}, "moved, then copied": {move, batch}} {
		if _, err := Add(&sink{}, strings.NewReader(lines(t, say...)), AddRun{Messages: 9}, &records{t: t}); !errors.Is(err, ErrDialog) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What an earlier run left can only be found, not claimed.
	if _, err := Add(&sink{}, strings.NewReader(lines(t, added, done)), AddRun{Messages: 2, Pending: &pair}, &records{t: t, intent: &pair}); !errors.Is(err, ErrDialog) {
		t.Errorf("added for an earlier run's batch: %v", err)
	}
	// A program that says nothing, or stops talking.
	for _, say := range []string{"", lines(t, batch), `{"say":"added"`} {
		if _, err := Add(&sink{}, strings.NewReader(say), AddRun{Messages: 2}, &records{t: t}); !errors.Is(err, ErrEnded) {
			t.Errorf("%q: %v", say, err)
		}
	}
	// One that never stops: names for the page are bounded, and so are lines.
	endless := strings.Repeat(lines(t, said{Say: "folder", Folder: &FolderNote{Folder: "a", Here: "b", Reason: TooDeep}}), maxLines+1)
	r := &records{t: t}
	if _, err := Add(&sink{}, strings.NewReader(endless), AddRun{Messages: 2}, r); !errors.Is(err, ErrDialog) || len(r.folders) != maxNoted {
		t.Errorf("endless: %v, %d folders", err, len(r.folders))
	}
}

func TestTheBrokerCleansWhatThePageShows(t *testing.T) {
	n := said{Say: "not_copied", NotCopied: &NotCopied{ID: strings.Repeat("ab", 16), Folder: "Work\u202e<b>\x07" + strings.Repeat("é", 500), Reason: Empty}}
	f := said{Say: "folder", Folder: &FolderNote{Folder: "نامه\u200cها", Here: "a\nb", Reason: TooDeep}}
	r := &records{t: t}
	a, err := Add(&sink{}, strings.NewReader(lines(t, n, n, f, done)), AddRun{Messages: 2}, r)
	if err != nil || a.NotCopied[Empty] != 2 {
		t.Fatalf("%+v, %v", a, err)
	}
	if got := r.notCopied[0].Folder; !strings.HasPrefix(got, "Work\ufffd<b>\ufffdéé") || !strings.HasSuffix(got, "é…") {
		t.Errorf("folder = %q", got)
	}
	if got := r.folders[0]; got.Folder != "نامه\u200cها" || got.Here != "a\ufffdb" {
		t.Errorf("folder = %+v", got)
	}
}

func TestJunkIsSaid(t *testing.T) {
	for _, i := range []Intent{{Folder: "Spam mails", Junk: true}, {Folder: "Junk Mail"}, {Folder: "SPAM"}} {
		i.Before, i.Messages = before, pair.Messages
		say := lines(t, said{Say: "batch", Batch: &i}, said{Say: "stopped", Ended: &ended{Reason: NoConnection}})
		if a, err := Add(&sink{}, strings.NewReader(say), AddRun{Messages: 2}, &records{t: t}); !a.Junk || !a.Unanswered {
			t.Errorf("%+v: %+v, %v", i, a, err)
		}
		// Also when only an earlier run may have put mail there.
		if a, _ := Add(&sink{}, strings.NewReader(""), AddRun{Messages: 2, Pending: &i}, &records{t: t, intent: &i}); !a.Junk || !a.Unanswered {
			t.Errorf("earlier %+v: %+v", i, a)
		}
	}
}

// Two messages' IDs.
var idA, idB = strings.Repeat("ab", 16), strings.Repeat("cd", 16)

func TestChooseTakesOnlyNamesOfMessages(t *testing.T) {
	name := func(n string) said { return said{Say: "name", Name: []byte(n)} }
	chosen := func(c Chosen) said { return said{Say: "chosen", Chosen: &c} }
	good := Chosen{Total: 5, Here: 1, Unfit: map[string]int{Empty: 1}, Before: 1, Messages: 1, Bytes: 10, Left: 1, Next: Place{Time: 5, Offset: 6}}
	run := func(say ...any) (Chosen, string, error) {
		var round bytes.Buffer
		c, err := Choose(&sink{}, strings.NewReader(lines(t, say...)), ChooseRun{After: Place{Time: 5, Offset: 5}, Earlier: []string{idA, idB}}, &round, (&records{t: t}).NotCopied)
		return c, round.String(), err
	}
	c, round, err := run(name(".Work/cur/a\nb:2,S"), name(".Work/dovecot-keywords"), chosen(good))
	if err != nil || c.Left != 1 || round != ".Work/cur/a\nb:2,S\x00.Work/dovecot-keywords\x00" {
		t.Errorf("chosen = %+v, %q, %v", c, round, err)
	}
	good.Apart = []string{idB}
	if c, _, err = run(name("cur/a"), chosen(good)); err != nil || !slices.Equal(c.Apart, good.Apart) {
		t.Errorf("chosen = %+v, %v", c, err)
	}
	for _, n := range []string{"", "/etc/passwd", "../cur/a", "../../x/cur/a", "../dovecot-keywords", "cur/../a", "cur/..", "cur/", "cur/a/b", "cur", "a", "tmp/a",
		"x/cur/a", "./cur/a", "../new/a", ".A/.B/cur/a", ".A//cur/a", "cur/a\x00b", "cur/.hidden", "cur/" + strings.Repeat("a", MaxPathBytes), "-e/cur/a", "dovecot.index"} {
		if _, _, err := run(name("cur/good"), name(n), chosen(good)); !errors.Is(err, ErrDialog) {
			t.Errorf("name %q: %v", n, err)
		}
	}
	change := func(f func(*Chosen)) said { c := good; f(&c); return chosen(c) }
	for what, say := range map[string][]any{
		"one name twice":          {name("cur/a"), name("cur/a"), chosen(good)},
		"fewer names than chosen": {chosen(good)},
		"a place before the last": {name("cur/a"), change(func(c *Chosen) { c.Next = Place{Time: 5, Offset: 5} })},
		"a sum that is wrong":     {name("cur/a"), change(func(c *Chosen) { c.Left = 7 })},
		"less than none":          {name("cur/a"), change(func(c *Chosen) { c.Left, c.Here = -1, 3 })},
		"a reason of its own":     {name("cur/a"), change(func(c *Chosen) { c.Unfit = map[string]int{"x": 1} })},
		"nothing chosen, but left": {change(func(c *Chosen) {
			c.Messages, c.Bytes, c.Left = 0, 0, 2
		})},
		"apart, and nobody asked": {name("cur/a"), change(func(c *Chosen) { c.Apart = []string{strings.Repeat("ef", 16)} })},
		"apart, and there twice":  {name("cur/a"), change(func(c *Chosen) { c.Apart = []string{idA, idA} })},
		"words after the end":     {name("cur/a"), chosen(good), chosen(good)},
		"a batch":                 {batch},
	} {
		if _, _, err := run(say...); !errors.Is(err, ErrDialog) {
			t.Errorf("%s: %v", what, err)
		}
	}
	var stop *Stop
	if _, _, err := run(said{Say: "stopped", Ended: &ended{Reason: ListTooLong}}); !errors.As(err, &stop) || stop.Reason != ListTooLong {
		t.Errorf("stopped: %v", err)
	}
}

func TestTheKeyIsNotPrinted(t *testing.T) {
	s := Server{Host: "mail.host.test", User: "a@b.test", Key: "hunter2"}
	r := AddRun{Server: s}
	for _, text := range []string{fmt.Sprint(s), fmt.Sprintf("%+v %#v %s %q", s, s, s, &s), fmt.Sprintf("%+v %v", r, []Server{s})} {
		if strings.Contains(text, "hunter2") {
			t.Errorf("printed %s", text)
		}
	}
}

// FuzzAdd plays every program there can be. records checks the rules.
func FuzzAdd(f *testing.F) {
	f.Add(lines(f, batch, added, done), false, 2)
	f.Add(lines(f, batch, found(11, 10, 1000), done), false, 2)
	f.Add(lines(f, found(12, 11, 1200), said{Say: "done", Ended: &ended{Same: 2}}), true, 2)
	f.Add(lines(f, said{Say: "moved", Moved: []Move{{entry("x", "one"), e1}}}, said{Say: "folder", Folder: &FolderNote{"a", "b", TooDeep}}), false, 3)
	f.Add(lines(f, said{Say: "not_copied", NotCopied: &NotCopied{strings.Repeat("ab", 16), "a\x01", 1, 1, Empty}}, said{Say: "stopped", Ended: &ended{Reason: Asked}}), false, 3)
	f.Fuzz(func(t *testing.T, say string, earlier bool, messages int) {
		run := AddRun{Messages: messages % (MaxRoundMessages + 1)}
		r := &records{t: t}
		if earlier {
			run.Pending, r.intent = &pair, &pair
		}
		in := &sink{}
		a, err := Add(in, strings.NewReader(say), run, r)
		if !in.closed || (r.intent != nil) != a.Unanswered {
			t.Errorf("closed %v, intent %v, unanswered %v", in.closed, r.intent != nil, a.Unanswered)
		}
		if a.Copied+2*a.Moved != len(r.kept)/recordBytes {
			t.Errorf("counted %+v, kept %d records", a, len(r.kept)/recordBytes)
		}
		if err == nil && a.Unanswered {
			t.Error("done with a batch unanswered")
		}
	})
}

func FuzzChoose(f *testing.F) {
	f.Add(lines(f, said{Say: "name", Name: []byte("cur/1")}, said{Say: "chosen", Chosen: &Chosen{Total: 1, Messages: 1, Next: Place{1, 1}}}))
	f.Fuzz(func(t *testing.T, say string) {
		var round bytes.Buffer
		c, err := Choose(&sink{}, strings.NewReader(say), ChooseRun{}, &round, (&records{t: t}).NotCopied)
		names := bytes.Split(bytes.TrimSuffix(round.Bytes(), []byte{0}), []byte{0})
		for _, n := range names {
			if s := string(n); s != "" && (s[0] == '/' || slices.Contains(strings.Split(s, "/"), "..") || len(s) > MaxPathBytes) {
				t.Errorf("a name for rsync: %q", s)
			}
		}
		if err == nil && (c.Messages > MaxRoundMessages || c.Messages > 0 && !(Place{}).before(c.Next)) {
			t.Errorf("chosen %+v", c)
		}
	})
}

var _ io.WriteCloser = (*sink)(nil)
