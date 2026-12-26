package mailcopy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// flagNames are the letters Maildir knows (Dovecot's documentation, Maildir
// format). P, for passed on, is no flag of IMAP itself.
var flagNames = map[byte]string{'S': `\Seen`, 'R': `\Answered`, 'F': `\Flagged`, 'D': `\Draft`, 'T': `\Deleted`, 'P': "$Forwarded"}

const maxKeywordName = 128

// flags are what the letters after ":2," say. The small ones stand for the
// lines of dovecot-keywords. "junk" and "not junk" stay behind: with one of
// them a message would train the spam filter that all websites share.
func flags(file string, keywords []string) []string {
	_, letters, _ := strings.Cut(file, ":2,")
	var names []string
	seen := map[string]bool{}
	for i := 0; i < len(letters); i++ {
		name := flagNames[letters[i]]
		if n := int(letters[i]) - 'a'; n >= 0 && n < len(keywords) && n < 26 {
			name = keywords[n]
		}
		if name != "" && !seen[fold(name)] {
			seen[fold(name)] = true
			names = append(names, name)
		}
	}
	return names
}

// hasKeywords says whether a name's flags need dovecot-keywords.
func hasKeywords(file string) bool {
	_, letters, _ := strings.Cut(file, ":2,")
	return strings.ContainsFunc(letters, func(r rune) bool { return r >= 'a' && r <= 'z' })
}

// parseKeywords reads dovecot-keywords, "0 $Label1" in each line. The place
// in what it returns is the letter; a name that is not to be used is "".
func parseKeywords(file []byte) []string {
	names := make([]string, 26)
	for line := range strings.Lines(string(file)) {
		number, name, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		if n, err := strconv.Atoi(number); err == nil && n >= 0 && n < len(names) && usableKeyword(name) {
			names[n] = name
		}
	}
	return names
}

func usableKeyword(name string) bool {
	if name == "" || len(name) > maxKeywordName {
		return false
	}
	for i := 0; i < len(name); i++ {
		if name[i] <= ' ' || name[i] >= 0x7f || strings.IndexByte(`(){%*"\]`, name[i]) >= 0 {
			return false // no atom of IMAP
		}
	}
	switch fold(name) {
	case "$junk", "$notjunk", "junk", "nonjunk", "notjunk":
		return false
	}
	return true
}

// received is a message's date: the file's time, which a Maildir keeps as
// the time it came, or the number its name begins with, or unknown.
func received(modified int64, file string, now time.Time) (time.Time, bool) {
	number, _, _ := strings.Cut(file, ".")
	named, _ := strconv.ParseInt(number, 10, 64)
	for _, t := range []int64{modified, named} {
		if t > 0 && t <= now.Unix() {
			return time.Unix(t, 0).UTC(), true
		}
	}
	return time.Time{}, false
}

// item is one message of the round.
type item struct {
	path   string // in the old mailbox, and so in files/
	folder string // its directory there
	file   string
	flags  []string
	date   time.Time // zero if unknown

	entry Entry
	raw   int64 // the file's bytes
	size  int64 // as it is sent
}

func (i item) id() string { h := nameHash(i.folder, i.file); return hex.EncodeToString(h[:]) }

func (i item) note(reason string) NotCopied {
	n := NotCopied{ID: i.id(), Folder: oldName(i.folder), Size: i.raw, Reason: reason}
	if !i.date.IsZero() {
		n.Date = i.date.Unix()
	}
	return n
}

// refusal is why a file is not copied: one of the message reasons, or ""
// for one that is not there.
type refusal string

func (r refusal) Error() string { return "not copied: " + string(r) }

const missing refusal = ""

// The first bytes of what gzip, zstd, xz, bzip2 and lz4 write. cPanel's
// Dovecot can keep mail like that, and a mail program could not read it.
var compressed = []string{"\x1f\x8b", "\x28\xb5\x2f\xfd", "\xfd7zXZ\x00", "BZh", "\x04\x22\x4d\x18"}

// scan reads a message's file once, for its entry and its size as it will
// be sent.
func scan(f *os.File, i *item) error {
	info, err := f.Stat()
	if err != nil {
		return refusal(Unreadable)
	}
	i.date, _ = received(info.ModTime().Unix(), i.file, time.Now())
	if i.raw = info.Size(); i.raw > MaxMessageBytes {
		return refusal(TooLarge)
	}
	sum := sha256.New()
	c := lineEnds{r: io.TeeReader(f, sum)}
	head := make([]byte, 6)
	n, err := io.ReadFull(&c, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return refusal(Unreadable)
	}
	if n == 0 {
		return refusal(Empty)
	}
	for _, magic := range compressed {
		if bytes.HasPrefix(head[:n], []byte(magic)) {
			return refusal(Compressed)
		}
	}
	// One byte past the most it takes is enough to know.
	rest, err := io.Copy(io.Discard, io.LimitReader(&c, maxLiteral+1))
	if err != nil {
		return refusal(Unreadable)
	}
	if i.size = int64(n) + rest; i.size > maxLiteral {
		return refusal(TooLarge)
	}
	name := nameHash(i.folder, i.file)
	copy(i.entry[:16], name[:])
	copy(i.entry[16:], sum.Sum(nil))
	return nil
}

// errChanged is a file that is not what scan read.
var errChanged = errors.New("a message changed while it was read")

// send writes the message as scan measured it, and not one byte more.
func send(w io.Writer, f io.Reader, i item) error {
	sum := sha256.New()
	c := &lineEnds{r: io.TeeReader(f, sum)}
	n, err := io.CopyBuffer(struct{ io.Writer }{w}, io.LimitReader(c, i.size), make([]byte, 64<<10))
	if err != nil && (c.err == nil || errors.Is(c.err, io.EOF)) {
		return err // of the connection, not of the file
	}
	if more, _ := io.ReadFull(c, make([]byte, 1)); n != i.size || more != 0 || !bytes.Equal(sum.Sum(nil)[:16], i.entry[16:]) {
		return errChanged
	}
	return nil
}

// lineEnds reads a message with CR LF at the end of each line: a Maildir
// keeps LF alone, and IMAP wants both.
type lineEnds struct {
	r    io.Reader
	buf  [32 << 10]byte
	in   []byte // of buf, read and not handed on
	cr   bool   // the last byte handed on was CR
	half bool   // the CR of a LF was handed on, its LF was not
	err  error
}

func (l *lineEnds) Read(p []byte) (n int, err error) {
	for n < len(p) {
		if l.half {
			p[n], l.half = '\n', false
			n++
			continue
		}
		if len(l.in) == 0 {
			if l.err != nil {
				break
			}
			var got int
			got, l.err = l.r.Read(l.buf[:])
			l.in = l.buf[:got]
			if got == 0 {
				if n > 0 {
					break
				}
				continue
			}
		}
		c := l.in[0]
		l.in = l.in[1:]
		if c == '\n' && !l.cr {
			c, l.half = '\r', true
		}
		l.cr = c == '\r' && !l.half
		p[n] = c
		n++
	}
	if n == 0 && len(p) > 0 {
		return 0, l.err
	}
	return n, nil
}
