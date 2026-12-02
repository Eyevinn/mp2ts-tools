package internal

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/Comcast/gots/v2"
	"github.com/Comcast/gots/v2/packet"
	"github.com/Comcast/gots/v2/psi"
)

// ElementaryStreamInfo is a stream of a PMT, as mp2ts-pidfilter lists it.
type ElementaryStreamInfo struct {
	PID   uint16 `json:"pid"`
	Codec string `json:"codec"`
	Type  string `json:"type"`
}

// PidFilterStatistics counts the packets that mp2ts-pidfilter read and dropped.
type PidFilterStatistics struct {
	PidsToDrop       []int   `json:"pidsToDrop"`
	TotalPackets     uint32  `json:"total"`
	FilteredPackets  uint32  `json:"filtered"`
	PacketsBeforePAT uint32  `json:"packetBeforePAT"`
	Percentage       float32 `json:"percentage"`
}

func (s *PidFilterStatistics) setPercentage() {
	if s.TotalPackets > 0 {
		s.Percentage = (float32(s.PacketsBeforePAT) + float32(s.FilteredPackets)) / float32(s.TotalPackets)
	}
}

// FilterPids copies the transport stream of f to tsWriter without the PIDs to
// drop, and with the PMTs rewritten to leave them out. It writes a record for
// each stream of the first PMT, and at the end the number of packets, as JSON
// to textWriter.
func FilterPids(ctx context.Context, textWriter io.Writer, tsWriter io.Writer, f io.Reader, pidsToDrop []int,
	indent bool) error {
	if slices.Contains(pidsToDrop, 0) {
		return fmt.Errorf("filtering out PAT is not allowed")
	}

	reader := bufio.NewReader(f)
	_, err := packet.Sync(reader)
	if err != nil {
		return fmt.Errorf("syncing with reader %w", err)
	}

	statistics := PidFilterStatistics{PidsToDrop: pidsToDrop, TotalPackets: 0, FilteredPackets: 0, PacketsBeforePAT: 0}

	var pkt packet.Packet
	var pat psi.PAT
	foundPAT := false
	hasShownStreamInfo := false
	// Skip packets until PAT
	for {
		// Read packet
		if _, err := io.ReadFull(reader, pkt[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return fmt.Errorf("reading Packet %w", err)
		}
		if packet.IsPat(&pkt) {
			// Found first PAT packet
			foundPAT = true
		}

		// Count PAT packet and non-PMT packets
		statistics.TotalPackets = statistics.TotalPackets + 1
		if !foundPAT {
			// packets before PAT
			statistics.PacketsBeforePAT = statistics.PacketsBeforePAT + 1
			continue
		}

		if packet.IsPat(&pkt) {
			// Parse PAT packet
			pat, err = ParsePacketToPAT(&pkt)
			if err != nil {
				return err
			}

			// Save PAT packet
			if err = WritePacket(&pkt, tsWriter); err != nil {
				return err
			}

			// Handle PMT packet(s)
			pm := pat.ProgramMap()
			for _, pid := range pm {
				if slices.Contains(pidsToDrop, pid) {
					return fmt.Errorf("filtering out PMT is not allowed")
				}

				packets, pmt, err := ReadPMTPackets(reader, pid)
				if err != nil {
					return err
				}
				// Count PMT packets
				statistics.TotalPackets = statistics.TotalPackets + uint32(len(packets))

				// 1. Print stream info only once
				if !hasShownStreamInfo {
					for _, es := range pmt.ElementaryStreams() {
						if streamInfo := ParseElementaryStreamInfo(es); streamInfo != nil {
							if err := WriteJSON(textWriter, streamInfo, indent); err != nil {
								return err
							}
						}
					}
					hasShownStreamInfo = true
				}

				// 2. Drop pids if exist
				isFilteringOutPids := IsTwoSlicesOverlapping(pmt.Pids(), pidsToDrop)
				pkts := []*packet.Packet{}
				for i := range packets {
					pkts = append(pkts, &packets[i])
				}
				if isFilteringOutPids {
					pidsToKeep := GetDifferenceOfTwoSlices(pmt.Pids(), pidsToDrop)
					pkts, err = psi.FilterPMTPacketsToPids(pkts, pidsToKeep)
					if err != nil {
						return fmt.Errorf("filtering pids %w", err)
					}

					statistics.FilteredPackets = statistics.FilteredPackets + uint32(len(pkts))
				}

				// 3. Save PMT packets
				for _, p := range pkts {
					if err = WritePacket(p, tsWriter); err != nil {
						return err
					}
				}
			}

			// Move on to next packet
			continue
		}

		// Save non-PAT/PMT packets
		if err = WritePacket(&pkt, tsWriter); err != nil {
			return err
		}
	}

	statistics.setPercentage()
	return WriteJSON(textWriter, statistics, indent)
}

func ReadPMTPackets(r io.Reader, pid int) ([]packet.Packet, psi.PMT, error) {
	packets := []packet.Packet{}
	var pkt = &packet.Packet{}
	var err error
	var pmt psi.PMT

	pmtAcc := packet.NewAccumulator(psi.PmtAccumulatorDoneFunc)
	done := false

	for !done {
		if _, err := io.ReadFull(r, pkt[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil, nil, gots.ErrPMTNotFound
			}
			return nil, nil, err
		}
		currPid := pkt.PID()
		if currPid != pid {
			continue
		}
		packets = append(packets, *pkt)

		_, err = pmtAcc.WritePacket(pkt)
		if err == gots.ErrAccumulatorDone {
			pmt, err = psi.NewPMT(pmtAcc.Bytes())
			if err != nil {
				return nil, nil, err
			}
			if len(pmt.Pids()) == 0 {
				done = false
				pmtAcc = packet.NewAccumulator(psi.PmtAccumulatorDoneFunc)
				continue
			}
			done = true
		} else if err != nil {
			return nil, nil, err
		}
	}

	return packets, pmt, nil
}

func WritePacket(pkt *packet.Packet, w io.Writer) error {
	_, err := w.Write(pkt[:])
	return err
}

func ParseElementaryStreamInfo(es psi.PmtElementaryStream) *ElementaryStreamInfo {
	pid := uint16(es.ElementaryPid())
	var streamInfo *ElementaryStreamInfo
	switch es.StreamType() {
	case psi.PmtStreamTypeMpeg4VideoH264:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "AVC", Type: "video"}
	case psi.PmtStreamTypeAac:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "AAC", Type: "audio"}
	case stMPEG1Audio, stMPEG2Audio:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "MP2", Type: "audio"}
	case psi.PmtStreamTypeAc3:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "AC-3", Type: "audio"}
	case psi.PmtStreamTypeEc3:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "E-AC-3", Type: "audio"}
	case psi.PmtStreamTypeMpeg4VideoH265:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "HEVC", Type: "video"}
	case psi.PmtStreamTypeMpeg2VideoH262:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "MPEG-2", Type: "video"}
	case psi.PmtStreamTypeScte35:
		streamInfo = &ElementaryStreamInfo{PID: pid, Codec: "SCTE35", Type: "cue"}
	}

	return streamInfo
}

func ParsePacketToPAT(pkt *packet.Packet) (pat psi.PAT, e error) {
	if packet.IsPat(pkt) {
		pay, err := packet.Payload(pkt)
		if err != nil {
			return nil, err
		}

		pat, err = psi.NewPAT(pay)
		if err != nil {
			return nil, err
		}

		return pat, nil
	}

	return nil, fmt.Errorf("unable to parse packet to PAT")
}

// Check if two sets contain same elements
func IsTwoSlicesOverlapping(s1 []int, s2 []int) bool {
	intersection := GetIntersectionOfTwoSlices(s1, s2)
	return len(intersection) != 0
}

// Return a set that contains those elements of s1 that are also in s2
func GetIntersectionOfTwoSlices(s1 []int, s2 []int) []int {
	intersection := []int{}
	for _, e := range s1 {
		if slices.Contains(s2, e) {
			intersection = append(intersection, e)
		}
	}

	return intersection
}

// Return a set that contains those elements of s1 that are NOT in s2
func GetDifferenceOfTwoSlices(s1 []int, s2 []int) []int {
	difference := []int{}
	for _, e := range s1 {
		if !slices.Contains(s2, e) {
			difference = append(difference, e)
		}
	}

	return difference
}
