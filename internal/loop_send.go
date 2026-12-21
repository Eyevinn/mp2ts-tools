package internal

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"
)

// tsPacketsPerDatagram is the number of TS packets per UDP datagram (7*188 =
// 1316 bytes, the standard non-fragmenting MPEG-TS-over-UDP payload).
const tsPacketsPerDatagram = 7

// pcrToNs converts 27 MHz ticks to nanoseconds without overflow for any run
// shorter than millennia.
func pcrToNs(t int64) int64 { return t/27*1000 + t%27*1000/27 }

// pacer gathers the packets in groups of 7, one UDP datagram, and sends each
// group when its last packet is due by the output PCR, on the monotonic clock.
type pacer struct {
	group   []byte
	started bool
	start   time.Time
	due     int64
	send    func([]byte) error
}

func newPacer(send func([]byte) error) pacer {
	return pacer{group: make([]byte, 0, tsPacketsPerDatagram*PacketSize), send: send}
}

func (p *pacer) Write(ctx context.Context, packets []byte, due func(int) int64) error {
	for i := 0; i < len(packets)/PacketSize; i++ {
		if !p.started {
			p.started, p.start = true, time.Now()
		}
		p.group = append(p.group, packetAt(packets, i)...)
		p.due = due(i)
		if len(p.group) == cap(p.group) {
			if err := p.sendGroup(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *pacer) sendGroup(ctx context.Context) error {
	if len(p.group) == 0 {
		return nil
	}
	if wait := time.Until(p.start.Add(time.Duration(pcrToNs(p.due)))); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	err := p.send(p.group)
	p.group = p.group[:0]
	return err
}

// Flush sends a group that is not full, when it is due.
func (p *pacer) Flush() error { return p.sendGroup(context.Background()) }

// UDPOutput sends the laps over UDP, 7 packets per datagram, each datagram when
// its last packet is due by the output PCR.
type UDPOutput struct {
	pacer
	conn   net.Conn
	failed bool
}

// NewUDPOutput opens a UDP output to addr (host:port, unicast or multicast),
// with ttl as the multicast TTL.
func NewUDPOutput(addr string, ttl int) (*UDPOutput, error) {
	conn, err := net.Dial("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("dial udp %s: %w", addr, err)
	}
	if err := setMulticastTTL(conn, ttl); err != nil {
		_ = conn.Close()
		return nil, err
	}
	u := &UDPOutput{conn: conn}
	u.pacer = newPacer(u.sendDatagram)
	return u, nil
}

func (u *UDPOutput) sendDatagram(datagram []byte) error {
	// A missing receiver (ICMP port unreachable) must not stop a live stream.
	if _, err := u.conn.Write(datagram); err != nil && !u.failed {
		u.failed = true
		slog.Warn("udp write failed", "err", err)
	}
	return nil
}

func (u *UDPOutput) Close() error { return u.conn.Close() }

// PacedWriterOutput writes the laps to a writer as UDPOutput sends them: 7
// packets at a time, each group when its last packet is due by the output PCR.
type PacedWriterOutput struct{ pacer }

// NewPacedWriterOutput returns a paced output to w, which should not buffer.
func NewPacedWriterOutput(w io.Writer) *PacedWriterOutput {
	return &PacedWriterOutput{newPacer(func(group []byte) error {
		_, err := w.Write(group)
		return err
	})}
}
