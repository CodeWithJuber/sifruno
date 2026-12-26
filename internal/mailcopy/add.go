package mailcopy

import (
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

const (
	// maxTries is how often a command that the server could not take just
	// now is sent again, and a connection opened again, before the copy
	// stops: with the waits between them, about a minute.
	maxTries = 7
	// A server that asks for a longer wait than this is not waited for.
	maxWait = 10 * time.Minute
	// A connection that broke twice under the same batch may have broken
	// because of a message in it.
	maxLost = 2
	// So many broken connections without one message that arrived are no
	// longer about a message either: to find one in a batch of 100 takes 16.
	maxBroken = 24
	// So many messages refused one after the other are no longer about the
	// messages.
	maxRefused = 200
	// How long to look for a batch whose answer did not come: the server
	// may still be at work on it.
	settleTries = 10
	settleWait  = time.Second
)

// adder is one run of "add".
type adder struct {
	*program
	server  Server
	pace    *pace
	conn    *client // nil when there is none
	memory  *memory
	queued  map[Entry]bool // sent, or to be sent, in this run
	plan    *plan
	targets map[string]target
	moves   []Move
	ended   ended
	refused int // messages, one after the other
	broken  int // connections, one after the other
}

func (p *program) add(s start) error {
	a := &adder{program: p, server: *s.Server, queued: map[Entry]bool{}, pace: &pace{most: commandsPerMinute, sleep: p.sleep}}
	return a.run(s)
}

func (a *adder) run(s start) error {
	defer a.hangUp()
	kept, err := a.kept(s.KeptBytes)
	if err != nil {
		return err
	}
	listed := map[half]bool{}
	folders := map[string]bool{"": true}
	err = a.list(s.ListBytes, func(l listing) error {
		// Folders without mail count as well, but not past what a mailbox
		// here could ever have.
		if dir, sub, ok := strings.Cut(l.path, "/"); ok && l.kind == 'd' && sub == "cur" && folderName(dir) && len(folders) < 10*MaxFolders {
			folders[dir] = true
		}
		if what, folder, file := parsePath(l.path); what == isMessage && l.file() {
			if listed[nameHash(folder, file)] = true; len(listed) > MaxMessages {
				return &Stop{Reason: ListTooLong}
			}
			folders[folder] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	first := len(kept) == 0 && s.Pending == nil
	a.memory = newMemory(kept, listed)
	if s.Pending != nil {
		if _, err := a.settle(*s.Pending, settleTries); err != nil {
			return err
		}
	}
	round, err := a.round()
	if err != nil {
		return err
	}
	for _, i := range round {
		folders[i.folder] = true
	}
	if err := a.planFolders(folders, first); err != nil {
		return err
	}
	byFolder := map[string][]*item{}
	for _, i := range round {
		byFolder[i.folder] = append(byFolder[i.folder], i)
	}
	for _, folder := range sortedKeys(byFolder) {
		if err := a.copyFolder(folder, byFolder[folder]); err != nil {
			return err
		}
	}
	return a.say(said{Say: "done", Ended: &a.ended})
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// planFolders finds each old folder its place. The first copy also makes
// the folders that hold no mail. A later one does not: the owner may have
// deleted them here.
func (a *adder) planFolders(folders map[string]bool, first bool) error {
	var here []mailbox
	ans, err := a.ask(func(c *client) (ans answer, err error) {
		here, ans, err = c.folders(a.ctx)
		return ans, err
	})
	if err != nil {
		return err
	}
	if !ans.ok() {
		return &Stop{Reason: ServerBusy, Detail: ans.detail()}
	}
	a.targets, a.plan = planFolders(sortedKeys(folders), here)
	if !first {
		return nil
	}
	for _, folder := range sortedKeys(a.targets) {
		if t := a.targets[folder]; t.reason == "" && a.plan.here[fold(t.name)] == "" {
			if _, err := a.create(folder); err != nil {
				return err
			}
		}
	}
	return nil
}

// create makes an old folder's place here, with the folders above it, and
// subscribes to it, as mail programs show only those. If the server does
// not make it, its mail goes to MovedMail.
func (a *adder) create(folder string) (target, error) {
	t := a.targets[folder]
	name := t.name
	for end := 0; end <= len(name); end++ {
		if end < len(name) && name[end] != '/' {
			continue
		}
		part := quotedFolder(name[:end])
		ans, err := a.ask(func(c *client) (answer, error) { return c.command(a.ctx, "CREATE "+part, nil) })
		if err != nil {
			return t, err
		}
		if !ans.ok() && ans.code != "ALREADYEXISTS" {
			if end < len(name) {
				continue // the last one decides
			}
			if fold(name) == fold(MovedMail) {
				return t, &Stop{Reason: NoFolder, Detail: ans.detail()}
			}
			reason := FolderRefused
			if ans.code == "OVERQUOTA" || ans.code == "LIMIT" {
				reason = TooMany
			}
			a.targets[folder] = a.plan.moved(reason)
			return a.targets[folder], nil
		}
		a.plan.here[fold(name[:end])] = name[:end]
		if ans.ok() {
			if _, err := a.ask(func(c *client) (answer, error) { return c.command(a.ctx, "SUBSCRIBE "+part, nil) }); err != nil {
				return t, err
			}
		}
	}
	return t, nil
}

// copyFolder adds one old folder's messages of the round.
func (a *adder) copyFolder(folder string, items []*item) error {
	var keywords []string
	if slices.ContainsFunc(items, func(i *item) bool { return hasKeywords(i.file) }) {
		keywords = a.keywords(folder)
	}
	var batch []*item
	var bytes int64
	var twice []Entry
	noted := false
	flush := func() error {
		if err := a.sayMoves(); err != nil || len(batch) == 0 {
			return err
		}
		err := a.deliver(folder, batch, &noted)
		batch, bytes = nil, 0
		return err
	}
	for _, i := range items {
		if a.ctx.Err() != nil {
			return errGone
		}
		i.flags = flags(i.file, keywords)
		var no refusal
		err := a.scan(i)
		switch {
		case err != nil && !errors.As(err, &no):
			return err
		case err != nil && no == missing:
			a.miss(i.id())
			continue
		case err != nil:
			if err := a.say(said{Say: "not_copied", NotCopied: new(i.note(string(no)))}); err != nil {
				return err
			}
			continue
		case a.memory.kept[i.entry]:
			a.ended.Same++
			continue
		case a.queued[i.entry]:
			twice = append(twice, i.entry)
			continue
		}
		if move, ok := a.memory.moved(i.entry); ok {
			if a.moves = append(a.moves, move); len(a.moves) == MaxBatchMessages {
				if err := a.sayMoves(); err != nil {
					return err
				}
			}
			continue
		}
		if len(batch) == MaxBatchMessages || len(batch) > 0 && bytes+i.size > MaxBatchBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		a.queued[i.entry] = true
		batch = append(batch, i)
		bytes += i.size
	}
	if err := flush(); err != nil {
		return err
	}
	for _, e := range twice {
		if a.memory.kept[e] {
			a.ended.Same++
		} else {
			a.miss(hex.EncodeToString(e[:len(half{})])) // the first of them did not arrive
		}
	}
	return nil
}

// miss counts a message that comes with the next listing.
func (a *adder) miss(id string) {
	if a.ended.Missing++; len(a.ended.Missed) < maxNoted && !slices.Contains(a.ended.Missed, id) {
		a.ended.Missed = append(a.ended.Missed, id)
	}
}

func (a *adder) scan(i *item) error {
	f, err := a.fetched(i.path)
	if err != nil {
		return err
	}
	defer f.Close()
	return scan(f, i)
}

func (a *adder) sayMoves() error {
	if len(a.moves) == 0 {
		return nil
	}
	err := a.say(said{Say: "moved", Moved: a.moves})
	a.moves = nil
	return err
}

// job is a batch, or a part of one that was refused as a whole.
type job struct {
	items []*item
	tries int // the server could not take it just now
	lost  int // the connection broke under it
}

// deliver sends a batch. If it is refused it is split until the message at
// fault is alone; that one is not copied, and the others are.
func (a *adder) deliver(folder string, batch []*item, noted *bool) error {
	jobs := []job{{items: batch}}
	creates := 0
	for len(jobs) > 0 {
		j := jobs[len(jobs)-1]
		jobs = jobs[:len(jobs)-1]
		before, err := a.before(folder, &creates)
		if err != nil {
			return err
		}
		t := a.targets[folder]
		if t.reason != "" && !*noted {
			*noted = true
			if err := a.say(said{Say: "folder", Folder: &FolderNote{Folder: oldName(folder), Here: shown(t.name), Reason: t.reason}}); err != nil {
				return err
			}
		}
		intent := Intent{Folder: t.name, Junk: t.junk, Before: before}
		for _, i := range j.items {
			intent.Messages = append(intent.Messages, Message{Entry: i.entry, Size: i.size})
		}
		if err := a.say(said{Say: "batch", Batch: &intent}); err != nil {
			return err
		}
		switch t, err := a.hear(); {
		case err != nil:
			return err
		case t.Say == "stop":
			return &Stop{Reason: Asked}
		case t.Say != "go":
			return ErrDialog
		}
		ans, changed, err := a.send(t.name, j.items)
		if err == nil && ans.ok() {
			a.refused, a.broken = 0, 0
			for _, i := range j.items {
				a.memory.add(i.entry)
			}
			if err := a.say(said{Say: "added"}); err != nil {
				return err
			}
			continue
		}
		if a.ctx.Err() != nil {
			return errGone
		}
		// Everything but an OK ends the connection. After some errors the
		// server goes on reading the messages as if they were commands, and
		// it is not said which errors those are.
		a.hangUp()
		looks := 1
		if err != nil && changed == nil {
			looks = settleTries
		}
		if ans.retry > 0 {
			if err := a.wait(ans.retry); err != nil {
				return err
			}
		}
		arrived, err := a.settle(intent, looks)
		if err != nil {
			return err
		}
		if arrived > 0 {
			a.refused, a.broken, j.tries, j.lost = 0, 0, 0, 0
		}
		if j.items = j.items[arrived:]; len(j.items) == 0 {
			continue
		}
		split := false
		switch {
		case changed != nil:
			a.miss(changed.id())
			j.items = slices.DeleteFunc(slices.Clone(j.items), func(i *item) bool { return i == changed })
		case ans.word == "": // the connection broke
			if a.broken++; a.broken == maxBroken {
				return &Stop{Reason: NoConnection}
			}
			j.lost++
			split = j.lost == maxLost
		case ans.code == "OVERQUOTA":
			return &Stop{Reason: MailboxFull, Detail: ans.detail()}
		case ans.code == "TRYCREATE" || ans.code == "NONEXISTENT":
			// The folder went away. before makes it again.
		case ans.retry > 0 || justNow(ans):
			if j.tries++; j.tries == maxTries {
				return &Stop{Reason: ServerBusy, Detail: ans.detail()}
			}
			if ans.retry == 0 {
				if err := a.wait(backoff(j.tries)); err != nil {
					return err
				}
			}
		default:
			split = true
		}
		switch {
		case len(j.items) == 0:
		case !split:
			jobs = append(jobs, j)
		case len(j.items) > 1:
			middle := len(j.items) / 2
			jobs = append(jobs, job{items: j.items[middle:]}, job{items: j.items[:middle]})
		default:
			if err := a.say(said{Say: "not_copied", NotCopied: new(j.items[0].note(Refused))}); err != nil {
				return err
			}
			if a.refused++; a.refused == maxRefused {
				return &Stop{Reason: ServerRefuses, Detail: ans.detail()}
			}
		}
	}
	return nil
}

// justNow says whether a refusal is about this moment and not about what
// was asked.
func justNow(a answer) bool { return a.code == "UNAVAILABLE" || a.code == "INUSE" }

// before asks for the counts of the folder's place here, and makes it if it
// is not there.
func (a *adder) before(folder string, creates *int) (Status, error) {
	for {
		now, err := a.status(a.targets[folder].name)
		if err != nil {
			return Status{}, err
		}
		if now != nil {
			return *now, nil
		}
		if *creates++; *creates > 3 {
			if fold(a.targets[folder].name) == fold(MovedMail) {
				return Status{}, &Stop{Reason: NoFolder}
			}
			a.targets[folder] = a.plan.moved(FolderRefused)
			*creates = 0
			continue
		}
		if _, err := a.create(folder); err != nil {
			return Status{}, err
		}
	}
}

func (a *adder) status(folder string) (now *Status, err error) {
	ans, err := a.ask(func(c *client) (ans answer, err error) {
		now, ans, err = c.status(a.ctx, folder)
		return ans, err
	})
	if err != nil {
		return nil, err
	}
	if now == nil && ans.code != "NONEXISTENT" && ans.code != "TRYCREATE" {
		return nil, &Stop{Reason: ServerBusy, Detail: ans.detail()}
	}
	return now, nil
}

// send hands a batch to the server. changed is the message whose file was
// not what it was a moment ago; the command was then not completed.
func (a *adder) send(folder string, batch []*item) (ans answer, changed *item, err error) {
	ans, err = a.conn.add(a.ctx, folder, batch, func(w io.Writer, i *item) error {
		f, err := a.fetched(i.path)
		if err == nil {
			defer f.Close()
			err = send(w, f, *i)
		}
		var no refusal
		if errors.Is(err, errChanged) || errors.As(err, &no) {
			changed = i
			return errChanged
		}
		return err
	})
	var bye *serverError
	if errors.As(err, &bye) && bye.retry > 0 {
		return answer{word: "BYE", code: bye.code, retry: bye.retry}, nil, err
	}
	return ans, changed, err
}

// settle tells the broker what is in the folder of a batch without an OK,
// and hears how many of its messages are there. It looks more than once if
// the server may still be busy with it.
func (a *adder) settle(i Intent, looks int) (arrived int, err error) {
	var now *Status
	for look := 1; ; look++ {
		if now, err = a.status(i.Folder); err != nil {
			return 0, err
		}
		if n, _ := i.arrived(now); now == nil || n == len(i.Messages) || look >= looks {
			break
		}
		if err := a.sleep(a.ctx, settleWait); err != nil {
			return 0, errGone
		}
	}
	if err := a.say(said{Say: "found", Found: now}); err != nil {
		return 0, err
	}
	t, err := a.hear()
	if err != nil {
		return 0, err
	}
	if t.Say != "in" || t.In < 0 || t.In > len(i.Messages) {
		return 0, ErrDialog
	}
	for _, m := range i.Messages[:t.In] {
		a.memory.add(m.Entry)
	}
	return t.In, nil
}

// ask sends a command that may be sent twice: again after a broken
// connection, and later when the server cannot take it just now. An error
// inside the server is tried three times, for Stalwart also says it to a
// folder's name that another one has in other letters.
func (a *adder) ask(command func(*client) (answer, error)) (answer, error) {
	for try := 1; ; try++ {
		if err := a.dial(); err != nil {
			return answer{}, err
		}
		ans, err := command(a.conn)
		var stop *Stop
		var bye *serverError
		switch {
		case a.ctx.Err() != nil:
			return answer{}, errGone
		case errors.As(err, &stop):
			return answer{}, err
		case err == nil && ans.retry == 0 && !justNow(ans) && (ans.code != "CONTACTADMIN" || try == 3):
			return ans, nil
		case errors.As(err, &bye):
			ans = bye.answer
		}
		if try == maxTries {
			if ans.word == "" {
				return answer{}, &Stop{Reason: NoConnection}
			}
			return answer{}, &Stop{Reason: ServerBusy, Detail: ans.detail()}
		}
		a.hangUp()
		if err := a.wait(max(ans.retry, backoff(try))); err != nil {
			return answer{}, err
		}
	}
}

// dial opens a connection if there is none.
func (a *adder) dial() error {
	for try := 1; a.conn == nil; try++ {
		conn, err := connect(a.ctx, a.server, a.pace)
		if err == nil {
			a.conn = conn
			break
		}
		if a.ctx.Err() != nil {
			return errGone
		}
		var stop *Stop
		if errors.As(err, &stop) {
			return err
		}
		stop = &Stop{Reason: NoConnection}
		wait := backoff(try)
		var said *serverError
		if errors.As(err, &said) {
			stop = &Stop{Reason: ServerBusy, Detail: said.detail()}
			wait = max(wait, said.retry)
		}
		if try == maxTries {
			return stop
		}
		if err := a.wait(wait); err != nil {
			return err
		}
	}
	return nil
}

func (a *adder) hangUp() {
	if a.conn != nil {
		a.conn.close()
		a.conn = nil
	}
}

// backoff is 1, 2, 4, 8, 15 and 15 seconds.
func backoff(try int) time.Duration {
	return min(time.Second<<min(try-1, 10), 15*time.Second)
}

func (a *adder) wait(d time.Duration) error {
	if d > maxWait {
		return &Stop{Reason: ServerBusy}
	}
	if a.sleep(a.ctx, d) != nil {
		return errGone
	}
	return nil
}
