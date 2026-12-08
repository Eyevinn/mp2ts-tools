package internal

import (
	"bytes"
	"context"
	"math"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap"
	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

var (
	captureStart = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	captureSrc   = netip.MustParseAddrPort("10.0.0.1:4000")
	captureDst   = netip.MustParseAddrPort("239.1.1.1:5000")
	otherDst     = netip.MustParseAddrPort("239.1.1.2:5004")
)

// captureOf returns the Ethernet frames of a TS sent at a constant bitrate
// with seven packets in a datagram, each captured late by what the function
// says for its number. With rtp, the datagrams have RTP headers.
func captureOf(stream []byte, bitrate int, dst netip.AddrPort, rtp bool, late func(n int) time.Duration) []pcaptest.Packet {
	return captureBy(7, stream, bitrate, dst, rtp, late)
}

// captureBy is captureOf with a number of packets in a datagram.
func captureBy(packets int, stream []byte, bitrate int, dst netip.AddrPort, rtp bool,
	late func(n int) time.Duration) []pcaptest.Packet {
	size := packets * ts.PacketSize
	var frames []pcaptest.Packet
	for n := 0; n*size < len(stream); n++ {
		payload := stream[n*size : min(len(stream), (n+1)*size)]
		if rtp {
			payload = pcaptest.RTP(uint16(n), payload)
		}
		sent := time.Duration(float64(n*size*8) / float64(bitrate) * float64(time.Second))
		if late != nil {
			sent += late(n)
		}
		frames = append(frames, pcaptest.Packet{Time: captureStart.Add(sent),
			Data: pcaptest.Ethernet(pcaptest.UDP(captureSrc, dst, payload))})
	}
	return frames
}

func analyzeCapture(t *testing.T, file []byte, flow string, opts InfoOptions) *InfoReport {
	t.Helper()
	filter, err := pcap.ParseFilter(flow)
	require.NoError(t, err)
	src, err := NewSource(bytes.NewReader(file), filter)
	require.NoError(t, err)
	rep, err := AnalyzeInfo(context.Background(), src, opts)
	require.NoError(t, err)
	return rep
}

// TestInfoCaptureGolden describes a capture of two flows, as JSON and as text.
func TestInfoCaptureGolden(t *testing.T) {
	data, err := os.ReadFile("testdata/bbb_1s.ts")
	require.NoError(t, err)
	other, err := os.ReadFile("testdata/avc_with_time.ts")
	require.NoError(t, err)
	// Every tenth datagram comes 2 ms late, and the fifth is lost.
	frames := captureOf(data, 1_000_000, captureDst, true, func(n int) time.Duration {
		if n%10 == 9 {
			return 2 * time.Millisecond
		}
		return 0
	})
	frames = append(frames[:5], frames[6:]...)
	frames = append(frames, captureOf(other, 600_000, otherDst, false, nil)[:20]...)
	rep := analyzeCapture(t, pcaptest.PcapNG(pcaptest.LinkEthernet, frames...), "", InfoOptions{})
	rep.Input = "capture.pcapng"
	var js, text bytes.Buffer
	require.NoError(t, WriteJSON(&js, rep, true))
	compareUpdateGolden(t, js.String(), "testdata/golden_info_capture.json", *update)
	require.NoError(t, rep.WriteText(&text))
	compareUpdateGolden(t, text.String(), "testdata/golden_info_capture.txt", *update)
}

// TestInfoCapture checks what mp2ts-info measures by the arrival times of a
// capture that is built to known values.
func TestInfoCapture(t *testing.T) {
	const seconds = 12
	data := buildStream(t, streamOptions{seconds: seconds})
	datagrams := int64(math.Ceil(float64(len(data)) / (7 * 188)))
	perDatagram := 7 * 188 * 8 * 1000.0 / tBitrate // ms

	t.Run("steady", func(t *testing.T) {
		frames := captureOf(data, tBitrate, captureDst, false, nil)
		rep := analyzeCapture(t, pcaptest.Pcap(pcaptest.LinkEthernet, frames...), "", InfoOptions{})
		c := rep.Capture
		require.NotNil(t, c)
		require.Equal(t, "pcap", c.Format)
		require.Equal(t, "10.0.0.1:4000", c.Source)
		require.Equal(t, "239.1.1.1:5000", c.Destination)
		require.Equal(t, datagrams, c.Datagrams)
		require.True(t, captureStart.Equal(c.FirstArrival))
		require.Equal(t, time.UTC, c.FirstArrival.Location())
		require.InDelta(t, float64(datagrams-1)*perDatagram, c.DurationMs, 0.01)
		require.InDelta(t, tBitrate, c.Bitrate, 200)
		require.InDelta(t, perDatagram, c.InterArrivalMs.Min, 0.002)
		require.InDelta(t, perDatagram, c.InterArrivalMs.Avg, 0.002)
		require.InDelta(t, perDatagram, c.InterArrivalMs.Max, 0.002)
		require.Nil(t, c.RTP)
		require.Empty(t, c.OtherFlows)
		require.Empty(t, rep.Warnings)
		require.Equal(t, int64(len(data)/188), rep.Transport.Packets)
		require.Equal(t, 188, rep.Transport.PacketSize)

		// A packet with a PCR comes with its datagram, which is up to the
		// time of six packets from its own. Where the PCR lies in its
		// datagram changes with time, which the fitted clock follows a little.
		a := rep.Programs[0].PCR.Arrival
		require.NotNil(t, a)
		require.Less(t, a.MaxEarlyMs, perDatagram)
		require.Less(t, a.MaxLateMs, perDatagram)
		require.Greater(t, a.MaxEarlyMs+a.MaxLateMs, perDatagram/2)
		require.InDelta(t, 0, *a.ClockOffsetPPM, 20)
	})

	t.Run("a packet in a datagram", func(t *testing.T) {
		// With every packet in a datagram of its own, the arrival times are
		// those of the PCR, to the microsecond of the capture.
		frames := captureBy(1, data, tBitrate, captureDst, false, nil)
		rep := analyzeCapture(t, pcaptest.Pcap(pcaptest.LinkEthernet, frames...), "", InfoOptions{})
		require.Equal(t, int64(len(data)/188), rep.Capture.Datagrams)
		a := rep.Programs[0].PCR.Arrival
		require.Less(t, a.MaxEarlyMs, 0.002)
		require.Less(t, a.MaxLateMs, 0.002)
		require.InDelta(t, 0, *a.ClockOffsetPPM, 0.1)
		require.InDelta(t, tBitrate, rep.Capture.Bitrate, 5)
	})

	t.Run("jitter and a clock that differs", func(t *testing.T) {
		// The clock of the capture runs 100 ppm slow, so the PCR runs fast
		// by it. One datagram in the middle is held for 20 ms, and the two
		// after it come right behind it.
		const size = 7 * 188
		held := int(datagrams / 2)
		sent := func(n int) float64 { return float64(n*size*8) / tBitrate * float64(time.Second) }
		frames := captureOf(data, tBitrate, otherDst, true, func(n int) time.Duration {
			d := time.Duration(-sent(n) * 100e-6)
			if n >= held && n < held+3 {
				d += time.Duration(sent(held)-sent(n)) + 20*time.Millisecond + time.Duration(n-held)*10*time.Microsecond
			}
			return d
		})
		// Two datagrams are lost, and a flow of something else comes first.
		frames = append(frames[:100], frames[102:]...)
		first := pcaptest.Packet{Time: captureStart.Add(-time.Second),
			Data: pcaptest.Ethernet(pcaptest.UDP(captureSrc, captureDst, []byte("not a transport stream")))}
		frames = append([]pcaptest.Packet{first}, frames...)
		rep := analyzeCapture(t, pcaptest.PcapNG(pcaptest.LinkEthernet, frames...), "", InfoOptions{})
		c := rep.Capture
		require.Equal(t, "pcapng", c.Format)
		require.Equal(t, "239.1.1.2:5004", c.Destination)
		require.Equal(t, datagrams-2, c.Datagrams)
		require.Equal(t, &RTPInfo{PayloadType: 33, SSRC: 0x12345678, LostDatagrams: 2}, c.RTP)
		require.Equal(t, []FlowInfo{{Source: "10.0.0.1:4000", Destination: "239.1.1.1:5000", Datagrams: 1, Bytes: 22}},
			c.OtherFlows)
		require.InDelta(t, 20+perDatagram, c.InterArrivalMs.Max, 0.01)
		require.Contains(t, rep.Warnings, "2 datagrams missing by the RTP sequence numbers")
		require.Positive(t, rep.Transport.ContinuityErrors)

		a := rep.Programs[0].PCR.Arrival
		require.InDelta(t, 100, *a.ClockOffsetPPM, 20)
		// A PCR in the datagram that is held is 20 ms late, and one in those
		// behind it less.
		require.Less(t, a.MaxLateMs, 20+perDatagram)
		require.InDelta(t, 0.010, c.InterArrivalMs.Min, 0.002)
		require.Less(t, a.MaxEarlyMs, perDatagram)
	})

	t.Run("short", func(t *testing.T) {
		// Less than ten seconds give the jitter, and no clock offset.
		frames := captureOf(data[:len(data)/4], tBitrate, captureDst, false, nil)
		rep := analyzeCapture(t, pcaptest.Pcap(pcaptest.LinkEthernet, frames...), "5000", InfoOptions{})
		a := rep.Programs[0].PCR.Arrival
		require.NotNil(t, a)
		require.Nil(t, a.ClockOffsetPPM)
	})

	t.Run("faults of the capture", func(t *testing.T) {
		frames := captureOf(data[:len(data)/4], tBitrate, captureDst, false, nil)
		cut := frames[10]
		cut.Data = cut.Data[:200]
		fragment := pcaptest.UDP(captureSrc, otherDst, make([]byte, 100))
		fragment[6] = 0x20
		// The last packet is the one that the file ends inside.
		frames = append(frames, cut, pcaptest.Packet{Time: captureStart, Data: pcaptest.Ethernet(fragment)}, frames[0])
		file := pcaptest.Pcap(pcaptest.LinkEthernet, frames...)
		rep := analyzeCapture(t, file[:len(file)-3], "", InfoOptions{})
		require.Equal(t, int64(1), rep.Capture.CutDatagrams)
		require.Equal(t, int64(1), rep.Capture.Fragments)
		for _, part := range []string{"1 datagram of the capture not captured in full", "1 IP fragment of", "ends inside a packet"} {
			require.True(t, anyHas(rep.Warnings, part), part)
		}
	})

	t.Run("no flow", func(t *testing.T) {
		frames := captureOf(data[:10*7*188], tBitrate, captureDst, false, nil)
		src, err := NewSource(bytes.NewReader(pcaptest.Pcap(pcaptest.LinkEthernet, frames...)), pcap.Filter{Port: 1234})
		require.NoError(t, err)
		_, err = AnalyzeInfo(context.Background(), src, InfoOptions{})
		require.ErrorIs(t, err, pcap.ErrNoFlow)
	})
}

// TestArrivalFit compares the jitter that is found from the convex hulls
// with that of all the points.
func TestArrivalFit(t *testing.T) {
	const step = 40 * pcrPerMs
	var f arrivalFit
	var xs, ys []float64
	seed := uint32(1)
	add := func(i int, arrival time.Time, follows bool) {
		f.add(arrival, step, follows)
		xs = append(xs, arrival.Sub(captureStart).Seconds())
		ys = append(ys, xs[len(xs)-1]-float64(i)*0.040)
	}
	require.Nil(t, f.info())
	const n = 2000
	for i := range n {
		// The capture clock is 50 ppm fast, and the arrival times scatter
		// by up to a millisecond, with one PCR 3 ms early and one 5 ms late.
		seed = seed*1664525 + 1013904223
		jitter := time.Duration(seed>>12)%(2*time.Millisecond) - time.Millisecond
		switch i {
		case 700:
			jitter = -3 * time.Millisecond
		case 1300:
			jitter = 5 * time.Millisecond
		}
		due := time.Duration(float64(i) * 40e6 * (1 + 50e-6))
		add(i, captureStart.Add(due+jitter), i > 0)
		if i == 1 {
			require.Nil(t, f.info(), "two points lie on a line")
		}
	}
	info := f.info()
	require.NotNil(t, info)

	// The line of least squares and the residuals, from all the points.
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx, sy, sxx, sxy = sx+xs[i], sy+ys[i], sxx+xs[i]*xs[i], sxy+xs[i]*ys[i]
	}
	slope := (n*sxy - sx*sy) / (n*sxx - sx*sx)
	offset := (sy - slope*sx) / n
	early, late := 0.0, 0.0
	for i := range xs {
		r := ys[i] - offset - slope*xs[i]
		early, late = max(early, -r), max(late, r)
	}
	require.InDelta(t, early*1000, info.MaxEarlyMs, 0.001)
	require.InDelta(t, late*1000, info.MaxLateMs, 0.001)
	require.InDelta(t, 3, info.MaxEarlyMs, 1.1)
	require.InDelta(t, 5, info.MaxLateMs, 1.1)
	require.InDelta(t, -50, *info.ClockOffsetPPM, 1)
	// The hulls hold few of the points.
	require.Less(t, len(f.upper)+len(f.lower), 100)

	// A time that goes back is left out, but its PCR counts for the ones
	// after it, and a PCR that does not follow the one before is taken to
	// come when it is due.
	before := *info
	f.add(f.last.Add(-time.Millisecond), step, true)
	f.add(f.last.Add(80*time.Millisecond), step, true)
	f.add(f.last.Add(40*time.Millisecond), 1<<40, false)
	f.add(f.last.Add(40*time.Millisecond), step, true)
	after := f.info()
	require.InDelta(t, before.MaxLateMs, after.MaxLateMs, 0.01)
	require.InDelta(t, before.MaxEarlyMs, after.MaxEarlyMs, 0.01)
	require.Equal(t, int64(n+3), f.n)

	// Of the points at one time, the outer ones are kept.
	var upper, lower []point
	for _, p := range []point{{0, 0}, {1, 0}, {1, 2}, {1, -4}, {1, 3}, {1, 1}, {2, 0}, {3, -2}, {3, 2}} {
		upper, lower = addToHull(upper, p, 1), addToHull(lower, p, -1)
	}
	require.Equal(t, []point{{0, 0}, {1, 3}, {3, 2}}, upper)
	require.Equal(t, []point{{0, 0}, {1, -4}, {3, -2}}, lower)

	// A few seconds give the jitter and no clock offset.
	var short arrivalFit
	for i := range 100 {
		short.add(captureStart.Add(time.Duration(i)*40*time.Millisecond+time.Duration(i%3)*time.Millisecond), step, i > 0)
	}
	info = short.info()
	require.InDelta(t, 1, info.MaxEarlyMs, 0.1)
	require.InDelta(t, 1, info.MaxLateMs, 0.1)
	require.Nil(t, info.ClockOffsetPPM)
}
