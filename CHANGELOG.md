# Changelog

## Unreleased

- `Tag.String` keeps the number of elements of a BOOL array. `DB1.DBX9.4:BOOL[6]` was written as
  `DB1.DBX9.4:BOOL`, which reads back as a single bit.

## v0.2.0 (2026-12-25)

- Reading is up to 3 times as fast on an S7-1200 or S7-1500, for reads that take several requests. The client sends up
  to 8 read requests before it waits for the first reply; the new `Options.MaxParallel` changes that, and the PLC
  grants at most its own number (an S7-1215C and an S7-1512SP: 3). It asks for a PDU length of 960 instead of 480,
  which halves the requests of a long read or write on an S7-1500. Writes still go one at a time.
- The client's timeout bounds a whole reply. Before, every byte or fragment that arrived restarted it, so a PLC that
  trickled its reply could hold a call for minutes.
- `Connect` and the other connect functions stop as soon as their context ends, also after TCP has connected; before,
  only the TCP connect did. The error matches the context's error with `errors.Is`.
- Connection and timeout errors wrap their cause, so `errors.Is(err, io.EOF)` or `syscall.ECONNREFUSED` works.
- `Write`, `WriteMulti` and `EncodeWriteRequest` refuse an unknown `WordLen` instead of panicking.
- `Partner.Receive` closes the connection when it times out in the middle of a message; before, the rest of that
  message was read as the next one.
- `AcceptPartner` no longer takes and drops the next partner that connects after its context ended.
- `OpenDCP` on Linux: a signal no longer ends a discovery early.
- Server: `Stop` no longer hangs when a client waits for an area locked with `LockArea`, a second `Start` is refused
  with `ErrStarted` instead of leaking the first listener, and a failed accept no longer ends the server.
- Breaking: `ReadForceTable` and `ForceEntry` are gone. SZL 0x0025 is not a force table: Siemens defines it as the
  assignment of process image partitions to OBs, with 4-byte records, and no S7 CPU reports forced bits through an
  SZL. `ReadProcessImagePartitions` (SZL 0x0025), `ReadOBProcessImagePartitions` (SZL 0x0225) and
  `ParseProcessImagePartitions` read it as python-snap7's `read_process_image_partitions` does, and return the
  CPU's refusal as an error (S7-1200 and S7-1500 CPUs refuse it).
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
