package internal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// InfoOptions say what mp2ts-info reads.
type InfoOptions struct {
	// MaxDuration ends the analysis after this much of the stream, measured by
	// its PCR. Zero reads all of the input.
	MaxDuration time.Duration
	// SCTE35 lists the SCTE 35 messages.
	SCTE35 bool
}

// InfoReport is what mp2ts-info found in a transport stream.
type InfoReport struct {
	Input string `json:"input,omitzero"`
	// Capture is set when the input is a capture file.
	Capture   *CaptureInfo  `json:"capture,omitzero"`
	Transport TransportInfo `json:"transport"`
	Programs  []ProgramInfo `json:"programs"`
	// OtherPIDs are the PIDs with packets that are not streams of a program:
	// tables, a PCR on a PID of its own, null packets, and PIDs that no table
	// lists.
	OtherPIDs []OtherPIDInfo `json:"otherPids,omitempty"`
	SCTE35    []CueInfo      `json:"scte35,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
}

// TransportInfo describes the transport stream as a whole.
type TransportInfo struct {
	// PacketSize is 188, or 192 or 204 when each packet has a timecode before
	// it or parity after it.
	PacketSize int   `json:"packetSize"`
	Packets    int64 `json:"packets"`
	// Partial: the analysis ended before the input did.
	Partial           bool    `json:"partial,omitzero"`
	TransportStreamID *uint16 `json:"transportStreamId,omitzero"`
	// DurationMs and Bitrate are measured by the PCR of the first program that
	// has one, from its first PCR to its last.
	DurationMs float64 `json:"durationMs,omitzero"`
	Bitrate    int64   `json:"bitrate,omitzero"`
	// NullPercent is the share of null packets.
	NullPercent      float64 `json:"nullPercent"`
	SkippedBytes     int64   `json:"skippedBytes,omitzero"`
	SyncLosses       int     `json:"syncLosses,omitzero"`
	TransportErrors  int64   `json:"transportErrors,omitzero"`
	CorruptPackets   int64   `json:"corruptPackets,omitzero"`
	ContinuityErrors int64   `json:"continuityErrors,omitzero"`
	TableErrors      int     `json:"tableErrors,omitzero"`
}

// ProgramInfo describes a program of the PAT.
type ProgramInfo struct {
	Number     uint16 `json:"program"`
	PMTPID     int    `json:"pmtPid"`
	PMTVersion uint8  `json:"pmtVersion"`
	PCRPID     int    `json:"pcrPid"`
	// Service is the program's service of the SDT.
	Service     *ts.ServiceInfo  `json:"service,omitzero"`
	Descriptors []DescriptorInfo `json:"descriptors,omitempty"`
	PCR         *PCRInfo         `json:"pcr,omitzero"`
	Streams     []StreamInfo     `json:"streams"`
}

// PCRInfo describes the PCR of a program.
type PCRInfo struct {
	Count int64 `json:"count"`
	// IntervalMs is the time between one PCR and the next.
	IntervalMs *Range `json:"intervalMs,omitzero"`
	// Discontinuities counts the PCRs that do not follow the one before: a
	// step back, or one of more than a second.
	Discontinuities int `json:"discontinuities,omitzero"`
	// Arrival is set when the input has the times its packets arrived.
	Arrival *PCRArrivalInfo `json:"arrival,omitzero"`
}

// Range is the least, the mean and the greatest of a measured value.
type Range struct {
	Min float64 `json:"min"`
	Avg float64 `json:"avg"`
	Max float64 `json:"max"`
}

// DescriptorInfo is a descriptor of a table. Data is what it says, for the
// descriptors that are read, and its bytes as hex for the others.
type DescriptorInfo struct {
	Tag  uint8  `json:"tag"`
	Name string `json:"name,omitzero"`
	Data any    `json:"data,omitzero"`
}

// StreamInfo describes a stream of a program.
type StreamInfo struct {
	PID            int    `json:"pid"`
	StreamType     uint8  `json:"streamType"`
	StreamTypeName string `json:"streamTypeName"`
	// Kind is video, audio, subtitle, data, cue or other.
	Kind  string `json:"kind"`
	Codec string `json:"codec,omitzero"`
	// Language is the stream's first language, of its ISO 639 language,
	// teletext, subtitling or caption service descriptor.
	Language    string           `json:"language,omitzero"`
	Descriptors []DescriptorInfo `json:"descriptors,omitempty"`
	Video       *VideoInfo       `json:"video,omitzero"`
	Audio       *AudioInfo       `json:"audio,omitzero"`
	Packets     int64            `json:"packets"`
	// Bitrate is of the stream's TS packets, in the time the transport
	// bitrate is measured over.
	Bitrate int64 `json:"bitrate,omitzero"`
	// PES and Sections count what the stream carries.
	PES      int64 `json:"pes,omitzero"`
	Sections int64 `json:"sections,omitzero"`
	// FirstPTS and LastPTS are the earliest and latest PTS as carried, in
	// 90 kHz units, and DurationMs the time from one to the other.
	FirstPTS   *int64  `json:"firstPts,omitzero"`
	LastPTS    *int64  `json:"lastPts,omitzero"`
	DurationMs float64 `json:"durationMs,omitzero"`
	// DTSMinusPCRMs is how long before its decoding time a PES starts to
	// arrive, by the program's PCR.
	DTSMinusPCRMs    *Range `json:"dtsMinusPcrMs,omitzero"`
	ContinuityErrors int64  `json:"continuityErrors,omitzero"`
	// ScrambledPackets counts the packets with transport_scrambling_control set.
	ScrambledPackets int64 `json:"scrambledPackets,omitzero"`
	DamagedPES       int64 `json:"damagedPes,omitzero"`
	UnreadablePES    int   `json:"unreadablePes,omitzero"`
}

// OtherPIDInfo is a PID that is not a stream of a program.
type OtherPIDInfo struct {
	PID int `json:"pid"`
	// Use is what the PID carries, "" when no table says.
	Use              string `json:"use,omitzero"`
	Packets          int64  `json:"packets"`
	Bitrate          int64  `json:"bitrate,omitzero"`
	ContinuityErrors int64  `json:"continuityErrors,omitzero"`
}

// infoAnalysis is the handlers that mp2ts-info is made of.
type infoAnalysis struct {
	opts   InfoOptions
	demux  *ts.Demuxer
	pids   *pidStats
	tables *tableInfo
	es     *esStats
	cues   *cueList
}

// AnalyzeInfo reads the transport stream of src and describes it. When ctx is
// done before the input ends, it returns what it has read so far, marked as
// partial, and no error.
func AnalyzeInfo(ctx context.Context, src ts.Source, opts InfoOptions) (*InfoReport, error) {
	d := ts.NewDemuxer()
	a := &infoAnalysis{opts: opts, demux: d, tables: &tableInfo{}, es: newESStats()}
	a.pids = newPIDStats(opts.MaxDuration, d.Stop)
	d.Handle(a.tables)
	d.Handle(a.pids)
	d.Handle(a.es)
	a.cues = newCueList(opts.SCTE35)
	d.Handle(a.cues)
	err := d.Run(ctx, src)
	interrupted := errors.Is(err, context.Canceled)
	if err != nil && !interrupted && !errors.Is(err, ts.ErrNoSync) {
		return nil, err
	}
	rep := a.report()
	rep.Transport.Partial = interrupted || a.pids.limitReached
	if r, ok := src.(interface{ Stats() ts.ReaderStats }); ok {
		stats := r.Stats()
		rep.Transport.PacketSize = stats.PacketSize
		rep.Transport.SkippedBytes = stats.SkippedBytes
		rep.Transport.SyncLosses = stats.SyncLosses
	}
	if rep.Transport.Packets == 0 {
		return nil, fmt.Errorf("no TS packets found")
	}
	if c, ok := src.(interface{ Capture() pcap.Stats }); ok {
		var warnings []string
		rep.Capture, warnings = captureInfo(c.Capture())
		rep.Warnings = append(rep.Warnings, warnings...)
	}
	return rep, nil
}

// tableInfo keeps the tables of the stream.
type tableInfo struct {
	pat         *ts.PAT
	pmts        map[uint16]*ts.PMT
	pmtVersions map[uint16]int
	services    map[uint16]*ts.ServiceInfo
}

func (t *tableInfo) HandlePAT(pat *ts.PAT) { t.pat = pat }

func (t *tableInfo) HandlePMT(pmt *ts.PMT) {
	if t.pmts == nil {
		t.pmts, t.pmtVersions = make(map[uint16]*ts.PMT), make(map[uint16]int)
	}
	t.pmts[pmt.ProgramNumber] = pmt
	t.pmtVersions[pmt.ProgramNumber]++
}

func (t *tableInfo) HandleSDT(sdt *ts.SDT) {
	if !sdt.Actual {
		return
	}
	if t.services == nil {
		t.services = make(map[uint16]*ts.ServiceInfo)
	}
	for _, s := range sdt.Services {
		for _, d := range s.Descriptors {
			if info, ok := d.Decode().(*ts.ServiceInfo); ok {
				t.services[s.ID] = info
			}
		}
	}
}

func describeDescriptors(ds []ts.Descriptor) []DescriptorInfo {
	var out []DescriptorInfo
	for _, d := range ds {
		info := DescriptorInfo{Tag: d.Tag, Name: d.Name(), Data: d.Decode()}
		if info.Data == nil && len(d.Data) > 0 {
			info.Data = d.Hex()
		}
		out = append(out, info)
	}
	return out
}

// streamLanguage returns the first language that a stream's descriptors give.
func streamLanguage(es *ts.ElementaryStream) string {
	for _, d := range es.Descriptors {
		switch v := d.Decode().(type) {
		case []ts.Language:
			if len(v) > 0 {
				return v[0].Code
			}
		case []ts.TeletextPage:
			if len(v) > 0 {
				return v[0].Language
			}
		case []ts.SubtitlingService:
			if len(v) > 0 {
				return v[0].Language
			}
		case []ts.CaptionService:
			if len(v) > 0 {
				return v[0].Language
			}
		}
	}
	return ""
}

func ticksToMs(ticks int64) float64 { return round3(float64(ticks) / (ts.PCRPerSecond / 1000)) }

// report puts together what the handlers found.
func (a *infoAnalysis) report() *InfoReport {
	rep := &InfoReport{Programs: []ProgramInfo{}}
	p := a.pids
	tr := &rep.Transport
	tr.PacketSize = ts.PacketSize
	tr.Packets, tr.TransportErrors, tr.CorruptPackets = p.packets, p.transportErrors, p.corrupt
	tr.TableErrors = a.demux.Stats().TableErrors
	if p.packets > 0 {
		tr.NullPercent = round3(100 * float64(p.nulls) / float64(p.packets))
	}
	tr.DurationMs = ticksToMs(p.spanTicks)
	tr.Bitrate = p.bitrate(p.spanPackets)
	for _, c := range p.active {
		tr.ContinuityErrors += c.continuityErrors
	}
	unreadable := a.demux.Stats().UnreadablePES

	listed := make(map[int]string) // the use of the PIDs that the tables give
	listed[ts.PIDPAT], listed[ts.PIDCAT], listed[ts.PIDNull] = "PAT", "CAT", "null packets"
	listed[ts.PIDNIT], listed[ts.PIDSDT], listed[ts.PIDEIT], listed[ts.PIDTDT] = "NIT", "SDT/BAT", "EIT", "TDT/TOT"
	inProgram := make(map[int]bool)
	if a.tables.pat != nil {
		id := a.tables.pat.TransportStreamID
		tr.TransportStreamID = &id
		if a.tables.pat.NetworkPID != 0 {
			listed[a.tables.pat.NetworkPID] = "NIT"
		}
		for _, prog := range a.tables.pat.Programs {
			listed[prog.PMTPID] = fmt.Sprintf("PMT of program %d", prog.Number)
			pi := ProgramInfo{Number: prog.Number, PMTPID: prog.PMTPID, PCRPID: -1, Streams: []StreamInfo{}}
			pmt := a.tables.pmts[prog.Number]
			if pmt == nil {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("no PMT found for program %d on PID %d",
					prog.Number, prog.PMTPID))
				rep.Programs = append(rep.Programs, pi)
				continue
			}
			pi.PMTVersion, pi.PCRPID = pmt.Version, pmt.PCRPID
			pi.Service = a.tables.services[prog.Number]
			pi.Descriptors = describeDescriptors(pmt.Descriptors)
			pi.PCR = p.pcrInfo(pmt.PCRPID)
			if n := a.tables.pmtVersions[prog.Number]; n > 1 {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("the PMT of program %d changes %d times; "+
					"its last version is described", prog.Number, n-1))
			}
			if _, ok := listed[pmt.PCRPID]; !ok && pmt.PCRPID != ts.PIDNull {
				listed[pmt.PCRPID] = fmt.Sprintf("PCR of program %d", prog.Number)
			}
			for i := range pmt.Streams {
				es := &pmt.Streams[i]
				inProgram[es.PID] = true
				si := a.streamInfo(es, unreadable[es.PID])
				if late := si.DTSMinusPCRMs; late != nil && late.Min < 0 {
					rep.Warnings = append(rep.Warnings, fmt.Sprintf("PID %d: PES start to arrive up to %.0f ms "+
						"after their decoding time by the PCR", es.PID, -late.Min))
				}
				if si.UnreadablePES > 0 {
					rep.Warnings = append(rep.Warnings, fmt.Sprintf("PID %d: %d payload units do not start "+
						"with a PES header", es.PID, si.UnreadablePES))
				}
				pi.Streams = append(pi.Streams, si)
			}
			if pi.PCR == nil && pmt.PCRPID != ts.PIDNull {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("program %d has no PCR on PID %d",
					prog.Number, pmt.PCRPID))
			}
			rep.Programs = append(rep.Programs, pi)
		}
	} else {
		rep.Warnings = append(rep.Warnings, "no PAT found")
	}

	for _, c := range p.active {
		if inProgram[c.pid] {
			continue
		}
		rep.OtherPIDs = append(rep.OtherPIDs, OtherPIDInfo{PID: c.pid, Use: listed[c.pid], Packets: c.packets,
			Bitrate: p.bitrate(c.spanPackets), ContinuityErrors: c.continuityErrors})
	}
	slices.SortFunc(rep.OtherPIDs, func(x, y OtherPIDInfo) int { return x.PID - y.PID })
	for _, o := range rep.OtherPIDs {
		if o.Use == "" {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("PID %d has %d packets and is not listed in any table",
				o.PID, o.Packets))
		}
	}
	rep.SCTE35 = a.cues.cues
	rep.Warnings = append(rep.Warnings, a.cues.warnings()...)
	rep.Warnings = append(rep.Warnings, a.es.warnings()...)
	tr.warn(rep)
	return rep
}

// warn adds the warnings of the transport stream as a whole.
func (tr *TransportInfo) warn(rep *InfoReport) {
	if tr.ContinuityErrors > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d continuity errors", tr.ContinuityErrors))
	}
	if tr.TransportErrors > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d packets have transport_error_indicator set",
			tr.TransportErrors))
	}
	if tr.TableErrors > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("%d sections of the PAT, PMT or SDT are damaged",
			tr.TableErrors))
	}
}

func (a *infoAnalysis) streamInfo(es *ts.ElementaryStream, unreadable int) StreamInfo {
	class := es.Class()
	si := StreamInfo{
		PID:            es.PID,
		StreamType:     es.StreamType,
		StreamTypeName: ts.StreamTypeName(es.StreamType),
		Kind:           class.Kind.String(),
		Codec:          class.Codec,
		Language:       streamLanguage(es),
		Descriptors:    describeDescriptors(es.Descriptors),
		UnreadablePES:  unreadable,
	}
	if c := a.pids.counters[es.PID]; c != nil {
		si.Packets, si.ContinuityErrors, si.ScrambledPackets = c.packets, c.continuityErrors, c.scrambled
		si.Bitrate = a.pids.bitrate(c.spanPackets)
		si.DTSMinusPCRMs = c.dtsMinusPCR.rangeMs()
	}
	si.Sections = a.cues.sections[es.PID]
	a.es.describe(es.PID, &si)
	return si
}
