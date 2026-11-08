# Embedded payloads (build outputs — do not hand-edit)

This directory is filled by CI (or `make fetch-payloads`) and embedded into
the wheelhouse binary with `go:embed`. It holds, per supported firmware:

- the freeboot mks5lboot ONB-installer payload (Apple-byte-free),
- the bluewheel OSOS recipe + CFW_EXTRA,
- `golden.json` — device-tested output hashes for the fail-closed gate.

**Nothing here may contain Apple code or data.**
