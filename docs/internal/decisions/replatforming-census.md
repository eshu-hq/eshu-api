# Replatforming read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for the four `replatforming`
W8a routes (`eshu-hq/eshu-api#256`, `#435`, `#436`, `#437`; epic `#69`),
taken against `eshu-api` `origin/main` `bb1affed`. At that pin all four
routes forward to the core origin via `w8aWave` (`api/w8a_wave.go:120-123`,
`Family: "iac"`, `Serve: w8aServeGated`) behind `w8aReadGate`
(`api/w8a_terminate.go:126`) and `w8aWaveTerminal` (`api/status_compute.go:172-192`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.1`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`
(re-verified after `#779` from initial `v0.9.0` / `2a7f38a1b7d7` census;
the 2-table / 14-column grant manifest is unchanged).
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## 1. Classification and route inventory

All four routes are **PostgreSQL-only pure reads**: zero Neo4j/NornicDB
queries, zero writes, zero SQL transactions, zero audit appends, and zero
work-item claims. The three `POST` routes carry JSON filter/scope bodies.

| Issue | Route | Capability (`pin:`) | Handler (`pin:`) | Store methods (`pin:`) | Statements per request |
|---|---|---|---|---|---|
| `#256` | `GET /api/v0/replatforming/selectors` | `replatforming.selector_inventory` (`query/iac/capabilities.go:59`) | `handleReplatformingSelectors` (`query/iac/replatforming_selectors_handler.go:43-115`) | `ListReplatformingSelectors` -> `ListActiveReplatformingScopes` (`query/iac/management.go:185-208`) | 0 (scoped-empty) or 1 PG SELECT / 0 Graph |
| `#435` | `POST /api/v0/replatforming/ownership-packets` | `replatforming.ownership.candidates` (`query/iac/replatforming_ownership_handler.go:22`) | `handleReplatformingOwnershipPackets` (`query/iac/replatforming_ownership_handler.go:31-119`) | `CountUnmanagedCloudResources` -> `CountActiveFindings`, `ListUnmanagedCloudResources` -> `ListActiveFindings` (`query/iac/management.go:212-258`) | 0 (scoped-empty) or 2 sequential PG SELECTs / 0 Graph |
| `#436` | `POST /api/v0/replatforming/plans` | `replatforming.plan.readiness` (`query/iac/capabilities.go:53`) | `handleReplatformingPlan` (`query/iac/replatforming_plan_handler.go:59-155`) | same two | 0 (scoped-empty) or 2 sequential PG SELECTs / 0 Graph |
| `#437` | `POST /api/v0/replatforming/rollups` | `replatforming.rollups.readiness` (`query/iac/replatforming_rollups_handler.go:20`) | `handleReplatformingRollups` (`query/iac/replatforming_rollups_handler.go:34-184`) | `CountUnmanagedCloudResources` -> `CountActiveFindings`, `ListUnmanagedCloudResourcesUpTo` -> `ListActiveFindingsUpTo` (`LIMIT 10001 OFFSET 0`) | 0 (scoped-empty) or 1 COUNT + 1 bounded snapshot SELECT (`LIMIT 10001`, 10,000-row scan ceiling) / 0 Graph |

None of the four handlers touch `h.Content`, `h.Reachability`, `h.Inventory`,
or `h.Graph` (`pin: query/serve_router.go:209-216`).

## 2. Binding `arbiter-eshu` ruling — Option B (`internal/replatformingread`)

- **Option A (`internal/findingsread` reuse) REJECTED:** `findingsread.Grants()`
  omits `collector_kind`, `scope_kind`, and `source_system` on
  `public.ingestion_scopes` needed by `#256`, and
  `cmd/eshu-api/findings_iac_combined_live_test.go:103` explicitly pins
  `42501` denied on `ingestion_scopes.scope_kind` for `eshu_api_findings_read`.
- **Option B (`internal/replatformingread`) APPROVED:**
  - Dedicated least-privilege role: `eshu_api_replatforming_read` (`USAGE` on
    `public`, `SELECT` on exact **14 columns across 2 tables**, 0 functions,
    0 views, no `eshu_schema_migrations` probe).
  - Env vars: `ESHU_API_REPLATFORMING_COMPUTE` (dark default OFF),
    `ESHU_API_REPLATFORMING_READ_DSN`, `ESHU_API_REPLATFORMING_READ_MAX_CONNS`
    (`DefaultMaxConns = 2`, `MinMaxConns = 2`, `PoolName = "replatforming_read"`,
    `ReadSpanName = "replatforming read"`, primary-pinned via
    `adminwrite.OpenPinnedWith` + `codeflowread.WrapConnectorWithName`).
  - `poolbudget`: authorized as part of the 23 -> 27 expansion (`+2` via
    `ReplatformingReadConns = 2`; combined 27-consumer `PrimaryDefaultDemand() = 81 <= 124`
    on 1+1 ops-qa and `<= 82` on 2+1).
  - Routing: `replatformingTerminal` in `w8aWaveTerminal` (`api/status_compute.go:172-192`)
    dispatching to `api/replatforming_compute.go` (`w8aWave` and `w8aReadGate`
    byte-identical).
  - Mux deps: PG-only (`Graph: nil`), `Getenv: func(string) string { return "" }`,
    `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, `Profile: "production"`
    (with `ESHU_QUERY_PROFILE` boot validation), `30s` request budget.

## 3. PostgreSQL statements and exact grant manifest (2 tables, 14 columns)

Zero writes, zero transactions, zero custom SQL functions (`EXECUTE` = 0).

| # | Statement (`pin:`) | Route(s) | Tables and columns |
|---|---|---|---|
| Q1 | `listActiveReplatformingScopesSQL` / `listScopedActiveReplatformingScopesSQL` (`storage/postgres/aws_cloud_runtime_drift_selectors.go:86-135`) | `#256` | `ingestion_scopes`: `active_generation_id, collector_kind, scope_id, scope_kind, source_system, status`; `fact_records`: `fact_kind, generation_id, is_tombstone, scope_id` |
| Q2 | `CountActiveFindings` (`storage/postgres/aws_cloud_runtime_drift_findings.go:164`, builder `buildAWSCloudRuntimeDriftFindingQuery` at `:247-314`) | `#435, #436, #437` | `fact_records`: `fact_kind, generation_id, is_tombstone, payload, scope_id`; `ingestion_scopes`: `active_generation_id, scope_id` |
| Q3 | `ListActiveFindings` / `ListActiveFindingsUpTo` (`storage/postgres/aws_cloud_runtime_drift_findings.go:116`, builder `buildAWSCloudRuntimeDriftFindingQuery` at `:247-314`) | `#435, #436, #437` | `fact_records`: `fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system`; `ingestion_scopes`: `active_generation_id, scope_id` |

Exact grant manifest (`internal/replatformingread.Grants()`):
- Schema: `USAGE` on `public`
- `public.fact_records` (8): `fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system` (probe checks `payload` is `pg_catalog.jsonb`)
- `public.ingestion_scopes` (6): `active_generation_id, collector_kind, scope_id, scope_kind, source_system, status`

## 4. Nil-DB panic trap & Neo4j non-usage

- **Neo4j:** Zero Cypher queries reachable (`needsGraph = false`; Neo4j must not be opened).
- **Nil-DB panic trap:** `iac.NewPostgresIaCManagementStoreWithReadStore(nil)`
  (`pin: query/iac/management.go:176-181`) returns a non-nil store wrapping
  `&postgres.InstrumentedQueryer{Inner: nil}`, causing a nil-pointer panic in
  `QueryContext` (`pin: storage/postgres/instrumented.go:197,220`) on all 4
  routes if invoked without a live DB. The compute seam MUST fail closed with
  dest local `503` (no `Retry-After`, zero core contact) whenever
  `s.core == nil || lane.library == nil || !lane.dbReady`.

## 5. Digest pin set (`internal/replatformingread/grants_pin_test.go`)

Pin `coreserve v0.9.1`, `eshu/go v0.0.0-20261205232949-4670f146b535`, and
SHA-256 digests of:
- `internal/query/iac/` (24 directly reachable non-test `.go` files, or all 36 non-test `.go` files under a whole-package directory completeness guard)
- `internal/storage/postgres/aws_cloud_runtime_drift_selectors.go`
- `internal/storage/postgres/aws_cloud_runtime_drift_findings.go`
- `internal/storage/postgres/instrumented.go`
- `internal/storage/postgres/adapters.go`
- `internal/storage/postgres/array/array.go`
- `internal/query/serve_router.go`
- `internal/storage/postgres/migrations/001_ingestion_scopes.sql`
- `internal/storage/postgres/migrations/003_fact_records.sql`

## 6. Rollback

Unset `ESHU_API_REPLATFORMING_COMPUTE`; all four routes return to
`serveW8aTerminated` with zero DB/schema changes.

## 7. Post-`#778` Pool-Budget Reconciliation

At initial census (`bb1affed`), `internal/poolbudget` summed 23 primary-line
consumers (`PrimaryDefaultDemand() = 73`). Merged `#778` (`evidenceread`
plus pre-allocated `cloud_read` / `infra_read`) added 3 consumers (+6
defaults, bringing main to 26 consumers / `79` demand). Landing
`replatforming_read` (`ReplatformingReadConns = 2`) brings the registry
to 27 consumers with `PrimaryDefaultDemand() = 81` (`<= 124` on `1+1`,
43 spare; `<= 82` on `2+1`, 1 spare).
