package usagedays

// One account's history is one small file of a fixed size in a private
// folder: a ring of days and a ring of months. A slot has its own place in
// the file, so writing one touches no other, and each carries a checksum: a
// damaged slot is dropped, not shown. Losing a file loses a chart, nothing
// else, so nothing is synced to disk.

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"time"
)

const (
	// More is kept than is shown (ShownDays, ShownMonths): what was not
	// written down cannot be had later.
	daySlots   = 100
	monthSlots = 40

	magic    = "SFRDAY01"
	slotSize = 48
	// FileSize is the size of one account's history.
	FileSize = len(magic) + (daySlots+monthSlots)*slotSize

	flagCounted = 1 // the traffic is known
	flagEarlier = 2 // it includes traffic of the days before
	flagPart    = 4 // not the whole day's
)

// slot is a day or a month.
type slot struct {
	key     uint32 // dayKey or monthKey; 0 is no slot
	flags   uint32
	disk    uint64 // KiB: the day's last reading, the month's highest
	traffic uint64 // bytes: what was added that day, or that month
	readAt  int64  // Unix seconds of the last reading in it
	// total is the Panel helper's count at the month's last reading, which
	// the next one is measured against. It falls when the logs are counted
	// again; a month's traffic does not. A day has none.
	total uint64
}

func (s slot) has(flag uint32) bool { return s.flags&flag != 0 }

// ring is where the days or the months are in the file.
type ring struct{ slots, offset int }

var (
	dayRing   = ring{daySlots, len(magic)}
	monthRing = ring{monthSlots, len(magic) + daySlots*slotSize}
)

func (r ring) place(key uint32) int { return r.offset + int(key)%r.slots*slotSize }

// dayKey counts the days of the calendar: the same number for every moment
// of one day on the server's clock, and one more for the day after it.
func dayKey(at time.Time) uint32 {
	return uint32(time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func dayOf(key uint32) string { return time.Unix(int64(key)*86400, 0).UTC().Format("2006-01-02") }

func monthKey(at time.Time) uint32 { return uint32(at.Year()*12 + int(at.Month()) - 1) }

func monthOf(key uint32) string {
	return time.Date(int(key/12), time.Month(key%12+1), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
}

func (s slot) encode() []byte {
	out := make([]byte, slotSize)
	le := binary.LittleEndian
	le.PutUint32(out[0:], s.key)
	le.PutUint32(out[4:], s.flags)
	le.PutUint64(out[8:], s.disk)
	le.PutUint64(out[16:], s.traffic)
	le.PutUint64(out[24:], uint64(s.readAt))
	le.PutUint64(out[32:], s.total)
	le.PutUint32(out[44:], crc32.ChecksumIEEE(out[:44])) // 40 to 43 are unused
	return out
}

func decode(raw []byte) (slot, bool) {
	le := binary.LittleEndian
	if le.Uint32(raw[44:]) != crc32.ChecksumIEEE(raw[:44]) {
		return slot{}, false
	}
	s := slot{key: le.Uint32(raw[0:]), flags: le.Uint32(raw[4:]), disk: le.Uint64(raw[8:]), traffic: le.Uint64(raw[16:]), readAt: int64(le.Uint64(raw[24:])), total: le.Uint64(raw[32:])}
	return s, s.key != 0
}

// get is the slot of one day or month in raw, a whole file.
func (r ring) get(raw []byte, key uint32) (slot, bool) {
	at := r.place(key)
	s, ok := decode(raw[at : at+slotSize])
	return s, ok && s.key == key
}

// upTo are the slots from n-1 before last up to last, oldest first.
func (r ring) upTo(raw []byte, last uint32, n int) []slot {
	var out []slot
	for i := n - 1; i >= 0; i-- {
		if uint32(i) >= last {
			continue
		}
		if s, ok := r.get(raw, last-uint32(i)); ok {
			out = append(out, s)
		}
	}
	return out
}

var errDamaged = errors.New("not a history file")

// load reads an account's whole file. A missing one is fs.ErrNotExist.
func load(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errDamaged
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(FileSize)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) != FileSize || string(raw[:len(magic)]) != magic {
		return nil, errDamaged
	}
	return raw, nil
}

// store writes a day and a month into the account's file. A missing or
// damaged file is replaced by a new one.
func store(root *os.Root, name string, day, month slot) error {
	info, err := root.Lstat(name)
	if err == nil && info.Mode().IsRegular() && info.Size() == int64(FileSize) {
		f, err := root.OpenFile(name, os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		head := make([]byte, len(magic))
		if _, err = f.ReadAt(head, 0); err == nil && string(head) == magic {
			if _, err = f.WriteAt(day.encode(), int64(dayRing.place(day.key))); err == nil {
				_, err = f.WriteAt(month.encode(), int64(monthRing.place(month.key)))
			}
			return errors.Join(err, f.Close())
		}
		f.Close()
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	raw := make([]byte, FileSize)
	copy(raw, magic)
	copy(raw[dayRing.place(day.key):], day.encode())
	copy(raw[monthRing.place(month.key):], month.encode())
	temp := name + ".tmp"
	if err := root.WriteFile(temp, raw, 0600); err != nil {
		_ = root.Remove(temp)
		return err
	}
	if err := root.Rename(temp, name); err != nil {
		_ = root.Remove(temp)
		return err
	}
	return nil
}
