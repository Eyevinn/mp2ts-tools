// Package pcaptest builds capture files for tests.
package pcaptest

import (
	"encoding/binary"
	"net/netip"
	"time"
)

// Link layer header types.
const (
	LinkNull     = 0
	LinkEthernet = 1
	LinkRaw      = 101
	LinkLinuxSLL = 113
)

// Packet is a captured packet: when it was captured, and its bytes from the
// link layer header on.
type Packet struct {
	Time time.Time
	Data []byte
	// Length is the length of the packet when it is more than was captured.
	Length int
}

func (p Packet) length() uint32 { return uint32(max(p.Length, len(p.Data))) }

// UDP returns a UDP datagram in an IPv4 or an IPv6 packet, by its addresses.
func UDP(src, dst netip.AddrPort, payload []byte) []byte {
	udp := binary.BigEndian.AppendUint16(nil, src.Port())
	udp = binary.BigEndian.AppendUint16(udp, dst.Port())
	udp = binary.BigEndian.AppendUint16(udp, uint16(8+len(payload)))
	udp = append(append(udp, 0, 0), payload...)
	if src.Addr().Is4() {
		ip := []byte{0x45, 0}
		ip = binary.BigEndian.AppendUint16(ip, uint16(20+len(udp)))
		ip = append(ip, 0, 0, 0x40, 0, 64, 17, 0, 0) // not to be sent in parts, UDP
		ip = append(append(ip, src.Addr().AsSlice()...), dst.Addr().AsSlice()...)
		return append(ip, udp...)
	}
	ip := []byte{0x60, 0, 0, 0}
	ip = binary.BigEndian.AppendUint16(ip, uint16(len(udp)))
	ip = append(ip, 17, 64)
	ip = append(append(ip, src.Addr().AsSlice()...), dst.Addr().AsSlice()...)
	return append(ip, udp...)
}

// Ethernet returns an Ethernet frame with an IP packet, after the VLAN tags
// of the IDs.
func Ethernet(ip []byte, vlans ...uint16) []byte {
	frame := make([]byte, 12) // the addresses
	for _, id := range vlans {
		frame = binary.BigEndian.AppendUint16(frame, 0x8100)
		frame = binary.BigEndian.AppendUint16(frame, id)
	}
	etherType := uint16(0x0800)
	if ip[0]>>4 == 6 {
		etherType = 0x86dd
	}
	return append(binary.BigEndian.AppendUint16(frame, etherType), ip...)
}

// RTP returns a payload after an RTP header with payload type 33 (MPEG-2 TS).
func RTP(seq uint16, payload []byte) []byte {
	hdr := []byte{0x80, 33}
	hdr = binary.BigEndian.AppendUint16(hdr, seq)
	hdr = binary.BigEndian.AppendUint32(hdr, uint32(seq)*3600) // the timestamp
	hdr = binary.BigEndian.AppendUint32(hdr, 0x12345678)       // the source
	return append(hdr, payload...)
}

// Pcap returns a pcap file of the packets: little-endian, with times in
// microseconds.
func Pcap(linkType int, packets ...Packet) []byte {
	return PcapAs(binary.LittleEndian, false, linkType, packets...)
}

// PcapAs returns a pcap file in a byte order, with times in microseconds or
// in nanoseconds.
func PcapAs(order binary.AppendByteOrder, nano bool, linkType int, packets ...Packet) []byte {
	magic := uint32(0xa1b2c3d4)
	if nano {
		magic = 0xa1b23c4d
	}
	b := order.AppendUint32(nil, magic)
	b = order.AppendUint16(b, 2)
	b = order.AppendUint16(b, 4)
	b = order.AppendUint32(b, 0) // the time zone
	b = order.AppendUint32(b, 0) // the accuracy
	b = order.AppendUint32(b, 262144)
	b = order.AppendUint32(b, uint32(linkType))
	for _, p := range packets {
		frac := uint32(p.Time.Nanosecond())
		if !nano {
			frac /= 1000
		}
		b = order.AppendUint32(b, uint32(p.Time.Unix()))
		b = order.AppendUint32(b, frac)
		b = order.AppendUint32(b, uint32(len(p.Data)))
		b = order.AppendUint32(b, p.length())
		b = append(b, p.Data...)
	}
	return b
}

// Block returns a pcapng block of a type.
func Block(order binary.AppendByteOrder, kind uint32, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	total := uint32(12 + len(body))
	b := order.AppendUint32(nil, kind)
	b = order.AppendUint32(b, total)
	b = append(b, body...)
	return order.AppendUint32(b, total)
}

// Section returns the header block of a pcapng section.
func Section(order binary.AppendByteOrder) []byte {
	body := order.AppendUint32(nil, 0x1a2b3c4d)
	body = order.AppendUint16(body, 1)
	body = order.AppendUint16(body, 0)
	body = order.AppendUint64(body, ^uint64(0)) // the section length is not given
	return Block(order, 0x0a0d0d0a, body)
}

// Option returns a pcapng option.
func Option(order binary.AppendByteOrder, code uint16, value []byte) []byte {
	b := order.AppendUint16(nil, code)
	b = order.AppendUint16(b, uint16(len(value)))
	b = append(b, value...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// Interface returns a pcapng interface description block with options.
func Interface(order binary.AppendByteOrder, linkType int, options ...[]byte) []byte {
	body := order.AppendUint16(nil, uint16(linkType))
	body = order.AppendUint16(body, 0)
	body = order.AppendUint32(body, 262144)
	for _, o := range options {
		body = append(body, o...)
	}
	if len(options) > 0 {
		body = append(body, Option(order, 0, nil)...)
	}
	return Block(order, 1, body)
}

// EnhancedPacket returns a pcapng enhanced packet block of an interface, with
// a time in the units of that interface.
func EnhancedPacket(order binary.AppendByteOrder, iface int, ts uint64, p Packet) []byte {
	body := order.AppendUint32(nil, uint32(iface))
	body = order.AppendUint32(body, uint32(ts>>32))
	body = order.AppendUint32(body, uint32(ts))
	body = order.AppendUint32(body, uint32(len(p.Data)))
	body = order.AppendUint32(body, p.length())
	return Block(order, 6, append(body, p.Data...))
}

// PcapNG returns a pcapng file of the packets: little-endian, with one
// interface and times in microseconds.
func PcapNG(linkType int, packets ...Packet) []byte {
	order := binary.LittleEndian
	b := append(Section(order), Interface(order, linkType)...)
	for _, p := range packets {
		b = append(b, EnhancedPacket(order, 0, uint64(p.Time.UnixMicro()), p)...)
	}
	return b
}

// Stream returns the Ethernet frames of a transport stream that is sent with
// seven TS packets in a datagram, one datagram every interval from start.
func Stream(start time.Time, interval time.Duration, src, dst netip.AddrPort, stream []byte) []Packet {
	const size = 7 * 188
	var frames []Packet
	for n := 0; n*size < len(stream); n++ {
		frames = append(frames, Packet{Time: start.Add(time.Duration(n) * interval),
			Data: Ethernet(UDP(src, dst, stream[n*size:min(len(stream), (n+1)*size)]))})
	}
	return frames
}
