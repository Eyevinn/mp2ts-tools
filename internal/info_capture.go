package internal

import (
	"math"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// CaptureInfo describes the capture file that the transport stream was read
// from, and the UDP flow in it that carries the stream.
type CaptureInfo struct {
	// Format is pcap or pcapng.
	Format string `json:"format"`
	// Source and Destination are the addresses and ports of the flow.
	Source      string `json:"source"`
	Destination string `json:"destination"`
	// Datagrams counts the UDP datagrams of the flow.
	Datagrams int64 `json:"datagrams"`
	// FirstArrival is when the first datagram was captured, DurationMs the
	// time from it to the last one, and Bitrate that of the TS in that time.
	FirstArrival time.Time `json:"firstArrival"`
	DurationMs   float64   `json:"durationMs"`
	Bitrate      int64     `json:"bitrate,omitzero"`
	// InterArrivalMs is the time from one datagram to the next.
	InterArrivalMs *Range   `json:"interArrivalMs,omitzero"`
	RTP            *RTPInfo `json:"rtp,omitzero"`
	// Fragments counts the datagrams of the capture that were sent in parts,
	// and CutDatagrams the ones that were not captured in full. They are not
	// read, whatever flow they belong to.
	Fragments    int64 `json:"fragments,omitzero"`
	CutDatagrams int64 `json:"cutDatagrams,omitzero"`
	// OtherFlows are the UDP flows of the capture that were not read.
	OtherFlows []FlowInfo `json:"otherFlows,omitempty"`
}

// RTPInfo describes the RTP headers of a flow.
type RTPInfo struct {
	PayloadType uint8  `json:"payloadType"`
	SSRC        uint32 `json:"ssrc"`
	// LostDatagrams are missing by the sequence numbers, and OutOfOrder came
	// with a sequence number that is not after the one before.
	LostDatagrams int64 `json:"lostDatagrams"`
	OutOfOrder    int64 `json:"outOfOrder,omitzero"`
	// NoHeader counts the datagrams without an RTP header, which are left out.
	NoHeader int64 `json:"noHeader,omitzero"`
}

// FlowInfo is a UDP flow of a capture.
type FlowInfo struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Datagrams   int64  `json:"datagrams"`
	Bytes       int64  `json:"bytes"`
	// TS: the flow carries a transport stream, and RTP: with RTP headers.
	TS  bool `json:"ts"`
	RTP bool `json:"rtp,omitzero"`
}

// PCRArrivalInfo compares the PCR of a program with the times its packets
// were captured. The times that the PCRs are due are those of a steady clock
// fitted to all of them, by least squares.
type PCRArrivalInfo struct {
	// MaxEarlyMs and MaxLateMs are how long before and after it is due a
	// packet with a PCR arrives at most.
	MaxEarlyMs float64 `json:"maxEarlyMs"`
	MaxLateMs  float64 `json:"maxLateMs"`
	// ClockOffsetPPM is how much faster than the clock of the capture the
	// PCR runs, in parts per million, and negative when it is slower. It is
	// given for PCRs over at least minClockSpan, as the jitter hides it in
	// less.
	ClockOffsetPPM *float64 `json:"clockOffsetPpm,omitzero"`
}

// minClockSpan is the shortest time of PCRs that a clock offset is given for.
const minClockSpan = 10 * time.Second

func durationMs(d time.Duration) float64 { return round3(float64(d) / float64(time.Millisecond)) }

// captureInfo describes the capture of a source that reads one.
func captureInfo(st pcap.Stats) (*CaptureInfo, []string) {
	c := &CaptureInfo{Format: st.Format, Fragments: st.Fragments, CutDatagrams: st.CutDatagrams, Bitrate: st.Bitrate}
	var warnings []string
	for i, f := range st.Flows {
		if i != st.Read {
			c.OtherFlows = append(c.OtherFlows, FlowInfo{Source: f.Src.String(), Destination: f.Dst.String(),
				Datagrams: f.Datagrams, Bytes: f.Bytes, TS: f.TS, RTP: f.RTP})
			continue
		}
		c.Source, c.Destination, c.Datagrams = f.Src.String(), f.Dst.String(), f.Datagrams
		// The time is written as UTC, to not depend on where the file is read.
		c.FirstArrival, c.DurationMs = f.First.UTC(), durationMs(f.Last.Sub(f.First))
	}
	if ia := st.InterArrival; ia.Count > 0 {
		c.InterArrivalMs = &Range{Min: durationMs(ia.Min), Avg: durationMs(ia.Avg), Max: durationMs(ia.Max)}
	}
	if r := st.RTP; r != nil {
		c.RTP = &RTPInfo{PayloadType: r.PayloadType, SSRC: r.SSRC, LostDatagrams: r.Lost, OutOfOrder: r.OutOfOrder,
			NoHeader: r.NoHeader}
		if r.Lost > 0 {
			warnings = append(warnings, count(r.Lost, "datagram")+" missing by the RTP sequence numbers")
		}
		if r.OutOfOrder > 0 {
			warnings = append(warnings, count(r.OutOfOrder, "datagram")+" out of order or repeated by the RTP "+
				"sequence numbers")
		}
	}
	if st.CutDatagrams > 0 {
		warnings = append(warnings, count(st.CutDatagrams, "datagram")+" of the capture not captured in full, and "+
			"not read")
	}
	if st.Fragments > 0 {
		warnings = append(warnings, count(st.Fragments, "IP fragment")+" of the capture not read")
	}
	if st.CutShort {
		warnings = append(warnings, "the capture file ends inside a packet")
	}
	return c, warnings
}

// point is a PCR: when it arrived, and how long after it was due by the PCR
// itself, both in seconds from the first one.
type point struct{ x, y float64 }

// turn is positive when c lies to the left of the line from a to b, which is
// above it as x grows.
func turn(a, b, c point) float64 { return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x) }

// arrivalFit follows how the arrival times of the PCRs of a PID differ from
// the PCRs. It keeps the sums that a line of least squares is found from, and
// the points that can lie furthest from any line: the upper and the lower
// convex hull, which are few when the points scatter about a line.
type arrivalFit struct {
	n int64
	// first is when the first PCR arrived, prev the PCR before this one,
	// and last the latest of them all.
	first, prev, last time.Time
	ticks             int64 // PCR time since the first PCR, in 27 MHz units
	sx, sy, sxx, sxy  float64
	upper, lower      []point
}

// add takes a PCR that arrived at a time, a number of 27 MHz ticks after the
// PCR before it. A PCR that does not follow the one before is taken to come
// when it was due.
func (f *arrivalFit) add(arrival time.Time, step int64, follows bool) {
	switch {
	case f.n == 0 && f.prev.IsZero():
		f.first, f.last = arrival, arrival
	case follows:
		f.ticks += step
	default:
		f.ticks += int64(arrival.Sub(f.prev).Seconds() * ts.PCRPerSecond)
	}
	f.prev = arrival
	if arrival.Before(f.last) {
		return // a time that goes back is a fault of the capture
	}
	f.last = arrival
	p := point{x: arrival.Sub(f.first).Seconds()}
	p.y = p.x - float64(f.ticks)/ts.PCRPerSecond
	f.n++
	f.sx, f.sy, f.sxx, f.sxy = f.sx+p.x, f.sy+p.y, f.sxx+p.x*p.x, f.sxy+p.x*p.y
	f.upper = addToHull(f.upper, p, 1)
	f.lower = addToHull(f.lower, p, -1)
}

// addToHull adds a point, with an x that is not less than the last one, to
// an upper (side 1) or a lower (side -1) convex hull.
func addToHull(hull []point, p point, side float64) []point {
	if n := len(hull); n > 0 && hull[n-1].x == p.x {
		// Of two points at one time, the outer one is on the hull.
		if (p.y-hull[n-1].y)*side <= 0 {
			return hull
		}
		hull = hull[:n-1]
	}
	for len(hull) >= 2 && turn(hull[len(hull)-2], hull[len(hull)-1], p)*side >= 0 {
		hull = hull[:len(hull)-1]
	}
	return append(hull, p)
}

// info returns the jitter and the clock offset, or nil when there are too
// few PCRs with arrival times to tell.
func (f *arrivalFit) info() *PCRArrivalInfo {
	n := float64(f.n)
	spread := n*f.sxx - f.sx*f.sx
	if f.n < 3 || spread <= 0 {
		return nil
	}
	slope := (n*f.sxy - f.sx*f.sy) / spread
	offset := (f.sy - slope*f.sx) / n
	late, early := math.Inf(-1), math.Inf(-1)
	for _, p := range f.upper {
		late = max(late, p.y-offset-slope*p.x)
	}
	for _, p := range f.lower {
		early = max(early, offset+slope*p.x-p.y)
	}
	info := &PCRArrivalInfo{MaxEarlyMs: round3(max(early, 0) * 1000), MaxLateMs: round3(max(late, 0) * 1000)}
	if f.last.Sub(f.first) >= minClockSpan {
		// The points lag more with time when the PCR runs slower than the
		// clock of the capture.
		info.ClockOffsetPPM = new(math.Round(-slope*1e7) / 10)
	}
	return info
}
