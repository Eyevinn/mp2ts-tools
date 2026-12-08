// Package pcap reads network capture files, as tcpdump and Wireshark write
// them, and gives the transport stream that one of their UDP flows carries,
// with the time each packet was captured.
//
// Both the pcap and the pcapng format are read, with no capture library, so
// from a pipe as well as from a file.
package pcap

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"time"
)

// The formats of capture files.
const (
	FormatPcap   = "pcap"
	FormatPcapNG = "pcapng"
)

// ErrFormat is returned for an input that is not a capture file that the
// package reads.
var ErrFormat = errors.New("not a pcap or pcapng file")

const (
	// MagicSize is the number of bytes that IsCapture needs.
	MagicSize = 4

	magicMicro = 0xa1b2c3d4 // pcap with times in microseconds
	magicNano  = 0xa1b23c4d // pcap with times in nanoseconds
	magicOrder = 0x1a2b3c4d // the byte-order magic of a pcapng section

	blockSection   = 0x0a0d0d0a
	blockInterface = 1
	blockPacket    = 2 // obsolete
	blockSimple    = 3
	blockEnhanced  = 6

	optEnd      = 0
	optTsResol  = 9
	optTsOffset = 14

	// maxRecord is the longest packet or block that is read: more than any
	// snap length in use, and little enough to stop at a damaged length.
	maxRecord = 16 << 20
)

// IsCapture reports whether an input that starts with b is a capture file.
func IsCapture(b []byte) bool {
	if len(b) < MagicSize {
		return false
	}
	switch binary.BigEndian.Uint32(b) {
	case blockSection, magicMicro, magicNano, bits.ReverseBytes32(magicMicro), bits.ReverseBytes32(magicNano):
		return true
	}
	return false
}

// Record is a captured packet.
type Record struct {
	// Time is when the packet was captured. It is zero for a packet that the
	// file has no time for.
	Time time.Time
	// LinkType is the kind of link layer header that Data starts with.
	LinkType int
	// Data is what was captured of the packet. It is valid until the next
	// record is read.
	Data []byte
	// Truncated: the packet was longer than what was captured of it.
	Truncated bool
}

// iface is an interface of a pcapng section.
type iface struct {
	linkType int
	// units is the number of time units in a second, and offset the seconds
	// to add to a time.
	units  uint64
	offset int64
}

// Reader reads the packets of a capture file.
type Reader struct {
	r      *bufio.Reader
	format string
	order  binary.ByteOrder
	buf    []byte
	rec    Record
	// pcap
	linkType int
	nano     bool
	// pcapng
	ifaces []iface
}

// NewReader returns a Reader of the capture file in r. It returns ErrFormat
// when r holds something else.
func NewReader(r io.Reader) (*Reader, error) {
	c := &Reader{r: bufio.NewReaderSize(r, 256<<10)}
	magic, err := c.r.Peek(MagicSize)
	if err != nil || !IsCapture(magic) {
		return nil, ErrFormat
	}
	if binary.BigEndian.Uint32(magic) == blockSection {
		c.format = FormatPcapNG
		return c, nil
	}
	c.format = FormatPcap
	var hdr [24]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return nil, fmt.Errorf("pcap header: %w", noEOF(err))
	}
	c.order = binary.LittleEndian
	switch binary.LittleEndian.Uint32(hdr[:]) {
	case magicMicro:
	case magicNano:
		c.nano = true
	default:
		c.order = binary.BigEndian
		c.nano = binary.BigEndian.Uint32(hdr[:]) == magicNano
	}
	// The upper bits say whether a frame check sequence follows each packet.
	c.linkType = int(c.order.Uint32(hdr[20:]) & 0xffff)
	return c, nil
}

// Format returns FormatPcap or FormatPcapNG.
func (c *Reader) Format() string { return c.format }

// Next returns the next packet, and io.EOF after the last one. A file that
// ends inside a packet gives io.ErrUnexpectedEOF.
func (c *Reader) Next() (*Record, error) {
	if c.format == FormatPcap {
		return c.nextPcap()
	}
	return c.nextBlock()
}

// noEOF makes the end of the input inside something an unexpected one.
func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// read returns the next n bytes, which are valid until the next read.
func (c *Reader) read(n int) ([]byte, error) {
	if n > maxRecord {
		return nil, fmt.Errorf("%s: a length of %d bytes: the file is damaged", c.format, n)
	}
	if cap(c.buf) < n {
		c.buf = make([]byte, n)
	}
	b := c.buf[:n]
	if _, err := io.ReadFull(c.r, b); err != nil {
		return nil, noEOF(err)
	}
	return b, nil
}

func (c *Reader) nextPcap() (*Record, error) {
	var hdr [16]byte
	if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
		return nil, err // io.EOF between two packets is the end
	}
	sec, frac := c.order.Uint32(hdr[0:]), c.order.Uint32(hdr[4:])
	captured, length := c.order.Uint32(hdr[8:]), c.order.Uint32(hdr[12:])
	if captured > maxRecord {
		return nil, fmt.Errorf("pcap: a packet of %d bytes: the file is damaged", captured)
	}
	data, err := c.read(int(captured))
	if err != nil {
		return nil, err
	}
	nsec := int64(frac)
	if !c.nano {
		nsec *= 1000
	}
	c.rec = Record{Time: time.Unix(int64(sec), nsec), LinkType: c.linkType, Data: data, Truncated: captured < length}
	return &c.rec, nil
}

// nextBlock reads pcapng blocks up to the next one that holds a packet.
func (c *Reader) nextBlock() (*Record, error) {
	for {
		var hdr [8]byte
		if _, err := io.ReadFull(c.r, hdr[:]); err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint32(hdr[:]) == blockSection {
			// The byte order of a section is known from the magic that
			// follows the length of its header block.
			magic, err := c.r.Peek(4)
			if err != nil {
				return nil, noEOF(err)
			}
			switch {
			case binary.LittleEndian.Uint32(magic) == magicOrder:
				c.order = binary.LittleEndian
			case binary.BigEndian.Uint32(magic) == magicOrder:
				c.order = binary.BigEndian
			default:
				return nil, fmt.Errorf("pcapng: section header without byte-order magic")
			}
			c.ifaces = c.ifaces[:0]
		}
		if c.order == nil {
			return nil, fmt.Errorf("pcapng: no section header")
		}
		kind, total := c.order.Uint32(hdr[0:]), c.order.Uint32(hdr[4:])
		if total < 12 || total%4 != 0 {
			return nil, fmt.Errorf("pcapng: a block of %d bytes: the file is damaged", total)
		}
		// The body is followed by the length of the block once more.
		body, err := c.read(int(total) - 8)
		if err != nil {
			return nil, err
		}
		body = body[:len(body)-4]
		switch kind {
		case blockInterface:
			c.addInterface(body)
		case blockEnhanced:
			if len(body) < 20 {
				continue
			}
			ts := uint64(c.order.Uint32(body[4:]))<<32 | uint64(c.order.Uint32(body[8:]))
			if rec := c.packet(int(c.order.Uint32(body[0:])), ts, body[12:]); rec != nil {
				return rec, nil
			}
		case blockPacket:
			if len(body) < 20 {
				continue
			}
			ts := uint64(c.order.Uint32(body[4:]))<<32 | uint64(c.order.Uint32(body[8:]))
			if rec := c.packet(int(c.order.Uint16(body[0:])), ts, body[12:]); rec != nil {
				return rec, nil
			}
		case blockSimple:
			// A simple packet block has the length of the packet only, and
			// holds as much of it as the block has room for.
			if len(body) < 4 {
				continue
			}
			length := c.order.Uint32(body)
			data := body[4:]
			if int(length) < len(data) {
				data = data[:length]
			}
			if len(c.ifaces) > 0 {
				c.rec = Record{LinkType: c.ifaces[0].linkType, Data: data, Truncated: int(length) > len(data)}
				return &c.rec, nil
			}
		}
	}
}

// packet returns the record of a packet block with a time, of which b is the
// captured length, the length of the packet, and the data. It returns nil for
// a block that is damaged or names an interface that the section does not have.
func (c *Reader) packet(id int, ts uint64, b []byte) *Record {
	if id >= len(c.ifaces) || len(b) < 8 {
		return nil
	}
	captured, length := c.order.Uint32(b[0:]), c.order.Uint32(b[4:])
	if int(captured) > len(b)-8 {
		return nil
	}
	in := &c.ifaces[id]
	// The part of the time that is less than a second is turned into
	// nanoseconds without loss, also for units that are not a power of ten.
	hi, lo := bits.Mul64(ts%in.units, 1e9)
	nsec, _ := bits.Div64(hi, lo, in.units)
	c.rec = Record{Time: time.Unix(int64(ts/in.units)+in.offset, int64(nsec)), LinkType: in.linkType,
		Data: b[8 : 8+captured], Truncated: captured < length}
	return &c.rec
}

// addInterface reads an interface description block.
func (c *Reader) addInterface(body []byte) {
	in := iface{units: 1e6}
	if len(body) >= 8 {
		in.linkType = int(c.order.Uint16(body))
		for opts := body[8:]; len(opts) >= 4; {
			code, n := c.order.Uint16(opts[0:]), int(c.order.Uint16(opts[2:]))
			if code == optEnd || len(opts) < 4+n {
				break
			}
			val := opts[4 : 4+n]
			switch {
			case code == optTsResol && n == 1:
				in.units = timeUnits(val[0])
			case code == optTsOffset && n == 8:
				in.offset = int64(c.order.Uint64(val))
			}
			opts = opts[min(len(opts), 4+(n+3)&^3):]
		}
	}
	// An interface is added even when its block is damaged, to keep the
	// numbers of the ones that follow.
	c.ifaces = append(c.ifaces, in)
}

// timeUnits returns the number of time units in a second for an if_tsresol
// value: a power of ten, or of two when the top bit is set.
func timeUnits(resol byte) uint64 {
	exp := int(resol & 0x7f)
	if resol&0x80 != 0 {
		return 1 << min(exp, 63)
	}
	units := uint64(1)
	for range min(exp, 19) {
		units *= 10
	}
	return units
}
