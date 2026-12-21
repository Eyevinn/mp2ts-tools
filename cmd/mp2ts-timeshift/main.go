package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
)

const description = `shifts all PTS, DTS, PCR and OPCR values in a transport stream by an offset,
and the splice times of SCTE 35 cues with them. The main use is to make
streams whose timestamps wrap around, for tests.

The offset is in 90 kHz units, as PTS and DTS, and can be negative. PTS and
DTS wrap at 2^33, and PCR and OPCR, in 27 MHz units, are moved by 300 times
the offset. An SCTE 35 cue is moved by its pts_adjustment, which applies to
all its splice times, and gets a new CRC_32. The number of packets and values
is written to stderr.`

func run(args []string, stdout, stderr io.Writer) (err error) {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		"-offset 8589934592 -output output.ts input.ts   # shift by 2^33 to cause wrap-around",
		"-offset -9000000 input.ts > output.ts            # shift back by 100 seconds")
	var offset int64
	var output string
	cmd.Int64Var(&offset, "offset", 0, "timestamp offset in 90kHz units (can be negative)")
	cmd.StringVar(&output, "output", "-", "output file (- for stdout)")
	input, ok, err := cmd.ParseInput(args)
	if !ok {
		return err
	}
	src, closeInput, err := cmd.Open(input)
	if err != nil {
		return err
	}
	defer closeInput()

	out := stdout
	if output != "-" {
		f, err := internal.CreateOutput(output)
		if err != nil {
			return fmt.Errorf("creating output file: %w", err)
		}
		defer func() {
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}()
		out = f
	}
	buffered := bufio.NewWriter(out)
	ctx, stop := internal.InterruptContext()
	defer stop()
	// An interrupt ends the stream where it was read to.
	report, err := internal.Timeshift(ctx, src, buffered, offset)
	if err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	if err := buffered.Flush(); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stderr, "Shifted %d PCR/OPCR, %d PTS/DTS and %d SCTE 35 sections in %d packets by %d (90kHz units)\n",
		report.PCRs, report.Timestamps, report.SCTE35, report.Packets, offset)
	return err
}

func main() {
	if err := run(os.Args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
