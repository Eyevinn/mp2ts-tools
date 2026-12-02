package internal

import (
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Comcast/gots/v2/scte35"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// CueInfo is an SCTE 35 splice_info_section.
type CueInfo struct {
	PID int `json:"pid"`
	// Packet is the index of the TS packet that the section ends in.
	Packet int64 `json:"packet"`
	// Command is splice_null, splice_schedule, splice_insert, time_signal,
	// bandwidth_reservation or private_command.
	Command      string  `json:"command"`
	EventID      *uint32 `json:"eventId,omitzero"`
	Cancel       bool    `json:"cancel,omitzero"`
	OutOfNetwork bool    `json:"outOfNetwork,omitzero"`
	Immediate    bool    `json:"immediate,omitzero"`
	// PTS is the time the command applies at, with pts_adjustment added, and
	// Duration that of the break, both in 90 kHz units.
	PTS          *int64             `json:"pts,omitzero"`
	Duration     *int64             `json:"duration,omitzero"`
	AutoReturn   bool               `json:"autoReturn,omitzero"`
	Segmentation []SegmentationInfo `json:"segmentation,omitempty"`
}

// SegmentationInfo is a segmentation descriptor of an SCTE 35 section.
type SegmentationInfo struct {
	EventID uint32 `json:"eventId"`
	Cancel  bool   `json:"cancel,omitzero"`
	TypeID  uint8  `json:"typeId"`
	// Type names the segmentation_type_id, as ProviderAdvertisementStart.
	Type     string `json:"type,omitzero"`
	Duration *int64 `json:"duration,omitzero"`
	UPIDType uint8  `json:"upidType,omitzero"`
	// UPID is the segmentation_upid as text when all of it is printable, else
	// as 0x and hex digits.
	UPID             string `json:"upid,omitzero"`
	SegmentNumber    uint8  `json:"segmentNumber,omitzero"`
	SegmentsExpected uint8  `json:"segmentsExpected,omitzero"`
}

var spliceCommands = map[scte35.SpliceCommandType]string{
	scte35.SpliceNull:           "splice_null",
	scte35.SpliceSchedule:       "splice_schedule",
	scte35.SpliceInsert:         "splice_insert",
	scte35.TimeSignal:           "time_signal",
	scte35.BandwidthReservation: "bandwidth_reservation",
	scte35.PrivateCommand:       "private_command",
}

// cueList reads the sections of the SCTE 35 streams. It counts the sections of
// every stream that carries sections.
type cueList struct {
	list       bool
	cues       []CueInfo
	sections   map[int]int64
	unreadable map[int]int
}

func newCueList(list bool) *cueList {
	return &cueList{list: list, sections: make(map[int]int64), unreadable: make(map[int]int)}
}

func printable(b []byte) bool {
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return len(b) > 0
}

func (c *cueList) HandleSection(s *ts.Section) {
	c.sections[s.PID]++
	if !c.list || s.Stream == nil || s.Stream.StreamType != ts.StreamTypeSCTE35 {
		return
	}
	if len(s.Data) < 4 || s.Data[0] != ts.TableIDSCTE35 || ts.CRC32(s.Data) != 0 {
		c.unreadable[s.PID]++
		return
	}
	// gots reads a section from its pointer_field.
	msg, err := scte35.NewSCTE35(append([]byte{0}, s.Data...))
	if err != nil {
		c.unreadable[s.PID]++
		return
	}
	cue := CueInfo{PID: s.PID, Packet: s.Packet, Command: spliceCommands[msg.Command()]}
	if cue.Command == "" {
		cue.Command = fmt.Sprintf("splice_command_type 0x%02x", uint16(msg.Command()))
	}
	if msg.HasPTS() {
		pts := int64(msg.PTS())
		cue.PTS = &pts
	}
	if insert, ok := msg.CommandInfo().(scte35.SpliceInsertCommand); ok {
		id := insert.EventID()
		cue.EventID = &id
		cue.Cancel, cue.OutOfNetwork = insert.IsEventCanceled(), insert.IsOut()
		cue.Immediate = insert.SpliceImmediate()
		if insert.HasDuration() {
			d := int64(insert.Duration())
			cue.Duration, cue.AutoReturn = &d, insert.IsAutoReturn()
		}
	}
	for _, sd := range msg.Descriptors() {
		seg := SegmentationInfo{EventID: sd.EventID(), Cancel: sd.IsEventCanceled(), TypeID: uint8(sd.TypeID()),
			Type:     strings.TrimPrefix(scte35.SegDescTypeNames[sd.TypeID()], "SegDesc"),
			UPIDType: uint8(sd.UPIDType()), SegmentNumber: sd.SegmentNumber(), SegmentsExpected: sd.SegmentsExpected()}
		if sd.HasDuration() {
			d := int64(sd.Duration())
			seg.Duration = &d
		}
		if upid := sd.UPID(); printable(upid) {
			seg.UPID = string(upid)
		} else if len(upid) > 0 {
			seg.UPID = "0x" + hex.EncodeToString(upid)
		}
		cue.Segmentation = append(cue.Segmentation, seg)
	}
	c.cues = append(c.cues, cue)
}

func (c *cueList) warnings() []string {
	var ws []string
	for _, pid := range slices.Sorted(maps.Keys(c.unreadable)) {
		ws = append(ws, fmt.Sprintf("PID %d: %d SCTE 35 sections cannot be read", pid, c.unreadable[pid]))
	}
	return ws
}
