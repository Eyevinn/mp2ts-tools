package ts

import (
	"errors"
	"io"
)

// Source gives the TS packets of an input in order.
type Source interface {
	// Next returns the next packet, which is valid until the following call,
	// and io.EOF after the last one.
	Next() (*Packet, error)
}

// ErrNoSync is returned by a Reader whose input does not start with TS packets.
var ErrNoSync = errors.New("no TS sync found")

const (
	// syncProbe is how many packets in a row must start with a sync byte for
	// the reader to be in sync.
	syncProbe = 5
	// maxSyncSearch is how far into the input the first sync is looked for.
	maxSyncSearch = 1 << 20
	readerBuffer  = 256 << 10
	maxStride     = 204
)

// strides are the distances between sync bytes the reader knows: plain TS,
// M2TS with a 4-byte timecode before each packet, and packets followed by 16
// bytes of Reed-Solomon parity (DVB) or of ISDB-T information.
var strides = [...]int{PacketSize, 192, maxStride}

// ReaderStats says how a Reader's input was laid out.
type ReaderStats struct {
	// PacketSize is the distance between packets: 188, 192 or 204.
	PacketSize int
	// Packets is the number of packets read.
	Packets int64
	// SkippedBytes are bytes that belong to no packet: before the first sync
	// byte, where sync was lost, and after the last whole packet.
	SkippedBytes int64
	// SyncLosses counts the times a packet did not start where the one before
	// it ended.
	SyncLosses int
}

// Reader reads TS packets from a byte stream. It finds the packet size from
// the sync bytes, and finds sync again after losing it.
type Reader struct {
	r          io.Reader
	buf        []byte
	start, end int   // buf[start:end] is read and not yet used
	offset     int64 // of buf[start] in the input
	err        error // from r, once it has given all it has
	stride     int   // 0 until the first sync
	idle       int   // reads in a row that gave nothing
	pkt        Packet
	stats      ReaderStats
}

// NewReader returns a Reader of the TS in r.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: r, buf: make([]byte, readerBuffer)}
}

// Stats returns what the reader has seen so far.
func (r *Reader) Stats() ReaderStats {
	s := r.stats
	s.PacketSize = r.stride
	return s
}

// Offset returns how many bytes of the input are used: after Next, where the
// packet after the returned one is to start.
func (r *Reader) Offset() int64 { return r.offset }

// advance uses n of the bytes that are read.
func (r *Reader) advance(n int) {
	r.start += n
	r.offset += int64(n)
}

// Next returns the next packet, or io.EOF when the input has no more.
func (r *Reader) Next() (*Packet, error) {
	for {
		if r.stride == 0 {
			if err := r.sync(); err != nil {
				return nil, err
			}
		}
		if !r.fill(r.stride) && r.end-r.start < PacketSize {
			r.stats.SkippedBytes += int64(r.end - r.start)
			r.advance(r.end - r.start)
			return nil, r.endError()
		}
		if r.buf[r.start] != SyncByte {
			r.stats.SyncLosses++
			if err := r.sync(); err != nil {
				return nil, err
			}
			continue
		}
		r.pkt = Packet{Data: r.buf[r.start : r.start+PacketSize], Index: r.stats.Packets}
		r.stats.Packets++
		r.advance(min(r.stride, r.end-r.start))
		return &r.pkt, nil
	}
}

func (r *Reader) endError() error {
	if r.err != nil && r.err != io.EOF {
		return r.err
	}
	return io.EOF
}

// fill reads until n unused bytes are buffered, and reports whether they are.
func (r *Reader) fill(n int) bool {
	for r.end-r.start < n {
		if r.err != nil {
			return false
		}
		if r.end == len(r.buf) {
			copy(r.buf, r.buf[r.start:r.end])
			r.start, r.end = 0, r.end-r.start
		}
		m, err := r.r.Read(r.buf[r.end:])
		r.end += m
		switch {
		case err != nil:
			r.err = err
		case m > 0:
			r.idle = 0
		default:
			if r.idle++; r.idle > 100 {
				r.err = io.ErrNoProgress
			}
		}
	}
	return true
}

// sync moves to the next position where packets start, and sets the stride at
// the first sync.
func (r *Reader) sync() error {
	const window = (syncProbe-1)*maxStride + 1
	first := r.stride == 0
	searched := 0
	for {
		r.fill(window + maxStride)
		b := r.buf[r.start:r.end]
		atEnd := r.err != nil
		if off, stride, ok := findSync(b, r.stride, atEnd); ok {
			// The timecode before the first M2TS packet is part of it.
			if !first || searched > 0 || off != stride-PacketSize {
				r.stats.SkippedBytes += int64(off)
			}
			r.advance(off)
			r.stride = stride
			return nil
		}
		if atEnd {
			r.stats.SkippedBytes += int64(len(b))
			r.advance(len(b))
			if first && r.err == io.EOF {
				return ErrNoSync
			}
			return r.endError()
		}
		// Every position that has a whole window after it has been tried.
		tried := len(b) - window + 1
		r.stats.SkippedBytes += int64(tried)
		r.advance(tried)
		if searched += tried; first && searched > maxSyncSearch {
			return ErrNoSync
		}
	}
}

// findSync returns the first position in b where packets start, and their
// stride, which is the known one when that is not zero. At the end of the
// input, fewer packets than the probe are enough when the input ends with the
// last of them: a sync byte value in other data seldom lies just there.
func findSync(b []byte, known int, atEnd bool) (off, stride int, ok bool) {
	for off = 0; off+PacketSize <= len(b); off++ {
		if b[off] != SyncByte {
			continue
		}
		for _, s := range strides {
			if (known == 0 || s == known) && syncAt(b, off, s, atEnd) {
				return off, s, true
			}
		}
	}
	return 0, 0, false
}

func syncAt(b []byte, off, stride int, atEnd bool) bool {
	for k := 1; k < syncProbe; k++ {
		pos := off + k*stride
		if pos >= len(b) {
			rest := (len(b) - off) % stride
			return atEnd && (rest == 0 || rest == PacketSize)
		}
		if b[pos] != SyncByte {
			return false
		}
	}
	return true
}

// packetReader gives the packets of a Source as a stream of bytes.
type packetReader struct {
	src  Source
	rest []byte
	err  error
}

// NewPacketReader returns a reader of the packets of src, one after the
// other with nothing between them, for code that reads TS as bytes.
func NewPacketReader(src Source) io.Reader { return &packetReader{src: src} }

func (r *packetReader) Read(b []byte) (int, error) {
	n := 0
	for n < len(b) {
		if len(r.rest) == 0 {
			if r.err != nil {
				break
			}
			p, err := r.src.Next()
			if err != nil {
				r.err = err
				break
			}
			// The packet is valid until the next one is read: it is given
			// at once when there is room, and kept as a copy when not.
			if len(b)-n >= len(p.Data) {
				n += copy(b[n:], p.Data)
				continue
			}
			r.rest = append(r.rest[:0], p.Data...)
		}
		m := copy(b[n:], r.rest)
		n, r.rest = n+m, r.rest[m:]
	}
	if n == 0 && len(b) > 0 {
		return 0, r.err
	}
	return n, nil
}
