package internal

import (
	"testing"

	"github.com/Eyevinn/mp4ff/sei"
)

func TestSEIPayloadPicTimingAvc(t *testing.T) {
	delays := &sei.CbpDbpDelay{CpbRemovalDelay: 0, DpbOutputDelay: 4}
	cases := []struct {
		name string
		msg  *sei.PicTimingAvcSEI
		want string
	}{
		{"delays only", &sei.PicTimingAvcSEI{CbpDbpDelay: delays, NoPicStruct: true},
			`{"cpb_removal_delay":0,"dpb_output_delay":4}`},
		{"pic_struct only", &sei.PicTimingAvcSEI{PictStruct: 0, Clocks: []sei.ClockTSAvc{{}}},
			`{"pict_struct":0,"clocks":[{"clock_timestamp_flag":false}]}`},
		{"both", &sei.PicTimingAvcSEI{CbpDbpDelay: delays, PictStruct: 3, Clocks: []sei.ClockTSAvc{}},
			`{"pict_struct":3,"cpb_removal_delay":0,"dpb_output_delay":4,"clocks":[]}`},
	}
	for _, c := range cases {
		got := seiPayload(c.msg)
		s, ok := got.(interface{ String() string })
		if !ok || s.String() != c.want {
			t.Errorf("%s: got %v, want %s", c.name, got, c.want)
		}
	}
}
