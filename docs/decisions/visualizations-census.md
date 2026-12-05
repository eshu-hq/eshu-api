# Visualizations derive local compute census (`eshu-hq/eshu-api#445`)

Boundary proof and deployment census for flipping
`POST /api/v0/visualizations/derive` (`g2VisualizationsDerivePath`) to
local storeless execution in `eshu-api` behind
`ESHU_API_VISUALIZATIONS_COMPUTE` (default OFF).

## 1. Upstream inventory and store usage (P0 storeless)

- **Upstream route handler:** `visualization.Handler`
  (`internal/query/visualization/handler.go` in `github.com/eshu-hq/eshu/go`,
  mounted inside `BuildCoreRouter` in `internal/query/serve_router.go`).
- **Stores touched:** **None.** Zero Postgres queries (`DB: nil`),
  zero Neo4j/NornicDB queries (`Graph: nil`), zero Redis/cache clients,
  and zero external RPCs. Derives deterministic visualization packets
  solely from the request JSON payload.
- **Poolbudget impact:** Zero connections (`cmd/eshu-api/g2_pure_boot.go`
  opens no pool and adds no `poolbudget` entry).
- **Pinned library compatibility:** Already mounted by
  `coreserve.NewCoreServeMux` at pinned `go/coreserve v0.8.2`.

## 2. HTTP contract & differential parity details

- **Exact path and method confinement:** `api/g2_wave.go` registers
  `POST /api/v0/visualizations/derive` and `POST /api/v0/visualizations/derive/`
  (`v1PrefixAliasMiddleware` rewrites `POST /api/v1/visualizations/derive` onto
  `/api/v0/visualizations/derive` cleanly without `Sunset`/`Deprecation`
  headers). Trailing `/` reaches `coreserve.NewCoreServeMux`, producing native
  `404 page not found`. Inside the local handler, subtree probes
  (`/api/v0/visualizations/derive/extra`) return `http.NotFound` locally
  without invoking the library or core. Other methods (`GET`, `HEAD`, `PUT`,
  `OPTIONS`, etc.) do not match the `POST` G2 pattern and keep the generic
  `/api/` core relay (same as flag-OFF, without touching the local library).
- **Request validation and `400` shape (plain JSON):**
  - Malformed JSON, empty body, invalid `source_response` type, missing/blank
    `view`, or unsupported `view` (allowed: `service_story`, `evidence_citation`,
    `incident_context`) fails with `400 Bad Request` via `querycontract.WriteError`
    in plain `application/json` (never `application/eshu.envelope+json`, even
    when `Accept: application/eshu.envelope+json`).
  - Omitted or `null` `source_response` is accepted (`service_story` initializes
    empty `{}`).
- **200 response negotiation and `source_truth` preservation:**
  - `querycontract.WriteSuccess` honors `Accept: application/eshu.envelope+json`
    (`api.EnvelopeMIME`) vs `application/json`.
  - When `source_truth.profile` is provided in the request, `visualizationPacketDerivationTruth`
    preserves that profile string; when omitted/blank, it falls back to
    `local_lightweight` even though the mux runs with `Profile: "production"`.

## 3. Auth boundary and carve-out

- `g2ReadGate` keeps `scoped bearer`, `OIDC`, `eshu_session`, and
  `__Host-eshu_session` callers relaying explicitly to core (`libraryHits == 0`)
  and fails closed locally with `401` on keyless, non-Bearer, or junk-cookie
  requests.
- Shared-key requests execute on the single boot-built `coreserve.NewCoreServeMux`
  shared with `#312` (`ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
  `GovernanceAudit: nil`, `APIKey: apiKey`, `AuthEnforcementConfigured: true`),
  injecting `coreserve.ContextWithSharedAuthContext` and performing zero
  identity-store lookups.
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
  - Parity claims for `#445` exclude these three cases. The local lane appends
    zero governance-audit rows in any case (`GovernanceAudit: nil`).
  - Characterization proof: `TestG2PureMuxDepsAndCarveOutCharacterization` in
    `cmd/eshu-api/g2_pure_boot_test.go` verifies both routes (`#312` and `#445`),
    including an erroring `ScopedTokenResolver` returning `401` on `coreLike` vs
    `200` locally (`querycontract.ErrIdentityStoreUnavailable` is not exported by
    `coreserve@v0.8.2`, so the `503` branch is cited at `Q/auth.go`).
- **Pre-live-enablement checks (mirroring `#69`):** before enabling
  `ESHU_API_VISUALIZATIONS_COMPUTE` live, record on `#445` / `#69`:
  1. Owner acceptance of the shared-key identity-lookup carve-out.
  2. A read-only check that the shared key's token hash is absent from the
     identity token table and the shared key value is absent from
     `ESHU_SCOPED_TOKENS_FILE` on the target deployment.
  3. Whether operators alert on `DecisionUnavailable` rows or
     `eshu_dp_auth_identity_store_unavailable_total` for visualizations traffic.
  4. Confirmation that `core-api` runs `ESHU_QUERY_PROFILE` unset or
     `"production"` and matches `ESHU_API_V0_SUNSET_DATE`.

## 4. Failure modes, bounded execution, and rollback

- **Flags OFF (default):** Byte-identical to baseline `g2TerminatedHandler`;
  boot reads only flags, constructs no library mux, and opens no OTEL providers.
- **Boot preconditions:** Refuses trimmed `ESHU_QUERY_PROFILE` neither `""`
  nor `"production"`. When `apiKey == ""`, boot logs `"enforcement source
  (shared key)"` `ERROR`, leaves library slots `nil`, and opens no OTEL providers
  or mux: external HTTP callers receive `401 Unauthorized` from `g2ReadGate`
  (`api/g2_terminate.go:146`), while `library == nil -> local 503`
  (`outcomeLocal503`, zero `Retry-After`) is defense-in-depth for direct
  handler calls bypassing the gate.
- **`s.core == nil` or `library == nil`:** Permanent local `503`
  (`outcomeLocal503`), zero `Retry-After`.
- **OTEL boot wiring (`cmd/eshu-api/g2_pure_boot.go`):** Reuses any earlier
  active compute lane's `otelsdk` providers or builds lane-owned `otelsdk`
  providers (`otel_providers` drain closer, `WithMetricsAppender` appending
  `target_info` and `eshu_dp_*` to `GET /metrics`, `installGlobals()` installing
  the OTLP gRPC `TracerProvider` when an OTLP endpoint is set and refusing
  non-`grpc` protocols), wires `Instruments` into `g2PureMuxDeps`, and passes
  the built `TracerProvider` (`sdktrace.WithoutPanicRecording()`) via
  `WithLibraryTracerProvider`.
- **Timeout, authorizer telemetry & panic containment:** Records
  `eshu_api_authorizer_total` (`allow`/`deny`) symmetrically with
  `g2_terminate.go`, measures `time.Since(start)` across local `404`, nil
  library `503`, and bounded `30s` library execution (`Retry-After: 1` `503`
  `local_retryable_503` on expiry), OTEL span `eshu-api.library.local` with
  closed-table `eshu.library.route`, `eshu_api_library_panics_total{route="/api/v0/visualizations/derive"}`,
  single structured `ERROR` log (`route`, `panic_type`, `stack` without panic
  text), safe 500 pre-write / clean span end + `ErrAbortHandler` post-write
  semantics, and zero `"exception"` events on boundary or child spans.
- **Rollback:** Unset `ESHU_API_VISUALIZATIONS_COMPUTE`. Zero persisted state.
