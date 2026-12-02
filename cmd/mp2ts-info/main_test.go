package main

import (
	"bytes"
	"encoding/json/v2"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/80s_with_ad.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-info", testStream}, &stdout, &stderr))
	require.Empty(t, stderr.String())
	var rep internal.InfoReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &rep))
	require.Equal(t, testStream, rep.Input)
	require.Equal(t, int64(12929), rep.Transport.Packets)
	require.False(t, rep.Transport.Partial)
	require.Len(t, rep.Programs, 1)
	require.Len(t, rep.Programs[0].Streams, 3)
	require.Len(t, rep.SCTE35, 1)
	require.Greater(t, bytes.Count(stdout.Bytes(), []byte("\n")), 10)

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-info", "-indent=false", "-scte35=false", "-duration", "10s", testStream},
		&stdout, &stderr))
	require.Equal(t, 1, bytes.Count(stdout.Bytes(), []byte("\n")))
	rep = internal.InfoReport{}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &rep))
	require.True(t, rep.Transport.Partial)
	require.InDelta(t, 10_000, rep.Transport.DurationMs, 1)
	require.Empty(t, rep.SCTE35)

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-info", "-text", testStream}, &stdout, &stderr))
	require.Contains(t, stdout.String(), testStream+": 12929 packets of 188 bytes")
	require.Contains(t, stdout.String(), `program 1 "Service01" (FFmpeg)`)
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-info", "-version"}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "mp2ts-info version ")

	require.ErrorContains(t, run([]string{"mp2ts-info"}, &stdout, &stderr), "one input file")
	require.Contains(t, stderr.String(), "Run as: mp2ts-info")
	require.Error(t, run([]string{"mp2ts-info", "no-such-file.ts"}, &stdout, &stderr))
	require.Error(t, run([]string{"mp2ts-info", "-no-such-flag", testStream}, &stdout, &stderr))
	require.ErrorContains(t, run([]string{"mp2ts-info", "-duration", "-1s", testStream}, &stdout, &stderr), "negative")
	require.ErrorContains(t, run([]string{"mp2ts-info", "main.go"}, &stdout, &stderr), "no TS packets found")
	require.NoError(t, run([]string{"mp2ts-info", "-h"}, &stdout, &stderr))
}
