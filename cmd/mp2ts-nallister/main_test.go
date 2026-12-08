package main

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
	"github.com/stretchr/testify/require"
)

const testStream = "../../internal/testdata/bbb_1s.ts"

func TestRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-nallister", "-max", "5", testStream}, &stdout, &stderr))
	require.Empty(t, stderr.String())
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	require.Len(t, lines, 2+5+1)
	require.Equal(t, `{"pid":256,"kind":"video","codec":"avc","streamType":27}`, lines[0])
	require.True(t, strings.HasPrefix(lines[2], `{"pid":256,"pts":133500,"dts":126000,"rai":true,"type":"I","poc":0,"qp":20,`))
	require.True(t, strings.HasPrefix(lines[7], `{"pid":256,"summary":{`))

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-nallister", "-text", "-ps", "-summary=false", "-pid", "256", "-max", "2", testStream},
		&stdout, &stderr))
	require.Equal(t, `256 stream video avc
257 stream audio aac und
256 SPS 0 length=26 6764001facd9405005bb011000000300100000030300f1831960
256 PPS 0 length=5 68ebecb22c
256 pts=133500 dts=126000 type=I rai poc=0 qp=20 size=962 nalus=AUD_9,SEI_6[UserDataUnregistered],SPS_7,PPS_8,IDR_5
256 pts=144750 dts=129750 type=P poc=6 qp=23 size=44 nalus=AUD_9,NonIDR_1
`, stdout.String())

	stdout.Reset()
	require.NoError(t, run([]string{"mp2ts-nallister", "-pid", "257", "-summary=false", testStream}, &stdout, &stderr))
	require.Equal(t, 2, strings.Count(stdout.String(), "\n"))
}

func TestRunErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-nallister", "-version"}, &stdout, &stderr))
	require.Contains(t, stdout.String(), "mp2ts-nallister version ")
	require.NoError(t, run([]string{"mp2ts-nallister", "-h"}, &stdout, &stderr))
	require.Contains(t, stderr.String(), "Usage of mp2ts-nallister:")
	require.Contains(t, stderr.String(), "mp2ts-nallister -text -max 50 input.ts")
	require.ErrorContains(t, run([]string{"mp2ts-nallister"}, &stdout, &stderr), "one input file")
	require.ErrorContains(t, run([]string{"mp2ts-nallister", "-pid", "x", testStream}, &stdout, &stderr), "not a PID")
	require.Error(t, run([]string{"mp2ts-nallister", "no-such-file.ts"}, &stdout, &stderr))
	require.Error(t, run([]string{"mp2ts-nallister", "-no-such-flag", testStream}, &stdout, &stderr))
	require.ErrorContains(t, run([]string{"mp2ts-nallister", "main.go"}, &stdout, &stderr), "no TS sync found")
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

// TestRunCapture lists a capture of the stream as the stream itself.
func TestRunCapture(t *testing.T) {
	var stdout, fromCapture, stderr bytes.Buffer
	require.NoError(t, run([]string{"mp2ts-nallister", testStream}, &stdout, &stderr))
	require.NoError(t, run([]string{"mp2ts-nallister", "-flow", "239.1.1.1", captureFile(t)}, &fromCapture, &stderr))
	require.Empty(t, stderr.String())
	require.Equal(t, stdout.String(), fromCapture.String())
}
