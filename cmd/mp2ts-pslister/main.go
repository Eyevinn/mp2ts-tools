package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

const description = `lists the parameter sets of the H.264 and H.265 video streams of an MPEG-2
transport stream: SPS and PPS, and for H.265 also VPS.

A parameter set is written when it is first seen and again when it changes,
with its bytes as hex and its fields. A record for each stream comes first.
Records are JSON, or text with -text.`

func run(args []string, stdout, stderr io.Writer) error {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		"input.ts                 # every parameter set, with its fields",
		"-details=false input.ts  # only the bytes",
		"-max 100 input.ts        # of the first 100 pictures")
	opts := internal.ListOptions{ParameterSets: true}
	var pids string
	var indent, text bool
	cmd.IntVar(&opts.MaxPictures, "max", 0, "max nr pictures to parse (default all)")
	cmd.StringVar(&pids, "pid", "", "video PIDs to list, as 256 or 256,512 (default all)")
	cmd.BoolVar(&opts.PSDetails, "details", true, "print the fields of the parameter sets")
	cmd.BoolVar(&text, "text", false, "write a line of text for each record instead of JSON")
	cmd.BoolVar(&indent, "indent", true, "indent JSON output")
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
