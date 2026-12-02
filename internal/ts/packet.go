// Package ts reads MPEG-2 transport streams (ITU-T H.222.0 | ISO/IEC 13818-1)
// at the packet, section and PES level.
//
// A Source gives TS packets. A Demuxer follows the PAT and PMTs of the packets
// it is given, puts sections and PES together, and hands them to the handlers
// added to it, so that each tool handles only what it needs. The package uses
// no TS library and reads packets where they lie.
package ts

import "time"

const (
	// PacketSize is the size of a TS packet.
	PacketSize = 188
	// SyncByte starts every TS packet.
	SyncByte = 0x47
	// NumPIDs is the number of PID values.
	NumPIDs = 8192

	headerSize = 4
	stuffByte  = 0xff
	// maxAFLength is the longest adaptation field after its length byte.
	maxAFLength = PacketSize - headerSize - 1

	// PTSWrap is where the 33-bit PTS and DTS wrap, and PCRWrap where the
	// 27 MHz PCR does.
	PTSWrap = 1 << 33
	PCRWrap = PTSWrap * 300
	// PTSPerSecond and PCRPerSecond are the clock rates of PTS/DTS and PCR.
	PTSPerSecond = 90_000
	PCRPerSecond = 27_000_000
)

// PIDs with a fixed use (H.222.0 Table 2-3, ETSI EN 300 468 Table 1).
const (
	PIDPAT  = 0x0000
	PIDCAT  = 0x0001
	PIDTSDT = 0x0002
	PIDNIT  = 0x0010
	PIDSDT  = 0x0011 // SDT and BAT
	PIDEIT  = 0x0012
	PIDRST  = 0x0013
	PIDTDT  = 0x0014 // TDT and TOT
	PIDNull = 0x1fff
)

// Adaptation field flags (H.222.0, 2.4.3.4).
const (
	AFDiscontinuity = 0x80
	AFRandomAccess  = 0x40
	AFPCR           = 0x10
	AFOPCR          = 0x08
)

// The functions below read the fields of a TS packet b, which must hold
// PacketSize bytes.

// PID returns the packet's PID.
func PID(b []byte) int { return int(b[1]&0x1f)<<8 | int(b[2]) }

// PUSI reports the payload_unit_start_indicator.
func PUSI(b []byte) bool { return b[1]&0x40 != 0 }

// TransportError reports the transport_error_indicator.
func TransportError(b []byte) bool { return b[1]&0x80 != 0 }

// Scrambling returns the transport_scrambling_control, 0 for a clear packet.
func Scrambling(b []byte) byte { return b[3] >> 6 }

// HasAdaptationField reports an adaptation field.
func HasAdaptationField(b []byte) bool { return b[3]&0x20 != 0 }

// HasPayload reports a payload.
func HasPayload(b []byte) bool { return b[3]&0x10 != 0 }

// CC returns the continuity_counter.
func CC(b []byte) byte { return b[3] & 0x0f }

// Corrupt reports an adaptation field that claims more bytes than the packet
// holds.
func Corrupt(b []byte) bool { return HasAdaptationField(b) && int(b[4]) > maxAFLength }

// AdaptationFlags returns the flags of the adaptation field, or 0 without one.
func AdaptationFlags(b []byte) byte {
	if HasAdaptationField(b) && b[4] > 0 {
		return b[5]
	}
	return 0
}

// Payload returns the packet's payload, or nil when it has none.
func Payload(b []byte) []byte {
	if !HasPayload(b) {
		return nil
	}
	off := headerSize
	if HasAdaptationField(b) {
		off += 1 + int(b[4])
	}
	if off >= PacketSize {
		return nil
	}
	return b[off:]
}

// PCR returns the program clock reference of the packet in 27 MHz units.
func PCR(b []byte) (uint64, bool) {
	if AdaptationFlags(b)&AFPCR == 0 || b[4] < 7 {
		return 0, false
	}
	f := b[6:12]
	base := uint64(f[0])<<25 | uint64(f[1])<<17 | uint64(f[2])<<9 | uint64(f[3])<<1 | uint64(f[4])>>7
	ext := uint64(f[4]&0x1)<<8 | uint64(f[5])
	return base*300 + ext, true
}

// Packet is a TS packet as a Source gives it and a Demuxer hands it on.
type Packet struct {
	// Data is the 188 bytes of the packet. It is valid until the next packet
	// is read.
	Data []byte
	// Index counts the packets of the input from 0.
	Index int64
	// Arrival is when the packet was received, for a source that knows, such
	// as a network capture. It is zero for a file.
	Arrival time.Time

	// The fields below are set by the Demuxer.

	// PID is the packet's PID.
	PID int
	// ContinuityError: the continuity counter does not follow the PID's
	// previous packet.
	ContinuityError bool
	// Duplicate: the packet repeats the PID's previous packet, as a packet
	// may be sent twice. Its payload is not read a second time.
	Duplicate bool
}

// SignedDiff returns a-b for two values of a counter that wraps at wrap, as
// the nearest of the differences: in [-wrap/2, wrap/2).
func SignedDiff(a, b, wrap int64) int64 {
	d := (a - b) % wrap
	switch {
	case d >= wrap/2:
		d -= wrap
	case d < -wrap/2:
		d += wrap
	}
	return d
}

// Unwrapper follows a wrapping counter (a 33-bit timestamp or a PCR) as a
// value that does not wrap, taking each value to be less than half the range
// from the one before.
type Unwrapper struct {
	Wrap    int64
	started bool
	last    int64
	value   int64
}

// Unwrap returns the unwrapped value of v.
func (u *Unwrapper) Unwrap(v int64) int64 {
	if !u.started {
		u.started, u.last, u.value = true, v, v
		return v
	}
	u.value += SignedDiff(v, u.last, u.Wrap)
	u.last = v
	return u.value
}
