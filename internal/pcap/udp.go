package pcap

import (
	"encoding/binary"
	"net/netip"
)

// Link layer header types (www.tcpdump.org/linktypes.html).
const (
	linkNull      = 0 // loopback with the address family in host byte order
	linkEthernet  = 1
	linkRawBSD    = 12
	linkRawOpen   = 14
	linkRaw       = 101
	linkLoop      = 108 // loopback with the address family in network byte order
	linkLinuxSLL  = 113
	linkIPv4      = 228
	linkIPv6      = 229
	linkLinuxSLL2 = 276
)

const (
	etherIPv4 = 0x0800
	etherIPv6 = 0x86dd
	// The tag protocol identifiers of IEEE 802.1Q and 802.1ad, and two that
	// were used for stacked tags before the latter.
	etherVLAN    = 0x8100
	etherService = 0x88a8
	etherQinQ1   = 0x9100
	etherQinQ2   = 0x9200

	protoUDP      = 17
	protoHopByHop = 0
	protoRouting  = 43
	protoFragment = 44
	protoDestOpts = 60
)

// packetKind says what a captured packet holds.
type packetKind int

const (
	// kindOther is a packet that is not UDP over IP, or one with a link
	// layer header that is not read.
	kindOther packetKind = iota
	kindUDP
	// kindFragment is a part of an IP datagram that was sent in parts.
	kindFragment
	// kindCut is a UDP datagram of which not all was captured.
	kindCut
)

// datagram is a UDP datagram.
type datagram struct {
	src, dst netip.AddrPort
	payload  []byte
}

// decodeUDP reads a captured packet down to the UDP datagram in it.
func decodeUDP(linkType int, b []byte) (datagram, packetKind) {
	switch linkType {
	case linkEthernet:
		if len(b) < 14 {
			return datagram{}, kindOther
		}
		return decodeEther(binary.BigEndian.Uint16(b[12:]), b[14:])
	case linkLinuxSLL:
		if len(b) < 16 {
			return datagram{}, kindOther
		}
		return decodeEther(binary.BigEndian.Uint16(b[14:]), b[16:])
	case linkLinuxSLL2:
		if len(b) < 20 {
			return datagram{}, kindOther
		}
		return decodeEther(binary.BigEndian.Uint16(b[0:]), b[20:])
	case linkNull, linkLoop:
		// The address family has a value for IPv6 that differs between
		// systems: the IP header itself says which version it is.
		if len(b) < 4 {
			return datagram{}, kindOther
		}
		return decodeIP(b[4:])
	case linkRaw, linkRawBSD, linkRawOpen, linkIPv4, linkIPv6:
		return decodeIP(b)
	}
	return datagram{}, kindOther
}

// decodeEther reads what follows an EtherType, past VLAN tags.
func decodeEther(etherType uint16, b []byte) (datagram, packetKind) {
	for {
		switch etherType {
		case etherIPv4, etherIPv6:
			return decodeIP(b)
		case etherVLAN, etherService, etherQinQ1, etherQinQ2:
			if len(b) < 4 {
				return datagram{}, kindOther
			}
			etherType, b = binary.BigEndian.Uint16(b[2:]), b[4:]
		default:
			return datagram{}, kindOther
		}
	}
}

func decodeIP(b []byte) (datagram, packetKind) {
	if len(b) == 0 {
		return datagram{}, kindOther
	}
	switch b[0] >> 4 {
	case 4:
		return decodeIPv4(b)
	case 6:
		return decodeIPv6(b)
	}
	return datagram{}, kindOther
}

func decodeIPv4(b []byte) (datagram, packetKind) {
	if len(b) < 20 {
		return datagram{}, kindOther
	}
	hdrLen := int(b[0]&0x0f) * 4
	if hdrLen < 20 || len(b) < hdrLen || b[9] != protoUDP {
		return datagram{}, kindOther
	}
	// More fragments follow, or this one is not the first.
	if binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
		return datagram{}, kindFragment
	}
	src, dst := netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
	// A total length of zero is left by a sender that has the network card
	// set it: the UDP length says how long the datagram is.
	if total := int(binary.BigEndian.Uint16(b[2:])); total >= hdrLen && total < len(b) {
		b = b[:total] // what follows pads a short frame
	}
	return decodeDatagram(src, dst, b[hdrLen:])
}

func decodeIPv6(b []byte) (datagram, packetKind) {
	if len(b) < 40 {
		return datagram{}, kindOther
	}
	src, dst := netip.AddrFrom16([16]byte(b[8:24])), netip.AddrFrom16([16]byte(b[24:40]))
	next, rest := b[6], b[40:]
	if payload := int(binary.BigEndian.Uint16(b[4:])); payload > 0 && payload < len(rest) {
		rest = rest[:payload]
	}
	for {
		switch next {
		case protoUDP:
			return decodeDatagram(src, dst, rest)
		case protoFragment:
			return datagram{}, kindFragment
		case protoHopByHop, protoRouting, protoDestOpts:
			// An extension header says what follows it and how long it is,
			// in units of 8 bytes after the first 8.
			if len(rest) < 8 || len(rest) < 8+int(rest[1])*8 {
				return datagram{}, kindOther
			}
			next, rest = rest[0], rest[8+int(rest[1])*8:]
		default:
			return datagram{}, kindOther
		}
	}
}

func decodeDatagram(src, dst netip.Addr, b []byte) (datagram, packetKind) {
	if len(b) < 8 {
		return datagram{}, kindCut
	}
	d := datagram{
		src: netip.AddrPortFrom(src, binary.BigEndian.Uint16(b[0:])),
		dst: netip.AddrPortFrom(dst, binary.BigEndian.Uint16(b[2:])),
	}
	length := int(binary.BigEndian.Uint16(b[4:]))
	if length < 8 {
		return d, kindOther
	}
	if length > len(b) {
		return d, kindCut
	}
	d.payload = b[8:length]
	return d, kindUDP
}
