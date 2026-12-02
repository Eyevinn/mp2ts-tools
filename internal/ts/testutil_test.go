package ts

import (
	"bytes"
	"io"
)

// packet builds a TS packet. A payload shorter than the packet is preceded by
// adaptation field stuffing, with the flags and, when pcr is not negative, a
// PCR.
func packet(pid int, cc byte, pusi bool, afFlags byte, pcr int64, payload []byte) []byte {
	b := bytes.Repeat([]byte{stuffByte}, PacketSize)
	b[0], b[1], b[2], b[3] = SyncByte, byte(pid>>8&0x1f), byte(pid), cc&0x0f
	if pusi {
		b[1] |= 0x40
	}
	if pcr >= 0 {
		afFlags |= AFPCR
	}
	if len(payload) > 0 {
		b[3] |= 0x10
	}
	room := PacketSize - headerSize - len(payload)
	if room < 0 {
		panic("payload does not fit a packet")
	}
	if room > 0 || afFlags != 0 {
		b[3] |= 0x20
		b[4] = byte(room - 1)
		if room > 1 {
			b[5] = afFlags
		}
		if pcr >= 0 {
			base, ext := uint64(pcr)/300, uint64(pcr)%300
			b[6], b[7], b[8], b[9] = byte(base>>25), byte(base>>17), byte(base>>9), byte(base>>1)
			b[10], b[11] = byte(base<<7)|0x7e|byte(ext>>8), byte(ext)
		}
	}
	copy(b[PacketSize-len(payload):], payload)
	return b
}

// payloadPacket builds a packet that only carries a payload.
func payloadPacket(pid int, cc byte, pusi bool, payload []byte) []byte {
	return packet(pid, cc, pusi, 0, -1, payload)
}

// longSection builds a section with section syntax and its CRC_32.
func buildSection(tableID byte, id uint16, version byte, body []byte) []byte {
	n := 5 + len(body) + 4
	s := []byte{tableID, 0xb0 | byte(n>>8), byte(n), byte(id >> 8), byte(id), 0xc1 | version<<1, 0, 0}
	s = append(s, body...)
	crc := CRC32(s)
	return append(s, byte(crc>>24), byte(crc>>16), byte(crc>>8), byte(crc))
}

// sectionPackets carries data, which starts a payload unit, in packets of the
// PID: a pointer_field of 0, the data, and stuffing.
func sectionPackets(pid int, cc *byte, data []byte) [][]byte {
	data = append([]byte{0}, data...)
	var ps [][]byte
	for first := true; len(data) > 0; first = false {
		n := min(len(data), PacketSize-headerSize)
		payload := append(append([]byte(nil), data[:n]...), bytes.Repeat([]byte{stuffByte}, PacketSize-headerSize-n)...)
		ps = append(ps, payloadPacket(pid, *cc, first, payload))
		*cc = (*cc + 1) & 0x0f
		data = data[n:]
	}
	return ps
}

func descriptor(tag byte, data ...byte) []byte {
	return append([]byte{tag, byte(len(data))}, data...)
}

func patSection(tsID uint16, programs ...PATProgram) []byte {
	var body []byte
	for _, p := range programs {
		body = append(body, byte(p.Number>>8), byte(p.Number), 0xe0|byte(p.PMTPID>>8), byte(p.PMTPID))
	}
	return buildSection(TableIDPAT, tsID, 0, body)
}

func pmtSection(program uint16, version byte, pcrPID int, programInfo []byte, streams ...ElementaryStream) []byte {
	body := []byte{0xe0 | byte(pcrPID>>8), byte(pcrPID), 0xf0 | byte(len(programInfo)>>8), byte(len(programInfo))}
	body = append(body, programInfo...)
	for _, es := range streams {
		var info []byte
		for _, d := range es.Descriptors {
			info = append(info, descriptor(d.Tag, d.Data...)...)
		}
		body = append(body, es.StreamType, 0xe0|byte(es.PID>>8), byte(es.PID), 0xf0|byte(len(info)>>8), byte(len(info)))
		body = append(body, info...)
	}
	return buildSection(TableIDPMT, program, version, body)
}

func writeTimestamp(prefix byte, v int64) []byte {
	return []byte{prefix<<4 | byte(v>>29&0x0e) | 1, byte(v >> 22), byte(v>>14&0xfe) | 1, byte(v >> 7), byte(v<<1&0xfe) | 1}
}

// pesBytes builds a PES packet. dts is left out when negative; bounded sets
// PES_packet_length.
func pesBytes(streamID byte, pts, dts int64, bounded bool, payload []byte) []byte {
	header := writeTimestamp(2, pts)
	flags := byte(0x80)
	if dts >= 0 {
		header = append(writeTimestamp(3, pts), writeTimestamp(1, dts)...)
		flags = 0xc0
	}
	n := 0
	if bounded {
		n = 3 + len(header) + len(payload)
	}
	b := []byte{0, 0, 1, streamID, byte(n >> 8), byte(n), 0x84, flags, byte(len(header))}
	return append(append(b, header...), payload...)
}

// pesPackets carries a PES in packets of the PID.
func pesPackets(pid int, cc *byte, pes []byte) [][]byte {
	var ps [][]byte
	for first := true; len(pes) > 0; first = false {
		n := min(len(pes), PacketSize-headerSize)
		ps = append(ps, payloadPacket(pid, *cc, first, pes[:n]))
		*cc = (*cc + 1) & 0x0f
		pes = pes[n:]
	}
	return ps
}

// sliceSource gives packets from memory.
type sliceSource struct {
	packets [][]byte
	next    int
	pkt     Packet
}

func (s *sliceSource) Next() (*Packet, error) {
	if s.next >= len(s.packets) {
		return nil, io.EOF
	}
	s.pkt = Packet{Data: s.packets[s.next], Index: int64(s.next)}
	s.next++
	return &s.pkt, nil
}

func join(packets [][]byte) []byte { return bytes.Join(packets, nil) }
