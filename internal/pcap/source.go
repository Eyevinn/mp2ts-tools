package pcap

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// Filter says which flow of a capture to read, by where it is sent: an
// address, a port, or both. The zero Filter is the first flow that carries TS.
type Filter struct {
	// Addr is the destination address, or the zero Addr for any.
	Addr netip.Addr
	// Port is the destination port, or 0 for any.
	Port uint16
}

// ParseFilter reads a filter written as address:port, as an address, or as a
// port with or without a colon before it. An IPv6 address with a port is in
// brackets. The empty string gives the zero Filter.
func ParseFilter(s string) (Filter, error) {
	if s == "" {
		return Filter{}, nil
	}
	if port, err := strconv.ParseUint(strings.TrimPrefix(s, ":"), 10, 16); err == nil && port > 0 {
		return Filter{Port: uint16(port)}, nil
	}
	if ap, err := netip.ParseAddrPort(s); err == nil && ap.Port() > 0 {
		return Filter{Addr: ap.Addr().Unmap(), Port: ap.Port()}, nil
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return Filter{Addr: addr.Unmap()}, nil
	}
	return Filter{}, fmt.Errorf("%q is not an address:port, an address or a port", s)
}

// IsZero reports that the filter names no flow.
func (f Filter) IsZero() bool { return f == Filter{} }

func (f Filter) String() string {
	switch {
	case f.Port == 0:
		return f.Addr.String()
	case !f.Addr.IsValid():
		return "port " + strconv.Itoa(int(f.Port))
	}
	return netip.AddrPortFrom(f.Addr, f.Port).String()
}

func (f Filter) matches(dst netip.AddrPort) bool {
	return (!f.Addr.IsValid() || f.Addr == dst.Addr()) && (f.Port == 0 || f.Port == dst.Port())
}

// Flow is the UDP datagrams of a capture from one address and port to another.
type Flow struct {
	Src, Dst netip.AddrPort
	// Datagrams and Bytes count the datagrams and what they carry.
	Datagrams, Bytes int64
	// First and Last are when the first and the last datagram were captured.
	First, Last time.Time
	// TS: the first datagram holds TS packets, and RTP: after an RTP header.
	TS, RTP bool
}

// RTPStats describes the RTP headers of the flow that is read.
type RTPStats struct {
	PayloadType uint8
	SSRC        uint32
	// Lost counts the datagrams that are missing, by the sequence numbers.
	Lost int64
	// OutOfOrder counts the datagrams with a sequence number that is not
	// after the one before: late ones and repeated ones.
	OutOfOrder int64
	// NoHeader counts the datagrams that do not start with an RTP header,
	// which are left out.
	NoHeader int64
}

// Stats says what a Source found in its capture, up to where it has read.
type Stats struct {
	// Format is FormatPcap or FormatPcapNG.
	Format string
	// Packets counts the captured packets of all kinds.
	Packets int64
	// Fragments counts the UDP datagrams that were sent in parts, and
	// CutDatagrams the ones that were not captured in full. Neither are read.
	Fragments, CutDatagrams int64
	// CutShort: the file ends inside a packet.
	CutShort bool
	// Flows are the UDP flows in the order of their first datagrams, and Read
	// the index of the one that is read, -1 for none.
	Flows []Flow
	Read  int
	// RTP is set when the flow that is read has RTP headers.
	RTP *RTPStats
	// Bitrate is of the TS in the flow that is read, by the capture times.
	Bitrate int64
	// InterArrival is the time from one datagram of the flow to the next:
	// the least, the mean and the greatest. Count is the number of times.
	InterArrival struct {
		Count         int64
		Min, Avg, Max time.Duration
	}
}

// ErrNoFlow is returned by a Source for a capture without a flow to read.
var ErrNoFlow = errors.New("no UDP flow to read in the capture")

type flowKey struct{ src, dst netip.AddrPort }

// mark is where the payload of a datagram ends in the TS that is read, and
// when the datagram was captured.
type mark struct {
	end  int64
	time time.Time
}

// Source gives the TS packets that one UDP flow of a capture file carries,
// each with the time its datagram was captured. RTP headers are left out. It
// is a ts.Source.
type Source struct {
	cap    *Reader
	filter Filter
	tsr    *ts.Reader
	err    error // from the capture, once it has given all it has

	flows map[flowKey]*Flow
	order []*Flow
	read  *Flow

	// rest is what is left to give of the datagram last read, and given the
	// number of bytes that the datagrams before and with it carry.
	rest  []byte
	given int64
	marks []mark
	head  int // the first mark that is not behind the TS reader

	stats            Stats
	rtp              RTPStats
	nextSeq          uint16
	firstBytes       int64
	iatSum           time.Duration
	iatMin, iatMax   time.Duration
	iatCount         int64
	lastArrival      time.Time
	hasRTP, hasFirst bool
	rtpStarted       bool
}

// NewSource returns a Source of the flow that the filter chooses in the
// capture file in r. It returns ErrFormat when r holds something else.
func NewSource(r io.Reader, filter Filter) (*Source, error) {
	c, err := NewReader(r)
	if err != nil {
		return nil, err
	}
	s := &Source{cap: c, filter: filter, flows: make(map[flowKey]*Flow)}
	s.stats.Format = c.Format()
	s.tsr = ts.NewReader(payloads{s})
	return s, nil
}

// Next returns the next TS packet of the flow.
func (s *Source) Next() (*ts.Packet, error) {
	p, err := s.tsr.Next()
	if err != nil {
		if s.read == nil && (err == io.EOF || errors.Is(err, ts.ErrNoSync)) {
			return nil, s.noFlow()
		}
		return nil, err
	}
	// A packet has arrived with the datagram that holds its last byte.
	last := s.tsr.Offset() - 1
	for s.head < len(s.marks)-1 && s.marks[s.head].end <= last {
		s.head++
	}
	p.Arrival = s.marks[s.head].time
	if s.head >= 1024 {
		s.marks = s.marks[:copy(s.marks, s.marks[s.head:])]
		s.head = 0
	}
	return p, nil
}

func (s *Source) noFlow() error {
	if !s.filter.IsZero() {
		return fmt.Errorf("%w: none of its %d flows is sent to %s", ErrNoFlow, len(s.order), s.filter)
	}
	return fmt.Errorf("%w: none of its %d flows carries TS", ErrNoFlow, len(s.order))
}

// Stats returns how the TS of the flow was laid out.
func (s *Source) Stats() ts.ReaderStats { return s.tsr.Stats() }

// Capture returns what has been found in the capture so far.
func (s *Source) Capture() Stats {
	st := s.stats
	st.Read = -1
	st.Flows = make([]Flow, len(s.order))
	for i, f := range s.order {
		st.Flows[i] = *f
		if f == s.read {
			st.Read = i
		}
	}
	if s.hasRTP {
		st.RTP = new(s.rtp)
	}
	if s.read != nil {
		if span := s.read.Last.Sub(s.read.First); span > 0 {
			st.Bitrate = int64(math.Round(float64(s.given-s.firstBytes) * 8 / span.Seconds()))
		}
	}
	if st.InterArrival.Count = s.iatCount; s.iatCount > 0 {
		st.InterArrival.Min, st.InterArrival.Max = s.iatMin, s.iatMax
		st.InterArrival.Avg = s.iatSum / time.Duration(s.iatCount)
	}
	return st
}

// payloads is the Source as the byte stream that its TS reader reads.
type payloads struct{ s *Source }

func (p payloads) Read(b []byte) (int, error) {
	s := p.s
	for len(s.rest) == 0 {
		if s.err == nil {
			s.err = s.nextPayload()
		}
		if s.err != nil {
			return 0, s.err
		}
	}
	n := copy(b, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

// nextPayload reads the capture up to the next datagram of the flow to read,
// and sets rest to the TS that it carries.
func (s *Source) nextPayload() error {
	for {
		rec, err := s.cap.Next()
		if err == io.ErrUnexpectedEOF {
			s.stats.CutShort = true
			return io.EOF
		}
		if err != nil {
			return err
		}
		s.stats.Packets++
		d, kind := decodeUDP(rec.LinkType, rec.Data)
		switch kind {
		case kindFragment:
			s.stats.Fragments++
			continue
		case kindCut:
			s.stats.CutDatagrams++
			continue
		case kindOther:
			continue
		}
		key := flowKey{d.src, d.dst}
		f := s.flows[key]
		if f == nil {
			f = &Flow{Src: d.src, Dst: d.dst, First: rec.Time}
			f.TS, f.RTP = classify(d.payload)
			s.flows[key] = f
			s.order = append(s.order, f)
			if s.read == nil && (s.filter.IsZero() && f.TS || !s.filter.IsZero() && s.filter.matches(d.dst)) {
				s.read = f
				s.hasRTP = f.RTP
			}
		}
		f.Datagrams++
		f.Bytes += int64(len(d.payload))
		f.Last = rec.Time
		if f != s.read {
			continue
		}
		payload := d.payload
		if s.hasRTP {
			var ok bool
			if payload, ok = s.unwrapRTP(payload); !ok {
				continue
			}
		}
		if s.hasFirst {
			iat := rec.Time.Sub(s.lastArrival)
			if s.iatCount == 0 || iat < s.iatMin {
				s.iatMin = iat
			}
			if s.iatCount == 0 || iat > s.iatMax {
				s.iatMax = iat
			}
			s.iatSum += iat
			s.iatCount++
		} else {
			s.hasFirst = true
			s.firstBytes = int64(len(payload))
		}
		s.lastArrival = rec.Time
		if len(payload) == 0 {
			continue
		}
		s.given += int64(len(payload))
		s.marks = append(s.marks, mark{end: s.given, time: rec.Time})
		s.rest = payload
		return nil
	}
}

// unwrapRTP returns what a datagram of the flow carries after its RTP
// header, and follows the sequence numbers.
func (s *Source) unwrapRTP(b []byte) ([]byte, bool) {
	payload, ok := rtpPayload(b)
	if !ok {
		s.rtp.NoHeader++
		return nil, false
	}
	seq := binary.BigEndian.Uint16(b[2:])
	switch {
	case !s.rtpStarted:
		s.rtpStarted = true
		s.rtp.PayloadType, s.rtp.SSRC = b[1]&0x7f, binary.BigEndian.Uint32(b[8:])
		s.nextSeq = seq + 1
	case int16(seq-s.nextSeq) < 0:
		s.rtp.OutOfOrder++
	default:
		s.rtp.Lost += int64(seq - s.nextSeq)
		s.nextSeq = seq + 1
	}
	return payload, true
}

// rtpPayload returns what follows the RTP header that b starts with (RFC
// 3550, 5.1), without padding. ok is false when b does not start with one.
func rtpPayload(b []byte) (payload []byte, ok bool) {
	if len(b) < 12 || b[0]>>6 != 2 {
		return nil, false
	}
	n := 12 + int(b[0]&0x0f)*4 // the contributing sources
	if b[0]&0x10 != 0 {
		// A header extension has its length in 32-bit words after its ID.
		if len(b) < n+4 {
			return nil, false
		}
		n += 4 + int(binary.BigEndian.Uint16(b[n+2:]))*4
	}
	if len(b) < n {
		return nil, false
	}
	payload = b[n:]
	if b[0]&0x20 != 0 {
		// The last byte says how many bytes of padding end the packet.
		if len(payload) == 0 || int(payload[len(payload)-1]) > len(payload) {
			return nil, false
		}
		payload = payload[:len(payload)-int(payload[len(payload)-1])]
	}
	return payload, true
}

// classify says whether the payload of a datagram holds TS packets, and
// whether they follow an RTP header.
func classify(b []byte) (isTS, isRTP bool) {
	if len(b) >= ts.PacketSize && syncsFrom(b, 0, 1) {
		return true, false
	}
	if payload, ok := rtpPayload(b); ok && len(payload) >= ts.PacketSize && syncsFrom(payload, 0, 1) {
		return true, true
	}
	// A sender that fills its datagrams without regard to the TS packets
	// has them start anywhere.
	for off := 1; off < ts.PacketSize; off++ {
		if syncsFrom(b, off, 4) {
			return true, false
		}
	}
	return false, false
}

// syncsFrom reports whether b has a sync byte at off and at every packet
// size after it, at least atLeast of them.
func syncsFrom(b []byte, off, atLeast int) bool {
	n := 0
	for ; off < len(b); off += ts.PacketSize {
		if b[off] != ts.SyncByte {
			return false
		}
		n++
	}
	return n >= atLeast
}
