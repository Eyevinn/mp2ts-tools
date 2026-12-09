package internal

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// PidFilterReport counts what mp2ts-pidfilter did. The output has as many
// packets as the input, each where it was, so the PCRs keep their timing.
type PidFilterReport struct {
	// Dropped are the PIDs that were asked to be dropped.
	Dropped []int `json:"dropped"`
	// Packets is the number of packets read and written.
	Packets int64 `json:"packets"`
	// Nulled counts the packets of the dropped PIDs that became null
	// packets, and PCROnly those that kept only their adaptation field,
	// because they carry a PCR.
	Nulled  int64 `json:"nulled"`
	PCROnly int64 `json:"pcrOnly,omitzero"`
	// PMTSections counts the PMT sections that listed a dropped PID and were
	// written without it. PMTNulled counts the packets that such a shorter
	// section no longer needed: null packets, or adaptation-field-only
	// packets when they carry a PCR.
	PMTSections int64 `json:"pmtSections"`
	PMTNulled   int64 `json:"pmtNulled,omitzero"`
}

// FilterPids copies the transport stream of src to w without the PIDs to
// drop. Their packets become null packets, or adaptation-field-only packets
// that keep the PCR, and the PMTs that list them are rewritten without them,
// in the packets that carried them. It writes a record for each stream of the
// programs, and at the end a PidFilterReport, to out.
func FilterPids(ctx context.Context, src ts.Source, w io.Writer, out *RecordWriter, pidsToDrop []int) error {
	if slices.Contains(pidsToDrop, ts.PIDPAT) {
		return fmt.Errorf("filtering out PAT is not allowed")
	}
	f := &pidFilter{
		w:      w,
		drop:   make(map[int]bool),
		pcrCC:  make(map[int]byte),
		pmts:   make(map[int]*pmtRewriter),
		report: PidFilterReport{Dropped: append([]int{}, pidsToDrop...)},
	}
	for _, pid := range pidsToDrop {
		f.drop[pid] = true
	}
	d := ts.NewDemuxer()
	f.demux = d
	d.Handle(f)
	d.Handle(newStreamLister(out))
	err := d.Run(ctx, src)
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	f.finish()
	if f.err != nil {
		return f.err
	}
	out.Write(f.report)
	return out.Err()
}

// pidFilter is the handler of mp2ts-pidfilter. Packets are written in order;
// while a PMT section is read, they are held, so that the packets that carry
// the section can be rewritten when it is complete.
type pidFilter struct {
	w     io.Writer
	demux *ts.Demuxer
	drop  map[int]bool
	// pcrCC is the continuity counter of the adaptation-field-only packets
	// that a dropped PID keeps for its PCR: a packet without payload does
	// not step it.
	pcrCC map[int]byte
	pmts  map[int]*pmtRewriter // by PMT PID, from the PAT
	// held are the packets that wait for a PMT section, and open the number of
	// PMT PIDs that are reading one.
	held   [][ts.PacketSize]byte
	open   int
	report PidFilterReport
	err    error
}

// pmtRewriter rewrites the PMT sections of one PID. A run is the packets
// from the start of a section to the end of the last section that ends in
// them, as most often one packet.
type pmtRewriter struct {
	pid      int
	sections ts.SectionAssembler
	inRun    bool
	slots    []int    // the run's packets, as indexes into held
	out      [][]byte // the run's sections, rewritten
	changed  bool
	// removed counts the packets with payload that the output leaves out.
	// The packets after them get their continuity counter less it, so the
	// counters keep the source's own pattern.
	removed byte
	// last is the PID's last packet as written, for a duplicate of it.
	last    [ts.PacketSize]byte
	hasLast bool
}

func (f *pidFilter) HandlePAT(pat *ts.PAT) {
	for _, prog := range pat.Programs {
		if f.drop[prog.PMTPID] {
			f.fail(fmt.Errorf("filtering out PMT is not allowed: PID %d carries the PMT of program %d",
				prog.PMTPID, prog.Number))
			return
		}
		if f.pmts[prog.PMTPID] == nil {
			f.pmts[prog.PMTPID] = &pmtRewriter{pid: prog.PMTPID}
		}
	}
}

func (f *pidFilter) fail(err error) {
	if f.err == nil {
		f.err = err
	}
	f.demux.Stop()
}

func (f *pidFilter) HandlePacket(p *ts.Packet) {
	if f.err != nil {
		return
	}
	f.report.Packets++
	var b [ts.PacketSize]byte
	copy(b[:], p.Data)
	switch rw := f.pmts[p.PID]; {
	case p.PID == ts.PIDNull:
		f.write(b)
	case f.drop[p.PID]:
		if tsCarriesPCR(b[:]) {
			f.report.PCROnly++
			cc, seen := f.pcrCC[p.PID]
			if !seen {
				cc = ts.CC(b[:])
				f.pcrCC[p.PID] = cc
			}
			b[3] = b[3]&0xf0 | cc
		} else {
			f.report.Nulled++
		}
		stripPayload(b[:])
		f.write(b)
	case rw != nil:
		f.pmtPacket(rw, p, b)
	default:
		f.write(b)
	}
}

// write writes a packet, or holds it while a PMT section is read.
func (f *pidFilter) write(b [ts.PacketSize]byte) int {
	if f.open > 0 {
		f.held = append(f.held, b)
		return len(f.held) - 1
	}
	f.flush()
	if _, err := f.w.Write(b[:]); err != nil {
		f.fail(err)
	}
	return -1
}

// flush writes the held packets when no PMT section is being read.
func (f *pidFilter) flush() {
	if f.open > 0 || len(f.held) == 0 {
		return
	}
	for i := range f.held {
		if _, err := f.w.Write(f.held[i][:]); err != nil {
			f.fail(err)
			break
		}
	}
	f.held = f.held[:0]
}

// maxRunPackets ends a PMT run that never completes: a section has at most
// 1024 bytes, which take 6 packets.
const maxRunPackets = 8

func (f *pidFilter) pmtPacket(rw *pmtRewriter, p *ts.Packet, b [ts.PacketSize]byte) {
	data := b[:]
	payload := ts.Payload(data)
	unreadable := ts.TransportError(data) || ts.Corrupt(data) || ts.Scrambling(data) != 0
	if p.ContinuityError || unreadable {
		f.abandon(rw)
		rw.sections.Reset()
	}
	switch {
	case unreadable || payload == nil:
		if !ts.TransportError(data) {
			rw.shiftCC(data)
		}
		rw.last, rw.hasLast = b, true
		f.write(b)
		return
	case p.Duplicate:
		f.duplicate(rw, b)
		return
	}
	if !rw.inRun {
		rw.inRun = true
		f.open++
	}
	rw.slots = append(rw.slots, f.write(b))
	rw.sections.Add(payload, ts.PUSI(data), func(s []byte) {
		out, changed := f.rewritePMT(s)
		rw.out = append(rw.out, out)
		rw.changed = rw.changed || changed
	})
	switch {
	case !rw.sections.Pending():
		f.endRun(rw)
	case len(rw.slots) > maxRunPackets:
		f.abandon(rw)
		rw.sections.Reset()
	}
	f.flush()
}

// shiftCC gives a packet that is written its continuity counter less the
// packets left out before it.
func (rw *pmtRewriter) shiftCC(b []byte) {
	b[3] = b[3]&0xf0 | (ts.CC(b)-rw.removed)&0x0f
}

// leaveOut turns a packet of the PID that is not needed into a null packet,
// or an adaptation-field-only packet when it carries a PCR, which keeps the
// counter of the packet before it.
func (f *pidFilter) leaveOut(rw *pmtRewriter, b []byte) {
	stripPayload(b)
	f.report.PMTNulled++
	rw.removed++
	if ts.PID(b) == rw.pid {
		rw.shiftCC(b)
	}
}

// duplicate writes a packet that repeats the one before it, as the repeat of
// that packet as it was written. The repeat of a packet that was left out,
// or of one whose section is still read, is left out too.
func (f *pidFilter) duplicate(rw *pmtRewriter, b [ts.PacketSize]byte) {
	data, last := b[:], rw.last[:]
	off := tsPayloadOffset(data)
	if rw.inRun || !rw.hasLast || ts.PID(last) != rw.pid || !ts.HasPayload(last) || tsPayloadOffset(last) != off {
		stripPayload(data)
		f.report.PMTNulled++
	} else {
		// A repeat keeps its own adaptation field, as its PCR.
		data[1], data[3] = last[1], last[3]
		copy(data[off:], last[off:])
	}
	f.write(b)
}

// rewritePMT returns the section without the streams of the dropped PIDs,
// and whether it left any out. Other sections, and PMT sections that cannot
// be read, are returned as they are.
func (f *pidFilter) rewritePMT(s []byte) ([]byte, bool) {
	out := append([]byte(nil), s...)
	if s[0] != ts.TableIDPMT || len(s) < 16 || !ts.SectionSyntax(s) || ts.CRC32(s) != 0 {
		return out, false
	}
	end := len(s) - 4
	pos := 12 + int(binary.BigEndian.Uint16(s[10:])&0x0fff)
	if pos > end {
		return out, false
	}
	out = out[:pos]
	changed := false
	for pos+5 <= end {
		next := pos + 5 + int(binary.BigEndian.Uint16(s[pos+3:])&0x0fff)
		if next > end {
			return append([]byte(nil), s...), false
		}
		if f.drop[int(binary.BigEndian.Uint16(s[pos+1:])&0x1fff)] {
			changed = true
		} else {
			out = append(out, s[pos:next]...)
		}
		pos = next
	}
	if !changed {
		return append([]byte(nil), s...), false
	}
	f.report.PMTSections++
	length := len(out) + 4 - 3
	out[1] = out[1]&0xf0 | byte(length>>8)
	out[2] = byte(length)
	return binary.BigEndian.AppendUint32(out, ts.CRC32(out)), true
}

// endRun writes the run's sections into its packets, when one was rewritten.
// The packets that a shorter section does not need are left out.
func (f *pidFilter) endRun(rw *pmtRewriter) {
	if rw.changed {
		var data []byte
		var starts []int
		for _, s := range rw.out {
			starts = append(starts, len(data))
			data = append(data, s...)
		}
		pos := 0
		for _, i := range rw.slots {
			if pos == len(data) {
				f.leaveOut(rw, f.held[i][:])
				continue
			}
			pos = fillSectionPacket(f.held[i][:], data, pos, &starts)
			rw.shiftCC(f.held[i][:])
		}
		if pos < len(data) {
			f.fail(fmt.Errorf("the PMT of PID %d does not fit in its packets when rewritten", rw.pid))
		}
	} else {
		for _, i := range rw.slots {
			rw.shiftCC(f.held[i][:])
		}
	}
	f.closeRun(rw)
}

// abandon ends a run whose section will not be complete: its packets are
// left out.
func (f *pidFilter) abandon(rw *pmtRewriter) {
	if !rw.inRun {
		return
	}
	for _, i := range rw.slots {
		f.leaveOut(rw, f.held[i][:])
	}
	f.closeRun(rw)
}

func (f *pidFilter) closeRun(rw *pmtRewriter) {
	if n := len(rw.slots); n > 0 {
		rw.last, rw.hasLast = f.held[rw.slots[n-1]], true
	}
	rw.inRun, rw.slots, rw.out, rw.changed = false, rw.slots[:0], rw.out[:0], false
	f.open--
}

// finish ends the runs that are open at the end of the input, and writes the
// held packets.
func (f *pidFilter) finish() {
	for _, rw := range f.pmts {
		f.abandon(rw)
	}
	f.flush()
}

// fillSectionPacket writes section data from pos into the payload of the
// packet b, after its adaptation field, which it keeps. A packet in which a
// section starts gets payload_unit_start_indicator and a pointer_field. The
// rest of the payload is stuffing. It returns where the data continues.
func fillSectionPacket(b, data []byte, pos int, starts *[]int) int {
	off := tsPayloadOffset(b)
	for len(*starts) > 0 && (*starts)[0] < pos {
		*starts = (*starts)[1:]
	}
	room := PacketSize - off
	next := len(data) // where the next section starts
	if len(*starts) > 0 {
		next = (*starts)[0]
	}
	b[1] &^= pusiBit
	p, end := off, PacketSize
	switch {
	case next-pos < room-1:
		b[1] |= pusiBit
		b[p] = byte(next - pos)
		p++
	case next-pos < room:
		// The section would start in the last byte, with no pointer_field
		// to point at it: it starts in the next packet.
		end = off + next - pos
	}
	n := copy(b[p:end], data[pos:])
	for i := p + n; i < PacketSize; i++ {
		b[i] = stuffByte
	}
	return pos + n
}
