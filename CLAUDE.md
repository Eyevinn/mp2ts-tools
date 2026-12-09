# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Repository Overview

A collection of Go CLI tools for analyzing and manipulating MPEG-2 Transport Stream (TS) files. Each tool lives under `cmd/mp2ts-<name>/` and shares core logic from the `internal/` package.

## Build and Development Commands

```bash
# Build all tools (outputs to out/)
make build

# Run all tests
go test ./...

# Update golden files after intentional output changes
go test ./internal -update

# Lint (requires golangci-lint)
golangci-lint run

# Tidy dependencies
go mod tidy
```

Go 1.27 is required. New JSON output uses `encoding/json/v2` through `WriteJSON` (`output.go`).

`-version` reports what Go embeds when building a package in a git checkout: the tag or a pseudo-version (with `+dirty` for local changes) and the commit date, read by `internal.Version()` (`buildinfo.go`). Build `./cmd/<tool>` as a package (as the Makefile does), not `main.go` as a file, which gives `(devel)`.

## Architecture

### internal/ — All core logic

There is no `pkg/` directory. All shared code lives in `internal/`.

### internal/ts — Transport stream layer

`internal/ts` reads TS at the packet, section and PES level with no TS library: `Reader` (a
`Source` of packets from a byte stream, 188/192/204 bytes, with resync), packet field functions,
`SectionAssembler`, PAT/PMT/SDT parsing, descriptors (`Descriptor.Decode`), DVB text, stream
classification (`ElementaryStream.Class`) and PES headers. A `Demuxer` follows the PAT and PMTs and
calls the handlers added with `Handle`, each through the handler interfaces it has
(`PacketHandler`, `PATHandler`, `PMTHandler`, `SDTHandler`, `SectionHandler`, `PESHandler`), so a
tool is built from the handlers of what it reads. `Run` reads ahead until it has the PAT and PMTs, so
that the packets before them are handled too. All the analysis tools use this layer; the mp2ts-loop
engine still has its own packet helpers (`loop_packet.go`).

### internal/pcap — Capture files

`internal/pcap` reads pcap and pcapng files with no capture library (`file.go`), finds the UDP
datagrams in them (`udp.go`: Ethernet with VLAN tags, Linux cooked, loopback, raw IP; IPv4 and
IPv6), and gives the TS of one UDP flow as a `ts.Source` (`source.go`), with RTP headers left out
and `Packet.Arrival` set to the capture time of the datagram that holds the packet's last byte. The
payloads of the flow go through a `ts.Reader`, so datagrams need not hold whole TS packets. A
`Filter` chooses the flow by its destination; `Source.Capture()` gives the flows, RTP sequence
faults and inter-arrival times. `pcaptest` builds capture files for tests. `Command.Open`
(`cli.go`) tells a capture from a transport stream by its first bytes and has the `-flow` flag, so
every tool that opens its input with it reads captures. mp2ts-loop does not.

**Entry points, each a `ts.Demuxer` with the handlers of one tool:**
- `AnalyzeInfo()` (`info.go`) — mp2ts-info: the handlers `tableInfo`, `pidStats` (`info_pids.go`:
  packets, continuity, PCR, bitrates, PES arrival times), `esStats` (`info_es.go`, with video
  parameters in `info_video.go` and audio headers in `info_audio.go`) and `cueList`
  (`info_scte35.go`). It returns an `InfoReport`, written as JSON or as text (`info_text.go`).
  For a capture, `info_capture.go` adds the `capture` section and compares each PCR with its
  arrival time (`arrivalFit`: a least-squares line, with the extremes found from convex hulls).
- `ListVideo()` (`pictures.go`) — mp2ts-nallister and mp2ts-pslister, which differ in their
  `ListOptions`: `streamLister`, `videoLister` (pictures with NAL units, SEI and slice data;
  parameter sets through `paramSets` in `paramsets.go`, one tracker for H.264 and H.265) and
  `ancLister` (`smpte2038.go`). Records (`records.go`) go to a `RecordWriter` as JSON or as text.
- `ExtractES()` (`extract.go`) — mp2ts-extract: the PES payloads of one stream.

Pictures and audio frames are read with the mp2ts-loop inspectors in `loop_es.go`, and the video
summary of mp2ts-nallister is the `VideoInfo` of mp2ts-info, so the tools agree. `WriteJSON`
(`output.go`) writes all new JSON, and `Command` (`cli.go`) is the command line that the tools share.

**Other entry points:**
- `FilterPids()` (`pidfilter.go`) — mp2ts-pidfilter, a `ts.Demuxer` handler: the packets of
  dropped PIDs become null packets (or adaptation-field-only packets that keep a PCR), and PMT
  sections are rewritten in the packets that carried them, held until the section is complete,
  with null packets for what a shorter section no longer needs. Packet count and PCR positions
  never change; the PMT PID's continuity counters keep the source's pattern.
- `Timeshift()` (`timeshift.go`) — mp2ts-timeshift, a `ts.Demuxer` handler: PCR, OPCR, PTS and DTS
  moved in place with the `loop_packet.go` helpers, and SCTE-35 sections moved by their
  `pts_adjustment` (packets held until a section is complete, read with the loop's
  `sectionAssembler`, which keeps each byte's position).
- `PrepareLoop()` / `Loop.WriteLaps()` (`loop.go`) — The mp2ts-loop pipeline: scan the mapped input once into a `streamIndex` (`loop_scan.go`, with access points, picture numbering, field structure (field pictures, field order, pulldown), seam marking and audio frame headers in `loop_es.go`), choose the loop (`loop_plan.go`), build one lap from the window's own packets (`loop_segment.go`), and write laps with per-lap patching and audio and data PES moved across the seam with their pictures (`loop_lap.go`) to a writer or paced UDP (`loop_send.go`). Packet bytes are read and patched in place (`loop_packet.go`); no TS library is used there. MPEG-2 video is parsed from start codes (`mpeg2video.go`). SCTE-35 cues (`loop_scte35.go`, parsed with gots) are kept only if their whole break is inside the loop, and re-stamped per lap (`pts_adjustment`, event IDs, CRC_32). `cmd/mp2ts-loop/PLAN.md` has the design notes.

**One TS library is still used, beside `internal/ts`:**
- `gots/v2` — SCTE-35 section parsing only (`scte35`, in mp2ts-info and mp2ts-loop). Use
  `ts.CRC32` for section CRCs.

**Timestamp handling (`const.go`):**
- 90kHz timescale (`TimeScale = 90000`), 33-bit PTS wrap (`PtsWrap = 1 << 33`)
- `SignedPTSDiff()` / `UnsignedPTSDiff()` handle wraparound

### cmd/ — CLI tools

Tools: `mp2ts-info`, `mp2ts-nallister`, `mp2ts-pslister`, `mp2ts-extract`, `mp2ts-timeshift`, `mp2ts-pidfilter`, `mp2ts-loop`.

A tool's `main.go` has a `run(args, stdout, stderr)` that tests call, with `main()` around it. It
makes an `internal.Command` with the tool's description and examples, adds its own flags (each tool
has its own small options, there is no shared options struct), opens the input with
`Command.Open` ("-" is stdin; a transport stream or a capture file), and calls the entry point of
the tool with an `internal.InterruptContext`, so that an interrupt ends the reading and what was
read is written.

`mp2ts-loop` has its own `main.go` layout, with scan/loop dispatch and outputs (file/stdout/UDP).

### Testing

Golden file tests compare output with files in `internal/testdata/`: `internal/info_test.go`
(mp2ts-info, `golden_info_*.json` and `.txt`), `internal/list_test.go` (mp2ts-nallister and
mp2ts-pslister, `golden_nalus_*` and `golden_ps_*`) and `internal/loop_scan_test.go`
(`mp2ts-loop -scan` reports, `golden_scan_*.json`). `internal/ts` has unit tests with packets built
in `testutil_test.go`, and `internal/pcap` with captures built by `pcaptest`. The mp2ts-loop tests (`loop_test.go`, `loop_unit_test.go`) build synthetic
constant-rate streams with a small muxer in `loop_testutil_test.go`, which the mp2ts-info and listing
tests use too. Each tool's `main_test.go` runs its `run()`.

- Run `go test ./internal -update` to regenerate golden files after intentional output changes
- Golden files normalize `\r\n` to `\n` for cross-platform compatibility

## Conventions

- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/) (e.g., `feat:`, `fix:`, `docs:`, `chore:`)
- Manual [CHANGELOG.md](CHANGELOG.md) tracks releases
