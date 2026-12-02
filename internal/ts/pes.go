package ts

import (
	"errors"
	"time"
)

// PESHeader is the header of a PES packet (H.222.0, 2.4.3.7).
type PESHeader struct {
	StreamID uint8
	// PacketLength is PES_packet_length, the bytes that follow that field, or
	// 0 for a PES of any length, as video may be.
	PacketLength int
	HasPTS       bool
	HasDTS       bool
	// PTS and DTS are in 90 kHz units, as carried: 33 bits that wrap. DTS is
	// the PTS for a PES that has only a PTS.
	PTS int64
	DTS int64
	// DataAlignment is the data_alignment_indicator: the payload starts with
	// what the stream's data stream alignment descriptor says, or with an
	// access unit.
	DataAlignment bool
	// HeaderSize is the number of bytes before the payload.
	HeaderSize int
}

var (
	errNoPES    = errors.New("no PES start code")
	errShortPES = errors.New("PES header is cut short")
)

// pesStart is the bytes of a PES up to and including PES_packet_length.
const pesStart = 6

// hasOptionalHeader reports the stream_ids whose PES have the optional header
// with flags and timestamps (H.222.0, 2.4.3.7).
func hasOptionalHeader(streamID uint8) bool {
	switch streamID {
	case 0xbc, // program_stream_map
		0xbe, // padding_stream
		0xbf, // private_stream_2
		0xf0, // ECM
		0xf1, // EMM
		0xf2, // DSMCC_stream
		0xf8, // ITU-T H.222.1 type E
		0xff: // program_stream_directory
		return false
	}
	return true
}

func timestamp(f []byte) int64 {
	return int64(f[0]>>1&0x7)<<30 | int64(f[1])<<22 | int64(f[2]>>1)<<15 | int64(f[3])<<7 | int64(f[4])>>1
}

// ParsePESHeader reads the header of the PES packet that b starts with.
func ParsePESHeader(b []byte) (PESHeader, error) {
	if len(b) < pesStart {
		return PESHeader{}, errShortPES
	}
	if b[0] != 0 || b[1] != 0 || b[2] != 1 || b[3] < 0xbc {
		return PESHeader{}, errNoPES
	}
	h := PESHeader{StreamID: b[3], PacketLength: be16(b[4:]), HeaderSize: pesStart}
	if !hasOptionalHeader(h.StreamID) {
		return h, nil
	}
	if len(b) < 9 {
		return PESHeader{}, errShortPES
	}
	if b[6]&0xc0 != 0x80 {
		return PESHeader{}, errNoPES
	}
	h.DataAlignment = b[6]&0x04 != 0
	h.HeaderSize = 9 + int(b[8])
	if len(b) < h.HeaderSize {
		return PESHeader{}, errShortPES
	}
	flags := b[7] >> 6
	if flags&0x2 != 0 && h.HeaderSize >= 14 {
		h.HasPTS, h.PTS = true, timestamp(b[9:])
		h.DTS = h.PTS
		if flags == 0x3 && h.HeaderSize >= 19 {
			h.HasDTS, h.DTS = true, timestamp(b[14:])
		}
	}
	return h, nil
}

// PES is a PES packet put together from the TS packets that carry it.
type PES struct {
	PESHeader
	PID int
	// Data is the payload, the bytes after the header. It is valid until the
	// handler returns.
	Data []byte
	// FirstPacket is the index of the TS packet that the PES starts in, and
	// Packets the number of TS packets that carry it.
	FirstPacket int64
	Packets     int
	// Arrival is the arrival time of the first packet, when the source has one.
	Arrival time.Time
	// RandomAccess and Discontinuity are the random_access_indicator and the
	// discontinuity_indicator of the first packet.
	RandomAccess  bool
	Discontinuity bool
	// Damaged: a packet was lost inside the PES, or it is shorter than its
	// PES_packet_length says.
	Damaged bool
	// Stream is the stream of the PMT that the PID belongs to.
	Stream *ElementaryStream
}

// maxPESSize is the largest PES that is put together: more is a stream error.
const maxPESSize = 64 << 20

// pesAssembler puts together the PES packets of one PID.
type pesAssembler struct {
	buf  []byte // from the PES start code
	open bool
	pes  PES
	// unreadable counts payload units that do not start with a PES header.
	unreadable int
}

// start begins a PES with the payload of a packet that has
// payload_unit_start_indicator set.
func (a *pesAssembler) start(p *Packet, payload []byte) {
	flags := AdaptationFlags(p.Data)
	a.buf, a.open = append(a.buf[:0], payload...), true
	a.pes = PES{PID: p.PID, FirstPacket: p.Index, Packets: 1, Arrival: p.Arrival,
		RandomAccess: flags&AFRandomAccess != 0, Discontinuity: flags&AFDiscontinuity != 0}
}

func (a *pesAssembler) add(payload []byte) {
	if !a.open {
		return
	}
	a.pes.Packets++
	if len(a.buf)+len(payload) > maxPESSize {
		a.pes.Damaged = true
		return
	}
	a.buf = append(a.buf, payload...)
}

// complete reports a PES of a given length that has all its bytes.
func (a *pesAssembler) complete() bool {
	if !a.open || len(a.buf) < pesStart {
		return false
	}
	n := be16(a.buf[4:])
	return n > 0 && len(a.buf) >= pesStart+n
}

// finish closes the open PES and returns it, or nil when there is none or it
// has no PES header.
func (a *pesAssembler) finish() *PES {
	if !a.open {
		return nil
	}
	a.open = false
	h, err := ParsePESHeader(a.buf)
	if err != nil {
		a.unreadable++
		return nil
	}
	end := len(a.buf)
	if h.PacketLength > 0 {
		if total := pesStart + h.PacketLength; total <= end {
			end = total
		} else {
			a.pes.Damaged = true
		}
	}
	a.pes.PESHeader = h
	a.pes.Data = a.buf[min(h.HeaderSize, end):end]
	return &a.pes
}
