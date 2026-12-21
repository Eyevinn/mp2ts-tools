package main

import (
	"strings"
	"testing"
)

// TestParseLapsAndPacing checks the number of laps that each output gets, and
// whether -o output is paced, with and without -m and -pace.
func TestParseLapsAndPacing(t *testing.T) {
	cases := []struct {
		args string
		laps int
		pace bool
		err  string
	}{
		{args: "-o out.ts", laps: 1},
		{args: "-o -", laps: 1},
		{args: "-m 3 -o -", laps: 3},
		{args: "-m 3 -pace -o -", laps: 3, pace: true},
		{args: "-m 0 -o -", laps: 0, pace: true},
		{args: "-m 0 -pace=false -o -", laps: 0},
		{args: "-m 0 -o out.ts", laps: 0, pace: true},
		{args: "-a 127.0.0.1:1234", laps: 0, pace: true},
		{args: "-m 2 -a 127.0.0.1:1234", laps: 2},
		{args: "-m 2 -a 127.0.0.1:1234 -o out.ts", laps: 2},
		{args: "-m 0 -a 127.0.0.1:1234 -o -", laps: 0, pace: true},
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
		case opts.Laps != c.laps || opts.Pace != c.pace:
			t.Errorf("%s: %d laps, pace %t, want %d laps, pace %t", c.args, opts.Laps, opts.Pace, c.laps, c.pace)
		}
	}
}
