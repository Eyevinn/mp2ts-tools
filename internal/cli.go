package internal

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
)

// Command is the command line of a tool that reads one transport stream: its
// flags, its usage text, and the -version flag that every tool has.
type Command struct {
	*flag.FlagSet
	stdout, stderr io.Writer
	version        bool
	flow           string
}

// NewCommand returns the command line of the tool that args[0] names. The
// usage text is the description, the flags, and the examples, each a line that
// is written after the name of the tool.
func NewCommand(args []string, stdout, stderr io.Writer, description string, examples ...string) *Command {
	name := filepath.Base(args[0])
	c := &Command{FlagSet: flag.NewFlagSet(name, flag.ContinueOnError), stdout: stdout, stderr: stderr}
	c.SetOutput(stderr)
	c.BoolVar(&c.version, "version", false, "print version")
	c.StringVar(&c.flow, "flow", "", "for a capture file: the UDP flow to read, by its destination as address:port,\n"+
		"address or port (default the first flow that carries TS)")
	c.Usage = func() {
		printf := func(format string, a ...any) { _, _ = fmt.Fprintf(stderr, format, a...) }
		printf("Usage of %s:\n\n%s %s\n", name, name, strings.TrimSpace(description))
		printf("\nRun as: %s [options] file (- for stdin)\n\n", name)
		printf("The file is a transport stream, or a pcap or pcapng capture of one sent over UDP,\n" +
			"with or without RTP.\n\nOptions:\n\n")
		c.PrintDefaults()
		if len(examples) > 0 {
			printf("\nExamples:\n")
		}
		for _, example := range examples {
			printf("  %s %s\n", name, example)
		}
	}
	return c
}

// ParseInput parses the arguments and returns the name of the input. It
// returns false when there is nothing more to do: the usage or the version
// has been written.
func (c *Command) ParseInput(args []string) (input string, ok bool, err error) {
	switch err := c.Parse(args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	if c.version {
		_, err := fmt.Fprintf(c.stdout, "%s version %s\n", c.Name(), Version())
		return "", false, err
	}
	if c.NArg() != 1 {
		c.Usage()
		return "", false, fmt.Errorf("one input file is needed")
	}
	return c.Arg(0), true, nil
}

// OpenInput opens the input of a tool: the file of the name, or stdin for "-".
func OpenInput(name string) (io.ReadCloser, error) {
	if name == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	return os.Open(name)
}

// Open opens the input of the name, a file or stdin for "-", as a source of
// TS packets. A capture file (pcap or pcapng) is told by how it starts: its
// source gives the TS of the UDP flow that the -flow flag chooses, with the
// times the packets were captured. The returned function closes the input.
func (c *Command) Open(name string) (ts.Source, func(), error) {
	filter, err := pcap.ParseFilter(c.flow)
	if err != nil {
		return nil, nil, fmt.Errorf("-flow: %w", err)
	}
	f, err := OpenInput(name)
	if err != nil {
		return nil, nil, err
	}
	src, err := NewSource(f, filter)
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return src, func() {
		_ = f.Close()
		if capture, ok := src.(*pcap.Source); ok && filter.IsZero() {
			noteOtherFlows(c.stderr, capture.Capture())
		}
	}, nil
}

// NewSource returns the source of the TS packets in r: a ts.Reader, or a
// pcap.Source of the flow that the filter chooses when r is a capture file.
func NewSource(r io.Reader, filter pcap.Filter) (ts.Source, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	if magic, _ := br.Peek(pcap.MagicSize); pcap.IsCapture(magic) {
		return pcap.NewSource(br, filter)
	}
	if !filter.IsZero() {
		return nil, fmt.Errorf("-flow is for a capture file, which the input is not")
	}
	return ts.NewReader(br), nil
}

// noteOtherFlows tells that the capture has more flows with TS than the one
// that was read, when no flow was asked for.
func noteOtherFlows(w io.Writer, st pcap.Stats) {
	if note := otherFlowsNote(st); note != "" {
		_, _ = fmt.Fprintf(w, "note: %s\n", note)
	}
}

// otherFlowsNote says that the capture has more flows with TS than the one
// that was read, and is empty when it has not.
func otherFlowsNote(st pcap.Stats) string {
	others := 0
	for i, f := range st.Flows {
		if f.TS && i != st.Read {
			others++
		}
	}
	if others == 0 || st.Read < 0 {
		return ""
	}
	return fmt.Sprintf("read the flow to %s; the capture has %d more with TS "+
		"(mp2ts-info lists them, -flow chooses one)", st.Flows[st.Read].Dst, others)
}

// InterruptContext returns a context that is done when the program is
// interrupted or told to end, so that a tool can end its reading and write
// what it has. The signals then have their default action again, so that a
// second one ends the program at once, as when the output is stuck.
func InterruptContext() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// CreateOutput creates or truncates the output file at path, opened for
// writing only, so that a named pipe whose reader ends gives an error when it
// is written instead of filling up and blocking.
func CreateOutput(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
}

// ParsePIDs reads a list of PIDs that commas or spaces separate.
func ParsePIDs(list string) ([]int, error) {
	var pids []int
	for _, word := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' }) {
		pid, err := strconv.Atoi(word)
		if err != nil || pid < 0 || pid > 0x1fff {
			return nil, fmt.Errorf("%q is not a PID", word)
		}
		pids = append(pids, pid)
	}
	return pids, nil
}
