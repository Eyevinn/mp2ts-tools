<img src="images/mp2ts-tools-logo.svg" alt="mp2ts-tools – MPEG-2 transport stream tools in Go" width="480">

![Test](https://github.com/Eyevinn/mp2ts-tools/workflows/Go/badge.svg)
[![golangci-lint](https://github.com/Eyevinn/mp2ts-tools/actions/workflows/golangci-lint.yml/badge.svg)](https://github.com/Eyevinn/mp2ts-tools/actions/workflows/golangci-lint.yml)
[![GoDoc](https://godoc.org/github.com/Eyevinn/mp2ts-tools?status.svg)](http://godoc.org/github.com/Eyevinn/mp2ts-tools)
[![license](https://img.shields.io/github/license/Eyevinn/mp2ts-tools.svg)](https://github.com/Eyevinn/mp2ts-tools/blob/master/LICENSE)

# mp2ts-tools - A collection of tools for MPEG-2 TS

MPEG-2 Transport Stream is a very wide spread format for transporting media.

This repo provides some tools to facilitate analysis and extraction of
data from MPEG-2 TS streams.

## Tools

### Input: transport streams and captures

`mp2ts-info`, `mp2ts-nallister`, `mp2ts-pslister`, `mp2ts-extract`, `mp2ts-pidfilter`,
`mp2ts-timeshift` and `mp2ts-loop` read a transport stream from a file or from stdin (`-`). They also read a network capture of a stream sent
over UDP, with or without RTP, as tcpdump and Wireshark write it: a pcap or pcapng file, which is
told by how it starts. No capture library is needed, and a capture can be piped in:

```sh
tcpdump -i eth0 -U -w - udp port 5000 | mp2ts-info -text -duration 10s -
```

A capture may hold several UDP flows. The first one that carries TS is read, and `-flow` chooses
another by where it is sent: `-flow 239.1.1.1:5000`, `-flow 239.1.1.1` or `-flow 5000`.
`mp2ts-info` lists the flows of a capture. Ethernet (with VLAN tags), Linux cooked, loopback and
raw IP captures are read, with IPv4 and IPv6. Datagrams that were sent as IP fragments are not put
together.

### mp2ts-info

`mp2ts-info` describes a transport stream from a file or stdin. It reads all of the input, or as
much as `-duration` says, and writes one JSON document, or a summary as text with `-text`:

- the transport stream: packet size (188, or 192 and 204 with a timecode or parity around each
  packet), duration and bitrate measured by the PCR, null packets, continuity and sync errors
- each program of the PAT: PMT and PCR PIDs, the service name and provider from the SDT, the PCR
  interval and discontinuities
- each stream: stream type, codec and language, its descriptors (teletext pages, subtitling,
  AC-3, registration and others, as hex when not known), bitrate, PES count, PTS range and how long
  before its decoding time a PES arrives
- video (H.264, H.265, MPEG-2): resolution, profile and level, chroma format and bit depth, frame
  rate, progressive or interlaced with field order, aspect ratio, colour, access points and GOP
  duration
- audio (AAC, MPEG audio, AC-3, E-AC-3): sample rate, channels, coded bitrate, frames per PES
- the other PIDs that carry packets, with what they are, and the SCTE 35 messages with their
  splice time including `pts_adjustment`
- warnings, as for PIDs that no table lists and PES that arrive after their decoding time
- for a capture: the flow that was read and the other flows, and by the capture times the bitrate
  and the time between datagrams; RTP payload type and the datagrams lost by the sequence numbers;
  and for each PCR how early and how late its packets arrive against a steady clock, and how much
  the PCR clock differs from the clock of the capture (for 10 s or more of PCRs)

A packet arrives with its datagram, so the time that a sender waits for a datagram to fill, up to
six packets with seven in a datagram, is part of how early and late the PCRs arrive.

Private streams are told apart by their descriptors: AC-3, E-AC-3, AC-4, DTS, teletext, DVB
subtitles, SMPTE ST 2038 and others.

**Options:**
- `-text` - Write a summary as text instead of JSON
- `-duration D` - Describe this much of the stream, as `10s`; an interrupt (Ctrl-C) also ends
  the reading and describes what was read
- `-scte35=false` - Leave out the list of SCTE 35 messages
- `-flow 239.1.1.1:5000` - For a capture, the UDP flow to read
- `-indent=false` - Write the JSON on one line

**Example:**
```sh
mp2ts-info -text video.ts
```

```
video.ts: 61742 packets of 188 bytes, 43.366 s, 2.14 Mbit/s, 0.0% null packets

program 1 "Service01" (FFmpeg): PMT PID 4096, PCR PID 256, PCR every 76.8 ms (at most 80.1)
  PID 256  video     avc       1.75 Mbit/s  720x576 High@4.0 4:2:0 8 bit, 25 fps interlaced top-first, DAR 16:9, GOP 987 ms (640 to 1000), 44 closed-gop
  PID 259  subtitle  teletext  74 kbit/s    page 888 fra subtitles for hearing impaired, page 889 fra subtitles, 1092 PES
  PID 260  audio     aac       135 kbit/s   24 kHz stereo, AAC LC, 4 frames/PES, fra
```

### mp2ts-nallister

`mp2ts-nallister` lists the pictures of the video streams, one record for each video PES packet:

- PTS, DTS when there is one, and the random access indicator (RAI)
- the picture type (I, P or B) from all the slices of the picture; a PES with two pictures, as
  the fields of a frame, has a letter for each, as `IP`
- the picture order count and QP of the first slice, and the size
- for H.264 and H.265 the NAL units, where NAL units of one type in a row, as the slices of a
  picture, are one entry with a count
- the names of the SEI messages, and what they say with `-sei` (PicTiming with clock timestamps)

MPEG-2 video pictures are listed with their type and temporal reference. A record for each stream
comes first, and a summary of each video stream last, with the frame rate, access points and GOP
duration as `mp2ts-info` gives them. Records are JSON, one a line, or text with `-text`. A value
that is not set is left out: `rai` when false, `dts` when the PES has none.

**Options:**
- `-text` - Write a line of text for each record instead of JSON
- `-max N` - Limit output to N pictures
- `-pid 256,512` - Only these video PIDs
- `-sei` - Print detailed SEI message information
- `-ps` - Print the parameter sets when they are new or change
- `-waitps` - Wait for parameter sets (SPS/PPS) before printing NAL units
- `-smpte2038` - Print SMPTE-2038 ancillary data details
- `-summary=false` - Leave out the summary

**Example:**
```sh
mp2ts-nallister -text -max 3 video.ts
```

```
256 stream video avc
257 stream audio aac und
256 pts=133500 dts=126000 type=I rai poc=0 qp=20 size=962 nalus=AUD_9,SEI_6[UserDataUnregistered],SPS_7,PPS_8,IDR_5
256 pts=144750 dts=129750 type=P poc=6 qp=23 size=44 nalus=AUD_9,NonIDR_1
256 pts=137250 dts=133500 type=B poc=2 qp=22 size=42 nalus=AUD_9,NonIDR_1
256 summary: 3 pictures, 1280x720 High@3.1 4:2:0 8 bit, 24 fps progressive, DAR 16:9, 1 closed-gop
```

### mp2ts-pslister

`mp2ts-pslister` lists the parameter sets (SPS, PPS, and VPS for HEVC) of the H.264 and H.265
streams, with their bytes as hex and their fields. A parameter set is printed when it is first seen
and again when it changes, so unchanged sets give no duplicate output. Useful for debugging video
codec configurations.

**Options:**
- `-details=false` - Only the bytes, not the fields
- `-text` - Write a line of text for each record instead of indented JSON
- `-max N` - Read only N pictures
- `-pid 256,512` - Only these video PIDs

**Example:**
```sh
mp2ts-pslister video.ts
```

### mp2ts-extract

`mp2ts-extract` extracts an elementary stream from a TS file: the payloads of the PES packets of
one PID. For H.264 and H.265 that is the Annex B byte stream. By default it waits for parameter
sets before starting extraction to ensure a clean, decodable stream.

**Features:**
- Any stream that is carried in PES: video, audio (as ADTS or AC-3 frames) and data
- Auto-selects first video PID or extract specific PID
- Waits for parameter sets by default: SPS and PPS for H.264 and H.265, a sequence header for
  MPEG-2 video
- Reports the PES packets and bytes extracted, and how many PES were damaged by lost packets

**Options:**
- `-output <file>` - Output file path (required, use `-` for stdout)
- `-pid N` - PID to extract (0 = auto-select first video PID)
- `-waitps` - Wait for parameter sets before extraction (default: true)

**Examples:**
```sh
# Extract first video stream to file
mp2ts-extract -output video.264 input.ts

# Extract specific PID
mp2ts-extract -pid 512 -output video.hevc input.ts

# Output to stdout
mp2ts-extract -output - input.ts > video.264
```

### mp2ts-pidfilter

`mp2ts-pidfilter` drops PIDs from a transport stream. The packets of a dropped PID become null
packets, and the PMTs that list it are rewritten without it, in programs of their own or in a
stream with many programs. Every packet keeps its place, so the output has the bitrate and PCR
timing of the input:

- a PMT that gets shorter is followed by null packets in the packets it no longer needs, and the
  continuity counters of the PMT PID keep the input's own pattern
- a packet of a dropped PID that carries a PCR keeps its adaptation field, with the PCR, and loses
  its payload, so a program whose PCR is on a dropped PID still has it

The PAT and the PMTs cannot be dropped. The streams of the programs and the number of packets
read, made null and rewritten are written as JSON.

**Options:**
- `-drop "256 257"` - PIDs to drop, split by space or comma (default none: the stream is copied)
- `-output <file>` - Output file path (required, use `-` for stdout; the JSON then goes to stderr)
- `-indent=false` - Write the JSON on one line

**Example:**
```sh
mp2ts-pidfilter -drop "257,1001" -output out.ts input.ts
```

### mp2ts-timeshift

`mp2ts-timeshift` shifts all PTS, DTS, PCR and OPCR values in a transport stream by an offset,
and the splice times of SCTE 35 cues with them. The main use is to make TS files whose timestamps
wrap around, for tests. A cue is moved by its `pts_adjustment`, which applies to all its splice
times, and gets a new CRC_32. Nothing else in the packets changes.

**Options:**
- `-offset N` - Timestamp offset in 90kHz units (can be negative)
- `-output <file>` - Output file path (default: `-` for stdout)

**Examples:**
```sh
# Shift by 2^33 to cause wrap-around
mp2ts-timeshift -offset 8589934592 -output output.ts input.ts

# Shift back by 100 seconds
mp2ts-timeshift -offset -9000000 input.ts > output.ts
```

### mp2ts-loop

`mp2ts-loop` makes a perfect endless loop of a single-program transport stream, for test
sources that run for hours: a decoder or a TR 101 290 analyser should not be able to tell
the seam from the rest of the stream. It does no remux. A lap is the source's own packets
from one video access point to a later one, and only the fields that must change are
patched.

The loop starts and ends at video access points of the cleanest class there are two of:
an IDR (or an MPEG-2 I picture with a sequence header in a closed GOP), an HEVC CRA or
open MPEG-2 GOP, or an AVC/HEVC recovery point. Among all pairs it prefers a loop that
keeps the picture numbering at a recovery point, a DTS that steps across the seam as
elsewhere, fields that keep alternating across the seam, a whole number of frame periods
(an even frame count at 59.94 fps, a multiple of four at 23.976), audio from the loop
start, a seam that needs no change of output rate, and then the longest loop. Content whose timestamps do not fit together (a DTS that counts
pictures, a PCR that does not keep time with the video) is refused with the numbers that
show why.

Each lap continues the continuity counters in the source's own pattern and advances PCR
and PES timestamps by the loop duration. A constant-rate stream gets an exactly linear PCR,
with null packets added or removed just before the seam; a variable-rate stream keeps its
source timing. Null packets at the seam carry extra PCRs so the PCR stays within 40 ms.
Every stream loops the same PTS interval as the video: the loop's duration from the earliest
PTS of its pictures, which comes before the first access point's when pictures decoded after it
are shown first. Audio packets move across the seam, so each lap plays the audio of its video,
up to a frame later and never earlier, without drift; the first and last audio PES of a lap are
cut on frame boundaries (AAC ADTS, MPEG audio, AC-3, E-AC-3), and other audio (LATM, S302M, AC-4)
on PES boundaries. No lap ends inside an audio PES that a lost packet has damaged. The PES of
data streams, such as SMPTE ST 2038 ANC, teletext or subtitles,
move across the seam whole with the picture their PTS is nearest, so each picture keeps its own
ANC even when the encoder sends it frames ahead. A file that lacks a stream's audio or data at
an end of the loop, as one trimmed to it, leaves that gap in every lap, with a warning, rather
than playing what belongs to other pictures; trim a file from the first packet of any stream that
belongs to the loop's first picture. An open-GOP or recovery-point loop point is marked as an
edit (HEVC CRA becomes BLA, MPEG-2 gets `broken_link`, a recovery point SEI gets
`broken_link_flag`).
SCTE-35 cues are kept only when the whole break, from CUE-OUT to CUE-IN (or CUE-OUT plus
its duration), lies inside the loop; a cue sent ahead of the loop for such a break is moved
to the start. Every lap re-sends the kept cues with `pts_adjustment` advanced and new event
IDs. A data stream whose PES have no PTS, an unreadable header or a PTS that goes back, and
other PIDs (sections, a second video), keep their packets where the source sends them, with
their timestamps advanced, and so break at the seam.

Interlaced video is read for how its pictures are shown: field pictures (MPEG-2 field
pictures, H.264 PAFF, H.265 field coding) are paired into frames, and a loop never starts
or ends on a second field; the field order of frames (MPEG-2 `top_field_first`, H.264/H.265
`pic_struct`) and pulldown (`repeat_first_field`, `pic_struct` 5-8) must match at both
ends, so a 3:2 pulldown loop holds whole cadence cycles. The frame rate is the rate frames
are shown at: 25 for 1080i25 coded as fields, 29.97 for film with 3:2 pulldown. When both
fields of the loop's first frame are H.265 CRA, both become BLA.

The scan reports the source's continuity errors, corrupt packets (replaced by null
packets), and PES that do not start at a TS packet (refused for video and audio). When the
PAT lists several programs, only the first is looped. An ISDB-T BTS (204-byte packets) is
refused. The input is read whole (`-` reads stdin, and a named pipe works too), so a capture that
is piped in must end before the loop starts; a capture is looped as the TS of the flow that is
read (see [Input](#input-transport-streams-and-captures)), which `-scan` reports as `flow`. The
output can be written to a file or stdout, or sent over UDP (unicast or multicast). UDP output is
paced by the output PCR, and so is endless file or stdout output, as a live source; a bounded run
is written as fast as it is read, unless `-pace` is given. An interrupt (Ctrl-C) ends paced output
at once and other output at the end of the lap; a second interrupt ends it at once. The design is
described in
[cmd/mp2ts-loop/PLAN.md](cmd/mp2ts-loop/PLAN.md).

**Options:**
- `-scan` - Print the analysis and chosen loop as JSON and exit
- `-o <file>` - Output file, `-` for stdout
- `-a <host:port>` - Output UDP address (unicast or multicast), paced by the output PCR
- `-ttl N` - Multicast TTL for `-a` (default 1)
- `-m N` - Number of laps, `0` for endless (default: 1 for file output only, endless with `-a`)
- `-pace` - Pace `-o` output by the output PCR, as `-a` is (default: when endless; `-pace=false`
  writes an endless run as fast as it is read)
- `-d N` - Longest loop to consider, in ms (`0` = no limit)
- `-flow 239.1.1.1:5000` - For a capture, the UDP flow to read
- `-fps R` - Frame rate when it cannot be detected, e.g. `25`, `29.97`, or `num/den`; for
  field pictures the frame or field rate, for pulldown the shown or the film rate
- `-write-prepared <file>` - Also write one lap to a file (debug)
- `-indent` - Indent the `-scan` JSON output
- `-q` - No report on stderr

**Examples:**
```sh
# The analysis and chosen loop as JSON
mp2ts-loop -scan input.ts

# Three laps to a file
mp2ts-loop -m 3 -o out.ts input.ts

# Endless, to stdout, paced by the output PCR
mp2ts-loop -m 0 -o - input.ts | srt-live-transmit file://con srt://:9000

# Endless, to multicast UDP
mp2ts-loop -a 239.0.0.1:1234 input.ts

# Endless, to multicast UDP, from the stream in a network capture
mp2ts-loop -a 239.0.0.1:1234 capture.pcap
```

## How to run

You can download and install any tool directly using

```sh
> go install github.com/Eyevinn/mp2ts-tools/cmd/mp2ts-info@latest
```

If you have the source code you should be able to run a tool like

```sh
> cd cmd/mp2ts-info
> go mod tidy
> go run . -h
```

Alternatively, you can use the Makefile to build the tools
or make a coverage check. The `-version` option reports the version Go
embeds from the Git tag and commit (also for `go install`).

## Contributing and changes

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to contribute. This project aims to follow Semantic
Versioning and [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).

See [CHANGELOG.md](CHANGELOG.md) for a list of changes. Changes since the latest release are listed in
[changelog.d](changelog.d/), one file per change, and move into CHANGELOG.md when the next version
is released.

## License

MIT, see [LICENSE](LICENSE).

The gopher in the logo is adapted from the Go gopher, created by
[Renée French](https://reneefrench.blogspot.com/) and licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

## Support

Join our [community on Slack](http://slack.streamingtech.se) where you can post any questions regarding any of our open source projects. Eyevinn's consulting business can also offer you:

* Further development of this component
* Customization and integration of this component into your platform
* Support and maintenance agreement

Contact [sales@eyevinn.se](mailto:sales@eyevinn.se) if you are interested.

## About Eyevinn Technology

[Eyevinn Technology](https://www.eyevinntechnology.se) is an independent consultant firm specialized in video and streaming. Independent in a way that we are not commercially tied to any platform or technology vendor. As our way to innovate and push the industry forward we develop proof-of-concepts and tools. The things we learn and the code we write we share with the industry in [blogs](https://dev.to/video) and by open sourcing the code we have written.

Want to know more about Eyevinn and how it is to work here. Contact us at <work@eyevinn.se>!
