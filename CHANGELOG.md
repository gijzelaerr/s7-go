# Changelog

## Unreleased

## v0.1.0 (2026-12-21)

First release: a pure-Go port of python-snap7.

- `Client`: area, multi-variable and chunked reads and writes, SZL and the typed SZL records, clock, block
  lists and information, upload, download and deletion, CPU control, routed connections and session
  passwords; typed DB access (`DBReadInt`, `DBWriteReal`, `DBReadString` and the rest of python-snap7's
  `db_read_*`/`db_write_*`), process-image forcing (`ForceBit`, `CancelForce`) and `ReadForceTable`.
- Package `tag`: tag addresses in PLC4X and nodeS7 syntax, tag values, DB specifications; `ReadTag`, `WriteTag`
  and `ReadTags` with python-snap7's read optimizer.
- LOGO! (`ConnectLogo`), Partner (BSEND/BRCV, USEND), S7-200 over PPI and PROFINET DCP discovery.
- Package `server`: python-snap7's server emulator.
- `s7-cli`, the command-line tool of s7-lean's CLI contract, and `s7-decode-oracle`, which passes all 56 kinds of
  the s7-lean conformance corpus.
