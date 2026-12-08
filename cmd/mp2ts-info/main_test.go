package main

import (
	"bytes"
	"encoding/json/v2"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal"
	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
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

func TestRunCapture(t *testing.T) {
	capture := captureFile(t)
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-info", capture}, &stdout, &stderr))
	require.Empty(t, stderr.String())
	var rep internal.InfoReport
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &rep))
	require.Equal(t, int64(12929), rep.Transport.Packets)
	require.Equal(t, "pcap", rep.Capture.Format)
	require.Equal(t, "239.1.1.1:5000", rep.Capture.Destination)
	require.Equal(t, int64(1847), rep.Capture.Datagrams)
	require.InDelta(t, 2, rep.Capture.InterArrivalMs.Avg, 0.001)
	require.NotNil(t, rep.Programs[0].PCR.Arrival)

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-info", "-text", "-flow", ":5000", capture}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "pcap capture of 10.0.0.1:4000 to 239.1.1.1:5000 from 2026-03-01 12:00:00.000 UTC: "+
		"1847 datagrams in 3.692 s")
	require.Contains(t, stdout.String(), "arriving up to ")

	require.ErrorContains(t, run([]string{"mp2ts-info", "-flow", "5001", capture}, &stdout, &stderr),
		"none of its 1 flows is sent to port 5001")
	require.ErrorContains(t, run([]string{"mp2ts-info", "-flow", "5000", testStream}, &stdout, &stderr),
		"-flow is for a capture file")
	require.ErrorContains(t, run([]string{"mp2ts-info", "-flow", "there", capture}, &stdout, &stderr), "-flow: ")
}
