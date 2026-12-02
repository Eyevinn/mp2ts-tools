package internal

import "fmt"

// channelLayout names a number of full range and low frequency channels.
func channelLayout(full, lfe int) string {
	switch {
	case full == 1 && lfe == 0:
		return "mono"
	case full == 2 && lfe == 0:
		return "stereo"
	}
	return fmt.Sprintf("%d.%d", full, lfe)
}

func (a *AudioInfo) setChannels(full, lfe int) {
	a.Channels, a.ChannelLayout = full+lfe, channelLayout(full, lfe)
}

var (
	adtsProfiles = [4]string{"AAC Main", "AAC LC", "AAC SSR", "AAC LTP"}
	// adtsChannels is the channel_configuration as full range and low
	// frequency channels (ISO/IEC 14496-3 Table 1.19). 0 is given in the
	// stream instead.
	adtsChannels = [8][2]int{{}, {1, 0}, {2, 0}, {3, 0}, {4, 0}, {5, 0}, {5, 1}, {7, 1}}
	// ac3Channels is the full range channels of an acmod (ATSC A/52 Table 5.8).
	ac3Channels = [8]int{2, 1, 2, 3, 3, 4, 4, 5}
)

// describeAudioFrame tells what the header of an audio frame says. h is the
// header as parseAudioFrameHeader read it.
func describeAudioFrame(codec audioCodec, d []byte, h audioFrameHeader) AudioInfo {
	info := AudioInfo{SampleRate: h.sampleRate}
	if h.sampleRate > 0 {
		info.FrameMs = round3(1000 * float64(h.samples) / float64(h.sampleRate))
	}
	// codedBitrate is of a frame of the header's size, for the codecs whose
	// frames all have one size.
	codedBitrate := 0
	if h.samples > 0 {
		codedBitrate = h.size * 8 * h.sampleRate / h.samples
	}
	switch codec {
	case audioADTS:
		info.Profile = adtsProfiles[d[2]>>6]
		if c := adtsChannels[(d[2]&0x1)<<2|d[3]>>6]; c[0] > 0 {
			info.setChannels(c[0], c[1])
		}
	case audioMPEG:
		version := "MPEG-1"
		switch d[1] >> 3 & 0x3 {
		case 2:
			version = "MPEG-2"
		case 0:
			version = "MPEG-2.5"
		}
		info.Profile = fmt.Sprintf("%s Layer %d", version, 4-int(d[1]>>1&0x3))
		info.setChannels(2, 0)
		if d[3]>>6 == 3 {
			info.setChannels(1, 0)
		}
		info.CodedBitrate = round1000(codedBitrate)
	case audioAC3:
		if len(d) < 8 {
			break
		}
		if bsid := d[5] >> 3; bsid > 10 { // E-AC-3, ATSC A/52 Annex E
			info.Profile = "E-AC-3"
			info.setChannels(ac3Channels[d[4]>>1&0x7], int(d[4]&0x1))
			info.CodedBitrate = round1000(codedBitrate)
			break
		}
		info.Profile = "AC-3"
		// acmod is followed by the mix levels that it calls for, and those by
		// lfeon (ATSC A/52, 5.3.2).
		acmod := int(d[6] >> 5)
		at := 6*8 + 3
		if acmod&0x1 != 0 && acmod != 1 {
			at += 2 // cmixlev
		}
		if acmod&0x4 != 0 {
			at += 2 // surmixlev
		}
		if acmod == 2 {
			at += 2 // dsurmod
		}
		lfe, _ := readBits(d, at, 1)
		info.setChannels(ac3Channels[acmod], int(lfe))
		info.CodedBitrate = round1000(codedBitrate)
	}
	return info
}

// round1000 rounds a bitrate that integer division left just below a multiple
// of 1000 bit/s.
func round1000(v int) int { return (v + 500) / 1000 * 1000 }
