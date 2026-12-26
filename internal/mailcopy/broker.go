package mailcopy

import (
	"bufio"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

// This file is the account broker's end of the dialog. It believes nothing
// the program says that it can count or bound itself: a line that breaks a
// rule of the dialog ends it with ErrDialog. It opens nothing and starts
// nothing; the caller starts the program and gives its stdin and stdout,
// and ends it by its own clock if it hangs.

// maxNoted is how many messages and folders one run names to the broker.
// The rest is only counted.
const maxNoted = 100

// Disk is what Add needs of the broker: the mailbox's records on the disk.
// Each call returns when the disk has it, so with the file and its folder
// synced.
type Disk interface {
	// Stopped says whether the copy is to end before its next batch.
	Stopped() bool
	// Announce writes the intent. The batch may be in the air as soon as
	// it returns, and Add never calls it while another intent stands.
	Announce(Intent) error
	// Keep appends records to the kept list (after cutting it to
	// WholeRecords), and only then removes the intent, if one stands. No
	// records means that nothing of the batch arrived.
	Keep(records []byte) error
	// Doubtful notes that n messages may be here twice. It comes before the
	// Keep that ends their batch: a cut between the two counts them again,
	// and one after it would have lost them.
	Doubtful(n int) error
	// NotCopied and Folder note what the page shows. Both are cleaned and
	// at most maxNoted a run, and both can come again in a later run: a
	// message has its ID, a folder its name.
	NotCopied(NotCopied) error
	Folder(FolderNote) error
}

// Stop is how the program ended before its work was done.
type Stop struct {
	Reason string // one of the reasons in protocol.go
	Detail string // the mail server's answer without its words, or ""
}

func (s *Stop) Error() string {
	if s.Detail != "" {
		return "the mail copy stopped: " + s.Reason + " (" + s.Detail + ")"
	}
	return "the mail copy stopped: " + s.Reason
}

// ErrEnded is a program that ended in the middle of the dialog.
var ErrEnded = errors.New("the mail copy program ended before its work was done")

// dialog reads the program's lines and writes the broker's.
type dialog struct {
	in    io.WriteCloser
	out   *bufio.Reader
	lines int
}

func open(in io.WriteCloser, out io.Reader, s start) (*dialog, error) {
	d := &dialog{in: in, out: bufio.NewReaderSize(out, maxLine)}
	line, err := encodeLine(s)
	if err != nil {
		return nil, err
	}
	return d, d.write(line)
}

func (d *dialog) write(line []byte) error {
	if _, err := d.in.Write(line); err != nil {
		return ErrEnded
	}
	return nil
}

func (d *dialog) tell(t told) error {
	line, err := encodeLine(t)
	if err != nil {
		return err
	}
	return d.write(line)
}

// next reads one line, and checks that it has the one field its word goes
// with.
func (d *dialog) next() (said, error) {
	line, err := d.out.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return said{}, ErrDialog
	}
	if err != nil {
		return said{}, ErrEnded
	}
	if d.lines++; d.lines > maxLines {
		return said{}, ErrDialog
	}
	var s said
	if decode(line[:len(line)-1], &s) != nil {
		return said{}, ErrDialog
	}
	want := map[string]bool{}
	for word, there := range map[string]bool{
		"name": s.Name != nil, "chosen": s.Chosen != nil, "not_copied": s.NotCopied != nil, "folder": s.Folder != nil,
		"batch": s.Batch != nil, "moved": s.Moved != nil, "ended": s.Ended != nil, "found": s.Found != nil,
	} {
		if there {
			want[word] = true
		}
	}
	field := s.Say
	switch s.Say {
	case "done", "stopped":
		field = "ended"
	case "added", "found":
		field = ""
		delete(want, "found") // none if the folder is gone
		if s.Say == "added" && s.Found != nil {
			return said{}, ErrDialog
		}
	}
	if field == "" && len(want) == 0 || len(want) == 1 && want[field] {
		return s, nil
	}
	return said{}, ErrDialog
}

// end reads the end of the program's words: there is nothing after its last
// line.
func (d *dialog) end() error {
	if _, err := d.out.ReadByte(); !errors.Is(err, io.EOF) {
		return ErrDialog
	}
	return nil
}

// stopped is the program's last line as an error.
func (d *dialog) stopped(e ended) error {
	if !stopReasons[e.Reason] || e.Detail != "" && !detailPattern.MatchString(e.Detail) {
		return ErrDialog
	}
	if err := d.end(); err != nil {
		return err
	}
	return &Stop{Reason: e.Reason, Detail: e.Detail}
}

// checked cleans a note of the program, or refuses it.
func (n NotCopied) checked() (NotCopied, bool) {
	n.Folder = shown(n.Folder)
	return n, validID(n.ID) && messageReasons[n.Reason] && n.Size >= 0 && n.Folder != "" &&
		n.Date >= 0 && n.Date <= time.Now().Add(24*time.Hour).Unix()
}

// eachOnce says whether these are IDs, at most most, and none is there twice.
func eachOnce(ids []string, most int) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if !validID(id) || seen[id] || len(seen) == most {
			return false
		}
		seen[id] = true
	}
	return true
}

func (f FolderNote) checked() (FolderNote, bool) {
	f.Folder, f.Here = shown(f.Folder), shown(f.Here)
	return f, folderReasons[f.Reason] && f.Folder != "" && f.Here != ""
}

// ChooseRun is what a run of "choose" needs beside the folder: how long the
// two lists in it are, and where the last round of this listing ended (the
// zero Place for the first).
type ChooseRun struct {
	ListBytes int64
	KeptBytes int64
	After     Place
	// Earlier are the IDs (NotCopied, Added.Missed) of at most MaxEarlier
	// messages, each once, that another source could not deliver.
	Earlier []string
}

// MaxEarlier is how many messages of other sources a run is asked about.
const MaxEarlier = 4 * maxNoted

// Choose has the program pick the next round. It writes the names to round,
// each with a NUL after it, for rsync's --files-from and for Add; note gets
// the first messages that cannot be copied. It closes in. A *Stop is the
// program's own reason; after any error round is not to be used.
func Choose(in io.WriteCloser, out io.Reader, run ChooseRun, round io.Writer, note func(NotCopied) error) (Chosen, error) {
	defer in.Close()
	s := start{Do: "choose", ListBytes: run.ListBytes, KeptBytes: run.KeptBytes, After: &run.After, Earlier: run.Earlier}
	d, err := open(in, out, s)
	if err != nil {
		return Chosen{}, err
	}
	seen := map[string]bool{}
	messages, notes := 0, 0
	for {
		s, err := d.next()
		if err != nil {
			return Chosen{}, err
		}
		switch s.Say {
		case "name":
			name := string(s.Name)
			message, ok := roundName(name)
			if !ok || seen[name] || len(seen) >= MaxRoundMessages+MaxKeywordFiles {
				return Chosen{}, ErrDialog
			}
			seen[name] = true
			if message {
				messages++
			}
			if _, err := io.WriteString(round, name+"\x00"); err != nil {
				return Chosen{}, err
			}
		case "not_copied":
			n, ok := s.NotCopied.checked()
			if notes++; !ok || notes > maxNoted {
				return Chosen{}, ErrDialog
			}
			if err := note(n); err != nil {
				return Chosen{}, err
			}
		case "chosen":
			c := *s.Chosen
			if !c.valid(run.After) || c.Messages != messages || len(seen)-messages > MaxKeywordFiles || !eachOnce(c.Apart, len(run.Earlier)) ||
				slices.ContainsFunc(c.Apart, func(id string) bool { return !slices.Contains(run.Earlier, id) }) {
				return Chosen{}, ErrDialog
			}
			return c, d.end()
		case "stopped":
			return Chosen{}, d.stopped(*s.Ended)
		default:
			return Chosen{}, ErrDialog
		}
	}
}

// AddRun is what a run of "add" needs beside the folder.
type AddRun struct {
	Server    Server
	ListBytes int64
	KeptBytes int64
	Messages  int     // Chosen.Messages of the round
	Pending   *Intent // the intent an earlier run left on the disk, if any
}

// Added is what a run of "add" did, by the broker's own count. It holds as
// far as the run came, with an error too.
type Added struct {
	Copied    int      // are in the kept list now, those of Pending included
	Bytes     int64    // of these, as they were sent
	Moved     int      // were here already, and moved on the old server
	Doubtful  int      // sent again though they may have arrived: perhaps here twice
	Same      int      // are here already under this very name: the old server has it twice
	Missing   int      // were not in the stage: they come with the next listing
	Missed    []string // the IDs of the first of these, at most 100
	NotCopied map[string]int
	// Junk says that mail went, or may have gone, into the folder that
	// trains the spam filter.
	Junk bool
	// Unanswered says that a batch is left whose end nobody knows. Its
	// intent stays on the disk and goes into the next run as Pending.
	Unanswered bool
}

// Add has the program copy a fetched round, and keeps disk up to date with
// each step. It closes in. A nil error is a round that was worked through
// to its end; a *Stop is the program's reason to end early.
func Add(in io.WriteCloser, out io.Reader, run AddRun, disk Disk) (Added, error) {
	defer in.Close()
	a := adding{disk: disk, messages: run.Messages, flying: run.Pending, here: map[Entry]bool{}, sum: Added{NotCopied: map[string]int{}}}
	s := start{Do: "add", ListBytes: run.ListBytes, KeptBytes: run.KeptBytes, Server: &run.Server, Pending: run.Pending}
	var err error
	if a.dialog, err = open(in, out, s); err != nil {
		a.sum.Unanswered = a.flying != nil
		return a.sum, err
	}
	if a.flying != nil {
		a.earlier = true
		a.junk(*a.flying)
	}
	for done := false; !done && err == nil; {
		done, err = a.step()
	}
	a.sum.Unanswered = a.flying != nil
	return a.sum, err
}

type adding struct {
	*dialog
	disk     Disk
	sum      Added
	messages int            // how many the round has, and what arrived of an earlier run's batch
	flying   *Intent        // the batch that may be in the air
	earlier  bool           // that batch is an earlier run's
	here     map[Entry]bool // what this run kept: no entry is taken twice
	notes    int
	folders  int
}

// step reads and answers one line.
func (a *adding) step() (done bool, err error) {
	s, err := a.next()
	if err != nil {
		return false, err
	}
	// With a batch in the air there is one thing to say: what came of it.
	if a.flying != nil && s.Say != "added" && s.Say != "found" && s.Say != "stopped" {
		return false, ErrDialog
	}
	switch s.Say {
	case "found":
		return false, a.found(s.Found)
	case "added":
		// What became of an earlier run's batch, only the folder can tell.
		if a.flying == nil || a.earlier {
			return false, ErrDialog
		}
		return false, a.keep(len(a.flying.Messages))
	case "batch":
		return false, a.batch(*s.Batch)
	case "moved":
		return false, a.moved(s.Moved)
	case "not_copied":
		return false, a.notCopied(*s.NotCopied)
	case "folder":
		n, ok := s.Folder.checked()
		if !ok {
			return false, ErrDialog
		}
		if a.folders++; a.folders > maxNoted {
			return false, nil
		}
		return false, a.disk.Folder(n)
	case "stopped":
		return true, a.stopped(*s.Ended)
	case "done":
		e := *s.Ended
		if e.Missing < 0 || e.Same < 0 || e.Missing > a.messages || e.Same > a.messages || e.Reason != "" || e.Detail != "" || !eachOnce(e.Missed, min(e.Missing, maxNoted)) {
			return false, ErrDialog
		}
		a.sum.Missing, a.sum.Missed, a.sum.Same = e.Missing, e.Missed, e.Same
		// Every message of the round ended somewhere. A program that lost
		// one on its way is wrong, and is not to be believed that the
		// round is done.
		if a.count()+e.Missing+e.Same != a.messages {
			return false, ErrDialog
		}
		return true, a.end()
	}
	return false, ErrDialog
}

// count is how many messages of the round have an end, by what the broker
// saw.
func (a *adding) count() int {
	n := a.sum.Copied + a.sum.Moved
	for _, c := range a.sum.NotCopied {
		n += c
	}
	return n
}

// junk notes a batch for the folder that trains the spam filter. The
// program says which one it is; a folder with one of the usual names counts
// too, for the price of looking for samples once more is small.
func (a *adding) junk(i Intent) {
	switch strings.ToLower(i.Folder) {
	case "junk mail", "junk", "spam":
		a.sum.Junk = true
	}
	a.sum.Junk = a.sum.Junk || i.Junk
}

func (a *adding) batch(b Intent) error {
	if !b.valid() || a.count()+len(b.Messages) > a.messages {
		return ErrDialog
	}
	entries := map[Entry]bool{}
	for _, m := range b.Messages {
		if entries[m.Entry] || a.here[m.Entry] {
			return ErrDialog
		}
		entries[m.Entry] = true
	}
	if a.disk.Stopped() {
		return a.tell(told{Say: "stop"})
	}
	if err := a.disk.Announce(b); err != nil {
		return err
	}
	a.flying = &b
	a.junk(b)
	return a.tell(told{Say: "go"})
}

// keep writes the first n messages of the batch into the kept list. Then
// the batch is answered.
func (a *adding) keep(n int) error {
	messages := a.flying.Messages[:n]
	if err := a.disk.Keep(copiedRecords(messages)); err != nil {
		return err
	}
	for _, m := range messages {
		a.here[m.Entry] = true
		a.sum.Bytes += m.Size
	}
	a.sum.Copied += n
	a.flying = nil
	return nil
}

func (a *adding) found(now *Status) error {
	if a.flying == nil || now != nil && now.Size < 0 {
		return ErrDialog
	}
	n, certain := a.flying.arrived(now)
	if a.earlier {
		a.messages += n
		a.earlier = false
	}
	if !certain {
		if err := a.disk.Doubtful(len(a.flying.Messages)); err != nil {
			return err
		}
		a.sum.Doubtful += len(a.flying.Messages)
	}
	if err := a.keep(n); err != nil {
		return err
	}
	return a.tell(told{Say: "in", In: n})
}

func (a *adding) moved(moves []Move) error {
	if len(moves) == 0 || a.count()+len(moves) > a.messages {
		return ErrDialog
	}
	seen := map[Entry]bool{}
	for _, m := range moves {
		// The same bytes under another name, each entry once.
		if m.From.content() != m.To.content() || m.From == m.To || seen[m.From] || seen[m.To] {
			return ErrDialog
		}
		seen[m.From], seen[m.To] = true, true
	}
	if err := a.disk.Keep(movedRecords(moves)); err != nil {
		return err
	}
	for _, m := range moves {
		a.here[m.To] = true
	}
	a.sum.Moved += len(moves)
	return nil
}

func (a *adding) notCopied(n NotCopied) error {
	n, ok := n.checked()
	if !ok || a.count() >= a.messages {
		return ErrDialog
	}
	a.sum.NotCopied[n.Reason]++
	if a.notes++; a.notes > maxNoted {
		return nil
	}
	return a.disk.NotCopied(n)
}
