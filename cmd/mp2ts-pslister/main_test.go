package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/obs_hevc_aac.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-pslister", "-text", testStream}, &stdout, &stderr))
	require.Empty(t, stderr.String())
	require.Equal(t, `256 stream video hevc
257 stream audio aac
256 VPS 0 length=24 40010c01ffff016000000300b00000030000030078170240
256 SPS 0 length=41 420101016000000300b00000030000030078a005020171f2e205ee45914bff2e7f13fa9a8080808040
256 PPS 0 length=7 4401c072f05324
`, stdout.String())

	// As JSON the fields of each parameter set are given, indented.
	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-pslister", testStream}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "\n  \"parameterSet\": \"SPS\",\n")
	require.Contains(t, stdout.String(), "\"PicWidthInLumaSamples\": 640")

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-pslister", "-indent=false", "-details=false", "-pid", "256", testStream},
		&stdout, &stderr))
	require.Equal(t, 5, strings.Count(stdout.String(), "\n"))
	require.NotContains(t, stdout.String(), "details")
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-pslister", "-version"}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "mp2ts-pslister version ")
	require.ErrorContains(t, run([]string{"mp2ts-pslister"}, &stdout, &stderr), "one input file")
	require.ErrorContains(t, run([]string{"mp2ts-pslister", "-pid", "9999", testStream}, &stdout, &stderr), "not a PID")
	require.Error(t, run([]string{"mp2ts-pslister", "no-such-file.ts"}, &stdout, &stderr))
}
