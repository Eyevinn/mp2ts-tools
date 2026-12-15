# Contributing to mp2ts-tools

Contributions are welcome, as issues and as pull requests against the `main` branch.
Coding agents follow these conventions too, with the additions in [AGENTS.md](AGENTS.md).

## Submitting Issues

We use GitHub issues to track public bugs. If you are submitting a bug, please provide
as much info as possible to make it easier to reproduce the issue and update unit tests,
such as the command line, the output and, if you can share it, a short piece of the stream.

## Setting up

The tools need Go 1.27 or later. Build, test and lint with

    make build
    make test
    make check

`make build` puts the tools in `out/`, and `make check` runs
[golangci-lint](https://golangci-lint.run) and the changelog check. Run a single test with
`go test -run TestName ./internal`, and regenerate the golden files after an intended output change
with `go test ./internal -update`.

`-version` reports what Go embeds when it builds a package in a git checkout: the tag or a
pseudo-version (with `+dirty` for local changes) and the commit date, read by `internal.Version()`
(`buildinfo.go`). Build `./cmd/<tool>` as a package, as the Makefile does, not `main.go` as a file,
which gives `(devel)`.

Pre-commit hooks run `go fmt`, `golangci-lint`, the unit tests and the changelog check, and check
the commit message. Install [pre-commit](https://pre-commit.com) and run `pre-commit install` once
per clone, which installs both the pre-commit and the commit-msg hook.

## Contributing Code

We follow the [GitHub Flow](https://guides.github.com/introduction/flow/index.html) so all contributions happen through pull requests. We actively welcome your pull requests:

1. Fork the repo and create your branch from main.
2. If you've added code that should be tested, add tests.
3. If you've changed a tool's options or output, update [README.md](README.md).
4. Ensure the test suite passes.
5. For a change that users will notice, add a changelog entry file to [changelog.d](changelog.d/)
   instead of editing [CHANGELOG.md](CHANGELOG.md), as described in
   [changelog.d/README.md](changelog.d/README.md).
6. Issue that pull request!

When submitting code changes your submissions are understood to be under the same MIT License that covers the project. Feel free to contact Eyevinn Technology if that's a concern.

### Working with coding agents

Changes written with the help of a coding agent are welcome. Credit the agent as a co-author with a
`Co-Authored-By:` trailer in each commit it helped write, naming the agent and its model, for example
`Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. The person who opens the pull request is
its author, reviews what the agent wrote and answers questions about it.

## Commit messages

Commit messages follow the [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/#summary)
specification, which the commit-msg hook checks with [commitlint](https://commitlint.js.org) as
configured in [.commitlintrc.yaml](.commitlintrc.yaml). The type is one of `feat`, `fix`, `perf`,
`refactor`, `test`, `docs`, `ci`, `build`, `chore`, `style` and `revert`, in lower case, and the
subject does not end with a period. A breaking change, such as a new JSON format, has a `!` after the
type. Examples:

- `feat: shift SCTE-35 cue times in mp2ts-timeshift`
- `fix: read pic_timing SEI with mp4ff v0.65.0`
- `feat!: rewrite mp2ts-info on a new internal/ts layer`
- `docs: add gopher logo and social preview image`

The subject says what the commit does. The body says why: what was broken, how it was found and what
the change affects.

## Code structure

Each tool lives under `cmd/mp2ts-<name>/` and shares its logic in `internal/`.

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
every tool that opens its input with it reads captures. mp2ts-loop maps its input whole instead
(`readInput` in `loop.go`), and reads a capture's flow with `NewSource` into a TS in memory.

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
- `PrepareLoop()` / `Loop.WriteLaps()` (`loop.go`) — The mp2ts-loop pipeline: scan the mapped input (or the TS of a capture's flow) once into a `streamIndex` (`loop_scan.go`, with access points, picture numbering, field structure (field pictures, field order, pulldown), seam marking and audio frame headers in `loop_es.go`), choose the loop (`loop_plan.go`), build one lap from the window's own packets (`loop_segment.go`), and write laps with per-lap patching and audio and data PES moved across the seam with their pictures (`loop_lap.go`) to a writer or paced UDP (`loop_send.go`). Packet bytes are read and patched in place (`loop_packet.go`); no TS library is used there. MPEG-2 video is parsed from start codes (`mpeg2video.go`). SCTE-35 cues (`loop_scte35.go`, parsed with gots) are kept only if their whole break is inside the loop, and re-stamped per lap (`pts_adjustment`, event IDs, CRC_32). `cmd/mp2ts-loop/PLAN.md` has the design notes.

**One TS library is still used, beside `internal/ts`:**
- `gots/v2` — SCTE-35 section parsing only (`scte35`, in mp2ts-info and mp2ts-loop). Use
  `ts.CRC32` for section CRCs.

**Timestamp handling (`const.go`):**
- 90kHz timescale (`TimeScale = 90000`), 33-bit PTS wrap (`PtsWrap = 1 << 33`)
- `SignedPTSDiff()` / `UnsignedPTSDiff()` handle wraparound

### cmd/ — CLI tools

Tools: `mp2ts-info`, `mp2ts-nallister`, `mp2ts-pslister`, `mp2ts-extract`, `mp2ts-timeshift`,
`mp2ts-pidfilter`, `mp2ts-loop`.

A tool's `main.go` has a `run(args, stdout, stderr)` that tests call, with `main()` around it. It
makes an `internal.Command` with the tool's description and examples, adds its own flags (each tool
has its own small options, there is no shared options struct), opens the input with
`Command.Open` ("-" is stdin; a transport stream or a capture file), and calls the entry point of
the tool with an `internal.InterruptContext`, so that an interrupt ends the reading and what was
read is written.

`mp2ts-loop` has its own `main.go` layout, with scan/loop dispatch and outputs (file/stdout/UDP).

## Code conventions

### Reading and writing transport streams

Read transport streams with `internal/ts`. Every tool but mp2ts-loop is a `ts.Demuxer` with the
handlers of what it reads, and its entry point in `internal/` takes a `ts.Source`, so that it reads
captures too. No TS library is used, apart from gots for parsing SCTE-35 sections; compute section
CRCs with `ts.CRC32`. mp2ts-pidfilter and mp2ts-timeshift patch packets in place and keep the packet
count, so that the PCR timing and the bitrate stay as in the source, and mp2ts-loop builds each lap
from the source's own packets.

### Output

JSON goes through `WriteJSON` (`output.go`) with `encoding/json/v2`. Leave out a number or a boolean
with `omitzero`: in json v2, `omitempty` leaves out empty strings, slices, maps and null, but keeps
`0` and `false`. mp2ts-info and `mp2ts-loop -scan` read pictures and audio frames with the same
inspectors (`loop_es.go`), so check both when changing one of them.

### Tests

Golden file tests compare output with files in `internal/testdata/`: `internal/info_test.go`
(mp2ts-info, `golden_info_*.json` and `.txt`), `internal/list_test.go` (mp2ts-nallister and
mp2ts-pslister, `golden_nalus_*` and `golden_ps_*`) and `internal/loop_scan_test.go`
(`mp2ts-loop -scan` reports, `golden_scan_*.json`). `internal/ts` has unit tests with packets built
in `testutil_test.go`, and `internal/pcap` with captures built by `pcaptest`. The mp2ts-loop tests
(`loop_test.go`, `loop_unit_test.go`) build synthetic constant-rate streams with a small muxer in `loop_testutil_test.go`, which the mp2ts-info and listing
tests use too. Each tool's `main_test.go` runs its `run()`.

After an intended output change, regenerate the golden files with `go test ./internal -update` and
check the diff. Golden files are compared with `\r\n` turned into `\n`, so the tests pass on Windows.

### Specifications

Code that implements a rule of a specification, such as ISO/IEC 13818-1 (MPEG-2 systems), ITU-T H.264
and H.265, SCTE 35 or ETSI EN 300 468, says in a comment which clause or table it follows. Cite
clause and table numbers, and don't copy text from specifications that are not freely available.

### Comments and changelog

Code comments describe the current behaviour. What was broken before and why it changed belongs
in the commit message and the pull request description.

For each change that users will notice, add a file to [changelog.d](changelog.d/) instead of editing
[CHANGELOG.md](CHANGELOG.md), as described in [changelog.d/README.md](changelog.d/README.md). Keep
each entry to one or two lines that say what changed and name the affected tool. The entries
move into CHANGELOG.md when a version is released.

### Documentation

[README.md](README.md) has a section for each tool with its options and examples. Update it when you
change what a tool does or writes. The design notes of mp2ts-loop are in
[cmd/mp2ts-loop/PLAN.md](cmd/mp2ts-loop/PLAN.md).

## Releases

Maintainers prepare release vX.Y.Z in a pull request `docs: vX.Y.Z` that moves the changelog entries
into CHANGELOG.md, as described in [changelog.d/README.md](changelog.d/README.md). After the merge,
they tag the merge commit `vX.Y.Z` once `scripts/check-changelog.sh vX.Y.Z` passes, and publish a
GitHub release whose notes are the highlights followed by the changelog entries. Before 1.0, new
features and breaking changes give a minor version and fixes only a patch version. A tag is
permanent for Go modules, since the module proxy caches it, so never move or reuse one.

## Code of Conduct

## Our Pledge

In the interest of fostering an open and welcoming environment, we as contributors and maintainers pledge to making participation in our project and our community a harassment-free experience for everyone, regardless of age, body size, disability, ethnicity, gender identity and expression, level of experience, nationality, personal appearance, race, religion, or sexual identity and orientation.

## Our Standards

Examples of behavior that contributes to creating a positive environment include:

- Using welcoming and inclusive language
- Being respectful of differing viewpoints and experiences
- Gracefully accepting constructive criticism
- Focusing on what is best for the community
- Showing empathy towards other community members

Examples of unacceptable behavior by participants include:

- The use of sexualized language or imagery and unwelcome sexual attention or advances
- Trolling, insulting/derogatory comments, and personal or political attacks
- Public or private harassment
- Publishing others' private information, such as a physical or electronic address, without explicit permission
- Other conduct which could reasonably be considered inappropriate in a professional setting

## Our Responsibilities

Project maintainers are responsible for clarifying the standards of acceptable behavior and are expected to take appropriate and fair corrective action in response to any instances of unacceptable behavior.

Project maintainers have the right and responsibility to remove, edit, or reject comments, commits, code, wiki edits, issues, and other contributions that are not aligned to this Code of Conduct, or to ban temporarily or permanently any contributor for other behaviors that they deem inappropriate, threatening, offensive, or harmful.

## Scope

This Code of Conduct applies both within project spaces and in public spaces when an individual is representing the project or its community. Examples of representing a project or community include using an official project e-mail address, posting via an official social media account, or acting as an appointed representative at an online or offline event. Representation of a project may be further defined and clarified by project maintainers.

## Enforcement

Instances of abusive, harassing, or otherwise unacceptable behavior may be reported by contacting the project team. All complaints will be reviewed and investigated and will result in a response that is deemed necessary and appropriate to the circumstances. The project team is obligated to maintain confidentiality with regard to the reporter of an incident. Further details of specific enforcement policies may be posted separately.

Project maintainers who do not follow or enforce the Code of Conduct in good faith may face temporary or permanent repercussions as determined by other members of the project's leadership.

## Attribution

This Code of Conduct is adapted from the Contributor Covenant, version 1.4, available at http://contributor-covenant.org/version/1/4
