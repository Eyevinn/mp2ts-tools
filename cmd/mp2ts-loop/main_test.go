package main

import (
	"strings"
	"testing"
)

// TestParseLaps checks the number of laps that each output gets, with and
// without -m.
func TestParseLaps(t *testing.T) {
	cases := []struct {
		args string
		laps int
		err  string
	}{
		{args: "-o out.ts", laps: 1},
		{args: "-o -", laps: 1},
		{args: "-m 3 -o -", laps: 3},
		{args: "-m 0 -o -", laps: 0},
		{args: "-m 0 -o out.ts", laps: 0},
		{args: "-a 127.0.0.1:1234", laps: 0},
		{args: "-m 2 -a 127.0.0.1:1234", laps: 2},
		{args: "-m 2 -a 127.0.0.1:1234 -o out.ts", laps: 2},
		{args: "-m 0 -a 127.0.0.1:1234 -o -", laps: 0},
		{args: "-a 127.0.0.1:1234 -o out.ts", err: "requires -m"},
		{args: "-m -2 -o -", err: "bad -m"},
	}
	for _, c := range cases {
		opts, err := parseOptions(append(strings.Fields(c.args), "in.ts"))
		switch {
		case c.err != "":
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: error %v, want one with %q", c.args, err, c.err)
			}
		case err != nil:
			t.Errorf("%s: %v", c.args, err)
		case opts.Laps != c.laps:
			t.Errorf("%s: %d laps, want %d", c.args, opts.Laps, c.laps)
		}
	}
}
