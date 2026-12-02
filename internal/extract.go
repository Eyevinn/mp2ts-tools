package internal

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// ExtractOptions say what ExtractES extracts.
type ExtractOptions struct {
	// PID is the PID of the stream to extract. Zero is the first video stream.
	PID int
	// WaitForPS starts an H.264 or H.265 stream at the first access unit with
	// an SPS and a PPS, and an MPEG-2 video stream at the first sequence
	// header, so that the output can be decoded from its start.
	WaitForPS bool
}

// extractor writes the PES payloads of one stream.
type extractor struct {
	opts ExtractOptions
	w    io.Writer
	stop func()
	// pid is the PID being extracted, 0 until a PMT has it.
	pid     int
	codec   string
	pes     int
	started bool
	written ExtractRecord
	err     error
}

func (e *extractor) fail(err error) {
	if e.err == nil {
		e.err = err
		e.stop()
	}
}

func (e *extractor) HandlePMT(pmt *ts.PMT) {
	if e.pid != 0 {
		return
	}
	for i := range pmt.Streams {
		es := &pmt.Streams[i]
		class := es.Class()
		switch {
		case e.opts.PID == 0 && class.Kind != ts.KindVideo, e.opts.PID != 0 && es.PID != e.opts.PID:
			continue
		case class.Sections:
			e.fail(fmt.Errorf("PID %d carries sections, not an elementary stream", es.PID))
			return
		}
		e.pid, e.codec = es.PID, class.Codec
		return
	}
}

// startsDecoding reports an access unit that a decoder can start at, as far as
// its parameter sets go.
func startsDecoding(codec string, es []byte) bool {
	var sps, pps bool
	switch codec {
	case ts.CodecAVC:
		forEachStartCode(es, func(pos int) bool {
			sps = sps || es[pos]&0x1f == avcNaluSPS
			pps = pps || es[pos]&0x1f == avcNaluPPS
			return !sps || !pps
		})
	case ts.CodecHEVC:
		forEachStartCode(es, func(pos int) bool {
			sps = sps || hevcNaluType(es[pos]) == hevcNaluSPS
			pps = pps || hevcNaluType(es[pos]) == hevcNaluPPS
			return !sps || !pps
		})
	case ts.CodecMPEG1Video, ts.CodecMPEG2Video:
		return len(mpeg2SequenceHeaders(es)) > 0
	default:
		return true
	}
	return sps && pps
}

func (e *extractor) HandlePES(pes *ts.PES) {
	if e.err != nil || pes.PID != e.pid {
		return
	}
	e.pes++
	if !e.started {
		if e.opts.WaitForPS && !startsDecoding(e.codec, pes.Data) {
			return
		}
		e.started = true
	}
	if _, err := e.w.Write(pes.Data); err != nil {
		e.fail(fmt.Errorf("writing elementary stream data: %w", err))
		return
	}
	e.written.PES++
	e.written.Bytes += int64(len(pes.Data))
	if pes.Damaged {
		e.written.DamagedPES++
	}
}

// ExtractES reads the transport stream of src and writes the elementary
// stream of one of its streams, the payloads of its PES packets, to w: for
// H.264 and H.265 the Annex B byte stream. It writes a record for each stream
// of the programs to info, and at the end one of what it extracted.
func ExtractES(ctx context.Context, src ts.Source, w io.Writer, info *RecordWriter, opts ExtractOptions) error {
	d := ts.NewDemuxer()
	e := &extractor{opts: opts, w: w, stop: d.Stop}
	d.Handle(newStreamLister(info))
	d.Handle(e)
	err := d.Run(ctx, src)
	switch {
	case e.err != nil:
		return e.err
	case err != nil && !errors.Is(err, context.Canceled):
		return err
	case e.pid == 0 && opts.PID == 0:
		return fmt.Errorf("no video stream found")
	case e.pid == 0:
		return fmt.Errorf("PID %d is not a stream of any program", opts.PID)
	case e.pes == 0:
		return fmt.Errorf("no PES packets found on PID %d", e.pid)
	case !e.started:
		return fmt.Errorf("no parameter sets found in the stream of PID %d: nothing extracted", e.pid)
	}
	e.written.PID = e.pid
	info.Write(e.written)
	return info.Err()
}
