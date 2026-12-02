package internal

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

// The options of mp2ts-nallister and of mp2ts-pslister.
var (
	nalListing = ListOptions{Pictures: true, Summary: true}
	psListing  = ListOptions{ParameterSets: true, PSDetails: true}
)

func listVideo(t *testing.T, data []byte, opts ListOptions, indent, text bool) string {
	t.Helper()
	var out bytes.Buffer
	err := ListVideo(context.Background(), ts.NewReader(bytes.NewReader(data)), NewRecordWriter(&out, indent, text), opts)
	require.NoError(t, err)
	return out.String()
}

// records reads the JSON records of a listing that have the member.
func records(t *testing.T, listing, member string) []map[string]any {
	t.Helper()
	var recs []map[string]any
	for line := range strings.Lines(listing) {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if _, ok := rec[member]; ok {
			recs = append(recs, rec)
		}
	}
	return recs
}

// TestListGolden lists the test streams as mp2ts-nallister and mp2ts-pslister do.
func TestListGolden(t *testing.T) {
	with := func(o ListOptions, change func(*ListOptions)) ListOptions {
		change(&o)
		return o
	}
	cases := []struct {
		name, file   string
		opts         ListOptions
		indent, text bool
	}{
		{"nalus_bbb_1s.txt", "bbb_1s", nalListing, false, false},
		{"nalus_bbb_1s_sei.txt", "bbb_1s", with(nalListing, func(o *ListOptions) { o.SEIDetails, o.MaxPictures = true, 3 }),
			true, false},
		{"nalus_bbb_1s_text.txt", "bbb_1s", with(nalListing, func(o *ListOptions) { o.ParameterSets = true }), false, true},
		{"nalus_obs_hevc_aac.txt", "obs_hevc_aac", with(nalListing, func(o *ListOptions) { o.SEIDetails = true }),
			false, false},
		{"nalus_obs_hevc_aac_text.txt", "obs_hevc_aac", nalListing, false, true},
		{"nalus_avc_with_time_waitps.txt", "avc_with_time", with(nalListing, func(o *ListOptions) { o.WaitForPS = true }),
			false, true},
		{"nalus_mpeg2_open_mp2_text.txt", "mpeg2_open_mp2", nalListing, false, true},
		{"ps_avc_with_time.txt", "avc_with_time", psListing, true, false},
		{"ps_obs_hevc_aac.txt", "obs_hevc_aac", psListing, true, false},
		{"ps_bbb_1s_text.txt", "bbb_1s", with(psListing, func(o *ListOptions) { o.PSDetails = false }), false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + c.file + ".ts")
			require.NoError(t, err)
			compareUpdateGolden(t, listVideo(t, data, c.opts, c.indent, c.text), "testdata/golden_"+c.name, *update)
		})
	}
}

func TestListPictures(t *testing.T) {
	data := buildStream(t, streamOptions{})
	listing := listVideo(t, data, nalListing, false, false)
	streams := records(t, listing, "kind")
	require.Len(t, streams, 3)
	require.Equal(t, map[string]any{"pid": float64(tVideoPID), "kind": "video", "codec": "avc",
		"streamType": float64(0x1b)}, streams[0])
	pictures := records(t, listing, "size")
	require.Len(t, pictures, 75)
	summary := records(t, listing, "summary")
	require.Len(t, summary, 1)
	require.Equal(t, float64(75), summary[0]["summary"].(map[string]any)["pictures"])

	// -max ends the listing, and the summary is of the pictures that were listed.
	listing = listVideo(t, data, ListOptions{Pictures: true, Summary: true, MaxPictures: 10}, false, false)
	require.Len(t, records(t, listing, "size"), 10)
	require.Equal(t, float64(10), records(t, listing, "summary")[0]["summary"].(map[string]any)["pictures"])

	// Another PID than the video's lists no pictures.
	listing = listVideo(t, data, ListOptions{Pictures: true, PIDs: []int{tAudioPID}}, false, false)
	require.Empty(t, records(t, listing, "size"))
	listing = listVideo(t, data, ListOptions{Pictures: true, PIDs: []int{tVideoPID}}, false, false)
	require.Len(t, records(t, listing, "size"), 75)
}

// TestListFieldPictures lists H.264 field pictures: each PES is a field, and
// the pictures before the first parameter sets have a type but no picture
// order count.
func TestListFieldPictures(t *testing.T) {
	data := buildStream(t, streamOptions{fields: true})
	opts := nalListing
	opts.ParameterSets = true
	listing := listVideo(t, data, opts, false, false)
	pictures := records(t, listing, "size")
	require.Len(t, pictures, 150)
	require.Equal(t, "P", pictures[0]["type"])
	require.NotContains(t, pictures[0], "poc")
	require.Equal(t, "I", pictures[10]["type"])
	require.Equal(t, float64(0), pictures[10]["poc"])
	require.Equal(t, "P", pictures[11]["type"])
	require.Equal(t, float64(1), pictures[11]["poc"])
	sets := records(t, listing, "parameterSet")
	require.Len(t, sets, 2)
	require.Equal(t, "SPS", sets[0]["parameterSet"])
	require.Equal(t, "PPS", sets[1]["parameterSet"])
	require.NotContains(t, sets[0], "details")

	waited := opts
	waited.WaitForPS = true
	require.Len(t, records(t, listVideo(t, data, waited, false, false), "size"), 140)

	// Both fields of a frame in one PES are two pictures.
	idr := h264FieldAccessUnit(true, false, 0, 0, 300)
	second := h264FieldAccessUnit(false, true, 0, 1, 300)
	v := &listedVideo{codec: CODEC_AVC, ps: newParamSets(CODEC_AVC)}
	rec := PictureRecord{PID: 256}
	(&videoLister{out: NewRecordWriter(&bytes.Buffer{}, false, false)}).readNALUs(v, append(idr, second...), &rec)
	require.Equal(t, "IP", rec.Type)
	require.Equal(t, 0, *rec.POC)
	var types []string
	for _, n := range rec.NALUs {
		types = append(types, n.Type)
	}
	require.Equal(t, []string{"AUD_9", "SPS_7", "PPS_8", "SEI_6", "IDR_5", "AUD_9", "SEI_6", "NonIDR_1"}, types)
}

func TestNALURuns(t *testing.T) {
	// Four slices of a picture and two filler NAL units are an entry each.
	slice := []byte{0, 0, 1, 0x41, 0x9a, 0x00, 0x11}
	first := []byte{0, 0, 1, 0x41, 0x88, 0x80}
	filler := []byte{0, 0, 1, 0x0c, 0xff, 0x80}
	var es []byte
	for _, n := range [][]byte{{0, 0, 1, 0x09, 0xf0}, first, slice, slice, slice, filler, filler} {
		es = append(es, n...)
	}
	rec := PictureRecord{}
	v := &listedVideo{codec: CODEC_AVC, ps: newParamSets(CODEC_AVC)}
	(&videoLister{}).readNALUs(v, es, &rec)
	require.Equal(t, []NALURecord{{Type: "AUD_9", Len: 2}, {Type: "NonIDR_1", Count: 4, Len: 3 + 3*4},
		{Type: "FILL_12", Count: 2, Len: 6}}, rec.NALUs)
	require.Equal(t, "256 size=0 nalus=AUD_9,NonIDR_1x4,FILL_12x2", PictureRecord{PID: 256, NALUs: rec.NALUs}.Text())
}

func TestPictureType(t *testing.T) {
	var p pictureType
	require.Empty(t, p.String())
	p.add("I")
	require.Equal(t, "I", p.String())
	p.add("P")
	p.add("I")
	require.Equal(t, "P", p.String())
	p.add("B")
	p.add("SP")
	require.Equal(t, "B", p.String())
	var si pictureType
	si.add("SI")
	si.add("unknown")
	require.Equal(t, "I", si.String())
}

func TestParamSets(t *testing.T) {
	ps := newParamSets(CODEC_AVC)
	sps, pps := h264FieldSPS()[4:], h264FieldPPS()[4:]
	require.Equal(t, "SPS", ps.kindOf(sps))
	require.Equal(t, "PPS", ps.kindOf(pps))
	require.Empty(t, ps.kindOf([]byte{0x65, 0}))

	// A PPS before its SPS waits.
	require.Nil(t, ps.add(256, "PPS", pps))
	require.False(t, ps.complete())
	rec := ps.add(256, "SPS", sps)
	require.NotNil(t, rec)
	require.Equal(t, "SPS", rec.ParameterSet)
	require.Equal(t, len(sps), rec.Length)
	require.NotNil(t, rec.Details)
	require.Empty(t, rec.Error)
	require.NotNil(t, ps.add(256, "PPS", pps))
	require.True(t, ps.complete())
	// The same again is not new, a changed one is.
	require.Nil(t, ps.add(256, "SPS", sps))
	require.Nil(t, ps.add(256, "PPS", pps))
	changed := append([]byte(nil), sps...)
	changed[3]++ // level_idc
	require.NotNil(t, ps.add(256, "SPS", changed))
	// One that does not parse is recorded once, with the error.
	bad := ps.add(256, "SPS", sps[:3])
	require.NotNil(t, bad)
	require.NotEmpty(t, bad.Error)
	require.Nil(t, ps.add(256, "SPS", sps[:3]))

	hevcPS := newParamSets(CODEC_HEVC)
	require.Equal(t, "VPS", hevcPS.kindOf([]byte{0x40, 1}))
	require.Equal(t, "SPS", hevcPS.kindOf([]byte{0x42, 1}))
	require.Equal(t, "PPS", hevcPS.kindOf([]byte{0x44, 1}))
	require.Empty(t, hevcPS.kindOf([]byte{0x26, 1}))
	require.False(t, hevcPS.complete())
}

// ancPacket builds an ancillary data packet of SMPTE ST 2038.
func ancPacket(cNotY bool, line, offset int, did, sdid byte, words ...byte) []byte {
	var bits []bool
	put := func(v, n int) {
		for k := n - 1; k >= 0; k-- {
			bits = append(bits, v>>k&1 == 1)
		}
	}
	put(0, 6)
	c := 0
	if cNotY {
		c = 1
	}
	put(c, 1)
	put(line, 11)
	put(offset, 12)
	put(0x200|int(did), 10)
	put(0x100|int(sdid), 10)
	put(0x200|len(words), 10)
	for _, w := range words {
		put(0x100|int(w), 10)
	}
	put(0x155, 10) // checksum_word
	for len(bits)%8 != 0 {
		bits = append(bits, true)
	}
	out := make([]byte, len(bits)/8)
	for i, b := range bits {
		if b {
			out[i/8] |= 0x80 >> (i % 8)
		}
	}
	return out
}

func TestParseANC(t *testing.T) {
	afd := ancPacket(false, 11, 0, 0x41, 0x05, 1, 2, 3, 4, 5, 6, 7, 8)
	cc := ancPacket(true, 1125, 4000, 0x61, 0x01, 9)
	unknown := ancPacket(false, 9, 0, 0x99, 0x00)
	payload := append(append(append(append([]byte(nil), afd...), cc...), unknown...), 0xff, 0xff, 0xff)
	entries, problem := parseANC(payload)
	require.Empty(t, problem)
	require.Equal(t, []ANCEntry{
		{LineNr: 11, DID: 0x41, SDID: 0x05, DataCount: 8, Type: "AFD and Bar Data"},
		{LineNr: 1125, HorOffset: 4000, CNotY: true, DID: 0x61, SDID: 0x01, DataCount: 1,
			Type: "EIA 708B Data mapping into VANC space"},
		{LineNr: 9, DID: 0x99},
	}, entries)

	entries, problem = parseANC(nil)
	require.Empty(t, problem)
	require.Empty(t, entries)
	entries, problem = parseANC(afd[:len(afd)-3])
	require.Contains(t, problem, "cut short")
	require.Empty(t, entries)
	entries, problem = parseANC(append(append([]byte(nil), afd...), 0x40, 0, 0, 0, 0, 0, 0, 0, 0))
	require.Contains(t, problem, "not zero")
	require.Len(t, entries, 1)
	require.Equal(t, `300 pts=90000 anc[line=11 offset=0 did=0x41 sdid=0x05 count=8 "AFD and Bar Data"]`,
		ANCRecord{PID: 300, PTS: new(int64(90000)), Entries: entries[:1]}.Text())
}

// ancStream is a transport stream with a video stream and a SMPTE ST 2038
// stream that has a PES for each picture.
func ancStream(t *testing.T) []byte {
	t.Helper()
	const ancPID = 0x12c
	pmt := []byte{0xe1, 0x00, 0xf0, 0, 0x1b, 0xe1, 0x00, 0xf0, 0,
		0x06, 0xe0 | ancPID>>8, ancPID & 0xff, 0xf0, 6, 0x05, 4, 'V', 'A', 'N', 'C'}
	var data []byte
	add := func(packets [][]byte) {
		for _, p := range packets {
			data = append(data, p...)
		}
	}
	add(tsPackets(0, append([]byte{0}, psiSection(0x00, 1, []byte{0, 1, 0xf0, 0x00})...)))
	add(tsPackets(0x1000, append([]byte{0}, psiSection(0x02, 1, pmt)...)))
	for i := range 3 {
		pts := int64(90000 + i*3600)
		add(pesPackets(0x100, 0xe0, pts, -1, h264AccessUnit(i == 0, 400)))
		add(pesPackets(ancPID, 0xbd, pts, -1, append(ancPacket(false, 9+i, 0, 0x60, 0x60, 1, 2), 0xff)))
	}
	return data
}

func TestListANC(t *testing.T) {
	data := ancStream(t)
	opts := nalListing
	opts.ANC = true
	listing := listVideo(t, data, opts, false, false)
	anc := records(t, listing, "entries")
	require.Len(t, anc, 3)
	require.Equal(t, map[string]any{"pid": float64(0x12c), "pts": float64(93600), "entries": []any{map[string]any{
		"lineNr": float64(10), "horOffset": float64(0), "did": float64(0x60), "sdid": float64(0x60),
		"dataCount": float64(2), "type": "ATC - Ancillary Timecode"}}}, anc[1])
	require.Equal(t, "smpte-2038", records(t, listing, "kind")[1]["codec"])
	require.Len(t, records(t, listing, "size"), 3)
	// Without the option the ancillary data is not listed.
	require.Empty(t, records(t, listVideo(t, data, nalListing, false, false), "entries"))
}

func extract(t *testing.T, data []byte, opts ExtractOptions) ([]byte, string, error) {
	t.Helper()
	var es, info bytes.Buffer
	err := ExtractES(context.Background(), ts.NewReader(bytes.NewReader(data)), &es, NewRecordWriter(&info, false, false), opts)
	return es.Bytes(), info.String(), err
}

func TestExtractES(t *testing.T) {
	data := buildStream(t, streamOptions{})
	idr := h264AccessUnit(true, 12000)
	other := h264AccessUnit(false, 3000)

	// By default the first video stream, from its first IDR with parameter sets:
	// the stream starts five frames before it.
	es, info, err := extract(t, data, ExtractOptions{WaitForPS: true})
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(es, idr))
	require.Len(t, es, 3*len(idr)+67*len(other))
	require.Len(t, records(t, info, "kind"), 3)
	require.Equal(t, []map[string]any{{"pid": float64(tVideoPID), "extractedPes": float64(70), "bytes": float64(len(es))}},
		records(t, info, "extractedPes"))

	es, _, err = extract(t, data, ExtractOptions{})
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(es, other))
	require.Len(t, es, 3*len(idr)+72*len(other))

	// An audio stream is extracted whole.
	es, _, err = extract(t, data, ExtractOptions{PID: tAudioPID, WaitForPS: true})
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(es, adtsHeader(tAudioFrameSize)))
	require.Zero(t, len(es)%tAudioFrameSize)
	require.Greater(t, len(es), 100*tAudioFrameSize)

	_, _, err = extract(t, data, ExtractOptions{PID: 999})
	require.ErrorContains(t, err, "PID 999 is not a stream of any program")
	_, _, err = extract(t, buildStream(t, streamOptions{scte35: true}), ExtractOptions{PID: tSCTE35PID})
	require.ErrorContains(t, err, "carries sections")
	_, _, err = extract(t, make([]byte, 1000), ExtractOptions{})
	require.ErrorIs(t, err, ts.ErrNoSync)

	// A stream without video, and one whose video never has parameter sets.
	audioOnly := []byte{0xe1, 0x01, 0xf0, 0, 0x0f, 0xe1, 0x01, 0xf0, 0}
	var noVideo, noPS []byte
	for _, p := range append(tsPackets(0, append([]byte{0}, psiSection(0x00, 1, []byte{0, 1, 0xf0, 0x00})...)),
		tsPackets(0x1000, append([]byte{0}, psiSection(0x02, 1, audioOnly)...))...) {
		noVideo = append(noVideo, p...)
	}
	_, _, err = extract(t, noVideo, ExtractOptions{})
	require.ErrorContains(t, err, "no video stream found")
	_, _, err = extract(t, noVideo, ExtractOptions{PID: 0x101})
	require.ErrorContains(t, err, "no PES packets found on PID 257")
	video := []byte{0xe1, 0x00, 0xf0, 0, 0x1b, 0xe1, 0x00, 0xf0, 0}
	for _, packets := range [][][]byte{
		tsPackets(0, append([]byte{0}, psiSection(0x00, 1, []byte{0, 1, 0xf0, 0x00})...)),
		tsPackets(0x1000, append([]byte{0}, psiSection(0x02, 1, video)...)),
		pesPackets(0x100, 0xe0, 90000, -1, other),
		pesPackets(0x100, 0xe0, 93600, -1, other),
	} {
		for _, p := range packets {
			noPS = append(noPS, p...)
		}
	}
	_, _, err = extract(t, noPS, ExtractOptions{WaitForPS: true})
	require.ErrorContains(t, err, "no parameter sets found")
}

func TestStartsDecoding(t *testing.T) {
	require.True(t, startsDecoding(ts.CodecAVC, h264AccessUnit(true, 100)))
	require.False(t, startsDecoding(ts.CodecAVC, h264AccessUnit(false, 100)))
	require.True(t, startsDecoding(ts.CodecHEVC, h265AccessUnit(true, 200)))
	require.False(t, startsDecoding(ts.CodecHEVC, h265AccessUnit(false, 200)))
	require.True(t, startsDecoding(ts.CodecMPEG2Video, []byte{0, 0, 1, 0xb3, 1, 2, 3, 4, 0, 0, 1, 0}))
	require.False(t, startsDecoding(ts.CodecMPEG2Video, []byte{0, 0, 1, 0, 1, 2}))
	require.True(t, startsDecoding(ts.CodecAAC, nil))
}

// failingWriter fails after a number of bytes.
type failingWriter struct{ left int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.left -= len(p); w.left < 0 {
		return 0, errors.New("disk full")
	}
	return len(p), nil
}

func TestWriteErrors(t *testing.T) {
	data := buildStream(t, streamOptions{})
	src := func() ts.Source { return ts.NewReader(bytes.NewReader(data)) }
	err := ExtractES(context.Background(), src(), &failingWriter{left: 20000}, NewRecordWriter(&bytes.Buffer{}, false, false),
		ExtractOptions{})
	require.ErrorContains(t, err, "disk full")
	err = ListVideo(context.Background(), src(), NewRecordWriter(&failingWriter{left: 2000}, false, false), nalListing)
	require.ErrorContains(t, err, "disk full")
	err = ListVideo(context.Background(), src(), NewRecordWriter(&failingWriter{left: 200}, false, true), nalListing)
	require.ErrorContains(t, err, "disk full")
}

func TestRecordText(t *testing.T) {
	require.Equal(t, "256 stream video avc eng", StreamRecord{PID: 256, Kind: "video", Codec: "avc", Language: "eng"}.Text())
	require.Equal(t, "300 stream data private PES data (0x06)", StreamRecord{PID: 300, Kind: "data", StreamType: 6}.Text())
	require.Equal(t, "256 SPS 0 length=2 6742", ParameterSetRecord{PID: 256, ParameterSet: "SPS", Hex: "6742", Length: 2}.Text())
	require.Equal(t, "PicTiming", shortSEIName("SEIPicTimingType (1)"))
	require.Equal(t, "256 pts=10 dts=5 type=I rai poc=2 qp=30 size=7 nalus=SEI_6[PicTiming,RecoveryPoint]",
		PictureRecord{PID: 256, PTS: new(int64(10)), DTS: new(int64(5)), Type: "I", RAI: true, POC: new(2), QP: new(30),
			Size: 7, NALUs: []NALURecord{{Type: "SEI_6", Len: 5, SEI: []SEIRecord{{Msg: "SEIPicTimingType (1)"},
				{Msg: "SEIRecoveryPointType (6)"}}}}}.Text())
	require.Equal(t, "256 type=B temporalRef=3 size=9", PictureRecord{PID: 256, Type: "B", TemporalRef: new(3), Size: 9}.Text())
	require.Equal(t, "256 summary: 2 pictures, 25 fps",
		VideoSummaryRecord{PID: 256, Video: &VideoInfo{Pictures: 2, FrameRate: "25"}}.Text())
}

func TestParsePIDs(t *testing.T) {
	pids, err := ParsePIDs("256, 257 8191")
	require.NoError(t, err)
	require.Equal(t, []int{256, 257, 8191}, pids)
	pids, err = ParsePIDs("")
	require.NoError(t, err)
	require.Empty(t, pids)
	for _, bad := range []string{"abc", "8192", "-1", "256;257"} {
		_, err = ParsePIDs(bad)
		require.Error(t, err, bad)
	}
}
