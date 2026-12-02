package ts

import (
	"bytes"
	"context"
	"io"
	"time"
)

// The handler interfaces. A value added to a Demuxer with Handle is called
// through each of them that it has, so a tool is built from the handlers of
// what it reads and nothing else.
type (
	// PacketHandler is called with every packet of the input, before what it
	// carries is handled.
	PacketHandler interface{ HandlePacket(p *Packet) }
	// PATHandler is called with the PAT when it is first seen and when it
	// changes.
	PATHandler interface{ HandlePAT(pat *PAT) }
	// PMTHandler is called with the PMT of a program when it is first seen
	// and when it changes.
	PMTHandler interface{ HandlePMT(pmt *PMT) }
	// SDTHandler is called with an SDT section when it is first seen and when
	// it changes.
	SDTHandler interface{ HandleSDT(sdt *SDT) }
	// SectionHandler is called with each section of the streams that carry
	// sections, such as SCTE 35.
	SectionHandler interface{ HandleSection(s *Section) }
	// PESHandler is called with each PES packet of the streams that carry
	// PES, when the PES ends: with its last byte when it gives its length,
	// else when the next PES of its PID starts. So PES packets of different
	// PIDs come in the order they end, not the order they start.
	PESHandler interface{ HandlePES(pes *PES) }
)

// Section is a section of a stream of a program.
type Section struct {
	PID int
	// Data is the whole section. It is valid until the handler returns.
	Data []byte
	// Packet is the index of the TS packet that the section ends in, and
	// Arrival that packet's arrival time, when the source has one.
	Packet  int64
	Arrival time.Time
	// Stream is the stream of the PMT that the PID belongs to.
	Stream *ElementaryStream
}

// DemuxStats counts what a Demuxer could not read.
type DemuxStats struct {
	// TableErrors are PAT, PMT and SDT sections with a wrong CRC_32 or a
	// structure that cannot be read.
	TableErrors int
	// UnreadablePES are payload units of PES streams, by PID, that do not start with
	// a PES header.
	UnreadablePES map[int]int
}

type pidRole uint8

const (
	roleNone pidRole = iota
	rolePAT
	rolePMT
	roleSDT
	roleSections
	rolePES
)

type pidState struct {
	role pidRole
	// Continuity of the PID's packets with payload.
	seen        bool
	lastCC      byte
	repeated    bool
	lastPayload []byte
	sections    SectionAssembler
	pes         pesAssembler
	stream      *ElementaryStream
}

// sectionKey tells the sections of the tables apart, to see when one changes.
type sectionKey struct {
	pid     int
	tableID byte
	id      uint16 // table_id_extension
	number  byte   // section_number
}

// Demuxer follows the PAT and the PMTs of a transport stream and hands what
// its packets carry to its handlers: tables, the sections and PES packets of
// the programs' streams, and the packets themselves.
type Demuxer struct {
	packetHandlers  []PacketHandler
	patHandlers     []PATHandler
	pmtHandlers     []PMTHandler
	sdtHandlers     []SDTHandler
	sectionHandlers []SectionHandler
	pesHandlers     []PESHandler

	pids   [NumPIDs]*pidState
	tables map[sectionKey][]byte
	// programs are the programs of the PAT, with whether their PMT is read.
	programs map[uint16]bool
	stopped  bool
	stats    DemuxStats
}

// NewDemuxer returns a Demuxer without handlers.
func NewDemuxer() *Demuxer {
	d := &Demuxer{tables: make(map[sectionKey][]byte), programs: make(map[uint16]bool)}
	d.pid(PIDPAT).role = rolePAT
	d.pid(PIDSDT).role = roleSDT
	return d
}

// Handle adds a handler: a value with one or more of the handler interfaces.
// Handlers are called in the order they are added.
func (d *Demuxer) Handle(h any) {
	if v, ok := h.(PacketHandler); ok {
		d.packetHandlers = append(d.packetHandlers, v)
	}
	if v, ok := h.(PATHandler); ok {
		d.patHandlers = append(d.patHandlers, v)
	}
	if v, ok := h.(PMTHandler); ok {
		d.pmtHandlers = append(d.pmtHandlers, v)
	}
	if v, ok := h.(SDTHandler); ok {
		d.sdtHandlers = append(d.sdtHandlers, v)
	}
	if v, ok := h.(SectionHandler); ok {
		d.sectionHandlers = append(d.sectionHandlers, v)
	}
	if v, ok := h.(PESHandler); ok {
		d.pesHandlers = append(d.pesHandlers, v)
	}
}

// Stop makes Run return after the packet being handled.
func (d *Demuxer) Stop() { d.stopped = true }

// Stats returns what could not be read so far.
func (d *Demuxer) Stats() DemuxStats {
	s := d.stats
	s.UnreadablePES = make(map[int]int)
	for pid, st := range d.pids {
		if st != nil && st.pes.unreadable > 0 {
			s.UnreadablePES[pid] = st.pes.unreadable
		}
	}
	return s
}

// Run feeds the packets of src to the handlers until the source ends, a
// handler calls Stop, or ctx is done. It then hands on the PES packets that
// were still open. It returns the error of the source or of ctx, and nil at
// the end of the source.
//
// An input seldom starts with its PAT and PMTs. Run reads ahead until it has
// them, at most maxReadAhead packets, and tells the table handlers. It then
// feeds the packets from the first one, so that the PES packets and sections
// before the tables are handled as those after them.
func (d *Demuxer) Run(ctx context.Context, src Source) error {
	const checkEvery = 1024
	var err error
	ahead := &readAhead{sections: make(map[int]*SectionAssembler)}
	for n := 0; !d.stopped; n++ {
		if n%checkEvery == 0 {
			if err = ctx.Err(); err != nil {
				break
			}
		}
		var p *Packet
		if p, err = src.Next(); err != nil {
			if err == io.EOF {
				err = nil
			}
			break
		}
		switch {
		case ahead == nil:
			d.Feed(p)
		case !d.learn(ahead, p):
			d.replay(ahead)
			ahead = nil
		}
	}
	if ahead != nil {
		d.replay(ahead)
	}
	d.Flush()
	return err
}

// maxReadAhead is the number of packets that Run reads to find the PAT and
// the PMTs before it gives up waiting for them: 7.5 MB.
var maxReadAhead = 40_000

// readAhead keeps the packets that are read before the tables are known.
type readAhead struct {
	data     []byte
	index    []int64
	arrival  []time.Time
	sections map[int]*SectionAssembler // of the PAT and the PMT PIDs
}

// learn keeps a packet for replay, reads it for the PAT and the PMTs, and
// reports whether more packets are to be read ahead.
func (d *Demuxer) learn(a *readAhead, p *Packet) bool {
	b := p.Data
	a.data = append(a.data, b...)
	a.index = append(a.index, p.Index)
	a.arrival = append(a.arrival, p.Arrival)
	pid := PID(b)
	st := d.pids[pid]
	if st != nil && (st.role == rolePAT || st.role == rolePMT) && !TransportError(b) && !Corrupt(b) &&
		Scrambling(b) == 0 {
		sections := a.sections[pid]
		if sections == nil {
			sections = &SectionAssembler{}
			a.sections[pid] = sections
		}
		if payload := Payload(b); payload != nil {
			role := st.role
			sections.Add(payload, PUSI(b), func(s []byte) { d.table(role, pid, s, false) })
		}
	}
	return !d.tablesRead() && len(a.index) < maxReadAhead
}

// tablesRead reports that the PAT and the PMT of each of its programs are read.
func (d *Demuxer) tablesRead() bool {
	for _, read := range d.programs {
		if !read {
			return false
		}
	}
	return len(d.programs) > 0
}

// replay feeds the packets that were read ahead.
func (d *Demuxer) replay(a *readAhead) {
	var p Packet
	for i := 0; i < len(a.index) && !d.stopped; i++ {
		p = Packet{Data: a.data[i*PacketSize : (i+1)*PacketSize], Index: a.index[i], Arrival: a.arrival[i]}
		d.Feed(&p)
	}
}

func (d *Demuxer) pid(pid int) *pidState {
	st := d.pids[pid]
	if st == nil {
		st = &pidState{}
		d.pids[pid] = st
	}
	return st
}

// Feed handles one packet. Run calls it for each packet of its source.
func (d *Demuxer) Feed(p *Packet) {
	b := p.Data
	p.PID = PID(b)
	p.ContinuityError, p.Duplicate = false, false
	readable := p.PID != PIDNull && !TransportError(b) && !Corrupt(b)
	var st *pidState
	var payload []byte
	if readable {
		st = d.pid(p.PID)
		if payload = Payload(b); payload != nil {
			d.checkContinuity(st, p, payload)
		}
	}
	for _, h := range d.packetHandlers {
		h.HandlePacket(p)
	}
	if payload == nil || p.Duplicate || st.role == roleNone {
		return
	}
	scrambled := Scrambling(b) != 0
	if st.role == rolePES {
		d.feedPES(st, p, payload, scrambled)
		return
	}
	if scrambled {
		return
	}
	if p.ContinuityError {
		st.sections.Reset()
	}
	st.sections.Add(payload, PUSI(b), func(s []byte) { d.section(st, p, s) })
}

// checkContinuity follows H.222.0, 2.4.3.3: the counter steps by one on each
// packet with payload, a packet may be sent twice in a row, and a
// discontinuity_indicator lets the counter start anew.
func (d *Demuxer) checkContinuity(st *pidState, p *Packet, payload []byte) {
	cc := CC(p.Data)
	restarted := AdaptationFlags(p.Data)&AFDiscontinuity != 0
	repeated := false
	if st.seen && !restarted && cc != (st.lastCC+1)&0x0f {
		repeated = cc == st.lastCC && !st.repeated && bytes.Equal(payload, st.lastPayload)
		p.Duplicate = repeated
		p.ContinuityError = !repeated
	}
	st.seen, st.lastCC, st.repeated = true, cc, repeated
	st.lastPayload = append(st.lastPayload[:0], payload...)
}

func (d *Demuxer) feedPES(st *pidState, p *Packet, payload []byte, scrambled bool) {
	a := &st.pes
	if scrambled {
		// A scrambled packet that starts a payload unit ends the PES before
		// it. One inside a PES leaves it unreadable.
		if PUSI(p.Data) {
			d.emitPES(st)
		}
		a.open = false
		return
	}
	if PUSI(p.Data) {
		d.emitPES(st)
		a.start(p, payload)
	} else {
		if p.ContinuityError && a.open {
			a.pes.Damaged = true
		}
		a.add(payload)
	}
	if a.complete() {
		d.emitPES(st)
	}
}

func (d *Demuxer) emitPES(st *pidState) {
	pes := st.pes.finish()
	if pes == nil {
		return
	}
	pes.Stream = st.stream
	for _, h := range d.pesHandlers {
		h.HandlePES(pes)
	}
}

// Flush hands on the PES packets that are still open, as at the end of the
// input, where no next PES ends them.
func (d *Demuxer) Flush() {
	for _, st := range d.pids {
		if st != nil && st.role == rolePES {
			d.emitPES(st)
		}
	}
}

// changed reports a section of a table that differs from the one before it
// with the same identity, and keeps it.
func (d *Demuxer) changed(pid int, s []byte) bool {
	key := sectionKey{pid: pid, tableID: s[0], id: uint16(be16(s[3:])), number: s[6]}
	if bytes.Equal(d.tables[key], s) {
		return false
	}
	d.tables[key] = append([]byte(nil), s...)
	return true
}

func (d *Demuxer) section(st *pidState, p *Packet, s []byte) {
	if st.role != roleSections {
		d.table(st.role, p.PID, s, true)
		return
	}
	sec := Section{PID: p.PID, Data: s, Packet: p.Index, Arrival: p.Arrival, Stream: st.stream}
	for _, h := range d.sectionHandlers {
		h.HandleSection(&sec)
	}
}

// table handles a section of the PAT, of a PMT or of the SDT, by the role of
// its PID: when it is new or has changed, it tells the handlers. count says
// whether a damaged section is counted, which it is not when reading ahead,
// as the section comes again.
func (d *Demuxer) table(role pidRole, pid int, s []byte, count bool) {
	failed := func() {
		if count {
			d.stats.TableErrors++
		}
	}
	// current reports a section that applies now. One for later use
	// (current_next_indicator 0) is skipped without counting.
	current := func() bool {
		if len(s) < longSection || !SectionSyntax(s) || CRC32(s) != 0 {
			failed()
			return false
		}
		return s[5]&0x01 != 0
	}
	switch role {
	case rolePAT:
		if s[0] != TableIDPAT || !current() || !d.changed(pid, s) {
			return
		}
		pat, err := ParsePAT(s)
		if err != nil {
			failed()
			return
		}
		for _, prog := range pat.Programs {
			if pst := d.pid(prog.PMTPID); pst.role == roleNone {
				pst.role = rolePMT
			}
			if _, known := d.programs[prog.Number]; !known {
				d.programs[prog.Number] = false
			}
		}
		for _, h := range d.patHandlers {
			h.HandlePAT(pat)
		}
	case rolePMT:
		if s[0] != TableIDPMT || !current() || !d.changed(pid, s) {
			return
		}
		pmt, err := ParsePMT(s)
		if err != nil {
			failed()
			return
		}
		pmt.PID = pid
		d.programs[pmt.ProgramNumber] = true
		for i := range pmt.Streams {
			es := &pmt.Streams[i]
			est := d.pid(es.PID)
			switch {
			case est.role != roleNone && est.role != roleSections && est.role != rolePES:
				continue // a PID of the tables
			case es.Class().Sections:
				est.role = roleSections
			default:
				est.role = rolePES
			}
			est.stream = es
		}
		for _, h := range d.pmtHandlers {
			h.HandlePMT(pmt)
		}
	case roleSDT:
		if (s[0] != TableIDSDTActual && s[0] != TableIDSDTOther) || !current() || !d.changed(pid, s) {
			return
		}
		sdt, err := ParseSDT(s)
		if err != nil {
			failed()
			return
		}
		for _, h := range d.sdtHandlers {
			h.HandleSDT(sdt)
		}
	}
}
