package mailcopy

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"sifruno/internal/rsynclist"
)

// maxListedLine bounds one line of the listing: a path of 4,096 bytes with
// every byte escaped, and room for a longer one, which is named as such.
const maxListedLine = 48 << 10

// listing is one line of the listing.
type listing struct {
	kind   byte // '-' a file, 'd' a folder, 'h' a missing one; links, pipes, sockets and devices are left out
	size   int64
	time   int64 // Unix time
	path   string
	offset int64 // where the line ends in the listing, so never 0
}

// listedMissing is a message that a backup file names without its bytes
// (WriteListed). rsync has no such line; for tar it is the letter of a hard
// link, which is what the message is there.
const listedMissing = 'h'

// file says whether l stands for a file, also for one that is only named.
func (l listing) file() bool { return l.kind == '-' || l.kind == listedMissing }

// place is where a file comes in the order of the rounds, oldest first. It
// is after the zero Place, also with a time before 1970.
func (l listing) place() Place { return Place{Time: max(l.time, 0), Offset: l.offset} }

// readList reads a listing of size bytes (protocol.go has the command) and
// hands on its files and folders. A line that is not rsync's, or a listing
// that is cut short, refuses the whole: a name that seems gone only because
// the listing ended early would pass for a message that was moved.
func readList(r io.Reader, size int64, each func(listing) error) error {
	unreadable := &Stop{Reason: ListUnreadable}
	if size > MaxListBytes {
		return &Stop{Reason: ListTooLong}
	}
	br := bufio.NewReaderSize(io.LimitReader(r, size), maxListedLine)
	var offset int64
	for {
		line, err := br.ReadSlice('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			break
		}
		if err != nil {
			return unreadable
		}
		l, ok := parseListed(string(line[:len(line)-1]))
		if !ok {
			return unreadable
		}
		offset += int64(len(line))
		l.offset = offset
		if l.file() || l.kind == 'd' {
			if err := each(l); err != nil {
				return err
			}
		}
	}
	// The broker says how long the listing is. An empty one is no listing:
	// rsync prints at least the folder itself.
	if offset != size || size == 0 {
		return unreadable
	}
	return nil
}

// parseListed reads one line as rsync 3 prints it (list_file_entry): type
// and permissions, the size with commas, the time, the name.
func parseListed(line string) (l listing, ok bool) {
	if len(line) < 11 || line[10] != ' ' || strings.IndexByte("-dlpscbDh", line[0]) < 0 {
		return l, false
	}
	l.kind = line[0]
	size, rest, ok := strings.Cut(strings.TrimLeft(line[11:], " "), " ")
	if !ok {
		return l, false
	}
	if !l.file() && l.kind != 'd' {
		return l, true // a device shows two numbers here; none of these is copied
	}
	var err error
	if l.size, err = strconv.ParseInt(strings.ReplaceAll(size, ",", ""), 10, 64); err != nil || l.size < 0 {
		return l, false
	}
	day, rest, ok := strings.Cut(strings.TrimLeft(rest, " "), " ")
	if !ok || len(rest) < 9 || rest[8] != ' ' {
		return l, false
	}
	if l.time, ok = listedTime(day, rest[:8]); !ok {
		return l, false
	}
	l.path, ok = rsynclist.Unescape(rest[9:])
	return l, ok && l.path != "" && strings.IndexByte(l.path, 0) < 0
}

// listedTime reads "2026/12/26" and "02:27:19" as UTC. A year may have a
// sign and any number of digits: a file's time may be any number.
func listedTime(day, clock string) (int64, bool) {
	y, md, ok := strings.Cut(day, "/")
	if !ok || len(md) != 5 || md[2] != '/' || clock[2] != ':' || clock[5] != ':' {
		return 0, false
	}
	var n [6]int
	for i, s := range []string{y, md[:2], md[3:], clock[:2], clock[3:5], clock[6:]} {
		v, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		n[i] = v
	}
	n[0] = min(max(n[0], -1_000_000), 1_000_000)
	return time.Date(n[0], time.Month(n[1]), n[2], n[3], n[4], n[5], 0, time.UTC).Unix(), true
}

// keywordFile names the letters a to z that a message's flags may have. It
// lies in each folder of the old mailbox.
const (
	keywordFile     = "dovecot-keywords"
	maxKeywordBytes = 64 << 10
)

// where says what a path of the old mailbox is.
type where int

const (
	isOther    where = iota // nothing to copy: indexes, filters, a hidden file
	isMessage               // cur/F, new/F, .Folder/cur/F or .Folder/new/F
	isKeywords              // dovecot-keywords or .Folder/dovecot-keywords
	isOdd                   // a message, by its place, but of no Maildir folder
)

// parsePath takes a path apart. folder is the name of the folder's
// directory, with its dot: "" is the inbox, ".Sent.2019" the folder 2019 in
// Sent. The message shapes are also the only names the broker hands to
// rsync, so nothing passes that could lead out of the mailbox.
func parsePath(path string) (what where, folder, file string) {
	parts := strings.Split(path, "/")
	file = parts[len(parts)-1]
	sub := ""
	switch {
	case len(parts) == 1 && file == keywordFile:
		return isKeywords, "", file
	case len(parts) == 2 && file == keywordFile && folderName(parts[0]):
		return isKeywords, parts[0], file
	case len(parts) > 1:
		sub = parts[len(parts)-2]
	}
	// Dovecot passes over a name with a dot in front, as a Maildir reader
	// must.
	if sub != "cur" && sub != "new" || file == "" || file[0] == '.' {
		return isOther, "", ""
	}
	switch {
	case len(parts) == 2:
		return isMessage, "", file
	case len(parts) == 3 && folderName(parts[0]):
		return isMessage, parts[0], file
	}
	return isOdd, strings.Join(parts[:len(parts)-2], "/"), file
}

func folderName(dir string) bool {
	return len(dir) > 1 && dir[0] == '.' && dir != ".."
}

// roundName says whether the broker may hand a name to rsync, and whether
// it is a message.
func roundName(name string) (message, ok bool) {
	if len(name) > MaxPathBytes || strings.IndexByte(name, 0) >= 0 {
		return false, false
	}
	what, _, _ := parsePath(name)
	return what == isMessage, what == isMessage || what == isKeywords
}
