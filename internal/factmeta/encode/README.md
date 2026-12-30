# Encode

## Purpose

`encode` holds the payload-encoding helpers shared by nested fact families:
`IntPtr`/`StringPtr`/`BoolPtr`/`StringValue`/`StringPtrFromMap`/
`IntPtrFromMap`/`JSONShapeMap` used to build optional-field payloads and
normalize them for storage comparison. Deterministic stable-ID derivation
lives in `github.com/eshu-hq/eshu-sdk/factschema/identity.StableID`.

It is a new package (not a simple move) created specifically to break an
import cycle: `go/internal/facts` imports its nested families (its `schemaVersionFamilies` table references `cloud` directly; its semantic and documentation encoders reference the `docs` package), so a
nested family cannot import the facts root back to reach a shared helper.
`encode` depends on neither, so both sides import it.

## Ownership boundary

Owns the payload pointer and decode helpers. Does not own stable-ID
derivation (`eshu-sdk/factschema/identity`), fact-kind vocabulary, schema
versions, or any encoder's field mapping — those stay in `eshu-sdk` or each
owning family (`docs/encode.go`).

## Exported surface

- `IntPtr`, `StringPtr`, `BoolPtr` — zero-value-to-nil pointer helpers for
  optional payload fields
- `StringValue`, `StringPtrFromMap`, `IntPtrFromMap` — permissive decode
  helpers that read a `map[string]any` payload back
- `JSONShapeMap` — normalizes an encoder's payload map into the shape a
  JSON round-trip produces, so an in-process payload and a payload read
  back from storage compare equal

There is deliberately no exported two-value `(payload, err)` form. Each
owning package keeps its own four-line unexported `jsonShapePayload` adapter
(`docs/encode.go` and `semantic/encode.go`) so the error an
encoder returns is returned by same-package code and keeps its original
text — routing it back out through this package would make every encoder
return an unwrapped error from an external package, which `wrapcheck`
rejects, and wrapping it would change the message every existing caller
sees.

See `doc.go` for the full godoc contract.

## Dependencies

Go standard library only (`reflect`). No internal package imports —
this is deliberate; see Purpose above.

## Depended on by

- `internal/factmeta/docs/encode.go` — calls `encode.StringPtr`,
  `encode.BoolPtr`, `encode.StringValue`, `encode.StringPtrFromMap`,
  `encode.IntPtrFromMap`, and `encode.JSONShapeMap` to build its payloads.

## Telemetry

None. Encoding and hashing run inline with the caller's request and carry
no instrumentation of their own.

## Gotchas / invariants

- `IntPtr`/`StringPtr`/`BoolPtr` treat the zero value as absence. A real
  zero, empty string, or false claim an encoder needs to represent as
  "observed and false/zero" (not "unobserved") must not go through these
  helpers.
- `IntPtrFromMap` rejects a non-integral `float64` (returns `nil`) rather
  than truncating it, so a fractional value read back from JSON never
  silently becomes a wrong line or page number.

## Related docs

- `docs/public/reference/fact-schema-versioning.md`
