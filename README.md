# s7-go

[![Go Reference](https://pkg.go.dev/badge/github.com/gijzelaerr/s7-go.svg)](https://pkg.go.dev/github.com/gijzelaerr/s7-go)
[![CI](https://github.com/gijzelaerr/s7-go/actions/workflows/ci.yml/badge.svg)](https://github.com/gijzelaerr/s7-go/actions/workflows/ci.yml)

A pure-Go client for the classic Siemens S7 protocol: S7-300 and S7-400 PLCs, and PUT/GET
access on S7-1200 and S7-1500. It is a port of
[python-snap7](https://github.com/gijzelaerr/python-snap7), with no cgo and no dependencies
outside the standard library. Its codecs are checked against the conformance corpus of
[s7-lean](https://github.com/gijzelaerr/s7-lean).

> [!WARNING]
> This is an unofficial implementation, not a Siemens product. It has been tested against the python-snap7
> emulator and, for reads only, against real S7-1200 and S7-1500 CPUs with PUT/GET enabled. Use it only with
> an isolated, non-safety-critical controller.

## Install

```console
go get github.com/gijzelaerr/s7-go
go install github.com/gijzelaerr/s7-go/cmd/s7-cli@latest   # the command-line tool
```

## Quick start

```go
client, err := s7.Connect(ctx, "192.168.0.1", 0, 1, nil) // rack 0, slot 1
if err != nil {
	return err
}
defer client.Close()

data, err := client.DBRead(1, 0, 4)          // four bytes of DB1
err = client.DBWrite(1, 0, []byte{1, 2, 3, 4})
state, err := client.ReadSZL(0x0424, 0)      // a system status list

n, err := client.DBReadInt(1, 4)                  // typed DB access, as python-snap7's db_read_int
speed, err := client.ReadTagString("DB1:10:REAL") // typed values by address
t, err := tag.Parse("DB1.DBX0.3:BOOL")            // PLC4X or nodeS7 syntax
err = client.WriteTag(t, true)
```

The `server` package is an S7 server emulator for tests without a PLC:

```go
srv := server.New()
srv.RegisterArea(server.AreaDB, 1, make([]byte, 100))
addr, err := srv.Start("127.0.0.1:0")
defer srv.Stop()
```

LOGO! (`ConnectLogo`), Partner (BSEND/BRCV and USEND), S7-200 over PPI and PROFINET DCP
discovery are covered too; see the package documentation.

Native Snap7's extras are there as well: asynchronous calls (`client.AsDBRead(...)` returns a job to `Wait` on),
`client.ExecTime()`, offline block parsing (`s7.DecodePgBlockInfo`), and server events, masks, area locks,
a read/write area callback and a client limit.

`s7-cli` follows the command-line contract of s7-lean (`docs/CLI.md`): it is read-only unless
`--allow-write` is given.

```console
s7-cli --host 192.168.0.1 --slot 1 read db 1 0 --as i16
s7-cli --host 192.168.0.1 --slot 1 info
```

## Documentation

- [Package documentation](https://pkg.go.dev/github.com/gijzelaerr/s7-go)
- [Contributing](CONTRIBUTING.md): tests, the emulator and the conformance corpus
- [Changelog](CHANGELOG.md)

## Feedback

Tried it on a real PLC? [Tell us how it went](https://github.com/gijzelaerr/s7-go/issues/new?template=plc-report.yml),
also when everything worked: it shows which CPUs and firmware versions the library works with. For anything that
fails, open a [bug report](https://github.com/gijzelaerr/s7-go/issues/new?template=bug.yml).

## Related projects

This project is one of a family of open-source Siemens S7 libraries and tools:

**Classic S7 (S7-300/400, and PUT/GET on S7-1200/1500)**

- [python-snap7](https://github.com/gijzelaerr/python-snap7): Python client, server emulator and tools (`pip install python-snap7`).
- [s7-lean](https://github.com/gijzelaerr/s7-lean): Lean 4 implementation with machine-checked codec properties; its conformance corpus checks the other implementations.
- [s7-c](https://github.com/gijzelaerr/s7-c): C11 client, server and tools with a header-only C++17 wrapper.
- [s7-rust](https://github.com/gijzelaerr/s7-rust): Rust client, server and tools.
- [s7-java](https://github.com/gijzelaerr/s7-java): Java client, server and tools.
- [s7-dotnet](https://github.com/gijzelaerr/s7-dotnet): C# client, server and tools for .NET.
- [s7-node](https://github.com/gijzelaerr/s7-node): TypeScript client, server and tools for Node.js.

**S7CommPlus (S7-1200/1500)**

- [s7commplus-python](https://github.com/gijzelaerr/s7commplus-python): Python client and server emulator (`pip install s7commplus`); the behavioural reference for the other implementations.
- [s7commplus-lean](https://github.com/gijzelaerr/s7commplus-lean): Lean 4 implementation with machine-checked codec properties; its conformance corpus checks the other implementations.
- [s7commplus-c](https://github.com/gijzelaerr/s7commplus-c): C11 client with a header-only C++17 wrapper.
- [s7commplus-go](https://github.com/gijzelaerr/s7commplus-go): Go client.
- [s7commplus-rust](https://github.com/gijzelaerr/s7commplus-rust): Rust client.
- [s7commplus-java](https://github.com/gijzelaerr/s7commplus-java): Java client.
- [s7commplus-dotnet](https://github.com/gijzelaerr/s7commplus-dotnet): C# client for .NET.
- [s7commplus-node](https://github.com/gijzelaerr/s7commplus-node): TypeScript client for Node.js.

**Applications, research and test material**

- [ha-s7](https://github.com/gijzelaerr/ha-s7): Home Assistant integration built on python-snap7 and s7commplus-python.
- [s7-ground-truth](https://github.com/gijzelaerr/s7-ground-truth): TIA Portal test project with expected values, for checking S7 client libraries against real PLCs.
- [s7commplus-research](https://github.com/gijzelaerr/s7commplus-research): Research behind the V1 SessionKey implementation of s7commplus-python.

## License

MIT; see [LICENSE](LICENSE).
