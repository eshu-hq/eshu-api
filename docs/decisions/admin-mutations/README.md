# Admin mutations: design records

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666). The
exception is #336: its manifest is core's measured one at eshu-hq/eshu
`5170221d7359` (see [336-workflow-retire-unclaimed.md](336-workflow-retire-unclaimed.md)).

This folder holds one design record per admin mutation that the P6 phase
of ADR-0002 moves from a core relay to a local lane (`0002:131-132`). It
is scaffolding S1 of the admin mutations plan: eshu-hq/eshu-api#495, part
of epic eshu-hq/eshu-api#69, from the arbiter ruling 2026-11-29 tracked
from eshu-hq/eshu-api#69. Nothing here moves traffic. Merge is not
enablement (`census:685-686`).

Every record stands alone. The leaf issues (eshu-hq/eshu-api#318 to
#336) edit only their own file, so file names are fixed. Common material
lives once in this README and the records link to it.

## Citation roots and aliases

- Core: eshu-hq/eshu `6a415f553821`. Core citations carry the full path
  from `go/`, for example `go/internal/query/admin/store/replay.go:46-47`.
  Short forms are not used: two files named delta_active.go exist (under
  `go/internal/recovery/` and `go/internal/storage/postgres/rebuild/reset/`).
- This repository: repo-relative paths, for example `api/auth.go:189-204`.
- Two aliases: `0002:` is
  `docs/decisions/0002-eshu-api-owns-api-compute.md`; `census:` is
  `docs/decisions/admin-p0-census.md`. Census line numbers are the ones
  after the four-line pointer edit that adds this folder (lines after 604
  shifted by four).
- Pin skew: this repository still pins core `b49a63fd4569`
  (`go.mod:26`). That predates the `last_requeue_reason` write
  (`go/internal/query/admin/store/replay.go:46-47`, migration 364,
  `go/internal/storage/postgres/migrations/364_fact_work_items_last_requeue_reason.sql`).
  The records read the newer pin. Each leaf re-verifies its file at the
  pin it consumes.
- Manifest pin: eshu-hq/eshu `5170221d7359` (merge of PR #11803). Citations
  under `go/internal/core/admin/mutation/` are at this commit; the path does
  not exist at `6a415f553821`.
- No test, build or live database run backs any claim, except the #336
  grant manifest, which core's committed live least-privilege test
  measures. Every other grant, lock and ordering statement is a source
  read. Unknown cells say UNKNOWN, following the census rule
  (`census:556-557`).

## Operations

| Census | Route | Record | Order | Blocked on |
| --- | --- | --- | --- | --- |
| #336 | `POST /api/v0/admin/workflow-retire-unclaimed` | [336-workflow-retire-unclaimed.md](336-workflow-retire-unclaimed.md) | 1 | common blockers, scanner attempts grant decision |
| #320 | `POST /api/v0/admin/collector-failures/acknowledge` | [320-collector-failures-acknowledge.md](320-collector-failures-acknowledge.md) | 2 | common blockers, graceful shutdown |
| #331 | `POST /api/v0/admin/replay` | [331-replay.md](331-replay.md) | 3 | common blockers, graceful shutdown |
| #330 | `POST /api/v0/admin/reopen` | [330-reopen.md](330-reopen.md) | 3 | common blockers, graceful shutdown |
| #328 | `POST /api/v0/admin/refinalize` | [328-refinalize.md](328-refinalize.md) | 4 | common blockers, route-level deadline design |
| #327 | `POST /api/v0/admin/recover-generations` | [327-recover-generations.md](327-recover-generations.md) | 4 | common blockers, route-level deadline design, graceful shutdown |
| #318 | `POST /api/v0/admin/backfill` | [318-backfill.md](318-backfill.md) | 5 | pins amended by eshu-hq/eshu#11759 plus arbiter review |
| #323 | `POST /api/v0/admin/dead-letter` | [323-dead-letter.md](323-dead-letter.md) | 5 | pins amended by eshu-hq/eshu#11759 plus arbiter review |
| #329 | `POST /api/v0/admin/reindex` | [329-reindex.md](329-reindex.md) | 5 | pins amended by eshu-hq/eshu#11759 plus arbiter review |
| #334 | `POST /api/v0/admin/skip` | [334-skip.md](334-skip.md) | 5 | pins amended by eshu-hq/eshu#11759 plus arbiter review |
| #333 | `POST /api/v0/admin/repository-retirements` | [333-repository-retirements.md](333-repository-retirements.md) | 6 | owner purge-authority decision, deadline design, graceful shutdown |

Route rows are `census:275-285`. Common blockers are the scaffolding below,
core's coreserve v0.3.0 vehicle, and an owner-approved per-operation
writer role.

## Wave order

Wave order: scaffolding first (writer pool, lane host and flag switch,
audit appender and instruments wiring, the coreserve v0.3.0 consume, the
contention harness, the schema and pin-skew gate), then #336, then #320,
then #331 and #330, then #328 and #327, then the D7 four (#318, #323, #329,
#334) after eshu-hq/eshu#11759, and #333 last.

Scaffolding already has issues for the writer pool (eshu-hq/eshu-api#496)
and the lane host (eshu-hq/eshu-api#497). Library work waits on
eshu-hq/eshu#11709 (closed; coreserve v0.2.0 is tagged and pinned at
`go.mod:7`) and then on eshu-hq/eshu#11666 (coreserve v0.3.0). A re-scope comment of 2026-11-29
changed the vehicle from apilib ports to coreserve v0.3.0.

## Library vehicle

- apilib exports reads only and forbids widening: "Do not add handlers,
  routes, or store methods beyond the proof reads"
  (`go/apilib/AGENTS.md:17`). The satellite pins apilib v0.5.0
  (`go.mod:6`) and coreserve v0.2.0 (`go.mod:7`).
- Core registers every admin route at once
  (`go/internal/query/admin/handler.go:291-317`) and coreserve exports the
  auth family only (`go/coreserve/handlers.go:15-46`). The mutation wiring
  is private today (`go/internal/query/serve_adapters_data.go:270-326`,
  `go/internal/query/serve_router.go:450-460`).
- The needed packages are already in the pinned closure
  (`scripts/coreserve-v0.2.0-closure.txt:177-183`, `:289`, `:438`). Only the
  exported surface is missing.
- ADR-0002 forbids a second hand-maintained copy (`0002:65-72`). The
  satellite therefore does not author mutation SQL or stores.
- coreserve v0.3.0 must deliver: per-operation mounts, delegating
  constructors taking `*sql.DB`, a grant manifest exported as data with a
  live least-privilege test, a schema compatibility probe, injection of the
  shared auth context, and core's bounded connector for 5xx bodies.
- Delivered at eshu-hq/eshu `5170221d7359` (PR #11803): the #336 mount
  `MountWorkflowRetireUnclaimed`, the grant manifests as data
  (`Operations`, `AuditAppendGrants`) and their live least-privilege test,
  in the internal package `go/internal/core/admin/mutation`. Not delivered:
  a `go/coreserve` re-export, a tag, the schema compatibility probe, and the
  other ten operations (the registry lists one,
  `go/internal/core/admin/mutation/operation.go:29-37`). The satellite cannot
  import an internal package, so nothing of it is consumable yet.

## Common rules

### Auth

- Mutation lanes keep `RequireAuth` as is (`api/auth.go:189-204`),
  registered at `api/router.go:55-56`, `api/router.go:85-92`,
  `api/native_singles.go:43-44` and `api/native_singles.go:51-52`. A shared
  key is the only admitted class; every other class gets a local 401 with
  no relay. The shared-key class is the complete live matrix for these 11
  routes.
- The lane injects core's shared context, `{Mode: shared, SubjectClass:
  "shared_token", AllScopes: true}` (`go/internal/query/auth.go:360-366`;
  setter `go/internal/query/auth/context.go:63`). The audit actor is then
  `shared_token` plus the fixed hash (`go/internal/query/admin/audit/actor.go:33-36`,
  `go/internal/query/admin/audit/actor.go:61-69`), identical to today's
  forwarded calls.
- Never replace `RequireAuth` with the credential resolver on these routes
  before the library auth middleware is mounted. Six handlers have no
  in-handler admin gate: refinalize
  (`go/internal/query/admin/handler.go:321-362`), reindex
  (`go/internal/query/admin/reindex.go:44-75`), dead-letter, skip and
  backfill (`go/internal/query/admin/facts.go:109-264`), retire-unclaimed
  (`go/internal/query/admin/retire_unclaimed.go:46-102`). Their gate for a
  non-shared class is the middleware route policy
  (`go/internal/query/auth/browser_session_route_policy.go:104-130`,
  `go/internal/query/auth/browser_session_route_policy.go:197-223`).
- Admitting P5 credential classes to these routes is a follow-up blocked
  on the P5 track, not part of any lane here.

### Role and grant discipline

- One PostgreSQL role per operation, holding only that operation's
  manifest. No pool may be able to write a table its operation does not
  use. Manifests in the records are source-derived, except #336; core's
  exported manifest and live least-privilege test replace them.
- A separate audit role: schema `public` USAGE, INSERT on the 15 columns
  the governance audit store inserts into `governance_audit_events`, and
  SELECT on `event_id`, because the append is
  `ON CONFLICT (event_id) DO NOTHING`
  (`go/internal/core/admin/mutation/audit_append.go:9-23`,
  `go/internal/storage/postgres/governance/audit/store.go:73-94`).
- Trigger accounting: a manifest also covers what every SECURITY INVOKER
  trigger on an updated table reads and writes, because the trigger runs as
  the operation's role. A new UPDATE trigger on such a table means the
  manifest is reassessed under live proof
  (`go/internal/core/admin/mutation/AGENTS.md:42-44`).
- `plan_cache_mode`: a live grant proof pins it per pool. Sufficiency runs
  under `force_generic_plan`, `force_custom_plan` and `auto`; necessity
  runs under `force_generic_plan` only, because a fresh database under
  `auto` can hide a privilege need that a generic plan shows
  (`go/internal/core/admin/mutation/AGENTS.md:27-32`).
- No role gets CREATE. The satellite must never call `EnsureSchema`
  (`go/internal/storage/postgres/governance/audit/store.go:175-181`).
- DSNs arrive by secretKeyRef only and must pin the primary:
  `target_session_attrs=read-write` plus a `pg_is_in_recovery()` probe
  (precedent `census:719-731`). Mutations, locks, idempotency claims and
  audit appends use the primary (`0002:89-93`). Pool budgets are sized on
  the primary line (`0002:86-93`).
- PostgreSQL privilege rules the manifests rely on (docs: sql-insert,
  sql-select, sql-lock): every `ON CONFLICT` form needs SELECT on the
  conflict-target columns; `RETURNING` needs SELECT on the returned
  columns; `FOR UPDATE` and `FOR NO KEY UPDATE` need UPDATE on at least one
  column; `LOCK TABLE ... IN EXCLUSIVE MODE` needs UPDATE, DELETE, TRUNCATE
  or MAINTAIN (MAINTAIN exists from PostgreSQL 17; server version is
  unverified).
- A satellite-side idempotency table, dedup cache, queue or single-flight
  is forbidden (`contracts/d7-admin-four.md:98-101`). The ledger is core's
  `admin_replay_requests` (`go/internal/query/admin/store/idempotency.go:25-51`,
  `go/internal/query/admin/store/idempotency.go:106-114`).

### Lane gate

- One flag per operation, default OFF, read once at boot.
- OFF: today's write-through, byte for byte.
- ON and configured: the library handler runs locally with zero core
  calls.
- ON and unconfigured (missing DSN, missing audit appender for an
  auditing operation, failed schema probe): a local 503, never a forward.
  Precedent: `api/delta_union_compute.go:109-115`,
  `cmd/eshu-api/delta_union_boot.go:43-68`,
  `docs/decisions/auth-g1-census.md:41-43`.
- Requiring a non-nil audit appender when ON is a named divergence from
  core, which disables audit on a nil appender
  (`go/internal/query/serve_adapters_core.go:41-49`).
- The zero-core census claim covers the ON lane
  (`api/zerocore_census_test.go:44`).

### Audit

- Audit is never transactional with the mutation (`census:584-591`). A nil
  appender silently drops events
  (`go/internal/query/serve_adapters_core.go:41-49`,
  `go/internal/query/admin/replay.go:210-212`). An append error is
  discarded (`go/internal/query/admin/replay.go:225-227`).
- One audit append is bounded at 500 ms
  (`go/internal/query/admin/audit/correlation.go:21`). The ledger finalize
  and accepted-audit append run on a detached 2 s context
  (`go/internal/query/admin/finalize.go:20`), and a ledger row that is not
  finalized never expires (`go/internal/query/admin/finalize.go:27-35`).
- The event id hashes the full tuple including the occurrence time
  (`go/internal/storage/postgres/governance/audit/helpers.go:67-77`);
  identical-tuple collapse is inherited behavior, not something a lane adds.

## Common contention harness

Every `## Contention proof` section names only its own scenarios; this is
the shared setup.

- Live PostgreSQL at the pinned migration level.
- At least 2 satellite replicas as independent pools, each with at least 4
  connections.
- One core-version actor for the mixed fleet and a live reducer and
  projector claim loop.
- A widened `deadlock_timeout`, as core does
  (`go/internal/storage/postgres/recovery_replay_lock_order_interleave_live_test.go:204-212`).
- Assert zero 40P01 and report before and after row counts.
- Pool size, dedup caches, single-flight and reduced concurrency are never
  accepted as the contention answer.
- Audit under replicas: N requests with distinct correlation ids yield N
  rows.

## Common lane proof

Every lane PR carries:

- The zero-core census claim and write spans emitted by eshu-api.
- OFF versus ON differential parity: status, headers, JSON-equal bodies and
  denial shapes.
- A live least-privilege grant proof: works with the manifest, denied
  outside it.
- The contention proof of the record, with performance and observability
  evidence.
- OFF rollback byte for byte.
- The epic box ticks only after live proof.

## Owner decisions

The numbers follow the plan's decision list. Item 5 is decided; the rest
are open.

1. Open: a writer credential in the internet-facing pod (`0002:165-168`),
   and the mechanism: N login roles, or one NOINHERIT login with a per-pool
   role.
2. Open: enabling P6 lanes before P5 is green (`0002:125-132`,
   `0002:142-146`), per operation, ops-qa first.
3. Open: #333 purge authority across the 33 DELETE targets and the scope
   cascade: grant it, redesign it, or name a carve-out (`0002:160-161`).
4. Open: #327 and #328 `LOCK TABLE` and DELETE authority from the API
   tier, including `all_scopes`.
5. Decided: the idempotency key on the D7 four (#318, #323, #329, #334) is
   optional. Owner decision of 2026-11-29, recorded on eshu-hq/eshu#11759.
   The core pins still say a per-request key MUST be claimed before the
   route stops relaying and that the arbiter reviews it
   (`go/internal/query/admin/backfill_admission.go:56-67`, and the matching
   lines in the other three pins). The records state the decision and the
   unresolved pin wording and do not resolve it; the change is "pins
   amended by eshu-hq/eshu#11759 plus arbiter review".
6. Open: primary `max_connections`, core-api's writer budget and replica
   counts.
7. Open residuals: UPDATE on an `ingestion_scopes` column for the reopen
   row lock; an append-only audit role can still forge events.

## Cross-cutting risks

- Library and schema skew. Migration 364 is the live example; the schema and
  pin-skew gate is scaffolding.
- Refinalize against the write timeout. Three numbers apply: core's drain
  of up to 5 minutes (`go/internal/storage/postgres/rebuild/reset/refinalize.go:32`),
  today's relay bound of 30 s (`api/dispatch.go:46`) and the 45 s server
  write timeout (`cmd/eshu-api/main.go:224`). The route-level deadline is an
  open design item of the #328 and #327 leaves, and #333 has the same shape.
- Stranded ledger keys with no drain. eshu-api has no graceful shutdown:
  `cmd/eshu-api/main.go:211` returns `ListenAndServe` directly, and no
  `signal`, `Shutdown` or `NotifyContext` exists in `cmd`, `api` or
  `internal` outside tests. ADR-0002 requires draining
  (`0002:94-97`) and ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`). A pod kill in the window
  between a ledger claim and its finalize strands the key (tracked as
  eshu-hq/eshu-api#499). This is an
  enablement blocker for the five ledger-backed records (#320, #331, #330,
  #327, #333). It does not block merging dark lanes.
- Fleet-wide claim stalls from the `fact_work_items` table lock held by
  #328, #327 and #333.

## Unverified

- No test, build or live database run backs these records; every claim rests
  on a source read at the pinned core commit. The exception is the #336
  grant manifest, measured by core's live least-privilege test at
  `5170221d7359` on PostgreSQL 18.7.
- The coreserve v0.2.0 surface (tagged and pinned at `go.mod:7`; its
  exported names were not re-read for this record).
- Which database handle core's repository catalog matcher reads in the
  satellite (see #329 and #333).
- How a reopen `lock_timeout` maps to an HTTP status.
- The #333 purge manifest beyond the DELETE statements and the FK cascade.
- PostgreSQL server version, pool numbers, replica counts, ingress POST
  retry behavior.
- Whether core records a migration level a boot probe can read.
