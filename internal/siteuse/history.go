package siteuse

// One account's history is one file of a fixed size in a private folder:
// a ring of 5-minute buckets for a day and a ring of hourly buckets for 8
// days. A bucket has its own place in the file, so writing one touches no
// other, and each carries a checksum: a damaged bucket is dropped, not
// drawn. Losing a file loses a chart, nothing else, so nothing is synced to
// disk.

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
)

const (
	dayStep  = 5 * 60
	daySlots = 24 * 3600 / dayStep
	// The week chart shows 7 days; the eighth is spare.
	weekStep  = 3600
	weekSlots = 8 * 24
	shownWeek = 7 * 24

	magic    = "SFRUSE02"
	slotSize = 40
	// FileSize is the size of one account's history.
	FileSize = len(magic) + (daySlots+weekSlots)*slotSize
)

// bucket adds up the samples of one stretch of time. CPU is in tenths of a
// percent of one CPU, memory in KiB.
type bucket struct {
	start   uint32 // Unix seconds, a multiple of the ring's step
	samples uint16
	cpuN    uint16 // samples that had a CPU rate: the first one has none
	held    uint16 // 100ms periods in which the CPU limit held it back
	oom     uint16 // processes stopped at the website's memory limit
	oomHost uint16 // processes stopped because the server ran short
	cpuSum  uint32
	cpuMax  uint32
	memMax  uint32
	memSum  uint64
}

type ring struct {
	step, slots, offset int
}

var (
	dayRing  = ring{dayStep, daySlots, len(magic)}
	weekRing = ring{weekStep, weekSlots, len(magic) + daySlots*slotSize}
)

func (r ring) place(start uint32) int {
	return r.offset + (int(start)/r.step)%r.slots*slotSize
}

func (b bucket) encode() []byte {
	out := make([]byte, slotSize)
	le := binary.LittleEndian
	le.PutUint32(out[0:], b.start)
	le.PutUint16(out[4:], b.samples)
	le.PutUint16(out[6:], b.cpuN)
	le.PutUint16(out[8:], b.held)
	le.PutUint16(out[10:], b.oom)
	le.PutUint16(out[12:], b.oomHost) // 14 and 15 are unused
	le.PutUint32(out[16:], b.cpuSum)
	le.PutUint32(out[20:], b.cpuMax)
	le.PutUint32(out[24:], b.memMax)
	le.PutUint64(out[28:], b.memSum)
	le.PutUint32(out[36:], crc32.ChecksumIEEE(out[:36]))
	return out
}

func decode(raw []byte) (bucket, bool) {
	le := binary.LittleEndian
	if le.Uint32(raw[36:]) != crc32.ChecksumIEEE(raw[:36]) {
		return bucket{}, false
	}
	b := bucket{
		start: le.Uint32(raw[0:]), samples: le.Uint16(raw[4:]), cpuN: le.Uint16(raw[6:]),
		held: le.Uint16(raw[8:]), oom: le.Uint16(raw[10:]), oomHost: le.Uint16(raw[12:]), cpuSum: le.Uint32(raw[16:]),
		cpuMax: le.Uint32(raw[20:]), memMax: le.Uint32(raw[24:]), memSum: le.Uint64(raw[28:]),
	}
	return b, b.samples > 0 && b.cpuN <= b.samples
}

// buckets are the ring's readable buckets in raw, which is a whole file.
func (r ring) buckets(raw []byte) []bucket {
	var out []bucket
	for i := range r.slots {
		at := r.offset + i*slotSize
		b, ok := decode(raw[at : at+slotSize])
		if ok && int(b.start)%r.step == 0 && r.place(b.start) == at {
			out = append(out, b)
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

type placed struct {
	ring ring
	b    bucket
}

// store writes the buckets into the account's file. A missing or damaged file
// is replaced by a new one.
func store(root *os.Root, name string, items []placed) error {
	info, err := root.Lstat(name)
	if err == nil && info.Mode().IsRegular() && info.Size() == int64(FileSize) {
		f, err := root.OpenFile(name, os.O_RDWR, 0600)
		if err != nil {
			return err
		}
		head := make([]byte, len(magic))
		if _, err = f.ReadAt(head, 0); err == nil && string(head) == magic {
			for _, it := range items {
				if _, err = f.WriteAt(it.b.encode(), int64(it.ring.place(it.b.start))); err != nil {
					break
				}
			}
			return errors.Join(err, f.Close())
		}
		f.Close()
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	raw := make([]byte, FileSize)
	copy(raw, magic)
	for _, it := range items {
		copy(raw[it.ring.place(it.b.start):], it.b.encode())
	}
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
