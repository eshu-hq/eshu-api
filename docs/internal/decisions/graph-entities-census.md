# Graph entities inventory read census (epic #69, P0)

P0 record for `GET /api/v0/graph/entities` (eshu-hq/eshu-api#229, part of
epic #69), taken against `eshu-api` `origin/main` `abdb2687`. At that pin
the route still forwards to the core origin: `api/w8bnarrow_wave.go:113`
lists it in `w8bNarrowWave` (`Family: "graph_entities"`,
`Serve: w8bNarrowServeGated`), registered inside `w8bNarrowReadGate`
(`api/w8bnarrow_terminate.go:117`) directly onto `serveW8bNarrowTerminated`
(`api/w8bnarrow_wave.go:135-142`). This record changes no code and claims
no compute ownership (ADR-0002 section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

Neo4j/NornicDB-only read. Zero PostgreSQL queries, zero PG `poolbudget`
delta, zero writes, zero audit appends, and zero work-item claims.

| Issue | Route | Capability | Handler (`pin:`) | Store class | Statements per request |
|---|---|---|---|---|---|
| #229 | `GET /api/v0/graph/entities` | `platform_impact.context_overview` (`query/graph_entity_inventory.go:22`) | `(*GraphEntityInventoryHandler).listEntities` (`query/graph_entity_inventory.go:138-250`) | Neo4j only | 1 Cypher (counts only) or 2 Cyphers (counts + list); 0 PG |

Router wiring: `completeCoreReadRouter` (`pin: query/serve_router.go:306-309`)
wires `router.GraphEntityInventory = &GraphEntityInventoryHandler{Neo4j: graphReader, Profile: profile}`.

## Neo4j Cypher statements (2 pure reads)

All Cypher queries emitted by `GraphEntityInventoryHandler` are pure reads
and scan clean under `internal/graphread.WriteFindings`:

1. **`graphEntityKindCountsCypher`** (`pin: query/graph_entity_inventory_counts.go:17-28`):
   Always runs once per request. Emits 8 scalar `CALL { MATCH (n:<Label>) RETURN count(n) AS <key> }`
   subqueries followed by `RETURN services, repositories, libraries, container_images, environments, cloud_resources, identity_iam, networking`.
   The 8 labels come from the closed compile-time slice `graphEntityKinds`
   (`pin: query/graph_entity_inventory.go:63-72`):
   - `services` -> `Workload`
   - `repositories` -> `Repository`
   - `libraries` -> `Module`
   - `container_images` -> `ContainerImage`
   - `environments` -> `Environment`
   - `cloud_resources` -> `CloudResource`
   - `identity_iam` -> `ExternalPrincipal`
   - `networking` -> `SecurityGroupRule`
2. **`graphEntityKindListCypher`** (`pin: query/graph_entity_inventory.go:108-129`):
   Runs only when `kind` is supplied. Emits a pure `MATCH (n:<Label>) [WHERE ...] RETURN coalesce(n.id, '') AS id, coalesce(n.<nameProp>, '') AS name, <accountExpr> AS account ORDER BY name SKIP $offset LIMIT $limit`
   (`limit + 1` truncation probe; `CloudResource` excludes
   `aws_appsync_api_key`; optional `q` adds case-insensitive `CONTAINS $q`).

Both query shapes (including all 8 curated facets, with and without `q`)
join the `graphread` write-token scanner corpus in the implementation leaf.
No adapter delta over `internal/graphread` is required (`Run` only).

## Parameters and wire shapes

Parsed in `(*GraphEntityInventoryHandler).listEntities`
(`pin: query/graph_entity_inventory.go:173-186,252-277`):

| Parameter | Domain / default | Invalid input behavior |
|---|---|---|
| `kind` | Optional; one of the 8 enum keys (`services`, `repositories`, `libraries`, `container_images`, `environments`, `cloud_resources`, `identity_iam`, `networking`) | `400 Bad Request` (`unsupported kind`) |
| `q` | Optional substring filter (lowercased in Go, applied only when `kind` is set) | Never `400` |
| `limit` | Default `50` (`graphEntityInventoryDefaultLimit`), max `200` (`graphEntityInventoryMaxLimit`) | Non-int or `<= 0` silently defaults to `50`; `> 200` silently clamps to `200` (never `400`) |
| `offset` | Default `0` | Non-int or `< 0` silently clamps to `0` (never `400`) |

Response body (`:231-249`): `kinds` (all 8 facets in curated order),
`total`, `entities` (empty when `kind` omitted), `count`, `limit`,
`offset`, `truncated`, optional `kind`, and `truth` (`TruthBasisHybrid`).
Supports both plain JSON and `Accept: application/eshu.envelope+json`.

## Auth matrix

Gate: untouched `w8bNarrowReadGate` (`api/w8bnarrow_terminate.go:117`).

| Credential class | `ESHU_API_GRAPH_ENTITIES_COMPUTE` OFF | `ESHU_API_GRAPH_ENTITIES_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `GET /api/v0/graph/entities` is NOT on
core's scoped-token allowlist (absent from `pin: query/auth_scoped_routes_completeness.go`).
Scoped Bearers continue to relay explicitly to core so core issues its own
denial unchanged; the zero-core claim covers `RouteClaim{Credential: "shared-key"}`
only.

## Vehicle, seam, and critical traps

- **Vehicle:** `coreserve.NewCoreServeMux` at pinned `v0.8.2` with
  `DB: nil`, `Graph: source.QueryRunner()` (shared `internal/graphread`
  runtime — zero second Neo4j driver, zero second slot semaphore),
  `Profile: coreserve.QueryProfile("production")`,
  `GraphBackend: coreserve.GraphBackend("neo4j")`, `Getenv: nil` (filtered
  empty allowlist), `GovernanceAudit: nil`. No upstream PR is required.
- **Seam:** Introduce `w8bNarrowWaveTerminal(entry w8bNarrowRoute) http.HandlerFunc`
  in `api/` (replacing the hardcoded `s.serveW8bNarrowTerminated` in
  `api/w8bnarrow_wave.go:138`). Switch by exact `entry.Path` (one `case`
  per flipped route), returning the flag switch for `/api/v0/graph/entities`
  and `serveW8bNarrowTerminated` for unflipped W8b-narrow rows.
- **Flag:** `ESHU_API_GRAPH_ENTITIES_COMPUTE`, default OFF. OFF opens no
  graph runtime and keeps `serveW8bNarrowTerminated` byte-identical.
- **Critical trap 1 — nil `Neo4j` panics:** `(*GraphEntityInventoryHandler).listEntities`
  calls `h.Neo4j.Run(...)` unconditionally at
  `pin: query/graph_entity_inventory.go:188` without a nil guard. The dest
  seam MUST fail closed with local `503` whenever the library mux is nil or
  `!graphReady`, BEFORE calling the library.
- **Critical trap 2 — no per-handler timeout:** Unlike `dependency.Handler`
  or `codeowners.Handler`, `GraphEntityInventoryHandler` creates no
  internal `context.WithTimeout` around its 1–2 `h.Neo4j.Run` calls. The
  dest seam MUST enforce a 30 s end-to-end request budget (matching
  sibling compute seams) on top of `graphread`'s per-statement 10 s
  `ReadTimeout`.

## Environment keys

- **New dest key:** `ESHU_API_GRAPH_ENTITIES_COMPUTE` (default OFF).
- **Existing dest keys reused:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`,
  shared API key, `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `CoreServeDeps.Getenv` passes an
  empty allowlist.

## Consistency, time bounds, and pool cost

- **Consistency:** Eventual graph reads over Neo4j/NornicDB. Count read
  and optional list read are separate graph round trips with no snapshot,
  so facet counts and paged entities can slightly disagree under concurrent
  projection writes (existing core behavior).
- **Time bounds:** 30 s seam request budget; 10 s per-statement
  `graphread.ReadTimeout`.
- **Pool cost:** `0` PostgreSQL connections (`0` `poolbudget` delta;
  `PrimaryDefaultDemand()` stays `55` of `124`). Shares the existing
  `graphread.QueryRunner` semaphore slots (1 slot held per active Cypher).

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Unknown `kind` value | `{"error": "Bad Request", "detail": "unsupported kind"}` (or envelope) |
| `401` | Gate (`w8bNarrowReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/graph/entities/` | Plain text `404 page not found` from library mux |
| `500` | Unclassified graph failure or malformed count row decode | Fixed `graph entity kind count read failed` / `graph entity kind count decode failed` / `graph entity list read failed` (`graph_entity_inventory.go:34-36`) |
| `501` | Profile lacks `platform_impact.context_overview` (unreachable under `production`) | `unsupported_capability` contract error |
| `503` | Seam: library nil, `!graphReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `503` / `504` | Graph outage (503 + `Retry-After`) or graph deadline (504) | `WriteGraphReadError` (`graph_entity_inventory.go:286-292`) via `graphread.CoreGraphError` |
| `499` | Caller cancelled | `tracing.ServerFailureEnvelope` |

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request | Expected |
|---|---|---|
| Counts only | `GET /api/v0/graph/entities` | `200`, 8 `kinds`, `entities: []`, `total` |
| Each curated facet | `GET /api/v0/graph/entities?kind=services&limit=5&offset=0` (and `cloud_resources` verifying `aws_appsync_api_key` exclusion) | `200`, paged `entities`, `truncated` |
| Substring search | `GET /api/v0/graph/entities?kind=repositories&q=API` | `200`, case-insensitive match |
| Silent clamping | `?limit=0`; `?limit=999`; `?limit=abc`; `?offset=-5` | `200` with clamped `limit` (`50`/`200`) and `offset` (`0`) |
| Bad `kind` (`400`) | `GET /api/v0/graph/entities?kind=bogus` | `400` `unsupported kind` |
| Trailing slash | `GET /api/v0/graph/entities/` | `404` plain text |
| Unready graph | Flag ON, `!graphReady` | Dest local `503` (never nil-Neo4j panic, never relay) |
| Graph outage / deadline | Fake `graphread.QueryRunner` returning unavailable / deadline | `503` (`Retry-After`) / `504` |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/graph-entities-census.md`) | None |
| L1 | `w8bNarrowWaveTerminal` seam, `ESHU_API_GRAPH_ENTITIES_COMPUTE`, shared `graphread` boot wiring (`DB: nil`), 30 s budget + `!graphReady` 503 guard, Cypher scanner entries, differential & live Neo4j store-span proof | L0 |

Rollback: unset `ESHU_API_GRAPH_ENTITIES_COMPUTE`. The route returns to
`serveW8bNarrowTerminated` with no data migration.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens no graph driver.

1. **Graph read consent & config:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`
   must be configured, and `ESHU_API_GRAPH_ENTITIES_COMPUTE` added to the
   authorized graph-read flag set (`internal/graphread/doc.go`).
2. **Flag-ON live proof:** Zero core-origin calls plus `eshu-api` graph
   store spans (ADR-0002 section 1).

## Not verified

- Production-scale scan latency for the 8-subquery `CALL { MATCH (n:Label) RETURN count(n) }`
  count query and unindexed `CONTAINS` search on large `CloudResource` or
  `Workload` populations.
- Live byte parity against ops-qa core-api.
- Core-side denial verdicts for relayed scoped/OIDC/session callers.
