# Dependencies inventory read census (epic #69, P0)

P0 record for `GET /api/v0/dependencies` (eshu-hq/eshu-api#212, part of
epic #69), taken against `eshu-api` `origin/main` `abdb2687`. At that pin
the route still forwards to the core origin: `api/w8bnarrow_wave.go:112`
lists it in `w8bNarrowWave` (`Family: "dependencies"`,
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
| #212 | `GET /api/v0/dependencies` | `dependencies.list` (`query/dependency/capability.go:9`) | `(*Handler).listDependencies` (`query/dependency/handler.go:72-191`) | Neo4j only | 1 Cypher (`ForwardCypher` or `reverseCypher`); 0 PG |

Router wiring: `completeCoreReadRouter` (`pin: query/serve_router.go:330-334`)
wires `router.Dependencies = &DependenciesHandler{Neo4j: graphReader, Profile: profile, Instruments: instruments}`.

## Neo4j Cypher statements (2 pure reads)

Both queries live in `pin: query/dependency/cypher.go`, run one per
request under the handler's own 10 s `context.WithTimeout`
(`dependenciesReadTimeout = 10 * time.Second`, `query/dependency/handler.go:24,132-133`),
are pure `MATCH ... WHERE ... RETURN ... ORDER BY ... LIMIT $limit` reads,
and scan clean under `internal/graphread.WriteFindings`:

1. **`ForwardCypher(pkg)`** (`pin: query/dependency/cypher.go:57-83`):
   Anchors on `(src:Package)` (or `(src:Package {normalized_name: $package})`
   when `package` is set) and walks
   `-[:HAS_VERSION]->(v:PackageVersion)-[:DECLARES_DEPENDENCY]->(d:PackageDependency)-[:DEPENDS_ON_PACKAGE]->(target:Package)`.
   Orders by `d.dependency_normalized, d.uid` with two-part keyset cursor
   `($after_name, $after_edge)` and `LIMIT $limit` (`limit + 1`).
2. **`reverseCypher(pkg)`** (`pin: query/dependency/cypher.go:89-115`):
   Anchors on `(target:Package {normalized_name: $package})` (required on
   `direction=reverse`) and walks
   `<-[:DEPENDS_ON_PACKAGE]-(d:PackageDependency)<-[:DECLARES_DEPENDENCY]-(v:PackageVersion)`.
   Orders by `v.package_id, d.uid` with two-part keyset cursor and
   `LIMIT $limit` (`limit + 1`).

Both variants (anchored and unanchored `ForwardCypher`, plus
`reverseCypher`) join the `graphread` write-token scanner corpus in the
implementation leaf. Zero adapter delta over `internal/graphread` is
needed (`Run` only).

## Parameters and wire shapes

Parsed in `(*Handler).listDependencies` (`pin: query/dependency/handler.go:95-114,195-221`):

| Parameter | Domain / default | Invalid input behavior |
|---|---|---|
| `direction` | `forward` (default) or `reverse` (case-insensitive) | `400 Bad Request` (`direction must be "forward" or "reverse"`) |
| `limit` | Integer `1..200`, default `50` (`dependenciesDefaultLimit = 50`, `dependenciesMaxLimit = 200`) | `400 Bad Request` (`limit must be between 1 and 200`) |
| `package` | Optional on `forward`; required non-empty on `reverse` | `400 Bad Request` on `reverse` when empty (`package is required for direction=reverse`) |
| `ecosystem` | Optional exact match against `src.ecosystem` (`forward`) or `target.ecosystem` (`reverse`) | Never `400` |
| `after_name`, `after_edge` | Optional two-part keyset cursor; must be provided together or neither | `400 Bad Request` when only one is provided (`after_name and after_edge must be provided together`) |

Response body (`:172-190`): `dependencies` (array of `Row`), `direction`,
`count`, `limit`, `truncated`, optional `next_cursor: {after_name, after_edge}`,
and `truth` (`TruthBasisAuthoritativeGraph`). Supports both plain JSON and
`Accept: application/eshu.envelope+json`.

## Auth matrix

Gate: untouched `w8bNarrowReadGate` (`api/w8bnarrow_terminate.go:117`).

| Credential class | `ESHU_API_DEPENDENCIES_COMPUTE` OFF | `ESHU_API_DEPENDENCIES_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `GET /api/v0/dependencies` is NOT on
core's scoped-token allowlist (absent from `pin: query/auth_scoped_routes_completeness.go`).
Scoped Bearers continue to relay explicitly to core so core issues its own
denial unchanged; the zero-core claim covers `RouteClaim{Credential: "shared-key"}`
only.

## Vehicle and seam

- **Vehicle:** `coreserve.NewCoreServeMux` at pinned `v0.8.2` with
  `DB: nil`, `Graph: source.QueryRunner()` (shared `internal/graphread`
  runtime — zero second Neo4j driver, zero second semaphore),
  `Profile: coreserve.QueryProfile("production")`,
  `GraphBackend: coreserve.GraphBackend("neo4j")`, `Getenv: nil` (filtered
  empty allowlist), `GovernanceAudit: nil`. Can share the W8b-narrow
  graph-only coreserve mux with `#229` (`GET /api/v0/graph/entities`). No
  upstream PR is required.
- **Seam:** One `case "/api/v0/dependencies":` in `w8bNarrowWaveTerminal`
  (`api/w8bnarrow_wave.go:138`) behind `ESHU_API_DEPENDENCIES_COMPUTE`
  (default OFF).
- **Readiness gate:** Fail closed with local `503` whenever the library
  mux is nil or `!graphReady`, BEFORE invoking the library. (Even though
  `dependency.Handler` has an internal `h.Neo4j == nil` 503 branch at
  `query/dependency/handler.go:117-129`, enforcing `!graphReady` at the
  dest seam keeps local not-configured `503` uniform across every sibling
  lane and avoids leaking library contract-error shapes when boot left the
  graph unconfigured.)

## Environment keys

- **New dest key:** `ESHU_API_DEPENDENCIES_COMPUTE` (default OFF).
- **Existing dest keys reused:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`,
  shared API key, `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `CoreServeDeps.Getenv` passes an
  empty allowlist.

## Consistency, time bounds, and pool cost

- **Consistency:** Single-statement eventual graph read over Neo4j/NornicDB.
- **Time bounds:** Handler enforces its own `dependenciesReadTimeout = 10 * time.Second`
  (`query/dependency/handler.go:24,132-133`), `graphread.QueryRunner`
  enforces its 10 s `ReadTimeout`, and the dest seam applies the standard
  30 s request budget.
- **Pool cost:** `0` PostgreSQL connections (`0` `poolbudget` delta;
  `PrimaryDefaultDemand()` stays `55` of `124`). Shares the existing
  `graphread.QueryRunner` semaphore slots (1 slot held per active Cypher).

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Bad `direction`, `limit` outside `1..200`, `direction=reverse` without `package`, or half keyset cursor (`after_name` xor `after_edge`) | `{"error": "Bad Request", "detail": "..."}` (or envelope) |
| `401` | Gate (`w8bNarrowReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/dependencies/` | Plain text `404 page not found` from library mux |
| `500` | Unclassified graph failure | Fixed `dependency graph read failed` (`query/dependency/handler_tracing.go:28`) via `tracing.WriteServerFailure` |
| `501` | Profile lacks `dependencies.list` (unreachable under `production`) | `unsupported_capability` contract error |
| `503` | Seam: library nil, `!graphReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `503` / `504` | Graph outage (503 + `Retry-After`) or graph deadline (504) | `querycontract.WriteGraphReadError` (`query/dependency/handler.go:140`) via `graphread.CoreGraphError` |
| `499` | Caller cancelled | `tracing.ServerFailureEnvelope` |

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request | Expected |
|---|---|---|
| Forward unanchored | `GET /api/v0/dependencies` | `200`, `direction: "forward"`, `limit: 50` |
| Forward anchored + ecosystem | `GET /api/v0/dependencies?direction=forward&package=@eshu/core&ecosystem=npm&limit=10` | `200`, bounded rows |
| Reverse anchored | `GET /api/v0/dependencies?direction=reverse&package=tslib&limit=10` | `200`, `direction: "reverse"` |
| Cursor pagination | `GET /api/v0/dependencies?limit=1` -> follow `next_cursor` (`after_name` + `after_edge`) | `200`, deterministic next page |
| Invalid inputs (`400`) | `direction=sideways`; `limit=0`; `limit=201`; `direction=reverse` (no `package`); `after_name=foo` (no `after_edge`); `after_edge=e1` (no `after_name`) | `400` |
| Trailing slash | `GET /api/v0/dependencies/` | `404` plain text |
| Unready graph | Flag ON, `!graphReady` | Dest local `503` (never relay) |
| Graph outage / deadline | Fake `graphread.QueryRunner` returning unavailable / deadline | `503` (`Retry-After`) / `504` |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/dependencies-census.md`) | None |
| L1 | `ESHU_API_DEPENDENCIES_COMPUTE`, `/api/v0/dependencies` case in `w8bNarrowWaveTerminal`, shared `graphread` boot wiring (`DB: nil`), `!graphReady` 503 guard, Cypher scanner entries, differential & live Neo4j store-span proof | L0 |

Rollback: unset `ESHU_API_DEPENDENCIES_COMPUTE`. The route returns to
`serveW8bNarrowTerminated` with no data migration.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens no graph driver.

1. **Graph read consent & config:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`
   must be configured, and `ESHU_API_DEPENDENCIES_COMPUTE` added to the
   authorized graph-read flag set (`internal/graphread/doc.go`).
2. **Flag-ON live proof:** Zero core-origin calls plus `eshu-api` graph
   store spans (ADR-0002 section 1).

## Not verified

- Production-scale latency of unanchored `ForwardCypher` (`package=""`) vs
  anchored queries inside the 10 s `dependenciesReadTimeout`.
- Live byte parity against ops-qa core-api.
- Core-side denial verdicts for relayed scoped/OIDC/session callers.
