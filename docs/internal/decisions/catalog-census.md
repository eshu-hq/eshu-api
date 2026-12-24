# Catalog read census (epic #69, P0)

P0 record for `GET /api/v0/catalog` (eshu-hq/eshu-api#198, part of epic
#69), taken against `eshu-api` `origin/main` `abdb2687`. At that pin the
route still forwards to the core origin: `api/d4_wave.go:102` lists it in
`d4Wave` (`Family: "repositories"`, `Serve: d4ServeGated`), `d4FamilyTerminal`
(`api/d4_family_terminal.go:16-17`) routes the family to
`repositoriesWaveTerminal` (`api/repositories_compute.go:166-191`), and
`repositoriesWaveTerminal` intentionally falls through to `default: return s.serveD4Terminated`
for `/api/v0/catalog` (comment at `api/repositories_compute.go:58-60`).
This record changes no code and claims no compute ownership (ADR-0002
section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

Dual-store (Neo4j/NornicDB + PostgreSQL) read. No writes, no transactions,
no audit appends, and no work-item claims.

| Issue | Route | Capability | Handler (`pin:`) | Store class | Statements per request |
|---|---|---|---|---|---|
| #198 | `GET /api/v0/catalog` | `platform_impact.catalog` (`query/repository/catalog.go:18`) | `(*Handler).listCatalog` (`query/repository/catalog.go:86-150`) | Neo4j + PG | 3–9 Cypher + 1–2 PG SELECT |

Router wiring: `newCoreReadRouterBase` (`pin: query/serve_router.go:146-158`)
wires `router.Repositories` with `Neo4j: graphReader`, `Content: contentReader`,
and `ServiceCatalogCorrelations: service.NewPostgresServiceCatalogCorrelationStoreWithReadStore(reader)`.

## Binding arbiter ruling (Option 1A)

- **Reuse `internal/repositoriesread`:** Zero new PostgreSQL reader role,
  zero new DSN, and zero new `poolbudget` term (`repositoriesread` stays
  the 11th primary-line consumer at default 2; `PrimaryDefaultDemand()`
  remains `55` of `124`).
- **Dedicated compute flag:** Gate `/api/v0/catalog` behind its own flag,
  `ESHU_API_CATALOG_COMPUTE` (default OFF), NOT `ESHU_API_REPOSITORIES_COMPUTE`.
  This lets ops-qa enable `#198` alone without flipping the ten
  `/api/v0/repositories/*` routes in `repositoriesWaveTerminal`.
- **Dual-store readiness mandatory (`needsDB = true`):** The catalog local
  terminal MUST require BOTH `repositoriesGraphReady && repositoriesDBReady`
  before calling the library mux, failing closed with the local `503`
  otherwise. With a nil DB, `ContentReader.ListWorkloadIdentities`
  silently returns `(nil, false, nil)` (`pin: query/content_reader_repository_catalog.go:78-80`)
  and `enrichCatalogWorkloadsFromCorrelations` swallows correlation-store
  errors (`pin: query/repository/catalog.go:316-319`), so a DB-nil mux
  would silently serve degraded `200` responses missing identity-only
  workloads and service-catalog enrichment (`tier`, `category`, `domain`).
- **Zero grant delta, +7 digest pins:** Every PostgreSQL table and column
  read by `#198` is already a 100% subset of `internal/repositoriesread.Grants()`
  (`internal/repositoriesread/grants.go:157-215`). The flip leaf changes no
  SQL grants and appends 7 catalog/correlation source files to
  `internal/repositoriesread/grants_pin_test.go` (75 -> 82 pinned files).
- **Vehicle:** Existing repositories `coreserve.NewCoreServeMux` at pinned
  `v0.8.2` (built whenever `ESHU_API_REPOSITORIES_COMPUTE` OR
  `ESHU_API_CATALOG_COMPUTE` is ON). No upstream PR is required.

## Neo4j Cypher statements (9 pure reads)

All 9 Cypher statements reachable from `(*Handler).listCatalog` are pure
reads (`MATCH ... RETURN`), contain zero write keywords, and require zero
adapter delta over `internal/graphread`:

| # | Statement / symbol (`pin:`) | When executed | Purpose |
|---|---|---|---|
| C1 | Inline `MATCH (r:Repository) RETURN ... ORDER BY r.name, r.id LIMIT $limit` (`query/repository/catalog_page.go:45-50`) | Always (graph path) | Bounded repository page (`limit+1` truncation probe) |
| C2 | `RepositoryDependencyEdgeCountCypher` (`query/repository/dependency_edge_unscoped.go:25`) | Always (unscoped `is_dependency` pre-pass) | Whole-graph `DEPENDS_ON` cardinality probe |
| C3 | `RepositoryDependencyGroupSizeCypher` (`query/repository/dependency_edge_cap.go:30-35`) | When C2 count exceeds limit or is unknown | Per-source `DEPENDS_ON` group-size cap |
| C4 | `RepositoryDependencyGroupedEdgeCypher` (`query/repository/dependency_edge_unscoped.go:103-108`) | When C2 count > 0 (or unknown and C3 group limit > 0) | Grouped `Repository -[:DEPENDS_ON]-> Repository` edges |
| C5 | `catalogWorkloadBaseCypher` (`query/repository/catalog_workload_environments.go:34-41`) | Always | Bounded `Workload` base page (`limit+1`) |
| C6 | `CatalogWorkloadRepoCypher` (`query/repository/catalog_workload_environments.go:64-71`) | When C5 returns `>= 1` workload id | Defining `Repository` per workload (`WHERE w.id IN $ids`) |
| C7 | `CatalogWorkloadInstanceEnvironmentCypher` (`query/repository/catalog_workload_environments.go:75-82`) | When C5 returns `>= 1` workload id | `WorkloadInstance` counts and environments per workload |
| C8 | `CatalogWorkloadEvidenceEnvironmentCypher` (`query/repository/catalog_workload_environments.go:94-100`) | When C5 returns `>= 1` workload id | Deployment-evidence `Environment` nodes per workload |
| C9 | `CatalogWorkloadSiblingCypher` (`query/repository/catalog_workload_environments.go:123-130`) | When C5 returns `>= 1` workload id | `SAME_NAME` sibling count per workload |

All 9 statements join the `graphread` write-token scanner corpus in the
implementation leaf.

Note on `h.Neo4j == nil`: when `Neo4j` is nil, `listCatalog` falls back to
`listCatalogRepositoriesFromContent` (`pin: query/repository/catalog.go:103-114`),
returning a degraded `200` with empty `workloads`/`services` and a
limitation note. Requiring `repositoriesGraphReady` at the dest seam
prevents this silent downgrade.

## PostgreSQL statements and columns (2 autocommit SELECTs)

Both statements execute sequentially in autocommit mode (zero
transactions, zero custom SQL functions — built-ins only: `coalesce`,
`jsonb_array_elements_text`, `cardinality`, `ANY`, JSONB operators):

| # | Statement (`pin:`) | Trigger | Tables and columns referenced |
|---|---|---|---|
| Q1 | `(*ContentReader).ListWorkloadIdentities` (`query/content_reader_repository_catalog.go:74-97`) | Always (`listCatalogWorkloads` -> `listCatalogWorkloadIdentitiesFromContent`, `catalog.go:179`) | `fact_records`: `scope_id, payload, fact_kind, is_tombstone`; `ingestion_scopes`: `scope_id, payload, scope_kind` |
| Q2 | `ListServiceCatalogCorrelationsQuery` (`query/service/catalog_correlations.go:190-220`) | When assembled `workloads` has `>= 1` non-empty `RepoID` (`enrichCatalogWorkloadsFromCorrelations`, `catalog.go:289-315`) | `fact_records`: `fact_id, payload, scope_id, generation_id, fact_kind, is_tombstone`; `ingestion_scopes`: `scope_id, active_generation_id`; `scope_generations`: `scope_id, generation_id, status` |

### Grant manifest check (0 grant delta)

Union of columns read by Q1 + Q2:

| Table | Columns read by #198 | Already in `internal/repositoriesread.Grants()` (`internal/repositoriesread/grants.go`)? |
|---|---|---|
| `public.fact_records` (6) | `fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id` | Yes — subset of 16 granted columns (`grants.go:168-170`) |
| `public.ingestion_scopes` (4) | `active_generation_id, payload, scope_id, scope_kind` | Yes — subset of 5 granted columns (`grants.go:180-182`) |
| `public.scope_generations` (3) | `generation_id, scope_id, status` | Yes — subset of 11 granted columns (`grants.go:204-206`) |

SQL functions needing `EXECUTE`: none. Row-level security: none in pinned
migrations `001_ingestion_scopes.sql`, `002_scope_generations.sql`,
`003_fact_records.sql`.

### Digest-pin additions (`internal/repositoriesread/grants_pin_test.go`)

`content_reader_repository_catalog.go`, `serve_router.go`, and migrations
`001`–`003` are already pinned in `internal/repositoriesread/grants_pin_test.go`.
Flipping `#198` adds the 7 unpinned catalog/correlation sources to
`pinnedCensusSources` (and the dispatch sources to `legDispatchSources`):

1. `internal/query/repository/catalog.go`
2. `internal/query/repository/catalog_page.go`
3. `internal/query/repository/catalog_workload_environments.go`
4. `internal/query/repository/dependency_cluster.go`
5. `internal/query/repository/dependency_edge_unscoped.go`
6. `internal/query/repository/dependency_edge_cap.go`
7. `internal/query/service/catalog_correlations.go`

## Parameters and auth matrix

Query parameter (`pin: query/repository/catalog.go:412-421`):

- `limit`: integer, default `2000` (`defaultCatalogLimit`), max `5000`
  (`maxCatalogLimit`). Non-positive or unparseable values silently default
  to `2000`; values `> 5000` silently clamp to `5000`. Never returns `400`.

Auth gate: untouched `d4ReadGate` (`api/d4_terminate.go:114-139`).

| Credential class | `ESHU_API_CATALOG_COMPUTE` OFF | `ESHU_API_CATALOG_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `GET /api/v0/catalog` is
`scopedRouteGrantBound` (`pin: query/auth_scoped_routes_completeness.go:110`,
`query/auth/scoped_routes.go:24`). Scoped filtering stays core's on the
relay lane; shared-key callers resolve to `AllScopes` locally.

## Environment keys

- **New dest key:** `ESHU_API_CATALOG_COMPUTE` (default OFF).
- **Existing dest keys reused:** `ESHU_API_REPOSITORIES_READ_DSN`,
  `ESHU_API_REPOSITORIES_READ_MAX_CONNS` (default 2),
  `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`, shared
  API key, and `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `catalog.go` reads no environment
  variables; `CoreServeDeps.Getenv` keeps the repositories boot's filtered
  allowlist unchanged.

## Consistency, time bounds, and pool cost

- **Consistency:** Eventual dual-store read (primary-pinned PG + Neo4j), no
  cross-store or cross-statement snapshot. Graph workload rows and PG
  identity/correlation rows can see slightly different generations during
  active ingestion (existing core behavior).
- **Silent degradation traps:**
  - Nil `Neo4j` downgrades to content-only `200` (empty workloads/services).
  - Nil `DB` silently omits identity-only workloads (`ListWorkloadIdentities`
    returns empty) and service-catalog enrichment (`enrichCatalogWorkloadsFromCorrelations`
    swallows store errors).
  - Both traps are blocked by requiring `repositoriesGraphReady && repositoriesDBReady`
    (`needsDB = true`) at the dest seam.
- **Time bounds:** Bounded by `RepositoriesRequestBudget` (30 s,
  `api/repositories_compute.go:76`) and `graphread` per-statement 10 s
  `ReadTimeout`. Note: up to 9 sequential Cyphers + 2 sequential PG
  SELECTs share the 30 s budget.
- **Pool cost:** At most 1 PG connection at a time (sequential Q1, Q2) on
  the existing `internal/repositoriesread` pool (`DefaultMaxConns = 2`) and
  1 graphread slot at a time on the shared `graphread.QueryRunner`. Zero
  new `poolbudget` term (`PrimaryDefaultDemand()` stays `55` of `124`).

## Error shapes

| Status | When | Body |
|---|---|---|
| `401` | Gate (`d4ReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/catalog/` | Plain text `404 page not found` from library mux |
| `500` | Unclassified graph failure or `ListWorkloadIdentities` PG failure | Fixed message via `writeReadFailure` (`{"error", "detail"}` or envelope) |
| `503` | Seam: library nil, `!repositoriesGraphReady`, `!repositoriesDBReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `503` / `504` | Graph outage (503 + `Retry-After`) or graph statement deadline (504) | Core `WriteGraphReadError` via `graphread.CoreGraphError` |
| `499` | Caller cancelled request | `tracing.ServerFailureEnvelope` |

Note: a PG failure in `ListServiceCatalogCorrelations` (Q2) does NOT return
`500`; `enrichCatalogWorkloadsFromCorrelations` swallows it and returns
unenriched workloads (`pin: query/repository/catalog.go:316-319`).

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request | Expected |
|---|---|---|
| Seeded full dual-store | `GET /api/v0/catalog` (with seeded repos, `DEPENDS_ON`, workloads, instances, evidence envs, `SAME_NAME` siblings, PG `reducer_workload_identity`, PG `reducer_service_catalog_correlation`) | `200`, populated `repositories` (`is_dependency`), `workloads` (merged graph + `identity_only`, `tier`/`category`/`domain`), `services`, `counts` |
| Empty stores | `GET /api/v0/catalog` | `200`, empty arrays, zero counts |
| Limit bounds | `?limit=1` (truncation); `?limit=0` (defaults 2000); `?limit=99999` (clamps 5000); `?limit=abc` (defaults 2000) | `200` |
| Trailing slash | `GET /api/v0/catalog/` | `404` plain text |
| Unready DB / unready Graph | Flag ON with `!repositoriesDBReady` or `!repositoriesGraphReady` | Dest local `503` (never degraded `200`, never relay) |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |
| Flag isolation | `ESHU_API_CATALOG_COMPUTE=1` with `ESHU_API_REPOSITORIES_COMPUTE=0` | `/api/v0/catalog` local; `/api/v0/repositories` still forwards |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/catalog-census.md`) | None |
| L1 | `ESHU_API_CATALOG_COMPUTE` flag, `/api/v0/catalog` case in `repositoriesWaveTerminal` (`needsDB = true`), boot trigger (`repositoriesCompute || catalogCompute`), +7 digest pins in `internal/repositoriesread/grants_pin_test.go`, Cypher scanner entries, differential & live dual-store proof | L0 |

Rollback: unset `ESHU_API_CATALOG_COMPUTE`. The route returns to
`serveD4Terminated` with no role or schema changes.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens no pool and no graph driver unless
`ESHU_API_REPOSITORIES_COMPUTE` is separately enabled.

1. **Existing `repositoriesread` role & DSN:** Verify
   `eshu_api_repositories_read` holds `internal/repositoriesread.Grants()`
   and `ESHU_API_REPOSITORIES_READ_DSN` + `ESHU_API_GRAPH_READ_*` are wired
   before enabling `ESHU_API_CATALOG_COMPUTE=1`.
2. **Pool budget:** Cleared for ops-qa (2026-12-05 re-census: `55` of `124`,
   zero new term). ops-prod remains uncensused.
3. **Flag-ON live proof:** Zero core-origin calls plus both `eshu-api`
   PostgreSQL and graph store spans (ADR-0002 section 1).

## Not verified

- Production-scale query plans and end-to-end latency for the 9-Cypher +
  2-PG chain inside the 30 s `RepositoriesRequestBudget`.
- Live byte parity against ops-qa core-api.
- Core-side verdicts for relayed scoped/OIDC/session callers.
