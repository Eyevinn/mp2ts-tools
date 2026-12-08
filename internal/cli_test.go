package internal

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal/pcap"
	"github.com/Eyevinn/mp2ts-tools/internal/pcap/pcaptest"
	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

func countPackets(t *testing.T, src ts.Source) int {
	t.Helper()
	n := 0
	for {
		if _, err := src.Next(); err != nil {
			require.Equal(t, io.EOF, err)
			return n
		}
		n++
	}
}

// twoFlowCapture is a capture of two flows that each carry a test stream.
func twoFlowCapture(t *testing.T) (file []byte, first, second []byte) {
	t.Helper()
	first, err := os.ReadFile("testdata/bbb_1s.ts")
	require.NoError(t, err)
	second, err = os.ReadFile("testdata/avc_with_time.ts")
	require.NoError(t, err)
	frames := append(captureOf(first, 1_000_000, captureDst, false, nil), captureOf(second, 600_000, otherDst, true, nil)...)
	return pcaptest.Pcap(pcaptest.LinkEthernet, frames...), first, second
}

func TestNewSource(t *testing.T) {
	file, first, second := twoFlowCapture(t)

	// A transport stream is read as it is.
	src, err := NewSource(bytes.NewReader(first), pcap.Filter{})
	require.NoError(t, err)
	require.IsType(t, &ts.Reader{}, src)
	require.Equal(t, len(first)/188, countPackets(t, src))
	_, err = NewSource(bytes.NewReader(first), pcap.Filter{Port: 5000})
	require.ErrorContains(t, err, "-flow is for a capture file")

	// A capture is told by how it starts, and one of its flows is read.
	src, err = NewSource(bytes.NewReader(file), pcap.Filter{})
	require.NoError(t, err)
	require.IsType(t, &pcap.Source{}, src)
	require.Equal(t, len(first)/188, countPackets(t, src))
	src, err = NewSource(bytes.NewReader(file), pcap.Filter{Port: 5004})
	require.NoError(t, err)
	require.Equal(t, len(second)/188, countPackets(t, src))

	// An input that is too short to tell is not a capture.
	src, err = NewSource(bytes.NewReader([]byte{0x47}), pcap.Filter{})
	require.NoError(t, err)
	_, err = src.Next()
	require.ErrorIs(t, err, ts.ErrNoSync)
}

func TestCommandOpen(t *testing.T) {
	file, first, second := twoFlowCapture(t)
	path := filepath.Join(t.TempDir(), "two.pcap")
	require.NoError(t, os.WriteFile(path, file, 0o644))

	open := func(args ...string) (ts.Source, func(), *bytes.Buffer, error) {
		var stdout, stderr bytes.Buffer
		cmd := NewCommand(append([]string{"tool"}, args...), &stdout, &stderr, "reads a file.")
		input, ok, err := cmd.ParseInput(append([]string{"tool"}, args...))
		require.NoError(t, err)
		require.True(t, ok)
		src, closeInput, err := cmd.Open(input)
		return src, closeInput, &stderr, err
	}

	// With no flow asked for, the first one is read, and the others are told
	// of when the input is closed.
	src, closeInput, stderr, err := open(path)
	require.NoError(t, err)
	require.Equal(t, len(first)/188, countPackets(t, src))
	require.Empty(t, stderr.String())
	closeInput()
	require.Equal(t, "note: read the flow to 239.1.1.1:5000; the capture has 1 more with TS "+
		"(mp2ts-info lists them, -flow chooses one)\n", stderr.String())

	src, closeInput, stderr, err = open("-flow", "239.1.1.2:5004", path)
	require.NoError(t, err)
	require.Equal(t, len(second)/188, countPackets(t, src))
	closeInput()
	require.Empty(t, stderr.String())

	// A transport stream has no flows to tell of.
	src, closeInput, stderr, err = open("testdata/bbb_1s.ts")
	require.NoError(t, err)
	require.Equal(t, len(first)/188, countPackets(t, src))
	closeInput()
	require.Empty(t, stderr.String())

	_, _, _, err = open("-flow", "not-a-flow", path)
	require.ErrorContains(t, err, `-flow: "not-a-flow" is not an address:port`)
	_, _, _, err = open("-flow", "5000", "testdata/bbb_1s.ts")
	require.ErrorContains(t, err, "-flow is for a capture file")
	_, _, _, err = open(filepath.Join(t.TempDir(), "none.pcap"))
	require.ErrorIs(t, err, os.ErrNotExist)

	// A capture where nothing was read has nothing to note.
	var note bytes.Buffer
	noteOtherFlows(&note, pcap.Stats{Read: -1, Flows: []pcap.Flow{{TS: true}, {TS: true}}})
	require.Empty(t, note.String())
}
