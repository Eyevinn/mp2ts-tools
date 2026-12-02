package internal

import (
	"bytes"
	"encoding/hex"

	"github.com/Eyevinn/mp4ff/avc"
	"github.com/Eyevinn/mp4ff/hevc"
)

type psKey struct {
	kind string
	id   uint32
}

// paramSets keeps the parameter sets of an H.264 or H.265 stream: every set
// by its ID, parsed where it parses, and as the bytes last seen.
type paramSets struct {
	codec   Codec
	avcSPS  map[uint32]*avc.SPS
	avcPPS  map[uint32]*avc.PPS
	hevcVPS map[byte]*hevc.VPS
	hevcSPS map[uint32]*hevc.SPS
	hevcPPS map[uint32]*hevc.PPS
	raw     map[psKey][]byte
	// lastAVCSPS and lastHEVCSPS are the SPS seen last, to read the SEI
	// messages that come before the slice that says which SPS applies.
	lastAVCSPS  *avc.SPS
	lastHEVCSPS *hevc.SPS
}

func newParamSets(codec Codec) *paramSets {
	return &paramSets{
		codec:   codec,
		avcSPS:  make(map[uint32]*avc.SPS),
		avcPPS:  make(map[uint32]*avc.PPS),
		hevcVPS: make(map[byte]*hevc.VPS),
		hevcSPS: make(map[uint32]*hevc.SPS),
		hevcPPS: make(map[uint32]*hevc.PPS),
		raw:     make(map[psKey][]byte),
	}
}

// complete reports that a slice can be read: an SPS and a PPS are known.
func (p *paramSets) complete() bool {
	if p.codec == CODEC_HEVC {
		return len(p.hevcSPS) > 0 && len(p.hevcPPS) > 0
	}
	return len(p.avcSPS) > 0 && len(p.avcPPS) > 0
}

// kindOf returns VPS, SPS or PPS for a parameter set NAL unit, and "" for
// another one.
func (p *paramSets) kindOf(nalu []byte) string {
	if p.codec == CODEC_HEVC {
		switch hevc.GetNaluType(nalu[0]) {
		case hevc.NALU_VPS:
			return "VPS"
		case hevc.NALU_SPS:
			return "SPS"
		case hevc.NALU_PPS:
			return "PPS"
		}
		return ""
	}
	switch avc.GetNaluType(nalu[0]) {
	case avc.NALU_SPS:
		return "SPS"
	case avc.NALU_PPS:
		return "PPS"
	}
	return ""
}

// add takes a parameter set NAL unit of the kind that kindOf gives. It returns
// a record of the parameter set when it is new or differs from the one with
// its ID before, and nil when it is the same. A parameter set that does not
// parse is recorded with the error and the ID 0. A PPS is read with its SPS,
// so one that comes before any SPS, as in a stream that starts inside a GOP,
// waits for its next time.
func (p *paramSets) add(pid int, kind string, nalu []byte) *ParameterSetRecord {
	var (
		id      uint32
		details any
		err     error
	)
	if kind == "PPS" && len(p.avcSPS)+len(p.hevcSPS) == 0 {
		return nil
	}
	switch {
	case p.codec == CODEC_HEVC && kind == "VPS":
		var vps *hevc.VPS
		if vps, err = hevc.ParseVPSNALUnit(nalu); err == nil {
			id, details = uint32(vps.VpsID), vps
			p.hevcVPS[vps.VpsID] = vps
		}
	case p.codec == CODEC_HEVC && kind == "SPS":
		var sps *hevc.SPS
		if sps, err = hevc.ParseSPSNALUnitWithVPS(nalu, p.hevcVPS); err == nil {
			id, details = uint32(sps.SpsID), sps
			p.hevcSPS[id], p.lastHEVCSPS = sps, sps
		}
	case p.codec == CODEC_HEVC:
		var pps *hevc.PPS
		if pps, err = hevc.ParsePPSNALUnit(nalu, p.hevcSPS); err == nil {
			id, details = pps.PicParameterSetID, pps
			p.hevcPPS[id] = pps
		}
	case kind == "SPS":
		// An SPS whose VUI does not parse is still read for the rest.
		sps, vuiErr := avc.ParseSPSNALUnit(nalu, true)
		if vuiErr != nil {
			sps, err = avc.ParseSPSNALUnit(nalu, false)
		}
		if err == nil {
			id, details = sps.ParameterID, sps
			p.avcSPS[id], p.lastAVCSPS = sps, sps
		}
	default:
		var pps *avc.PPS
		if pps, err = avc.ParsePPSNALUnit(nalu, p.avcSPS); err == nil {
			id, details = pps.PicParameterSetID, pps
			p.avcPPS[id] = pps
		}
	}
	key := psKey{kind, id}
	if bytes.Equal(p.raw[key], nalu) {
		return nil
	}
	p.raw[key] = append([]byte(nil), nalu...)
	rec := &ParameterSetRecord{PID: pid, ParameterSet: kind, Nr: id, Hex: hex.EncodeToString(nalu), Length: len(nalu),
		Details: details}
	if err != nil {
		rec.Error = err.Error()
	}
	return rec
}
