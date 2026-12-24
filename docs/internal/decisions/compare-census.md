# Compare environments read census (epic #69, P0)

P0 record for `POST /api/v0/compare/environments` (eshu-hq/eshu-api#399,
part of epic #69), taken against `eshu-api` `origin/main` `abdb2687`. At
that pin the route still forwards to the core origin:
`api/compare_wave.go:70-72` lists it in `compareWave` (`Family: "compare"`,
`Serve: compareServeGated`), registered inside `compareReadGate`
(`api/compare_terminate.go:116`) directly onto `serveCompareTerminated`
(`api/compare_wave.go:79-86`). This record changes no code and claims no
compute ownership (ADR-0002 section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

Dual-store (Neo4j/NornicDB + PostgreSQL) read. Zero writes, zero
transactions, zero audit appends, and zero work-item claims. POST is used
solely to carry the JSON comparison request body.

| Issue | Route | Capability | Handler (`pin:`) | Store class | Statements per request |
|---|---|---|---|---|---|
| #399 | `POST /api/v0/compare/environments` | `platform_impact.environment_compare` (`query/compare/capability.go:9`) | `(*Handler).compareEnvironments` (`query/compare/handler.go:46-150`) | Neo4j + PG | 1–6 Cyphers + `1 + K` PG SELECTs |

Router wiring: `completeCoreStatusRouter` (`pin: query/serve_router.go:450-454`)
wires `router.Compare = &CompareHandler{Neo4j: graphReader, Content: contentReader, Profile: profile}`.

## Binding arbiter ruling (Option A)

- **Dedicated least-privilege reader package `internal/compareread`:**
  - Role: `eshu_api_compare_read` (`SELECT`-only on the exact 8 columns of
    `public.content_files` below; omits `content_lower` and grants no
    other table).
  - DSN env var: `ESHU_API_COMPARE_READ_DSN` (ceiling env var
    `ESHU_API_COMPARE_READ_MAX_CONNS`, `DefaultMaxConns = 2`,
    `PoolName = "compare_read"`).
  - `poolbudget`: joins `internal/poolbudget/primary.go` as the **22nd
    and final primary-line consumer** (`+2`, bringing
    `PrimaryDefaultDemand()` from `69` after `#205` `codeownersread` to
    `71 <= 124`, leaving `53` connections per replica to spare on
    ops-qa; `894` of `1000` on 1+1 replicas; `71` of `82` / `965` of
    `1000` on 2+1 replicas).
  - Digest-pinned source test over the compare handler, service evidence
    loader, content reader, `content/artifacts/statements.go`,
    `serve_router.go`, and `004_content_store.sql`.
- **Dedicated compute flag:** `ESHU_API_COMPARE_COMPUTE` (default OFF),
  behind a `compareWaveTerminal` seam in `api/compare_wave.go` and the
  untouched `compareReadGate`.
- **Mandatory dual-store readiness (`graphReady && dbReady`):** The dest
  seam MUST fail closed with local `503` unless BOTH `graphReady` and
  `dbReady` are true (see critical traps below).
- **Vehicle:** `coreserve.NewCoreServeMux` at pinned `v0.8.2` over the
  probed `internal/compareread` pool and shared `graphread.QueryRunner`.
  No upstream PR is required.

## Neo4j Cypher statements (4 pure reads)

All 4 Cypher statements reachable from `compare.Handler` are pure reads
(`MATCH ... RETURN`), contain zero write keywords, and require zero
adapter delta over `internal/graphread` (`Run` + `RunSingle`):

| # | Statement (`pin:`) | Method & trigger | Purpose |
|---|---|---|---|
| C1 | `fetchWorkload` (`query/compare/workload_lookup.go:15-20`) | `RunSingle`, always | Look up `(w:Workload) WHERE w.id = $workload_id` |
| C2 | `fetchWorkloadByName` (`query/compare/workload_lookup.go:52-63`) | `Run`, fallback when `workload_id` is a `workload:` handle and C1 missed | Bounded candidate lookup `WHERE w.name = $workload_name ORDER BY w.id LIMIT $limit` |
| C3 | `instanceCypher` (`query/compare/handler.go:161-172`) | `RunSingle`, twice (left + right) when workload found | Look up `(i:WorkloadInstance) WHERE i.workload_id = $workload_id AND i.environment = $environment LIMIT 1` |
| C4 | `resourcesCypher` (`query/compare/handler.go:207-225`) | `Run`, 0–2 times (once per materialized `WorkloadInstance`) | Bounded `(i:WorkloadInstance)-[r:USES]->(c:CloudResource)` excluding `aws_appsync_api_key`, `ORDER BY c.name, c.id LIMIT $limit` (`limit + 1`) |

All 4 Cypher statements join the `graphread` write-token scanner corpus in
the implementation leaf.

## PostgreSQL statements and columns (autocommit SELECTs)

When the workload has non-empty `repo_id` and `name`,
`(*Handler).loadServiceEvidence` (`pin: query/compare/handler.go:360-370`)
calls `service.LoadServiceQueryEvidence`
(`pin: query/service/query_evidence.go:16-120`), which calls only
`ListRepoFiles` and `GetFileContent` on `ContentReader`
(`pin: query/content_reader.go:121,386`), executing the two shared
statements in `pin: content/artifacts/statements.go:16-35`:

| # | Statement (`pin:`) | Trigger | Table and columns referenced |
|---|---|---|---|
| Q1 | `ListStatement` (`content/artifacts/statements.go:16-24`) | Once per found workload (`listServiceEvidenceFiles`) | `content_files`: `repo_id, relative_path, commit_sha, content_hash, line_count, language, artifact_type` |
| Q2 | `GetFileStatement` (`content/artifacts/statements.go:29-35`) | Once per candidate evidence file (`query_evidence.go:46`) and any referenced spec file (`:116`) | `content_files`: `repo_id, relative_path, commit_sha, content, content_hash, line_count, language, artifact_type` |

Zero transactions, zero custom SQL functions (`coalesce` only), and zero
row-level security in pinned migration `004_content_store.sql`.

### Grant manifest (`internal/compareread`)

`USAGE` on schema `public`, then column `SELECT` on 1 table / 8 columns
only (explicitly omitting `content_lower` and every other table):

| Table | Columns (8 total) |
|---|---|
| `public.content_files` (8) | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` |

Plus the sibling schema-probe rows (`coreserve.AdminMutationSchemaProbeGrants`:
`USAGE` on `public`, `SELECT` on `eshu_schema_migrations`) if the reader
follows the sibling live fixture convention.

## Critical traps

1. **Nil `Neo4j` panics:** `(*Handler).compareEnvironments` calls
   `h.fetchWorkload(ctx, req.WorkloadID)` at `pin: query/compare/handler.go:102`,
   which immediately calls `h.Neo4j.RunSingle(...)` at
   `pin: query/compare/workload_lookup.go:20` with no nil check. A nil
   graph panics.
2. **Nil `Content` silently degrades inferred environments:**
   `(*Handler).loadServiceEvidence` checks `if h.Content == nil` at
   `pin: query/compare/handler.go:361` and returns empty
   `service.QueryEvidence{}, nil`. With `CoreServeDeps.DB == nil`,
   `contentReader` is nil, so environments without materialized
   `WorkloadInstance` nodes silently downgrade from `status: "inferred"`
   (`confidence: 0.35`) to `status: "unsupported"` (`confidence: 0.0`).
3. **Required seam guard:** The dest seam MUST fail closed with local `503`
   unless `library != nil && graphReady && dbReady`.

## Request validation and auth matrix

JSON body (`pin: query/compare/handler.go:38-43,61-82`):

| Field | Rule | Invalid input behavior |
|---|---|---|
| `workload_id` | Required non-empty string | `400 Bad Request` (`workload_id is required`) |
| `left` | Required non-empty string | `400 Bad Request` (`left environment is required`) |
| `right` | Required non-empty string | `400 Bad Request` (`right environment is required`) |
| `limit` | Normalized via `impact.NormalizeImpactListLimit(req.Limit)` | Silent clamp/default, never `400` |
| Body JSON | Valid JSON object | `400 Bad Request` (`invalid JSON: ...` or `request body is required`) |

Auth gate: untouched `compareReadGate` (`api/compare_terminate.go:116`).

| Credential class | `ESHU_API_COMPARE_COMPUTE` OFF | `ESHU_API_COMPARE_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `POST /api/v0/compare/environments` is
`scopedRouteGrantBound` (`pin: query/auth_scoped_routes_completeness.go:143`,
`query/auth/scoped_routes_impact.go:58`). Ungranted workloads render
identically to missing workloads (`handler.go:89-99,113-116`); those
verdicts stay core's on the relay lane. Shared-key callers resolve to
`AllScopes` locally.

## Environment keys

- **New dest keys:** `ESHU_API_COMPARE_COMPUTE` (default OFF),
  `ESHU_API_COMPARE_READ_DSN`, `ESHU_API_COMPARE_READ_MAX_CONNS`
  (default 2).
- **Existing dest keys reused:** `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`,
  shared API key, `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `CoreServeDeps.Getenv` passes an
  empty allowlist.

## Consistency, time bounds, and pool cost

- **Consistency:** Eventual dual-store read (primary-pinned PG
  `content_files` + Neo4j), no cross-store transaction. Left and right
  environment snapshots run sequentially.
- **Time bounds:** No internal handler timeout; bounded by the dest seam's
  30 s request budget and `graphread`'s per-statement 10 s `ReadTimeout`.
- **Pool cost:** At most 1 PG connection at a time (sequential
  `ListRepoFiles` + `GetFileContent` calls) on `internal/compareread`
  (`DefaultMaxConns = 2`, 22nd and final `poolbudget` term:
  `69 -> 71 <= 124`, `53` spare on ops-qa after `#205`) and 1 graphread
  slot at a time on the shared
  `graphread.QueryRunner`.

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Invalid JSON or missing `workload_id`, `left`, or `right` | `{"error": "Bad Request", "detail": "..."}` (or envelope) |
| `401` | Gate (`compareReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/compare/environments/` | Plain text `404 page not found` from library mux |
| `500` | Unclassified graph or content-store read failure | Fixed per-step message (`compare/failure.go:20-23`: workload lookup / service evidence / left snapshot / right snapshot) |
| `501` | Profile lacks `platform_impact.environment_compare` (unreachable under `production`) | `unsupported_capability` contract error |
| `503` | Seam: library nil, `!graphReady`, `!dbReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `503` / `504` | Graph outage (503 + `Retry-After`) or graph deadline (504) | `querycontract.WriteGraphReadError` (`compare/failure.go:36`) via `graphread.CoreGraphError` |
| `499` | Caller cancelled | `tracing.ServerFailureEnvelope` |

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request body | Expected |
|---|---|---|
| Materialized diff | `{"workload_id":"workload:repo-1:orders","left":"qa","right":"prod"}` (both instances present with differing `CloudResource` edges) | `200`, `changed` with `added`/`removed`, averaged `confidence` |
| Identical environments | Both present with identical resources | `200`, `confidence: 1.0` |
| Inferred environment (exercises PG `content_files`) | One side lacks `WorkloadInstance` but `content_files` has matching service evidence | `200`, `status: "inferred"`, `confidence: 0.35` (proves `content_files` columns necessary; fails if DB degraded) |
| Missing workload | `{"workload_id":"workload:nope","left":"qa","right":"prod"}` | `200`, `confidence: 0.0`, `"Workload 'workload:nope' not found"` |
| Handle ladder fallback (`fetchWorkloadByName`) | `{"workload_id":"workload:orders","left":"qa","right":"prod"}` | `200`, resolves via `fetchWorkloadByName` |
| Invalid inputs (`400`) | Truncated JSON; missing `workload_id`; missing `left`; missing `right` | `400` |
| Trailing slash | `POST /api/v0/compare/environments/` | `404` plain text |
| Unready DB or Graph | Flag ON with `!dbReady` OR `!graphReady` | Dest local `503` (never nil-Neo4j panic, never silent `inferred` -> `unsupported` downgrade, never relay) |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/compare-census.md`) | None |
| L1 | `internal/compareread` (8-column `content_files` grant manifest, boot probe, digest pin, `storespans`, 22nd and final `poolbudget` term `69 -> 71 <= 124`, `53` spare), `compareWaveTerminal` seam, `ESHU_API_COMPARE_COMPUTE`, `graphReady && dbReady` gate, Cypher scanner entries, differential + live dual-store least-privilege & store-span proofs | L0 (and `poolbudget` sequence after `#205` `codeownersread`) |

Rollback: unset `ESHU_API_COMPARE_COMPUTE`. The route returns to
`serveCompareTerminated` and no pool opens at boot.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens neither the PG pool nor Neo4j.

1. **Grant first, deploy second:** Provision `eshu_api_compare_read` on
   the primary with `USAGE` on `public` and the 8 column `SELECT` grants
   on `public.content_files` before setting `ESHU_API_COMPARE_READ_DSN`.
2. **Pool budget:** Cleared for ops-qa (`71` of `124`, spare `53`,
   2026-12-05 re-census, 22nd and final primary-line term after `#205`
   as the 21st term). ops-prod remains uncensused.
3. **Graph read consent & config:** Add `ESHU_API_COMPARE_COMPUTE` to the
   authorized graph-read flag set (`internal/graphread/doc.go`).
4. **Flag-ON live proof:** Zero core-origin calls plus both `eshu-api`
   PostgreSQL and graph store spans (ADR-0002 section 1).

## Not verified

- Worst-case `GetFileContent` fan-out (`K` candidate files in
  `LoadServiceQueryEvidence`) on very large repositories inside the 30 s
  budget.
- Live byte parity against ops-qa core-api.
- Core-side verdicts for relayed scoped/OIDC/session callers.
