package internal

import (
	"bytes"
	"fmt"

	"github.com/Eyevinn/mp4ff/avc"
	"github.com/Eyevinn/mp4ff/hevc"
)

// readParameters reads the sequence parameters of an access unit that has
// them: an H.264 or H.265 SPS, or an MPEG-2 sequence header. The first ones
// are described, and later ones that differ are counted.
func (v *videoStats) readParameters(es []byte) {
	var params []byte
	switch v.codec {
	case CODEC_AVC, CODEC_HEVC:
		forEachStartCode(es, func(pos int) bool {
			isSPS := es[pos]&0x1f == avcNaluSPS
			if v.codec == CODEC_HEVC {
				isSPS = hevcNaluType(es[pos]) == hevcNaluSPS
			}
			if isSPS {
				params = nalUnit(es, pos)
			}
			return !isSPS
		})
	case CODEC_MPEG2V:
		params = mpeg2SequenceHeaders(es)
	}
	switch {
	case len(params) == 0 || bytes.Equal(params, v.parameters):
		return
	case v.parameters != nil:
		v.info.ParameterChanges++
		v.parameters = append(v.parameters[:0], params...)
		return
	}
	v.parameters = append([]byte(nil), params...)
	switch v.codec {
	case CODEC_AVC:
		v.describeAVC(params)
	case CODEC_HEVC:
		v.describeHEVC(params)
	case CODEC_MPEG2V:
		v.describeMPEG2(params)
	}
}

var chromaFormats = [4]string{"4:0:0", "4:2:0", "4:2:2", "4:4:4"}

func chromaFormat(idc byte) string {
	if int(idc) < len(chromaFormats) {
		return chromaFormats[idc]
	}
	return ""
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func ratio(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	g := int(gcd(int64(w), int64(h)))
	return fmt.Sprintf("%d:%d", w/g, h/g)
}

// setAspect sets the sample and display aspect ratios from the sample's.
func (v *videoStats) setAspect(sarW, sarH int) {
	if sarW <= 0 || sarH <= 0 {
		return
	}
	v.info.SampleAspectRatio = ratio(sarW, sarH)
	v.info.DisplayAspectRatio = ratio(v.info.Width*sarW, v.info.Height*sarH)
}

// colourNames names the combinations of colour primaries, transfer
// characteristics and matrix coefficients (Rec. ITU-T H.273) in common use.
func colourName(primaries, transfer, matrix int) string {
	switch [3]int{primaries, transfer, matrix} {
	case [3]int{1, 1, 1}:
		return "BT.709"
	case [3]int{5, 6, 5}, [3]int{5, 6, 6}:
		return "BT.601 625"
	case [3]int{6, 6, 6}:
		return "BT.601 525"
	case [3]int{9, 14, 9}, [3]int{9, 15, 9}:
		return "BT.2020"
	case [3]int{9, 16, 9}:
		return "BT.2100 PQ"
	case [3]int{9, 18, 9}:
		return "BT.2100 HLG"
	}
	return ""
}

func colourInfo(primaries, transfer, matrix int, fullRange bool) *ColourInfo {
	return &ColourInfo{Primaries: primaries, Transfer: transfer, Matrix: matrix, FullRange: fullRange,
		Name: colourName(primaries, transfer, matrix)}
}

var avcProfiles = map[uint32]string{
	44: "CAVLC 4:4:4 Intra", 66: "Baseline", 77: "Main", 88: "Extended", 100: "High", 110: "High 10",
	118: "Multiview High", 122: "High 4:2:2", 128: "Stereo High", 244: "High 4:4:4 Predictive",
}

func avcProfileName(sps *avc.SPS) string {
	name := avcProfiles[sps.Profile]
	if name == "" {
		return fmt.Sprintf("profile_idc %d", sps.Profile)
	}
	constraints := sps.ConstraintFlags() // constraint_set0_flag is the top bit
	switch {
	case sps.Profile == 66 && constraints&0x40 != 0:
		return "Constrained Baseline"
	case sps.Profile == 100 && constraints&0x0c == 0x0c:
		return "Constrained High"
	case sps.Profile == 100 && constraints&0x08 != 0:
		return "Progressive High"
	case (sps.Profile == 110 || sps.Profile == 122 || sps.Profile == 244) && constraints&0x10 != 0:
		return name + " Intra"
	}
	return name
}

func avcLevelName(sps *avc.SPS) string {
	// Level 1b is level_idc 11 with constraint_set3_flag in the Baseline, Main
	// and Extended profiles, and level_idc 9 in the others.
	if sps.Level == 9 || (sps.Level == 11 && sps.ConstraintFlags()&0x10 != 0 && sps.Profile < 100) {
		return "1b"
	}
	return fmt.Sprintf("%d.%d", sps.Level/10, sps.Level%10)
}

func (v *videoStats) describeAVC(nal []byte) {
	sps, err := avc.ParseSPSNALUnit(nal, true)
	if err != nil {
		if sps, err = avc.ParseSPSNALUnit(nal, false); err != nil {
			return
		}
	}
	info := &v.info
	info.Width, info.Height = int(sps.Width), int(sps.Height)
	info.Profile, info.Level = avcProfileName(sps), avcLevelName(sps)
	info.ChromaFormat = chromaFormat(sps.ChromaFormatIDC)
	info.BitDepth = int(sps.BitDepthLumaMinus8) + 8
	v.interlaced = v.interlaced || !sps.FrameMbsOnlyFlag
	vui := sps.VUI
	if vui == nil {
		return
	}
	v.setAspect(int(vui.SampleAspectRatioWidth), int(vui.SampleAspectRatioHeight))
	if vui.ColourDescriptionFlag {
		info.Colour = colourInfo(int(vui.ColourPrimaries), int(vui.TransferCharacteristics),
			int(vui.MatrixCoefficients), vui.VideoFullRangeFlag)
	}
	// The clock ticks once a field (Rec. ITU-T H.264, E.2.1).
	if vui.TimingInfoPresentFlag && vui.NumUnitsInTick > 0 && vui.FixedFrameRateFlag {
		v.signalledRate = reduceRate(int64(vui.TimeScale), 2*int64(vui.NumUnitsInTick))
	}
}

var hevcProfiles = map[byte]string{
	1: "Main", 2: "Main 10", 3: "Main Still Picture", 4: "Range Extensions", 5: "High Throughput",
	6: "Multiview Main", 7: "Scalable Main", 8: "3D Main", 9: "Screen Content Coding",
	10: "Scalable Range Extensions", 11: "High Throughput Screen Content Coding",
}

func (v *videoStats) describeHEVC(nal []byte) {
	sps, err := hevc.ParseSPSNALUnit(nal)
	if err != nil {
		return
	}
	info := &v.info
	w, h := sps.ImageSize()
	info.Width, info.Height = int(w), int(h)
	ptl := sps.ProfileTierLevel
	info.Profile = hevcProfiles[ptl.GeneralProfileIDC]
	if info.Profile == "" {
		info.Profile = fmt.Sprintf("general_profile_idc %d", ptl.GeneralProfileIDC)
	}
	info.Tier = "Main"
	if ptl.GeneralTierFlag {
		info.Tier = "High"
	}
	// general_level_idc is 30 times the level.
	info.Level = fmt.Sprintf("%d.%d", ptl.GeneralLevelIDC/30, ptl.GeneralLevelIDC%30/3)
	info.ChromaFormat = chromaFormat(sps.ChromaFormatIDC)
	info.BitDepth = int(sps.BitDepthLumaMinus8) + 8
	v.interlaced = v.interlaced || (ptl.GeneralInterlacedSourceFlag && !ptl.GeneralProgressiveSourceFlag)
	vui := sps.VUI
	if vui == nil {
		return
	}
	v.interlaced = v.interlaced || vui.FieldSeqFlag
	if vui.FieldSeqFlag {
		// A picture is a field with half the lines of the frame.
		info.Height *= 2
	}
	v.setAspect(int(vui.SampleAspectRatioWidth), int(vui.SampleAspectRatioHeight))
	if vui.ColourDescriptionFlag {
		info.Colour = colourInfo(int(vui.ColourPrimaries), int(vui.TransferCharacteristics),
			int(vui.MatrixCoefficients), vui.VideoFullRangeFlag)
	}
	if vui.TimingInfoPresentFlag && vui.NumUnitsInTick > 0 {
		// The clock ticks once a picture, which is a field in a field sequence.
		den := int64(vui.NumUnitsInTick)
		if vui.FieldSeqFlag {
			den *= 2
		}
		v.signalledRate = reduceRate(int64(vui.TimeScale), den)
	}
}

func reduceRate(num, den int64) FrameRate {
	if num <= 0 || den <= 0 {
		return FrameRate{}
	}
	g := gcd(num, den)
	return FrameRate{num / g, den / g}
}

// mpeg2SequenceHeaders returns the sequence header of an MPEG-2 access unit
// with the sequence extension that follows it, from the start code of the one
// to the start code after the other.
func mpeg2SequenceHeaders(es []byte) []byte {
	start, end := -1, -1
	forEachStartCode(es, func(pos int) bool {
		code := es[pos]
		switch {
		case start < 0:
			if code == mpeg2SequenceHeader {
				start = pos
			}
		case code == mpeg2Extension && pos+1 < len(es) && es[pos+1]>>4 == mpeg2SequenceExtID:
		default:
			end = pos - 3
			return false
		}
		return true
	})
	if start < 0 {
		return nil
	}
	if end < 0 {
		end = len(es)
	}
	return es[start:end]
}

var (
	mpeg2FrameRates = [9]FrameRate{{}, {24000, 1001}, {24, 1}, {25, 1}, {30000, 1001}, {30, 1}, {50, 1},
		{60000, 1001}, {60, 1}}
	mpeg2Profiles = [8]string{"", "High", "Spatially Scalable", "SNR Scalable", "Main", "Simple"}
	mpeg2Levels   = map[byte]string{4: "High", 6: "High 1440", 8: "Main", 10: "Low"}
)

// describeMPEG2 reads a sequence header and the sequence extension after it
// (ISO/IEC 13818-2, 6.2.2.1 and 6.2.2.3). params starts at the byte after the
// sequence header's start code prefix.
func (v *videoStats) describeMPEG2(params []byte) {
	h := params[1:]
	if len(h) < 7 {
		return
	}
	info := &v.info
	info.Width = int(h[0])<<4 | int(h[1])>>4
	info.Height = int(h[1]&0x0f)<<8 | int(h[2])
	aspect, rateCode := h[3]>>4, int(h[3]&0x0f)
	bitrate := int64(h[4])<<10 | int64(h[5])<<2 | int64(h[6])>>6
	if rateCode < len(mpeg2FrameRates) {
		v.signalledRate = mpeg2FrameRates[rateCode]
	}
	info.ChromaFormat, info.BitDepth = chromaFormats[1], 8
	info.Profile = "MPEG-1"
	progressive := true

	ext := mpeg2Extension0(params)
	if len(ext) >= 6 {
		profileLevel := ext[0]&0x0f<<4 | ext[1]>>4
		progressive = ext[1]&0x08 != 0
		info.ChromaFormat = chromaFormat(ext[1] >> 1 & 0x3)
		info.Width |= int(ext[1]&0x01)<<13 | int(ext[2]>>7)<<12
		info.Height |= int(ext[2]>>5&0x3) << 12
		bitrate |= (int64(ext[2]&0x1f)<<7 | int64(ext[3])>>1) << 18
		if n, d := int64(ext[5]>>5&0x3), int64(ext[5]&0x1f); v.signalledRate.known() {
			v.signalledRate = reduceRate(v.signalledRate.Num*(n+1), v.signalledRate.Den*(d+1))
		}
		switch {
		case profileLevel == 0x82:
			info.Profile, info.Level = "4:2:2", "High"
		case profileLevel == 0x85:
			info.Profile, info.Level = "4:2:2", "Main"
		case profileLevel&0x80 == 0:
			info.Profile, info.Level = mpeg2Profiles[profileLevel>>4&0x7], mpeg2Levels[profileLevel&0x0f]
		default:
			info.Profile = fmt.Sprintf("profile_and_level_indication 0x%02x", profileLevel)
		}
	}
	v.interlaced = v.interlaced || !progressive
	// bit_rate is in units of 400 bit/s. All ones is a variable bitrate.
	if bitrate != 0x3ffff && bitrate != 0x3fffffff {
		info.SignalledBitrate = bitrate * 400
	}
	switch aspect {
	case 1:
		v.setAspect(1, 1)
	case 2:
		info.DisplayAspectRatio = "4:3"
	case 3:
		info.DisplayAspectRatio = "16:9"
	case 4:
		info.DisplayAspectRatio = "221:100"
	}
}

// mpeg2Extension0 returns the body of the sequence extension in params, from
// the byte with extension_start_code_identifier.
func mpeg2Extension0(params []byte) []byte {
	var ext []byte
	forEachStartCode(params, func(pos int) bool {
		if params[pos] == mpeg2Extension && pos+1 < len(params) && params[pos+1]>>4 == mpeg2SequenceExtID {
			ext = params[pos+1:]
			return false
		}
		return true
	})
	return ext
}
