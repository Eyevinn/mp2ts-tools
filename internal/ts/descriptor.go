package ts

import (
	"encoding/hex"
	"fmt"
)

// Descriptor tags that this package reads: of ITU-T H.222.0 (below 0x40), of
// ETSI EN 300 468 (0x40 to 0x7F), and those of ATSC A/52 and A/65, ANSI/SCTE 35
// and SMPTE ST 2038 in the user private range.
const (
	TagRegistration        = 0x05
	TagDataStreamAlignment = 0x06
	TagCA                  = 0x09
	TagISO639Language      = 0x0a
	TagMaximumBitrate      = 0x0e
	TagAVCVideo            = 0x28
	TagHEVCVideo           = 0x38
	TagVBITeletext         = 0x46
	TagService             = 0x48
	TagStreamIdentifier    = 0x52
	TagTeletext            = 0x56
	TagSubtitling          = 0x59
	TagPrivateDataSpec     = 0x5f
	TagAC3                 = 0x6a
	TagEnhancedAC3         = 0x7a
	TagDTS                 = 0x7b
	TagAAC                 = 0x7c
	TagExtension           = 0x7f
	TagATSCAC3             = 0x81
	TagCaptionService      = 0x86
	TagCueIdentifier       = 0x8a
	TagANCData             = 0xc4
	TagATSCEnhancedAC3     = 0xcc
)

// Tags of the DVB extension descriptor (ETSI EN 300 468 Table 109).
const (
	ExtSupplementaryAudio = 0x06
	ExtAC4                = 0x15
	ExtAudioPreselection  = 0x19
	ExtTTMLSubtitling     = 0x20
)

var descriptorNames = map[uint8]string{
	0x02: "video_stream", 0x03: "audio_stream", 0x04: "hierarchy", TagRegistration: "registration",
	TagDataStreamAlignment: "data_stream_alignment", 0x07: "target_background_grid", 0x08: "video_window",
	TagCA: "CA", TagISO639Language: "ISO_639_language", 0x0b: "system_clock",
	0x0c: "multiplex_buffer_utilization", 0x0d: "copyright", TagMaximumBitrate: "maximum_bitrate",
	0x0f: "private_data_indicator", 0x10: "smoothing_buffer", 0x11: "STD", 0x12: "IBP",
	0x1b: "MPEG-4_video", 0x1c: "MPEG-4_audio", 0x1d: "IOD", 0x1e: "SL", 0x1f: "FMC",
	0x25: "metadata_pointer", 0x26: "metadata", 0x27: "metadata_STD", TagAVCVideo: "AVC_video",
	0x2a: "AVC_timing_and_HRD", 0x2b: "MPEG-2_AAC_audio", 0x2e: "MPEG-4_audio_extension",
	0x32: "J2K_video", TagHEVCVideo: "HEVC_video", 0x39: "VVC_video", 0x3f: "MPEG_extension",
	0x45: "VBI_data", TagVBITeletext: "VBI_teletext", TagService: "service", 0x50: "component",
	TagStreamIdentifier: "stream_identifier", 0x53: "CA_identifier", TagTeletext: "teletext",
	TagSubtitling: "subtitling", TagPrivateDataSpec: "private_data_specifier", 0x66: "data_broadcast_id",
	TagAC3: "AC-3", 0x6b: "ancillary_data", 0x6f: "application_signalling", 0x70: "adaptation_field_data",
	TagEnhancedAC3: "enhanced_AC-3", TagDTS: "DTS", TagAAC: "AAC", TagExtension: "extension",
	TagATSCAC3: "AC-3_audio_stream", TagCaptionService: "caption_service", 0x87: "content_advisory",
	TagCueIdentifier: "cue_identifier", TagANCData: "ANC_data", TagATSCEnhancedAC3: "E-AC-3_audio_stream",
}

// Name returns the name of the descriptor, without "_descriptor", or "" for a
// tag this package does not know. A tag from 0x80 is named as ATSC, SCTE and
// SMPTE use it, though it is free for other uses.
func (d Descriptor) Name() string { return descriptorNames[d.Tag] }

// Hex returns the descriptor's bytes after its length as a hex string.
func (d Descriptor) Hex() string { return hex.EncodeToString(d.Data) }

// Registration is a registration descriptor (H.222.0, 2.6.8).
type Registration struct {
	// FormatIdentifier is the four characters of the format_identifier, such
	// as "CUEI", or its value as 0x and eight hex digits when they are not
	// printable.
	FormatIdentifier string `json:"formatIdentifier"`
	// AdditionalInfo is what follows the identifier, as hex.
	AdditionalInfo string `json:"additionalInfo,omitzero"`
}

// Language is an entry of an ISO 639 language descriptor (H.222.0, 2.6.18).
type Language struct {
	Code      string `json:"language"`
	AudioType string `json:"audioType,omitzero"`
}

// CA is a conditional access descriptor (H.222.0, 2.6.16).
type CA struct {
	SystemID uint16 `json:"systemId"`
	PID      int    `json:"pid"`
}

// MaximumBitrate is a maximum bitrate descriptor (H.222.0, 2.6.26), in bit/s.
type MaximumBitrate struct {
	Bitrate int `json:"bitrate"`
}

// DataStreamAlignment is a data stream alignment descriptor (H.222.0, 2.6.10).
type DataStreamAlignment struct {
	AlignmentType uint8 `json:"alignmentType"`
}

// AVCVideo is an AVC video descriptor (H.222.0, 2.6.64).
type AVCVideo struct {
	Profile         uint8 `json:"profileIdc"`
	ConstraintFlags uint8 `json:"constraintFlags"`
	Level           uint8 `json:"levelIdc"`
	StillPresent    bool  `json:"stillPresent,omitzero"`
	Picture24Hour   bool  `json:"24HourPicture,omitzero"`
}

// HEVCVideo is an HEVC video descriptor (H.222.0, 2.6.95).
type HEVCVideo struct {
	ProfileSpace      uint8 `json:"profileSpace,omitzero"`
	Tier              uint8 `json:"tier"`
	Profile           uint8 `json:"profileIdc"`
	Level             uint8 `json:"levelIdc"`
	ProgressiveSource bool  `json:"progressiveSource,omitzero"`
	InterlacedSource  bool  `json:"interlacedSource,omitzero"`
	FrameOnly         bool  `json:"frameOnlyConstraint,omitzero"`
	StillPresent      bool  `json:"stillPresent,omitzero"`
	Picture24Hour     bool  `json:"24HourPicture,omitzero"`
	// HDRWCG is HDR_WCG_idc: 0 SDR, 1 wide colour gamut only, 2 HDR and wide
	// colour gamut, 3 no indication.
	HDRWCG uint8 `json:"hdrWcgIdc"`
}

// TeletextPage is an entry of a teletext or VBI teletext descriptor (ETSI EN
// 300 468, 6.2.43 and 6.2.48).
type TeletextPage struct {
	Language string `json:"language"`
	// Type is "initial page", "subtitles", "additional information",
	// "programme schedule" or "subtitles for hearing impaired".
	Type string `json:"type"`
	// Page is the page number as shown: the magazine and two hex digits.
	Page string `json:"page"`
}

// SubtitlingService is an entry of a subtitling descriptor (ETSI EN 300 468,
// 6.2.41).
type SubtitlingService struct {
	Language string `json:"language"`
	// Type is the subtitling_type, which is a component_type of stream_content 3.
	Type            uint8  `json:"subtitlingType"`
	HardOfHearing   bool   `json:"hardOfHearing,omitzero"`
	CompositionPage uint16 `json:"compositionPage"`
	AncillaryPage   uint16 `json:"ancillaryPage"`
}

// ServiceInfo is a service descriptor (ETSI EN 300 468, 6.2.33).
type ServiceInfo struct {
	Type     uint8  `json:"serviceType"`
	TypeName string `json:"serviceTypeName,omitzero"`
	Provider string `json:"provider"`
	Name     string `json:"name"`
}

// StreamIdentifier is a stream identifier descriptor (ETSI EN 300 468, 6.2.39).
type StreamIdentifier struct {
	ComponentTag uint8 `json:"componentTag"`
}

// PrivateDataSpecifier is a private data specifier descriptor (ETSI EN 300
// 468, 6.2.31).
type PrivateDataSpecifier struct {
	Specifier string `json:"specifier"`
}

// DVBAC3 is an AC-3 or enhanced AC-3 descriptor (ETSI EN 300 468 Annex D).
type DVBAC3 struct {
	ComponentType *uint8 `json:"componentType,omitzero"`
	BSID          *uint8 `json:"bsid,omitzero"`
	MainID        *uint8 `json:"mainId,omitzero"`
	ASVC          *uint8 `json:"asvc,omitzero"`
	// MixInfoExists and Substreams are of the enhanced AC-3 descriptor.
	MixInfoExists bool    `json:"mixInfoExists,omitzero"`
	Substreams    []uint8 `json:"substreams,omitzero"`
}

// DVBAAC is an AAC descriptor (ETSI EN 300 468 Annex H).
type DVBAAC struct {
	ProfileAndLevel uint8  `json:"profileAndLevel"`
	AACType         *uint8 `json:"aacType,omitzero"`
}

// Extension is a DVB extension descriptor (ETSI EN 300 468, 6.2.16).
type Extension struct {
	Tag  uint8  `json:"extensionTag"`
	Name string `json:"extensionName,omitzero"`
	Data string `json:"data,omitzero"`
}

// ATSCAC3 is an AC-3 audio stream descriptor (ATSC A/52 Annex A, A4.3).
type ATSCAC3 struct {
	SampleRateCode uint8 `json:"sampleRateCode"`
	BSID           uint8 `json:"bsid"`
	// Bitrate is in bit/s. UpperLimit says that it is a limit and not exact.
	Bitrate      int   `json:"bitrate,omitzero"`
	UpperLimit   bool  `json:"bitrateIsUpperLimit,omitzero"`
	SurroundMode uint8 `json:"surroundMode"`
	BSMod        uint8 `json:"bsmod"`
	NumChannels  uint8 `json:"numChannels"`
	FullService  bool  `json:"fullService"`
}

// CaptionService is an entry of a caption service descriptor (ATSC A/65, 6.9.2).
type CaptionService struct {
	Language string `json:"language"`
	// Service is "CC1" or "CC3" for the line 21 fields of CTA-608, and
	// "service N" for a CTA-708 service.
	Service         string `json:"service"`
	EasyReader      bool   `json:"easyReader,omitzero"`
	WideAspectRatio bool   `json:"wideAspectRatio,omitzero"`
}

// CueIdentifier is a cue identifier descriptor (ANSI/SCTE 35, 8.2).
type CueIdentifier struct {
	CueStreamType uint8 `json:"cueStreamType"`
}

var audioTypes = [...]string{"", "clean effects", "hearing impaired", "visual impaired commentary"}

var teletextTypes = [...]string{"", "initial page", "subtitles", "additional information", "programme schedule",
	"subtitles for hearing impaired"}

var serviceTypes = map[uint8]string{
	0x01: "digital television", 0x02: "digital radio", 0x03: "teletext", 0x04: "NVOD reference",
	0x05: "NVOD time-shifted", 0x06: "mosaic", 0x07: "FM radio", 0x0a: "advanced codec digital radio",
	0x0b: "H.264/AVC mosaic", 0x0c: "data broadcast", 0x11: "MPEG-2 HD digital television",
	0x16: "H.264/AVC SD digital television", 0x19: "H.264/AVC HD digital television",
	0x1c: "H.264/AVC frame compatible plano-stereoscopic HD digital television",
	0x1f: "HEVC digital television", 0x20: "HEVC UHD digital television",
}

var extensionNames = map[uint8]string{
	0x00: "image_icon", 0x04: "T2_delivery_system", ExtSupplementaryAudio: "supplementary_audio",
	0x0e: "DTS-HD", 0x0f: "DTS_Neural", 0x11: "T2MI", 0x13: "URI_linkage", ExtAC4: "AC-4",
	ExtAudioPreselection: "audio_preselection", ExtTTMLSubtitling: "TTML_subtitling", 0x21: "DTS-UHD",
}

// atscAC3Bitrates is bit_rate_code to kbit/s (ATSC A/52 Table A4.3).
var atscAC3Bitrates = [19]int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640}

func language(b []byte) string {
	for _, c := range b[:3] {
		if c < 0x20 || c > 0x7e {
			return "0x" + hex.EncodeToString(b[:3])
		}
	}
	return string(b[:3])
}

func named(names []string, v uint8) string {
	if int(v) < len(names) && names[v] != "" {
		return names[v]
	}
	if v == 0 {
		return ""
	}
	return fmt.Sprintf("reserved (%d)", v)
}

// FormatIdentifier returns the format_identifier of a registration
// descriptor, and "" for another descriptor.
func (d Descriptor) FormatIdentifier() string {
	if d.Tag != TagRegistration || len(d.Data) < 4 {
		return ""
	}
	for _, c := range d.Data[:4] {
		if c < 0x20 || c > 0x7e {
			return "0x" + hex.EncodeToString(d.Data[:4])
		}
	}
	return string(d.Data[:4])
}

// ExtensionTag returns the descriptor_tag_extension of a DVB extension
// descriptor.
func (d Descriptor) ExtensionTag() (uint8, bool) {
	if d.Tag != TagExtension || len(d.Data) < 1 {
		return 0, false
	}
	return d.Data[0], true
}

// Decode returns what the descriptor says as one of the descriptor types of
// this package, or a slice of one for a descriptor that is a list. It returns
// nil for a descriptor that this package does not read, or that is too short.
func (d Descriptor) Decode() any {
	b := d.Data
	switch d.Tag {
	case TagRegistration:
		if len(b) >= 4 {
			return &Registration{FormatIdentifier: d.FormatIdentifier(), AdditionalInfo: hex.EncodeToString(b[4:])}
		}
	case TagDataStreamAlignment:
		if len(b) >= 1 {
			return &DataStreamAlignment{AlignmentType: b[0]}
		}
	case TagCA:
		if len(b) >= 4 {
			return &CA{SystemID: uint16(be16(b)), PID: be16(b[2:]) & 0x1fff}
		}
	case TagISO639Language:
		var ls []Language
		for ; len(b) >= 4; b = b[4:] {
			ls = append(ls, Language{Code: language(b), AudioType: named(audioTypes[:], b[3])})
		}
		return ls
	case TagMaximumBitrate:
		if len(b) >= 3 {
			// In units of 50 bytes/s.
			return &MaximumBitrate{Bitrate: (int(b[0]&0x3f)<<16 | be16(b[1:])) * 400}
		}
	case TagAVCVideo:
		if len(b) >= 4 {
			return &AVCVideo{Profile: b[0], ConstraintFlags: b[1], Level: b[2], StillPresent: b[3]&0x80 != 0,
				Picture24Hour: b[3]&0x40 != 0}
		}
	case TagHEVCVideo:
		if len(b) >= 13 {
			return &HEVCVideo{ProfileSpace: b[0] >> 6, Tier: b[0] >> 5 & 1, Profile: b[0] & 0x1f,
				ProgressiveSource: b[5]&0x80 != 0, InterlacedSource: b[5]&0x40 != 0, FrameOnly: b[5]&0x10 != 0,
				Level: b[11], StillPresent: b[12]&0x40 != 0, Picture24Hour: b[12]&0x20 != 0, HDRWCG: b[12] & 0x3}
		}
	case TagTeletext, TagVBITeletext:
		return d.TeletextPages()
	case TagSubtitling:
		var ss []SubtitlingService
		for ; len(b) >= 8; b = b[8:] {
			ss = append(ss, SubtitlingService{Language: language(b), Type: b[3], HardOfHearing: b[3]&0xf0 == 0x20,
				CompositionPage: uint16(be16(b[4:])), AncillaryPage: uint16(be16(b[6:]))})
		}
		return ss
	case TagService:
		if len(b) >= 2 && 2+int(b[1]) < len(b) {
			provider := b[2 : 2+int(b[1])]
			rest := b[2+int(b[1]):]
			if 1+int(rest[0]) <= len(rest) {
				return &ServiceInfo{Type: b[0], TypeName: serviceTypes[b[0]], Provider: DecodeText(provider),
					Name: DecodeText(rest[1 : 1+int(rest[0])])}
			}
		}
	case TagStreamIdentifier:
		if len(b) >= 1 {
			return &StreamIdentifier{ComponentTag: b[0]}
		}
	case TagPrivateDataSpec:
		if len(b) >= 4 {
			return &PrivateDataSpecifier{Specifier: "0x" + hex.EncodeToString(b[:4])}
		}
	case TagAC3, TagEnhancedAC3:
		return decodeDVBAC3(b, d.Tag == TagEnhancedAC3)
	case TagAAC:
		if len(b) >= 1 {
			a := &DVBAAC{ProfileAndLevel: b[0]}
			if len(b) >= 3 && b[1]&0x80 != 0 {
				a.AACType = &b[2]
			}
			return a
		}
	case TagExtension:
		if len(b) >= 1 {
			return &Extension{Tag: b[0], Name: extensionNames[b[0]], Data: hex.EncodeToString(b[1:])}
		}
	case TagATSCAC3:
		if len(b) >= 3 {
			a := &ATSCAC3{SampleRateCode: b[0] >> 5, BSID: b[0] & 0x1f, SurroundMode: b[1] & 0x3, BSMod: b[2] >> 5,
				NumChannels: b[2] >> 1 & 0xf, FullService: b[2]&1 != 0}
			if code := int(b[1] >> 2); code&0x1f < len(atscAC3Bitrates) {
				a.Bitrate, a.UpperLimit = atscAC3Bitrates[code&0x1f]*1000, code&0x20 != 0
			}
			return a
		}
	case TagCaptionService:
		return d.CaptionServices()
	case TagCueIdentifier:
		if len(b) >= 1 {
			return &CueIdentifier{CueStreamType: b[0]}
		}
	}
	return nil
}

// TeletextPages returns the pages of a teletext or VBI teletext descriptor.
func (d Descriptor) TeletextPages() []TeletextPage {
	if d.Tag != TagTeletext && d.Tag != TagVBITeletext {
		return nil
	}
	var ps []TeletextPage
	for b := d.Data; len(b) >= 5; b = b[5:] {
		magazine := b[3] & 0x7
		if magazine == 0 {
			magazine = 8
		}
		ps = append(ps, TeletextPage{Language: language(b), Type: named(teletextTypes[:], b[3]>>3),
			Page: fmt.Sprintf("%d%02x", magazine, b[4])})
	}
	return ps
}

// CaptionServices returns the services of a caption service descriptor.
func (d Descriptor) CaptionServices() []CaptionService {
	if d.Tag != TagCaptionService || len(d.Data) < 1 {
		return nil
	}
	var cs []CaptionService
	b := d.Data[1:]
	for n := int(d.Data[0] & 0x1f); n > 0 && len(b) >= 6; n, b = n-1, b[6:] {
		c := CaptionService{Language: language(b), EasyReader: b[4]&0x80 != 0, WideAspectRatio: b[4]&0x40 != 0}
		switch {
		case b[3]&0x80 != 0:
			c.Service = fmt.Sprintf("service %d", b[3]&0x3f)
		case b[3]&0x01 != 0:
			c.Service = "CC3"
		default:
			c.Service = "CC1"
		}
		cs = append(cs, c)
	}
	return cs
}

func decodeDVBAC3(b []byte, enhanced bool) any {
	if len(b) < 1 {
		return nil
	}
	a := &DVBAC3{}
	flags, b := b[0], b[1:]
	next := func(flag byte) *uint8 {
		if flags&flag == 0 || len(b) == 0 {
			return nil
		}
		v := b[0]
		b = b[1:]
		return &v
	}
	a.ComponentType, a.BSID, a.MainID, a.ASVC = next(0x80), next(0x40), next(0x20), next(0x10)
	if enhanced {
		a.MixInfoExists = flags&0x08 != 0
		for _, flag := range []byte{0x04, 0x02, 0x01} {
			if v := next(flag); v != nil {
				a.Substreams = append(a.Substreams, *v)
			}
		}
	}
	return a
}
