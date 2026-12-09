package internal

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/Comcast/gots/v2"
	"github.com/Comcast/gots/v2/scte35"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

// TestTimeshift moves a PCR and an OPCR, and a PTS and a DTS across the wrap.
func TestTimeshift(t *testing.T) {
	const offset = 1000
	p := make([]byte, PacketSize)
	p[0], p[1], p[2], p[3] = syncByte, pusiBit|0x01, 0x00, 0x30
	p[4], p[5] = 13, afFlagPCR|afFlagOPCR
	writePCR(p[6:], 5*300+7)
	writePCR(p[12:], pcrWrapU-300)
	pes := p[18:]
	copy(pes, []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0xc0, 10, 0x30, 0, 0, 0, 0, 0x10, 0, 0, 0, 0})
	writeTimestamp(pes[9:], ptsWrapU-10)
	writeTimestamp(pes[14:], 20)
	for i := 18 + 19; i < PacketSize; i++ {
		p[i] = 0xaa
	}

	var out bytes.Buffer
	report, err := Timeshift(context.Background(), ts.NewReader(bytes.NewReader(bytes.Repeat(p, 5))), &out, offset)
	require.NoError(t, err)
	require.Equal(t, TimeshiftReport{Packets: 5, PCRs: 10, Timestamps: 10}, report)
	got := out.Bytes()[:PacketSize]
	require.Equal(t, uint64(5*300+7+offset*300), readPCR(got[6:]))
	require.Equal(t, uint64(offset*300-300), readPCR(got[12:]))
	h, err := ts.ParsePESHeader(got[18:])
	require.NoError(t, err)
	require.Equal(t, int64(offset-10), h.PTS)
	require.Equal(t, int64(offset+20), h.DTS)
	require.Equal(t, p[37:], got[37:])
}

// withCC joins packets with continuity counters that follow each PID. A
// packet that is the same slice as the one before it is a repeat, with the
// same counter.
func withCC(pkts [][]byte) []byte {
	cc := make(map[int]byte)
	var prev, out []byte
	for _, p := range pkts {
		if prev != nil && &p[0] == &prev[0] {
			out = append(out, p...)
			continue
		}
		pid := tsPID(p)
		p[3] = p[3]&0xf0 | cc[pid]
		if tsHasPayload(p) {
			cc[pid] = (cc[pid] + 1) & 0x0f
		}
		prev = p
		out = append(out, p...)
	}
	return out
}

// TestTimeshiftSCTE35 moves the splice times of a time_signal that takes
// two packets, with a packet of another PID between them and its second
// packet repeated, and of a splice_insert in one packet, repeated.
func TestTimeshiftSCTE35(t *testing.T) {
	const cuePID, videoPID, offset = 0x1f4, 0x101, -90000
	var descs []scte35.SegmentationDescriptor
	for i := range 10 {
		descs = append(descs, segDesc(uint32(100+i), scte35.SegDescProviderAdvertisementStart, 30*90000))
	}
	signal := sectionPackets(cuePID, timeSignal(900000, descs...))
	require.Len(t, signal, 2)
	insert := sectionPackets(cuePID, spliceInsert(7, true, 1800000, 0))
	pat := psiSection(ts.TableIDPAT, 1, []byte{0, 1, 0xe1, 0x00})
	pmt := pmtSection(1, videoPID, [][]byte{esEntry(0x1b, videoPID), esEntry(ts.StreamTypeSCTE35, cuePID)})
	var pkts [][]byte
	pkts = append(pkts, sectionPackets(0, pat)...)
	pkts = append(pkts, sectionPackets(0x100, pmt)...)
	pkts = append(pkts, signal[0], pcrPayloadPacket(videoPID, 27_000_000), signal[1], signal[1])
	pkts = append(pkts, payloadPacket(videoPID), insert[0], insert[0], payloadPacket(videoPID))
	stream := withCC(pkts)

	var out bytes.Buffer
	report, err := Timeshift(context.Background(), ts.NewReader(bytes.NewReader(stream)), &out, offset)
	require.NoError(t, err)
	require.Equal(t, int64(2), report.SCTE35)
	got := out.Bytes()
	require.Len(t, got, len(stream))
	// Packets: PAT 0, PMT 1, time_signal 2 and 4 (repeated in 5), PCR 3, and
	// splice_insert 7 (repeated in 8, after 7 is written).
	require.NotEqual(t, packetAt(stream, 4), packetAt(got, 4))
	require.Equal(t, packetAt(got, 4), packetAt(got, 5), "the repeat is repeated as shifted")
	require.Equal(t, packetAt(got, 7), packetAt(got, 8))

	var a sectionAssembler
	for i := 0; i < len(got)/PacketSize; i++ {
		if p := packetAt(got, i); tsPID(p) == cuePID && i != 5 && i != 8 {
			a.add(p, i*PacketSize)
		}
	}
	require.Len(t, a.sections, 2)
	for k, want := range []int64{900000, 1800000} {
		s := a.sections[k].Data
		require.Zero(t, ts.CRC32(s), "section %d", k)
		msg, err := scte35.NewSCTE35(append([]byte{0}, s...))
		require.NoError(t, err)
		adjustment := uint64(s[4]&1)<<32 | uint64(binary.BigEndian.Uint32(s[5:9]))
		require.Equal(t, ptsWrapU-90000, adjustment)
		require.Equal(t, gots.PTS(want), msg.CommandInfo().PTS(), "the command's own time is kept")
		require.Equal(t, gots.PTS(want+offset), msg.PTS(), "the splice time")
	}
	// Only the times change: pts_adjustment and CRC_32 of the sections, and
	// the PCR.
	for i := range len(stream) / PacketSize {
		if tsPID(packetAt(stream, i)) != cuePID && i != 3 {
			require.Equal(t, packetAt(stream, i), packetAt(got, i), "packet %d", i)
		}
	}
}
