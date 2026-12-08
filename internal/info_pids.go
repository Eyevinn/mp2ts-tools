package internal

import (
	"math"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// maxPCRStep is the longest time between two PCRs that follow each other: a
// longer one, or a step back, is a discontinuity. PCRs come at least every
// 100 ms (ITU-T H.222.0, 2.7.2).
const maxPCRStep = ts.PCRPerSecond

// spread follows the least, the sum and the greatest of a value.
type spread struct {
	n             int64
	min, max, sum int64
}

func (s *spread) add(v int64) {
	if s.n == 0 || v < s.min {
		s.min = v
	}
	if s.n == 0 || v > s.max {
		s.max = v
	}
	s.n++
	s.sum += v
}

// rangeMs returns the spread of a value in units of 1/unitsPerMs ms, or nil
// when there are no values.
func (s *spread) rangeOf(unitsPerMs float64) *Range {
	if s.n == 0 {
		return nil
	}
	ms := func(v float64) float64 { return round3(v / unitsPerMs) }
	return &Range{Min: ms(float64(s.min)), Avg: ms(float64(s.sum) / float64(s.n)), Max: ms(float64(s.max))}
}

const (
	pcrPerMs = ts.PCRPerSecond / 1000
	ptsPerMs = ts.PTSPerSecond / 1000
)

func (s *spread) rangeMs() *Range { return s.rangeOf(pcrPerMs) }

// pesArrival is a PES that started after the last PCR of its program.
type pesArrival struct {
	counter *pidCounter
	packet  int64
	dts     int64
}

// maxPendingPES bounds the PES that wait for the next PCR, for a stream whose
// PCR has stopped.
const maxPendingPES = 4096

// pcrTrack follows the PCRs of one PID.
type pcrTrack struct {
	count           int64
	last            int64 // 27 MHz, as carried
	lastPacket      int64
	intervals       spread
	discontinuities int
	// pending are the PES of the program that started since the last PCR.
	// The time of their first packet is known at the next one.
	pending []pesArrival
	// arrival compares the PCRs with their arrival times, for a source that
	// has them.
	arrival *arrivalFit
}

// timePending measures how long before its decoding time each pending PES
// started to arrive. The time of a packet between two PCRs is in proportion to
// its place between them, as the bitrate is taken to be constant there (ITU-T
// H.222.0, 2.4.2.2).
func (t *pcrTrack) timePending(step, packets int64) {
	for _, a := range t.pending {
		now := (t.last + (a.packet-t.lastPacket)*step/packets) % ts.PCRWrap
		a.counter.dtsMinusPCR.add(ts.SignedDiff(a.dts*300, now, ts.PCRWrap))
	}
}

// pidCounter counts the packets of one PID.
type pidCounter struct {
	pid              int
	packets          int64
	continuityErrors int64
	scrambled        int64
	// spanPackets are the packets in the time the bitrate is measured over,
	// and mark the packets at the last PCR that measures it.
	spanPackets int64
	mark        int64
	pcr         *pcrTrack
	// pcrPID is the PCR PID of the program that the PID is a PES stream of,
	// 0 for a PID that is not.
	pcrPID      int
	dtsMinusPCR spread
}

// pidStats counts packets by PID and measures time by the PCR.
type pidStats struct {
	counters [ts.NumPIDs]*pidCounter
	active   []*pidCounter // in the order the PIDs are first seen

	packets, nulls           int64
	transportErrors, corrupt int64

	// The transport bitrate is measured on the first PID that carries a PCR,
	// over the times between its PCRs that are not discontinuities.
	refPID      int
	spanTicks   int64
	spanPackets int64
	mark        int64

	limit        int64 // in spanTicks; 0 is none
	stop         func()
	limitReached bool
}

func newPIDStats(maxDuration time.Duration, stop func()) *pidStats {
	return &pidStats{refPID: -1, limit: int64(maxDuration.Seconds() * ts.PCRPerSecond), stop: stop}
}

func (s *pidStats) counter(pid int) *pidCounter {
	c := s.counters[pid]
	if c == nil {
		c = &pidCounter{pid: pid}
		s.counters[pid] = c
		s.active = append(s.active, c)
	}
	return c
}

// HandlePMT notes the PES streams of the program, to time them by its PCR.
func (s *pidStats) HandlePMT(pmt *ts.PMT) {
	for i := range pmt.Streams {
		es := &pmt.Streams[i]
		if !es.Class().Sections && pmt.PCRPID != ts.PIDNull {
			s.counter(es.PID).pcrPID = pmt.PCRPID
		}
	}
}

func (s *pidStats) HandlePacket(p *ts.Packet) {
	b := p.Data
	s.packets++
	switch {
	case ts.TransportError(b):
		// The PID of a packet with an error cannot be trusted.
		s.transportErrors++
		return
	case ts.Corrupt(b):
		s.corrupt++
		return
	}
	c := s.counter(p.PID)
	c.packets++
	if p.PID == ts.PIDNull {
		s.nulls++
		return
	}
	if p.ContinuityError {
		c.continuityErrors++
	}
	scrambled := ts.Scrambling(b) != 0
	if scrambled {
		c.scrambled++
	}
	if pcr, ok := ts.PCR(b); ok {
		s.addPCR(c, p, int64(pcr))
	}
	if c.pcrPID != 0 && ts.PUSI(b) && !scrambled {
		s.pesStart(c, p)
	}
}

func (s *pidStats) addPCR(c *pidCounter, p *ts.Packet, pcr int64) {
	t := c.pcr
	if t == nil {
		t = &pcrTrack{}
		c.pcr = t
	}
	if s.refPID < 0 {
		s.refPID = c.pid
	}
	step := ts.SignedDiff(pcr, t.last, ts.PCRWrap)
	follows := t.count > 0 && ts.AdaptationFlags(p.Data)&ts.AFDiscontinuity == 0 && step > 0 && step <= maxPCRStep
	switch {
	case follows:
		t.intervals.add(step)
		t.timePending(step, p.Index-t.lastPacket)
	case t.count > 0:
		t.discontinuities++
	}
	if !p.Arrival.IsZero() {
		if t.arrival == nil {
			t.arrival = &arrivalFit{}
		}
		t.arrival.add(p.Arrival, step, follows)
	}
	t.pending = t.pending[:0]
	t.count++
	t.last, t.lastPacket = pcr, p.Index
	if c.pid != s.refPID {
		return
	}
	for _, c := range s.active {
		if follows {
			c.spanPackets += c.packets - c.mark
		}
		c.mark = c.packets
	}
	if follows {
		s.spanTicks += step
		s.spanPackets += s.packets - s.mark
	}
	s.mark = s.packets
	if s.limit > 0 && s.spanTicks >= s.limit && !s.limitReached {
		s.limitReached = true
		s.stop()
	}
}

// pesStart notes a PES that starts, to measure at the next PCR how long before
// its decoding time it started to arrive.
func (s *pidStats) pesStart(c *pidCounter, p *ts.Packet) {
	clock := s.counters[c.pcrPID]
	if clock == nil || clock.pcr == nil || len(clock.pcr.pending) >= maxPendingPES {
		return
	}
	h, err := ts.ParsePESHeader(ts.Payload(p.Data))
	if err != nil || !h.HasPTS {
		return
	}
	clock.pcr.pending = append(clock.pcr.pending, pesArrival{counter: c, packet: p.Index, dts: h.DTS})
}

// bitrate returns the bitrate of a number of packets in the measured time.
func (s *pidStats) bitrate(spanPackets int64) int64 {
	if s.spanTicks == 0 {
		return 0
	}
	return int64(math.Round(float64(spanPackets) * ts.PacketSize * 8 * ts.PCRPerSecond / float64(s.spanTicks)))
}

func (s *pidStats) pcrInfo(pid int) *PCRInfo {
	c := s.counters[pid]
	if c == nil || c.pcr == nil {
		return nil
	}
	info := &PCRInfo{Count: c.pcr.count, IntervalMs: c.pcr.intervals.rangeMs(), Discontinuities: c.pcr.discontinuities}
	if c.pcr.arrival != nil {
		info.Arrival = c.pcr.arrival.info()
	}
	return info
}
