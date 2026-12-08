package main

import (
	"bufio"
	"fmt"
	"io"
	"os"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

const description = `filters out some chosen pids from the ts packet.
Drop nothing and list all PIDs if empty pids list is specified (by default).
However, PAT(0) and PMT must not be dropped.

The streams and the number of packets are written as JSON to stdout, or to
stderr when the transport stream goes to stdout.`

func run(args []string, stdout, stderr io.Writer) (err error) {
	cmd := internal.NewCommand(args, stdout, stderr, description,
		`-drop "256 257" -output out.ts input.ts`,
		`-drop 300 -output - input.ts > out.ts`)
	var drop, output string
	var indent bool
	cmd.StringVar(&drop, "drop", "", "pids to drop in the PMT (split by space or comma), e.g. \"256 257\"")
	cmd.StringVar(&output, "output", "", "save the TS packets into the given file (filepath) or stdout (-)")
	cmd.BoolVar(&indent, "indent", true, "indent JSON output")
	input, ok, err := cmd.ParseInput(args)
	if !ok {
		return err
	}
	if output == "" {
		return fmt.Errorf("output file path is required (use -output)")
	}
	pids, err := internal.ParsePIDs(drop)
	if err != nil {
		return err
	}
	src, closeInput, err := cmd.Open(input)
	if err != nil {
		return err
	}
	defer closeInput()

	tsOut, text := stdout, stderr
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
		tsOut, text = f, stdout
	}
	buffered := bufio.NewWriter(tsOut)
	ctx, stop := internal.InterruptContext()
	defer stop()
	if err := internal.FilterPids(ctx, text, buffered, ts.NewPacketReader(src), pids, indent); err != nil {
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
