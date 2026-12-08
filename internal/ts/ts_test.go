package ts

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// stream builds n packets of PID 256 with payloads that hold no sync byte.
func stream(n int) [][]byte {
	var ps [][]byte
	for i := range n {
		ps = append(ps, payloadPacket(256, byte(i), false, bytes.Repeat([]byte{byte(i + 1)}, 184)))
	}
	return ps
}

func readAll(t *testing.T, data []byte) (*Reader, [][]byte, error) {
	t.Helper()
	r := NewReader(bytes.NewReader(data))
	var got [][]byte
	for {
		p, err := r.Next()
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return r, got, err
		}
		require.Equal(t, int64(len(got)), p.Index)
		got = append(got, append([]byte(nil), p.Data...))
	}
}

func TestReader(t *testing.T) {
	packets := stream(20)
	plain := join(packets)
	framed := func(before, after int) []byte {
		var b []byte
		for _, p := range packets {
			b = append(b, make([]byte, before)...)
			b = append(b, p...)
			b = append(b, make([]byte, after)...)
		}
		return b
	}
	garbage := bytes.Repeat([]byte{0x11}, 100)
	cases := []struct {
		name       string
		data       []byte
		want       [][]byte
		packetSize int
		skipped    int64
		syncLosses int
	}{
		{"plain", plain, packets, 188, 0, 0},
		{"one packet", plain[:188], packets[:1], 188, 0, 0},
		{"m2ts", framed(4, 0), packets, 192, 0, 0},
		{"204 bytes", framed(0, 16), packets, 204, 0, 0},
		{"garbage first", append(append([]byte(nil), garbage...), plain...), packets, 188, 100, 0},
		{"cut short", plain[:len(plain)-50], packets[:19], 188, 138, 0},
		{"garbage inside", append(append(append([]byte(nil), plain[:10*188]...), garbage...), plain[10*188:]...),
			packets, 188, 100, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, got, err := readAll(t, c.data)
			require.NoError(t, err)
			require.Equal(t, c.want, got)
			require.Equal(t, ReaderStats{PacketSize: c.packetSize, Packets: int64(len(c.want)),
				SkippedBytes: c.skipped, SyncLosses: c.syncLosses}, r.Stats())
		})
	}
}

// TestReaderShortInput reads inputs that end before sync can be probed in
// full: packets are found only when the input ends with one.
func TestReaderShortInput(t *testing.T) {
	packets := stream(3)
	// 'G' is the sync byte. It comes every 19 bytes, which no packet size is
	// a multiple of.
	text := bytes.Repeat([]byte("Go text is not TS. "), 40)

	_, got, err := readAll(t, append(append([]byte(nil), text...), join(packets)...))
	require.NoError(t, err)
	require.Equal(t, packets, got)

	_, got, err = readAll(t, text)
	require.ErrorIs(t, err, ErrNoSync)
	require.Empty(t, got)

	// The last packet lacks a byte.
	r, got, err := readAll(t, join(packets)[:3*188-1])
	require.ErrorIs(t, err, ErrNoSync)
	require.Empty(t, got)
	require.Equal(t, int64(3*188-1), r.Stats().SkippedBytes)
}

func TestReaderNoSync(t *testing.T) {
	_, got, err := readAll(t, bytes.Repeat([]byte{0x11}, 5000))
	require.ErrorIs(t, err, ErrNoSync)
	require.Empty(t, got)

	_, got, err = readAll(t, bytes.Repeat([]byte{0x11}, 2*maxSyncSearch))
	require.ErrorIs(t, err, ErrNoSync)
	require.Empty(t, got)
}

// oneByteReader gives one byte at a time, as a slow pipe may.
type oneByteReader struct{ r io.Reader }

func (o oneByteReader) Read(p []byte) (int, error) { return o.r.Read(p[:1]) }

func TestReaderSmallReads(t *testing.T) {
	packets := stream(12)
	r := NewReader(oneByteReader{bytes.NewReader(join(packets))})
	for i := range packets {
		p, err := r.Next()
		require.NoError(t, err)
		require.Equal(t, packets[i], p.Data)
	}
	_, err := r.Next()
	require.Equal(t, io.EOF, err)
}

func TestPacketFields(t *testing.T) {
	const pcr = 123456789*300 + 17
	b := packet(0x1abc, 7, true, AFRandomAccess|AFDiscontinuity, pcr, []byte{1, 2, 3})
	require.Equal(t, 0x1abc, PID(b))
	require.Equal(t, byte(7), CC(b))
	require.True(t, PUSI(b))
	require.True(t, HasAdaptationField(b))
	require.True(t, HasPayload(b))
	require.False(t, TransportError(b))
	require.Zero(t, Scrambling(b))
	require.Equal(t, byte(AFRandomAccess|AFDiscontinuity|AFPCR), AdaptationFlags(b))
	require.Equal(t, []byte{1, 2, 3}, Payload(b))
	got, ok := PCR(b)
	require.True(t, ok)
	require.Equal(t, uint64(pcr), got)

	plain := payloadPacket(256, 0, false, bytes.Repeat([]byte{9}, 184))
	require.Len(t, Payload(plain), 184)
	_, ok = PCR(plain)
	require.False(t, ok)

	plain[3] = 0x20 // adaptation field only
	require.Nil(t, Payload(plain))
	plain[3], plain[4] = 0x30, 200 // an adaptation field longer than the packet
	require.True(t, Corrupt(plain))
}

func TestUnwrap(t *testing.T) {
	require.Equal(t, int64(10), SignedDiff(5, PTSWrap-5, PTSWrap))
	require.Equal(t, int64(-10), SignedDiff(PTSWrap-5, 5, PTSWrap))
	u := Unwrapper{Wrap: PTSWrap}
	require.Equal(t, int64(PTSWrap-100), u.Unwrap(PTSWrap-100))
	require.Equal(t, int64(PTSWrap+50), u.Unwrap(50))
	require.Equal(t, int64(PTSWrap-10), u.Unwrap(PTSWrap-10))
}

func collectSections(a *SectionAssembler, packets [][]byte) [][]byte {
	var got [][]byte
	for _, p := range packets {
		a.Add(Payload(p), PUSI(p), func(s []byte) { got = append(got, append([]byte(nil), s...)) })
	}
	return got
}

func TestSectionAssembler(t *testing.T) {
	short := buildSection(0x42, 1, 0, bytes.Repeat([]byte{0xaa}, 20))
	long := buildSection(0x42, 2, 0, bytes.Repeat([]byte{0xbb}, 400))
	var cc byte

	t.Run("one packet", func(t *testing.T) {
		var a SectionAssembler
		require.Equal(t, [][]byte{short}, collectSections(&a, sectionPackets(17, &cc, short)))
	})
	t.Run("several packets", func(t *testing.T) {
		var a SectionAssembler
		ps := sectionPackets(17, &cc, long)
		require.Len(t, ps, 3)
		require.Equal(t, [][]byte{long}, collectSections(&a, ps))
	})
	t.Run("two in a packet", func(t *testing.T) {
		var a SectionAssembler
		two := append(append([]byte(nil), short...), short...)
		require.Equal(t, [][]byte{short, short}, collectSections(&a, sectionPackets(17, &cc, two)))
	})
	t.Run("next starts where one ends", func(t *testing.T) {
		// The third packet ends the long section and starts a short one at
		// its pointer_field.
		var a SectionAssembler
		first := append([]byte{0}, long[:183]...)
		rest := long[183:]
		middle := rest[:184]
		tail := rest[184:]
		last := append([]byte{byte(len(tail))}, tail...)
		last = append(last, short...)
		last = append(last, bytes.Repeat([]byte{stuffByte}, 184-len(last))...)
		got := collectSections(&a, [][]byte{
			payloadPacket(17, 0, true, first),
			payloadPacket(17, 1, false, middle),
			payloadPacket(17, 2, true, last),
		})
		require.Equal(t, [][]byte{long, short}, got)
		require.Zero(t, a.Truncated)
	})
	t.Run("cut short by the next", func(t *testing.T) {
		var a SectionAssembler
		ps := sectionPackets(17, &cc, long)
		got := collectSections(&a, append(ps[:1:1], sectionPackets(17, &cc, short)...))
		require.Equal(t, [][]byte{short}, got)
		require.Equal(t, 1, a.Truncated)
	})
	t.Run("padded with zeros", func(t *testing.T) {
		var a SectionAssembler
		payload := append([]byte{0}, short...)
		payload = append(payload, make([]byte, 184-len(payload))...)
		require.Equal(t, [][]byte{short}, collectSections(&a, [][]byte{payloadPacket(17, 0, true, payload)}))
	})
	t.Run("starts without a start", func(t *testing.T) {
		var a SectionAssembler
		ps := sectionPackets(17, &cc, long)
		require.Empty(t, collectSections(&a, ps[1:]))
	})
}

func TestCRC32(t *testing.T) {
	// The check value of CRC-32/MPEG-2.
	require.Equal(t, uint32(0x0376e6e7), CRC32([]byte("123456789")))
	s := buildSection(0, 1, 0, []byte{0, 1, 0xf0, 0})
	require.Zero(t, CRC32(s))
	s[9] ^= 1
	require.NotZero(t, CRC32(s))
}

func TestParseTables(t *testing.T) {
	pat, err := ParsePAT(patSection(0x1234, PATProgram{0, 16}, PATProgram{1, 4096}, PATProgram{2, 4097}))
	require.NoError(t, err)
	require.Equal(t, &PAT{TransportStreamID: 0x1234, NetworkPID: 16,
		Programs: []PATProgram{{1, 4096}, {2, 4097}}}, pat)

	cuei := descriptor(TagRegistration, 'C', 'U', 'E', 'I')
	video := ElementaryStream{PID: 256, StreamType: StreamTypeAVC}
	audio := ElementaryStream{PID: 257, StreamType: StreamTypeAACADTS,
		Descriptors: []Descriptor{{TagISO639Language, []byte{'s', 'w', 'e', 0}}}}
	pmt, err := ParsePMT(pmtSection(1, 3, 256, cuei, video, audio))
	require.NoError(t, err)
	require.Equal(t, &PMT{ProgramNumber: 1, Version: 3, PCRPID: 256,
		Descriptors: []Descriptor{{TagRegistration, []byte("CUEI")}},
		Streams:     []ElementaryStream{video, audio}}, pmt)

	// service 1: running, not scrambled, with a service descriptor
	sd := descriptor(TagService, append(append([]byte{0x19, 3, 'E', 'y', 'e', 5}, "Tests"...), nil...)...)
	body := []byte{0xff, 0x01, 0xff, 0, 1, 0xfc, 0x80 | byte(len(sd)>>8), byte(len(sd))}
	body = append(body, sd...)
	sdt, err := ParseSDT(buildSection(TableIDSDTActual, 7, 1, body))
	require.NoError(t, err)
	require.Equal(t, uint16(7), sdt.TransportStreamID)
	require.Equal(t, uint16(0xff01), sdt.OriginalNetworkID)
	require.True(t, sdt.Actual)
	require.Len(t, sdt.Services, 1)
	require.Equal(t, uint16(1), sdt.Services[0].ID)
	require.Equal(t, uint8(4), sdt.Services[0].RunningStatus)
	require.Equal(t, &ServiceInfo{Type: 0x19, TypeName: "H.264/AVC HD digital television", Provider: "Eye",
		Name: "Tests"}, sdt.Services[0].Descriptors[0].Decode())

	bad := patSection(1, PATProgram{1, 4096})
	bad[8] ^= 0xff
	_, err = ParsePAT(bad)
	require.ErrorContains(t, err, "CRC_32")
	_, err = ParsePMT(patSection(1))
	require.ErrorContains(t, err, "table_id")
	_, err = ParsePMT([]byte{2, 0xb0})
	require.ErrorIs(t, err, errShortTable)
}

func TestDescriptors(t *testing.T) {
	u8 := func(v uint8) *uint8 { return &v }
	cases := []struct {
		name string
		d    Descriptor
		want any
	}{
		{"registration", Descriptor{TagRegistration, []byte{'V', 'A', 'N', 'C', 1}},
			&Registration{FormatIdentifier: "VANC", AdditionalInfo: "01"}},
		{"ISO_639_language", Descriptor{TagISO639Language, []byte{'e', 'n', 'g', 0, 's', 'w', 'e', 3}},
			[]Language{{Code: "eng"}, {Code: "swe", AudioType: "visual impaired commentary"}}},
		{"maximum_bitrate", Descriptor{TagMaximumBitrate, []byte{0xc0, 0x13, 0x88}}, &MaximumBitrate{Bitrate: 2_000_000}},
		{"CA", Descriptor{TagCA, []byte{0x0b, 0x00, 0xe1, 0x23}}, &CA{SystemID: 0x0b00, PID: 0x123}},
		{"AVC_video", Descriptor{TagAVCVideo, []byte{100, 0, 40, 0xbf}},
			&AVCVideo{Profile: 100, Level: 40, StillPresent: true}},
		{"HEVC_video", Descriptor{TagHEVCVideo, []byte{0x22, 0x20, 0, 0, 0, 0x90, 0, 0, 0, 0, 0, 153, 0x0e}},
			&HEVCVideo{Tier: 1, Profile: 2, Level: 153, ProgressiveSource: true, FrameOnly: true, HDRWCG: 2}},
		{"teletext", Descriptor{TagTeletext, []byte{'s', 'w', 'e', 0x10, 0x88, 'f', 'i', 'n', 0x29, 0x99}},
			[]TeletextPage{{Language: "swe", Type: "subtitles", Page: "888"},
				{Language: "fin", Type: "subtitles for hearing impaired", Page: "199"}}},
		{"subtitling", Descriptor{TagSubtitling, []byte{'n', 'o', 'r', 0x24, 0, 1, 0, 2}},
			[]SubtitlingService{{Language: "nor", Type: 0x24, HardOfHearing: true, CompositionPage: 1, AncillaryPage: 2}}},
		{"stream_identifier", Descriptor{TagStreamIdentifier, []byte{5}}, &StreamIdentifier{ComponentTag: 5}},
		{"AC-3", Descriptor{TagAC3, []byte{0xc0, 0x42, 8}}, &DVBAC3{ComponentType: u8(0x42), BSID: u8(8)}},
		{"enhanced_AC-3", Descriptor{TagEnhancedAC3, []byte{0x8c, 0x44, 9}},
			&DVBAC3{ComponentType: u8(0x44), MixInfoExists: true, Substreams: []uint8{9}}},
		{"AAC", Descriptor{TagAAC, []byte{0x58, 0x80, 0x03}}, &DVBAAC{ProfileAndLevel: 0x58, AACType: u8(3)}},
		{"extension", Descriptor{TagExtension, []byte{ExtAC4, 0xc0}}, &Extension{Tag: ExtAC4, Name: "AC-4", Data: "c0"}},
		{"AC-3_audio_stream", Descriptor{TagATSCAC3, []byte{0x08, 0x38, 0x05}},
			&ATSCAC3{BSID: 8, Bitrate: 384_000, NumChannels: 2, FullService: true}},
		{"caption_service", Descriptor{TagCaptionService, []byte{0xe2, 'e', 'n', 'g', 0x7f, 0x3f, 0xff, 's', 'p', 'a', 0xc2, 0xbf, 0xff}},
			[]CaptionService{{Language: "eng", Service: "CC3"}, {Language: "spa", Service: "service 2", EasyReader: true}}},
		{"cue_identifier", Descriptor{TagCueIdentifier, []byte{1}}, &CueIdentifier{CueStreamType: 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.name, c.d.Name())
			require.Equal(t, c.want, c.d.Decode())
		})
	}
	require.Nil(t, Descriptor{Tag: 0xf0, Data: []byte{1}}.Decode())
	require.Nil(t, Descriptor{Tag: TagRegistration, Data: []byte{1}}.Decode())
	require.Empty(t, Descriptor{Tag: 0xf0}.Name())
	require.Equal(t, "0x00010203", Descriptor{TagRegistration, []byte{0, 1, 2, 3}}.FormatIdentifier())
}

func TestDecodeText(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"empty", nil, ""},
		{"default table", []byte("SVT1 HD"), "SVT1 HD"},
		{"default table diacritics", []byte{'S', 0xc8, 'a', 'b', ' ', 0xca, 'A', 0xe9, 0xf1, 0xa4}, "Säb ÅØæ€"},
		{"default table controls", []byte{0x86, 'T', 'V', 0x87, 0x8a, '4'}, "TV\n4"},
		{"ISO 8859-5", []byte{0x01, 0xbf, 0xe0, 0xd8}, "При"},
		{"ISO 8859-9", []byte{0x05, 'T', 'R', 'T', ' ', 0xdd}, "TRT İ"},
		{"ISO 8859-1 selected", []byte{0x10, 0, 1, 0xc5, 0xe4}, "Åä"},
		{"ISO 8859-15", []byte{0x0b, 0xa4}, "€"},
		{"UTF-16", []byte{0x11, 0x00, 0xc5, 0x04, 0x1f}, "ÅП"},
		{"UTF-8", append([]byte{0x15}, "Åland €"...), "Åland €"},
		{"unknown table", []byte{0x13, 0xb0, 0xa1}, "�"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, DecodeText(c.in))
		})
	}
}

func TestClass(t *testing.T) {
	es := func(streamType uint8, ds ...Descriptor) *ElementaryStream {
		return &ElementaryStream{PID: 256, StreamType: streamType, Descriptors: ds}
	}
	reg := func(id string) Descriptor { return Descriptor{TagRegistration, []byte(id)} }
	cases := []struct {
		es   *ElementaryStream
		want Class
	}{
		{es(StreamTypeMPEG2Video), Class{Kind: KindVideo, Codec: CodecMPEG2Video}},
		{es(StreamTypeAVC), Class{Kind: KindVideo, Codec: CodecAVC}},
		{es(StreamTypeHEVC), Class{Kind: KindVideo, Codec: CodecHEVC}},
		{es(StreamTypeMPEG2Audio), Class{Kind: KindAudio, Codec: CodecMPEGAudio}},
		{es(StreamTypeAACADTS), Class{Kind: KindAudio, Codec: CodecAAC}},
		{es(StreamTypeAACLATM), Class{Kind: KindAudio, Codec: CodecAACLATM}},
		{es(StreamTypeAC3), Class{Kind: KindAudio, Codec: CodecAC3}},
		{es(StreamTypeEAC3), Class{Kind: KindAudio, Codec: CodecEAC3}},
		{es(StreamTypePrivatePES, Descriptor{TagAC3, []byte{0}}), Class{Kind: KindAudio, Codec: CodecAC3}},
		{es(StreamTypePrivatePES, Descriptor{TagEnhancedAC3, []byte{0}}), Class{Kind: KindAudio, Codec: CodecEAC3}},
		{es(StreamTypePrivatePES, Descriptor{TagExtension, []byte{ExtAC4}}), Class{Kind: KindAudio, Codec: CodecAC4}},
		{es(StreamTypePrivatePES, reg("BSSD")), Class{Kind: KindAudio, Codec: CodecS302M}},
		{es(StreamTypePrivatePES, reg("Opus")), Class{Kind: KindAudio, Codec: CodecOpus}},
		{es(StreamTypePrivatePES, Descriptor{TagTeletext, nil}), Class{Kind: KindSubtitle, Codec: CodecTeletext}},
		{es(StreamTypePrivatePES, Descriptor{TagSubtitling, nil}), Class{Kind: KindSubtitle, Codec: CodecDVBSubtitles}},
		{es(StreamTypePrivatePES, reg("VANC")), Class{Kind: KindData, Codec: CodecSMPTE2038}},
		{es(StreamTypePrivatePES, Descriptor{TagANCData, nil}), Class{Kind: KindData, Codec: CodecSMPTE2038}},
		{es(StreamTypePrivatePES), Class{Kind: KindData}},
		{es(StreamTypeMetadataPES, reg("ID3 ")), Class{Kind: KindData, Codec: CodecID3}},
		{es(StreamTypeSCTE35), Class{Kind: KindCue, Codec: CodecSCTE35, Sections: true}},
		{es(StreamTypePrivateSect), Class{Sections: true}},
		{es(0xa0), Class{}},
	}
	for _, c := range cases {
		require.Equal(t, c.want, c.es.Class(), "stream type 0x%02x %v", c.es.StreamType, c.es.Descriptors)
	}
	require.Equal(t, "smpte-2038", es(StreamTypePrivatePES, reg("VANC")).Label())
	require.Equal(t, "user private (0xa0)", es(0xa0).Label())
	require.Equal(t, "private sections (0x05)", es(StreamTypePrivateSect).Label())
}

func TestParsePESHeader(t *testing.T) {
	const pts, dts = PTSWrap - 1, 1234567
	b := pesBytes(0xe0, pts, dts, false, []byte{9, 9})
	h, err := ParsePESHeader(b)
	require.NoError(t, err)
	require.Equal(t, PESHeader{StreamID: 0xe0, HasPTS: true, HasDTS: true, PTS: pts, DTS: dts, DataAlignment: true,
		HeaderSize: 19}, h)

	b = pesBytes(0xc0, 90000, -1, true, []byte{9, 9})
	h, err = ParsePESHeader(b)
	require.NoError(t, err)
	require.Equal(t, PESHeader{StreamID: 0xc0, PacketLength: 10, HasPTS: true, PTS: 90000, DTS: 90000,
		DataAlignment: true, HeaderSize: 14}, h)

	h, err = ParsePESHeader([]byte{0, 0, 1, 0xbe, 0, 2, 0xff, 0xff}) // padding stream
	require.NoError(t, err)
	require.Equal(t, PESHeader{StreamID: 0xbe, PacketLength: 2, HeaderSize: 6}, h)

	_, err = ParsePESHeader([]byte{0, 0, 2, 0xe0, 0, 0, 0x80, 0, 0})
	require.ErrorIs(t, err, errNoPES)
	_, err = ParsePESHeader(b[:12])
	require.ErrorIs(t, err, errShortPES)
}

// recorder keeps what a Demuxer hands it.
type recorder struct {
	packets    int
	duplicates []int64
	ccErrors   []int64
	pats       []*PAT
	pmts       []*PMT
	sdts       []*SDT
	sections   [][]byte
	pes        []PES
}

func (r *recorder) HandlePacket(p *Packet) {
	r.packets++
	if p.Duplicate {
		r.duplicates = append(r.duplicates, p.Index)
	}
	if p.ContinuityError {
		r.ccErrors = append(r.ccErrors, p.Index)
	}
}
func (r *recorder) HandlePAT(pat *PAT) { r.pats = append(r.pats, pat) }
func (r *recorder) HandlePMT(pmt *PMT) { r.pmts = append(r.pmts, pmt) }
func (r *recorder) HandleSDT(sdt *SDT) { r.sdts = append(r.sdts, sdt) }
func (r *recorder) HandleSection(s *Section) {
	r.sections = append(r.sections, append([]byte(nil), s.Data...))
}
func (r *recorder) HandlePES(pes *PES) {
	c := *pes
	c.Data = append([]byte(nil), pes.Data...)
	r.pes = append(r.pes, c)
}

func demux(t *testing.T, packets [][]byte) (*recorder, *Demuxer) {
	t.Helper()
	rec := &recorder{}
	d := NewDemuxer()
	d.Handle(rec)
	require.NoError(t, d.Run(context.Background(), &sliceSource{packets: packets}))
	return rec, d
}

func TestDemuxer(t *testing.T) {
	const pmtPID, videoPID, audioPID, cuePID = 4096, 256, 257, 500
	var patCC, pmtCC, videoCC, audioCC, cueCC byte
	pat := patSection(1, PATProgram{1, pmtPID})
	streams := []ElementaryStream{
		{PID: videoPID, StreamType: StreamTypeAVC},
		{PID: audioPID, StreamType: StreamTypeAACADTS},
		{PID: cuePID, StreamType: StreamTypeSCTE35},
	}
	pmt := pmtSection(1, 0, videoPID, nil, streams...)
	pmt2 := pmtSection(1, 1, videoPID, nil, streams[:2]...)
	cue := []byte{TableIDSCTE35, 0x30, 4, 1, 2, 3, 4}
	video1 := bytes.Repeat([]byte{0xa1}, 400)
	video2 := bytes.Repeat([]byte{0xa2}, 100)
	audio1 := bytes.Repeat([]byte{0xb1}, 30)
	audio2 := bytes.Repeat([]byte{0xb2}, 300)

	var ps [][]byte
	add := func(packets [][]byte) { ps = append(ps, packets...) }
	add(pesPackets(videoPID, &videoCC, pesBytes(0xe0, 1000, 900, false, []byte{1}))) // before the PMT
	add(sectionPackets(PIDPAT, &patCC, pat))
	add(sectionPackets(pmtPID, &pmtCC, pmt))
	add(pesPackets(videoPID, &videoCC, pesBytes(0xe0, 4600, 1000, false, video1)))
	add(pesPackets(audioPID, &audioCC, pesBytes(0xc0, 2000, -1, true, audio1))) // ends when it is complete
	add(sectionPackets(PIDPAT, &patCC, pat))                                    // not changed
	add(sectionPackets(pmtPID, &pmtCC, pmt))
	add(sectionPackets(cuePID, &cueCC, cue))
	audio := pesPackets(audioPID, &audioCC, pesBytes(0xc0, 4000, -1, true, audio2))
	add(audio[:1])
	add(audio[:1]) // sent twice
	add(audio[1:])
	add(pesPackets(videoPID, &videoCC, pesBytes(0xe0, 8200, 4600, false, video2)))
	add(sectionPackets(pmtPID, &pmtCC, pmt2))
	ps = append(ps, payloadPacket(PIDNull, 0, false, bytes.Repeat([]byte{0xff}, 184)))

	rec, d := demux(t, ps)
	require.Equal(t, len(ps), rec.packets)
	require.Len(t, rec.pats, 1)
	require.Equal(t, []PATProgram{{1, pmtPID}}, rec.pats[0].Programs)
	require.Len(t, rec.pmts, 2)
	require.Equal(t, pmtPID, rec.pmts[0].PID)
	require.Equal(t, streams, rec.pmts[0].Streams)
	require.Equal(t, uint8(1), rec.pmts[1].Version)
	require.Equal(t, [][]byte{cue}, rec.sections)
	require.Empty(t, rec.ccErrors)
	require.Len(t, rec.duplicates, 1)

	// A PES is handed on when it ends: the audio with its last byte, the
	// video when the next one starts. The video PES before the tables is
	// handled as the others, as the tables are read ahead.
	require.Len(t, rec.pes, 5)
	v0, a1, a2, v1, v2 := rec.pes[0], rec.pes[1], rec.pes[2], rec.pes[3], rec.pes[4]
	require.Equal(t, []byte{1}, v0.Data)
	require.Equal(t, int64(0), v0.FirstPacket)
	require.Equal(t, uint8(StreamTypeAVC), v0.Stream.StreamType)
	require.Equal(t, video1, v1.Data)
	require.Equal(t, videoPID, v1.PID)
	require.Equal(t, int64(4600), v1.PTS)
	require.Equal(t, int64(1000), v1.DTS)
	require.Equal(t, 3, v1.Packets)
	require.Equal(t, uint8(StreamTypeAVC), v1.Stream.StreamType)
	require.Equal(t, audio1, a1.Data)
	require.Equal(t, int64(2000), a1.DTS)
	require.Equal(t, audio2, a2.Data)
	require.False(t, a2.Damaged)
	require.Equal(t, video2, v2.Data) // ended by the end of the input
	require.Less(t, a2.FirstPacket, v2.FirstPacket)
	require.Zero(t, d.Stats().TableErrors)
}

func TestDemuxerErrors(t *testing.T) {
	const pmtPID, videoPID = 4096, 256
	var patCC, pmtCC, videoCC byte
	var ps [][]byte
	ps = append(ps, sectionPackets(PIDPAT, &patCC, patSection(1, PATProgram{1, pmtPID}))...)
	bad := pmtSection(1, 0, videoPID, nil, ElementaryStream{PID: videoPID, StreamType: StreamTypeHEVC})
	bad[10] ^= 0x01
	ps = append(ps, sectionPackets(pmtPID, &pmtCC, bad)...)
	ps = append(ps, sectionPackets(pmtPID, &pmtCC,
		pmtSection(1, 0, videoPID, nil, ElementaryStream{PID: videoPID, StreamType: StreamTypeHEVC}))...)
	lost := pesPackets(videoPID, &videoCC, pesBytes(0xe0, 1000, -1, false, bytes.Repeat([]byte{1}, 600)))
	ps = append(ps, lost[0], lost[2], lost[3]) // a packet is lost
	ps = append(ps, pesPackets(videoPID, &videoCC, []byte{0, 0, 2, 0xe0, 0, 0, 0x80, 0, 0, 1, 2, 3})...)
	scrambled := pesPackets(videoPID, &videoCC, pesBytes(0xe0, 2000, -1, false, []byte{7}))
	scrambled[0][3] |= 0x80
	ps = append(ps, scrambled...)

	rec, d := demux(t, ps)
	require.Len(t, rec.pmts, 1)
	require.Equal(t, 1, d.Stats().TableErrors)
	require.Len(t, rec.ccErrors, 1)
	require.Len(t, rec.pes, 1)
	require.True(t, rec.pes[0].Damaged)
	require.Equal(t, map[int]int{videoPID: 1}, d.Stats().UnreadablePES)
}

func TestDemuxerStop(t *testing.T) {
	var cc byte
	ps := sectionPackets(PIDPAT, &cc, patSection(1, PATProgram{1, 4096}))
	ps = append(ps, stream(10)...)
	d := NewDemuxer()
	stop := &stopper{d: d}
	d.Handle(stop)
	require.NoError(t, d.Run(context.Background(), &sliceSource{packets: ps}))
	// The PAT is found reading ahead, before a packet is handled.
	require.Zero(t, stop.packets)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, NewDemuxer().Run(ctx, &sliceSource{packets: ps}), context.Canceled)
}

// order records the order of what a Demuxer hands on.
type order struct{ events []string }

func (o *order) HandlePacket(p *Packet) {
	if p.Index == 0 {
		o.events = append(o.events, "first packet")
	}
}
func (o *order) HandlePAT(*PAT)   { o.events = append(o.events, "PAT") }
func (o *order) HandlePMT(*PMT)   { o.events = append(o.events, "PMT") }
func (o *order) HandlePES(p *PES) { o.events = append(o.events, "PES") }

// TestDemuxerReadAhead checks that the tables are told before the packets
// that come before them, and that waiting for a PMT that never comes ends.
func TestDemuxerReadAhead(t *testing.T) {
	const pmtPID, videoPID = 4096, 256
	var patCC, pmtCC, videoCC byte
	video := func(n int) [][]byte {
		var ps [][]byte
		for i := range n {
			ps = append(ps, pesPackets(videoPID, &videoCC, pesBytes(0xe0, int64(i)*3600, -1, false, []byte{byte(i)}))...)
		}
		return ps
	}
	pmt := pmtSection(1, 0, videoPID, nil, ElementaryStream{PID: videoPID, StreamType: StreamTypeAVC})

	ps := video(3)
	ps = append(ps, sectionPackets(PIDPAT, &patCC, patSection(1, PATProgram{1, pmtPID}))...)
	ps = append(ps, sectionPackets(pmtPID, &pmtCC, pmt)...)
	ps = append(ps, video(2)...)
	o := &order{}
	d := NewDemuxer()
	d.Handle(o)
	require.NoError(t, d.Run(context.Background(), &sliceSource{packets: ps}))
	require.Equal(t, []string{"PAT", "PMT", "first packet", "PES", "PES", "PES", "PES", "PES"}, o.events)

	// The PAT lists a second program that has no PMT: after maxReadAhead
	// packets the packets are handled, and what comes later as it comes.
	defer func(n int) { maxReadAhead = n }(maxReadAhead)
	maxReadAhead = 4
	patCC, pmtCC, videoCC = 0, 0, 0
	ps = sectionPackets(PIDPAT, &patCC, patSection(1, PATProgram{1, pmtPID}, PATProgram{2, pmtPID + 1}))
	ps = append(ps, video(5)...)
	ps = append(ps, sectionPackets(pmtPID, &pmtCC, pmt)...)
	ps = append(ps, video(3)...)
	o = &order{}
	d = NewDemuxer()
	d.Handle(o)
	require.NoError(t, d.Run(context.Background(), &sliceSource{packets: ps}))
	require.Equal(t, []string{"PAT", "first packet", "PMT", "PES", "PES", "PES"}, o.events)
}

type stopper struct {
	d       *Demuxer
	packets int
}

func (s *stopper) HandlePacket(*Packet) { s.packets++ }
func (s *stopper) HandlePAT(*PAT)       { s.d.Stop() }

// TestDemuxFiles reads the test streams of the repository.
func TestDemuxFiles(t *testing.T) {
	cases := []struct {
		file            string
		packets         int
		programs        int
		streams         []uint8
		pes             map[int]int
		sections, ccErr int
	}{
		{"80s_with_ad.ts", 12929, 1, []uint8{StreamTypeAVC, StreamTypeAACADTS, StreamTypeSCTE35},
			map[int]int{256: 2400, 257: 177}, 1, 166},
		{"obs_hevc_aac.ts", 0, 1, []uint8{StreamTypeHEVC, StreamTypeAACADTS}, nil, 0, 0},
		{"mpeg2_open_mp2.ts", 0, 1, []uint8{StreamTypeMPEG2Video, StreamTypeMPEG1Audio}, nil, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			f, err := os.Open("../testdata/" + c.file)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			rec := &recorder{}
			d := NewDemuxer()
			d.Handle(rec)
			r := NewReader(f)
			require.NoError(t, d.Run(context.Background(), r))
			require.Equal(t, ReaderStats{PacketSize: 188, Packets: int64(rec.packets)}, r.Stats())
			require.Len(t, rec.pats, 1)
			require.Len(t, rec.pats[0].Programs, c.programs)
			require.NotEmpty(t, rec.pmts)
			var types []uint8
			for _, es := range rec.pmts[0].Streams {
				types = append(types, es.StreamType)
			}
			require.Equal(t, c.streams, types)
			require.NotEmpty(t, rec.sdts)
			if c.packets > 0 {
				require.Equal(t, c.packets, rec.packets)
				perPID := make(map[int]int)
				for _, p := range rec.pes {
					perPID[p.PID]++
				}
				require.Equal(t, c.pes, perPID)
				require.Len(t, rec.sections, c.sections)
				require.Len(t, rec.ccErrors, c.ccErr)
			}
			require.Zero(t, d.Stats().TableErrors)
			require.Empty(t, d.Stats().UnreadablePES)
		})
	}
}

// TestReaderOffset checks where in the input the reader says it is.
func TestReaderOffset(t *testing.T) {
	plain := join(stream(8))
	offsets := func(data []byte) []int64 {
		r := NewReader(bytes.NewReader(data))
		require.Zero(t, r.Offset())
		var got []int64
		for {
			if _, err := r.Next(); err != nil {
				require.Equal(t, int64(len(data)), r.Offset(), "all of the input is used at its end")
				return got
			}
			got = append(got, r.Offset())
		}
	}
	require.Equal(t, []int64{188, 376, 564, 752, 940, 1128, 1316, 1504}, offsets(plain))
	// Bytes that are passed over count.
	garbage := bytes.Repeat([]byte{0x11}, 100)
	require.Equal(t, []int64{288, 476, 664, 852, 1040, 1228, 1416, 1604}, offsets(append(garbage, plain...)))
	inside := append(append(append([]byte(nil), plain[:6*188]...), garbage...), plain[6*188:]...)
	require.Equal(t, []int64{188, 376, 564, 752, 940, 1128, 1416, 1604}, offsets(inside))
	require.Equal(t, []int64{188, 376, 564, 752, 940, 1128, 1316}, offsets(plain[:len(plain)-50]))
}

// failingSource gives some packets and then an error.
type failingSource struct {
	packets [][]byte
	err     error
}

func (s *failingSource) Next() (*Packet, error) {
	if len(s.packets) == 0 {
		return nil, s.err
	}
	p := &Packet{Data: s.packets[0]}
	s.packets = s.packets[1:]
	return p, nil
}

func TestPacketReader(t *testing.T) {
	packets := stream(20)
	plain := join(packets)
	var m2ts []byte
	for _, p := range packets {
		m2ts = append(append(m2ts, 0, 0, 0, 0), p...)
	}
	// The bytes of the packets come without what was between them, to
	// readers with room for many packets, for one, and for less than one.
	got, err := io.ReadAll(NewPacketReader(NewReader(bytes.NewReader(m2ts))))
	require.NoError(t, err)
	require.Equal(t, plain, got)
	got, err = io.ReadAll(oneByteReader{NewPacketReader(NewReader(bytes.NewReader(plain)))})
	require.NoError(t, err)
	require.Equal(t, plain, got)
	r := NewPacketReader(NewReader(bytes.NewReader(plain)))
	got = got[:0]
	for buf := make([]byte, 300); ; {
		n, err := r.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			require.Equal(t, io.EOF, err)
			break
		}
		require.Positive(t, n)
	}
	require.Equal(t, plain, got)
	n, err := r.Read(nil)
	require.Zero(t, n)
	require.NoError(t, err)

	// An error of the source comes after the packets before it.
	r = NewPacketReader(&failingSource{packets: packets[:2], err: io.ErrUnexpectedEOF})
	got, err = io.ReadAll(r)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, plain[:2*188], got)
}
