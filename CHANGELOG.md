# Changelog

## Unreleased

- Native Snap7 features: asynchronous calls (`AsDBRead` and the other `As*` methods return an `AsyncJob` with
  `Done`, `Completed` and `Wait`; `SetAsCallback`), `Client.ExecTime`, and `DecodePgBlockInfo` (Snap7's
  `Cli_GetPgBlockInfo` layout).
- Server: Snap7's event set and queue (`SetEventsCallback`, `SetReadEventsCallback`, `PickEvent`, `ClearEvents`,
  `Event.Text`), event and log masks (`Mask`, `SetMask`), `LockArea`/`UnlockArea`, `SetRWAreaCallback` and
  `SetMaxClients`.
- Server: SZL 0x0000 now lists its IDs with the SZL header, and SZL 0x00A0 returns one diagnostic buffer entry, as
  native Snap7's client expects.
- Server: an uploaded block ends with Snap7's 56-byte footer, so Snap7's `Cli_GetPgBlockInfo` and `Cli_Download`
  accept it, and a downloaded block (header, MC7 code, footer) stores its MC7 code, so an upload downloads back.
  A download of plain bytes is stored as before.
- `Client.Upload` returns the block's MC7 code only, the size its header declares.
- `integration/snap7_compat.py` (in CI) runs native Snap7's client against the Go server and `s7-cli` against
  Snap7's server.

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
