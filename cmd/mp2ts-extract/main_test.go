package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/bbb_1s.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "video.264")
	require.NoError(t, run([]string{"mp2ts-extract", "-output", out, testStream}, &stdout, &stderr))
	es, err := os.ReadFile(out)
	require.NoError(t, err)
	require.Len(t, es, 100575)
	require.Equal(t, []byte{0, 0, 0, 1, 0x09, 0xf0}, es[:6]) // an access unit delimiter
	require.Equal(t, `{"pid":256,"kind":"video","codec":"avc","streamType":27}
{"pid":257,"kind":"audio","codec":"aac","streamType":15,"language":"und"}
{"pid":256,"extractedPes":26,"bytes":100575}
`, stdout.String())
	require.Empty(t, stderr.String())

	// To stdout, the records go to stderr.
	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-extract", "-output", "-", "-pid", "257", testStream}, &stdout, &stderr))
	require.Equal(t, []byte{0xff, 0xf1}, stdout.Bytes()[:2]) // an ADTS header
	require.Contains(t, stderr.String(), `{"pid":257,"extractedPes":5,`)
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.ErrorContains(t, run([]string{"mp2ts-extract", testStream}, &stdout, &stderr), "-output")
	require.ErrorContains(t, run([]string{"mp2ts-extract", "-output", "-"}, &stdout, &stderr), "one input file")
	require.ErrorContains(t, run([]string{"mp2ts-extract", "-output", "-", "-pid", "999", testStream}, &stdout, &stderr),
		"PID 999 is not a stream")
	require.Error(t, run([]string{"mp2ts-extract", "-output", filepath.Join(t.TempDir(), "no", "dir", "x"), testStream},
		&stdout, &stderr))
	require.Error(t, run([]string{"mp2ts-extract", "-output", "-", "no-such-file.ts"}, &stdout, &stderr))
	require.NoError(t, run([]string{"mp2ts-extract", "-version"}, &stdout, &stderr))
}
