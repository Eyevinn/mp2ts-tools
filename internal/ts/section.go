package ts

// Table IDs of the sections this package reads (H.222.0 Table 2-31, ETSI EN
// 300 468 Table 2, ANSI/SCTE 35).
const (
	TableIDPAT       = 0x00
	TableIDCAT       = 0x01
	TableIDPMT       = 0x02
	TableIDSDTActual = 0x42
	TableIDSDTOther  = 0x46
	TableIDSCTE35    = 0xfc
)

// sectionHeader is the bytes of a section up to and including section_length.
const sectionHeader = 3

// SectionAssembler puts together the sections that the packets of one PID
// carry (H.222.0, 2.4.4): a section may start anywhere in a packet, span
// several packets, and be followed by another in the same packet.
type SectionAssembler struct {
	buf  []byte
	open bool
	// Truncated counts sections that a new payload unit cut short.
	Truncated int
}

// Reset drops a section that is not complete, as after a lost packet.
func (a *SectionAssembler) Reset() { a.open = false }

// Pending reports a section that has started and is not complete.
func (a *SectionAssembler) Pending() bool { return a.open }

// Add takes the payload of the PID's next packet and calls emit for each
// section that it completes. The section is valid until the next call of Add.
func (a *SectionAssembler) Add(payload []byte, pusi bool, emit func(section []byte)) {
	if len(payload) == 0 {
		return
	}
	if !pusi {
		a.feed(payload, emit, false)
		return
	}
	pointer := int(payload[0])
	if 1+pointer > len(payload) {
		a.open = false
		return
	}
	// The bytes before the pointer's target end the section before it.
	a.feed(payload[1:1+pointer], emit, false)
	if a.open {
		a.open = false
		a.Truncated++
	}
	a.feed(payload[1+pointer:], emit, true)
}

// feed appends data to the open section. With starts set, data is what the
// pointer_field points at: it begins a section, and each section that ends in
// it is followed by another or by stuffing. Without, what follows the end of
// the open section is stuffing.
func (a *SectionAssembler) feed(data []byte, emit func([]byte), starts bool) {
	for len(data) > 0 {
		if !a.open {
			if !starts || data[0] == stuffByte {
				return
			}
			a.buf, a.open = a.buf[:0], true
		}
		need := sectionHeader - len(a.buf)
		if need <= 0 {
			need = sectionHeader + SectionLength(a.buf) - len(a.buf)
		}
		n := min(need, len(data))
		a.buf = append(a.buf, data[:n]...)
		data = data[n:]
		switch {
		case len(a.buf) < sectionHeader:
		case SectionLength(a.buf) == 0:
			// No table has an empty section: the rest of the packet is
			// padding with another byte than the stuffing byte.
			a.open = false
			return
		case len(a.buf) == sectionHeader+SectionLength(a.buf):
			a.open = false
			emit(a.buf)
		}
	}
}

// SectionLength returns the section_length of a section: the number of bytes
// that follow that field.
func SectionLength(s []byte) int { return int(s[1]&0x0f)<<8 | int(s[2]) }

// SectionSyntax reports the section_syntax_indicator: the section has the
// long header, with a version, and ends with a CRC_32.
func SectionSyntax(s []byte) bool { return s[1]&0x80 != 0 }

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// CRC32 returns the CRC_32 of b as sections carry it (H.222.0 Annex A). It is
// zero over a whole section that ends with its CRC_32.
func CRC32(b []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, v := range b {
		crc = crc<<8 ^ crcTable[byte(crc>>24)^v]
	}
	return crc
}

// longSection is the least a section with section syntax holds: 8 bytes of
// header and the CRC_32.
const longSection = 12
