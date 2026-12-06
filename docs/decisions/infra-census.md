# Infra family read census (epic #69, Wave 2C)

Census and architecture record for the four Wave 2C `infra` D4-wave routes
(`eshu-hq/eshu-api#235`, `#236`, `#428`, `#429`; epic `#69`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.1`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Route classification and store topology

All four routes are mounted by `coreserve.NewCoreServeMux` at `v0.9.1`
and are pure reads (zero writes, zero transactions, zero audit appends,
zero work-item claims). They split cleanly into two runtime store classes:

| Issue | Route | Flag (default OFF) | Handler (`pin:`) | Store class |
|---|---|---|---|---|
| #235 | `GET /api/v0/infra/resources/count` | `ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` | `InfraHandler.countInfraResources` (`query/infra_resource_aggregates_handler.go`) | Dual-store: PostgreSQL (`internal/infraread`) + Neo4j (`internal/graphread`) |
| #236 | `GET /api/v0/infra/resources/inventory` | `ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE` | `InfraHandler.infraResourceInventory` (`query/infra_resource_aggregates_handler.go`) | Dual-store: PostgreSQL (`internal/infraread`) + Neo4j (`internal/graphread`) |
| #428 | `POST /api/v0/infra/relationships` | `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE` | `InfraHandler.getRelationships` (`query/infra_relationship_filter.go`) | Neo4j-only (`DB: nil`, zero PostgreSQL pools) |
| #429 | `POST /api/v0/infra/resources/search` | `ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE` | `InfraHandler.searchResources` (`query/infra.go`) | Neo4j-only (`DB: nil`, zero PostgreSQL pools) |

Sibling D4 `infra` routes: `POST /api/v0/relationships/catalog` (`#433`,
`ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE`) and `POST
/api/v0/relationships/edges` (`#434`,
`ESHU_API_RELATIONSHIPS_EDGES_COMPUTE`) are wired dark-by-default over
`graphread` (`"relationships graph read"`, `30s`
`WaveComputeRequestBudget` with `Retry-After: 1` `503` on expiry,
fail-closed `503` unconfigured, flag-OFF rollback to `serveD4Terminated`;
census `docs/decisions/relationships-census.md`); `/api/v0/ecosystem/overview`
(`#219`) and `/api/v0/ecosystem/graph-summary` (`#407`) are wired
dark-by-default behind `ESHU_API_ECOSYSTEM_COMPUTE` (census
`docs/decisions/ecosystem-census.md`).

## Binding boot and pool topology

- **Two per-`*boot` weak-memoized muxes (`cmd/eshu-api/infra_boot.go`):**
  - **Dual-store aggregate mux (`#235`, `#236`):** shares one
    `internal/infraread` PostgreSQL pool (`infra_read_pool` closer) and
    the shared `graphread.QueryRunner` (`WithCoreCallerDeadline().WithSpanName("infra graph read")`).
    Wired only when BOTH `dbReady && graphReady` hold: if either
    PostgreSQL or Neo4j is unconfigured or fails its boot probe, the
    wirer returns a non-empty `missing` list so the route fails closed
    locally with `503` (never silently downgrading `#235/#236` to a
    full-graph scan when PostgreSQL is unready).
  - **Neo4j-only graph mux (`#428`, `#429`):** mounts with `DB: nil` and
    the shared `graphread.QueryRunner` (`WithCoreCallerDeadline().WithSpanName("infra graph read")`).
    When only `#428` and/or `#429` are ON (and `#235/#236` are OFF),
    boot NEVER reads `ESHU_API_INFRA_READ_DSN` or
    `ESHU_API_INFRA_READ_MAX_CONNS`, reserves zero primary-line
    PostgreSQL connections, and opens zero PostgreSQL pools. Wired only
    when `graphReady` holds.
- **Dedicated least-privilege reader package `internal/infraread`:**
  - Env vars: `ESHU_API_INFRA_READ_DSN` (secret) and
    `ESHU_API_INFRA_READ_MAX_CONNS` (`DefaultMaxConns = 2`,
    `MinMaxConns = 2`, `PoolName = "infra_read"`,
    `ReadSpanName = "infra read"`, suggested role `eshu_api_infra_read`).
  - `poolbudget`: pre-allocated as the **26th and final primary-line
    consumer** (`poolbudget.InfraReadDefaultMaxConns = 2`; full
    26-consumer `PrimaryDefaultDemand() = 79 <= 124`, leaving `45`
    connections per replica to spare on `1 + 1` replicas under the
    2026-12-05 QA environment re-census). Reserved once per `*boot` via
    `reservePrimaryLinePool("infra reader", cfg.MaxConns())`.
  - Primary-pinned via `adminwrite.OpenPinnedWith` +
    `codeflowread.WrapConnectorWithName(..., ReadSpanName)`.
  - Digest-pinned source test (`internal/infraread/grants_pin_test.go`)
    over `coreserve v0.9.1`, `eshu/go v0.0.0-20261205232949-4670f146b535`,
    and SHA-256 of all 19 censused upstream source/migration files.
- **`GraphDriven: false` and empty `Getenv` allowlist (`#429` safety):**
  - Both muxes pass `GraphBackend: coreserve.GraphBackendNeo4j`,
    `GraphDriven: false`, `Profile: coreserve.QueryProfile("production")`,
    `Getenv: func(string) string { return "" }`,
    `ScopedTokenResolver: nil`, and `GovernanceAudit: nil`.
  - In `pin: query/serve_adapters_core.go:141-160` and
    `pin: query/infra/fulltext/start.go:18-36`,
    `startCoreInfraSearchKeyRead` starts a background
    `fulltext.Readiness.Watch` goroutine on `context.Background()` only
    when `backend == GraphBackendNeo4j && graphDriven`. Keeping
    `GraphDriven: false` guarantees zero uncanceled background
    goroutines and zero driver traffic at boot.
  - Keeping `ESHU_INFRA_SEARCH_KEY_READ` off (via empty `Getenv`) keeps
    `POST /api/v0/infra/resources/search` on core's legacy Neo4j
    per-label `CALL { MATCH (n:Label) ... UNION ALL ... }` read path,
    so `graphread/cypher_scan.go` never rejects
    `CALL db.index.fulltext.queryNodes`.

## PostgreSQL census (`#235`, `#236` — 3 tables, 11 TEXT columns)

Verified directly against `pin: storage/postgres/infra/inventory/reader.go`,
`fence.go`, `backfill.go`, and `migrations/109_infra_resource_entities.sql`:

- `ReadModelReady` (`fence.go:151-156`, `175`) executes
  `SELECT EXISTS (SELECT 1 FROM infra_resource_entity_backfill_markers WHERE marker_name = $1) AND NOT EXISTS (SELECT 1 FROM infra_resource_entity_dirty_repos)`.
- `CountBuckets` (`reader.go:76-102`) and `DimensionBuckets`
  (`reader.go:105-136`) read `infra_resource_entities` with
  `whereClause()` (`reader.go:160-201`; `repo_id` is test-only via
  `export_test.go` and never bound on production requests).
- All 11 columns are `TEXT` (zero JSONB columns, zero views, zero SQL
  functions, zero writes). The PG 18 OID-based `pg_catalog` probe
  (`internal/infraread/probe.go`) verifies schema `USAGE`,
  `relkind IN ('r', 'p')`, and per-column `SELECT` on all 11 columns.

### Grant manifest (`internal/infraread.Grants()`)

`USAGE` on schema `public`, plus column-level `SELECT` on 11 columns across
3 tables:

| Relation | Kind | Cols | Columns |
|---|---|---|---|
| `public.infra_resource_entities` | table | 9 | `data_type, environment, kind, label, provider, resource_category, resource_service, resource_type, service_kind` |
| `public.infra_resource_entity_backfill_markers` | table | 1 | `marker_name` |
| `public.infra_resource_entity_dirty_repos` | table | 1 | `repo_id` |

## Neo4j Cypher census (read-only)

All Cypher statements reachable from `#235`, `#236`, `#428`, and `#429`
are pure `MATCH` / `CALL { ... UNION ALL ... }` reads running through
`graphread.QueryRunner.WithCoreCallerDeadline().WithSpanName("infra graph read")`
behind `graphread`'s runtime write-token scanner:

- `#235` / `#236`: graph-only labels (`CloudResource`,
  `TerraformStateResource`) and mixed-writer labels (`TerraformModule`,
  `TerraformOutput` filtered by `n.evidence_source = $graph_writer_evidence_source`),
  plus per-label `CALL { MATCH (n:Label) ... UNION ALL ... }` reads when
  the read model is not yet marked ready or when `category=cloud`.
- `#428`: per-label anchor lookup across `impactRelationshipAnchorLabels`
  (plus unlabeled fallback on miss) with bounded `OPTIONAL MATCH`
  outgoing/incoming edge collection filtered by `relationship_type`.
- `#429`: legacy per-label `CALL { MATCH (n:Label) ... UNION ALL ... }`
  free-text and structured search (`ESHU_INFRA_SEARCH_KEY_READ` off).

## Auth matrix and `#69` shared-key carve-out

Auth gate: untouched `d4ReadGate` (`api/d4_terminate.go`).

| Credential class | Flag OFF | Flag ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `ESHU_API_KEY` | `401` externally at `d4ReadGate` (zero core contact) | `401` externally at `d4ReadGate` (zero core contact; local `503 backend_unavailable` applies only to direct terminal calls) |

**`#69` shared-key identity-lookup and zero-audit carve-out:** both local
infra muxes mount with `ScopedTokenResolver: nil` and
`GovernanceAudit: nil`. They perform no PostgreSQL identity-token lookup
and write zero governance-audit rows, excluding three cases from byte
parity with core:

1. Identity store unavailable (`503` + `DecisionUnavailable` audit row on
   core vs local served).
2. Other identity-store resolution error (`401` + denial row on core vs
   local served).
3. Shared key also issued as a scoped token (scoped principal on core vs
   shared principal locally).

## Rollback, consent scope, and pre-live checks

Rollback: unset the relevant `ESHU_API_INFRA_*_COMPUTE` flag(s). Routes
return immediately to `serveD4Terminated` and open no pools or drivers
for disabled lanes.

Live-enablement prerequisites (dark merge is unblocked):

1. **Grant first, deploy second (`#235`, `#236` only):** provision
   `eshu_api_infra_read` on the primary with `internal/infraread.Grants()`
   before setting `ESHU_API_INFRA_READ_DSN`. (`#428` and `#429` require
   no PostgreSQL role or DSN.)
2. **Graph read consent scope:** shared `ESHU_API_GRAPH_READ_*`
   credential consent covers the QA environment only for `#235`, `#236`,
   `#428`, and `#429`; **production is not granted** and requires a
   separate production re-census and dedicated read-only graph credential
   before any production enablement.
3. **Pre-live environment parity checks:**
   - `ESHU_QUERY_PROFILE`: unset or `"production"` matching core-api
     (any other non-blank value refuses boot).
   - `ESHU_API_V0_SUNSET_DATE`: matches core-api.
   - `ESHU_SCOPED_TOKENS_FILE`: verify the shared `ESHU_API_KEY` value
     is absent from `ESHU_SCOPED_TOKENS_FILE` and its hash is absent
     from the identity token table; confirm operator alerting on
     `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`
     and owner acceptance of the `#69` carve-out.
   - `ESHU_INFRA_SEARCH_KEY_READ`: confirm core-api matches legacy search
     behavior (or re-evaluate fulltext procedure allowlisting and
     cancelable watcher lifecycle before enabling fulltext reads on
     `eshu-api`).
