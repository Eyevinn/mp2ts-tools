package internal

import (
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// SMPTE291Identifier is the DID and SDID of an ancillary data packet.
type SMPTE291Identifier struct {
	did, sdid byte
}

// SMPTE291Map names the DID and SDID values that SMPTE registers for SMPTE ST
// 291 ancillary data: https://smpte-ra.org/smpte-ancillary-data-smpte-st-291
var SMPTE291Map = map[SMPTE291Identifier]string{
	{0x41, 0x05}: "AFD and Bar Data",
	{0x41, 0x06}: "Pan and Scan Information",
	{0x41, 0x07}: "ANSI/SCTE 104 messages",
	{0x41, 0x08}: "DVB/SCTE VBI data",
	{0x43, 0x01}: "Inter Station Control Packet Data",
	{0x43, 0x02}: "OP-47 SDP - Subtitling Data",
	{0x43, 0x03}: "OP-47 Multi Packet ANC Data",
	{0x45, 0x01}: "Audio Metadata (Single Program)",
	{0x45, 0x02}: "Audio Metadata Ch 01/02",
	{0x45, 0x03}: "Audio Metadata Ch 03/04",
	{0x45, 0x04}: "Audio Metadata Ch 05/06",
	{0x45, 0x05}: "Audio Metadata Ch 07/08",
	{0x45, 0x06}: "Audio Metadata Ch 09/10",
	{0x45, 0x07}: "Audio Metadata Ch 11/12",
	{0x45, 0x08}: "Audio Metadata Ch 13/14",
	{0x45, 0x09}: "Audio Metadata Ch 15/16",
	{0x50, 0x01}: "WSS - Wide Screen Signaling",
	{0x50, 0x30}: "User Defined",
	{0x50, 0x49}: "User Defined",
	{0x60, 0x60}: "ATC - Ancillary Timecode",
	{0x61, 0x01}: "EIA 708B Data mapping into VANC space",
	{0x61, 0x02}: "EIA 608 Data mapping into VANC space",
	{0x62, 0x01}: "DTV Program Description",
	{0x62, 0x02}: "DTV Data Broadcast",
	{0x62, 0x03}: "VBI Data",
}

// The bits of an ancillary data packet of SMPTE ST 2038 before its user data
// words: six zero bits, c_not_y_channel_flag, line_number, horizontal_offset,
// DID, SDID and data_count. The last three and each user data word are 10-bit
// words, of which the low 8 bits are the value.
const (
	ancHeaderBits = 6 + 1 + 11 + 12 + 3*ancWordBits
	ancWordBits   = 10
)

// parseANC reads the ancillary data packets of a SMPTE ST 2038 PES payload.
// Stuffing bytes follow the last packet. It returns the packets before one
// that cannot be read, and why it cannot.
func parseANC(d []byte) ([]ANCEntry, string) {
	entries := []ANCEntry{}
	bits := func(at, n int) int {
		v, _ := readBits(d, at, n)
		return int(v)
	}
	for at := 0; at < len(d)*8; {
		if d[at/8] == 0xff {
			break
		}
		if at+ancHeaderBits > len(d)*8 {
			return entries, "an ancillary data packet is cut short"
		}
		if bits(at, 6) != 0 {
			return entries, "the six bits before an ancillary data packet are not zero"
		}
		e := ANCEntry{
			CNotY:     bits(at+6, 1) == 1,
			LineNr:    bits(at+7, 11),
			HorOffset: bits(at+18, 12),
			DID:       bits(at+30, ancWordBits) & 0xff,
			SDID:      bits(at+40, ancWordBits) & 0xff,
			DataCount: bits(at+50, ancWordBits) & 0xff,
		}
		e.Type = SMPTE291Map[SMPTE291Identifier{byte(e.DID), byte(e.SDID)}]
		// The user data words and the checksum word, then to the next byte.
		at += ancHeaderBits + (e.DataCount+1)*ancWordBits
		if at > len(d)*8 {
			return entries, "an ancillary data packet is cut short"
		}
		at = (at + 7) &^ 7
		entries = append(entries, e)
	}
	return entries, ""
}

// ancLister writes a record for each PES packet of the SMPTE ST 2038 streams.
type ancLister struct {
	out *RecordWriter
}

func (l *ancLister) HandlePES(pes *ts.PES) {
	if pes.Stream == nil || pes.Stream.Class().Codec != ts.CodecSMPTE2038 {
		return
	}
	rec := ANCRecord{PID: pes.PID}
	if pes.HasPTS {
		pts := pes.PTS
		rec.PTS = &pts
	}
	rec.Entries, rec.Error = parseANC(pes.Data)
	l.out.Write(rec)
}
