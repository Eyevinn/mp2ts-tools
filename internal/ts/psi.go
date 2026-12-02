package ts

import (
	"errors"
	"fmt"
)

// Descriptor is a descriptor of a table: its tag and the bytes after its
// length.
type Descriptor struct {
	Tag  uint8
	Data []byte
}

// PATProgram is a program of the PAT.
type PATProgram struct {
	Number uint16
	PMTPID int
}

// PAT is a section of the program association table.
type PAT struct {
	TransportStreamID uint16
	Version           uint8
	// NetworkPID is the PID of the NIT, 0 when the PAT has none.
	NetworkPID int
	Programs   []PATProgram
}

// ElementaryStream is a stream of a program, as its PMT lists it.
type ElementaryStream struct {
	PID         int
	StreamType  uint8
	Descriptors []Descriptor
}

// PMT is the program map table of one program.
type PMT struct {
	// PID is the PID that carries the PMT, set by a Demuxer.
	PID           int
	ProgramNumber uint16
	Version       uint8
	PCRPID        int
	Descriptors   []Descriptor
	Streams       []ElementaryStream
}

// Service is a service of the SDT.
type Service struct {
	ID            uint16
	RunningStatus uint8
	Scrambled     bool // free_CA_mode
	Descriptors   []Descriptor
}

// SDT is a section of the DVB service description table (ETSI EN 300 468,
// 5.2.3).
type SDT struct {
	TransportStreamID uint16
	OriginalNetworkID uint16
	Version           uint8
	// Actual: the table describes the transport stream that carries it.
	Actual   bool
	Services []Service
}

var errShortTable = errors.New("table is cut short")

func be16(b []byte) int { return int(b[0])<<8 | int(b[1]) }

// table checks a section of a table with section syntax, and returns a copy of
// its bytes between the 8-byte header and the CRC_32. The copy lets the parsed
// table keep its descriptors when the section's buffer is used again.
func table(s []byte, name string, tableIDs ...byte) ([]byte, error) {
	if len(s) < longSection || len(s) != sectionHeader+SectionLength(s) {
		return nil, fmt.Errorf("%s: %w", name, errShortTable)
	}
	match := false
	for _, id := range tableIDs {
		match = match || s[0] == id
	}
	switch {
	case !match:
		return nil, fmt.Errorf("%s: table_id 0x%02x", name, s[0])
	case !SectionSyntax(s):
		return nil, fmt.Errorf("%s: no section syntax", name)
	case CRC32(s) != 0:
		return nil, fmt.Errorf("%s: wrong CRC_32", name)
	}
	return append([]byte(nil), s[8:len(s)-4]...), nil
}

// ParsePAT reads a PAT section.
func ParsePAT(s []byte) (*PAT, error) {
	body, err := table(s, "PAT", TableIDPAT)
	if err != nil {
		return nil, err
	}
	pat := &PAT{TransportStreamID: uint16(be16(s[3:])), Version: s[5] >> 1 & 0x1f}
	for ; len(body) >= 4; body = body[4:] {
		number, pid := uint16(be16(body)), be16(body[2:])&0x1fff
		if number == 0 {
			pat.NetworkPID = pid
			continue
		}
		pat.Programs = append(pat.Programs, PATProgram{Number: number, PMTPID: pid})
	}
	return pat, nil
}

// parseDescriptors reads a descriptor loop. A descriptor that runs past the
// loop ends it.
func parseDescriptors(b []byte) []Descriptor {
	var ds []Descriptor
	for len(b) >= 2 {
		n := int(b[1])
		if 2+n > len(b) {
			break
		}
		ds = append(ds, Descriptor{Tag: b[0], Data: b[2 : 2+n]})
		b = b[2+n:]
	}
	return ds
}

// ParsePMT reads a PMT section.
func ParsePMT(s []byte) (*PMT, error) {
	body, err := table(s, "PMT", TableIDPMT)
	if err != nil {
		return nil, err
	}
	if len(body) < 4 {
		return nil, fmt.Errorf("PMT: %w", errShortTable)
	}
	pmt := &PMT{ProgramNumber: uint16(be16(s[3:])), Version: s[5] >> 1 & 0x1f, PCRPID: be16(body) & 0x1fff}
	infoEnd := 4 + be16(body[2:])&0x0fff
	if infoEnd > len(body) {
		return nil, fmt.Errorf("PMT: %w", errShortTable)
	}
	pmt.Descriptors = parseDescriptors(body[4:infoEnd])
	for body = body[infoEnd:]; len(body) > 0; {
		if len(body) < 5 {
			return nil, fmt.Errorf("PMT: %w", errShortTable)
		}
		end := 5 + be16(body[3:])&0x0fff
		if end > len(body) {
			return nil, fmt.Errorf("PMT: %w", errShortTable)
		}
		pmt.Streams = append(pmt.Streams, ElementaryStream{
			PID:         be16(body[1:]) & 0x1fff,
			StreamType:  body[0],
			Descriptors: parseDescriptors(body[5:end]),
		})
		body = body[end:]
	}
	return pmt, nil
}

// ParseSDT reads an SDT section, of this transport stream or of another.
func ParseSDT(s []byte) (*SDT, error) {
	body, err := table(s, "SDT", TableIDSDTActual, TableIDSDTOther)
	if err != nil {
		return nil, err
	}
	if len(body) < 3 {
		return nil, fmt.Errorf("SDT: %w", errShortTable)
	}
	sdt := &SDT{
		TransportStreamID: uint16(be16(s[3:])),
		OriginalNetworkID: uint16(be16(body)),
		Version:           s[5] >> 1 & 0x1f,
		Actual:            s[0] == TableIDSDTActual,
	}
	for body = body[3:]; len(body) >= 5; {
		end := 5 + be16(body[3:])&0x0fff
		if end > len(body) {
			return nil, fmt.Errorf("SDT: %w", errShortTable)
		}
		sdt.Services = append(sdt.Services, Service{
			ID:            uint16(be16(body)),
			RunningStatus: body[3] >> 5,
			Scrambled:     body[3]&0x10 != 0,
			Descriptors:   parseDescriptors(body[5:end]),
		})
		body = body[end:]
	}
	return sdt, nil
}
