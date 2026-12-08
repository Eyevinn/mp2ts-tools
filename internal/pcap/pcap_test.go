package pcap

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

var (
	t0   = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	src1 = netip.MustParseAddrPort("10.0.0.1:4000")
	src2 = netip.MustParseAddrPort("10.0.0.2:4000")
	dst1 = netip.MustParseAddrPort("239.1.1.1:5000")
	dst2 = netip.MustParseAddrPort("239.1.1.2:5000")
	dst3 = netip.MustParseAddrPort("239.1.1.3:5004")
	src6 = netip.MustParseAddrPort("[fe80::1]:4000")
	dst6 = netip.MustParseAddrPort("[ff02::1:5]:5000")
)

// tsPackets returns n TS packets of a PID, numbered from first in their
// payload.
func tsPackets(pid, first, n int) []byte {
	var out []byte
	for i := range n {
		p := bytes.Repeat([]byte{0xaa}, ts.PacketSize)
		p[0], p[1], p[2], p[3] = ts.SyncByte, byte(pid>>8), byte(pid), 0x10|byte(first+i)&0x0f
		binary.BigEndian.PutUint32(p[4:], uint32(first+i))
		out = append(out, p...)
	}
	return out
}

func number(p *ts.Packet) int { return int(binary.BigEndian.Uint32(p.Data[4:])) }

func at(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

func frame(ms int, src, dst netip.AddrPort, payload []byte) pcaptest.Packet {
	return pcaptest.Packet{Time: at(ms), Data: pcaptest.Ethernet(pcaptest.UDP(src, dst, payload))}
}

func readAll(t *testing.T, data []byte) []Record {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	var recs []Record
	for {
		rec, err := r.Next()
		if err == io.EOF {
			return recs
		}
		require.NoError(t, err)
		rec.Data = bytes.Clone(rec.Data)
		recs = append(recs, *rec)
	}
}

func TestIsCapture(t *testing.T) {
	require.True(t, IsCapture(pcaptest.Pcap(pcaptest.LinkEthernet)))
	require.True(t, IsCapture(pcaptest.PcapAs(binary.BigEndian, true, pcaptest.LinkEthernet)))
	require.True(t, IsCapture(pcaptest.PcapNG(pcaptest.LinkEthernet)))
	require.False(t, IsCapture(tsPackets(256, 0, 1)))
	require.False(t, IsCapture([]byte{0xa1, 0xb2}))
	require.False(t, IsCapture(nil))
}

func TestReaderPcap(t *testing.T) {
	packets := []pcaptest.Packet{
		{Time: t0.Add(123456789 * time.Nanosecond), Data: []byte{1, 2, 3}},
		{Time: t0.Add(2 * time.Second), Data: []byte{4, 5, 6, 7, 8}, Length: 1500},
		{Time: t0.Add(3 * time.Second)},
	}
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, nano := range []bool{false, true} {
			r, err := NewReader(bytes.NewReader(pcaptest.PcapAs(order, nano, pcaptest.LinkRaw, packets...)))
			require.NoError(t, err)
			require.Equal(t, FormatPcap, r.Format())
			recs := readAll(t, pcaptest.PcapAs(order, nano, pcaptest.LinkRaw, packets...))
			require.Len(t, recs, 3)
			first := t0.Add(123456 * time.Microsecond)
			if nano {
				first = packets[0].Time
			}
			require.True(t, first.Equal(recs[0].Time), "%v %v: %v", order, nano, recs[0].Time)
			require.Equal(t, []byte{1, 2, 3}, recs[0].Data)
			require.Equal(t, pcaptest.LinkRaw, recs[0].LinkType)
			require.False(t, recs[0].Truncated)
			require.True(t, packets[1].Time.Equal(recs[1].Time))
			require.Equal(t, packets[1].Data, recs[1].Data)
			require.True(t, recs[1].Truncated)
			require.Empty(t, recs[2].Data)
		}
	}
}

func TestReaderPcapNG(t *testing.T) {
	le, be := binary.LittleEndian, binary.BigEndian
	pkt := func(b ...byte) pcaptest.Packet { return pcaptest.Packet{Data: b} }
	var file []byte
	add := func(blocks ...[]byte) {
		for _, b := range blocks {
			file = append(file, b...)
		}
	}
	add(pcaptest.Section(le),
		pcaptest.Interface(le, pcaptest.LinkEthernet), // times in microseconds
		pcaptest.Interface(le, pcaptest.LinkRaw, pcaptest.Option(le, 2, []byte("eth1")), pcaptest.Option(le, 9, []byte{9})),
		// Times in 1/1024 s, and 1000 s after what they say.
		pcaptest.Interface(le, pcaptest.LinkNull, pcaptest.Option(le, 9, []byte{0x8a}),
			pcaptest.Option(le, 14, le.AppendUint64(nil, 1000))),
		pcaptest.Block(le, 5, make([]byte, 13)), // statistics, which are passed over
		pcaptest.EnhancedPacket(le, 0, uint64(t0.UnixMicro())+250, pkt(1)),
		pcaptest.EnhancedPacket(le, 1, uint64(t0.UnixNano())+7, pcaptest.Packet{Data: []byte{2, 2}, Length: 9}),
		pcaptest.EnhancedPacket(le, 2, uint64(t0.Unix())<<10+512, pkt(3, 3, 3)),
		pcaptest.EnhancedPacket(le, 7, 0, pkt(9)),                          // of an interface that is not there
		pcaptest.Block(le, 3, append(le.AppendUint32(nil, 6), 4, 4, 4, 4)), // a simple packet, cut at 4 bytes
		// The obsolete packet block has a 16-bit interface ID and a drop count.
		pcaptest.Block(le, 2, append(append(le.AppendUint16(le.AppendUint16(nil, 1), 0),
			le.AppendUint32(le.AppendUint32(nil, uint32(uint64(t0.UnixNano())>>32)), uint32(t0.UnixNano()))...),
			append(le.AppendUint32(le.AppendUint32(nil, 1), 1), 5)...)),
		// A second section, in the other byte order, with its own interfaces.
		pcaptest.Section(be),
		pcaptest.Interface(be, pcaptest.LinkLinuxSLL),
		pcaptest.EnhancedPacket(be, 0, uint64(t0.UnixMicro())+1, pkt(6)))

	r, err := NewReader(bytes.NewReader(file))
	require.NoError(t, err)
	require.Equal(t, FormatPcapNG, r.Format())
	recs := readAll(t, file)
	require.Len(t, recs, 6)
	want := []struct {
		link      int
		time      time.Time
		data      []byte
		truncated bool
	}{
		{pcaptest.LinkEthernet, t0.Add(250 * time.Microsecond), []byte{1}, false},
		{pcaptest.LinkRaw, t0.Add(7 * time.Nanosecond), []byte{2, 2}, true},
		{pcaptest.LinkNull, t0.Add(1000*time.Second + 500*time.Millisecond), []byte{3, 3, 3}, false},
		{pcaptest.LinkEthernet, time.Time{}, []byte{4, 4, 4, 4}, true},
		{pcaptest.LinkRaw, t0, []byte{5}, false},
		{pcaptest.LinkLinuxSLL, t0.Add(time.Microsecond), []byte{6}, false},
	}
	for i, w := range want {
		require.Equal(t, w.link, recs[i].LinkType, i)
		require.True(t, w.time.Equal(recs[i].Time), "%d: %v", i, recs[i].Time)
		require.Equal(t, w.data, recs[i].Data, i)
		require.Equal(t, w.truncated, recs[i].Truncated, i)
	}
}

func TestTimeUnits(t *testing.T) {
	require.Equal(t, uint64(1_000_000), timeUnits(6))
	require.Equal(t, uint64(1), timeUnits(0))
	require.Equal(t, uint64(1024), timeUnits(0x8a))
	// What a 64-bit number cannot hold is held as the most that it can.
	require.Equal(t, uint64(1e19), timeUnits(30))
	require.Equal(t, uint64(1)<<63, timeUnits(0xff))
}

func TestReaderErrors(t *testing.T) {
	_, err := NewReader(bytes.NewReader(tsPackets(256, 0, 2)))
	require.ErrorIs(t, err, ErrFormat)
	_, err = NewReader(bytes.NewReader(nil))
	require.ErrorIs(t, err, ErrFormat)

	file := pcaptest.Pcap(pcaptest.LinkEthernet, pcaptest.Packet{Time: t0, Data: make([]byte, 100)})
	_, err = NewReader(bytes.NewReader(file[:10]))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	next := func(data []byte) error {
		r, err := NewReader(bytes.NewReader(data))
		require.NoError(t, err)
		_, err = r.Next()
		return err
	}
	// A file that ends inside a packet, or inside the header of one.
	require.ErrorIs(t, next(file[:len(file)-1]), io.ErrUnexpectedEOF)
	require.ErrorIs(t, next(file[:30]), io.ErrUnexpectedEOF)
	require.ErrorIs(t, next(file[:24]), io.EOF)
	damaged := bytes.Clone(file)
	binary.LittleEndian.PutUint32(damaged[24+8:], 1<<30)
	require.ErrorContains(t, next(damaged), "damaged")

	ng := pcaptest.PcapNG(pcaptest.LinkEthernet, pcaptest.Packet{Time: t0, Data: make([]byte, 100)})
	require.ErrorIs(t, next(ng[:len(ng)-1]), io.ErrUnexpectedEOF)
	require.ErrorIs(t, next(ng[:10]), io.ErrUnexpectedEOF)
	damaged = bytes.Clone(ng)
	binary.LittleEndian.PutUint32(damaged[4:], 13) // the length of the section header
	require.ErrorContains(t, next(damaged), "damaged")
	damaged = bytes.Clone(ng)
	damaged[8] = 0 // the byte-order magic
	require.ErrorContains(t, next(damaged), "byte-order")
	// Blocks without packets only.
	require.ErrorIs(t, next(pcaptest.PcapNG(pcaptest.LinkEthernet)), io.EOF)
}

func TestDecodeUDP(t *testing.T) {
	payload := []byte("payload of the datagram")
	v4, v6 := pcaptest.UDP(src1, dst1, payload), pcaptest.UDP(src6, dst6, payload)
	sll := append(make([]byte, 14), 0x08, 0x00)
	sll2 := append([]byte{0x86, 0xdd}, make([]byte, 18)...)

	// An IPv6 packet with a hop-by-hop options header of 16 bytes before UDP.
	v6ext := bytes.Clone(v6[:40])
	v6ext[6] = protoHopByHop
	binary.BigEndian.PutUint16(v6ext[4:], uint16(len(v6)-40+16))
	v6ext = append(append(v6ext, append([]byte{protoUDP, 1}, make([]byte, 14)...)...), v6[40:]...)
	v6frag := bytes.Clone(v6)
	v6frag[6] = protoFragment
	fragment := bytes.Clone(v4)
	fragment[6] = 0x20 // more fragments
	later := bytes.Clone(v4)
	later[7] = 185 // a fragment offset
	tcp := bytes.Clone(v4)
	tcp[9] = 6
	options := append([]byte{0x46}, v4[1:20]...) // an IPv4 header with 4 bytes of options
	binary.BigEndian.PutUint16(options[2:], uint16(len(v4)+4))
	options = append(append(options, 1, 1, 1, 1), v4[20:]...)

	cases := []struct {
		name     string
		link     int
		data     []byte
		kind     packetKind
		src, dst netip.AddrPort
	}{
		{"ethernet", linkEthernet, pcaptest.Ethernet(v4), kindUDP, src1, dst1},
		{"ethernet IPv6", linkEthernet, pcaptest.Ethernet(v6), kindUDP, src6, dst6},
		{"VLAN", linkEthernet, pcaptest.Ethernet(v4, 100), kindUDP, src1, dst1},
		{"stacked VLANs", linkEthernet, pcaptest.Ethernet(v6, 100, 200), kindUDP, src6, dst6},
		{"padded frame", linkEthernet, append(pcaptest.Ethernet(v4), 0, 0, 0, 0, 0, 0), kindUDP, src1, dst1},
		{"IPv4 options", linkEthernet, pcaptest.Ethernet(options), kindUDP, src1, dst1},
		{"IPv6 extension header", linkEthernet, pcaptest.Ethernet(v6ext), kindUDP, src6, dst6},
		{"Linux cooked", linkLinuxSLL, append(sll, v4...), kindUDP, src1, dst1},
		{"Linux cooked v2", linkLinuxSLL2, append(sll2, v6...), kindUDP, src6, dst6},
		{"loopback", linkNull, append([]byte{2, 0, 0, 0}, v4...), kindUDP, src1, dst1},
		{"loopback IPv6", linkLoop, append([]byte{0, 0, 0, 30}, v6...), kindUDP, src6, dst6},
		{"raw", linkRaw, v4, kindUDP, src1, dst1},
		{"raw IPv6", linkIPv6, v6, kindUDP, src6, dst6},
		{"first fragment", linkRaw, fragment, kindFragment, netip.AddrPort{}, netip.AddrPort{}},
		{"later fragment", linkRaw, later, kindFragment, netip.AddrPort{}, netip.AddrPort{}},
		{"IPv6 fragment", linkRaw, v6frag, kindFragment, netip.AddrPort{}, netip.AddrPort{}},
		{"cut", linkEthernet, pcaptest.Ethernet(v4)[:60], kindCut, src1, dst1},
		{"cut in the UDP header", linkRaw, v4[:24], kindCut, netip.AddrPort{}, netip.AddrPort{}},
		{"TCP", linkRaw, tcp, kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"ARP", linkEthernet, append(append(make([]byte, 12), 0x08, 0x06), make([]byte, 28)...), kindOther,
			netip.AddrPort{}, netip.AddrPort{}},
		{"unknown link type", 147, v4, kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"short frame", linkEthernet, make([]byte, 10), kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"short IP header", linkRaw, v4[:12], kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"short VLAN tag", linkEthernet, pcaptest.Ethernet(v4, 100)[:16], kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"not IP", linkRaw, []byte{0x10, 0, 0, 0}, kindOther, netip.AddrPort{}, netip.AddrPort{}},
		{"empty", linkRaw, nil, kindOther, netip.AddrPort{}, netip.AddrPort{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, kind := decodeUDP(c.link, c.data)
			require.Equal(t, c.kind, kind)
			require.Equal(t, c.src, d.src)
			require.Equal(t, c.dst, d.dst)
			if kind == kindUDP {
				require.Equal(t, payload, d.payload)
			}
		})
	}
}

func TestParseFilter(t *testing.T) {
	addr := netip.MustParseAddr("239.1.1.1")
	for text, want := range map[string]Filter{
		"":                {},
		"5000":            {Port: 5000},
		":5000":           {Port: 5000},
		"239.1.1.1":       {Addr: addr},
		"239.1.1.1:5000":  {Addr: addr, Port: 5000},
		"ff02::1":         {Addr: netip.MustParseAddr("ff02::1")},
		"[ff02::1]:5000":  {Addr: netip.MustParseAddr("ff02::1"), Port: 5000},
		"::ffff:10.0.0.1": {Addr: netip.MustParseAddr("10.0.0.1")},
	} {
		got, err := ParseFilter(text)
		require.NoError(t, err, text)
		require.Equal(t, want, got, text)
		require.Equal(t, text == "", got.IsZero())
	}
	for _, text := range []string{"x", "0", "70000", "1.2.3.4:0", "1.2.3:5000", "239.1.1.1:"} {
		_, err := ParseFilter(text)
		require.Error(t, err, text)
	}
	require.Equal(t, "port 5000", Filter{Port: 5000}.String())
	require.Equal(t, "239.1.1.1", Filter{Addr: addr}.String())
	require.Equal(t, "239.1.1.1:5000", Filter{Addr: addr, Port: 5000}.String())
	require.True(t, Filter{Port: 5000}.matches(dst1))
	require.True(t, Filter{Addr: addr}.matches(dst1))
	require.False(t, Filter{Addr: addr, Port: 5000}.matches(dst2))
	require.False(t, Filter{Port: 5004}.matches(dst1))
}

type received struct {
	number  int
	arrival time.Time
}

func receive(t *testing.T, s *Source) []received {
	t.Helper()
	var got []received
	for {
		p, err := s.Next()
		if err == io.EOF {
			return got
		}
		require.NoError(t, err)
		got = append(got, received{number(p), p.Arrival})
	}
}

func source(t *testing.T, file []byte, filter string) *Source {
	t.Helper()
	f, err := ParseFilter(filter)
	require.NoError(t, err)
	s, err := NewSource(bytes.NewReader(file), f)
	require.NoError(t, err)
	return s
}

// threeFlows is a capture of a flow that is not TS, one of TS, and one of TS
// in RTP that has a datagram missing, one repeated and one without a header.
func threeFlows() []pcaptest.Packet {
	return []pcaptest.Packet{
		frame(0, src1, dst1, []byte("Good day, this is not a transport stream at all")),
		frame(1, src2, dst2, tsPackets(256, 0, 7)),
		frame(2, src1, dst3, pcaptest.RTP(65535, tsPackets(300, 0, 7))),
		// Cut inside the UDP header.
		{Time: at(3), Data: pcaptest.Ethernet(pcaptest.UDP(src1, dst1, []byte("more")))[:40]},
		frame(4, src2, dst2, tsPackets(256, 7, 7)),
		frame(5, src1, dst3, pcaptest.RTP(0, tsPackets(300, 7, 7))),
		frame(6, src1, dst3, pcaptest.RTP(0, tsPackets(300, 7, 7))),
		frame(7, src1, dst3, []byte("no header")),
		frame(8, src1, dst3, pcaptest.RTP(3, tsPackets(300, 14, 7))),
		frame(11, src2, dst2, tsPackets(256, 14, 2)),
	}
}

func TestSource(t *testing.T) {
	for _, file := range [][]byte{pcaptest.Pcap(pcaptest.LinkEthernet, threeFlows()...),
		pcaptest.PcapNG(pcaptest.LinkEthernet, threeFlows()...)} {
		// With no filter, the first flow that carries TS is read.
		s := source(t, file, "")
		got := receive(t, s)
		require.Len(t, got, 16)
		for i, g := range got {
			require.Equal(t, i, g.number)
			want := at(1)
			switch {
			case i >= 14:
				want = at(11)
			case i >= 7:
				want = at(4)
			}
			require.True(t, want.Equal(g.arrival), "packet %d: %v", i, g.arrival)
		}
		require.Equal(t, ts.ReaderStats{PacketSize: 188, Packets: 16}, s.Stats())
		st := s.Capture()
		require.Equal(t, int64(10), st.Packets)
		require.Equal(t, int64(1), st.CutDatagrams)
		require.Zero(t, st.Fragments)
		require.False(t, st.CutShort)
		require.Equal(t, 1, st.Read)
		require.Nil(t, st.RTP)
		require.Len(t, st.Flows, 3)
		require.Equal(t, Flow{Src: src1, Dst: dst1, Datagrams: 1, Bytes: 47, First: st.Flows[0].First,
			Last: st.Flows[0].Last}, st.Flows[0])
		require.Equal(t, src2, st.Flows[1].Src)
		require.Equal(t, dst2, st.Flows[1].Dst)
		require.Equal(t, int64(3), st.Flows[1].Datagrams)
		require.Equal(t, int64(16*188), st.Flows[1].Bytes)
		require.True(t, st.Flows[1].TS)
		require.False(t, st.Flows[1].RTP)
		require.True(t, at(1).Equal(st.Flows[1].First))
		require.True(t, at(11).Equal(st.Flows[1].Last))
		require.True(t, st.Flows[2].TS)
		require.True(t, st.Flows[2].RTP)
		require.Equal(t, int64(5), st.Flows[2].Datagrams)
		// 9 packets came in the 10 ms after the first datagram.
		require.Equal(t, int64(9*188*8*100), st.Bitrate)
		require.Equal(t, int64(2), st.InterArrival.Count)
		require.Equal(t, 3*time.Millisecond, st.InterArrival.Min)
		require.Equal(t, 5*time.Millisecond, st.InterArrival.Avg)
		require.Equal(t, 7*time.Millisecond, st.InterArrival.Max)

		// The flow with RTP, by its port, by its address and by both.
		for _, filter := range []string{"5004", "239.1.1.3", "239.1.1.3:5004"} {
			s = source(t, file, filter)
			got = receive(t, s)
			// The repeated datagram is read as it came.
			require.Len(t, got, 28, filter)
			require.Equal(t, 0, got[0].number)
			require.Equal(t, 7, got[7].number)
			require.Equal(t, 7, got[14].number)
			require.Equal(t, 14, got[21].number)
			require.True(t, at(8).Equal(got[27].arrival))
			st = s.Capture()
			require.Equal(t, 2, st.Read)
			require.Equal(t, &RTPStats{PayloadType: 33, SSRC: 0x12345678, Lost: 2, OutOfOrder: 1, NoHeader: 1}, st.RTP)
			require.Equal(t, int64(3), st.InterArrival.Count)
		}

		// A flow that is asked for is read whatever it carries.
		s = source(t, file, "239.1.1.1")
		_, err := s.Next()
		require.ErrorIs(t, err, ts.ErrNoSync)
		require.Equal(t, 0, s.Capture().Read)

		s = source(t, file, "239.9.9.9:5000")
		_, err = s.Next()
		require.ErrorIs(t, err, ErrNoFlow)
		require.ErrorContains(t, err, "none of its 3 flows is sent to 239.9.9.9:5000")
		require.Equal(t, -1, s.Capture().Read)
	}

	s := source(t, pcaptest.Pcap(pcaptest.LinkEthernet, threeFlows()[:1]...), "")
	_, err := s.Next()
	require.ErrorIs(t, err, ErrNoFlow)
	require.ErrorContains(t, err, "none of its 1 flows carries TS")

	_, err = NewSource(bytes.NewReader(tsPackets(256, 0, 5)), Filter{})
	require.ErrorIs(t, err, ErrFormat)
}

// TestSourceUnaligned reads a flow of datagrams that are filled without
// regard to the TS packets, as some senders make them.
func TestSourceUnaligned(t *testing.T) {
	stream := tsPackets(256, 0, 8)
	var packets []pcaptest.Packet
	for i := 0; i*300 < len(stream); i++ {
		packets = append(packets, pcaptest.Packet{Time: at(i), Data: pcaptest.UDP(src6, dst6,
			stream[i*300:min(len(stream), (i+1)*300)])})
	}
	s := source(t, pcaptest.Pcap(pcaptest.LinkRaw, packets...), "")
	got := receive(t, s)
	require.Len(t, got, 8)
	for i, g := range got {
		require.Equal(t, i, g.number)
		// A packet has arrived when its last byte has.
		require.True(t, at(((i+1)*188-1)/300).Equal(g.arrival), "packet %d: %v", i, g.arrival)
	}
	require.Equal(t, dst6, s.Capture().Flows[0].Dst)

	// A flow that is captured from the middle of a packet is found by the
	// sync bytes of its first datagram.
	isTS, isRTP := classify(stream[100:1300])
	require.True(t, isTS)
	require.False(t, isRTP)
	isTS, _ = classify(stream[100:600])
	require.False(t, isTS, "three sync bytes are too few to tell")
	isTS, _ = classify([]byte("G"))
	require.False(t, isTS)
	isTS, isRTP = classify(pcaptest.RTP(1, stream))
	require.True(t, isTS && isRTP)
}

func TestRTPPayload(t *testing.T) {
	payload := []byte{1, 2, 3, 4}
	plain := pcaptest.RTP(1, payload)
	got, ok := rtpPayload(plain)
	require.True(t, ok)
	require.Equal(t, payload, got)

	// Two contributing sources, a header extension of one word, and padding.
	full := append([]byte{0xb2}, plain[1:12]...)
	full = append(full, make([]byte, 8)...)
	full = append(full, 0xbe, 0xde, 0, 1, 9, 9, 9, 9)
	full = append(append(full, payload...), 0, 0, 3)
	got, ok = rtpPayload(full)
	require.True(t, ok)
	require.Equal(t, payload, got)

	for name, b := range map[string][]byte{
		"short":                 plain[:11],
		"version 1":             append([]byte{0x40}, plain[1:]...),
		"sources cut":           append([]byte{0x82}, plain[1:14]...),
		"extension cut":         append([]byte{0x90}, plain[1:14]...),
		"padding without bytes": append([]byte{0xa0}, plain[1:12]...),
		"padding too long":      append(append([]byte{0xa0}, plain[1:12]...), 1, 9),
	} {
		_, ok := rtpPayload(b)
		require.False(t, ok, name)
	}
}

// TestSourceCutShort reads a capture file that ends inside a packet, as one
// that is copied while it is written.
func TestSourceCutShort(t *testing.T) {
	file := pcaptest.Pcap(pcaptest.LinkEthernet, threeFlows()...)
	s := source(t, file[:len(file)-100], "")
	require.Len(t, receive(t, s), 14)
	require.True(t, s.Capture().CutShort)

	_, err := (payloads{&Source{err: errors.New("failed")}}).Read(make([]byte, 10))
	require.ErrorContains(t, err, "failed")
}
