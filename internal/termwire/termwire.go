// Package termwire is the framing of a terminal's two connections: broker to
// panel, and panel to browser. A frame is one byte that says its kind, two
// that say how long its content is (big endian), and the content.
//
// What a website's program prints is content and nothing else: no byte of it
// can end a frame or begin one, so it cannot be read as a size, as a warning
// or as the terminal's end.
package termwire

import (
	"encoding/binary"
	"errors"
	"io"
)

// The kinds. A side refuses one that is not for it.
const (
	// Alive says nothing; it keeps a quiet connection from being taken for a
	// dead one. Panel to browser.
	Alive = 0
	// Typed is what a person typed or pasted. Panel to broker.
	Typed = 1
	// Size is the terminal's new size: columns and rows, two bytes each.
	// Panel to broker.
	Size = 2
	// Shown is what the terminal shows. Broker to panel to browser.
	Shown = 3
	// Ended is the last frame: why the terminal ended (EncodeEnd). Broker to
	// panel to browser.
	Ended = 4
	// Quiet is the seconds left until the terminal ends because no key was
	// pressed, two bytes; 0 takes the warning back. Panel to browser.
	Quiet = 5
	// Dropped says that a program did not take what was typed: the rest of it
	// and what the program had not read are gone, and nothing more is typed
	// until Resume. Broker to panel to browser.
	Dropped = 6
	// Resume says that Dropped arrived and nothing from before it follows, so
	// what comes now is typed again. Panel to broker.
	Resume = 7
)

const (
	// Max is the longest content of a frame.
	Max = 32 << 10
	// header is the kind and the length.
	header = 3

	// MinColumns to MaxRows are the sizes a terminal may have.
	MinColumns, MaxColumns = 2, 1000
	MinRows, MaxRows       = 1, 500

	// NoStatus is Status when no exit status is known.
	NoStatus = -1
	// maxReason is the longest reason of an end.
	maxReason = 40
)

// ErrFrame is a frame that is not one: a kind the reader does not take, or
// content longer than Max.
var ErrFrame = errors.New("not a terminal frame")

// Append adds one frame to dst. Content longer than Max is refused.
func Append(dst []byte, kind byte, content []byte) ([]byte, error) {
	if len(content) > Max {
		return dst, ErrFrame
	}
	dst = append(dst, kind)
	dst = binary.BigEndian.AppendUint16(dst, uint16(len(content)))
	return append(dst, content...), nil
}

// Reader reads frames. It holds one frame at most, so a sender cannot make it
// grow.
type Reader struct {
	r     io.Reader
	kinds []byte
	buf   [Max]byte
}

// NewReader reads frames of these kinds from r.
func NewReader(r io.Reader, kinds ...byte) *Reader { return &Reader{r: r, kinds: kinds} }

// Next is the next frame; its content is good until the next call. io.EOF is
// the end between two frames, io.ErrUnexpectedEOF one inside a frame.
func (f *Reader) Next() (kind byte, content []byte, err error) {
	var head [header]byte
	if _, err = io.ReadFull(f.r, head[:]); err != nil {
		return 0, nil, err
	}
	size, known := int(binary.BigEndian.Uint16(head[1:])), false
	for _, k := range f.kinds {
		known = known || k == head[0]
	}
	if !known || size > Max {
		return 0, nil, ErrFrame
	}
	if _, err = io.ReadFull(f.r, f.buf[:size]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return head[0], f.buf[:size], nil
}

// ValidSize reports whether a terminal may have this size.
func ValidSize(columns, rows int) bool {
	return columns >= MinColumns && columns <= MaxColumns && rows >= MinRows && rows <= MaxRows
}

// EncodeSize is the content of a Size frame.
func EncodeSize(columns, rows int) []byte {
	return binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, uint16(columns)), uint16(rows))
}

// DecodeSize reads the content of a Size frame.
func DecodeSize(content []byte) (columns, rows int, ok bool) {
	if len(content) != 4 {
		return 0, 0, false
	}
	columns, rows = int(binary.BigEndian.Uint16(content)), int(binary.BigEndian.Uint16(content[2:]))
	return columns, rows, ValidSize(columns, rows)
}

// End is why a terminal ended.
type End struct {
	// Reason is one word from the sender's list.
	Reason string
	// Status is the shell's exit status, 0 to 255, or NoStatus.
	Status int
}

// EncodeEnd is the content of an Ended frame: two bytes of status (65535 for
// none), then the reason.
func EncodeEnd(e End) []byte {
	status := uint16(0xffff)
	if e.Status >= 0 && e.Status <= 255 {
		status = uint16(e.Status)
	}
	return append(binary.BigEndian.AppendUint16(nil, status), e.Reason...)
}

// DecodeEnd reads the content of an Ended frame. A reason is lower-case
// letters and '_' only, so it can go into a log or a page as it is.
func DecodeEnd(content []byte) (End, bool) {
	if len(content) < 3 || len(content) > 2+maxReason {
		return End{}, false
	}
	for _, c := range content[2:] {
		if (c < 'a' || c > 'z') && c != '_' {
			return End{}, false
		}
	}
	e := End{Reason: string(content[2:]), Status: NoStatus}
	switch status := binary.BigEndian.Uint16(content); {
	case status <= 255:
		e.Status = int(status)
	case status != 0xffff:
		return End{}, false
	}
	return e, true
}
