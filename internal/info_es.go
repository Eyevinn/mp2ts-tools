package internal

import (
	"fmt"
	"maps"
	"slices"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// VideoInfo describes a video stream: what its sequence parameters say, and
// what its pictures are.
type VideoInfo struct {
	Width   int    `json:"width,omitzero"`
	Height  int    `json:"height,omitzero"`
	Profile string `json:"profile,omitzero"`
	// Tier is the H.265 tier, Main or High.
	Tier         string `json:"tier,omitzero"`
	Level        string `json:"level,omitzero"`
	ChromaFormat string `json:"chromaFormat,omitzero"`
	BitDepth     int    `json:"bitDepth,omitzero"`
	// FrameRate is the rate frames are shown at, from the timestamps and how
	// long each picture is shown: 25 for 50 fields per second. Without enough
	// pictures to tell, it is the rate that the stream signals.
	FrameRate string `json:"frameRate,omitzero"`
	// Scan is progressive or interlaced.
	Scan string `json:"scan,omitzero"`
	// FieldOrder is top-first, bottom-first or mixed, when the stream says.
	FieldOrder string `json:"fieldOrder,omitzero"`
	// SampleAspectRatio is the shape of a sample and DisplayAspectRatio that
	// of the picture, as width:height.
	SampleAspectRatio  string      `json:"sampleAspectRatio,omitzero"`
	DisplayAspectRatio string      `json:"displayAspectRatio,omitzero"`
	Colour             *ColourInfo `json:"colour,omitzero"`
	// SignalledBitrate is what an MPEG-2 sequence header gives.
	SignalledBitrate int64 `json:"signalledBitrate,omitzero"`
	Pictures         int64 `json:"pictures"`
	// FieldPictures are pictures that are one field, and PulldownPictures
	// frames that are shown for longer than two fields.
	FieldPictures    int64 `json:"fieldPictures,omitzero"`
	PulldownPictures int64 `json:"pulldownPictures,omitzero"`
	// AccessPoints counts the pictures a decoder can start at, by how
	// cleanly: closed-gop, open-gop and recovery-point.
	AccessPoints map[string]int64 `json:"accessPoints,omitempty"`
	// GOPMs is the time from one access point to the next.
	GOPMs *Range `json:"gopMs,omitzero"`
	// RandomAccessIndicators counts the pictures whose packet has
	// random_access_indicator set.
	RandomAccessIndicators int64 `json:"randomAccessIndicators,omitzero"`
	// ParameterChanges counts the times the sequence parameters change. The
	// first ones are described.
	ParameterChanges int `json:"parameterChanges,omitzero"`
}

// ColourInfo is the colour description of a video stream, by the code points
// of Rec. ITU-T H.273.
type ColourInfo struct {
	Primaries int    `json:"primaries"`
	Transfer  int    `json:"transfer"`
	Matrix    int    `json:"matrix"`
	FullRange bool   `json:"fullRange,omitzero"`
	Name      string `json:"name,omitzero"`
}

// AudioInfo describes an audio stream from the headers of its frames.
type AudioInfo struct {
	SampleRate int `json:"sampleRate,omitzero"`
	Channels   int `json:"channels,omitzero"`
	// ChannelLayout is mono, stereo, or as 5.1 the number of full range and
	// low frequency channels.
	ChannelLayout string `json:"channelLayout,omitzero"`
	Profile       string `json:"profile,omitzero"`
	// CodedBitrate is of the coded frames, where their header gives it or
	// their size tells.
	CodedBitrate int   `json:"codedBitrate,omitzero"`
	Frames       int64 `json:"frames,omitzero"`
	// FramesPerPES is the number of frames that most PES start.
	FramesPerPES int `json:"framesPerPes,omitzero"`
	// FrameMs is how long a frame plays.
	FrameMs float64 `json:"frameMs,omitzero"`
}

// maxSampledPictures is the number of pictures the frame rate is told from.
const maxSampledPictures = 5000

type videoStats struct {
	codec     Codec
	inspector *pictureInspector
	dts       ts.Unwrapper
	info      VideoInfo
	sample    []videoPicture
	gop       spread
	lastAP    int64
	haveAP    bool
	// openField is a field picture that waits for the other field of its
	// frame, and hasOpenField says that there is one.
	openField             videoPicture
	hasOpenField          bool
	topFirst, bottomFirst int64
	// pendingOpenGOP: the picture before was an MPEG-2 I picture with an open
	// GOP, which is as good as closed when no B picture follows it.
	pendingOpenGOP bool
	parameters     []byte
	signalledRate  FrameRate
	interlaced     bool
}

type audioStats struct {
	codec     audioCodec
	info      AudioInfo
	described bool
	perPES    map[int]int64
}

type esStream struct {
	class          ts.Class
	pes, damaged   int64
	pts            ts.Unwrapper
	hasPTS         bool
	minPTS, maxPTS int64
	video          *videoStats
	audio          *audioStats
}

// esStats reads the PES packets of every stream.
type esStats struct {
	streams map[int]*esStream
}

func newESStats() *esStats { return &esStats{streams: make(map[int]*esStream)} }

func loopVideoCodec(codec string) (Codec, bool) {
	switch codec {
	case ts.CodecAVC:
		return CODEC_AVC, true
	case ts.CodecHEVC:
		return CODEC_HEVC, true
	case ts.CodecMPEG1Video, ts.CodecMPEG2Video:
		return CODEC_MPEG2V, true
	}
	return CODEC_UNKNOWN, false
}

func loopAudioCodec(codec string) audioCodec {
	switch codec {
	case ts.CodecMPEGAudio:
		return audioMPEG
	case ts.CodecAAC:
		return audioADTS
	case ts.CodecAC3, ts.CodecEAC3:
		return audioAC3
	}
	return audioUnknown
}

// newVideoStats returns the statistics of a video stream of the codec, one of
// the codec names of package ts. The pictures of a codec that is not read are
// only counted.
func newVideoStats(codec string) *videoStats {
	v := &videoStats{dts: ts.Unwrapper{Wrap: ts.PTSWrap}}
	v.info.AccessPoints = make(map[string]int64)
	if c, ok := loopVideoCodec(codec); ok {
		v.codec, v.inspector = c, newPictureInspector(c)
	}
	return v
}

func (s *esStats) HandlePES(pes *ts.PES) {
	st := s.streams[pes.PID]
	if st == nil {
		st = &esStream{pts: ts.Unwrapper{Wrap: ts.PTSWrap}}
		if pes.Stream != nil {
			st.class = pes.Stream.Class()
		}
		switch st.class.Kind {
		case ts.KindVideo:
			st.video = newVideoStats(st.class.Codec)
		case ts.KindAudio:
			st.audio = &audioStats{codec: loopAudioCodec(st.class.Codec), perPES: make(map[int]int64)}
		}
		s.streams[pes.PID] = st
	}
	st.pes++
	if pes.Damaged {
		st.damaged++
	}
	var pts int64
	if pes.HasPTS {
		pts = st.pts.Unwrap(pes.PTS)
		if !st.hasPTS || pts < st.minPTS {
			st.minPTS = pts
		}
		if !st.hasPTS || pts > st.maxPTS {
			st.maxPTS = pts
		}
		st.hasPTS = true
	}
	switch {
	case st.video != nil && pes.HasPTS:
		st.video.add(pes, pts)
	case st.audio != nil && !pes.Damaged:
		st.audio.add(pes.Data)
	}
}

func wrapped(v int64) *int64 {
	v = ((v % ts.PTSWrap) + ts.PTSWrap) % ts.PTSWrap
	return &v
}

// describe fills in what the PES packets of a stream told.
func (s *esStats) describe(pid int, si *StreamInfo) {
	st := s.streams[pid]
	if st == nil {
		return
	}
	si.PES, si.DamagedPES = st.pes, st.damaged
	if st.hasPTS {
		si.FirstPTS, si.LastPTS = wrapped(st.minPTS), wrapped(st.maxPTS)
		si.DurationMs = round3(float64(st.maxPTS-st.minPTS) / ptsPerMs)
	}
	if st.video != nil {
		si.Video = st.video.describe()
	}
	if st.audio != nil && st.audio.described {
		si.Audio = st.audio.describe()
	}
}

func (s *esStats) warnings() []string {
	var ws []string
	for _, pid := range slices.Sorted(maps.Keys(s.streams)) {
		st := s.streams[pid]
		if st.damaged > 0 {
			ws = append(ws, fmt.Sprintf("PID %d: %d PES are damaged by lost packets or are shorter than their length",
				pid, st.damaged))
		}
		if st.video != nil && st.video.info.ParameterChanges > 0 {
			ws = append(ws, fmt.Sprintf("PID %d: the sequence parameters change %d times; the first are described",
				pid, st.video.info.ParameterChanges))
		}
	}
	return ws
}

func (v *videoStats) add(pes *ts.PES, pts int64) {
	v.info.Pictures++
	if pes.RandomAccess {
		v.info.RandomAccessIndicators++
	}
	if v.inspector == nil {
		return
	}
	dts := v.dts.Unwrap(pes.DTS)
	info := v.inspector.inspect(pes.Data)
	if info.parameterSets {
		v.readParameters(pes.Data)
	}

	pic := videoPicture{pts: pts, dts: dts, info: info}
	secondField := info.isField() && v.hasOpenField && fieldsPair(v.codec, &v.openField, &pic)

	// An open-GOP MPEG-2 I picture counts once the next picture has told
	// whether it has leading pictures. Its second field comes first.
	if v.pendingOpenGOP && !secondField {
		v.pendingOpenGOP = false
		v.countAccessPoint(apOpenGOP, !info.bPicture)
	}
	switch {
	case info.accessPoint == apNone:
	case info.accessPoint == apOpenGOP && v.codec == CODEC_MPEG2V:
		v.pendingOpenGOP = true
		v.gopStep(pts)
	default:
		v.countAccessPoint(info.accessPoint, false)
		v.gopStep(pts)
	}

	if info.fieldPeriods() > 2 {
		v.info.PulldownPictures++
	}
	if info.isField() {
		v.info.FieldPictures++
		v.interlaced = true
	}
	// The field order is that of frames, and of fields that have their second.
	switch {
	case secondField:
		v.countFirstShown(v.openField.info.field)
		v.hasOpenField = false
	case info.isField():
		v.openField, v.hasOpenField = pic, true
	default:
		v.countFirstShown(info.cadence().first)
		v.hasOpenField = false
	}
	if len(v.sample) < maxSampledPictures {
		v.sample = append(v.sample, pic)
	}
}

func (v *videoStats) countFirstShown(first FieldParity) {
	switch first {
	case FieldTop:
		v.topFirst++
	case FieldBottom:
		v.bottomFirst++
	}
}

func (v *videoStats) countAccessPoint(ap accessPoint, promote bool) {
	if promote {
		ap = apClosedGOP
	}
	v.info.AccessPoints[ap.String()]++
}

func (v *videoStats) gopStep(pts int64) {
	if v.haveAP && pts > v.lastAP {
		v.gop.add(pts - v.lastAP)
	}
	v.lastAP, v.haveAP = pts, true
}

func (v *videoStats) describe() *VideoInfo {
	if v.pendingOpenGOP {
		v.pendingOpenGOP = false
		v.countAccessPoint(apOpenGOP, false)
	}
	info := v.info
	if rate, ok := detectFrameRate(v.sample); ok {
		info.FrameRate = rate.String()
	} else if v.signalledRate.known() {
		info.FrameRate = v.signalledRate.String()
	}
	switch {
	case v.topFirst > 0 && v.bottomFirst > 0:
		info.FieldOrder = "mixed"
	case v.topFirst > 0:
		info.FieldOrder = "top-first"
	case v.bottomFirst > 0:
		info.FieldOrder = "bottom-first"
	}
	if v.inspector != nil && info.Width > 0 {
		info.Scan = "progressive"
		if v.interlaced || info.FieldOrder != "" {
			info.Scan = "interlaced"
		}
	}
	info.GOPMs = v.gop.rangeOf(ptsPerMs)
	return &info
}

// add reads the frames that start in a PES payload. A frame that started in
// the PES before is skipped, so only streams whose PES start with a frame, as
// nearly all do, are read.
func (a *audioStats) add(data []byte) {
	frames := 0
	for len(data) > 0 {
		h, ok := parseAudioFrameHeader(a.codec, data)
		if !ok {
			break
		}
		if !h.sameTimeAsPrevious {
			if !a.described {
				a.described = true
				a.info = describeAudioFrame(a.codec, data, h)
			}
			frames++
		}
		if h.size > len(data) {
			break
		}
		data = data[h.size:]
	}
	if frames > 0 {
		a.info.Frames += int64(frames)
		a.perPES[frames]++
	}
}

func (a *audioStats) describe() *AudioInfo {
	info := a.info
	var most int64
	for frames, n := range a.perPES {
		if n > most || (n == most && frames < info.FramesPerPES) {
			info.FramesPerPES, most = frames, n
		}
	}
	return &info
}
