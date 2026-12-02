package internal

import (
	"fmt"
	"io"
	"strings"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// textRecord is a record that can be written as a line of text.
type textRecord interface{ Text() string }

// RecordWriter writes the records of the listing tools as they are found:
// each as a JSON value, on one line or indented, or as a line of text.
type RecordWriter struct {
	w      io.Writer
	indent bool
	text   bool
	err    error
}

// NewRecordWriter returns a RecordWriter that writes to w: JSON on one line
// each, JSON that is indented, or text.
func NewRecordWriter(w io.Writer, indent, text bool) *RecordWriter {
	return &RecordWriter{w: w, indent: indent, text: text}
}

// Write writes a record. After an error it writes no more.
func (rw *RecordWriter) Write(rec any) {
	if rw.err != nil {
		return
	}
	if t, ok := rec.(textRecord); ok && rw.text {
		_, rw.err = fmt.Fprintln(rw.w, t.Text())
		return
	}
	rw.err = WriteJSON(rw.w, rec, rw.indent)
}

// Err returns the first error of writing.
func (rw *RecordWriter) Err() error { return rw.err }

// StreamRecord is a stream of a program.
type StreamRecord struct {
	PID        int    `json:"pid"`
	Kind       string `json:"kind"`
	Codec      string `json:"codec,omitzero"`
	StreamType uint8  `json:"streamType"`
	Language   string `json:"language,omitzero"`
}

func (r StreamRecord) Text() string {
	codec := r.Codec
	if codec == "" {
		codec = fmt.Sprintf("%s (0x%02x)", ts.StreamTypeName(r.StreamType), r.StreamType)
	}
	return join(" ", fmt.Sprintf("%d stream", r.PID), r.Kind, codec, r.Language)
}

// streamLister writes a record for each stream of the programs, when the PID
// is first seen in a PMT.
type streamLister struct {
	out  *RecordWriter
	seen map[int]bool
}

func newStreamLister(out *RecordWriter) *streamLister {
	return &streamLister{out: out, seen: make(map[int]bool)}
}

func (l *streamLister) HandlePMT(pmt *ts.PMT) {
	for i := range pmt.Streams {
		es := &pmt.Streams[i]
		if l.seen[es.PID] {
			continue
		}
		l.seen[es.PID] = true
		class := es.Class()
		l.out.Write(StreamRecord{PID: es.PID, Kind: class.Kind.String(), Codec: class.Codec,
			StreamType: es.StreamType, Language: streamLanguage(es)})
	}
}

// ParameterSetRecord is a parameter set of a video stream: an H.264 SPS or
// PPS, or an H.265 VPS, SPS or PPS.
type ParameterSetRecord struct {
	PID int `json:"pid"`
	// ParameterSet is VPS, SPS or PPS, and Nr its ID.
	ParameterSet string `json:"parameterSet"`
	Nr           uint32 `json:"nr"`
	Hex          string `json:"hex"`
	Length       int    `json:"length"`
	// Details are the fields of the parameter set.
	Details any `json:"details,omitzero"`
	// Error says why the parameter set could not be read.
	Error string `json:"error,omitzero"`
}

func (r ParameterSetRecord) Text() string {
	return join(" ", fmt.Sprintf("%d %s %d length=%d %s", r.PID, r.ParameterSet, r.Nr, r.Length, r.Hex), r.Error)
}

// SEIRecord is a message of an SEI NAL unit.
type SEIRecord struct {
	Msg     string `json:"msg"`
	Payload any    `json:"payload,omitzero"`
}

// NALURecord is a NAL unit of a picture, or several of one type in a row.
type NALURecord struct {
	Type string `json:"type"`
	// Count is the number of NAL units, when it is more than one, and Len the
	// bytes of them all.
	Count int `json:"count,omitzero"`
	Len   int `json:"len"`
	// SEI are the messages of an SEI NAL unit.
	SEI []SEIRecord `json:"sei,omitempty"`
	// Error says why the NAL unit could not be read.
	Error string `json:"error,omitzero"`
}

// PictureRecord is a video PES packet: nearly always one picture, a frame or a
// field. It may hold both fields of a frame.
type PictureRecord struct {
	PID int `json:"pid"`
	// PTS is left out for a PES without one. DTS is given when the PES has
	// one, which is when it differs from the PTS.
	PTS *int64 `json:"pts,omitzero"`
	DTS *int64 `json:"dts,omitzero"`
	// RAI is the random_access_indicator of the packet the picture starts in.
	RAI bool `json:"rai,omitzero"`
	// Type is I, P or B: B when a slice of the picture is a B slice, else P
	// when one is a P slice. A PES with more than one picture has a letter
	// for each: IP is an intra field followed by a predicted one.
	Type string `json:"type,omitzero"`
	// POC is the pic_order_cnt_lsb and QP the quantisation parameter of the
	// first slice, when the parameter sets are known.
	POC *int `json:"poc,omitzero"`
	QP  *int `json:"qp,omitzero"`
	// TemporalRef is the temporal_reference of an MPEG-2 picture.
	TemporalRef *int `json:"temporalRef,omitzero"`
	// Size is the number of bytes of the PES payload.
	Size  int          `json:"size"`
	NALUs []NALURecord `json:"nalus,omitempty"`
}

// shortSEIName turns a name as "SEIPicTimingType (1)" into "PicTiming".
func shortSEIName(name string) string {
	name, _, _ = strings.Cut(name, " ")
	return strings.TrimSuffix(strings.TrimPrefix(name, "SEI"), "Type")
}

func (r PictureRecord) Text() string {
	parts := []string{fmt.Sprint(r.PID)}
	if r.PTS != nil {
		parts = append(parts, fmt.Sprintf("pts=%d", *r.PTS))
	}
	if r.DTS != nil {
		parts = append(parts, fmt.Sprintf("dts=%d", *r.DTS))
	}
	if r.Type != "" {
		parts = append(parts, "type="+r.Type)
	}
	if r.RAI {
		parts = append(parts, "rai")
	}
	if r.POC != nil {
		parts = append(parts, fmt.Sprintf("poc=%d", *r.POC))
	}
	if r.QP != nil {
		parts = append(parts, fmt.Sprintf("qp=%d", *r.QP))
	}
	if r.TemporalRef != nil {
		parts = append(parts, fmt.Sprintf("temporalRef=%d", *r.TemporalRef))
	}
	parts = append(parts, fmt.Sprintf("size=%d", r.Size))
	var nalus []string
	for _, n := range r.NALUs {
		s := n.Type
		if n.Count > 1 {
			s += fmt.Sprintf("x%d", n.Count)
		}
		if len(n.SEI) > 0 {
			var msgs []string
			for _, m := range n.SEI {
				msgs = append(msgs, shortSEIName(m.Msg))
			}
			s += "[" + strings.Join(msgs, ",") + "]"
		}
		nalus = append(nalus, s)
	}
	if len(nalus) > 0 {
		parts = append(parts, "nalus="+strings.Join(nalus, ","))
	}
	return strings.Join(parts, " ")
}

// VideoSummaryRecord describes the pictures of a video stream that were read.
type VideoSummaryRecord struct {
	PID   int        `json:"pid"`
	Video *VideoInfo `json:"summary"`
}

func (r VideoSummaryRecord) Text() string {
	return fmt.Sprintf("%d summary: %s", r.PID, join(", ", count(r.Video.Pictures, "picture"), r.Video.text()))
}

// ANCEntry is an ancillary data packet of a SMPTE ST 2038 PES packet.
type ANCEntry struct {
	LineNr    int `json:"lineNr"`
	HorOffset int `json:"horOffset"`
	// CNotY: the packet is of the colour difference channel.
	CNotY     bool `json:"cNotY,omitzero"`
	DID       int  `json:"did"`
	SDID      int  `json:"sdid"`
	DataCount int  `json:"dataCount"`
	// Type names the DID and SDID, as SMPTE registers them.
	Type string `json:"type,omitzero"`
}

// ANCRecord is a SMPTE ST 2038 PES packet.
type ANCRecord struct {
	PID     int        `json:"pid"`
	PTS     *int64     `json:"pts,omitzero"`
	Entries []ANCEntry `json:"entries"`
	// Error says why not all of the PES could be read.
	Error string `json:"error,omitzero"`
}

func (r ANCRecord) Text() string {
	parts := []string{fmt.Sprintf("%d", r.PID)}
	if r.PTS != nil {
		parts = append(parts, fmt.Sprintf("pts=%d", *r.PTS))
	}
	for _, e := range r.Entries {
		parts = append(parts, fmt.Sprintf("anc[line=%d offset=%d did=0x%02x sdid=0x%02x count=%d %q]",
			e.LineNr, e.HorOffset, e.DID, e.SDID, e.DataCount, e.Type))
	}
	return join(" ", append(parts, r.Error)...)
}

// ExtractRecord says what mp2ts-extract wrote.
type ExtractRecord struct {
	PID int `json:"pid"`
	// PES and Bytes count the PES packets and the bytes of their payloads
	// that were written.
	PES   int64 `json:"extractedPes"`
	Bytes int64 `json:"bytes"`
	// DamagedPES counts those that lack bytes, as after a lost packet. What
	// there is of them is written.
	DamagedPES int64 `json:"damagedPes,omitzero"`
}
