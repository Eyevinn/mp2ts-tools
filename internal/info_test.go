package internal

import (
	"bytes"
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

func analyze(t *testing.T, data []byte, opts InfoOptions) *InfoReport {
	t.Helper()
	rep, err := AnalyzeInfo(context.Background(), ts.NewReader(bytes.NewReader(data)), opts)
	require.NoError(t, err)
	return rep
}

// TestInfoGolden describes the test streams as mp2ts-info does, as JSON and as
// text.
func TestInfoGolden(t *testing.T) {
	for _, name := range []string{"80s_with_ad", "avc_aac_cbr", "avc_with_time", "bbb_1s", "mpeg2_open_mp2",
		"obs_hevc_aac"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + name + ".ts")
			require.NoError(t, err)
			rep := analyze(t, data, InfoOptions{SCTE35: true})
			var js, text bytes.Buffer
			require.NoError(t, WriteJSON(&js, rep, true))
			compareUpdateGolden(t, js.String(), "testdata/golden_info_"+name+".json", *update)
			require.NoError(t, rep.WriteText(&text))
			compareUpdateGolden(t, text.String(), "testdata/golden_info_"+name+".txt", *update)

			// On one line it is the same document.
			var line bytes.Buffer
			require.NoError(t, WriteJSON(&line, rep, false))
			require.Equal(t, 1, strings.Count(line.String(), "\n"))
		})
	}
}

func stream(t *testing.T, rep *InfoReport, pid int) *StreamInfo {
	t.Helper()
	for i := range rep.Programs {
		for j := range rep.Programs[i].Streams {
			if s := &rep.Programs[i].Streams[j]; s.PID == pid {
				return s
			}
		}
	}
	require.Failf(t, "no stream", "PID %d", pid)
	return nil
}

// TestInfoMeasures checks what mp2ts-info measures against a stream that is
// built to known values.
func TestInfoMeasures(t *testing.T) {
	const seconds = 4
	data := buildStream(t, streamOptions{seconds: seconds, scte35: true, data: true, secondProgram: true})
	rep := analyze(t, data, InfoOptions{SCTE35: true})

	tr := rep.Transport
	require.Equal(t, 188, tr.PacketSize)
	require.Equal(t, int64(len(data)/188), tr.Packets)
	require.False(t, tr.Partial)
	require.Equal(t, uint16(1), *tr.TransportStreamID)
	require.InDelta(t, tBitrate, tr.Bitrate, 1)
	// The time between the first PCR and the last is a little less than the
	// whole stream.
	require.InDelta(t, 1000*float64(len(data))*8/tBitrate, tr.DurationMs, 100)
	require.Zero(t, tr.ContinuityErrors)
	require.Positive(t, tr.NullPercent)

	require.Len(t, rep.Programs, 2)
	p := rep.Programs[0]
	require.Equal(t, uint16(1), p.Number)
	require.Equal(t, tPMTPID, p.PMTPID)
	require.Equal(t, tVideoPID, p.PCRPID)
	require.NotNil(t, p.PCR)
	require.Less(t, p.PCR.IntervalMs.Max, 41.0)
	require.Zero(t, p.PCR.Discontinuities)
	require.Len(t, p.Streams, 5)
	require.Empty(t, rep.Programs[1].Streams)
	require.Contains(t, rep.Warnings, "no PMT found for program 2 on PID 4112")

	video := stream(t, rep, tVideoPID)
	require.Equal(t, "video", video.Kind)
	require.Equal(t, "avc", video.Codec)
	require.Equal(t, int64(seconds*25), video.PES)
	require.Equal(t, int64(seconds*25), video.Video.Pictures)
	require.Equal(t, "25", video.Video.FrameRate)
	require.Equal(t, map[string]int64{"closed-gop": seconds}, video.Video.AccessPoints)
	require.Equal(t, &Range{Min: 1000, Avg: 1000, Max: 1000}, video.Video.GOPMs)
	// Pictures are shown two frame periods after they are decoded.
	require.Equal(t, int64(tStartPTS+2*tFrameTicks), *video.FirstPTS)
	require.InDelta(t, seconds*1000-40, video.DurationMs, 0.001)
	// The muxer sends each picture 400 ms before its decoding time.
	require.InDelta(t, 400, video.DTSMinusPCRMs.Avg, 20)
	require.Positive(t, video.DTSMinusPCRMs.Min)

	audio := stream(t, rep, tAudioPID)
	require.Equal(t, "audio", audio.Kind)
	require.Equal(t, "aac", audio.Codec)
	require.Equal(t, 48000, audio.Audio.SampleRate)
	require.Equal(t, tAudioFramesPerPES, audio.Audio.FramesPerPES)
	require.Equal(t, 21.333, audio.Audio.FrameMs)
	require.Equal(t, 1, stream(t, rep, tAudio2PID).Audio.FramesPerPES)

	other := stream(t, rep, tDataPID)
	require.Equal(t, "data", other.Kind)
	require.Empty(t, other.Codec)
	require.Equal(t, int64(seconds*25), other.PES)

	// The bitrates of the PIDs add up to that of the transport stream.
	var sum int64
	for _, s := range p.Streams {
		sum += s.Bitrate
	}
	for _, o := range rep.OtherPIDs {
		sum += o.Bitrate
	}
	require.InDelta(t, tr.Bitrate, sum, 20)

	cue := stream(t, rep, tSCTE35PID)
	require.Equal(t, "cue", cue.Kind)
	require.Equal(t, int64(len(rep.SCTE35)), cue.Sections)
	require.NotEmpty(t, rep.SCTE35)
	var inserts, signals int
	for _, c := range rep.SCTE35 {
		require.Equal(t, tSCTE35PID, c.PID)
		switch c.Command {
		case "splice_insert":
			inserts++
			require.NotNil(t, c.EventID)
			require.NotNil(t, c.PTS)
		case "time_signal":
			signals++
			require.Len(t, c.Segmentation, 1)
		}
	}
	require.Positive(t, inserts)
	require.Positive(t, signals)

	without := analyze(t, data, InfoOptions{})
	require.Empty(t, without.SCTE35)
	require.Equal(t, cue.Sections, stream(t, without, tSCTE35PID).Sections)
}

func TestInfoVideoKinds(t *testing.T) {
	t.Run("hevc open GOP", func(t *testing.T) {
		rep := analyze(t, buildStream(t, streamOptions{hevc: true}), InfoOptions{})
		v := stream(t, rep, tVideoPID)
		require.Equal(t, "hevc", v.Codec)
		require.Equal(t, map[string]int64{"open-gop": 3}, v.Video.AccessPoints)
	})
	t.Run("59.94 fps", func(t *testing.T) {
		rep := analyze(t, buildStream(t, streamOptions{rate: FrameRate{60000, 1001}, gop: 60}), InfoOptions{})
		require.Equal(t, "60000/1001", stream(t, rep, tVideoPID).Video.FrameRate)
	})
	for _, bottomFirst := range []bool{false, true} {
		order := map[bool]string{false: "top-first", true: "bottom-first"}[bottomFirst]
		t.Run("fields "+order, func(t *testing.T) {
			rep := analyze(t, buildStream(t, streamOptions{fields: true, bottomFirst: bottomFirst}), InfoOptions{})
			v := stream(t, rep, tVideoPID).Video
			// The fields before the first parameter sets cannot be told from frames.
			require.Equal(t, int64(150), v.Pictures)
			require.Equal(t, int64(140), v.FieldPictures)
			require.Equal(t, "25", v.FrameRate)
			require.Equal(t, "interlaced", v.Scan)
			require.Equal(t, order, v.FieldOrder)
		})
	}
}

func TestInfoLimit(t *testing.T) {
	data := buildStream(t, streamOptions{seconds: 4})
	rep := analyze(t, data, InfoOptions{MaxDuration: time.Second})
	require.True(t, rep.Transport.Partial)
	require.InDelta(t, 1000, rep.Transport.DurationMs, 45)
	require.InDelta(t, float64(len(data)/188)/4, float64(rep.Transport.Packets), 400)
	require.InDelta(t, tBitrate, rep.Transport.Bitrate, 1)
}

// interruptedSource cancels its context after a number of packets.
type interruptedSource struct {
	ts.Source
	after  int
	cancel context.CancelFunc
}

func (s *interruptedSource) Next() (*ts.Packet, error) {
	if s.after--; s.after == 0 {
		s.cancel()
	}
	return s.Source.Next()
}

func TestInfoInterrupted(t *testing.T) {
	data := buildStream(t, streamOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	src := &interruptedSource{Source: ts.NewReader(bytes.NewReader(data)), after: 1000, cancel: cancel}
	rep, err := AnalyzeInfo(ctx, src, InfoOptions{})
	require.NoError(t, err)
	require.True(t, rep.Transport.Partial)
	require.Less(t, rep.Transport.Packets, int64(len(data)/188))
	require.GreaterOrEqual(t, rep.Transport.Packets, int64(1000))
	require.Len(t, rep.Programs, 1)
}

func TestInfoErrors(t *testing.T) {
	_, err := AnalyzeInfo(context.Background(), ts.NewReader(bytes.NewReader(make([]byte, 10000))), InfoOptions{})
	require.ErrorContains(t, err, "no TS packets found")
	_, err = AnalyzeInfo(context.Background(), ts.NewReader(strings.NewReader("")), InfoOptions{})
	require.ErrorContains(t, err, "no TS packets found")

	// Packets of a PID that no table lists.
	var data []byte
	for i := range 20 {
		p := bytes.Repeat([]byte{0xff}, 188)
		p[0], p[1], p[2], p[3] = 0x47, 0x01, 0x00, 0x10|byte(i&0xf)
		data = append(data, p...)
	}
	rep := analyze(t, data, InfoOptions{})
	require.Empty(t, rep.Programs)
	require.Equal(t, []OtherPIDInfo{{PID: 256, Packets: 20}}, rep.OtherPIDs)
	require.Equal(t, []string{"no PAT found", "PID 256 has 20 packets and is not listed in any table"}, rep.Warnings)
}

// TestInfoPCRDiscontinuity joins a stream to itself: the PCR steps back, and
// the time is measured on both sides of the step.
func TestInfoPCRDiscontinuity(t *testing.T) {
	data := buildStream(t, streamOptions{seconds: 2})
	rep := analyze(t, append(append([]byte(nil), data...), data...), InfoOptions{})
	require.Equal(t, 1, rep.Programs[0].PCR.Discontinuities)
	require.InDelta(t, tBitrate, rep.Transport.Bitrate, 1)
	require.InDelta(t, 2*1000*float64(len(data))*8/tBitrate, rep.Transport.DurationMs, 200)
	require.Positive(t, rep.Transport.ContinuityErrors)
}

func TestDescribeAudioFrame(t *testing.T) {
	cases := []struct {
		name  string
		codec audioCodec
		frame []byte
		want  AudioInfo
	}{
		{"AAC LC 5.1", audioADTS, []byte{0xff, 0xf1, 0x4d, 0x80, 0x40, 0x1f, 0xfc, 0},
			AudioInfo{SampleRate: 48000, Channels: 6, ChannelLayout: "5.1", Profile: "AAC LC", FrameMs: 21.333}},
		{"MPEG-1 layer II stereo 192 kbit/s", audioMPEG, []byte{0xff, 0xfd, 0xa4, 0x00},
			AudioInfo{SampleRate: 48000, Channels: 2, ChannelLayout: "stereo", Profile: "MPEG-1 Layer 2",
				CodedBitrate: 192000, FrameMs: 24}},
		{"MPEG-1 layer II mono", audioMPEG, []byte{0xff, 0xfd, 0x84, 0xc0},
			AudioInfo{SampleRate: 48000, Channels: 1, ChannelLayout: "mono", Profile: "MPEG-1 Layer 2",
				CodedBitrate: 128000, FrameMs: 24}},
		// AC-3: 48 kHz, frmsizecod 28 (384 kbit/s), bsid 8, acmod 7 (3/2), lfeon.
		{"AC-3 5.1", audioAC3, []byte{0x0b, 0x77, 0, 0, 0x1c, 0x40, 0xe1, 0x00},
			AudioInfo{SampleRate: 48000, Channels: 6, ChannelLayout: "5.1", Profile: "AC-3", CodedBitrate: 384000,
				FrameMs: 32}},
		// AC-3: 48 kHz, frmsizecod 20 (192 kbit/s), bsid 8, acmod 2 (2/0), dsurmod, no lfe.
		{"AC-3 stereo", audioAC3, []byte{0x0b, 0x77, 0, 0, 0x14, 0x40, 0x40, 0x00},
			AudioInfo{SampleRate: 48000, Channels: 2, ChannelLayout: "stereo", Profile: "AC-3", CodedBitrate: 192000,
				FrameMs: 32}},
		// E-AC-3: independent substream 0, frmsiz 383 (768 bytes), 48 kHz, six blocks, acmod 7, lfeon, bsid 16.
		{"E-AC-3 5.1", audioAC3, []byte{0x0b, 0x77, 0x01, 0x7f, 0x3f, 0x80, 0, 0},
			AudioInfo{SampleRate: 48000, Channels: 6, ChannelLayout: "5.1", Profile: "E-AC-3", CodedBitrate: 192000,
				FrameMs: 32}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, ok := parseAudioFrameHeader(c.codec, c.frame)
			require.True(t, ok)
			require.Equal(t, c.want, describeAudioFrame(c.codec, c.frame, h))
		})
	}
}

func TestDescribeMPEG2(t *testing.T) {
	// 720x576, 16:9, 25 fps, 15 Mbit/s; Main profile at Main level, interlaced, 4:2:0.
	seq := []byte{0xb3, 0x2d, 0x02, 0x40, 0x33, 0x24, 0x9f, 0x23, 0x81,
		0, 0, 1, 0xb5, 0x14, 0x82, 0x00, 0x01, 0x00, 0x00}
	v := &videoStats{codec: CODEC_MPEG2V}
	v.describeMPEG2(seq)
	require.Equal(t, VideoInfo{Width: 720, Height: 576, Profile: "Main", Level: "Main", ChromaFormat: "4:2:0",
		BitDepth: 8, DisplayAspectRatio: "16:9", SignalledBitrate: 15_000_000}, v.info)
	require.Equal(t, FrameRate{25, 1}, v.signalledRate)
	require.True(t, v.interlaced)

	// The sequence header alone is MPEG-1.
	v = &videoStats{codec: CODEC_MPEG2V}
	v.describeMPEG2(seq[:9])
	require.Equal(t, "MPEG-1", v.info.Profile)
	require.False(t, v.interlaced)
}

func TestInfoFormatting(t *testing.T) {
	require.Equal(t, "2.50 Mbit/s", bitrateText(2_500_000))
	require.Equal(t, "128 kbit/s", bitrateText(128_000))
	require.Empty(t, bitrateText(0))
	require.Equal(t, "16:9", ratio(1920, 1080))
	require.Empty(t, ratio(0, 1080))
	require.Equal(t, "1 frame", count(1, "frame"))
	require.Equal(t, "3 frames", count(3, "frame"))
	require.Equal(t, "7.1", channelLayout(7, 1))
	require.Equal(t, "BT.2100 HLG", colourName(9, 18, 9))
	require.Empty(t, colourName(2, 2, 2))
	require.Equal(t, FrameRate{30000, 1001}, reduceRate(60000, 2002))
	require.Equal(t, FrameRate{}, reduceRate(0, 1))
	var s spread
	require.Nil(t, s.rangeMs())
	s.add(27_000)
	s.add(81_000)
	require.Equal(t, &Range{Min: 1, Avg: 2, Max: 3}, s.rangeMs())
	require.True(t, math.Abs(ticksToMs(27_000_000)-1000) < 1e-9)
}

// TestInfoDescriptors describes a stream whose PMT has the descriptors that
// tell private streams apart, and an SDT with a name in another character
// table.
func TestInfoDescriptors(t *testing.T) {
	desc := func(tag byte, data ...byte) []byte { return append([]byte{tag, byte(len(data))}, data...) }
	es := func(streamType byte, pid int, descriptors ...[]byte) []byte {
		info := bytes.Join(descriptors, nil)
		return append([]byte{streamType, 0xe0 | byte(pid>>8), byte(pid), 0xf0 | byte(len(info)>>8), byte(len(info))},
			info...)
	}
	programInfo := desc(ts.TagRegistration, 'C', 'U', 'E', 'I')
	pmt := append([]byte{0xe1, 0x00, 0xf0, byte(len(programInfo))}, programInfo...)
	pmt = append(pmt, es(ts.StreamTypeAVC, 0x100,
		desc(ts.TagCaptionService, 0xe1, 'e', 'n', 'g', 0x7f, 0x3f, 0xff),
		desc(0xf0, 0xde, 0xad))...)
	pmt = append(pmt, es(ts.StreamTypeAACADTS, 0x101, desc(ts.TagISO639Language, 'e', 'n', 'g', 3))...)
	pmt = append(pmt, es(ts.StreamTypeAC3, 0x102, desc(ts.TagATSCAC3, 0x08, 0x38, 0x05))...)
	pmt = append(pmt, es(ts.StreamTypePrivatePES, 0x103,
		desc(ts.TagTeletext, 's', 'w', 'e', 0x10, 0x88, 's', 'w', 'e', 0x29, 0x99))...)
	pmt = append(pmt, es(ts.StreamTypePrivatePES, 0x104, desc(ts.TagSubtitling, 'n', 'o', 'r', 0x20, 0, 1, 0, 1))...)
	pmt = append(pmt, es(ts.StreamTypePrivatePES, 0x105, desc(ts.TagRegistration, 'V', 'A', 'N', 'C'))...)
	pmt = append(pmt, es(ts.StreamTypePrivatePES, 0x106)...)
	pmt = append(pmt, es(0xa0, 0x107)...)

	// An SDT with the names in ISO/IEC 8859-9 and in the default table.
	service := desc(ts.TagService, 0x19, 4, 0x05, 'T', 'R', 0xdd, 4, 'S', 'V', 'T', '1')
	sdt := append([]byte{0x00, 0x01, 0xff, 0x00, 0x01, 0xfc, 0x80, byte(len(service))}, service...)

	var data []byte
	for _, packets := range [][][]byte{
		tsPackets(0, append([]byte{0}, psiSection(0x00, 1, []byte{0, 1, 0xf0, 0x00})...)),
		tsPackets(0x1000, append([]byte{0}, psiSection(0x02, 1, pmt)...)),
		tsPackets(0x11, append([]byte{0}, psiSection(0x42, 1, sdt)...)),
	} {
		for _, p := range packets {
			data = append(data, p...)
		}
	}
	rep := analyze(t, data, InfoOptions{})
	var js, text bytes.Buffer
	require.NoError(t, WriteJSON(&js, rep, true))
	compareUpdateGolden(t, js.String(), "testdata/golden_info_descriptors.json", *update)
	require.NoError(t, rep.WriteText(&text))
	compareUpdateGolden(t, text.String(), "testdata/golden_info_descriptors.txt", *update)

	p := rep.Programs[0]
	require.Equal(t, &ts.ServiceInfo{Type: 0x19, TypeName: "H.264/AVC HD digital television", Provider: "TRİ",
		Name: "SVT1"}, p.Service)
	codecs := make(map[int]string)
	for _, s := range p.Streams {
		codecs[s.PID] = s.Kind + " " + s.Codec + " " + s.Language
	}
	require.Equal(t, map[int]string{0x100: "video avc eng", 0x101: "audio aac eng", 0x102: "audio ac-3 ",
		0x103: "subtitle teletext swe", 0x104: "subtitle dvb-subtitles nor", 0x105: "data smpte-2038 ",
		0x106: "data  ", 0x107: "other  "}, codecs)
	require.Equal(t, "dead", stream(t, rep, 0x100).Descriptors[1].Data)
}
