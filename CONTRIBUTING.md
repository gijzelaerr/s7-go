# Contributing

## Checks

```console
gofmt -l .                 # must print nothing
go vet ./...
go test ./...
go test . -run '^$' -fuzz FuzzDecoders -fuzztime 30s
```

## The conformance corpus

`cmd/s7-decode-oracle` answers the oracle protocol of
[s7-lean](https://github.com/gijzelaerr/s7-lean)'s `conformance/v1/decode.json`.
`CORPUS_PIN` is the s7-lean commit CI checks against and `CORPUS_KINDS` the kinds this
port implements so far:

```console
git clone https://github.com/gijzelaerr/s7-lean .corpus
git -C .corpus checkout "$(cat CORPUS_PIN)"
go build -o s7-decode-oracle ./cmd/s7-decode-oracle
python .corpus/integration/conformance.py check-oracle --kinds "$(cat CORPUS_KINDS)" ./s7-decode-oracle
```

## The emulator

`integration/run.py` starts python-snap7's server emulator on a free port and runs the
`TestEmulator*` tests against it. CI installs python-snap7 at the commit in `SNAP7_PIN`:

```console
python -m pip install "python-snap7 @ git+https://github.com/gijzelaerr/python-snap7@$(cat SNAP7_PIN)"
python integration/run.py
```

## Stress test

`integration/stress.py` puts the client behind a proxy that delays, drops, repeats and damages the replies of the
python-snap7 emulator, and checks that it never hangs, crashes or returns data of the wrong size, and that it recovers
(CI runs it once a week, not on pull requests):

```console
go build -race -o bin/stress ./internal/stress
python integration/stress.py -- bin/stress
```

## Native Snap7

`integration/snap7_compat.py` (Linux and macOS, needs a C++ compiler and git) clones
[Snap7](https://github.com/davenardella/snap7) at a pinned revision, builds it with the harness in
`integration/native_snap7/`, and runs Snap7's client against the Go server and `s7-cli` against Snap7's server.
Every check must pass; CI runs it on Linux.

```console
python integration/snap7_compat.py
```

## Behaviour

python-snap7 is the behavioural reference and s7-lean's Lean model the reference for the
codecs. Treat every byte from the network as untrusted: decoders return an error, never
panic, and never read past their input.

## Releases

Rename the `Unreleased` section of `CHANGELOG.md` to `vX.Y.Z (date)`, merge, and push the tag `vX.Y.Z`. The
`Release` workflow runs the tests, builds `s7-cli` for Linux, macOS and Windows on amd64 and arm64, and
publishes a GitHub release with the binaries, `SHA256SUMS` and that changelog section as notes. The Go module
proxy picks the tag up by itself.
