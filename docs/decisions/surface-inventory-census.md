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

- **Exact path and method confinement:** Only `GET /api/v0/surface-inventory`
  and `GET /api/v0/surface-inventory/` enter the local library; `v1PrefixAliasMiddleware`
  rewrites `GET /api/v1/surface-inventory` onto `/api/v0/surface-inventory`
  without adding `Sunset`/`Deprecation` headers. Trailing `/` passes into
  `coreserve.NewCoreServeMux`, which answers its native `404 page not found`.
  Subtree probes (`/api/v0/surface-inventory/extra`) and non-`GET` methods
  answer `http.NotFound` in `api/g2_compute.go` without hitting the library
  or core.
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
- Carve-out characterization (`TestG2PureMuxDepsAndCarveOutCharacterization`):
  unlike `core-api` (which calls `ScopedTokenResolver` on every Bearer header
  before comparing the shared key), the storeless local mux performs no
  identity-store lookup for shared-key callers.

## 4. Failure modes, bounded execution, and rollback

- **Flags OFF (default):** Byte-identical to baseline `g2TerminatedHandler`;
  boot reads only the two compute flags and builds no mux.
- **Invalid `ESHU_QUERY_PROFILE`:** Boot refuses if trimmed
  `ESHU_QUERY_PROFILE` is neither `""` nor `"production"`.
- **Empty `apiKey` with flag ON:** Boot logs one `ERROR` naming missing
  `"enforcement source (shared key)"` and leaves both library slots `nil`.
- **`s.core == nil` or `library == nil`:** Returns permanent local `503`
  (`outcomeLocal503`) with no `Retry-After` header.
- **Timeout & panic containment (`api/library_panic.go`):** Wrapped in a
  `30s` deadline (`Retry-After: 1` `503` `local_retryable_503` on deadline
  expiry before write), an OTEL `eshu-api.library.local` span carrying
  closed-table `eshu.library.route`, panic containment (`http.ErrAbortHandler`
  passthrough with zero panic telemetry; any other panic records
  `eshu_api_library_panics_total{route="/api/v0/surface-inventory"}`, 1 `ERROR`
  log with `route`, `panic_type`, `stack` without panic text, span `Error`,
  and fixed `500` envelope pre-write or `ErrAbortHandler` post-write).
- **Rollback:** Unset `ESHU_API_SURFACE_INVENTORY_COMPUTE` (or set `0`/`false`).
  Zero schema state or persisted data changes.
