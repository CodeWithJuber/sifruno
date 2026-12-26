package mailcopy

import (
	"crypto/sha256"
	"errors"
	"io"
	"strings"
)

// The kept list says what is here already, so that a second run brings only
// what is new. It is a file of records, each one byte and an entry, that is
// only ever added to:
//
//	c  this message was copied
//	m  the copy this entry stood for now stands for another one, because the
//	   message was moved on the old server
//
// The last record of an entry counts, so that writing a record again after a
// power cut changes nothing. A record of any other kind is a piece that a
// power cut left: without it a message may come twice, which is the lesser
// harm.
const (
	recordCopied = 'c'
	recordMoved  = 'm'
	recordBytes  = 1 + len(Entry{})
)

// WholeRecords is how much of a kept list of size bytes to keep before more
// is added to it: a power cut can leave a part of a record at its end.
func WholeRecords(size int64) int64 { return size - size%int64(recordBytes) }

var errKept = errors.New("the kept list is shorter than the account service said")

func copiedRecords(messages []Message) []byte {
	b := make([]byte, 0, len(messages)*recordBytes)
	for _, m := range messages {
		b = append(append(b, recordCopied), m.Entry[:]...)
	}
	return b
}

// movedRecords writes the old entry first: cut in the middle, the message is
// copied once more instead of its old entry answering for two.
func movedRecords(moves []Move) []byte {
	b := make([]byte, 0, 2*len(moves)*recordBytes)
	for _, m := range moves {
		b = append(append(b, recordMoved), m.From[:]...)
		b = append(append(b, recordCopied), m.To[:]...)
	}
	return b
}

// readKept reads the first size bytes of a kept list: the entries whose last
// record says copied. A list that is shorter is not the one the broker
// meant.
func readKept(r io.Reader, size int64) (map[Entry]bool, error) {
	if size < 0 || size > MaxKept*int64(recordBytes) {
		return nil, &Stop{Reason: KeptTooLong}
	}
	kept := make(map[Entry]bool, size/int64(recordBytes))
	r = io.LimitReader(r, WholeRecords(size))
	buf := make([]byte, 1000*recordBytes)
	for read := int64(0); read < WholeRecords(size); {
		n, err := io.ReadFull(r, buf[:min(int64(len(buf)), WholeRecords(size)-read)])
		if err != nil {
			return nil, errKept
		}
		read += int64(n)
		for b := buf[:n]; len(b) > 0; b = b[recordBytes:] {
			e := Entry(b[1:recordBytes])
			switch b[0] {
			case recordCopied:
				kept[e] = true
			case recordMoved:
				delete(kept, e)
			}
		}
	}
	return kept, nil
}

// nameHash is the first half of a message's entry: its folder on the old
// server and its name up to ":2,". What follows are the flags, and the
// subfolder (new or cur) is no part either, so reading or flagging a message
// there does not make it another one.
func nameHash(folder, file string) (h half) {
	base, _, _ := strings.Cut(file, ":2,")
	sum := sha256.Sum256([]byte(folder + "/" + base))
	copy(h[:], sum[:])
	return h
}

// memory is what "add" knows of the messages that are here: the kept list,
// and which of its entries may answer for a message that was moved on the
// old server.
type memory struct {
	kept   map[Entry]bool
	listed map[half]bool // the names in the listing
	free   map[half][]Entry
}

func newMemory(kept map[Entry]bool, listed map[half]bool) *memory {
	m := &memory{kept: kept, listed: listed, free: map[half][]Entry{}}
	for e := range kept {
		m.offer(e)
	}
	return m
}

// offer lets e answer for a moved message if its name is gone from the old
// server.
func (m *memory) offer(e Entry) {
	if !m.listed[e.name()] {
		m.free[e.content()] = append(m.free[e.content()], e)
	}
}

// add notes a message that is here now.
func (m *memory) add(e Entry) {
	if !m.kept[e] {
		m.kept[e] = true
		m.offer(e)
	}
}

// moved finds the entry of a message that is here with the same bytes under
// a name that is gone from the old server, and gives its copy to e: it
// answers for one message only. A name that is still there keeps its copy,
// for then e is a second message with the same bytes.
func (m *memory) moved(e Entry) (Move, bool) {
	free := m.free[e.content()]
	if len(free) == 0 {
		return Move{}, false
	}
	from := free[len(free)-1]
	if len(free) == 1 {
		delete(m.free, e.content())
	} else {
		m.free[e.content()] = free[:len(free)-1]
	}
	delete(m.kept, from)
	m.kept[e] = true
	return Move{From: from, To: e}, true
}
