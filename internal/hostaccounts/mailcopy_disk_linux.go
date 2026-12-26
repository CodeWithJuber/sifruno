package hostaccounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"
	"sifruno/internal/mailcopy"
)

// mailCopyFolder is a mailbox's folder <state>/mailmove/<account id>/<name>
// (mailMoveDir), open while its old mail is copied. Every name in it is
// reached through dir, so that nothing is made anew once the folder was
// removed (Forget). Beside the key it holds:
//
//	copy     how far the copy is, and its report (mailCopyBooks)
//	copied   the kept list of internal/mailcopy, which is only added to
//	intent   the batch that may be in the air (mailCopyIntent)
//	samples  what of the mailbox the spam filter had learned from before
//	stage/   what the program sees, thrown away after each run
//
// A write of the first four is on the disk, with the folder, when its call
// returns. A broker that is older than these files leaves them alone.
type mailCopyFolder struct {
	dir  *os.File
	path string
	// step is told before each write, by name; its error is the write's.
	step func(name string) error // tests only
}

const (
	copyBooks   = "copy"
	copyKept    = "copied"
	copyIntent  = "intent"
	copySamples = "samples"
	copyStage   = "stage"

	// A record of the kept list is one byte, 'c' for a message that is here
	// and 'm' for the place on the old server that one was moved from, and
	// the message's entry (internal/mailcopy, kept.go).
	keptCopied = 'c'
	keptMoved  = 'm'
	keptRecord = 1 + len(mailcopy.Entry{})

	maxCopyFile = 8 << 20
)

// mailCopyBooks is what the disk has of one mailbox's copy.
type mailCopyBooks struct {
	// MailID is Stalwart's id of the mailbox that the kept list belongs to.
	MailID string   `json:"mail_id"`
	Actor  string   `json:"actor"`
	Copy   MailCopy `json:"copy"`
	// KeptBytes is how much of the kept list Copy counts. What a cut left
	// behind it is counted at the next look.
	KeptBytes int64             `json:"kept_bytes"`
	NotCopied []mailCopyNote    `json:"not_copied"`
	Folders   []MailFolderMoved `json:"folders"`
	Unfetched int               `json:"unfetched"`
	Missed    []string          `json:"missed,omitempty"` // the IDs of the first of Unfetched
	// Source is the migration whose list NotCopied, Unfetched and Missed go by,
	// absent in books from before there was this field.
	Source string `json:"source,omitempty"`
	// Earlier is what the sources before it could not deliver, while Source is a
	// backup file that does not have it: that proves nothing about a message.
	// Copy counts these too, in Found and in NotCopied. The list of a server
	// says all that there is, so it leaves none.
	Earlier mailCopyEarlier `json:"earlier,omitzero"`
}

// mailCopyNote is a message that was not copied, with mailcopy's ID for it,
// which is absent in books from before there was this field.
type mailCopyNote struct {
	ID string `json:"id,omitempty"`
	MailNotCopied
}

// mailCopyEarlier is as the fields of mailCopyBooks with these names. More is
// how many messages were not copied and are in neither.
type mailCopyEarlier struct {
	NotCopied []mailCopyNote `json:"not_copied,omitempty"`
	More      int            `json:"more,omitempty"`
	Unfetched int            `json:"unfetched,omitempty"`
	Missed    []string       `json:"missed,omitempty"`
}

func (e mailCopyEarlier) count() int { return len(e.NotCopied) + e.More + e.Unfetched }

// before is what the sources before the one that is source could not deliver,
// as far as the books know.
func (b *mailCopyBooks) before(source string) mailCopyEarlier {
	e := b.Earlier
	if b.Source != source {
		e.More += max(0, b.Copy.NotCopied-e.count()-len(b.NotCopied)-b.Unfetched)
		e.Unfetched += b.Unfetched
		e.NotCopied, e.Missed = slices.Concat(e.NotCopied, b.NotCopied), slices.Concat(e.Missed, b.Missed)
	}
	return e
}

// ids are those of the messages that have one, for the program to look for.
func (e mailCopyEarlier) ids() []string {
	ids := slices.Clone(e.Missed)
	for _, n := range e.NotCopied {
		if n.ID != "" {
			ids = append(ids, n.ID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return ids[:min(len(ids), mailcopy.MaxEarlier)]
}

// left is what of e a backup file does not have and is not here either: apart
// are the IDs of that. notes are what cannot be copied of the file itself, by
// which one without an ID is known again.
func (e mailCopyEarlier) left(apart []string, notes []mailCopyNote) mailCopyEarlier {
	e.NotCopied = slices.DeleteFunc(slices.Clone(e.NotCopied), func(n mailCopyNote) bool {
		if n.ID == "" {
			return slices.ContainsFunc(notes, n.looksLike)
		}
		return !slices.Contains(apart, n.ID)
	})
	missed := len(e.Missed)
	e.Missed = slices.DeleteFunc(slices.Clone(e.Missed), func(id string) bool { return !slices.Contains(apart, id) })
	e.Unfetched = max(0, e.Unfetched-missed+len(e.Missed))
	if more := len(e.NotCopied) - maxCopyNotes; more > 0 {
		e.NotCopied, e.More = e.NotCopied[:maxCopyNotes], e.More+more
	}
	e.Missed = e.Missed[:min(len(e.Missed), maxCopyNotes)]
	return e
}

func (n mailCopyNote) looksLike(o mailCopyNote) bool {
	return n.Folder == o.Folder && n.Bytes == o.Bytes && n.Reason == o.Reason && (n.Date == nil) == (o.Date == nil) && (n.Date == nil || n.Date.Equal(*o.Date))
}

// mailCopyIntent is mailcopy's intent, with the length the kept list had
// before it.
type mailCopyIntent struct {
	KeptBytes int64           `json:"kept_bytes"`
	Intent    json.RawMessage `json:"intent"`
}

// mailCopySamples are the training samples the mailbox had before mail was
// added to its Junk folder. While the file is there, new ones may be the
// copy's.
type mailCopySamples struct {
	Before []string `json:"before"`
}

// FindCopy opens the folder of a mailbox that a move made here, nil when
// there is none. It makes none.
func (d mailMoveDir) FindCopy(accountID, name string) (*mailCopyFolder, error) {
	dir, err := d.open(accountID, name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &mailCopyFolder{dir: dir, path: filepath.Join(d.state, mailMoveFolder, accountID, name)}, nil
}

// Copies are the folders there are, each an account's id and a mailbox's
// name.
func (d mailMoveDir) Copies() (all [][2]string, err error) {
	accounts, err := os.ReadDir(filepath.Join(d.state, mailMoveFolder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, a := range accounts {
		boxes, e := os.ReadDir(filepath.Join(d.state, mailMoveFolder, a.Name()))
		err = errors.Join(err, e)
		for _, b := range boxes {
			if idPattern.MatchString(a.Name()) && validMailboxName(b.Name()) {
				all = append(all, [2]string{a.Name(), b.Name()})
			}
		}
	}
	return all, err
}

func (f *mailCopyFolder) before(step string) error {
	if f.step == nil {
		return nil
	}
	return f.step(step)
}

func (f *mailCopyFolder) has(name string) (bool, error) {
	var st unix.Stat_t
	err := unix.Fstatat(int(f.dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	return err == nil, err
}

func (f *mailCopyFolder) save(name string, v any) error {
	raw, err := json.Marshal(v)
	if err == nil {
		err = f.before("save " + name)
	}
	if err != nil {
		return err
	}
	return saveIn(f.dir, name, append(raw, '\n'))
}

// errKeptUnread is a file, or the folder, that is there and that this server's
// disk does not hand over, apart from one that it could not write.
var errKeptUnread = errors.New("what is kept for a mailbox cannot be read")

// load reads what save wrote. There is none is no error. What nobody wrote so
// is ErrUnavailable.
func (f *mailCopyFolder) load(name string, out any) (bool, error) {
	fd, err := unix.Openat(int(f.dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: %s: %w", errKeptUnread, name, err)
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxCopyFile+1))
	if err != nil {
		return false, fmt.Errorf("%w: %w", errKeptUnread, err)
	}
	if len(raw) > maxCopyFile || json.Unmarshal(raw, out) != nil {
		return false, ErrUnavailable
	}
	return true, nil
}

func (f *mailCopyFolder) remove(name string) error {
	if err := f.before("remove " + name); err != nil {
		return err
	}
	err := unix.Unlinkat(int(f.dir.Fd()), name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return errors.Join(err, f.dir.Sync())
}

// key is the mailbox's copy key; none is an empty one.
func (f *mailCopyFolder) key() (key copyKey, err error) {
	if _, err = f.load("key", &key); err != nil {
		return copyKey{}, err
	}
	return key, nil
}

// books reads how far the copy is, with what the kept list has since the
// books were written. ok is false when there are none that can be read.
func (f *mailCopyFolder) books() (b mailCopyBooks, ok bool, err error) {
	ok, err = f.load(copyBooks, &b)
	if errors.Is(err, ErrUnavailable) || ok && (!b.Copy.valid() || !stalwartID.MatchString(b.MailID)) {
		return mailCopyBooks{}, false, nil
	}
	if !ok || err != nil {
		return mailCopyBooks{}, false, err
	}
	kept, err := f.kept(os.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return b, true, nil
	}
	if err != nil {
		return mailCopyBooks{}, false, err
	}
	defer kept.Close()
	size, err := f.sound(kept)
	if err != nil {
		return mailCopyBooks{}, false, err
	}
	if size > b.KeptBytes {
		here, added, err := countKept(io.NewSectionReader(kept, b.KeptBytes, size-b.KeptBytes))
		if err != nil {
			return mailCopyBooks{}, false, err
		}
		b.add(here)
		b.Copy.Added += added
		b.KeptBytes = size
	}
	return b, true, nil
}

// add counts messages that are here now. Those that a list from before a cut
// did not name yet are no more than it said were to come.
func (b *mailCopyBooks) add(n int) { b.Copy.Copied += min(n, b.Copy.Left()) }

// countKept counts the messages that records of the kept list say are here,
// and those of them that were added: not one that was here already and moved
// on the old server, whose new record follows that of its old place.
func countKept(r io.Reader) (here, added int, err error) {
	buf := make([]byte, 1000*keptRecord)
	moved := false
	for {
		got, err := io.ReadFull(r, buf)
		for b := buf[:got]; len(b) >= keptRecord; b = b[keptRecord:] {
			if b[0] == keptCopied {
				here++
				if !moved {
					added++
				}
			}
			moved = b[0] == keptMoved
		}
		switch {
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			return here, added, nil
		case err != nil:
			return 0, 0, err
		}
	}
}

func (f *mailCopyFolder) kept(flags int) (*os.File, error) {
	fd, err := unix.Openat(int(f.dir.Fd()), copyKept, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), copyKept), nil
}

func (f *mailCopyFolder) intent() (at int64, batch *mailcopy.Intent, err error) {
	var i mailCopyIntent
	there, err := f.load(copyIntent, &i)
	if !there || err != nil {
		return 0, nil, err
	}
	b, err := mailcopy.ParseIntent(append(i.Intent, '\n'))
	if err != nil || i.KeptBytes < 0 {
		return 0, nil, ErrUnavailable
	}
	return i.KeptBytes, &b, nil
}

// sound is how much of the kept list counts: whole records, and of a batch
// that still stands as the intent either every message or none. With a part
// of them nobody can say whether the rest arrived; the folder on the mail
// server can.
func (f *mailCopyFolder) sound(kept *os.File) (int64, error) {
	info, err := kept.Stat()
	if err != nil {
		return 0, err
	}
	size := mailcopy.WholeRecords(info.Size())
	at, batch, err := f.intent()
	if err != nil || batch == nil || size <= at {
		return size, err
	}
	want := make([]byte, 0, len(batch.Messages)*keptRecord)
	for _, m := range batch.Messages {
		want = append(append(want, keptCopied), m.Entry[:]...)
	}
	got := make([]byte, min(size-at, int64(len(want)+1)))
	if _, err := kept.ReadAt(got, at); err != nil {
		return 0, err
	}
	if bytes.Equal(got, want) {
		return size, nil
	}
	return at, nil
}

// settle puts right what a cut left: a torn end of the kept list goes, and
// an intent whose batch is in the list. pending is a batch that still has no
// answer.
func (f *mailCopyFolder) settle() (size int64, pending *mailcopy.Intent, err error) {
	if err = f.before("settle"); err != nil {
		return 0, nil, err
	}
	kept, err := f.kept(os.O_RDWR | os.O_CREATE)
	if err != nil {
		return 0, nil, err
	}
	defer kept.Close()
	if size, err = f.sound(kept); err != nil {
		return 0, nil, err
	}
	// The program is another user; only root enters the folder.
	if err = errors.Join(kept.Chmod(0o644), kept.Truncate(size), kept.Sync(), f.dir.Sync()); err != nil {
		return 0, nil, err
	}
	at, pending, err := f.intent()
	if err != nil || pending == nil || size <= at {
		return size, pending, err
	}
	return size, nil, f.remove(copyIntent)
}

// announce writes the intent.
func (f *mailCopyFolder) announce(batch mailcopy.Intent, keptBytes int64) error {
	raw, err := batch.Encode()
	if err != nil {
		return err
	}
	return f.save(copyIntent, mailCopyIntent{KeptBytes: keptBytes, Intent: raw})
}

// keep adds records to a kept list of size bytes, then removes the intent.
func (f *mailCopyFolder) keep(size int64, records []byte) (int64, error) {
	if len(records) > 0 {
		if err := f.before("keep"); err != nil {
			return size, err
		}
		kept, err := f.kept(os.O_RDWR)
		if err != nil {
			return size, err
		}
		_, err = kept.WriteAt(records, size)
		if err = errors.Join(err, kept.Sync(), kept.Close()); err != nil {
			return size, err
		}
		size += int64(len(records))
	}
	return size, f.remove(copyIntent)
}

// forget removes what is kept of the copying, for another mailbox of the
// same name.
func (f *mailCopyFolder) forget() error {
	for _, name := range []string{copyIntent, copySamples, copyKept, copyBooks} {
		if err := f.remove(name); err != nil {
			return err
		}
	}
	return nil
}

// keepReport removes everything but the books, which hold the report. It goes
// by what is there: a write that was cut off leaves a file of its own.
func (f *mailCopyFolder) keepReport() error {
	all, err := os.ReadDir(f.path)
	if err != nil {
		return fmt.Errorf("%w: %w", errKeptUnread, err)
	}
	for _, one := range all {
		if one.Name() == copyBooks {
			continue
		}
		if err = f.before("remove " + one.Name()); err != nil {
			return err
		}
		if err = os.RemoveAll(filepath.Join(f.path, one.Name())); err != nil {
			return err
		}
	}
	return f.dir.Sync()
}

// ---- The stage --------------------------------------------------------------

func (f *mailCopyFolder) stage() string { return filepath.Join(f.path, copyStage) }

// clear removes the stage. The names in it are the old server's: RemoveAll
// follows none that is a link.
func (f *mailCopyFolder) clear() error { return os.RemoveAll(f.stage()) }

// openStage makes the stage anew, empty but for the kept list.
func (f *mailCopyFolder) openStage() error {
	if err := f.clear(); err != nil {
		return err
	}
	if err := f.folder(int(f.dir.Fd()), copyStage); err != nil {
		return err
	}
	return f.inStage(func(stage int) error {
		return unix.Linkat(int(f.dir.Fd()), copyKept, stage, mailcopy.KeptFile, 0)
	})
}

func (f *mailCopyFolder) inStage(do func(stage int) error) error {
	stage, err := openDirectoryAt(int(f.dir.Fd()), copyStage)
	if err != nil {
		return err
	}
	defer stage.Close()
	return do(int(stage.Fd()))
}

// folder makes a folder that the program may look into.
func (f *mailCopyFolder) folder(parent int, name string) error {
	if err := unix.Mkdirat(parent, name, 0o755); err != nil {
		return err
	}
	made, err := openDirectoryAt(parent, name)
	if err != nil {
		return err
	}
	defer made.Close()
	return made.Chmod(0o755)
}

// staged makes a file for the program to read.
func (f *mailCopyFolder) staged(name string) (file *os.File, err error) {
	err = f.inStage(func(stage int) error {
		_ = unix.Unlinkat(stage, name, 0)
		fd, err := unix.Openat(stage, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
		if err != nil {
			return err
		}
		file = os.NewFile(uintptr(fd), name)
		return file.Chmod(0o644)
	})
	return file, err
}

// emptyFiles throws away the files of a round and makes room for the next.
func (f *mailCopyFolder) emptyFiles() (string, error) {
	path := filepath.Join(f.stage(), mailcopy.FilesFolder)
	if err := os.RemoveAll(path); err != nil {
		return "", err
	}
	return path, f.inStage(func(stage int) error { return f.folder(stage, mailcopy.FilesFolder) })
}
