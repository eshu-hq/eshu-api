# Freshness family read census (epic #69, P0)

P0 census, SQL audit, and binding `arbiter-eshu` rulings for the three
`freshness` wave routes (`eshu-hq/eshu-api#226`, `#227`, `#228`; epic `#69`),
taken against `eshu-api` `HEAD` `bb1affed` and `iac-eks-eshu` `origin/main`
`ops-qa` overlay.

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.3`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261206054943-17d640193f8d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## 1. Route classification and pure PostgreSQL proof

All three routes are frozen in `freshnessWave` (`api/freshness_wave.go:75-79`)
behind `freshnessReadGate` (`api/freshness_terminate.go:136-161`) and are
already mounted in `coreserve.NewCoreServeMux` via `newCoreFreshnessHandler`
(`pin: query/serve_router.go:409`, `pin: query/serve_adapters_data.go:217-234`).
All three are **PostgreSQL-only autocommit `SELECT` reads** (0 Neo4j, 0 SQL
writes, 0 SQL transactions because `sqlReadStore` does not implement
`ReadOnlyRepeatableReadBeginner`, 0 governance audit appends, `TruthLevelExact`
at every `QueryProfile`).

| Issue | Route | Handler (`pin:`) | PG Store (`pin:`) | Store class | Target flag |
|---|---|---|---|---|---|
| `#226` | `GET /api/v0/freshness/changed-since` | `Handler.listChangedSince` (`query/freshness/changed_since.go:28-156`) | `StatusStore.ComputeChangedSinceDelta` (`storage/postgres/changed_since.go:41-152`) | PG only | `ESHU_API_FRESHNESS_COMPUTE` |
| `#227` | `GET /api/v0/freshness/generations` | `Handler.listGenerationLifecycle` (`query/freshness/generations.go:55-153`) | `StatusStore.ListGenerationLifecycle` (`storage/postgres/generation_lifecycle.go:30-82`) | PG only | `ESHU_API_FRESHNESS_COMPUTE` |
| `#228` | `GET /api/v0/freshness/services/changed-since` | `Handler.listServiceChangedSince` (`query/freshness/service_changed_since.go:29-146`) | `StatusStore.ComputeServiceChangedSinceDelta` (`storage/postgres/service_changed_since.go:44-143`) | PG only | `ESHU_API_FRESHNESS_COMPUTE` |

## 2. `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` parity & binding `arbiter-eshu` rulings

- `newCoreFreshnessHandler` (`pin: query/serve_adapters_data.go:224`) reads
  `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` (`pin: storage/postgres/freshness/links/read.go:12-24`;
  default `false` when unset; `true` for `"1"|"true"|"t"|"yes"|"y"|"on"`).
- **Binding ruling — Option A APPROVED (Option B rejected):**
  - Forward ONLY `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` via
    `freshnessGateGetenv(getenv)` (returning `""` for all other keys, matching
    `statusGateGetenv`), keeping `eshu-api` 100% parity-locked with `eshu-core`
    whether unset (`false`) or enabled (`true`). Note that in `iac-eks-eshu`
    `origin/main:argocd/eshu/overlays/ops-qa/app-values.yaml:432`,
    `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED: "true"` is configured for `api`
    (verify live `eshu-core` env during Wave 4 so `eshu-extracted-api` mirrors
    it identically).
  - Dedicated `internal/freshnessread`: role `eshu_api_freshness_read`,
    `DSNEnv = "ESHU_API_FRESHNESS_READ_DSN"`,
    `MaxConnsEnv = "ESHU_API_FRESHNESS_READ_MAX_CONNS"`, `DefaultMaxConns = 2`,
    `MinMaxConns = 2`, `PoolName = "freshness_read"`,
    `ReadSpanName = "freshness read"`, primary-pinned via
    `adminwrite.OpenPinnedWith` + `codeflowread.WrapConnectorWithName`.
  - Grants: `USAGE` on `public` + column-level `SELECT` on **all 11 base
    tables / 73 columns** (7 core tables / 45 cols + 4 `changed_since_*` ledger
    tables / 28 cols), 0 custom SQL functions, no `eshu_schema_migrations` probe.
  - `poolbudget`: originally authorized as part of the 23 -> 27 expansion (`+2` via
    `FreshnessReadConns = 2`; reconciled below as the 29th consumer after
    `#778`/`#788`/`#793` with `PrimaryDefaultDemand() = 85 <= 124` on 1+1 ops-qa
    and refusing `1007 > 1000` on 2+1).
  - Mux deps: PG-only (`Graph: nil`), `ScopedTokenResolver: nil`,
    `GovernanceAudit: nil`, `Profile: "production"` with `ESHU_QUERY_PROFILE`
    validation (`""` or `"production"`), `30s` request budget.

## 3. PostgreSQL grant manifest (11 base tables, 73 columns, 0 SQL functions)

| Relation | Branch | Cols | Exact Columns (alphabetical) |
|---|---|---|---|
| `public.fact_records` | Core | 6 | `fact_kind, generation_id, is_tombstone, payload, scope_id, stable_fact_key` |
| `public.fact_work_items` | Core | 8 | `failure_class, failure_details, failure_message, generation_id, scope_id, status, updated_at, work_item_id` |
| `public.generation_retention_events` | Core | 3 | `generation_id_hash, generation_observed_at, scope_id_hash` |
| `public.ingestion_scopes` | Core | 7 | `active_generation_id, collector_kind, observed_at, scope_id, scope_kind, source_key, source_system` |
| `public.scope_generations` | Core | 10 | `activated_at, freshness_hint, generation_id, ingested_at, is_delta, observed_at, scope_id, status, superseded_at, trigger_kind` |
| `public.service_evidence_snapshots` | Core | 5 | `evidence_family, generation_id, is_tombstone, payload_hash, service_evidence_key` |
| `public.service_materialization_generations` | Core | 6 | `activated_at, generation_id, observed_at, scope_id, service_id, status` |
| `public.changed_since_key_state` | Ledger | 4 | `fact_category, fact_kind, scope_id, stable_fact_key` |
| `public.changed_since_link_deltas` | Ledger | 11 | `classification, current_fact_kind, current_state, current_tombstoned, fact_category, generation_id, prior_fact_kind, prior_generation_id, prior_state, scope_id, stable_fact_key` |
| `public.changed_since_links` | Ledger | 9 | `content_entities_keys, delta_rows, digest_version, facts_keys, files_keys, generation_id, link_kind, prior_generation_id, scope_id` |
| `public.changed_since_scope_cursor` | Ledger | 4 | `digest_version, scope_id, state_activation_seq, state_generation_id` |

Probe checks: `relkind IN ('r', 'p')`, `has_column_privilege(..., 'SELECT')`
on all 73 columns, and `fact_records.payload` is `pg_catalog.jsonb`
(`fact_work_items.failure_details` is `TEXT NULL`, NOT `jsonb`).
`changed_since_activations` and `changed_since_link_bucket_counts` from
migration `136` are never read and stay excluded.

## 4. Nil-DB trap & routing seam

- **Nil-DB trap:** All three upstream handlers parse query parameters (`400`)
  before checking nil stores (`changed_since.go:58-75`, `generations.go:78-109`,
  `service_changed_since.go:52-69`). `serveFreshnessLocalAs` MUST fail closed
  with dest local `503` (no `Retry-After`, zero core contact) whenever
  `s.core == nil || lane.library == nil || !lane.dbReady`.
- **Routing seam (required Wave 1A/2B change):** `api/freshness_wave.go` stays
  frozen (`TestFreshnessWaveFrozen`). Update `registerFreshnessWave` (currently
  calling `s.freshnessTerminatedHandler(entry.Path)`) to dispatch through the new
  `s.freshnessWaveTerminal(entry)` seam (`api/wave_compute_terminal.go`) ->
  `s.serveFreshnessRouted` in new `api/freshness_compute.go` (OFF ->
  `freshnessTerminatedHandler(entry.Path)`, ON -> `serveFreshnessLocal`,
  textually separate for `api/zerocore_census_test.go`). Trailing-slash
  spellings return `404` from `coreserve` mux matching core.

## 5. Digest pin set (`internal/freshnessread/grants_pin_test.go`)

Pin `coreserve v0.9.3`, `eshu/go v0.0.0-20261206054943-17d640193f8d`, and
SHA-256 digests of the 21 directly reachable upstream `.go` files (or 25 total
when all 9 non-test `internal/query/freshness/*.go` files are pinned under a
whole-package directory guard): `serve_router.go`, `serve_adapters_data.go`,
`handler.go`, 5 directly reachable (or all 9 non-test)
`internal/query/freshness/*.go` files, 10 `internal/storage/postgres/*` files,
and 3 `freshness/links/*.go` files, plus the 9 migrations (`001`, `002`,
`003`, `005`, `006d`, `025`, `026`, `126`, `136`).

## 6. Rollback

Unset `ESHU_API_FRESHNESS_COMPUTE`; all three routes return to
`serveFreshnessTerminated` with zero DB/schema migration.

## Post-#778 / Post-#788 / Post-#793 `poolbudget` reconciliation note

Following PR `#778` (Wave 2A `cloud`, `evidence`, and `infra` reader pools, consumers 24–26, `PrimaryDefaultDemand() = 79`), PR `#788` (Wave 2B `replatforming` reader pool, 27th consumer, `ReplatformingReadConns = 2`, `PrimaryDefaultDemand() = 81`), and PR `#793` (Wave 2B `ci-cd` reader pool, 28th consumer, `CicdReadConns = 2`, `PrimaryDefaultDemand() = 83`), adding `internal/freshnessread` (`FreshnessReadConns = 2`, `MinMaxConns = 2`) via `postServicesPrimaryLineTerms` as the **29th** primary-line consumer raises `PrimaryDefaultDemand()` from `83` to **`85`** per replica against `PrimaryPerReplicaShare() = 124` (`39` spare per replica; `922 / 1000` server connections on `1 + 1` replicas; on `2 + 1` replicas `85 > 82` refuses at `1007 > 1000` while `82` passes at `998`).
