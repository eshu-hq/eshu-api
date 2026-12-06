# Fact schema versions read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for
`GET /api/v0/fact-schema-versions` (`eshu-hq/eshu-api#224`) and
`GET /api/v0/fact-schema-versions/{fact_kind}` (`eshu-hq/eshu-api#225`), part
of epic `#69`, taken against `eshu-api` `HEAD` `a95e405`. Both routes reside in
frozen `g2Wave` (`api/g2_wave.go:101-102`, `Family: "other"` per
`api/family.go:49,209`, `Serve: g2ServeGated`) behind `g2ReadGate`
(`api/g2_terminate.go:144`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Storeless (0 PG, 0 Neo4j, 0 `poolbudget`, 0 goroutines)

| Issue | Route | Capability | Handler (`pin: internal/query/fact_schema_version.go`) | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#224` | `GET /api/v0/fact-schema-versions` | `fact_schema_version.list` | `(*FactSchemaVersionHandler).list` (`:84-105`, `:143-160`) | Storeless | `WaveLaneFactSchemaVersions` / `ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE` |
| `#225` | `GET /api/v0/fact-schema-versions/{fact_kind}` | `fact_schema_version.detail` | `(*FactSchemaVersionHandler).detail` (`:107-141`) | Storeless | `WaveLaneFactSchemaVersionsKind` / `ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE` |

Both routes are already mounted by `coreserve.NewCoreServeMux`
(`pin: internal/query/serve_router.go:441` via `FactSchemaVersionHandler.Mount`
at `pin: internal/query/fact_schema_version.go:79-82`). The handler reads only
the static in-binary fact-schema registry through the `FactSchemaReadAdmission`
v0 pin (`factSchemaStaticReader{}` when `Reads == nil`), performing zero
PostgreSQL queries, zero Neo4j queries, zero `poolbudget` allocations, and zero
background goroutines.

## 2. Binding `arbiter-eshu` rulings

1. **Storeless mux:** `CoreServeDeps{DB: nil, Graph: nil, ScopedTokenResolver: nil, GovernanceAudit: nil, Getenv: func(string) string { return "" }, Profile: "production"}`
   (with `ESHU_QUERY_PROFILE` boot validation). Zero reader package, zero
   `poolbudget` delta, zero `graphread` consent required.
2. **Wave compute lane registration:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (each default
   OFF, `WaveComputeRequestBudget = 30 * time.Second`, fail-closed local `503`
   when unwired or unready with no `Retry-After`, and `503` with
   `Retry-After: 1` on local budget expiry).
3. **Routing seam (`g2Wave`):** Both rows already flow through
   `g2WaveTerminal` -> `waveComputeTerminal` (`api/wave_compute_terminal.go:48-54`),
   leaving `g2Wave` and `g2ReadGate` untouched.

## 3. Wire contract and trailing-slash / subtree behavior

- **`#224` (`GET /api/v0/fact-schema-versions`):**
  - Query param `limit`: integer in `[1, 500]`, default `200`
    (`factSchemaVersionDefaultLimit`, `factSchemaVersionMaxLimit`).
  - `200 OK` via `WriteSuccess` (`schema_version: "eshu.fact_schema_version.v1"`,
    sorted `fact_schema_versions`, `count`, `total_count`, `limit`, `truncated`).
  - `400 Bad Request` on out-of-range or non-integer `limit` via
    `WriteContractError` (`ErrorCodeInvalidArgument`, `Accept` envelope-aware).
- **`#225` (`GET /api/v0/fact-schema-versions/{fact_kind}`):**
  - Path param `fact_kind` (trimmed) plus optional query param `candidate`
    (populates `candidate` and `compatibility` via `ClassifySchemaVersion`).
  - `200 OK` via `WriteSuccess`.
  - `400 Bad Request` on blank `fact_kind` (`ErrorCodeInvalidArgument`) and
    `404 Not Found` on unknown fact kind (`ErrorCodeNotFound`), both via
    `WriteContractError` (`Accept` envelope-aware).
- **Trailing-slash and multi-segment subtrees:**
  - `registerG2Wave` (`api/g2_wave.go:126`) registers both the exact pattern
    and `pattern+"/"` (which for `#225` creates a `{fact_kind}/` subtree).
  - Neither trailing slashes (`/api/v0/fact-schema-versions/`,
    `/api/v0/fact-schema-versions/{fact_kind}/`) nor deeper multi-segment paths
    (`/api/v0/fact-schema-versions/{fact_kind}/extra`) match a route on the
    `coreserve` mux; both answer `404 page not found`, matching core.

## 4. Auth matrix and rollback

- **Auth (`g2ReadGate`):** Shared-key Bearer -> local compute (flag ON) or core
  forward (flag OFF); foreign Bearer or session cookie -> explicit relay
  (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE` and/or
  `ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE`; each route returns independently
  to `g2TerminatedHandler` with zero DB or schema impact.
