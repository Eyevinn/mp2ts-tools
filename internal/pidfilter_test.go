package internal

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"slices"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

// Two programs: program 1 with its PMT on 0x100, AVC on 0x101 with the PCR
// and AAC on 0x102; program 2 with its PMT on 0x200, AVC on 0x201 with the
// PCR, and 30 AAC streams from 0x210 with language descriptors, so that its
// PMT takes two packets.
const (
	pfPMT1, pfVideo1, pfAudio1 = 0x100, 0x101, 0x102
	pfPMT2, pfVideo2, pfAudio2 = 0x200, 0x201, 0x210
	pfAudioCount               = 30
)

// sectionPackets carries a section in packets of pid, from a pointer_field
// of 0, with the payload of the last packet stuffed.
func sectionPackets(pid int, section []byte) [][]byte {
	unit := append([]byte{0}, section...)
	var pkts [][]byte
	for off := 0; off < len(unit); off += maxPayload {
		p := bytes.Repeat([]byte{stuffByte}, PacketSize)
		p[0], p[1], p[2], p[3] = syncByte, byte(pid>>8&0x1f), byte(pid), 0x10
		if off == 0 {
			p[1] |= pusiBit
		}
		copy(p[tsHeader:], unit[off:min(off+maxPayload, len(unit))])
		pkts = append(pkts, p)
	}
	return pkts
}

func pmtSection(program, pcrPID int, streams [][]byte) []byte {
	body := []byte{0xe0 | byte(pcrPID>>8), byte(pcrPID), 0xf0, 0}
	for _, s := range streams {
		body = append(body, s...)
	}
	return psiSection(ts.TableIDPMT, program, body)
}

func esEntry(streamType byte, pid int, descriptors ...byte) []byte {
	return append([]byte{streamType, 0xe0 | byte(pid>>8), byte(pid), 0xf0, byte(len(descriptors))}, descriptors...)
}

// pcrPayloadPacket is a packet of pid with a PCR in its adaptation field and
// a payload.
func pcrPayloadPacket(pid int, pcr uint64) []byte {
	p := bytes.Repeat([]byte{0xaa}, PacketSize)
	p[0], p[1], p[2], p[3] = syncByte, byte(pid>>8&0x1f), byte(pid), 0x30
	p[4], p[5] = 7, afFlagPCR
	writePCR(p[pcrFieldOffset:], pcr)
	return p
}

func payloadPacket(pid int) []byte {
	p := bytes.Repeat([]byte{0xbb}, PacketSize)
	p[0], p[1], p[2], p[3] = syncByte, byte(pid>>8&0x1f), byte(pid), 0x10
	return p
}

// pidFilterStream builds the two-program stream. With dupPMT, each packet of
// the PMT of program 1 is sent twice. The continuity counters follow each
// PID, as a repeat keeps that of the packet it repeats.
func pidFilterStream(dupPMT bool) []byte {
	pat := psiSection(ts.TableIDPAT, 1, []byte{0, 1, 0xe0 | pfPMT1>>8, pfPMT1 & 0xff, 0, 2, 0xe0 | pfPMT2>>8, pfPMT2 & 0xff})
	pmt1 := pmtSection(1, pfVideo1, [][]byte{esEntry(0x1b, pfVideo1), esEntry(0x0f, pfAudio1)})
	streams2 := [][]byte{esEntry(0x1b, pfVideo2)}
	for i := range pfAudioCount {
		streams2 = append(streams2, esEntry(0x0f, pfAudio2+i, 0x0a, 4, 's', 'w', 'e', 0))
	}
	pmt2 := sectionPackets(pfPMT2, pmtSection(2, pfVideo2, streams2))
	var pkts [][]byte
	for i := range 20 {
		pkts = append(pkts, sectionPackets(0, pat)...)
		pmt1Packets := sectionPackets(pfPMT1, pmt1)
		pkts = append(pkts, pmt1Packets...)
		if dupPMT {
			pkts = append(pkts, pmt1Packets...) // the same packet: a repeat
		}
		// Packets of other PIDs come between the two of the PMT.
		pkts = append(pkts, pmt2[0], pcrPayloadPacket(pfVideo1, uint64(i)*27_000_000/10), payloadPacket(pfAudio1))
		pkts = append(pkts, pmt2[1:]...)
		pkts = append(pkts, pcrPayloadPacket(pfVideo2, uint64(i)*27_000_000/10+1234), payloadPacket(pfVideo1))
		for a := range pfAudioCount {
			pkts = append(pkts, payloadPacket(pfAudio2+a))
		}
		pkts = append(pkts, payloadPacket(pfVideo2))
	}
	cc := make(map[int]byte)
	var prev []byte
	var out []byte
	for _, p := range pkts {
		pid := tsPID(p)
		if prev != nil && &p[0] == &prev[0] {
			out = append(out, p...)
			continue
		}
		p[3] = p[3]&0xf0 | cc[pid]
		if tsHasPayload(p) {
			cc[pid] = (cc[pid] + 1) & 0x0f
		}
		prev = p
		out = append(out, p...)
	}
	return out
}

func filterPids(t *testing.T, stream []byte, drop ...int) ([]byte, PidFilterReport, error) {
	t.Helper()
	var out, records bytes.Buffer
	err := FilterPids(context.Background(), ts.NewReader(bytes.NewReader(stream)), &out,
		NewRecordWriter(&records, false, false), drop)
	if err != nil {
		return nil, PidFilterReport{}, err
	}
	var report PidFilterReport
	lines := bytes.Split(bytes.TrimSpace(records.Bytes()), []byte("\n"))
	require.NoError(t, json.Unmarshal(lines[len(lines)-1], &report))
	return out.Bytes(), report, nil
}

// pmtCollector keeps the PMTs that a Demuxer finds, by program.
type pmtCollector map[uint16][]int

func (c pmtCollector) HandlePMT(pmt *ts.PMT) {
	var pids []int
	for _, es := range pmt.Streams {
		pids = append(pids, es.PID)
	}
	c[pmt.ProgramNumber] = pids
}

// readPMTs returns the streams of each program of the stream, and checks that
// all its tables can be read.
func readPMTs(t *testing.T, stream []byte) pmtCollector {
	t.Helper()
	pmts := pmtCollector{}
	d := ts.NewDemuxer()
	d.Handle(pmts)
	require.NoError(t, d.Run(context.Background(), ts.NewReader(bytes.NewReader(stream))))
	require.Zero(t, d.Stats().TableErrors)
	return pmts
}

func TestFilterPidsCopies(t *testing.T) {
	stream := pidFilterStream(false)
	out, report, err := filterPids(t, stream)
	require.NoError(t, err)
	require.Equal(t, stream, out)
	require.Equal(t, PidFilterReport{Dropped: []int{}, Packets: int64(len(stream) / PacketSize)}, report)
}

func TestFilterPidsMultiProgram(t *testing.T) {
	stream := pidFilterStream(false)
	audio2 := pfAudio2 + pfAudioCount - 1
	// 16 language streams leave out 176 bytes, so the PMT of program 2 fits
	// in one packet.
	drop := []int{pfAudio1}
	for i := range 16 {
		drop = append(drop, pfAudio2+i)
	}
	out, report, err := filterPids(t, stream, drop...)
	require.NoError(t, err)
	require.Len(t, out, len(stream))
	require.Zero(t, continuityErrors(stream))
	require.Zero(t, continuityErrors(out))
	require.Equal(t, int64(20*17), report.Nulled)
	require.Equal(t, int64(40), report.PMTSections)
	require.Equal(t, int64(20), report.PMTNulled)

	pmts := readPMTs(t, out)
	require.Equal(t, []int{pfVideo1}, pmts[1])
	want := []int{pfVideo2}
	for pid := pfAudio2 + 16; pid <= audio2; pid++ {
		want = append(want, pid)
	}
	require.Equal(t, want, pmts[2])

	for i := 0; i < len(stream)/PacketSize; i++ {
		in, got := packetAt(stream, i), packetAt(out, i)
		switch pid := tsPID(in); {
		case slices.Contains(drop, pid):
			require.Equal(t, nullPID, tsPID(got), "packet %d", i)
		case pid == pfPMT1 || pid == pfPMT2:
			require.Contains(t, []int{pid, nullPID}, tsPID(got), "packet %d", i)
		default:
			require.Equal(t, in, got, "packet %d", i)
		}
	}
}

func TestFilterPidsKeepsPCR(t *testing.T) {
	stream := pidFilterStream(false)
	out, report, err := filterPids(t, stream, pfVideo1, pfVideo2)
	require.NoError(t, err)
	require.Len(t, out, len(stream))
	require.Equal(t, int64(40), report.PCROnly)
	require.Equal(t, int64(40), report.Nulled)
	for _, pid := range []int{pfVideo1, pfVideo2} {
		require.Equal(t, outputPCRs(stream, pid, 0), outputPCRs(out, pid, 0))
	}
	for i := 0; i < len(stream)/PacketSize; i++ {
		if p := packetAt(out, i); tsPID(p) == pfVideo1 || tsPID(p) == pfVideo2 {
			require.False(t, tsHasPayload(p), "packet %d", i)
			require.Equal(t, packetAt(stream, i)[pcrFieldOffset:pcrFieldOffset+pcrFieldSize],
				p[pcrFieldOffset:pcrFieldOffset+pcrFieldSize])
		}
	}
	require.Zero(t, continuityErrors(out))
	pmts := readPMTs(t, out)
	require.Equal(t, []int{pfAudio1}, pmts[1])
	require.Len(t, pmts[2], pfAudioCount)
}

// TestFilterPidsDuplicates: a PMT packet that is sent twice is still sent
// twice, as the rewritten packet.
func TestFilterPidsDuplicates(t *testing.T) {
	stream := pidFilterStream(true)
	out, report, err := filterPids(t, stream, pfAudio1)
	require.NoError(t, err)
	require.Zero(t, report.PMTNulled)
	// continuityErrors counts each repeat, as in the input.
	require.Equal(t, 20, continuityErrors(stream))
	require.Equal(t, 20, continuityErrors(out))
	var pmt1 [][]byte
	for i := 0; i < len(out)/PacketSize; i++ {
		if p := packetAt(out, i); tsPID(p) == pfPMT1 {
			pmt1 = append(pmt1, p)
		}
	}
	require.Len(t, pmt1, 40)
	for i := 0; i < len(pmt1); i += 2 {
		require.Equal(t, pmt1[i], pmt1[i+1])
	}
	require.Equal(t, []int{pfVideo1}, readPMTs(t, out)[1])
}

func TestFilterPidsRefuses(t *testing.T) {
	stream := pidFilterStream(false)
	_, _, err := filterPids(t, stream, 0)
	require.ErrorContains(t, err, "PAT is not allowed")
	_, _, err = filterPids(t, stream, pfPMT2)
	require.ErrorContains(t, err, "PMT is not allowed")
}

// TestFillSectionPacket: a section that would start in the last byte of a
// packet, where no pointer_field can point at it, starts in the next one.
func TestFillSectionPacket(t *testing.T) {
	data := bytes.Repeat([]byte{1}, 400)
	starts := []int{0, 2*maxPayload - 2}
	b := payloadPacket(0x100)
	pos := fillSectionPacket(b, data, 0, &starts)
	require.True(t, tsPUSI(b))
	require.Equal(t, byte(0), b[tsHeader])
	require.Equal(t, maxPayload-1, pos)
	pos = fillSectionPacket(b, data, pos, &starts)
	require.False(t, tsPUSI(b))
	require.Equal(t, 2*maxPayload-2, pos)
	require.Equal(t, byte(stuffByte), b[PacketSize-1])
	pos = fillSectionPacket(b, data, pos, &starts)
	require.True(t, tsPUSI(b))
	require.Equal(t, byte(0), b[tsHeader])
	require.Equal(t, len(data), pos)
	require.Equal(t, byte(stuffByte), b[PacketSize-1])
}
