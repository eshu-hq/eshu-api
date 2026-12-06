# Ecosystem read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for
`GET /api/v0/ecosystem/overview` (`eshu-hq/eshu-api#219`) and
`POST /api/v0/ecosystem/graph-summary` (`eshu-hq/eshu-api#407`), part of
epic `#69`, taken against `eshu-api` `HEAD` `bb1affed`. Both routes reside
in frozen `d4Wave` (`api/d4_wave.go:113,139`, `Family: "infra"`,
`Serve: d4ServeGated`) behind `d4ReadGate` (`api/d4_terminate.go:114-139`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## 1. Classification — Strictly Neo4j-only (0 PG, 0 `poolbudget`)

| Issue | Route | Capability | Handler (`pin:`) | Store class | Statements per request |
|---|---|---|---|---|---|
| `#219` | `GET /api/v0/ecosystem/overview` | `platform_impact.context_overview` | `(*InfraHandler).getEcosystemOverview` (`query/infra_ecosystem_overview.go:102-126`) | Neo4j only | 4 `RunSingle` Cyphers (0 when `access.Empty()`); 0 PG |
| `#407` | `POST /api/v0/ecosystem/graph-summary` | `platform_impact.graph_summary_packet` | `(*InfraHandler).getGraphSummaryPacket` (`query/infra_graph_summary_packet.go:80-148`) | Neo4j only | Ecosystem-wide (`repo_id == ""`): 4 `RunSingle` Cyphers; Repo-scoped: 2 `Run` + 9 `RunSingle` Cyphers (3 `Run` + 9 `RunSingle` on invalid-UID fallback); 0 PG |

Neither `#219` nor `#407` touches `InfraHandler.Aggregates`,
`InfraHandler.CloudResources`, `InfraHandler.SearchKey`, `db.ReadStore`, or
`*sql.DB`. Zero PostgreSQL reader package is needed (`CoreServeDeps.DB: nil`,
`0` `poolbudget` delta).

## 2. `startCoreInfraSearchKeyRead` and `GraphDriven: false`

Verified directly in `pin: internal/query/serve_router.go:59`,
`pin: internal/query/serve_adapters_core.go:141-156`, and
`pin: internal/query/infra/fulltext/start.go:18-35`:
`startCoreInfraSearchKeyRead` passes `backend == GraphBackendNeo4j && graphDriven`
into `fulltext.Start(context.Background(), ...)`. When `true`, `fulltext.Start`
spawns an uncancelled 5-minute background `Readiness.Watch` goroutine polling
`infra_search_key_ft` (used only by `POST /api/v0/infra/resources/search`).
Keeping **`GraphDriven: false`** guarantees zero background goroutine leak.

## 3. Binding `arbiter-eshu` rulings

1. **Strictly Neo4j-only:** `DB: nil`, zero PG reader package, zero `poolbudget` delta.
2. **`GraphDriven: false`:** Mandatory so `startCoreInfraSearchKeyRead` / `fulltext.Start` never spawns `Readiness.Watch`.
3. **Mandatory `!graphReady` fail-closed `503` + `30s` budget:**
   `getEcosystemOverview` (`pin: query/infra_ecosystem_overview.go:178`) has no
   nil `Neo4j` guard and panics if `Graph == nil`; neither route has an internal
   handler timeout. The compute seam MUST fail closed with local `503` (no
   `Retry-After`) whenever `s.core == nil || lane.library == nil || !lane.graphReady`
   and enforce `EcosystemRequestBudget = 30 * time.Second`.
4. **Mux deps & runner:** `ScopedTokenResolver: nil`, `GovernanceAudit: nil`,
   `Getenv: func(string) string { return "" }`, `GraphBackend: coreserve.GraphBackendNeo4j`,
   `Profile: "production"` (with `ESHU_QUERY_PROFILE` boot validation), and
   `ForEcosystemLane()` on `*graphread.QueryRunner` (sharing the existing
   semaphore slots with dedicated span name + `WithCoreCallerDeadline()`).
5. **Routing seam (`d4Wave`):** Add `case "infra": return s.infraWaveTerminal(entry)`
   in `api/d4_family_terminal.go` matching ONLY `/api/v0/ecosystem/overview` and
   `/api/v0/ecosystem/graph-summary` behind dark flag `ESHU_API_ECOSYSTEM_COMPUTE`
   (`api/ecosystem_compute.go`), leaving the other 7 `"infra"` `d4Wave` rows to
   keep their existing `waveComputeTerminal` behavior (`serveD4Terminated` when
   their own flags are off).

## 4. Neo4j Cypher census (16 read-only query templates)

All 16 reachable Cypher statements are pure `MATCH ... RETURN` reads compatible
with `graphread.QueryRunner` and pass `internal/graphread/cypher_scan.go`
with zero write tokens:
- **Ecosystem overview (`#219` always; `#407` when `repo_id == ""`):** 4
  single-label `RunSingle` counts (`Repository`, `Workload`, `Platform`,
  `WorkloadInstance`).
- **Repo-scoped graph summary (`#407` when `repo_id != ""`):**
  - `graphSummaryNeo4jDegreeCypher` (`Run`, selected under `GraphBackendNeo4j`,
    `LIMIT 50001`, `422` when `raw_edges > 50000`, falls back to
    `CallGraphMetricsEdgesCypher` if `invalid_uid_edges > 0`),
  - 5 relationship count queries (`CALLS`, `IMPORTS`, `INHERITS`, `OVERRIDES`, `REFERENCES`),
  - 4 repo ecosystem count queries (`file_count`, `workload_count`, `platform_count`, `dependency_count`),
  - 1 repo languages query (`graphSummaryRepoLanguagesCypher`).

## 5. Auth matrix, error shapes, and rollback

- **Auth (`d4ReadGate`):** Shared-key Bearer -> local compute (ON) / forward (OFF);
  foreign Bearer / session cookie -> explicit relay (`viaRelay`); keyless / junk
  cookie / empty `apiKey` -> local `401`.
- **Errors & OpenAPI contract divergence:** `400` invalid JSON on `#407`; `404`
  trailing slash; `422` scope exceeds `50000` `CALLS` edges on `#407`; `503`
  local unconfigured (no `Retry-After`) or `503` (`Retry-After: 1`) on `30s`
  budget expiry; `503`/`504` via `WriteGraphReadError`. Note: upstream-pinned
  `openapi/paths/infrastructure/routes.go:144` states `#219` has no
  configuration `503` (so every `503` carries `Retry-After`), reflecting
  flag-OFF core relay; under flag-ON `ESHU_API_ECOSYSTEM_COMPUTE`, a missing
  or unready graph runner fails closed locally with permanent `503` without
  `Retry-After` (matching `#407`'s `:176` contract and documented in
  `docs/reference/configuration.md`) rather than panicking in
  `getEcosystemOverview`.
- **Graph-read consent (`internal/graphread/doc.go`):** Add
  `ESHU_API_ECOSYSTEM_COMPUTE` to the authorized graph-read flag set.
- **Rollback:** Unset `ESHU_API_ECOSYSTEM_COMPUTE`.
