package main

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/80s_with_ad.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "filtered.ts")
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-indent=false", "-drop", "257, 1001", "-output", out, testStream},
		&stdout, &stderr))
	require.Equal(t, `{"pid":256,"kind":"video","codec":"avc","streamType":27}
{"pid":257,"kind":"audio","codec":"aac","streamType":15,"language":"und"}
{"pid":1001,"kind":"cue","codec":"scte-35","streamType":134}
{"dropped":[257,1001],"packets":12929,"nulled":2832,"pmtSections":167}
`, stdout.String())
	// The packets keep their places: the dropped ones are null packets, and
	// the PMTs are rewritten.
	filtered, err := os.ReadFile(out)
	require.NoError(t, err)
	source, err := os.ReadFile(testStream)
	require.NoError(t, err)
	require.Len(t, filtered, len(source))
	for i := 0; i < len(source); i += 188 {
		in, got := source[i:i+188], filtered[i:i+188]
		switch pid := int(in[1]&0x1f)<<8 | int(in[2]); pid {
		case 257, 1001:
			require.Equal(t, []byte{0x47, 0x1f, 0xff}, got[:3])
		case 4096:
			require.NotEqual(t, in, got)
		default:
			require.Equal(t, in, got)
		}
	}

	// Without -drop the stream is copied, and to stdout the records go to
	// stderr.
	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-output", "-", testStream}, &stdout, &stderr))
	require.Equal(t, source, stdout.Bytes())
	require.Contains(t, stderr.String(), `"dropped": []`)
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.ErrorContains(t, run([]string{"mp2ts-pidfilter", testStream}, &stdout, &stderr), "-output")
	require.ErrorContains(t, run([]string{"mp2ts-pidfilter", "-output", "-", "-drop", "0", testStream}, &stdout, &stderr),
		"PAT is not allowed")
	require.ErrorContains(t, run([]string{"mp2ts-pidfilter", "-output", "-", "-drop", "4096", testStream}, &stdout, &stderr),
		"PMT is not allowed")
	require.ErrorContains(t, run([]string{"mp2ts-pidfilter", "-output", "-", "-drop", "a", testStream}, &stdout, &stderr),
		"not a PID")
	require.Error(t, run([]string{"mp2ts-pidfilter", "-output", "-", "no-such-file.ts"}, &stdout, &stderr))
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-version"}, &stdout, &stderr))
}

// captureFile writes a capture of the test stream, sent to 239.1.1.1:5000,
// and returns its name.
func captureFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(testStream)
	require.NoError(t, err)
	frames := pcaptest.Stream(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), 2*time.Millisecond,
		netip.MustParseAddrPort("10.0.0.1:4000"), netip.MustParseAddrPort("239.1.1.1:5000"), data)
	path := filepath.Join(t.TempDir(), "capture.pcap")
	require.NoError(t, os.WriteFile(path, pcaptest.Pcap(pcaptest.LinkEthernet, frames...), 0o644))
	return path
}

// TestRunCapture filters a capture of the stream as the stream itself.
func TestRunCapture(t *testing.T) {
	dir := t.TempDir()
	var stdout, fromCapture, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-drop", "257", "-output", filepath.Join(dir, "a.ts"), testStream},
		&stdout, &stderr))
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-drop", "257", "-output", filepath.Join(dir, "b.ts"), captureFile(t)},
		&fromCapture, &stderr))
	require.Empty(t, stderr.String())
	require.Equal(t, stdout.String(), fromCapture.String())
	a, err := os.ReadFile(filepath.Join(dir, "a.ts"))
	require.NoError(t, err)
	b, err := os.ReadFile(filepath.Join(dir, "b.ts"))
	require.NoError(t, err)
	require.NotEmpty(t, a)
	require.Equal(t, a, b)
}
