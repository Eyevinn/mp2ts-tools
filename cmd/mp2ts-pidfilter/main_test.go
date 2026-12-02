package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/80s_with_ad.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "filtered.ts")
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-indent=false", "-drop", "257, 1001", "-output", out, testStream},
		&stdout, &stderr))
	require.Equal(t, `{"pid":256,"codec":"AVC","type":"video"}
{"pid":257,"codec":"AAC","type":"audio"}
{"pid":1001,"codec":"SCTE35","type":"cue"}
{"pidsToDrop":[257,1001],"total":12929,"filtered":334,"packetBeforePAT":1,"percentage":0.025910743}
`, stdout.String())
	// The packet before the first PAT is left out, and the PMTs are rewritten.
	filtered, err := os.ReadFile(out)
	require.NoError(t, err)
	source, err := os.ReadFile(testStream)
	require.NoError(t, err)
	require.Len(t, filtered, len(source)-188)
	require.NotEqual(t, source[188:], filtered)

	// To stdout, the records go to stderr.
	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-pidfilter", "-output", "-", testStream}, &stdout, &stderr))
	require.Equal(t, source[188:], stdout.Bytes())
	require.Contains(t, stderr.String(), `"pidsToDrop": []`)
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
