package internal

import (
	"bytes"
	"context"
	"testing"

	"github.com/Eyevinn/mp2ts-tools/internal/ts"
	"github.com/stretchr/testify/require"
)

// TestTimeshift moves a PCR and an OPCR, and a PTS and a DTS across the wrap.
func TestTimeshift(t *testing.T) {
	const offset = 1000
	p := make([]byte, PacketSize)
	p[0], p[1], p[2], p[3] = syncByte, pusiBit|0x01, 0x00, 0x30
	p[4], p[5] = 13, afFlagPCR|afFlagOPCR
	writePCR(p[6:], 5*300+7)
	writePCR(p[12:], pcrWrapU-300)
	pes := p[18:]
	copy(pes, []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0xc0, 10, 0x30, 0, 0, 0, 0, 0x10, 0, 0, 0, 0})
	writeTimestamp(pes[9:], ptsWrapU-10)
	writeTimestamp(pes[14:], 20)
	for i := 18 + 19; i < PacketSize; i++ {
		p[i] = 0xaa
	}

	var out bytes.Buffer
	report, err := Timeshift(context.Background(), ts.NewReader(bytes.NewReader(bytes.Repeat(p, 5))), &out, offset)
	require.NoError(t, err)
	require.Equal(t, TimeshiftReport{Packets: 5, PCRs: 10, Timestamps: 10}, report)
	got := out.Bytes()[:PacketSize]
	require.Equal(t, uint64(5*300+7+offset*300), readPCR(got[6:]))
	require.Equal(t, uint64(offset*300-300), readPCR(got[12:]))
	h, err := ts.ParsePESHeader(got[18:])
	require.NoError(t, err)
	require.Equal(t, int64(offset-10), h.PTS)
	require.Equal(t, int64(offset+20), h.DTS)
	require.Equal(t, p[37:], got[37:])
}
