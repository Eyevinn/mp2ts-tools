package internal

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/Eyevinn/mp4ff/avc"
	"github.com/Eyevinn/mp4ff/hevc"
	"github.com/Eyevinn/mp4ff/sei"
)

// ListOptions say what ListVideo writes about the video streams.
type ListOptions struct {
	// PIDs are the video PIDs to list. Empty is all of them.
	PIDs []int
	// MaxPictures ends the listing after this many pictures. Zero is no limit.
	MaxPictures int
	// Pictures writes a record for each picture, with its NAL units.
	Pictures bool
	// SEIDetails gives the content of the SEI messages, not only their names.
	SEIDetails bool
	// WaitForPS leaves out the pictures before the first parameter sets.
	WaitForPS bool
	// ParameterSets writes a record for each parameter set that is new or
	// has changed, and PSDetails gives its fields.
	ParameterSets bool
	PSDetails     bool
	// ANC writes a record for each SMPTE ST 2038 PES packet.
	ANC bool
	// Summary ends with a record of what the pictures of each stream are.
	Summary bool
}

// ListVideo reads the transport stream of src and writes records to out: one
// for each stream of the programs, and for the video streams what opts asks
// for. When ctx is done it ends the listing, with the summary when asked for.
func ListVideo(ctx context.Context, src ts.Source, out *RecordWriter, opts ListOptions) error {
	d := ts.NewDemuxer()
	l := &videoLister{opts: opts, out: out, stop: d.Stop, pids: make(map[int]*listedVideo)}
	d.Handle(newStreamLister(out))
	d.Handle(l)
	if opts.ANC {
		d.Handle(&ancLister{out: out})
	}
	if err := d.Run(ctx, src); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	if opts.Summary {
		for _, pid := range slices.Sorted(maps.Keys(l.pids)) {
			out.Write(VideoSummaryRecord{PID: pid, Video: l.pids[pid].stats.describe()})
		}
	}
	return out.Err()
}

type listedVideo struct {
	codec Codec
	ps    *paramSets
	pts   ts.Unwrapper
	stats *videoStats
}

// videoLister writes the pictures and parameter sets of the video streams.
type videoLister struct {
	opts     ListOptions
	out      *RecordWriter
	stop     func()
	pids     map[int]*listedVideo
	pictures int
	done     bool
}

func (l *videoLister) HandlePES(pes *ts.PES) {
	if l.done || pes.Stream == nil || (len(l.opts.PIDs) > 0 && !slices.Contains(l.opts.PIDs, pes.PID)) {
		return
	}
	class := pes.Stream.Class()
	codec, ok := loopVideoCodec(class.Codec)
	if !ok {
		return
	}
	v := l.pids[pes.PID]
	if v == nil {
		v = &listedVideo{codec: codec, ps: newParamSets(codec), pts: ts.Unwrapper{Wrap: ts.PTSWrap},
			stats: newVideoStats(class.Codec)}
		l.pids[pes.PID] = v
	}
	rec := PictureRecord{PID: pes.PID, RAI: pes.RandomAccess, Size: len(pes.Data)}
	if pes.HasPTS {
		pts, dts := pes.PTS, pes.DTS
		rec.PTS = &pts
		if pes.HasDTS {
			rec.DTS = &dts
		}
		v.stats.add(pes, v.pts.Unwrap(pes.PTS))
	}
	if codec == CODEC_MPEG2V {
		describeMPEG2Picture(pes.Data, &rec)
	} else {
		l.readNALUs(v, pes.Data, &rec)
	}
	if l.opts.Pictures && (!l.opts.WaitForPS || codec == CODEC_MPEG2V || v.ps.complete()) {
		l.out.Write(rec)
	}
	l.pictures++
	if l.opts.MaxPictures > 0 && l.pictures >= l.opts.MaxPictures {
		l.done = true
		l.stop()
	}
}

var mpeg2PictureTypes = [5]string{"", "I", "P", "B", "D"}

func describeMPEG2Picture(es []byte, rec *PictureRecord) {
	pic := scanMPEG2AU(es)
	if !pic.hasPicture {
		return
	}
	if int(pic.picType) < len(mpeg2PictureTypes) {
		rec.Type = mpeg2PictureTypes[pic.picType]
	}
	ref := int(pic.temporalRef)
	rec.TemporalRef = &ref
}

// pictureType follows the type of a picture as its slices are read: I until a
// P slice comes, and B once a B slice has.
type pictureType int

func (t *pictureType) add(sliceType string) {
	rank := 0
	switch sliceType {
	case "I", "SI":
		rank = 1
	case "P", "SP":
		rank = 2
	case "B":
		rank = 3
	}
	*t = max(*t, pictureType(rank))
}

func (t pictureType) String() string { return [4]string{"", "I", "P", "B"}[t] }

// readNALUs lists the NAL units of an H.264 or H.265 PES payload, writes its
// parameter sets when they are new, and reads the slices for what the picture
// is.
func (l *videoLister) readNALUs(v *listedVideo, es []byte, rec *PictureRecord) {
	isHEVC := v.codec == CODEC_HEVC
	// A PES may hold more than one picture, as the two fields of a frame. Each
	// starts with a slice that begins the picture: first_mb_in_slice 0, which
	// is a first bit of 1 (Rec. ITU-T H.264, 7.3.3), or
	// first_slice_segment_in_pic_flag (Rec. ITU-T H.265, 7.3.6.1).
	var types []pictureType
	sliceHeader := 1
	if isHEVC {
		sliceHeader = 2
	}
	for _, nalu := range avc.ExtractNalusFromByteStream(es) {
		if len(nalu) == 0 || (isHEVC && len(nalu) < 2) {
			continue
		}
		n := NALURecord{Len: len(nalu)}
		isSEI, isSlice := false, false
		if isHEVC {
			t := hevc.GetNaluType(nalu[0])
			n.Type = t.String()
			isSEI = t == hevc.NALU_SEI_PREFIX || t == hevc.NALU_SEI_SUFFIX
			isSlice = hevc.IsVideoNaluType(t)
		} else {
			t := avc.GetNaluType(nalu[0])
			n.Type = t.String()
			isSEI = t == avc.NALU_SEI
			isSlice = t == avc.NALU_NON_IDR || t == avc.NALU_IDR
		}
		kind := v.ps.kindOf(nalu)
		switch {
		case kind != "":
			if ps := v.ps.add(rec.PID, kind, nalu); ps != nil && l.opts.ParameterSets {
				if !l.opts.PSDetails {
					ps.Details = nil
				}
				l.out.Write(*ps)
			}
		case isSEI:
			n.SEI, n.Error = l.readSEI(v, nalu)
		case isSlice:
			if len(types) == 0 || (len(nalu) > sliceHeader && nalu[sliceHeader]&0x80 != 0) {
				types = append(types, 0)
			}
			if isHEVC {
				readHEVCSlice(v.ps, nalu, rec, &types[len(types)-1])
			} else {
				readAVCSlice(v.ps, nalu, rec, &types[len(types)-1])
			}
		}
		// NAL units of one type in a row, as the slices of a picture, are one entry.
		if last := len(rec.NALUs) - 1; last >= 0 && rec.NALUs[last].Type == n.Type && !isSEI && n.Error == "" {
			rec.NALUs[last].Count = max(rec.NALUs[last].Count, 1) + 1
			rec.NALUs[last].Len += n.Len
			continue
		}
		rec.NALUs = append(rec.NALUs, n)
	}
	for _, t := range types {
		rec.Type += t.String()
	}
}

func readAVCSlice(ps *paramSets, nalu []byte, rec *PictureRecord, picType *pictureType) {
	if sliceType, err := avc.GetSliceTypeFromNALU(nalu); err == nil {
		picType.add(sliceType.String())
	}
	if rec.POC != nil || !ps.complete() {
		return
	}
	sh, err := avc.ParseSliceHeader(nalu, ps.avcSPS, ps.avcPPS)
	if err != nil || sh.FirstMBInSlice != 0 {
		return
	}
	if pps := ps.avcPPS[sh.PicParamID]; pps != nil {
		poc, qp := int(sh.PicOrderCntLsb), 26+pps.PicInitQpMinus26+int(sh.SliceQPDelta)
		rec.POC, rec.QP = &poc, &qp
	}
}

func readHEVCSlice(ps *paramSets, nalu []byte, rec *PictureRecord, picType *pictureType) {
	sh, err := hevc.ParseSliceHeader(nalu, ps.hevcSPS, ps.hevcPPS)
	if err != nil {
		return
	}
	// A dependent slice segment has the type of the segment before it.
	if !sh.DependentSliceSegmentFlag {
		picType.add(sh.SliceType.String())
	}
	if rec.POC != nil || !sh.FirstSliceSegmentInPicFlag {
		return
	}
	if pps := ps.hevcPPS[sh.PicParameterSetId]; pps != nil {
		poc, qp := int(sh.PicOrderCntLsb), 26+int(pps.InitQpMinus26)+sh.QpDelta
		rec.POC, rec.QP = &poc, &qp
	}
}

// readSEI returns the messages of an SEI NAL unit: their names, and with
// SEIDetails what they say. When what a message says cannot be read, the
// messages are still named, and with SEIDetails the error is returned. An SEI
// NAL unit whose messages cannot be told apart always gives the error.
func (l *videoLister) readSEI(v *listedVideo, nalu []byte) ([]SEIRecord, string) {
	var msgs []sei.SEIMessage
	var err error
	header := 1
	if v.codec == CODEC_HEVC {
		header = 2
		msgs, err = hevc.ParseSEINalu(nalu, v.ps.lastHEVCSPS)
	} else {
		msgs, err = avc.ParseSEINalu(nalu, v.ps.lastAVCSPS)
	}
	if err != nil && !errors.Is(err, sei.ErrRbspTrailingBitsMissing) {
		// One message that does not parse hides them all: read them without
		// what they say.
		datas, dataErr := sei.ExtractSEIData(bytes.NewReader(nalu[header:]))
		if dataErr != nil && !errors.Is(dataErr, sei.ErrRbspTrailingBitsMissing) {
			return nil, err.Error()
		}
		msgs = msgs[:0]
		for i := range datas {
			msgs = append(msgs, sei.DecodeGeneralSEI(&datas[i]))
		}
	}
	recs := make([]SEIRecord, 0, len(msgs))
	for _, msg := range msgs {
		rec := SEIRecord{Msg: sei.SEIType(msg.Type()).String()}
		if l.opts.SEIDetails {
			rec.Payload = seiPayload(msg)
		}
		recs = append(recs, rec)
	}
	if err != nil && (l.opts.SEIDetails || errors.Is(err, sei.ErrRbspTrailingBitsMissing)) {
		return recs, err.Error()
	}
	return recs, ""
}

// seiPayload returns what an SEI message says, as a value that JSON can
// carry: its fields, or its text for a message without fields to show.
func seiPayload(msg sei.SEIMessage) any {
	var payload any = msg
	if pt, ok := msg.(*sei.PicTimingAvcSEI); ok {
		payload = picTimingAvcToOut(pt)
	}
	b, err := json.Marshal(payload, jsontext.AllowInvalidUTF8(true))
	if err != nil || string(b) == "{}" || string(b) == "null" {
		return msg.String()
	}
	return jsontext.Value(b)
}
