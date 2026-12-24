# AWS runtime drift findings read census (epic #69, P0)

P0 record for `POST /api/v0/aws/runtime-drift/findings`
(eshu-hq/eshu-api#369, part of epic #69), taken against `eshu-api`
`origin/main` `abdb2687`. At that pin the route still forwards to the core
origin: `api/w8a_wave.go:119` lists it in `w8aWave` (`Family: "iac"`,
`Serve: w8aServeGated`), registered inside `w8aReadGate`
(`api/w8a_terminate.go:126`) via `w8aWaveTerminal`
(`api/status_compute.go:170-182`), which calls `findingsTerminal`
(`api/findings_lanes.go:178-189`) and falls back to `serveW8aTerminated`
because no selector claims `/api/v0/aws/runtime-drift/findings`. This
record changes no code and claims no compute ownership (ADR-0002
section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

PostgreSQL-only read. Zero Neo4j/NornicDB queries, zero writes, zero
transactions, zero audit appends, and zero work-item claims. POST is used
solely to carry the JSON filter body.

| Issue | Route | Capability | Handler (`pin:`) | Store methods (`pin:`) | Statements per request |
|---|---|---|---|---|---|
| #369 | `POST /api/v0/aws/runtime-drift/findings` | `aws_runtime_drift.findings.list` (`query/contract/capability_matrix.go:244`) | `(*Handler).handleAWSRuntimeDriftFindings` (`query/iac/aws_runtime_drift.go:50-119`) | `CountUnmanagedCloudResources` -> `CountActiveFindings`, `ListUnmanagedCloudResources` -> `ListActiveFindings` (`query/iac/management.go:212-258`) | 2 sequential PG SELECTs / 0 Graph |

Router wiring: `newCoreReadRouterBase` (`pin: query/serve_router.go:209-216`)
wires `router.IaC.Management = iac.NewPostgresIaCManagementStoreWithReadStore(reader)`.
`handleAWSRuntimeDriftFindings` touches only `h.Management` (never
`h.Graph`, `h.Inventory`, `h.Reachability`, or `h.Content`).

## Binding arbiter ruling (Option 2A)

- **Reuse `internal/findingsread`:** Zero new PostgreSQL reader role, zero
  new DSN, zero new `poolbudget` term (`PrimaryDefaultDemand()` stays `55`
  of `124`), zero grant delta, and zero digest-pin delta.
- **Dedicated compute flag (6th field on `FindingsFlags`):** Add
  `AWSRuntimeDrift bool` to `api.FindingsFlags` (`api/findings_lanes.go:80-88`),
  driven by `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` (default OFF). Update
  `FindingsFlags.Any()`, `FindingsFlagsFromEnv`, and `findingsFlagLabel`
  (`cmd/eshu-api/findings_boot.go:183-199`).
- **Separate selector in `findingsTerminal`:** Add a dedicated selector
  (e.g. `s.awsRuntimeDriftTerminal`) to the picker slice in
  `findingsTerminal` (`api/findings_lanes.go:178-189`). Keep `iacTerminal`
  (`api/findings_iac.go:37-52`) completely untouched: `iacTerminal` serves
  the five `RequireAuth`-gated `/api/v0/iac/*` routes behind
  `ESHU_API_IAC_COMPUTE`, whereas `#369` is a `w8aWave` route behind
  `w8aReadGate` (preserving foreign-credential relay).
- **Keep `findingsNeedsGraph` unchanged:** `findingsNeedsGraph(flags)`
  (`cmd/eshu-api/findings_boot.go:143`) stays strictly
  `flags.SecretsIAM || flags.IaC`. Turning on
  `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` alone never touches the graph
  runtime or opens Neo4j.
- **Mandatory DB-ready gate (`needsDB = true, needsGraph = false`):**
  The local terminal MUST call `s.serveFindingsLocalAs(w, r, true, true, false)`.
  With a nil DB, `NewPostgresIaCManagementStoreWithReadStore(nil)` wraps a
  nil `db.Queryer` inside a non-nil `*PostgresIaCManagementStore`
  (`pin: query/iac/management.go:176-181`), so `CountActiveFindings` panics
  on nil pointer dereference (the same nil-DB panic proven on the four IaC
  management POSTs in `docs/internal/decisions/iac-census.md`).
- **Vehicle:** Existing shared findings `coreserve.NewCoreServeMux` at
  pinned `v0.8.2`. No upstream PR is required.

## PostgreSQL statements and columns

Both statements are built by `buildAWSCloudRuntimeDriftFindingQuery`
(`pin: storage/postgres/aws_cloud_runtime_drift_findings.go:247-314`) and
run sequentially in autocommit mode (zero transactions, zero custom SQL
functions — built-ins `COUNT(*)`, `LIKE`, `ANY`, and JSONB `->>` only):

| # | Statement (`pin:`) | Purpose | Tables and columns referenced |
|---|---|---|---|
| Q1 | `CountActiveFindings` (`buildAWSCloudRuntimeDriftFindingQuery(true, filter)`, `aws_cloud_runtime_drift_findings.go:247-314`) | Total matching active findings | `fact_records`: `fact_kind, is_tombstone, scope_id, generation_id, payload`; `ingestion_scopes`: `scope_id, active_generation_id` |
| Q2 | `ListActiveFindings` (`buildAWSCloudRuntimeDriftFindingQuery(false, filter)`, `aws_cloud_runtime_drift_findings.go:247-314`) | Ordered page (`ORDER BY fact.observed_at DESC, fact.fact_id ASC LIMIT $n OFFSET $m`) | `fact_records`: `fact_id, scope_id, generation_id, source_system, observed_at, payload, fact_kind, is_tombstone`; `ingestion_scopes`: `scope_id, active_generation_id` |

### Grant manifest check (0 grant / pin / role delta)

| Table | Columns read by #369 | Covered by `internal/findingsread/grants_iac.go`? |
|---|---|---|
| `public.fact_records` (8) | `fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system` | Yes — exact 8 columns at `internal/findingsread/grants_iac.go:56-58` |
| `public.ingestion_scopes` (2) | `active_generation_id, scope_id` | Yes — exact 2 columns at `internal/findingsread/grants_iac.go:72-74` |

Digest pins: BOTH `internal/query/iac/aws_runtime_drift.go` (line 33) and
`internal/storage/postgres/aws_cloud_runtime_drift_findings.go` (line 73),
along with `management.go`, `management_safety.go`, `serve_router.go`, and
migrations `001` and `003`, are ALREADY digest-pinned in
`internal/findingsread/grants_iac_pin_test.go`. And `eshu_api_findings_read`
on ops-qa already holds every one of these 10 column grants.

## Request validation and response shape

`handleAWSRuntimeDriftFindings` decodes `managementRequest` via
`normalizeAWSRuntimeDriftFindingsRequest` (`pin: query/iac/aws_runtime_drift.go:177-210`):

- Shares `normalizeIaCManagementRequest` validation (`scope_id` or
  12-digit `account_id` required, valid `region`, valid `arn`, valid
  `finding_kinds`, bounded `limit`/`offset`).
- When caller names no non-blank `finding_kinds`, widens the existence-only
  default to also include `image_version_drift` and
  `value_comparison_inconclusive` (`aws_runtime_drift.go:189-208`).
- Response fields: `scope_id`, `account_id`, `region`, `arn`, `story`,
  `finding_kinds`, `outcome_groups`, `drift_findings`, `findings_count`,
  `total_findings_count`, `limit`, `offset`, `truncated`, `next_offset`,
  `truth_basis` (`"materialized_reducer_rows"`), `analysis_status`
  (`"materialized_aws_runtime_drift"`), `graph_projection_note`,
  `limitations`, plus `truth` (`TruthBasisSemanticFacts`).

## Auth matrix

Gate: untouched `w8aReadGate` (`api/w8a_terminate.go:126`). Unlike the
five `RequireAuth`-gated `/api/v0/iac/*` routes, `#369` is a `w8aWave`
entry and therefore preserves explicit relay for foreign credentials.

| Credential class | `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` OFF | `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `POST /api/v0/aws/runtime-drift/findings`
is `scopedRouteGrantBound` (`pin: query/auth_scoped_routes_completeness.go:250`,
`query/auth/scoped_routes_cloud.go:92`). Scoped callers require an exact
granted `scope_id` (`aws_runtime_drift.go:100-104`); those verdicts stay
core's on the relay lane. Shared-key callers resolve to `AllScopes` locally.

## Environment keys

- **New dest key:** `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` (default OFF).
- **Existing dest keys reused:** `ESHU_API_FINDINGS_READ_DSN`,
  `ESHU_API_FINDINGS_READ_MAX_CONNS` (default 2), shared API key,
  `ESHU_GOVERNANCE_*`.
- **Handler environment reads:** Zero. `findingsGetenvKeys()`
  (`cmd/eshu-api/findings_boot.go:206-216`) requires no addition.

## Consistency, time bounds, and pool cost

- **Consistency:** Eventual primary-pinned PG reads over active-generation
  reducer facts. Q1 (`CountActiveFindings`) and Q2 (`ListActiveFindings`)
  are separate autocommit statements with no snapshot, so count and list
  can disagree across a concurrent generation activation (existing core
  behavior).
- **Time bounds:** Bounded by `FindingsRequestBudget` (30 s,
  `api/findings_lanes.go:108`). Neither Q1 nor Q2 has an internal handler
  timeout.
- **Pool cost:** At most 1 PG connection at a time (2 sequential SELECTs)
  on the existing `internal/findingsread` pool (`DefaultMaxConns = 2`).
  Zero graph connections. Zero new `poolbudget` term (`PrimaryDefaultDemand()`
  stays `55` of `124`).

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Invalid JSON, missing `scope_id`/`account_id`, non-12-digit `account_id`, invalid `finding_kinds` or `region` | `{"error": "Bad Request", "detail": "..."}` (or envelope) |
| `401` | Gate (`w8aReadGate`) | Dest-written `WriteUnauthorized`, library never reached |
| `404` | Trailing slash `/api/v0/aws/runtime-drift/findings/` | Plain text `404 page not found` from library mux |
| `500` | Q1/Q2 store failure or PG budget expiry | Fixed `count AWS runtime drift findings failed` / `list AWS runtime drift findings failed` (`aws_runtime_drift.go:31-32`) via `writeIaCReadFailure` |
| `501` | Profile lacks `aws_runtime_drift.findings.list` (e.g. `local_lightweight`; unreachable under deployed `production`) | `unsupported_capability` contract error |
| `503` | Seam: library nil, `!findingsDBReady`, or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |
| `499` | Caller cancelled | `tracing.ServerFailureEnvelope` |

## Differential request set

Compare flag-ON local compute against both standalone `coreserve` mux and
flag-OFF forward to core at the same pin (plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request body | Expected |
|---|---|---|
| Seeded by `scope_id` (default kinds) | `{"scope_id":"aws:123456789012:us-east-1:ecs"}` | `200`, includes `image_version_drift` and `value_comparison_inconclusive` in default `finding_kinds`, populated `drift_findings` + `outcome_groups` |
| Seeded by `account_id` + `region` | `{"account_id":"123456789012","region":"us-east-1"}` | `200`, LIKE prefix match |
| Explicit `finding_kinds` + `arn` + paging | `{"scope_id":"...","finding_kinds":["cloud_only"],"limit":1,"offset":0}` | `200`, `truncated`/`next_offset` |
| Empty result | `{"scope_id":"aws:999999999999:us-west-2:ec2"}` | `200`, `total_findings_count: 0`, empty `drift_findings` |
| Invalid inputs (`400`) | `{}`; truncated JSON; `{"account_id":"bad"}`; `{"scope_id":"...","finding_kinds":["bogus"]}` | `400` |
| Trailing slash | `POST /api/v0/aws/runtime-drift/findings/` | `404` plain text |
| Unready DB | Flag ON, `!findingsDBReady` | Dest local `503` (never nil-DB panic, never relay) |
| Graph isolation | `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE=1` alone, no graph config | Boot succeeds, `findingsGraphReady == false`, `#369` answers `200` |
| Auth matrix | Shared key (local, zero core); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/aws-runtime-drift-census.md`) | None |
| L1 | `AWSRuntimeDrift` on `FindingsFlags` + `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`, dedicated selector in `findingsTerminal` (`needsDB = true, needsGraph = false`), `findingsFlagLabel` update, `findingsNeedsGraph` unchanged, differential + live PG least-privilege & store-span proofs | L0 |

Rollback: unset `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`. The route returns to
`serveW8aTerminated` with zero role, grant, or schema changes.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens no pool.

1. **Existing `findingsread` role & DSN:** `eshu_api_findings_read` on
   ops-qa already holds all 10 required columns (`grants_iac.go`). Verify
   `ESHU_API_FINDINGS_READ_DSN` is present before setting
   `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE=1`.
2. **Pool budget:** Cleared for ops-qa (2026-12-05 re-census: `55` of `124`,
   zero new term). ops-prod remains uncensused.
3. **Flag-ON live proof:** Zero core-origin calls plus `eshu-api`
   PostgreSQL store spans (ADR-0002 section 1).

## Not verified

- Production-scale query plans and latency for `fact.scope_id LIKE` account
  prefix scans and `fact.payload->>'finding_kind' IN (...)` filters.
- Live byte parity against ops-qa core-api.
- Core-side verdicts for relayed scoped/OIDC/session callers.
