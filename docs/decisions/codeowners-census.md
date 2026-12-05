# Codeowners ownership read census (epic #69, P0)

P0 record for `GET /api/v0/codeowners/ownership` (eshu-hq/eshu-api#205,
part of epic #69), taken against `eshu-api` `origin/main` `abdb2687`. At
that pin the route still forwards to the core origin:
`api/w8bnarrow_wave.go:121` lists it in `w8bNarrowWave`
(`Family: "codeowners"`, `Serve: w8bNarrowServeGated`), registered inside
`w8bNarrowReadGate` (`api/w8bnarrow_terminate.go:117`) directly onto
`serveW8bNarrowTerminated` (`api/w8bnarrow_wave.go:135-142`). This record
changes no code and claims no compute ownership (ADR-0002 section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

Dual-store (Neo4j/NornicDB + PostgreSQL) read. Zero writes, zero
transactions, zero audit appends, and zero work-item claims.

| Issue | Route | Capability | Handler (`pin:`) | Store class | Statements per request |
|---|---|---|---|---|---|
| #205 | `GET /api/v0/codeowners/ownership` | `codeowners.ownership.list` (`query/codeowners/ownership.go:20`) | `(*Handler).ListOwnership` (`query/codeowners/ownership.go:81-214`) | Neo4j + PG | 1–4 Cyphers + 1 PG SELECT |

Router wiring: `completeCoreReadRouter` (`pin: query/serve_router.go:340-345`)
wires `router.CodeownersOwnership` with `Neo4j: graphReader` and
`Correlations: service.NewPostgresServiceCatalogCorrelationStoreWithReadStore(reader)`.

## Binding arbiter ruling (Option 3A)

- **Dedicated least-privilege reader package `internal/codeownersread`:**
  - Role: `eshu_api_codeowners_read` (`SELECT`-only on the exact 11
    columns across 3 tables below; no `repositoriesread` or `findingsread`
    widening).
  - DSN env var: `ESHU_API_CODEOWNERS_READ_DSN` (ceiling env var
    `ESHU_API_CODEOWNERS_READ_MAX_CONNS`, `DefaultMaxConns = 2`,
    `PoolName = "codeowners_read"`).
  - `poolbudget`: joins `internal/poolbudget/primary.go` as the **21st
    primary-line consumer** (after `#751` semantic-search, `#766`
    work-items and service-catalog, `#762` manifest, `#764` correlations,
    and `#765` incidents claimed terms 15–20, and ahead of `#399`
    `compareread` as the 22nd and final term; `+2`, bringing the 21-term
    prefix from `67` to `69 <= 124` and the full 22-term
    `PrimaryDefaultDemand()` to `71 <= 124`, leaving `53` connections per
    replica to spare on ops-qa, `894` of `1000` on `1 + 1` replicas, and
    `965` of `1000` on `2 + 1` replicas where `71 <= 82`).
  - Digest-pinned source test over the codeowners + correlation SQL files
    and migrations `001`–`003`.
- **Dedicated compute flag:** `ESHU_API_CODEOWNERS_COMPUTE` (default OFF),
  one `case "/api/v0/codeowners/ownership":` in `w8bNarrowWaveTerminal`
  behind untouched `w8bNarrowReadGate`.
- **Mandatory dual-store readiness (`dbReady && graphReady`):** The dest
  seam MUST require BOTH `dbReady` and `graphReady` before invoking the
  library mux, answering local `503` otherwise (see boxed-nil trap below).
- **Vehicle:** `coreserve.NewCoreServeMux` at pinned `v0.8.2` over the
  probed `internal/codeownersread` pool and shared `graphread.QueryRunner`.
  No upstream PR is required.

## Neo4j Cypher statements (pure reads)

All Cypher queries live in `pin: query/codeowners/ownership_cypher.go`,
share the handler's single 10 s `queryCtx` (`codeownersOwnershipReadTimeout = 10 * time.Second`,
`query/codeowners/ownership.go:23,145-146`), are pure `MATCH ... RETURN`
reads, and scan clean under `internal/graphread.WriteFindings`:

| # | Builder (`pin:`) | Method & count | Purpose |
|---|---|---|---|
| C1 | `OwnershipCyphers` without cursor (`ownership_cypher.go:59-75`) | `Run`, 1 query | Initial page of `(repo:Repository {id: $repo_id})-[rel:DECLARES_CODEOWNER]->(team:CodeownerTeam)` ordered by `(order_index, pattern, owner_ref)` (`LIMIT $limit`) |
| C2–C4 | `OwnershipCyphers` with cursor (`ownership_cypher.go:77-101`) | `Run`, 3 sequential queries | Three disjoint keyset-suffix predicates (`order_index >`, `order_index = AND pattern >`, `order_index = AND pattern = AND team.ref >`) merged in Go |
| C5 | `LastMatchOwnerCypher` (`ownership_cypher.go:136-143`) | `RunSingle`, 0 or 1 query | Fallback when `ListServiceCatalogCorrelations` yields no `"exact"`/`"derived"` manifest owner (`ORDER BY rel.order_index DESC, team.ref ASC LIMIT 1`) |

Zero adapter delta over `internal/graphread` (`Run` + `RunSingle` already
implemented). All 5 Cypher renderings join the `graphread` write-token
scanner corpus in the implementation leaf.

## PostgreSQL statements and columns (1 autocommit SELECT)

One autocommit `SELECT` runs per request inside
`resolveEffectiveRepositoryOwner` (`pin: query/codeowners/ownership_precedence.go:61-86`):

- **Statement:** `ListServiceCatalogCorrelationsQuery`
  (`pin: query/service/catalog_correlations.go:190-220`).
- **Transactions / functions / RLS:** Zero transactions, zero custom SQL
  functions (built-ins `COALESCE`, `cardinality`, `ANY`, and JSONB
  operators `->>`, `->`, `?`, `?|`), zero row-level security in pinned
  migrations `001`–`003`.

### Grant manifest (`internal/codeownersread`)

`USAGE` on schema `public`, then column `SELECT` only (3 tables, 11
columns total):

| Table | Columns (11 total) |
|---|---|
| `public.fact_records` (6) | `fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id` |
| `public.ingestion_scopes` (2) | `active_generation_id, scope_id` |
| `public.scope_generations` (3) | `generation_id, scope_id, status` |

Plus the sibling schema-probe rows (`coreserve.AdminMutationSchemaProbeGrants`:
`USAGE` on `public`, `SELECT` on `eshu_schema_migrations`) if the reader
follows the sibling live fixture convention.

## Critical trap: boxed-nil `ServiceCatalogCorrelationStore`

In `pin: query/serve_router.go:342`, `BuildCoreRouter` unconditionally
assigns a value-typed struct to the interface field:

```go
Correlations: service.NewPostgresServiceCatalogCorrelationStoreWithReadStore(reader),
```

When `CoreServeDeps.DB == nil`, `reader` is `nil`, but `h.Correlations`
holds a non-nil interface value (`PostgresServiceCatalogCorrelationStore{reader: nil}`).
Inside `resolveEffectiveRepositoryOwner`
(`pin: query/codeowners/ownership_precedence.go:67`), `if correlations != nil`
evaluates to `true`, calls `ListServiceCatalogCorrelations`, hits
`if s.DB == nil && s.reader == nil` (`pin: query/service/catalog_correlations.go:88-89`),
and returns an error — causing the handler to answer `500`
(`resolve effective repository owner failed`, `ownership.go:35,189`).

Therefore, the dest seam MUST enforce BOTH `dbReady && graphReady` and
answer local `503` before reaching the library whenever either store is
unready.

## Parameters and auth matrix

Query parameters (`pin: query/codeowners/ownership.go:104-116,218-258`):

| Parameter | Domain / default | Invalid input behavior |
|---|---|---|
| `repository_id` | Required non-empty string | `400 Bad Request` (`repository_id is required`) |
| `limit` | Integer `1..200`, default `50` | `400 Bad Request` (`limit must be between 1 and 200`) |
| `after_order_index`, `after_pattern`, `after_ref` | Optional 3-part keyset cursor; all three or none; `after_order_index >= 0` | `400 Bad Request` on partial cursor or negative/non-int `after_order_index` |

Auth gate: untouched `w8bNarrowReadGate` (`api/w8bnarrow_terminate.go:117`).

| Credential class | `ESHU_API_CODEOWNERS_COMPUTE` OFF | `ESHU_API_CODEOWNERS_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `GET /api/v0/codeowners/ownership` is
`scopedRouteGrantBound` (`pin: query/auth_scoped_routes_completeness.go:119`,
`query/auth/scoped_routes.go:31`). Ungranted repositories return a bounded
empty page without reading either store (`ownership.go:125-129`); those
verdicts stay core's on the relay lane. Shared-key callers resolve to
`AllScopes` locally.

## Environment keys

- **New dest keys:** `ESHU_API_CODEOWNERS_COMPUTE` (default OFF),
  `ESHU_API_CODEOWNERS_READ_DSN`, `ESHU_API_CODEOWNERS_READ_MAX_CONNS`
  (default 2).
- **Existing dest keys reused:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`,
  shared API key, `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `CoreServeDeps.Getenv` passes an
  empty allowlist.

## Consistency, time bounds, and pool cost

- **Consistency:** Eventual dual-store read (primary-pinned PG + Neo4j),
  no cross-store transaction. Service-catalog manifest correlations
  (`exact`/`derived` outcome) take precedence over last-match-wins
  CODEOWNERS rules (`ownership_precedence.go:40-56`).
- **Time bounds:** Handler creates one shared `queryCtx` with
  `codeownersOwnershipReadTimeout = 10 * time.Second` (`ownership.go:145-146`)
  covering BOTH the `OwnershipCyphers` graph reads AND
  `resolveEffectiveRepositoryOwner` (PG correlation SELECT + optional
  `LastMatchOwnerCypher`). Dest seam adds the standard 30 s budget.
- **Pool cost:** At most 1 PG connection per request on `internal/codeownersread`
  (`DefaultMaxConns = 2`, 21st `poolbudget` term: 21-term prefix
  `67 -> 69 <= 124`, ahead of 22nd and final `compareread` `69 -> 71 <= 124`,
  `53` spare on ops-qa, `894` of `1000` on `1+1`, `965` of `1000` on `2+1`) and 1 graphread slot at a time on the shared `graphread.QueryRunner`.

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Missing `repository_id`, `limit` outside `1..200`, partial cursor, or negative/non-int `after_order_index` | `{"error": "Bad Request", "detail": "..."}` (or envelope) |
| `401` | Gate (`w8bNarrowReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/codeowners/ownership/` | Plain text `404 page not found` from library mux |
| `500` | Unclassified graph failure or PG correlation store failure | Fixed `codeowners ownership graph read failed` / `resolve effective repository owner failed` (`ownership.go:34-35`) |
| `501` | Profile lacks `codeowners.ownership.list` (unreachable under `production`) | `unsupported_capability` contract error |
| `503` | Seam: library nil, `!dbReady`, `!graphReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `503` / `504` | Graph outage (503 + `Retry-After`) or graph deadline (504) | `querycontract.WriteGraphReadError` (`ownership.go:158,186`) via `graphread.CoreGraphError` |
| `499` | Caller cancelled | `tracing.ServerFailureEnvelope` |

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request | Expected |
|---|---|---|
| Manifest-precedence owner | `GET /api/v0/codeowners/ownership?repository_id=repo-a` (seeded `DECLARES_CODEOWNER` + active `exact` PG correlation) | `200`, `effective_owner.source == "service_catalog"` |
| CODEOWNERS fallback owner | `GET /api/v0/codeowners/ownership?repository_id=repo-b` (seeded `DECLARES_CODEOWNER`, no `exact`/`derived` correlation) | `200`, `effective_owner.source == "codeowners"` (highest `order_index`, lowest `team.ref`) |
| Cursor pagination (3-query path) | `?repository_id=repo-a&limit=1` -> follow `next_cursor` (`after_order_index`, `after_pattern`, `after_ref`) | `200`, deterministic next page |
| Empty repo | `?repository_id=repo-empty` | `200`, `ownership: []`, zero-value `effective_owner` |
| Invalid inputs (`400`) | Missing `repository_id`; `limit=0`; `limit=201`; partial cursor; `after_order_index=-1` | `400` |
| Trailing slash | `GET /api/v0/codeowners/ownership/` | `404` plain text |
| Unready DB or Graph | Flag ON with `!dbReady` OR `!graphReady` | Dest local `503` (never boxed-nil `500`, never relay) |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/decisions/codeowners-census.md`) | None |
| L1 | `internal/codeownersread` (11-column grant manifest, boot probe, digest pin, `storespans`, 21st `poolbudget` term `67 -> 69`, ahead of 22nd and final `compareread` `69 -> 71`), `ESHU_API_CODEOWNERS_COMPUTE`, `/api/v0/codeowners/ownership` case in `w8bNarrowWaveTerminal` (`dbReady && graphReady`), Cypher scanner entries, differential + live dual-store least-privilege & store-span proofs | L0 |

Rollback: unset `ESHU_API_CODEOWNERS_COMPUTE`. The route returns to
`serveW8bNarrowTerminated` and no pool opens at boot.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens neither the PG pool nor Neo4j.

1. **Grant first, deploy second:** Provision `eshu_api_codeowners_read` on
   the primary with `USAGE` on `public` and the 11 column `SELECT` grants
   before setting `ESHU_API_CODEOWNERS_READ_DSN`.
2. **Pool budget:** Cleared for ops-qa (`71` of `124` across all 22
   primary-line consumers including `#399` `compareread`, spare `53`,
   `894` of `1000` on `1+1`, `965` of `1000` on `2+1`, 2026-12-05
   re-census after terms 15–20 landed in `#751`, `#766`, `#762`, `#764`,
   and `#765`). ops-prod remains uncensused.
3. **Graph read consent & config:** Add `ESHU_API_CODEOWNERS_COMPUTE` to
   the authorized graph-read flag set (`internal/graphread/doc.go`).
4. **Flag-ON live proof:** Zero core-origin calls plus both `eshu-api`
   PostgreSQL and graph store spans (ADR-0002 section 1).

## Not verified

- Production-scale query plans for `ListServiceCatalogCorrelationsQuery`
  when `fact.payload->'candidate_repository_ids' ? $5` runs on large
  `fact_records`.
- Live byte parity against ops-qa core-api.
- Core-side verdicts for relayed scoped/OIDC/session callers.
