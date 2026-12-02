package ts

import "fmt"

// Stream types (H.222.0 Table 2-34, and the user private ones of ATSC A/52,
// ANSI/SCTE 35 and others).
const (
	StreamTypeMPEG1Video    = 0x01
	StreamTypeMPEG2Video    = 0x02
	StreamTypeMPEG1Audio    = 0x03
	StreamTypeMPEG2Audio    = 0x04
	StreamTypePrivateSect   = 0x05
	StreamTypePrivatePES    = 0x06
	StreamTypeAACADTS       = 0x0f
	StreamTypeMPEG4Video    = 0x10
	StreamTypeAACLATM       = 0x11
	StreamTypeMetadataPES   = 0x15
	StreamTypeAVC           = 0x1b
	StreamTypeJPEG2000      = 0x21
	StreamTypeHEVC          = 0x24
	StreamTypeMPEGH3DAudio  = 0x2d
	StreamTypeJPEGXS        = 0x32
	StreamTypeVVC           = 0x33
	StreamTypeAC3           = 0x81
	StreamTypeSCTE27        = 0x82
	StreamTypeSCTE35        = 0x86
	StreamTypeEAC3          = 0x87
	StreamTypeDTSHD         = 0x88
	StreamTypeATSCDataTable = 0x95
)

var streamTypeNames = map[uint8]string{
	StreamTypeMPEG1Video: "MPEG-1 video", StreamTypeMPEG2Video: "MPEG-2 video",
	StreamTypeMPEG1Audio: "MPEG-1 audio", StreamTypeMPEG2Audio: "MPEG-2 audio",
	StreamTypePrivateSect: "private sections", StreamTypePrivatePES: "private PES data",
	0x07: "MHEG", 0x08: "DSM-CC", 0x09: "H.222.1", 0x0a: "DSM-CC multi-protocol encapsulation",
	0x0b: "DSM-CC U-N messages", 0x0c: "DSM-CC stream descriptors", 0x0d: "DSM-CC sections",
	0x0e: "auxiliary", StreamTypeAACADTS: "AAC audio (ADTS)", StreamTypeMPEG4Video: "MPEG-4 visual",
	StreamTypeAACLATM: "AAC audio (LATM)", 0x12: "SL-packetized stream in PES",
	0x13: "SL-packetized stream in sections", 0x14: "DSM-CC synchronized download",
	StreamTypeMetadataPES: "metadata in PES", 0x16: "metadata in sections", 0x17: "metadata in data carousel",
	0x18: "metadata in object carousel", 0x19: "metadata in synchronized download", 0x1a: "IPMP",
	StreamTypeAVC: "H.264/AVC video", 0x1c: "MPEG-4 audio (raw)", 0x1d: "MPEG-4 text",
	0x1e: "auxiliary video", 0x1f: "SVC video", 0x20: "MVC video", StreamTypeJPEG2000: "JPEG 2000 video",
	StreamTypeHEVC: "H.265/HEVC video", 0x25: "HEVC temporal sub-bitstream", 0x2c: "MPEG-H 3D audio (main)",
	StreamTypeMPEGH3DAudio: "MPEG-H 3D audio", 0x2e: "MPEG-H 3D audio (auxiliary)",
	StreamTypeJPEGXS: "JPEG XS video", StreamTypeVVC: "H.266/VVC video", 0x34: "VVC temporal sub-bitstream",
	0x7f: "IPMP", StreamTypeAC3: "AC-3 audio (ATSC)", StreamTypeSCTE27: "SCTE 27 subtitles",
	StreamTypeSCTE35: "SCTE 35 splice information", StreamTypeEAC3: "E-AC-3 audio (ATSC)",
	StreamTypeDTSHD: "DTS-HD audio", StreamTypeATSCDataTable: "ATSC data service table",
}

// StreamTypeName names a stream_type.
func StreamTypeName(t uint8) string {
	if n := streamTypeNames[t]; n != "" {
		return n
	}
	if t >= 0x80 {
		return "user private"
	}
	return "reserved"
}

// Kind is what a stream is for.
type Kind uint8

// The kinds of streams.
const (
	KindOther    Kind = iota
	KindVideo         // pictures
	KindAudio         // sound
	KindSubtitle      // subtitles and teletext
	KindData          // data that goes with the pictures: ancillary data, timed metadata
	KindCue           // SCTE 35 splice information
)

func (k Kind) String() string {
	switch k {
	case KindVideo:
		return "video"
	case KindAudio:
		return "audio"
	case KindSubtitle:
		return "subtitle"
	case KindData:
		return "data"
	case KindCue:
		return "cue"
	}
	return "other"
}

// Codec names, as Class gives them.
const (
	CodecMPEG1Video   = "mpeg1video"
	CodecMPEG2Video   = "mpeg2video"
	CodecAVC          = "avc"
	CodecHEVC         = "hevc"
	CodecVVC          = "vvc"
	CodecMPEGAudio    = "mpeg-audio"
	CodecAAC          = "aac"
	CodecAACLATM      = "aac-latm"
	CodecAC3          = "ac-3"
	CodecEAC3         = "ec-3"
	CodecAC4          = "ac-4"
	CodecDTS          = "dts"
	CodecOpus         = "opus"
	CodecS302M        = "smpte-302m"
	CodecMPEGH        = "mpegh-3d-audio"
	CodecTeletext     = "teletext"
	CodecDVBSubtitles = "dvb-subtitles"
	CodecTTML         = "ttml"
	CodecSMPTE2038    = "smpte-2038"
	CodecSCTE35       = "scte-35"
	CodecID3          = "id3"
	CodecKLV          = "klv"
)

// Class is what a stream of a PMT is, told from its stream type and
// descriptors.
type Class struct {
	Kind Kind
	// Codec is one of the Codec names, or "" for a stream that is not known.
	Codec string
	// Sections: the stream carries sections, not PES.
	Sections bool
}

// Descriptor returns the stream's first descriptor with the tag.
func (es *ElementaryStream) Descriptor(tag uint8) (Descriptor, bool) {
	for _, d := range es.Descriptors {
		if d.Tag == tag {
			return d, true
		}
	}
	return Descriptor{}, false
}

// Registered reports a registration descriptor with one of the format
// identifiers.
func (es *ElementaryStream) Registered(formats ...string) bool {
	for _, d := range es.Descriptors {
		id := d.FormatIdentifier()
		for _, f := range formats {
			if id != "" && id == f {
				return true
			}
		}
	}
	return false
}

func (es *ElementaryStream) has(tag uint8) bool {
	_, ok := es.Descriptor(tag)
	return ok
}

func (es *ElementaryStream) hasExtension(ext uint8) bool {
	for _, d := range es.Descriptors {
		if t, ok := d.ExtensionTag(); ok && t == ext {
			return true
		}
	}
	return false
}

// carriesSections reports the stream types whose streams are sections (H.222.0
// Table 2-34, ANSI/SCTE 27, ANSI/SCTE 35, ATSC A/90).
func carriesSections(streamType uint8) bool {
	switch streamType {
	case StreamTypePrivateSect, 0x0a, 0x0b, 0x0c, 0x0d, 0x13, 0x14, 0x16, 0x17, 0x18, 0x19,
		StreamTypeSCTE27, StreamTypeSCTE35, StreamTypeATSCDataTable:
		return true
	}
	return false
}

// Class tells what the stream is. Private PES data (stream type 6) is known by
// its descriptors, as DVB and SMPTE signal AC-3, E-AC-3, AC-4, DTS, teletext,
// subtitles and ancillary data.
func (es *ElementaryStream) Class() Class {
	switch es.StreamType {
	case StreamTypeMPEG1Video:
		return Class{Kind: KindVideo, Codec: CodecMPEG1Video}
	case StreamTypeMPEG2Video:
		return Class{Kind: KindVideo, Codec: CodecMPEG2Video}
	case StreamTypeAVC:
		return Class{Kind: KindVideo, Codec: CodecAVC}
	case StreamTypeHEVC:
		return Class{Kind: KindVideo, Codec: CodecHEVC}
	case StreamTypeVVC:
		return Class{Kind: KindVideo, Codec: CodecVVC}
	case StreamTypeMPEG4Video, StreamTypeJPEG2000, StreamTypeJPEGXS:
		return Class{Kind: KindVideo}
	case StreamTypeMPEG1Audio, StreamTypeMPEG2Audio:
		return Class{Kind: KindAudio, Codec: CodecMPEGAudio}
	case StreamTypeAACADTS:
		return Class{Kind: KindAudio, Codec: CodecAAC}
	case StreamTypeAACLATM:
		return Class{Kind: KindAudio, Codec: CodecAACLATM}
	case StreamTypeAC3:
		return Class{Kind: KindAudio, Codec: CodecAC3}
	case StreamTypeEAC3:
		return Class{Kind: KindAudio, Codec: CodecEAC3}
	case StreamTypeDTSHD:
		return Class{Kind: KindAudio, Codec: CodecDTS}
	case 0x2c, StreamTypeMPEGH3DAudio, 0x2e:
		return Class{Kind: KindAudio, Codec: CodecMPEGH}
	case 0x1c:
		return Class{Kind: KindAudio}
	case StreamTypeSCTE35:
		return Class{Kind: KindCue, Codec: CodecSCTE35, Sections: true}
	case StreamTypeSCTE27:
		return Class{Kind: KindSubtitle, Sections: true}
	case StreamTypeMetadataPES:
		if es.Registered("ID3 ") {
			return Class{Kind: KindData, Codec: CodecID3}
		}
		if es.Registered("KLVA") {
			return Class{Kind: KindData, Codec: CodecKLV}
		}
		return Class{Kind: KindData}
	case StreamTypePrivatePES:
		return es.privateClass()
	}
	return Class{Sections: carriesSections(es.StreamType)}
}

func (es *ElementaryStream) privateClass() Class {
	switch {
	case es.has(TagAC3), es.Registered("AC-3"):
		return Class{Kind: KindAudio, Codec: CodecAC3}
	case es.has(TagEnhancedAC3), es.Registered("EAC3"):
		return Class{Kind: KindAudio, Codec: CodecEAC3}
	case es.hasExtension(ExtAC4), es.Registered("AC-4"):
		return Class{Kind: KindAudio, Codec: CodecAC4}
	case es.has(TagDTS), es.Registered("DTS1", "DTS2", "DTS3"):
		return Class{Kind: KindAudio, Codec: CodecDTS}
	case es.Registered("Opus"):
		return Class{Kind: KindAudio, Codec: CodecOpus}
	case es.Registered("BSSD"):
		return Class{Kind: KindAudio, Codec: CodecS302M}
	case es.has(TagAAC):
		return Class{Kind: KindAudio, Codec: CodecAACLATM}
	case es.Registered("HEVC"):
		return Class{Kind: KindVideo, Codec: CodecHEVC}
	case es.has(TagTeletext), es.has(TagVBITeletext):
		return Class{Kind: KindSubtitle, Codec: CodecTeletext}
	case es.has(TagSubtitling):
		return Class{Kind: KindSubtitle, Codec: CodecDVBSubtitles}
	case es.hasExtension(ExtTTMLSubtitling):
		return Class{Kind: KindSubtitle, Codec: CodecTTML}
	case es.has(TagANCData), es.Registered("VANC"):
		return Class{Kind: KindData, Codec: CodecSMPTE2038}
	case es.Registered("KLVA"):
		return Class{Kind: KindData, Codec: CodecKLV}
	case es.Registered("ID3 "):
		return Class{Kind: KindData, Codec: CodecID3}
	}
	return Class{Kind: KindData}
}

// Label names the stream for a person: its codec, or its stream type.
func (es *ElementaryStream) Label() string {
	if c := es.Class(); c.Codec != "" {
		return c.Codec
	}
	return fmt.Sprintf("%s (0x%02x)", StreamTypeName(es.StreamType), es.StreamType)
}
