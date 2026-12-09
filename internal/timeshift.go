package internal

import (
	"context"
	"io"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// TimeshiftReport counts what mp2ts-timeshift changed.
type TimeshiftReport struct {
	Packets int64
	// PCRs counts the PCR and OPCR fields, and Timestamps the PTS and DTS
	// fields.
	PCRs       int64
	Timestamps int64
}

// Timeshift copies the transport stream of src to w with every PCR, OPCR,
// PTS and DTS moved by offset, in 90 kHz units, and wrapped as the fields
// wrap. Nothing else in the packets changes.
func Timeshift(ctx context.Context, src ts.Source, w io.Writer, offset int64) (TimeshiftReport, error) {
	const checkEvery = 1024
	var report TimeshiftReport
	var b [ts.PacketSize]byte
	for {
		if report.Packets%checkEvery == 0 {
			if err := ctx.Err(); err != nil {
				return report, err
			}
		}
		p, err := src.Next()
		if err == io.EOF {
			return report, nil
		}
		if err != nil {
			return report, err
		}
		report.Packets++
		copy(b[:], p.Data)
		if ts.PID(b[:]) != ts.PIDNull && !ts.TransportError(b[:]) && !ts.Corrupt(b[:]) {
			shiftPacket(b[:], offset, &report)
		}
		if _, err := w.Write(b[:]); err != nil {
			return report, err
		}
	}
}

// shiftPacket moves the clock references and timestamps of one packet.
func shiftPacket(b []byte, offset int64, report *TimeshiftReport) {
	if tsCarriesPCR(b) {
		f := b[pcrFieldOffset : pcrFieldOffset+pcrFieldSize]
		writePCR(f, wrapAdd(readPCR(f), offset*pcrPerTick, pcrWrapU))
		report.PCRs++
	}
	if off, ok := tsOPCROffset(b); ok {
		f := b[off : off+pcrFieldSize]
		writePCR(f, wrapAdd(readPCR(f), offset*pcrPerTick, pcrWrapU))
		report.PCRs++
	}
	h, ok := findPESHeader(b)
	if !ok {
		return
	}
	for _, at := range []int{h.pts, h.dts} {
		if at >= 0 {
			f := b[at : at+5]
			writeTimestamp(f, wrapAdd(readTimestamp(f), offset, ptsWrapU))
			report.Timestamps++
		}
	}
}
