# CI/CD run-correlations read census (epic #69, P0)

P0 census, SQL audit, and binding `arbiter-eshu` rulings for the three
`ci-cd` D4-wave routes (`eshu-hq/eshu-api#199`, `#200`, `#201`; epic `#69`),
taken against `eshu-api` `HEAD` `bb1affed`.

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.1`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`
(re-verified after `#779` from initial `v0.9.0` / `2a7f38a1b7d7` census;
only `serve.go` and `serve_router.go` changed, with zero CI/CD SQL,
route, or grant deltas).
Upstream paths below (`pin:`) are under that `eshu/go` module unless
noted otherwise.

## 1. Route classification and pure PostgreSQL proof

All three routes are frozen in `d4Wave` (`api/d4_wave.go:103-105`,
`Family: "cicd"`, `Serve: d4ServeGated`) behind `d4ReadGate`
(`api/d4_terminate.go:114-139`), and are already mounted in
`coreserve.NewCoreServeMux` (`pin: internal/query/serve_router.go:358-364`)
via `CICDHandler` (`cicd.Handler`).

| Issue | Route | Handler (`pin: internal/query/cicd/`) | Capability | Store class |
|---|---|---|---|---|
| `#199` | `GET /api/v0/ci-cd/run-correlations` | `Handler.listRunCorrelations` (`handler.go:45`) | `ci_cd.run_correlations.list` | PG only |
| `#200` | `GET /api/v0/ci-cd/run-correlations/count` | `Handler.countRunCorrelations` (`run_correlation_aggregates_handler.go:22`) | `ci_cd.run_correlations.aggregate` | PG only |
| `#201` | `GET /api/v0/ci-cd/run-correlations/inventory` | `Handler.runCorrelationInventory` (`run_correlation_aggregates_handler.go:88`) | `ci_cd.run_correlations.aggregate` | PG only |

- **Zero Neo4j:** `cicd.Handler` has no graph field and passes a literal `nil`
  graph to `selector.ResolveForRequestWithAccess` (`handler.go:100-108`,
  `run_correlation_aggregates_handler.go:189-197`).
- **Zero writes, zero transactions, zero audit appends, zero env vars read:**
  All reachable SQL executes as autocommit `SELECT`s; `GovernanceAudit` and
  `Getenv` stay nil / empty allowlist (`func(string) string { return "" }`).

## 2. Binding `arbiter-eshu` rulings

- Approve dedicated `internal/cicdread`:
  - Role: `eshu_api_cicd_read`, `DSNEnv = "ESHU_API_CICD_READ_DSN"`,
    `MaxConnsEnv = "ESHU_API_CICD_READ_MAX_CONNS"`, `DefaultMaxConns = 2`,
    `MinMaxConns = 2`, `PoolName = "cicd_read"`, `ReadSpanName = "cicd read"`,
    primary-pinned via `adminwrite.OpenPinnedWith` +
    `codeflowread.WrapConnectorWithName`.
  - Grants: `USAGE` on `public` + column-level `SELECT` on **24 columns across
    5 tables** (0 custom SQL functions, no `eshu_schema_migrations` probe).
  - `poolbudget`: authorized as the **28th** primary-line consumer after
    `ReplatformingReadConns = 2` (`+2` via `CicdReadConns = 2`; combined
    28-consumer `PrimaryDefaultDemand() = 83 <= 124`, `41` spare per replica,
    `918/1000` on `1+1` ops-qa; exceeds the `82` share on `2+1` at `1001 > 1000`).
- Single dark flag `ESHU_API_CICD_COMPUTE` (default OFF) covering all 3 routes
  via `case "cicd":` in `d4FamilyTerminal` (`api/d4_family_terminal.go:15-30`)
  dispatching to `api/cicd_compute.go` (`d4Wave` and `d4ReadGate` untouched).
- Mux deps: PG-only (`Graph: nil`), `ScopedTokenResolver: nil`,
  `GovernanceAudit: nil`, `Profile: "production"` with `ESHU_QUERY_PROFILE`
  boot validation (`""` or `"production"`), `30s` request budget, mandatory
  fail-closed local `503` on `!dbReady` / nil library.

## 3. PostgreSQL SQL census (5 tables, 24 columns, 0 SQL functions)

1. **`Content` (`*query.ContentReader`) — reached on all 3 routes:**
   - All 3 routes: `selector.ResolveForRequestWithAccess` ->
     `ContentReader.MatchRepositories` (`pin: internal/query/content_reader_repository_catalog.go:147-200`)
     reads `public.ingestion_scopes` (`payload`, `scope_id`, `scope_kind`).
   - `#199` when `repositoryID != ""`: `StaticWorkflowArtifactEvidence`
     (`pin: internal/query/repositoryartifacts/workflow_evidence.go:25-56`)
     calls `ListRepoFiles` + chunked `GetFileContents` reading
     `public.content_files` (`artifact_type`, `commit_sha`, `content`,
     `content_hash`, `language`, `line_count`, `relative_path`, `repo_id`).
2. **`Correlations` (`#199`) & `Aggregates` (`#200`, `#201`):**
   - `ListCICDRunCorrelations`, `CountRunCorrelations` (4 sequential SELECTs),
     and `RunCorrelationInventory` join `public.fact_records` (`fact_id`,
     `fact_kind`, `generation_id`, `is_tombstone`, `payload`, `scope_id`),
     `public.ingestion_scopes` (`active_generation_id`, `scope_id`), and
     `public.scope_generations` (`generation_id`, `scope_id`, `status`).
3. **`CollectorReadiness` (`#199` when `resultsReturned == 0`):**
   - `CollectorConfigured` (`pin: internal/query/collector_list_readiness_postgres.go:27-34,63-90`)
     queries `public.collector_instances` (`collector_kind`, `deactivated_at`, `enabled`).

| Table | Migration (`pin: internal/storage/postgres/migrations/`) | Cols | Columns |
|---|---|---|---|
| `public.collector_instances` | `015_workflow_coordinator_state.sql` | 3 | `collector_kind, deactivated_at, enabled` |
| `public.content_files` | `004_content_store.sql` | 8 | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` |
| `public.fact_records` | `003_fact_records.sql` | 6 | `fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id` |
| `public.ingestion_scopes` | `001_ingestion_scopes.sql` | 4 | `active_generation_id, payload, scope_id, scope_kind` |
| `public.scope_generations` | `002_scope_generations.sql` | 3 | `generation_id, scope_id, status` |

Probe checks `relkind IN ('r', 'p')`, `has_column_privilege(..., 'SELECT')` on
all 24 columns, and `pg_catalog.jsonb` on both `fact_records.payload` and
`ingestion_scopes.payload`.

## 4. Nil-DB failure modes & silent-degradation traps

- **Nil-DB leaks `500` / `404`:** With `DB == nil`, `serve_router.go:358-364`
  still constructs non-nil `PostgresRunCorrelation*` structs wrapping nil
  readers, returning `404` on non-canonical `repository_id` and `500` on other
  requests instead of `503`. The compute seam MUST fail closed locally with
  `503` (no `Retry-After`) whenever `s.core == nil || lane.library == nil || !lane.dbReady`.
- **Silent `200 OK` degradation on missing `content_files` / `collector_instances` grants:**
  `StaticWorkflowArtifactEvidence` and `collectorListReadiness` swallow read
  errors into `200 OK` body flags, so `cicdread.Probe` MUST verify all 5 tables
  and 24 columns before setting `dbReady = true`.

## 5. Trailing-slash safety & digest pins

- None of the 3 `ci-cd` paths has a `{...}` wildcard sibling under
  `/api/v0/ci-cd/run-correlations/`, so `d4SlashSkip` needs no changes and
  both exact and trailing-slash registrations stay conflict-free (trailing
  slash returns `404` from `coreserve` mux matching core).
- `internal/cicdread/grants_pin_test.go` pins `coreserve v0.9.1`,
  `eshu/go v0.0.0-20261205232949-4670f146b535`, and SHA-256 digests of all 30
  upstream files (10 non-test files in `internal/query/cicd/` with glob
  completeness guard, 7 router/reader/artifact statement files, 4
  `repositoryartifacts` files, 4 `selector`/`querycontract` files, and the 5
  migrations above).

## 6. Rollback

Unset `ESHU_API_CICD_COMPUTE`; all three routes return to `serveD4Terminated`
with zero DB/schema migration.

## 7. Post-#778 / Post-#788 `poolbudget` reconciliation

Following PR `#778` (Wave 2A `cloud`, `evidence`, and `infra` reader pools,
26 consumers, `PrimaryDefaultDemand() = 79`) and PR `#788` (Wave 2B
`replatforming` reader pool, 27th consumer, `ReplatformingReadConns = 2`,
`PrimaryDefaultDemand() = 81`), this unit registers `internal/cicdread`
(`CicdReadConns = 2`) via `postServicesPrimaryLineTerms` as the
twenty-eighth consumer, bringing `PrimaryDefaultDemand()` to `83 <= 124`
(`41` spare per replica on `1 + 1` ops-qa replicas, `918/1000` connections; on
`2 + 1` replicas, `83` exceeds the `82` share at `1001/1000`).

## Re-census at parent 0e788b41b2f0 (migration 497 read models)

Taken against parent `v0.0.0-20261213103015-0e788b41b2f0` (`go/coreserve`
v0.9.20, eshu-hq/eshu#12257, #12258, #12259). `cicd.Handler.Mount` now also
mounts `GET /api/v0/ci-cd/runs` and `GET /api/v0/ci-cd/deployments`
(`runs_handler.go`), served by `PostgresReadModelStore` (`runs_sql.go`) over
the migration 497 tables. eshu-api mounts both routes in
`api/coreserve_v0920_readmodel_routes.go` behind `d4ReadGate` and the same
`ESHU_API_CICD_COMPUTE` / `serveCICDRouted` seam (zero new flags or pools).

| Table | Migration | Cols | Columns |
|---|---|---|---|
| `public.cicd_runs_current` | `497_supply_chain_read_models.sql` | 23 | `actor, branch, commit_sha, environment, event, fact_id, observed_at, provider, provider_repository_id, provider_updated_at, repository_id, result, run_attempt, run_id, run_number, scope_id, started_at, status, triggering_actor, url, workflow_id, workflow_name, workflow_path` |
| `public.cicd_deployments_current` | `497_supply_chain_read_models.sql` | 19 | `branch, commit_sha, deployment_id, environment, environment_url, fact_id, log_url, observed_at, original_environment, production_environment, provider, provider_created_at, provider_updated_at, repository_id, scope_id, status, status_id, task, transient_environment` |

Each set is exactly the projected `runColumns` / `deploymentColumns`, which
also cover every filter, grant, keyset, and `ORDER BY` column.
`generation_id`, `fencing_token`, and `updated_at` are not granted. Repository
selector resolution reuses the `ingestion_scopes` row. The census is now
**7 tables, 66 columns**; the run-correlation rows are unchanged.
