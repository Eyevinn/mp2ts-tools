package main

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

const description = `extracts an elementary stream from an MPEG-2 transport stream: the payloads
of the PES packets of one PID, which for H.264 and H.265 is the Annex B byte
stream.

Without -pid it takes the first video stream. By default it starts at the
first access unit with parameter sets (SPS and PPS, or an MPEG-2 sequence
header), so that the output can be decoded from its start. A record for each
stream of the input is written as JSON to stdout, or to stderr when the
elementary stream goes to stdout.`

func run(args []string, stdout, stderr io.Writer) (err error) {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		"-output video.264 input.ts            # the first video stream",
		"-pid 257 -output audio.aac input.ts   # another stream",
		"-output - input.ts | ffplay -         # to stdout")
	opts := internal.ExtractOptions{}
	var output string
	cmd.IntVar(&opts.PID, "pid", 0, "PID to extract (if 0, extract first video PID found)")
	cmd.StringVar(&output, "output", "", "output file path (- for stdout, required)")
	cmd.BoolVar(&opts.WaitForPS, "waitps", true, "wait for parameter sets (VPS/SPS/PPS) before extraction")
	input, ok, err := cmd.ParseInput(args)
	if !ok {
		return err
	}
	if output == "" {
		return fmt.Errorf("output file path is required (use -output)")
	}
	in, err := internal.OpenInput(input)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	es, info := stdout, stderr
	if output != "-" {
		f, err := os.Create(output)
		if err != nil {
			return fmt.Errorf("creating output file: %w", err)
		}
		defer func() {
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}()
		es, info = f, stdout
	}
	buffered := bufio.NewWriter(es)
	ctx, stop := internal.InterruptContext()
	defer stop()
	if err := internal.ExtractES(ctx, ts.NewReader(in), buffered, internal.NewRecordWriter(info, false, false), opts); err != nil {
		return err
	}
	return buffered.Flush()
}

func main() {
	if err := run(os.Args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
