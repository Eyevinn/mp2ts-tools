package internal

import (
	"context"
	"encoding/binary"
	"io"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// TimeshiftReport counts what mp2ts-timeshift changed.
type TimeshiftReport struct {
	Packets int64
	// PCRs counts the PCR and OPCR fields, Timestamps the PTS and DTS
	// fields, and SCTE35 the splice_info_sections whose pts_adjustment was
	// moved.
	PCRs       int64
	Timestamps int64
	SCTE35     int64
}

// Timeshift copies the transport stream of src to w with every PCR, OPCR,
// PTS and DTS moved by offset, in 90 kHz units, and wrapped as the fields
// wrap. The splice times of SCTE 35 sections are moved by their
// pts_adjustment, with the CRC_32 written anew. Nothing else in the packets
// changes.
func Timeshift(ctx context.Context, src ts.Source, w io.Writer, offset int64) (TimeshiftReport, error) {
	t := &timeshifter{w: w, offset: offset, cues: make(map[int]*cuePID)}
	d := ts.NewDemuxer()
	t.demux = d
	d.Handle(t)
	err := d.Run(ctx, src)
	t.flush()
	if t.err != nil {
		return t.report, t.err
	}
	return t.report, err
}

// timeshifter is the handler of mp2ts-timeshift. While an SCTE 35 section is
// read, the packets are held, so that the packets that carry the section can
// be patched when it is complete.
type timeshifter struct {
	w      io.Writer
	demux  *ts.Demuxer
	offset int64
	cues   map[int]*cuePID // the SCTE 35 PIDs, from the PMTs
	held   []byte
	// repeats are packets in held that repeat another one in held, to be
	// made equal to it when it is patched.
	repeats []repeat
	report  TimeshiftReport
	err     error
}

// cuePID reads the sections of an SCTE 35 PID. The positions of their bytes
// are offsets in held.
type cuePID struct {
	sections sectionAssembler
	// last is the PID's last packet as written, or held at lastHeld, for a
	// packet that repeats it.
	last     [ts.PacketSize]byte
	lastHeld int
}

type repeat struct{ at, of int }

// maxHeld gives up an SCTE 35 section that is not complete when this many
// bytes of packets are held. A section of the longest length takes 23
// packets of its PID.
const maxHeld = 50_000 * ts.PacketSize

func (t *timeshifter) HandlePMT(pmt *ts.PMT) {
	for i := range pmt.Streams {
		es := &pmt.Streams[i]
		if es.Class().Codec == ts.CodecSCTE35 && t.cues[es.PID] == nil {
			t.cues[es.PID] = &cuePID{lastHeld: -1}
		}
	}
}

func (t *timeshifter) HandlePacket(p *ts.Packet) {
	if t.err != nil {
		return
	}
	t.report.Packets++
	var pkt [ts.PacketSize]byte
	b := pkt[:]
	copy(b, p.Data)
	readable := p.PID != ts.PIDNull && !ts.TransportError(b) && !ts.Corrupt(b)
	if readable {
		shiftPacket(b, t.offset, &t.report)
	}
	cue := t.cues[p.PID]
	if cue == nil || !readable || ts.Scrambling(b) != 0 || !ts.HasPayload(b) {
		t.write(b)
		return
	}
	at := len(t.held)
	t.held = append(t.held, b...)
	switch {
	case p.Duplicate && cue.lastHeld >= 0:
		t.repeats = append(t.repeats, repeat{at: at, of: cue.lastHeld})
	case p.Duplicate:
		off := tsPayloadOffset(b)
		copy(t.held[at+off:at+ts.PacketSize], cue.last[off:])
	default:
		if p.ContinuityError {
			cue.sections.cur, cue.sections.curPos = nil, nil
		}
		cue.sections.add(t.held[at:at+ts.PacketSize], at)
	}
	cue.lastHeld = at
	t.release()
}

// write writes a packet, or holds it while an SCTE 35 section is read.
func (t *timeshifter) write(b []byte) {
	if len(t.held) > 0 {
		t.held = append(t.held, b...)
		t.release()
		return
	}
	if _, err := t.w.Write(b); err != nil {
		t.fail(err)
	}
}

// release patches and writes the held packets when no SCTE 35 section is
// being read. A section that is not complete after maxHeld is given up.
func (t *timeshifter) release() {
	open := false
	for _, cue := range t.cues {
		if cue.sections.cur != nil {
			if len(t.held) < maxHeld {
				open = true
			} else {
				cue.sections.cur, cue.sections.curPos = nil, nil
			}
		}
	}
	if !open {
		t.flush()
	}
}

// flush patches the complete sections into the held packets and writes them.
func (t *timeshifter) flush() {
	for _, cue := range t.cues {
		for _, s := range cue.sections.sections {
			if t.shiftCue(s.Data) {
				for j, v := range s.Data {
					t.held[s.Pos[j]] = v
				}
			}
		}
		cue.sections.sections = cue.sections.sections[:0]
	}
	// A repeat has the bytes of the packet it repeats, but for a PCR.
	for _, r := range t.repeats {
		off := tsPayloadOffset(t.held[r.at : r.at+ts.PacketSize])
		copy(t.held[r.at+off:r.at+ts.PacketSize], t.held[r.of+off:r.of+ts.PacketSize])
	}
	t.repeats = t.repeats[:0]
	for _, cue := range t.cues {
		if cue.lastHeld >= 0 {
			copy(cue.last[:], t.held[cue.lastHeld:])
			cue.lastHeld = -1
		}
	}
	if len(t.held) > 0 && t.err == nil {
		if _, err := t.w.Write(t.held); err != nil {
			t.fail(err)
		}
	}
	t.held = t.held[:0]
}

func (t *timeshifter) fail(err error) {
	if t.err == nil {
		t.err = err
	}
	t.demux.Stop()
}

// shiftCue adds the offset to the pts_adjustment of a splice_info_section,
// which moves all its splice times, and writes its CRC_32 anew. A section
// that is not one, or whose CRC_32 is wrong, is left as it is.
func (t *timeshifter) shiftCue(s []byte) bool {
	if len(s) < 18 || s[0] != scte35TableID || ts.CRC32(s) != 0 {
		return false
	}
	adj := uint64(s[4]&1)<<32 | uint64(binary.BigEndian.Uint32(s[5:9]))
	adj = wrapAdd(adj, t.offset, ptsWrapU)
	s[4] = s[4]&0xfe | byte(adj>>32)
	binary.BigEndian.PutUint32(s[5:9], uint32(adj))
	binary.BigEndian.PutUint32(s[len(s)-4:], ts.CRC32(s[:len(s)-4]))
	t.report.SCTE35++
	return true
}

// shiftPacket moves the clock references and timestamps of one packet.
func shiftPacket(b []byte, offset int64, report *TimeshiftReport) {
	if tsCarriesPCR(b) {
		f := b[pcrFieldOffset : pcrFieldOffset+pcrFieldSize]
		writePCR(f, wrapAdd(readPCR(f), offset*pcrPerTick, pcrWrapU))
		report.PCRs++
	}
	if off, ok := tsOPCROffset(b); ok {
		f := b[off : off+pcrFieldSize]
		writePCR(f, wrapAdd(readPCR(f), offset*pcrPerTick, pcrWrapU))
		report.PCRs++
	}
	h, ok := findPESHeader(b)
	if !ok {
		return
	}
	for _, at := range []int{h.pts, h.dts} {
		if at >= 0 {
			f := b[at : at+5]
			writeTimestamp(f, wrapAdd(readTimestamp(f), offset, ptsWrapU))
			report.Timestamps++
		}
	}
}
