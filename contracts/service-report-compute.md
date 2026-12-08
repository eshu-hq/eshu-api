# Service report compose local compute (`eshu-hq/eshu-api#442`)

Boundary and parity contract for serving `POST /api/v0/service/report/compose`
(`cli_support` family) locally inside `eshu-api` behind
`ESHU_API_SERVICE_REPORT_COMPUTE` (dark/OFF by default, pinned on
`go/coreserve v0.9.0`).

## Routing and flag behavior

- **Flag OFF (default):** Any value other than `"1"` or `"true"`
  (trimmed, case-insensitive) routes `POST /api/v0/service/report/compose`
  through `serveLeafBTerminated` byte-for-byte via
  `api/wave_compute_terminal.go:leafbWaveTerminal`. Boot reads only
  `ESHU_API_SERVICE_REPORT_COMPUTE`, constructs no library mux, and builds
  no OTEL providers. `api/leafb_wave.go` and `api/leafb_terminate.go` stay
  untouched.
- **Flag ON (`1` or `true`):**
  - Boot enforces trimmed `ESHU_QUERY_PROFILE` in `{"", "production"}`;
    any other value refuses boot before touching OTEL or building the mux.
  - Empty `apiKey` logs one `ERROR` naming missing
    `"enforcement source (shared key)"`, leaves the library slot `nil`, and
    opens no OTEL providers or mux; external HTTP callers receive `401
    Unauthorized` from `leafbWaveGate` (`api/leafb_terminate.go`), while
    `library == nil -> local 503` (no `Retry-After`) is defense-in-depth for
    direct handler calls bypassing the gate.
  - With non-empty `apiKey`, boot reuses any earlier active compute lane's
    `otelsdk` providers (including `b.g2PureTel`) or builds lane-owned
    `otelsdk` providers (`otel_providers` drain closer, `GET /metrics` OTEL
    tail via `WithMetricsAppender`, global OTLP gRPC `TracerProvider` via
    `installGlobals()` when an OTLP endpoint is set, refusing non-`grpc`
    protocols, and `WithLibraryTracerProvider`), creates a dedicated
    `*http.ServeMux`, mounts `coreserve.MountServiceReportCompose(mux)` (0
    PostgreSQL connections, 0 Neo4j connections, 0 `internal/poolbudget/`
    grants), and attaches it via `WithServiceReportLibrary`.

## Request confinement and fail-closed guarantees

- **Credential gate (`leafbWaveGate`):**
  - Shared-key requests execute locally (`coreHits == 0`, proven statically
    via `AssertNoCorePath` in `api/zerocore_census_test.go` and
    `TestZeroCore_ServiceReportComposeLocal`, and dynamically via counting
    core).
  - Foreign credential classes (`scoped bearer`, `OIDC`, `eshu_session`,
    `__Host-eshu_session`) answer the local `401` at `leafbWaveGate`
    with zero core contact (post-P8 there is no relay leg;
    `leafbRelayExplicit` does not exist) without touching the library.
  - Keyless, non-Bearer, junk-cookie, and CSRF-only-cookie requests return
    `401` locally with zero core and zero library hits.
- **Path & method confinement:** `api/router.go` registers the frozen Leaf B
  patterns `POST /api/v0/service/report/compose` and
  `POST /api/v0/service/report/compose/` (`/api/v1/service/report/compose`
  arrives via `v1PrefixAliasMiddleware`). Inside
  `serveServiceReportComposeLocalAs`, exact method + path matching enforces
  `POST` and `/api/v0/service/report/compose` to match
  `coreserve.MountServiceReportCompose` (`http.ServeMux` pattern
  `"POST /api/v0/service/report/compose"`): trailing slash
  `/api/v0/service/report/compose/` and subtree probes
  (`/api/v0/service/report/compose/extra`) return standard `net/http` `404`
  locally without hitting the library or core. Other HTTP methods (`GET`,
  `HEAD`, `PUT`, `OPTIONS`, etc.) do not match the `POST` Leaf B pattern and
  fall through to the catch-all `/api/` dispatch, which answers the
  locally written 503 with zero core contact (post-P8 there is no
  generic core relay; never invoking the local library).
- **Nil library (unconfigured lane):** `s.serviceReport.library == nil`
  answers permanent local `503` (`backend_unavailable`, `outcomeLocal503`,
  empty `Retry-After`) — `api/service_report_compute.go:83-86`; with the
  flag OFF the route terminates via `serveLeafBTerminated` with the locally
  written 503. Behind `leafbWaveGate`, empty `apiKey` answers `401` before
  reaching the handler; `library == nil -> local 503` is defense-in-depth for
  direct calls.
- **Authorizer telemetry, bounded timeout & panic containment:**
  `api/service_report_compute.go` observes
  `eshu_api_authorizer_total{family="cli_support"}` (`allow`/`deny`) and
  measures `time.Since(start)` across local `404`, nil-library `503`, and
  bounded execution. `api/library_panic.go` wraps every local library
  invocation in a `30s` context (`Retry-After: 1` `503`
  `local_retryable_503` on deadline expiry before write), an
  `eshu-api.library.local` OTEL span carrying closed-table
  `eshu.library.route="/api/v0/service/report/compose"` (ended cleanly before
  `http.ErrAbortHandler` re-panic, with `sdktrace.WithoutPanicRecording()` on
  `otelsdk` providers so zero `"exception"` events or panic values appear on
  boundary or child spans),
  `eshu_api_library_panics_total{route="/api/v0/service/report/compose"}`,
  and one `ERROR` log line without panic value text.

## Shared-key identity-lookup carve-out and pre-live checks

- **Carve-out (`eshu-hq/eshu-api#69`):** `core-api` checks its scoped-token
  chain before comparing the shared key. Because
  `coreserve.MountServiceReportCompose` is storeless and performs no
  identity-store lookup and appends zero governance-audit rows, the same
  three behaviors as `#312`/`#445` differ by design and are excluded from
  parity claims:
  1. Identity store unavailable: core answers `503` + `DecisionUnavailable`
     audit row; local lane serves locally with no audit row.
  2. Other identity-store error: core answers `401` + denial audit row; local
     lane serves locally.
  3. Shared key also an issued scoped token (identity table, OIDC, or
     `ESHU_SCOPED_TOKENS_FILE`): core serves as that scoped principal; local
     lane serves as the shared principal (`coreserve.ContextWithSharedAuthContext`).
- **Pre-live-enablement checks:** before enabling live, record on `#442` / `#69`:
  owner acceptance of the carve-out; confirmation that target PostgreSQL
  primaries have applied migration `424+` (required for any
  `go/coreserve v0.9.0` rollout); a read-only check that the shared key's
  token hash is absent from the identity token table and the shared key value
  is absent from `ESHU_SCOPED_TOKENS_FILE`; whether operators alert on
  `DecisionUnavailable` rows or `eshu_dp_auth_identity_store_unavailable_total`
  for this traffic; and confirmation that `core-api` runs `ESHU_QUERY_PROFILE`
  unset/`"production"` with matching `ESHU_API_V0_SUNSET_DATE`.

## Parity and verification

- Differential tests (`api/service_report_compute_parity_test.go`) verify
  parity against `coreserve.MountServiceReportCompose` across:
  - `200 OK` (minimal `dossier` and full `dossier` + `truth` + `supply_chain` +
    `supply_chain_truth`, both `application/json` and
    `application/eshu.envelope+json`),
  - `400 Bad Request` via `querycontract.WriteErrorEnvelope` (empty body,
    malformed JSON, unknown field via `DisallowUnknownFields()`, trailing
    JSON token, missing `dossier`, empty `dossier`, both plain and envelope
    MIME — confirming `ResponseEnvelope{error:{code,message}}` parity; no `422`),
  - `413 Request Entity Too Large` via `querycontract.WriteErrorEnvelope`
    (`> 1 MiB` body, both plain and envelope MIME),
  - trailing-slash `404` exact byte and `Content-Type` parity,
  - `/api/v0/` Sunset + Deprecation headers vs `/api/v1/service/report/compose`
    rewrite, with zero core-origin HTTP calls.
- Boot tests (`cmd/eshu-api/service_report_boot_test.go`,
  `cmd/eshu-api/boot_lane_refusal_boot_test.go`) verify flag-OFF silence,
  `ESHU_QUERY_PROFILE` refusal, empty-`apiKey` handling, end-to-end HTTP,
  OTEL provider ownership/reuse, and mounter error cleanup.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
