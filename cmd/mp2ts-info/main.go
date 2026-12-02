package main

import (
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

const description = `describes an MPEG-2 transport stream: its programs and services, the
streams of each program with their descriptors, what the video and audio are
(resolution, profile, frame rate, scan, GOP, sample rate, channels), bitrates
and timing measured by the PCR, continuity errors, and SCTE 35 messages.

It reads all of the input, or as much as -duration says, and then writes one
JSON document, or a summary as text with -text. Interrupted (Ctrl-C), it
describes what it has read so far.`

func run(args []string, stdout, stderr io.Writer) error {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		"input.ts                        # everything, as JSON",
		"-text input.ts                  # a summary to read",
		"-duration 10s -                 # the first 10 s of a stream on stdin")
	opts := internal.InfoOptions{}
	var text, indent bool
	cmd.DurationVar(&opts.MaxDuration, "duration", 0, "describe this much of the stream, as 10s or 500ms (default all of it)")
	cmd.BoolVar(&opts.SCTE35, "scte35", true, "list the SCTE 35 messages")
	cmd.BoolVar(&text, "text", false, "write a summary as text instead of JSON")
	cmd.BoolVar(&indent, "indent", true, "indent the JSON output")
	input, ok, err := cmd.ParseInput(args)
	if !ok {
		return err
	}
	if opts.MaxDuration < 0 {
		return fmt.Errorf("-duration must not be negative")
	}
	in, err := internal.OpenInput(input)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	// An interrupt ends the reading, not the program: what was read is described.
	ctx, stop := internal.InterruptContext()
	defer stop()
	rep, err := internal.AnalyzeInfo(ctx, ts.NewReader(in), opts)
	if err != nil {
		return err
	}
	rep.Input = input
	if text {
		return rep.WriteText(stdout)
	}
	return internal.WriteJSON(stdout, rep, indent)
}

func main() {
	if err := run(os.Args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
