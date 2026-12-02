package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

var usg = `Usage of %s:

%s describes an MPEG-2 transport stream: its programs and services, the
streams of each program with their descriptors, what the video and audio are
(resolution, profile, frame rate, scan, GOP, sample rate, channels), bitrates
and timing measured by the PCR, continuity errors, and SCTE 35 messages.

It reads all of the input, or as much as -duration says, and then writes one
JSON document, or a summary as text with -text. Interrupted (Ctrl-C), it
describes what it has read so far.
`

type options struct {
	duration time.Duration
	scte35   bool
	text     bool
	indent   bool
	version  bool
}

func parseOptions(fs *flag.FlagSet, args []string) (*options, error) {
	fs.Usage = func() {
		name := fs.Name()
		printf := func(format string, args ...any) { _, _ = fmt.Fprintf(fs.Output(), format, args...) }
		printf(usg, name, name)
		printf("\nRun as: %s [options] file.ts (- for stdin) with options:\n\n", name)
		fs.PrintDefaults()
		printf("\nExamples:\n")
		printf("  %s input.ts                        # everything, as JSON\n", name)
		printf("  %s -text input.ts                  # a summary to read\n", name)
		printf("  %s -duration 10s -                 # the first 10 s of a stream on stdin\n", name)
	}
	o := &options{}
	fs.DurationVar(&o.duration, "duration", 0, "describe this much of the stream, as 10s or 500ms (default all of it)")
	fs.BoolVar(&o.scte35, "scte35", true, "list the SCTE 35 messages")
	fs.BoolVar(&o.text, "text", false, "write a summary as text instead of JSON")
	fs.BoolVar(&o.indent, "indent", true, "indent the JSON output")
	fs.BoolVar(&o.version, "version", false, "print version")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return o, nil
}

func run(args []string, stdout, stderr io.Writer) error {
	name := filepath.Base(args[0])
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	o, err := parseOptions(fs, args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if o.version {
		_, err := fmt.Fprintf(stdout, "%s version %s\n", name, internal.Version())
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return fmt.Errorf("one input file is needed")
	}
	if o.duration < 0 {
		return fmt.Errorf("-duration must not be negative")
	}

	input := fs.Arg(0)
	var in io.Reader = os.Stdin
	if input != "-" {
		f, err := os.Open(input)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in = f
	}

	// An interrupt ends the reading, not the program: what was read is described.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rep, err := internal.AnalyzeInfo(ctx, ts.NewReader(in), internal.InfoOptions{MaxDuration: o.duration, SCTE35: o.scte35})
	if err != nil {
		return err
	}
	rep.Input = input
	if o.text {
		return rep.WriteText(stdout)
	}
	return internal.WriteJSON(stdout, rep, o.indent)
}

func main() {
	if err := run(os.Args, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
