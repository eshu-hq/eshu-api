# Surface Inventory local compute (`eshu-hq/eshu-api#312`)

Boundary and parity contract for serving `GET /api/v0/surface-inventory`
locally inside `eshu-api` behind `ESHU_API_SURFACE_INVENTORY_COMPUTE`
(dark/OFF by default).

## Routing and flag behavior

- **Flag OFF (default):** Any value other than `"1"` or `"true"`
  (trimmed, case-insensitive) routes `GET /api/v0/surface-inventory` through
  the existing `g2TerminatedHandler` byte-for-byte. Boot reads only the
  two storeless G2 flags, constructs no library mux, and builds no OTEL providers.
- **Flag ON (`1` or `true`):**
  - Boot enforces trimmed `ESHU_QUERY_PROFILE` in `{"", "production"}`;
    any other value refuses boot.
  - Empty `apiKey` logs one `ERROR` naming missing `"enforcement source (shared key)"`,
    leaves `surfaceInventoryLibrary` nil, and opens no OTEL providers or mux;
    external HTTP callers receive `401 Unauthorized` from `g2ReadGate`
    (`api/g2_terminate.go:146`), while `library == nil -> local 503`
    (no `Retry-After`) is defense-in-depth for direct handler calls bypassing
    the gate.
  - With non-empty `apiKey`, boot reuses any earlier active compute lane's
    `otelsdk` providers or builds lane-owned `otelsdk` providers
    (`otel_providers` drain closer, `GET /metrics` OTEL tail via
    `WithMetricsAppender`, global OTLP gRPC `TracerProvider` via
    `installGlobals()` when an OTLP endpoint is set, refusing non-`grpc`
    protocols, and `WithLibraryTracerProvider`), then constructs one shared
    `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`,
    `Getenv: func(string) string { return "" }`,
    `Profile: "production"`, `AuthEnforcementConfigured: true`,
    `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
    `GovernanceAudit: nil`, `Instruments: tel.instruments`).

## Request confinement and fail-closed guarantees

- **Credential gate (`g2ReadGate`):**
  - Shared-key requests execute locally (`coreHits == 0`, verified statically
    via `TestZeroCore_G2PureLocalHandlers` and dynamically via counting core).
  - Scoped bearers, OIDC JWTs, `eshu_session`, and `__Host-eshu_session`
    answer the local `401` at `g2ReadGate` with zero core contact
    (post-P8 there is no relay leg; `g2RelayExplicit` does not exist)
    without touching the local library.
  - Keyless requests, non-Bearer headers, and junk cookies return `401`
    locally (`coreHits == 0`, `libraryHits == 0`).
- **Path & method confinement:** `api/g2_wave.go` registers the method-qualified
  patterns `GET /api/v0/surface-inventory` and `GET /api/v0/surface-inventory/`
  (`/api/v1/surface-inventory` arrives via `v1PrefixAliasMiddleware`). Inside
  that handler, subtree probes (`/api/v0/surface-inventory/extra`) and `HEAD`
  (which Go's `GET` pattern matches) return `404` locally without invoking the
  library or core; trailing `/` is forwarded to `NewCoreServeMux`, which
  returns `404`. Other methods (`POST`, `PUT`, `OPTIONS`, etc.) do not match
  the `GET` G2 pattern and fall through to the catch-all `/api/`
  dispatch, which answers the locally written 503 with zero core
  contact (post-P8 there is no generic core relay; never invoking the
  local library).
- **Nil library (unconfigured lane):** `library == nil` answers
  permanent local `503` (`outcomeLocal503`, empty `Retry-After`) —
  `api/g2_compute.go:158-161`; with the flag OFF the route terminates
  via `serveG2TerminatedAs` with the locally written 503. Behind
  `g2ReadGate`, empty `apiKey` answers `401` before reaching the handler;
  `library == nil -> local 503` is defense-in-depth for direct calls.
- **Authorizer telemetry, bounded timeout & panic containment:**
  `api/g2_compute.go` observes `eshu_api_authorizer_total` (`allow`/`deny`)
  and measures `time.Since(start)` across local `404`, nil-library `503`, and
  bounded execution. `api/library_panic.go` wraps every local library
  invocation in a `30s` context (`Retry-After: 1` `503` `local_retryable_503`
  if expired before write), an `eshu-api.library.local` OTEL span carrying
  `eshu.library.route` (ended cleanly before `http.ErrAbortHandler` re-panic,
  with `sdktrace.WithoutPanicRecording()` on `otelsdk` providers so zero
  `"exception"` events or panic values appear on boundary or child spans),
  `eshu_api_library_panics_total`, and one structured `ERROR` log without panic text.

## Shared-key identity-lookup carve-out and pre-live checks

- **Carve-out (`eshu-hq/eshu-api#69`):** `core-api` checks its scoped-token
  chain before comparing the shared key (`Q/auth.go`). The storeless local mux
  has `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`, and
  `GovernanceAudit: nil`, so it performs no identity-store lookup and appends
  zero governance-audit rows. Three behaviors differ by design and are
  excluded from parity claims:
  1. Identity store unavailable: core answers `503` + `DecisionUnavailable`
     audit row; local lane serves locally with no audit row.
  2. Other identity-store error: core answers `401` + denial audit row; local
     lane serves locally.
  3. Shared key also an issued scoped token (identity table, OIDC, or
     `ESHU_SCOPED_TOKENS_FILE`): core serves as that scoped principal; local
     lane serves as the shared principal (`coreserve.ContextWithSharedAuthContext`).
- **Pre-live-enablement checks:** before enabling live, record on `#312` / `#69`:
  owner acceptance of the carve-out; a read-only check that the shared key's
  token hash is absent from the identity token table and the shared key value
  is absent from `ESHU_SCOPED_TOKENS_FILE`; whether operators alert on
  `DecisionUnavailable` rows or `eshu_dp_auth_identity_store_unavailable_total`
  for this traffic; and confirmation that `core-api` runs `ESHU_QUERY_PROFILE`
  unset/`"production"` with matching `ESHU_API_V0_SUNSET_DATE`.

## Parity and verification

- Differential tests (`api/g2_compute_parity_test.go`) verify parity
  against `coreserve.NewCoreServeMux` across defaults, `limit`/`offset`,
  invalid `limit`/`offset` (`400` plain JSON `WriteError`), `category` /
  `readiness` filters, `offset >= total`, both `Accept` MIME types
  (`application/json` and `application/eshu.envelope+json`), `truth.profile == "production"`,
  trailing-slash `404`, and `/api/v0/` Sunset vs `/api/v1/` rewrite.
- Boot carve-out characterization (`TestG2PureMuxDepsAndCarveOutCharacterization`)
  proves an erroring `ScopedTokenResolver` rejects the shared key with `401` on
  `coreLike` while the local mux answers `200` on both `#312` and `#445`.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
