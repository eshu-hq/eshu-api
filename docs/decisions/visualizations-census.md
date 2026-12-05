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

- **Exact path and method confinement:** Only `POST /api/v0/visualizations/derive`
  and `POST /api/v0/visualizations/derive/` enter the local library;
  `v1PrefixAliasMiddleware` rewrites `POST /api/v1/visualizations/derive`
  onto `/api/v0/visualizations/derive` cleanly without `Sunset`/`Deprecation`
  headers. Trailing `/` reaches `coreserve.NewCoreServeMux`, producing native
  `404 page not found`. Subtree probes (`/api/v0/visualizations/derive/extra`)
  and non-`POST` methods return `http.NotFound` locally without invoking the
  library or core.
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
  and fails closed locally with `401` on keyless or junk-cookie requests.
- Shared-key requests execute on the single boot-built `coreserve.NewCoreServeMux`
  shared with `#312` (`ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
  `GovernanceAudit: nil`), executing zero identity-store lookups.

## 4. Failure modes, bounded execution, and rollback

- **Flags OFF (default):** Byte-identical to baseline `g2TerminatedHandler`;
  boot reads only flags and constructs no library mux.
- **Boot preconditions:** Refuses trimmed `ESHU_QUERY_PROFILE` neither `""`
  nor `"production"`; logs `"enforcement source (shared key)"` ERROR and leaves
  library nil when `apiKey == ""`.
- **`s.core == nil` or `library == nil`:** Permanent local `503`
  (`outcomeLocal503`), zero `Retry-After`.
- **Timeout & panic containment:** `30s` deadline (`Retry-After: 1` `503`
  `local_retryable_503`), OTEL span `eshu-api.library.local` with closed-table
  `eshu.library.route`, `eshu_api_library_panics_total{route="/api/v0/visualizations/derive"}`,
  single structured `ERROR` log (`route`, `panic_type`, `stack` without panic
  text), and safe 500 pre-write / `ErrAbortHandler` post-write semantics.
- **Rollback:** Unset `ESHU_API_VISUALIZATIONS_COMPUTE`. Zero persisted state.
