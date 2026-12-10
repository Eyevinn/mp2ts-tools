package internal

import (
	"fmt"

	"github.com/Eyevinn/mp4ff/sei"
)

// PicTimingAvcOut is a richer representation of PicTimingAvcSEI that exposes all fields
// including those hidden by the mp4ff ClockTSAvc MarshalJSON. A message without pic_struct
// (pic_struct_present_flag 0 in the SPS VUI) has no pict_struct and no clocks.
type PicTimingAvcOut struct {
	PictStruct      *uint8          `json:"pict_struct,omitzero"`
	CpbRemovalDelay *uint           `json:"cpb_removal_delay,omitzero"`
	DpbOutputDelay  *uint           `json:"dpb_output_delay,omitzero"`
	Clocks          []ClockTSAvcOut `json:"clocks,omitzero"`
}

// ClockTSAvcOut exposes all fields of a clock timestamp from pic_timing SEI.
type ClockTSAvcOut struct {
	ClockTimeStampFlag bool   `json:"clock_timestamp_flag"`
	CtType             *byte  `json:"ct_type,omitzero"`
	NuitFieldBasedFlag *bool  `json:"nuit_field_based_flag,omitzero"`
	CountingType       *byte  `json:"counting_type,omitzero"`
	FullTimeStampFlag  *bool  `json:"full_timestamp_flag,omitzero"`
	DiscontinuityFlag  *bool  `json:"discontinuity_flag,omitzero"`
	CntDroppedFlag     *bool  `json:"cnt_dropped_flag,omitzero"`
	NFrames            *byte  `json:"n_frames,omitzero"`
	Time               string `json:"time,omitzero"`
	TimeOffset         *int   `json:"time_offset,omitzero"`
}

// picTimingAvcToOut converts a PicTimingAvcSEI to a richer output struct
// that exposes all clock timestamp fields hidden by MarshalJSON.
func picTimingAvcToOut(pt *sei.PicTimingAvcSEI) PicTimingAvcOut {
	var out PicTimingAvcOut
	if pt.CbpDbpDelay != nil {
		out.CpbRemovalDelay = &pt.CbpDbpDelay.CpbRemovalDelay
		out.DpbOutputDelay = &pt.CbpDbpDelay.DpbOutputDelay
	}
	if pt.NoPicStruct {
		return out
	}
	out.PictStruct = &pt.PictStruct
	out.Clocks = make([]ClockTSAvcOut, 0, len(pt.Clocks))
	for _, c := range pt.Clocks {
		co := ClockTSAvcOut{
			ClockTimeStampFlag: c.ClockTimeStampFlag,
		}
		if c.ClockTimeStampFlag {
			co.CtType = &c.CtType
			co.NuitFieldBasedFlag = &c.NuitFieldBasedFlag
			co.CountingType = &c.CountingType
			co.FullTimeStampFlag = &c.FullTimeStampFlag
			co.DiscontinuityFlag = &c.DiscontinuityFlag
			co.CntDroppedFlag = &c.CntDroppedFlag
			co.NFrames = &c.NFrames
			co.Time = fmt.Sprintf("%02d:%02d:%02d:%02d", c.Hours, c.Minutes, c.Seconds, c.NFrames)
			co.TimeOffset = &c.TimeOffsetValue
		}
		out.Clocks = append(out.Clocks, co)
	}
	return out
}
