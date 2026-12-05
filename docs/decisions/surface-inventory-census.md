# Surface Inventory local compute census (`eshu-hq/eshu-api#312`)

Boundary proof and deployment census for flipping
`GET /api/v0/surface-inventory` (`g2SurfaceInventoryPath`) to local
storeless execution in `eshu-api` behind
`ESHU_API_SURFACE_INVENTORY_COMPUTE` (default OFF).

## 1. Upstream inventory and store usage (P0 storeless)

- **Upstream route handler:** `SurfaceInventoryHandler`
  (`internal/query/surface_inventory.go` in `github.com/eshu-hq/eshu/go`,
  mounted inside `BuildCoreRouter` in `internal/query/serve_router.go`).
- **Stores touched:** **None.** Zero Postgres queries (`DB: nil`),
  zero Neo4j/NornicDB queries (`Graph: nil`), zero Redis/cache clients,
  and zero external RPCs. The handler evaluates a compiled/embedded
  catalog inventory in memory.
- **Poolbudget impact:** Zero connections (`cmd/eshu-api/g2_pure_boot.go`
  opens no pool and adds no `poolbudget` entry).
- **Pinned library compatibility:** Already mounted by
  `coreserve.NewCoreServeMux` at pinned `go/coreserve v0.8.2`.

## 2. HTTP contract & differential parity details

- **Exact path and method confinement:** `api/g2_wave.go` registers
  `GET /api/v0/surface-inventory` and `GET /api/v0/surface-inventory/`
  (`v1PrefixAliasMiddleware` rewrites `GET /api/v1/surface-inventory` onto
  `/api/v0/surface-inventory` without adding `Sunset`/`Deprecation` headers).
  Trailing `/` passes into `coreserve.NewCoreServeMux`, which answers its
  native `404 page not found`. Inside the local handler, subtree probes
  (`/api/v0/surface-inventory/extra`) and `HEAD` (matched by Go's `GET`
  pattern) answer `http.NotFound` in `api/g2_compute.go` without hitting the
  library or core. Other methods (`POST`, `PUT`, `OPTIONS`, etc.) do not match
  the `GET` G2 pattern and keep the generic `/api/` core relay (same as
  flag-OFF, without touching the local library).
- **Parameters and validation (`400` plain JSON):**
  - Query parameters: `category`, `readiness`, `limit` (default `200`,
    range `1..1000`), `offset` (default `0`, `>= 0`).
  - Invalid `limit` (`<= 0`, `> 1000`, non-integer) or `offset` (`< 0`,
    non-integer) returns `400 Bad Request` via `querycontract.WriteError`,
    which always renders plain `application/json` (never
    `application/eshu.envelope+json`, even when `Accept: application/eshu.envelope+json`).
- **200 response negotiation and profile:**
  - `querycontract.WriteSuccess` honors `Accept: application/eshu.envelope+json`
    (`api.EnvelopeMIME`) vs `application/json`.
  - Under `Profile: coreserve.QueryProfile("production")`, envelope responses
    report `truth.profile == "production"` and `truth.freshness.state == "fresh"`.

## 3. Auth boundary and carve-out

- `g2ReadGate` (`api/g2_terminate.go`) keeps foreign credentials (`scoped bearer`,
  `OIDC`, `eshu_session`, `__Host-eshu_session`) relaying explicitly to core
  with `libraryHits == 0`, and rejects keyless, non-Bearer, or junk-cookie
  requests locally with `401` (`coreHits == 0`, `libraryHits == 0`).
- Only shared-key callers enter `serveSurfaceInventoryLocal`. `g2PureMuxDeps`
  sets `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
  `GovernanceAudit: nil`, `APIKey: apiKey`, `AuthEnforcementConfigured: true`,
  and injects `coreserve.ContextWithSharedAuthContext` before dispatching.
- **Shared-key identity lookup (carve-out, `eshu-hq/eshu-api#69`):** `core-api`
  runs its scoped-token chain before the shared-key compare, so a shared-key
  request to core performs a PostgreSQL identity-token lookup (`Q/auth.go`).
  The storeless local lane judges only the shared key and performs no identity
  lookup. Three behaviors therefore differ by design:
  1. While core's identity store is unavailable, core answers `503` and appends
     a `DecisionUnavailable` governance-audit row, whereas the local lane serves
     locally and appends no row.
  2. On any other identity-store error, core answers `401` and appends a denial
     governance-audit row, whereas the local lane serves locally.
  3. If the shared key's value is also an issued scoped token (identity table,
     OIDC, or `ESHU_SCOPED_TOKENS_FILE` registry), core serves the request as
     that scoped principal, whereas the local lane serves it as the shared
     principal (`coreserve.ContextWithSharedAuthContext`).
  - Parity claims for `#312` exclude these three cases. The local lane appends
    zero governance-audit rows in any case (`GovernanceAudit: nil`).
  - Characterization proof: `TestG2PureMuxDepsAndCarveOutCharacterization` in
    `cmd/eshu-api/g2_pure_boot_test.go` verifies both routes (`#312` and `#445`),
    including an erroring `ScopedTokenResolver` returning `401` on `coreLike` vs
    `200` locally (`querycontract.ErrIdentityStoreUnavailable` is not exported by
    `coreserve@v0.8.2`, so the `503` branch is cited at `Q/auth.go`).
- **Pre-live-enablement checks (mirroring `#69`):** before enabling
  `ESHU_API_SURFACE_INVENTORY_COMPUTE` live, record on `#312` / `#69`:
  1. Owner acceptance of the shared-key identity-lookup carve-out.
  2. A read-only check that the shared key's token hash is absent from the
     identity token table and the shared key value is absent from
     `ESHU_SCOPED_TOKENS_FILE` on the target deployment.
  3. Whether operators alert on `DecisionUnavailable` rows or
     `eshu_dp_auth_identity_store_unavailable_total` for surface-inventory
     traffic.
  4. Confirmation that `core-api` runs `ESHU_QUERY_PROFILE` unset or
     `"production"` and matches `ESHU_API_V0_SUNSET_DATE`.

## 4. Failure modes, bounded execution, and rollback

- **Flags OFF (default):** Byte-identical to baseline `g2TerminatedHandler`;
  boot reads only the two compute flags, builds no mux, and opens no OTEL
  providers.
- **Invalid `ESHU_QUERY_PROFILE`:** Boot refuses if trimmed
  `ESHU_QUERY_PROFILE` is neither `""` nor `"production"`.
- **Empty `apiKey` with flag ON:** Boot logs one `ERROR` naming missing
  `"enforcement source (shared key)"`, leaves both library slots `nil`, and
  builds no OTEL providers or mux. External HTTP callers receive `401
  Unauthorized` from `g2ReadGate` (`api/g2_terminate.go:146`) before any
  terminal runs (`TestG2PureBootPerEnabledLaneAndFullBuild`), while
  `library == nil -> local 503` (`outcomeLocal503`, empty `Retry-After`) is
  defense-in-depth for direct handler calls bypassing the gate
  (`TestG2PureBootEmptyAPIKeyLeavesLibrariesNil`, `TestG2PureLocalFailClosed503And403Branches`).
- **`s.core == nil` or `library == nil`:** Returns permanent local `503`
  (`outcomeLocal503`) with no `Retry-After` header.
- **OTEL boot wiring (`cmd/eshu-api/g2_pure_boot.go`):** When enabled with a
  non-empty `apiKey`, boot reuses any earlier active compute lane's `otelsdk`
  providers or builds lane-owned `otelsdk` providers (`otel_providers` drain
  closer, `WithMetricsAppender` appending `target_info` and `eshu_dp_*` to
  `GET /metrics`, `installGlobals()` setting the OTLP gRPC `TracerProvider`
  when `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`
  is set and refusing non-`grpc` `OTEL_EXPORTER_OTLP[_TRACES]_PROTOCOL`),
  passes `Instruments` into `g2PureMuxDeps`, and wires the built
  `TracerProvider` (carrying `sdktrace.WithoutPanicRecording()`) via
  `WithLibraryTracerProvider`.
- **Timeout, authorizer telemetry & panic containment (`api/g2_compute.go`, `api/library_panic.go`):**
  Records `eshu_api_authorizer_total` (`allow`/`deny`) symmetrically with
  `g2_terminate.go` and measures `time.Since(start)` across local `404`, nil
  library `503`, and library execution. Bounded by a `30s` deadline
  (`Retry-After: 1` `503` `local_retryable_503` on deadline expiry before
  write), an OTEL `eshu-api.library.local` span carrying closed-table
  `eshu.library.route`, and panic containment (`http.ErrAbortHandler`
  passthrough ends the span cleanly before re-panicking with zero `"exception"`
  events or panic telemetry; any other panic records
  `eshu_api_library_panics_total{route="/api/v0/surface-inventory"}`, 1 `ERROR`
  log with `route`, `panic_type`, `stack` without panic text, span `Error`,
  and fixed `500` envelope pre-write or clean span end + `ErrAbortHandler`
  post-write; `otelsdk.New` uses `sdktrace.WithoutPanicRecording()` so child
  spans record zero panic values).
- **Rollback:** Unset `ESHU_API_SURFACE_INVENTORY_COMPUTE` (or set `0`/`false`).
  Zero schema state or persisted data changes.
