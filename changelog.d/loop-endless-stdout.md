### Added

- mp2ts-loop `-m 0` writes endless laps to a file or stdout, paced by the output PCR as `-a` is;
  `-pace` sets whether `-o` output is paced

### Changed

- All tools end at once on a second interrupt (Ctrl-C), as when the first waits on a stuck output

### Fixed

- mp2ts-extract, mp2ts-loop, mp2ts-pidfilter and mp2ts-timeshift stop with an error instead of
  hanging when the reader of a named pipe given as output ends
