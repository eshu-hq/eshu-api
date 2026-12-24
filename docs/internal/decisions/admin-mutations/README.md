# Admin mutations: design records

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test operation by operation, as
each core PR of eshu-hq/eshu#11666 merges. Only #336, #331, #320, #330,
#323, #334, #318, #329, #328, #327 and #333 have: their manifests are
core's measured ones (#336 at eshu-hq/eshu `5170221d7359`, #331, #320
and #330 at the consumed parent `f0b5ae9a3661`, #323, #334, #318 and
#329 at the consumed parent `ff8dd3c7b7a7`, #328, #327 and #333 at the
consumed parent `9673ef548772`), and their lanes are merged dark on
coreserve v0.3.0 (v0.4.1 for #323, #334, #318 and #329; v0.5.0 for
#328, #327 and #333), each with its own live least-privilege proof (see
[336-workflow-retire-unclaimed.md](336-workflow-retire-unclaimed.md),
[331-replay.md](331-replay.md),
[320-collector-failures-acknowledge.md](320-collector-failures-acknowledge.md),
[330-reopen.md](330-reopen.md),
[323-dead-letter.md](323-dead-letter.md),
[334-skip.md](334-skip.md),
[318-backfill.md](318-backfill.md),
[329-reindex.md](329-reindex.md),
[328-refinalize.md](328-refinalize.md),
[327-recover-generations.md](327-recover-generations.md) and
[333-repository-retirements.md](333-repository-retirements.md)).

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
  `docs/internal/decisions/admin-p0-census.md`. Census line numbers are the ones
  after the four-line pointer edit that adds this folder (lines after 604
  shifted by four).
- Pin skew: this repository pins core `f0b5ae9a3661` (`go.mod:35`,
  indirect, set by coreserve v0.3.0 at `go.mod:7`). That commit is 109
  commits ahead of the core pin and contains the
  `last_requeue_reason` write
  (`go/internal/query/admin/store/replay.go:46-47`) and migration 364
  (`go/internal/storage/postgres/migrations/364_fact_work_items_last_requeue_reason.sql`).
  It also contains PR eshu-hq/eshu#11783 (merge `1b0fb89a5627`), PR
  eshu-hq/eshu#11799 (merge `ed721d444f2b`) and PR eshu-hq/eshu#11803
  (merge `5170221d7359`); the core pin `6a415f553821` predates all three.
  The records read the manifest pin below. Each leaf re-verifies its file
  at the pin it consumes.
- Manifest pin: eshu-hq/eshu `5170221d7359` (merge of PR #11803). Citations
  under `go/internal/core/admin/mutation/` are at this commit; the path does
  not exist at `6a415f553821`. Citations marked "at `5170221d7359`" are at
  that commit too: `go/internal/query/admin/mutation_mounts.go`,
  `go/internal/query/admin/idempotency_key.go` and the amended D7 admission
  pins do not exist in that form at `6a415f553821`.
- Repository-relative citations were re-read at eshu-api `76b3076` for
  eshu-hq/eshu-api#530.
- No test, build or live database run backs any claim, except the #336
  grant manifest, which core's committed live least-privilege test
  measures. Every other grant, lock and ordering statement is a source
  read. Unknown cells say UNKNOWN, following the census rule
  (`census:556-557`).

## Operations

| Census | Route | Record | Order | Blocked on |
| --- | --- | --- | --- | --- |
| #336 | `POST /api/v0/admin/workflow-retire-unclaimed` | [336-workflow-retire-unclaimed.md](336-workflow-retire-unclaimed.md) | 1 | lane merged dark; enablement blockers in the record |
| #320 | `POST /api/v0/admin/collector-failures/acknowledge` | [320-collector-failures-acknowledge.md](320-collector-failures-acknowledge.md) | 2 | lane merged dark; enablement blockers in the record |
| #331 | `POST /api/v0/admin/replay` | [331-replay.md](331-replay.md) | 3 | lane merged dark; enablement blockers in the record |
| #330 | `POST /api/v0/admin/reopen` | [330-reopen.md](330-reopen.md) | 3 | lane merged dark; enablement blockers in the record |
| #328 | `POST /api/v0/admin/refinalize` | [328-refinalize.md](328-refinalize.md) | 4 | lane merged dark; enablement blockers in the record |
| #327 | `POST /api/v0/admin/recover-generations` | [327-recover-generations.md](327-recover-generations.md) | 4 | lane merged dark; enablement blockers in the record |
| #318 | `POST /api/v0/admin/backfill` | [318-backfill.md](318-backfill.md) | 5 | lane merged dark; enablement blockers in the record |
| #323 | `POST /api/v0/admin/dead-letter` | [323-dead-letter.md](323-dead-letter.md) | 5 | lane merged dark; enablement blockers in the record |
| #329 | `POST /api/v0/admin/reindex` | [329-reindex.md](329-reindex.md) | 5 | lane merged dark; enablement blockers in the record |
| #334 | `POST /api/v0/admin/skip` | [334-skip.md](334-skip.md) | 5 | lane merged dark; enablement blockers in the record |
| #333 | `POST /api/v0/admin/repository-retirements` | [333-repository-retirements.md](333-repository-retirements.md) | 6 | lane merged dark; enablement blockers in the record |

Route rows are `census:275-285`. Common blockers are the scaffolding below,
core's coreserve vehicle (v0.3.0 for the rows marked "lane merged dark"
except #318 on v0.4.1, later tags for the others; see Library vehicle), and an owner-approved
per-operation writer role.

## Wave order

Wave order: scaffolding first (writer pool, lane host and flag switch,
audit appender and instruments wiring, the coreserve consume, the
contention harness, the schema and pin-skew gate), then #336, then #320,
then #331 and #330, then #328 and #327, then the D7 four (#318, #323, #329,
#334; eshu-hq/eshu#11759 is closed by PR eshu-hq/eshu#11783), and #333
last.

Merged scaffolding: the writer pool (eshu-hq/eshu-api#496, PR #503), the
lane host and flag switch (PR #506), the graceful drain
(eshu-hq/eshu-api#499, PR #507), and with the #336 lane the shared
auth-context injector, the audit pool and appender wiring, the
instruments wiring, the coreserve consume and the boot schema probe
(eshu-hq/eshu-api#497's remaining item). Library work waited on eshu-hq/eshu#11709
(closed; it delivered coreserve v0.2.0) and then on eshu-hq/eshu#11666,
whose title now names coreserve per-operation admin mutation mounts. That
issue is still open; its coreserve v0.6.0 tag is pinned at `go.mod:8`. A re-scope comment of 2026-11-29 changed the vehicle from
apilib ports to coreserve.

## Library vehicle

- apilib exports reads only and forbids widening: "Do not add handlers,
  routes, or store methods beyond the proof reads"
  (`go/apilib/AGENTS.md:17`). The satellite pins apilib v0.5.0
  (`go.mod:7`) and coreserve v0.6.2 (`go.mod:8`).
- At the core pin, core registers every admin route at once
  (`go/internal/query/admin/handler.go:291-317`) and coreserve exports the
  auth family only (`go/coreserve/handlers.go:15-46`). The mutation wiring
  is private today (`go/internal/query/serve_adapters_data.go:270-326`,
  `go/internal/query/serve_router.go:450-460`).
- The needed packages are in the pinned closure
  (`scripts/coreserve-v0.6.2-closure.txt:179-185`, `:291`, `:440`); v0.3.0
  adds `go/internal/core/admin/mutation` (`:40`).
- ADR-0002 forbids a second hand-maintained copy (`0002:65-72`). The
  satellite therefore does not author mutation SQL or stores.
- The coreserve releases of eshu-hq/eshu#11666 must deliver: per-operation
  mounts, delegating constructors taking `*sql.DB`, a grant manifest
  exported as data with a
  live least-privilege test, a schema compatibility probe, injection of the
  shared auth context, and core's bounded connector for 5xx bodies.
- State at eshu-hq/eshu `5170221d7359`. PR eshu-hq/eshu#11796 (merge
  `47fa86ce9d95`) exports core's bounded connector as
  `NewBoundedConnector` (`go/coreserve/postgres.go:13-30` at
  `5170221d7359`). PR eshu-hq/eshu#11799 (merge `ed721d444f2b`) adds the
  eleven guarded per-route mounts (see Auth) and the shared-context
  constructor `ContextWithSharedAuthContext`
  (`go/internal/query/auth.go:127-134` at `5170221d7359`). PR
  eshu-hq/eshu#11803 (merge `5170221d7359`) adds the #336 mount
  `MountWorkflowRetireUnclaimed`, the grant manifests as data
  (`Operations`, `AuditAppendGrants`) and their live least-privilege test,
  in the internal package `go/internal/core/admin/mutation`. Not merged at
  that commit: the schema compatibility probe (PR 4 of the plan) and the
  `go/coreserve` re-export (PR 5), then a v0.3.0 tag. The registry lists
  one operation (`go/internal/core/admin/mutation/operation.go:26-37`).
- coreserve v0.3.0 (tag `go/coreserve/v0.3.0`, eshu-hq/eshu
  `945e87d9266c`; superseded at `go.mod:8` by v0.6.0, see below), exports
  the bounded connector
  (`go/coreserve/postgres.go:28`), the schema compatibility probe
  (`go/coreserve/probe.go:84-101`), the operation registry, the audit
  append grants and four mounts (`MountAdminWorkflowRetireUnclaimed`,
  `MountAdminCollectorFailuresAcknowledge`, `MountAdminReplay`,
  `MountAdminReopen`; `go/coreserve/mutation.go:92-159`), and
  `ContextWithSharedAuthContext` (`go/coreserve/auth.go:120`). The
  satellite wires the bounded connector, the probe, the registry, the
  audit append grants, `ContextWithSharedAuthContext`, the #336 mount,
  the #331 mount (`MountAdminReplay`), the #320 mount
  (`MountAdminCollectorFailuresAcknowledge`), the #330 mount
  (`MountAdminReopen`) and the #334 mount (`MountAdminSkip`): all five
  operation mounts are wired on this build.
- coreserve v0.5.0 (tag `go/coreserve/v0.5.0` at eshu-hq/eshu
  `47849a69c52f`, parent core module
  `v0.0.0-20261201104524-9673ef548772`), pinned by
  eshu-hq/eshu-api#628 for the eshu-hq/eshu-api#322 re-flip and since
  superseded at `go.mod:8` by coreserve v0.6.0 (eshu-hq/eshu-api#609),
  exports the
  11th registry row (`AdminMutationRepositoryRetirements`,
  `MountAdminRepositoryRetirements`, `AdminMutationObjectSequence`):
  `POST /api/v0/admin/repository-retirements`, audits, 104 grants (106 at
  the v0.8.1 pin). The
  satellite wires that surface in the #333 lane (dark by default):
  eshu-hq/eshu-api#333 owns the wirer, the role and the live proof. The re-pinned probe embeds 404
  migrations, so an environment with an admin-mutation lane ON needs its
  core database at or past `9673ef548772` or that lane serves 503 until
  migrated; flags-off (the default) is unaffected.
- Planned tags, from the sequence ruling on eshu-hq/eshu#11666 (comment
  7250419265 of 2026-11-29). This is a plan in an issue comment, not merged
  code: v0.3.0 carries the foundation and #336; v0.4.0 #320, #331 and #330 and the
  instance reader #320 needs;
  v0.5.0 #328, #327 and the D7 four; v0.6.0 #333. Each tag waits for the
  owner's go-ahead. As tagged, v0.3.0 also carries the #320, #331 and #330
  mounts (see the bullet above).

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
  forwarded calls. Core exports that value as `ContextWithSharedAuthContext`
  (`go/internal/query/auth.go:127-134` at `5170221d7359`). The lane host
  takes it as the `AuthContext` boot dependency and leaves every ON lane
  unconfigured while it is nil; the binary passes
  `coreserve.ContextWithSharedAuthContext` (`cmd/eshu-api/admin_mutation_pools.go`,
  `adminMutationDeps`). The #336 live proof measured actor class
  `shared_token` on the appended rows.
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
  Core adds a per-route guard, `RequireSharedPrincipal`
  (`go/internal/query/admin/mutation_mounts.go:19-45` at `5170221d7359`):
  no auth context or an empty Mode answers 503, and anything but Mode
  shared with AllScopes answers 403, before the body is read and before any
  store call or audit append. It wraps all eleven per-route mounts: nine
  (`go/internal/query/admin/mutation_mounts.go:53-105` at `5170221d7359`),
  `MountAcknowledge`
  (`go/internal/query/admin/acknowledgement/handler.go:119-128` at
  `5170221d7359`) and `MountRetireRepository`
  (`go/internal/query/admin/retirement/handler.go:88-95` at
  `5170221d7359`). Core's full
  `Mount` stays unguarded. The six handlers still have no in-handler gate;
  the guard sits on the route. The rule above stands: the guard refuses a
  P5 class, it does not admit one.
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
  the primary line (`0002:86-93`): enabling all 11 operations plus the
  shared audit pool at defaults demands `11 * 2 + 2 = 24` connections per
  replica, accounted for in `poolbudget.PrimaryDefaultDemand()` (`107 <=
  124` per replica, `17` spare; `PrimaryLine(107).Total() = 966 <= 1000`
  across `1 + 1` replicas).
- PostgreSQL privilege rules the manifests rely on (docs: sql-insert,
  sql-select, sql-lock): every `ON CONFLICT` form needs SELECT on the
  conflict-target columns; `RETURNING` needs SELECT on the returned
  columns; `FOR UPDATE` and `FOR NO KEY UPDATE` need UPDATE on at least one
  column; `LOCK TABLE ... IN EXCLUSIVE MODE` needs UPDATE, DELETE, TRUNCATE
  or MAINTAIN (MAINTAIN exists from PostgreSQL 17; server version is
  unverified).
- A satellite-side idempotency table, dedup cache, queue or single-flight
  is forbidden (`contracts/d7-admin-four.md:111-114`). The ledger is core's
  `admin_replay_requests` (`go/internal/query/admin/store/idempotency.go:25-51`,
  `go/internal/query/admin/store/idempotency.go:106-114`).

### Lane gate

- One flag per operation, default OFF, read once at boot.
- OFF: today's write-through, byte for byte.
- ON and configured: the library handler runs locally with zero core
  calls.
- ON and unconfigured (missing DSN, missing audit appender for an
  auditing operation, a schema probe that is not `compatible`): a local 503, never a forward.
- Schema probe policy, at boot only, per role: only `compatible` serves.
  `unknown` (ledger rows the pinned core does not embed, or changed
  checksums), `incompatible` and a failed probe are each a missing piece
  (owner decision 8). A lane left unconfigured by a probe stays so until
  the next restart, and an `unknown` lane until eshu-api re-pins to a core
  that embeds the newer migrations
  (`cmd/eshu-api/admin_mutation_probe.go`).
  Precedent: `api/delta_union_compute.go:109-115`,
  `cmd/eshu-api/delta_union_boot.go:47-72`,
  `docs/internal/decisions/auth-g1-census.md:41-43`.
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
   Implemented by PR eshu-hq/eshu#11783 (merge `1b0fb89a5627`), which
   amended the four pins
   (`go/internal/query/admin/backfill_admission.go:56-74` at
   `5170221d7359`, and the matching blocks in the other three). A keyless
   backfill retry still records a second request row, by decision
   (`go/internal/query/admin/backfill_admission.go:57-60` at
   `5170221d7359`).
6. Open: primary `max_connections`, core-api's writer budget and replica
   counts.
7. Open residuals: UPDATE on an `ingestion_scopes` column for the reopen
   row lock; an append-only audit role can still forge events. Measured by
   the #330 lane: the reopen role can write `ingested_at` on any scope row
   (which fires the SECURITY DEFINER `scanner_advisory_scope_authority_epoch`
   trigger) but cannot move `active_generation_id`.
8. DECIDED by the owner: the schema probe `unknown` policy fails closed.
   This repo's lane gate answers the local 503 `unconfigured` on `unknown`
   (ledger rows the pinned core does not embed, or changed checksums),
   `incompatible` and a failed probe alike, until eshu-api re-pins to a
   core that embeds the newer migrations. Earlier text said the gate
   mirrors core's own readiness. It does not:
   core defines no policy and has no caller of the verdict outside tests.
   Core states "The host chooses its policy; it is not fatal here"
   (`go/internal/core/admin/mutation/probe.go:24`, repeated at
   `go/internal/core/admin/mutation/doc.go:84`, checked at core worktree
   `396421ac4d`; `ProbeSchema` is only re-exported at
   `go/coreserve/probe.go:102`). The fail-closed choice is therefore this
   repo's own, confirmed by the owner.

## Cross-cutting risks

- Library and schema skew. Migration 364 was the example, and the current
  pin `f0b5ae9a3661` contains it (see Citation roots), as it does PRs
  eshu-hq/eshu#11783, #11799 and #11803. The schema and pin-skew gate is
  scaffolding.
- Refinalize against the write timeout. Three numbers apply: core's
  reducer drain of up to 5 minutes
  (`go/internal/storage/postgres/rebuild/reset/refinalize.go:32`), today's
  relay bound of 30 s (`api/dispatch.go:46`) and the 45 s server write
  timeout (`cmd/eshu-api/main.go:156`, applied at
  `cmd/eshu-api/main.go:169`). The route-level deadline is an open design
  item of the #328 and #327 leaves, and #333 has the same shape. A lane
  whose handler budget exceeds the write timeout must raise the 57 s drain
  floor in the same change (`cmd/eshu-api/drain_config.go:30-38`).
- Stranded ledger keys. eshu-api drains on SIGTERM or SIGINT since PR
  eshu-hq/eshu-api#507 (merge `2016bd8ed77b`, eshu-hq/eshu-api#499 closed).
  `/readyz` flips to not ready at once (`cmd/eshu-api/drain.go:199-201`,
  `api/drain.go:20-21`); serving continues through a default 5 s readiness delay,
  and in-flight requests get a default 60 s budget
  (`cmd/eshu-api/drain_config.go:51-52`; `ESHU_API_DRAIN_READINESS_DELAY` and
  `ESHU_API_DRAIN_BUDGET` override the defaults, `cmd/eshu-api/drain_config.go:16-19`). The budget floor is 57 s: the
  10 s read timeout, the 45 s write timeout and the 2 s ledger finalize
  (`cmd/eshu-api/drain_config.go:54`). A request still running when the
  budget ends is force-closed: its context is canceled, connections close,
  and handlers get a settle bound to run a committed finalize
  (`cmd/eshu-api/drain.go:287-307`). The chart side is eshu-hq/eshu-deploy
  PR #60 (merge `c73f667233b8`: drain environment, derived grace period,
  PodDisruptionBudget). Residuals: drain does not cover SIGKILL, an OOM kill
  or node loss (`docs/guides/operate.md:96-97`); a forced close cancels a
  mutation that has not committed; and ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`; eshu-hq/eshu#11765, open).
  ADR-0002 requires draining (`0002:94-97`). Graceful shutdown is no longer
  an enablement blocker for #320, #331, #330, #327 or #333. It never
  blocked merging dark lanes.
- Fleet-wide claim stalls from the `fact_work_items` table lock held by
  #328, #327 and #333.

## Unverified

- No test, build or live database run backs these records; every claim rests
  on a source read at the pinned core commit. The exception is #336: its
  grant manifest is measured by core's live least-privilege test at
  `5170221d7359`, and its lane by
  `TestAdminMutationWorkflowRetireUnclaimedLive` here, both on PostgreSQL
  18.7. #331 too: its lane by `TestAdminMutationReplayLive` here on
  PostgreSQL 18.7, against core's replay manifest at `f0b5ae9a3661`.
  #320 too: its lane by
  `TestAdminMutationCollectorFailuresAcknowledgeLive` here, on PostgreSQL
  18.7, over core's manifest at `f0b5ae9a3661`.
  #330 too: its lane by `TestAdminMutationReopenLive` here on PostgreSQL
  18.7, against core's reopen manifest at `f0b5ae9a3661`.
  #323 too: its lane by `TestAdminMutationDeadLetterLive` here on
  PostgreSQL 18.6, against core's dead-letter manifest at
  `ff8dd3c7b7a7` (coreserve v0.4.1).
  #334 too: its lane by `TestAdminMutationSkipLive` here on PostgreSQL
  18.7, against core's skip manifest at `ff8dd3c7b7a7`.
  #318 too: its lane by `TestAdminMutationBackfillLive` here on
  PostgreSQL 18.7, against core's backfill manifest at `ff8dd3c7b7a7`.
  #329 too: its lane by `TestAdminMutationReindexLive` here on
  PostgreSQL 18.7, against core's reindex manifest at `ff8dd3c7b7a7`.
- The coreserve v0.3.0 surface (tagged and pinned at `go.mod:7`): only the
  exported names cited under Library vehicle were read for this record,
  not their behavior.
- Which database handle core's repository catalog matcher reads in the
  satellite (see #329 and #333).
- The #333 purge manifest beyond the DELETE statements and the FK cascade.
- PostgreSQL server version, pool numbers, replica counts, ingress POST
  retry behavior.
