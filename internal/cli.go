package internal

import (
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
)

// Command is the command line of a tool that reads one transport stream: its
// flags, its usage text, and the -version flag that every tool has.
type Command struct {
	*flag.FlagSet
	stdout  io.Writer
	version bool
}

// NewCommand returns the command line of the tool that args[0] names. The
// usage text is the description, the flags, and the examples, each a line that
// is written after the name of the tool.
func NewCommand(args []string, stdout, stderr io.Writer, description string, examples ...string) *Command {
	name := filepath.Base(args[0])
	c := &Command{FlagSet: flag.NewFlagSet(name, flag.ContinueOnError), stdout: stdout}
	c.SetOutput(stderr)
	c.BoolVar(&c.version, "version", false, "print version")
	c.Usage = func() {
		printf := func(format string, a ...any) { _, _ = fmt.Fprintf(stderr, format, a...) }
		printf("Usage of %s:\n\n%s %s\n", name, name, strings.TrimSpace(description))
		printf("\nRun as: %s [options] file.ts (- for stdin) with options:\n\n", name)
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

// InterruptContext returns a context that is done when the program is
// interrupted or told to end, so that a tool can end its reading and write
// what it has.
func InterruptContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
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
