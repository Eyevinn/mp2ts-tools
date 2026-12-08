package internal

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

func bitrateText(bps int64) string {
	switch {
	case bps <= 0:
		return ""
	case bps >= 1_000_000:
		return fmt.Sprintf("%.2f Mbit/s", float64(bps)/1e6)
	}
	return fmt.Sprintf("%.0f kbit/s", float64(bps)/1e3)
}

func secondsText(ms float64) string { return fmt.Sprintf("%.3f s", ms/1000) }

// count writes a number of things: "1 frame", "2 frames".
func count(n int64, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// join joins the parts that are not empty.
func join(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

func (v *VideoInfo) text() string {
	size := ""
	if v.Width > 0 {
		size = fmt.Sprintf("%dx%d", v.Width, v.Height)
	}
	profile := v.Profile
	if v.Level != "" {
		profile += "@" + v.Level
	}
	if v.Tier == "High" {
		profile += " High tier"
	}
	depth := ""
	if v.BitDepth > 0 {
		depth = fmt.Sprintf("%d bit", v.BitDepth)
	}
	rate := ""
	if v.FrameRate != "" {
		rate = v.FrameRate + " fps"
	}
	aspect := ""
	if v.DisplayAspectRatio != "" {
		aspect = "DAR " + v.DisplayAspectRatio
	}
	colour := ""
	if v.Colour != nil {
		colour = v.Colour.Name
		if colour == "" {
			colour = fmt.Sprintf("colour %d/%d/%d", v.Colour.Primaries, v.Colour.Transfer, v.Colour.Matrix)
		}
	}
	gop := ""
	if v.GOPMs != nil {
		gop = fmt.Sprintf("GOP %.0f ms", v.GOPMs.Avg)
		if v.GOPMs.Min != v.GOPMs.Max {
			gop = fmt.Sprintf("GOP %.0f ms (%.0f to %.0f)", v.GOPMs.Avg, v.GOPMs.Min, v.GOPMs.Max)
		}
	}
	var aps []string
	for _, kind := range slices.Sorted(maps.Keys(v.AccessPoints)) {
		aps = append(aps, fmt.Sprintf("%d %s", v.AccessPoints[kind], kind))
	}
	return join(", ",
		join(" ", size, profile, v.ChromaFormat, depth),
		join(" ", rate, v.Scan, v.FieldOrder),
		aspect, colour, gop, strings.Join(aps, " + "))
}

func (a *AudioInfo) text() string {
	rate := ""
	if a.SampleRate > 0 {
		rate = fmt.Sprintf("%g kHz", float64(a.SampleRate)/1000)
	}
	coded := ""
	if a.CodedBitrate > 0 {
		coded = bitrateText(int64(a.CodedBitrate)) + " coded"
	}
	perPES := ""
	if a.FramesPerPES > 0 {
		perPES = count(int64(a.FramesPerPES), "frame") + "/PES"
	}
	return join(", ", join(" ", rate, a.ChannelLayout), a.Profile, coded, perPES)
}

// descriptorText tells what the descriptors of a stream say that the rest of
// its line does not.
func descriptorText(ds []DescriptorInfo) string {
	var parts []string
	for _, d := range ds {
		switch v := d.Data.(type) {
		case []ts.TeletextPage:
			for _, p := range v {
				parts = append(parts, fmt.Sprintf("page %s %s %s", p.Page, p.Language, p.Type))
			}
		case []ts.SubtitlingService:
			for _, s := range v {
				hoh := ""
				if s.HardOfHearing {
					hoh = "hard of hearing"
				}
				parts = append(parts, join(" ", s.Language, hoh))
			}
		case []ts.CaptionService:
			for _, c := range v {
				parts = append(parts, fmt.Sprintf("captions %s %s", c.Service, c.Language))
			}
		case []ts.Language:
			for _, l := range v {
				parts = append(parts, join(" ", l.Code, l.AudioType))
			}
		}
	}
	return strings.Join(parts, ", ")
}

func (s *StreamInfo) text() string {
	var what string
	switch {
	case s.Video != nil:
		what = s.Video.text()
	case s.Audio != nil:
		what = s.Audio.text()
	}
	counts := ""
	switch {
	case s.Sections > 0:
		counts = count(s.Sections, "section")
	case s.Video == nil && s.Audio == nil && s.PES > 0:
		counts = fmt.Sprintf("%d PES", s.PES)
	}
	errors := ""
	if s.ContinuityErrors > 0 {
		errors = count(s.ContinuityErrors, "continuity error")
	}
	scrambled := ""
	if s.ScrambledPackets > 0 {
		scrambled = "scrambled"
	}
	return join(", ", what, descriptorText(s.Descriptors), counts, scrambled, errors)
}

func (c *CueInfo) text() string {
	parts := []string{c.Command}
	if c.EventID != nil {
		parts = append(parts, fmt.Sprintf("event %d", *c.EventID))
	}
	switch {
	case c.Cancel:
		parts = append(parts, "cancel")
	case c.OutOfNetwork:
		parts = append(parts, "out")
	case c.EventID != nil:
		parts = append(parts, "in")
	}
	switch {
	case c.Immediate:
		parts = append(parts, "immediate")
	case c.PTS != nil:
		parts = append(parts, fmt.Sprintf("at PTS %d", *c.PTS))
	}
	if c.Duration != nil {
		parts = append(parts, "for "+secondsText(float64(*c.Duration)/ptsPerMs))
	}
	for _, s := range c.Segmentation {
		seg := fmt.Sprintf("[%s event %d", s.Type, s.EventID)
		if s.Type == "" {
			seg = fmt.Sprintf("[segmentation type 0x%02x event %d", s.TypeID, s.EventID)
		}
		if s.Duration != nil {
			seg += " for " + secondsText(float64(*s.Duration)/ptsPerMs)
		}
		if s.UPID != "" {
			seg += " upid " + s.UPID
		}
		parts = append(parts, seg+"]")
	}
	return strings.Join(parts, " ")
}

// printer writes formatted text and keeps the first error.
type printer struct {
	w   io.Writer
	err error
}

func (p *printer) printf(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format, args...)
	}
}

// table writes rows of cells in aligned columns, without the spaces that
// empty cells leave at the end of a line.
func (p *printer) table(rows func(row func(cells ...string))) {
	var aligned strings.Builder
	tw := tabwriter.NewWriter(&aligned, 0, 0, 2, ' ', 0)
	cells := printer{w: tw}
	rows(func(c ...string) { cells.printf("  %s\n", strings.Join(c, "\t")) })
	if err := tw.Flush(); err != nil && p.err == nil {
		p.err = err
	}
	for line := range strings.Lines(aligned.String()) {
		p.printf("%s\n", strings.TrimRight(line, " \n"))
	}
}

// writeText writes the lines of the capture: the flow that was read, and the
// other flows.
func (c *CaptureInfo) writeText(out *printer) {
	arrival := ""
	if c.InterArrivalMs != nil {
		arrival = fmt.Sprintf("one every %.2f ms (at most %.2f)", c.InterArrivalMs.Avg, c.InterArrivalMs.Max)
	}
	rtp := ""
	if c.RTP != nil {
		rtp = fmt.Sprintf("RTP payload type %d, %s lost", c.RTP.PayloadType, count(c.RTP.LostDatagrams, "datagram"))
	}
	out.printf("  %s capture of %s to %s from %s: %s\n", c.Format, c.Source, c.Destination,
		c.FirstArrival.Format("2006-01-02 15:04:05.000 UTC"),
		join(", ", count(c.Datagrams, "datagram")+" in "+secondsText(c.DurationMs), bitrateText(c.Bitrate), arrival, rtp))
	if len(c.OtherFlows) == 0 {
		return
	}
	out.printf("  other UDP flows in the capture\n")
	out.table(func(row func(...string)) {
		for _, f := range c.OtherFlows {
			carries := ""
			switch {
			case f.RTP:
				carries = "TS in RTP"
			case f.TS:
				carries = "TS"
			}
			row("  "+f.Source, "to "+f.Destination, count(f.Datagrams, "datagram"), carries)
		}
	})
}

// WriteText writes the report as a summary to read: a line for the transport
// stream, one for each program and stream, and the SCTE 35 messages and
// warnings.
func (r *InfoReport) WriteText(w io.Writer) error {
	out := &printer{w: w}
	tr := &r.Transport
	head := fmt.Sprintf("%d packets of %d bytes", tr.Packets, tr.PacketSize)
	if tr.Partial {
		head += " read"
	}
	duration := ""
	if tr.DurationMs > 0 {
		duration = secondsText(tr.DurationMs)
	}
	input := r.Input
	if input == "" || input == "-" {
		input = "stdin"
	}
	out.printf("%s: %s\n", input, join(", ", head, duration, bitrateText(tr.Bitrate),
		fmt.Sprintf("%.1f%% null packets", tr.NullPercent)))
	if r.Capture != nil {
		r.Capture.writeText(out)
	}

	for i := range r.Programs {
		p := &r.Programs[i]
		service := ""
		if p.Service != nil {
			service = fmt.Sprintf(" %q", p.Service.Name)
			if p.Service.Provider != "" {
				service += " (" + p.Service.Provider + ")"
			}
		}
		pcr := ""
		if p.PCR != nil && p.PCR.IntervalMs != nil {
			pcr = fmt.Sprintf(", PCR every %.1f ms (at most %.1f)", p.PCR.IntervalMs.Avg, p.PCR.IntervalMs.Max)
		}
		if p.PCR != nil && p.PCR.Arrival != nil {
			a := p.PCR.Arrival
			pcr += fmt.Sprintf(", arriving up to %.2f ms early and %.2f ms late", a.MaxEarlyMs, a.MaxLateMs)
			if a.ClockOffsetPPM != nil {
				pcr += fmt.Sprintf(", clock %+.1f ppm", *a.ClockOffsetPPM)
			}
		}
		out.printf("\nprogram %d%s: PMT PID %d, PCR PID %d%s\n", p.Number, service, p.PMTPID, p.PCRPID, pcr)
		out.table(func(row func(...string)) {
			for j := range p.Streams {
				s := &p.Streams[j]
				codec := s.Codec
				if codec == "" {
					codec = fmt.Sprintf("%s (0x%02x)", s.StreamTypeName, s.StreamType)
				}
				row(fmt.Sprintf("PID %d", s.PID), s.Kind, codec, bitrateText(s.Bitrate), s.text())
			}
		})
	}

	if len(r.OtherPIDs) > 0 {
		out.printf("\nother PIDs\n")
		out.table(func(row func(...string)) {
			for _, o := range r.OtherPIDs {
				use := o.Use
				if use == "" {
					use = "not listed in any table"
				}
				row(fmt.Sprintf("PID %d", o.PID), use, bitrateText(o.Bitrate), count(o.Packets, "packet"))
			}
		})
	}
	if len(r.SCTE35) > 0 {
		out.printf("\nSCTE 35\n")
		for i := range r.SCTE35 {
			c := &r.SCTE35[i]
			out.printf("  PID %d packet %d: %s\n", c.PID, c.Packet, c.text())
		}
	}
	if len(r.Warnings) > 0 {
		out.printf("\nwarnings\n")
		for _, warning := range r.Warnings {
			out.printf("  %s\n", warning)
		}
	}
	return out.err
}
