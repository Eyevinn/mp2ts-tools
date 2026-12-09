package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/80s_with_ad.ts"

// firstValues returns the first PCR and the first PTS of a stream.
func firstValues(t *testing.T, stream []byte) (pcr uint64, pts int64) {
	t.Helper()
	gotPCR, gotPTS := false, false
	for i := 0; i+ts.PacketSize <= len(stream) && (!gotPCR || !gotPTS); i += ts.PacketSize {
		p := stream[i : i+ts.PacketSize]
		if v, ok := ts.PCR(p); ok && !gotPCR {
			pcr, gotPCR = v, true
		}
		if ts.PUSI(p) && !gotPTS {
			if h, err := ts.ParsePESHeader(ts.Payload(p)); err == nil && h.HasPTS {
				pts, gotPTS = h.PTS, true
			}
		}
	}
	require.True(t, gotPCR && gotPTS)
	return pcr, pts
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	source, err := os.ReadFile(testStream)
	require.NoError(t, err)
	shift := func(offset, input string) []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		out := filepath.Join(dir, "out"+offset+".ts")
		require.NoError(t, run([]string{"mp2ts-timeshift", "-offset", offset, "-output", out, input}, &stdout, &stderr))
		require.Contains(t, stderr.String(), "in 12929 packets")
		data, err := os.ReadFile(out)
		require.NoError(t, err)
		return data
	}

	shifted := shift("-90000", testStream)
	require.Len(t, shifted, len(source))
	pcr, pts := firstValues(t, source)
	shiftedPCR, shiftedPTS := firstValues(t, shifted)
	// The stream starts near 0, so moving it back a second wraps it.
	require.Equal(t, (pts-90000+ts.PTSWrap)%ts.PTSWrap, shiftedPTS)
	require.Equal(t, (pcr+ts.PCRWrap-90000*300)%ts.PCRWrap, shiftedPCR)

	// Shifting back gives the source, and a whole wrap changes nothing.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "in.ts"), shifted, 0o644))
	require.Equal(t, source, shift("90000", filepath.Join(dir, "in.ts")))
	require.Equal(t, source, shift("8589934592", testStream))

	// To stdout.
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-timeshift", "-offset", "-90000", testStream}, &stdout, &stderr))
	require.Equal(t, shifted, stdout.Bytes())
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.Error(t, run([]string{"mp2ts-timeshift", "no-such-file.ts"}, &stdout, &stderr))
	require.Error(t, run([]string{"mp2ts-timeshift", "-offset", "x", testStream}, &stdout, &stderr))
	require.NoError(t, run([]string{"mp2ts-timeshift", "-version"}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "mp2ts-timeshift version")
}
