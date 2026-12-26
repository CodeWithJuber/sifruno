// Package mailcopy adds the mail of a cPanel mailbox to a mailbox here.
//
// It is both ends of one dialog. The program sifruno-mailcopy (Run) reads
// what strangers wrote: the old server's file names, folder names, flags
// and messages. It has no rights: a throwaway user in a box that sees one
// read-only folder and 127.0.0.1. The account broker (Choose and Add) is
// root; it starts the program, and never opens a message or a name the old
// server gave.
//
// # The folder
//
// The program's working directory, BoxFolder in the box, holds:
//
//	list    rsync's listing of the old mailbox (see below)
//	kept    the kept list: what is here already (kept.go)
//	round   the names of this round as Choose wrote them, for "add" only
//	files/  what rsync fetched of them, for "add" only
//
// Everything in it is readable by all (0644, 0755), in a folder only root
// can enter. The listing is that of
//
//	TZ=UTC rsync --list-only -r -8 --one-file-system --exclude=tmp SOURCE/
//
// and only a listing whose rsync ended with 0 is one, or with 24: a message
// was moved or deleted meanwhile. The files come with
//
//	rsync -t --no-links --no-specials --no-devices --chmod=D755,F644 \
//	  --max-size=52428800 --from0 --files-from=round SOURCE/ files/
//
// where the exits 23 and 24 are normal: a message was read, moved or
// deleted meanwhile, and comes with the next listing.
//
// Of a mailbox out of a backup file both come from this server's own disk, as
// rsync would make them (unpacked.go).
//
// # The dialog
//
// Lines of JSON, each at most maxLine bytes, on the program's stdin and
// stdout. The first line in is start: which of the two things to do, how
// long the list and the kept list are, and for "add" the mail server, the
// copy key and what an earlier run left unanswered. The key and the
// certificate go this way only: not in an argument, the environment or the
// folder. The program ends as soon as its stdin does.
//
// "choose" picks the next round from the listing, oldest first, and leaves
// out what the kept list has:
//
//	program: name, name, ... (any) not_copied ... chosen
//
// "add" adds the round's files over IMAP:
//
//	program: found             only if a batch was left unanswered
//	broker:  in
//	program: folder, not_copied, moved     as they come up
//	program: batch                         a batch it wants to send
//	broker:  go  or  stop
//	program: added                         the server said OK
//	     or: found                         refused, or the connection broke:
//	                                       the folder's counts as they are now
//	broker:  in                            how many of the batch are there
//	program: done  or  stopped
//
// There is never more than one batch that may be in the air: the program
// sends none before "go", and the broker says "go" only after the batch is
// on the disk as the intent, with the folder's counts before it.
//
// Whether a batch without an answer arrived is the broker's decision
// (Intent.arrived). A message that is lost is worse than one that is there
// twice, so anything it cannot be sure of is sent again.
package mailcopy

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// BoxFolder is where the box shows the program its folder.
const BoxFolder = "/run/sifruno-mail"

// The names in that folder.
const (
	ListFile    = "list"
	KeptFile    = "kept"
	RoundFile   = "round"
	FilesFolder = "files"
)

// The bounds of a copy. A listing past MaxListBytes or MaxMessages, or a
// kept list past MaxKept, is refused as a whole.
const (
	MaxListBytes = 128 << 20
	MaxMessages  = 500_000
	MaxKept      = 1_000_000

	// A round: what one fetch brings, and the keyword files of its folders.
	MaxRoundMessages = 5000
	MaxRoundBytes    = 1 << 30
	MaxKeywordFiles  = 250
	MaxPathBytes     = 4096

	// MaxMessageBytes is the largest message Stalwart takes (50 MiB).
	// Its command needs room for the folder, the flags and the date too.
	MaxMessageBytes = 52_428_800
	maxLiteral      = MaxMessageBytes - 16<<10

	// A batch: one APPEND. A larger message goes alone.
	MaxBatchMessages = 100
	MaxBatchBytes    = 8_000_000

	// The mailbox's folders, of which one is kept for MovedMail, and their
	// names: MaxDepth parts of at most MaxNameBytes.
	MaxFolders   = 250
	MaxDepth     = 10
	MaxNameBytes = 255
)

const (
	maxLine       = 64 << 10
	maxFolderName = MaxDepth*MaxNameBytes + MaxDepth - 1
	maxShownName  = 200
	// maxLines bounds what one run of the program may say. Splitting a
	// batch down to one message takes two lines for each part, so a round
	// in which every message is refused stays well under it.
	maxLines = 100_000
)

// The reasons a message stays on the old server. Each is a word for the
// page to look up, never the mail server's text.
const (
	TooLarge    = "too_large"     // over 50 MB
	NameTooLong = "name_too_long" // a path over 4,096 bytes
	OddPlace    = "odd_place"     // in a folder that is not one of a Maildir's
	Empty       = "empty"         // no bytes at all
	Compressed  = "compressed"    // the old server kept it compressed
	Unreadable  = "unreadable"    // the fetched file could not be read
	Refused     = "refused"       // the mail server here does not take it
	NotInFile   = "not_in_file"   // a backup file names it and has its bytes elsewhere, where nothing is read
)

// The reasons a folder's mail goes into MovedMail instead of a folder of
// its own name.
const (
	TooDeep       = "too_deep"
	NameUnusable  = "name_unusable" // cannot be read, or no name for a folder
	TooMany       = "too_many"      // the mailbox has 250 folders
	FolderRefused = "folder_refused"
)

// MovedMail is that folder.
const MovedMail = "Moved mail"

// The reasons the program ends before its round is done.
const (
	Asked            = "asked"             // the broker said stop
	MailboxFull      = "mailbox_full"      //
	KeyRefused       = "key_refused"       // the copy key no longer signs in
	CertificateEnded = "certificate_ended" // the mail server's certificate has run out
	CertificateWrong = "certificate_wrong" // another certificate than the broker gave
	NoConnection     = "no_connection"     // the mail server does not answer, or hangs up each time
	ServerBusy       = "server_busy"       // it says so, and goes on saying so
	ServerRefuses    = "server_refuses"    // it takes no message at all
	ServerUnknown    = "server_unknown"    // it does not speak as this program needs
	NoFolder         = "no_folder"         // not even MovedMail can be made
	ListUnreadable   = "list_unreadable"   // the listing is not rsync's, or cut short
	ListTooLong      = "list_too_long"     // MaxListBytes or MaxMessages
	KeptTooLong      = "kept_too_long"     // MaxKept
	RoundUnreadable  = "round_unreadable"
)

var (
	messageReasons = set(TooLarge, NameTooLong, OddPlace, Empty, Compressed, Unreadable, Refused, NotInFile)
	folderReasons  = set(TooDeep, NameUnusable, TooMany, FolderRefused)
	stopReasons    = set(Asked, MailboxFull, KeyRefused, CertificateEnded, CertificateWrong, NoConnection, ServerBusy,
		ServerRefuses, ServerUnknown, NoFolder, ListUnreadable, ListTooLong, KeptTooLong, RoundUnreadable)
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// ErrDialog is a line that breaks the rules above.
var ErrDialog = errors.New("the mail copy program and the account service do not understand each other")

// Server is the mail server here and the mailbox's copy key. It prints as
// its name only, so that a careless log line does not hold the key.
type Server struct {
	// Address is where it listens: "127.0.0.1:993".
	Address string `json:"address"`
	// Host is the name its certificate must have.
	Host string `json:"host"`
	// User is the mailbox's address, Key its copy key: an app password that
	// can do no more in the mailbox than CopyRights.
	User string `json:"user"`
	Key  string `json:"key"`
	// Certificate is the one certificate to accept, in PEM (Certificate).
	Certificate string `json:"certificate"`
}

// Format keeps the key out of every way to print a Server.
func (s Server) Format(f fmt.State, _ rune) { io.WriteString(f, "mail server "+s.Host) }

// CopyRights is what this program needs of the copy key, in Stalwart's names.
// It cannot read or delete a message with them. Stalwart hangs up without a word on a command
// whose right is missing.
var CopyRights = []string{"authenticate", "imapAuthenticate", "imapList", "imapStatus", "imapCreate", "imapSubscribe", "imapAppend"}

// Certificate takes the first certificate out of a PEM file that may hold
// its key as well, as /etc/stalwart/tls/mail.pem does: nothing else in it
// is handed on.
func Certificate(file []byte) (string, error) {
	for {
		var block *pem.Block
		if block, file = pem.Decode(file); block == nil {
			return "", errors.New("no certificate in the mail server's certificate file")
		}
		if block.Type == "CERTIFICATE" {
			return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})), nil
		}
	}
}

// Entry stands for one copied message: 16 bytes of SHA-256 over its folder
// and name on the old server, and 16 over its bytes there (kept.go).
type Entry [32]byte

func (e Entry) name() (n half)    { copy(n[:], e[:16]); return }
func (e Entry) content() (c half) { copy(c[:], e[16:]); return }

type half [16]byte

func (e Entry) MarshalText() ([]byte, error) {
	return base64.RawStdEncoding.AppendEncode(nil, e[:]), nil
}

func (e *Entry) UnmarshalText(b []byte) error {
	raw, err := base64.RawStdEncoding.Strict().DecodeString(string(b))
	if err != nil || len(raw) != len(e) {
		return ErrDialog
	}
	copy(e[:], raw)
	return nil
}

// Status is what the mail server counts in a folder: UIDVALIDITY, UIDNEXT,
// MESSAGES and SIZE.
type Status struct {
	Validity uint32 `json:"validity"`
	Next     uint32 `json:"next"`
	Messages uint32 `json:"messages"`
	Size     int64  `json:"size"`
}

// Message is one message of a batch: its entry, and its size as it is sent.
type Message struct {
	Entry Entry `json:"entry"`
	Size  int64 `json:"size"`
}

// Intent is a batch that may be in the air, as the broker keeps it on the
// disk: where it goes, what the folder's counts were before, and what is
// in it. Folder is the name the mail server here has for it.
type Intent struct {
	Folder string `json:"folder"`
	// Junk says that the folder is the one whose mail trains the spam
	// filter all websites share. The training samples it leaves are the
	// broker's to remove.
	Junk     bool      `json:"junk"`
	Before   Status    `json:"before"`
	Messages []Message `json:"messages"`
}

// Encode is the intent for the disk.
func (i Intent) Encode() ([]byte, error) { return encodeLine(i) }

// ParseIntent reads what Encode wrote.
func ParseIntent(b []byte) (Intent, error) {
	var i Intent
	if len(b) > maxLine || decode(b, &i) != nil || !i.valid() {
		return Intent{}, ErrDialog
	}
	return i, nil
}

func (i Intent) valid() bool {
	if !validFolder(i.Folder) || i.Before.Size < 0 || len(i.Messages) == 0 || len(i.Messages) > MaxBatchMessages {
		return false
	}
	var total int64
	for _, m := range i.Messages {
		if m.Size < 1 || m.Size > MaxMessageBytes {
			return false
		}
		total += m.Size
	}
	return total <= MaxBatchBytes || len(i.Messages) == 1
}

// arrived says how many of the batch's messages, from its first, are in the
// folder whose counts are now: all, some or none, and whether that is
// certain. now is nil when the folder is not there.
//
// The design's rule was UIDNEXT alone: higher by exactly the batch, so it is
// in. Mail that arrives while a batch of one is unanswered raises it by one
// too, and the message would be lost. So the number of messages and their
// size must have grown by exactly the batch as well. A command that failed
// half way leaves the first messages of its batch, which the same three
// numbers tell.
func (i Intent) arrived(now *Status) (messages int, certain bool) {
	b := i.Before
	switch {
	case now == nil, now.Validity != b.Validity:
		// Another folder: what was in the old one went with it.
		return 0, true
	case now.Next == b.Next:
		return 0, true
	case now.Next < b.Next, int64(now.Next)-int64(b.Next) > int64(len(i.Messages)):
		return 0, false
	}
	n := int(now.Next - b.Next)
	size := b.Size
	for _, m := range i.Messages[:n] {
		size += m.Size
	}
	if int64(now.Messages) != int64(b.Messages)+int64(n) || now.Size != size {
		return 0, false
	}
	return n, true
}

// Move is a message that is here already under the name it had before it was
// moved on the old server: From's copy now answers for To.
type Move struct {
	From Entry `json:"from"`
	To   Entry `json:"to"`
}

// NotCopied is a message that stays on the old server. It names the folder,
// the date and the size, never the sender or the subject. ID tells two
// apart, so that one which is met again in the next listing counts once.
type NotCopied struct {
	ID     string `json:"id"`
	Folder string `json:"folder"`
	Date   int64  `json:"date"` // Unix time, 0 if unknown
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

// FolderNote is a folder whose mail went into another one than its name
// says.
type FolderNote struct {
	Folder string `json:"folder"`
	Here   string `json:"here"`
	Reason string `json:"reason"`
}

// Place is where a round ended in a listing. The next round of the same
// listing begins after it, so that a message which cannot be fetched or
// added is met once in each listing.
type Place struct {
	Time   int64 `json:"time"`
	Offset int64 `json:"offset"`
}

// Chosen is what a listing holds and what the round takes of it.
type Chosen struct {
	// Total is every message in the listing: Here are in the kept list,
	// Unfit cannot be copied (by reason), Before came in an earlier round of
	// this listing, Messages are this round's, Left are for later rounds.
	Total    int            `json:"total"`
	Here     int            `json:"here"`
	Unfit    map[string]int `json:"unfit,omitempty"`
	Before   int            `json:"before"`
	Messages int            `json:"messages"`
	Bytes    int64          `json:"bytes"`
	Left     int            `json:"left"`
	Next     Place          `json:"next"`
	// Apart are those of ChooseRun.Earlier that are neither in the listing nor
	// in the kept list. Total does not count them.
	Apart []string `json:"apart,omitempty"`
}

func (c Chosen) valid(before Place) bool {
	sum := 0
	for _, n := range []int{c.Here, c.Before, c.Messages, c.Left} {
		if n < 0 || n > MaxMessages {
			return false
		}
		sum += n
	}
	for reason, n := range c.Unfit {
		if !messageReasons[reason] || n < 1 || n > MaxMessages {
			return false
		}
		sum += n
	}
	if c.Total != sum || c.Total > MaxMessages || c.Messages > MaxRoundMessages || c.Bytes < 0 || c.Bytes > MaxRoundBytes+MaxMessageBytes {
		return false
	}
	// A round takes something and moves on, or nothing is left.
	if c.Messages == 0 {
		return c.Left == 0 && c.Bytes == 0
	}
	return before.before(c.Next)
}

func (p Place) before(q Place) bool {
	return p.Time < q.Time || p.Time == q.Time && p.Offset < q.Offset
}

// start is the broker's first line.
type start struct {
	Do        string  `json:"do"` // "choose" or "add"
	ListBytes int64   `json:"list_bytes"`
	KeptBytes int64   `json:"kept_bytes"`
	After     *Place  `json:"after,omitempty"`   // choose
	Server    *Server `json:"server,omitempty"`  // add
	Pending   *Intent `json:"pending,omitempty"` // add
	// Earlier are the IDs of messages that another source could not deliver
	// (choose). Chosen says which of them this listing does not have either.
	Earlier []string `json:"earlier,omitempty"`
}

// told is every later line of the broker.
type told struct {
	Say string `json:"say"`          // "go", "stop" or "in"
	In  int    `json:"in,omitempty"` // in: how many of the batch arrived
}

// said is a line of the program: Say, and the one field that goes with it.
type said struct {
	Say       string      `json:"say"`
	Name      []byte      `json:"name,omitempty"`       // name
	Chosen    *Chosen     `json:"chosen,omitempty"`     // chosen
	NotCopied *NotCopied  `json:"not_copied,omitempty"` // not_copied
	Folder    *FolderNote `json:"folder,omitempty"`     // folder
	Batch     *Intent     `json:"batch,omitempty"`      // batch
	Found     *Status     `json:"found,omitempty"`      // found; none if the folder is gone
	Moved     []Move      `json:"moved,omitempty"`      // moved
	Ended     *ended      `json:"ended,omitempty"`      // done, stopped
}

// ended is how a run of "add" went, as far as the broker cannot count it.
type ended struct {
	// Missing were not in the stage, or changed while they were read: they
	// come with the next listing.
	Missing int `json:"missing,omitempty"`
	// Missed are the IDs of the first of them, at most maxNoted.
	Missed []string `json:"missed,omitempty"`
	// Same are here already under this name: the listing has it once more, and
	// only the bytes could say that it is no other message. They are fetched
	// again with every listing.
	Same   int    `json:"same,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Detail is the mail server's answer without its words: "NO [LIMIT]".
	Detail string `json:"detail,omitempty"`
}

var detailPattern = regexp.MustCompile(`^(?:OK|NO|BAD|BYE)(?: \[[A-Z0-9-]{1,40}\])?$`)

// encodeLine is v as its line, newline included.
func encodeLine(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if b.Len() > maxLine {
		return nil, ErrDialog
	}
	return b.Bytes(), nil
}

// decode reads exactly one JSON object with no field it does not know.
func decode(line []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if !utf8.Valid(line) || d.Decode(out) != nil {
		return ErrDialog
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return ErrDialog
	}
	return nil
}

// validFolder is a folder's name as the mail server here may have it. It is
// handed back to the program as it is, and never opened as a path.
func validFolder(name string) bool {
	return name != "" && len(name) <= maxFolderName && utf8.ValidString(name) && !strings.ContainsFunc(name, unicode.IsControl)
}

// shown makes a name from the old server fit for the page: letters, marks,
// digits, signs and spaces stay, everything that is not seen or that turns
// the text around it becomes the replacement character, and a long name is
// cut.
func shown(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '\u200c' || r == '\u200d': // joiners, which Persian and Hindi need
		case !unicode.IsPrint(r):
			r = utf8.RuneError
		}
		if b.Len()+utf8.RuneLen(r) > maxShownName {
			b.WriteString("…")
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

func validID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16 && id == strings.ToLower(id)
}
