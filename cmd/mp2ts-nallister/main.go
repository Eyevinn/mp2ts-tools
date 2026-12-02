package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

const description = `lists the pictures of the video streams of an MPEG-2 transport stream.

For each video PES packet it writes a record with the PTS, the DTS when there is
one, the random access indicator, the picture type (I, P or B, from all the
slices), the picture order count and QP of the first slice, the size, and for
H.264 and H.265 the NAL units, where NAL units of one type in a row, as the
slices of a picture, are one entry with a count. SEI NAL units name their
messages, and tell what they say with -sei. MPEG-2 video pictures are listed
without their parts.

A record for each stream comes first, and a summary of each video stream last:
frame rate, access points, GOP duration and more, as mp2ts-info gives them.
Records are JSON, one a line, or text with -text.`

func run(args []string, stdout, stderr io.Writer) error {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		"input.ts                       # every picture, as JSON lines",
		"-text -max 50 input.ts         # the first 50 pictures, as text",
		"-pid 256 -sei -waitps input.ts # one stream, with what the SEI messages say",
		"-smpte2038 input.ts            # also the SMPTE ST 2038 ancillary data")
	opts := internal.ListOptions{Pictures: true}
	var pids string
	var indent, text bool
	cmd.IntVar(&opts.MaxPictures, "max", 0, "max nr pictures to parse (default all)")
	cmd.StringVar(&pids, "pid", "", "video PIDs to list, as 256 or 256,512 (default all)")
	cmd.BoolVar(&opts.SEIDetails, "sei", false, "print detailed sei message information")
	cmd.BoolVar(&opts.ParameterSets, "ps", false, "print the parameter sets when they are new or change")
	cmd.BoolVar(&opts.ANC, "smpte2038", false, "print details about SMPTE-2038 data")
	cmd.BoolVar(&opts.WaitForPS, "waitps", false, "wait for parameter sets (SPS/PPS) before printing NAL units")
	cmd.BoolVar(&opts.Summary, "summary", true, "end with a summary of each video stream")
	cmd.BoolVar(&text, "text", false, "write a line of text for each record instead of JSON")
	cmd.BoolVar(&indent, "indent", false, "indent JSON output")
	input, ok, err := cmd.ParseInput(args)
	if !ok {
		return err
	}
	if opts.PIDs, err = internal.ParsePIDs(pids); err != nil {
		return err
	}
	in, err := internal.OpenInput(input)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	ctx, stop := internal.InterruptContext()
	defer stop()
	return internal.ListVideo(ctx, ts.NewReader(in), internal.NewRecordWriter(stdout, indent, text), opts)
}

func main() {
	if err := run(os.Args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
