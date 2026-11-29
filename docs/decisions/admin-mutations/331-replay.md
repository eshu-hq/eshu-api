# #331 replay

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/replay` |
| Census row | #331 (`census:282`) |
| Leaf issue | eshu-hq/eshu-api#331 |
| Wave | 3, with #330 |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `f0b5ae9a3661` (the consumed parent; `replayGrants`, `go/internal/core/admin/mutation/replay.go:47-78`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:12-25`) |
| Consumed pin | coreserve v0.3.0 (`go.mod:7`), parent eshu-hq/eshu `f0b5ae9a3661` (`go.mod:35`) |

Status: lane merged dark (eshu-hq/eshu-api#331; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.3.0: the registry lists four operations, #336, #320,
#331 and #330 (`go/internal/core/admin/mutation/operation.go:29-46` at
`f0b5ae9a3661`), so this operation shipped in v0.3.0, not the planned
v0.4.0. Every `go/internal/core/admin/mutation/` citation is at the
manifest pin; every other core citation is a source read at the core pin.
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in `recoveryRoutes`
  (`api/recovery.go:27-40`), registered inside `RequireAuth` with its slash
  twin (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`).
- Core requeues `dead_letter` and `failed` `fact_work_items` rows to
  `pending` and records one `fact_replay_events` row per replayed item.
  Reason and idempotency key are mandatory
  (`go/internal/query/admin/replay.go:57-66`).

## Core handler and store

- Handler: `go/internal/query/admin/replay.go:36-164`; duplicate handling
  `go/internal/query/admin/replay.go:170-199`; explicit-id refusals
  `go/internal/query/admin/replay_explicit.go:28-75` and
  `go/internal/query/admin/replay_explicit.go:85-125`.
- Store: `go/internal/query/admin/store/replay.go:63-86` (UPDATE, then event
  insert), event insert `go/internal/query/admin/store/replay.go:172-184`,
  shared select-lock-update builder
  `go/internal/query/admin/store/queries.go:50-139`.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/replay.go:67-75`); a shared key always passes.

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` (row
`coreserve.AdminMutationReplay`) and never copied into satellite code.
Basis: core's committed live proof `TestReplayLeastPrivilegeLive`
(`go/internal/core/admin/mutation/replay_live_test.go:34`: trigger
accounting, sufficiency in three plan modes, per-unit necessity, denials)
was read, not run here. The satellite measured sufficiency of exactly these
rows through the lane (Lane, Proof) and the probe's refusal of one
missing unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `fact_work_items` | SELECT | `admission_wait_attempts`, `attempt_count`, `container_image_identity_v2_required`, `container_image_identity_v3_required`, `created_at`, `domain`, `failure_class`, `failure_details`, `failure_message`, `generation_id`, `last_requeue_reason`, `lease_owner`, `replay_attempt_baseline`, `scope_id`, `stage`, `status`, `updated_at`, `visible_at`, `work_item_id` | explicit-id superseded and unsafe reads, candidate select, RETURNING shared with dead-letter |
| `fact_work_items` | UPDATE | `admission_wait_attempts`, `attempt_count`, `claim_until`, `container_image_identity_v2_authorized_status`, `container_image_identity_v3_authorized_status`, `failure_class`, `failure_details`, `failure_message`, `last_requeue_reason`, `lease_owner`, `next_attempt_at`, `reopened_at`, `replay_attempt_baseline`, `source_paced_waits`, `status`, `updated_at`, `visible_at` | the requeue UPDATE and its `FOR NO KEY UPDATE` lock |
| `scope_generations` | SELECT | `generation_id`, `status` | the superseded-generation fence and the explicit-id superseded check |
| `fact_replay_events` | INSERT | `created_at`, `failure_class`, `generation_id`, `operator_note`, `prior_admission_wait_attempts`, `replay_attempt_baseline`, `replay_event_id`, `scope_id`, `work_item_id` | one event per replayed item |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Eight rows, 61 units (60 columns plus schema USAGE). The three
`admin_replay_requests` rows are the ledger shared with reopen (#330) and,
per core's comment, every operation that claims a body key on it
(`go/internal/core/admin/mutation/replay_ledger.go:6-11`): a key one
operation used answers 409 on another. Audit events add INSERT on
`governance_audit_events` through the separate audit role (README, Role
and grant discipline).

## Transaction and locks

- The replay UPDATE and the event insert are not one atomic unit. The
  UPDATE is autocommit and the event inserts run afterwards
  (`go/internal/query/admin/store/replay.go:67-86`).
- The select-lock-update statement picks `limit` rows newest first (default
  100 when the body's `limit` is 0 or absent, with no upper cap:
  `go/internal/query/admin/replay.go:252-257`,
  `go/internal/query/admin/store/queries.go:92-94`) without
  locking, locks the still-terminal rows in `work_item_id COLLATE "C"`
  order with `FOR NO KEY UPDATE`, and rechecks status on the newest row
  version (`go/internal/query/admin/store/queries.go:21-33`,
  `go/internal/query/admin/store/queries.go:61-108`). That is the order the
  recovery replay, the batch ack and the claim sweep share; skipping it
  allowed a 40P01 (`go/internal/query/admin/store/queries.go:43-49`).
  The lock has no `SKIP LOCKED`, so a replay can wait on a row another
  writer holds.

## Idempotency and ledger

- The key is claimed before the UPDATE
  (`go/internal/query/admin/replay.go:103-115`). Refusals that read before
  the claim (unsafe class, superseded generation, explicit-id checks) do not
  consume the key (`go/internal/query/admin/replay_explicit.go:19-27`).
- On a replay error the UPDATE may already have moved rows to pending, so
  the key stays `in_progress` by design and a retry answers 409
  (`go/internal/query/admin/replay.go:130-139`).
- A completed key replays the stored outcome with `duplicate: true`; a
  different fingerprint answers 409
  (`go/internal/query/admin/replay.go:170-199`).
- After the UPDATE and event inserts, finalize runs on the detached 2 s
  context; a failed finalize answers 500 with no accepted event
  (`go/internal/query/admin/replay.go:145-156`). Ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`).

## Audit ordering

- Denials are appended before the claim: missing reason, missing key,
  unauthorized and unsafe class (`go/internal/query/admin/replay.go:57-86`),
  then superseded generation
  (`go/internal/query/admin/replay_explicit.go:123`) and unsafe explicit
  items (`go/internal/query/admin/replay_explicit.go:67`). A missing selector answers
  400 with no event (`go/internal/query/admin/replay.go:52-56`).
- `replay_accepted` is appended after the ledger finalize, after the commit
  of the UPDATE, on the detached finalize context
  (`go/internal/query/admin/replay.go:145-156`). A completed duplicate
  records `replay_idempotent_replay`
  (`go/internal/query/admin/replay.go:191`).
- Audit is not transactional with the mutation and a nil appender drops
  events (README, Audit).

## Deadlines and drain

- One autocommit UPDATE over `limit` rows (default 100, no upper cap; see
  Transaction and locks), then `limit` sequential event inserts. At the
  default limit this is well inside the relay bound of 30 s
  (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:140`, applied at `:153`). The ON lane has no relay
  bound, so a large client `limit` is bounded only by the write timeout and
  the drain budget (Owner decisions).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close at the end of the drain budget
  cancels a mutation that has not committed, and ledger rows never expire.

## Contention proof

Added to the common harness:

- Same key across replicas gives one claim; the rest get 409 or a
  duplicate 200.
- Overlapping selectors with different keys replay each row once, with one
  event per row.
- Replay against skip, dead-letter and the claim sweep over the same rows.
- Failure injection between the UPDATE and the event insert, and a replica
  SIGKILL before finalize: the key stays `in_progress`.
- Replay against a live projector and reducer claim loop: zero 40P01.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The replay carries the retry allowance and `last_requeue_reason` write
  from the newer pin (`go/internal/query/admin/store/replay.go:20-49`), so
  the lane proof must run against a schema at migration 364 or later and the
  pin-skew gate must refuse an older schema.
- Refusal bodies (422 unsafe class and superseded generation) match core.

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #336 pattern
(README, Library vehicle; [336-workflow-retire-unclaimed.md](336-workflow-retire-unclaimed.md), Lane).
Files: `cmd/eshu-api/admin_mut_replay_boot.go` (the wirer, registered from
`init`), its hermetic tests `admin_mut_replay_boot_test.go` and
`admin_mut_replay_guard_test.go`, and the live proof
`admin_mut_replay_live_test.go`, `admin_mut_replay_live_cases_test.go` and
`admin_mut_replay_live_db_test.go`. It reuses the shared two-pass boot
(`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`) and probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) unchanged; no existing file
changed.

- Flag `ESHU_API_ADMIN_MUTATION_REPLAY_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool, no
  probe, today's forward byte for byte on the route, its slash twin and the
  `/api/v1` alias.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_REPLAY_DSN`
  (`ESHU_API_ADMIN_WRITE_REPLAY_MAX_CONNS`, default and minimum 2, pool label
  `admin_mutation_replay`) and the shared governance audit pool on
  `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the replay row of
  `AdminMutationOperations` (8 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible and failed are missing pieces (local 503).
- Seams: `wireReplay` is `wireReplayWith(deps, adminMutationManifest,
  coreserve.MountAdminReplay)`. The manifest lookup and the mount are
  arguments, not package variables, so the hermetic tests run in parallel
  and change no package state. A registry miss is the only boot refusal;
  a nil Writer, Audit or Probe seam, a missing pool, a failed probe, a nil
  appender or a mount error is a missing piece.
- The handler is `coreserve.MountAdminReplay` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key. `TestReplayLaneMountKeepsCoreGuard` proves the guard:
  with no shared context, core's guard 503 and zero store contacts; with
  it, the same counting store is reached.
- Statements per request (core's), each autocommit on the writer pool:
  the explicit-id superseded read (`fact_work_items` JOIN
  `scope_generations`), the explicit-id unsafe read, the ledger claim
  (`INSERT ... ON CONFLICT DO NOTHING RETURNING`, then a SELECT of the
  existing row on conflict), one requeue CTE (select, lock in
  `work_item_id COLLATE "C"` order with `FOR NO KEY UPDATE`, update and
  return, with the `scope_generations` fence), one `fact_replay_events`
  INSERT per replayed row, and the finalize UPDATE on the detached 2 s
  context. Audit appends go through the audit pool and are never
  transactional with the mutation.

Proof (measured, 2026-11-29, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `f0b5ae9a3661`):
`TestAdminMutationReplayLive` in the live-postgres CI job, roles built only
from `Grant.Statement`, schema USAGE revoked from PUBLIC. In
`force_generic_plan`, `force_custom_plan` and `auto` (asserted with
`current_setting`):

- Replay by `work_item_ids` of a failed reducer row: 200, `replayed_count`
  1, `duplicate` false; the row is `pending` with `last_requeue_reason`
  `admin_replay`, one event, ledger `completed`. Same key and body on the
  route and on `/api/v1`: 200 `duplicate` true, still one event. Same key
  with other selectors: 409.
- Superseded explicit id, unsafe explicit id and unsafe `failure_class`
  selector: 422 each, key not consumed. Missing reason, missing key, no
  selector and bad JSON: 400. Wrong shared key: host 401. Slash twin:
  library mux 404. Scope selector: 200 `replayed_count` 1 (the
  dead-lettered projector row; the claimed row unchanged, the
  superseded-generation row fenced with no event). Forced unsafe row: 200
  `replayed_count` 1.
- Audit deltas, actor class `shared_token`: `replay_accepted` 3,
  `replay_idempotent_replay` 2, and 1 each of
  `replay_idempotency_key_reused`, `replay_refused_superseded_generation`,
  `replay_refused_unsafe_work_items`, `replay_refused_unsafe_class`,
  `replay_refused_missing_reason`, `replay_refused_missing_idempotency_key`;
  the no-selector 400, bad JSON, 401 and 404 append nothing.
- Metrics on `GET /metrics` per boot:
  `eshu_dp_reducer_requeue_total{reason="admin_replay"}` 2,
  `eshu_dp_superseded_generation_fence_total{failure_class="projector_replay_generation_superseded"}`
  1, `eshu_api_admin_mutation_lane_total{operation="replay"}` ok 5 and
  rejected 9, `eshu_api_db_pool_max_open_connections{pool="admin_mutation_replay"}` 2.
- Denied as 42501 (positive control passes): the writer on `payload`,
  `SELECT *`, UPDATE of `domain`, DELETE on `fact_work_items` and
  `admin_replay_requests`, SELECT on `fact_replay_events`, UPDATE on
  `scope_generations`, `ingestion_scopes`, `workflow_work_items` and any
  `governance_audit_events` access; the audit role on `fact_work_items`
  and `admin_replay_requests`.
- Fail closed (local 503, row unchanged, no ledger row, no audit row): one
  UPDATE unit revoked (`schema probe for the replay writer role:
  incompatible (privilege_missing=1)`), a superuser writer login
  (`failed (reason=connect_superuser)`), an audit role without the probe
  rows, either DSN absent; one login for both pools refuses the boot.
- Grant revoked after boot (the probe cannot see it): 500
  `{"detail":"replay failed","error":"Internal Server Error"}` with no role
  name or password in the body. Event INSERT revoked: the row is `pending`
  with zero events. Work-item UPDATE revoked: the row stays `failed`. In
  both, the key stays `in_progress`, a retry answers 409, no audit row is
  written, the lane counter records `failed` 1, and the boot log carries a
  `postgres.store.error` line with SQLSTATE 42501.
- OFF with both DSNs set: forwarded to core, no pool, no row or ledger
  change.
- Two replicas, writer and audit pools of 4, four clients each with
  distinct keys, scope selector, `limit` 10, 250 rows: counts sum to 250
  over 33 requests, 0 failures, 0 deadlocks, 250 events on 250 distinct
  rows, one accepted audit row per 200. One key posted 8 times across both
  replicas over 20 rows: one fresh 200 and seven in-progress 409 (the test
  also accepts a completed duplicate 200), 20 events.
- Mutation checks: mounting without the audit appender fails the audit
  delta; dropping the writer probe call fails the writer-incompatible
  hermetic case.

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` and `lock_timeout` set at provisioning:
  the pool sets neither, and the requeue lock has no `SKIP LOCKED`, so a
  replay can wait on a row another writer holds.
- The uncapped client `limit` (Owner decisions).
- Replay against a live projector and reducer claim loop and a
  mixed-fleet core actor (Contention proof): the satellite has no claim
  loop, so this needs a core actor or a cited core proof.
- Re-probe without a restart, as for #336.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided by the lane: ON requires a non-nil audit appender (README, Lane
  gate), as for #336.
- Open: the uncapped `limit`. Core defaults to 100 and applies no upper
  bound, and the ON lane has no relay bound (OFF has 30 s). One request
  runs one UPDATE of `limit` rows and then `limit` sequential event
  inserts, so a very large `limit` can outlast the 45 s write timeout or
  the drain budget and strand the key `in_progress` with rows already
  pending. The satellite adds no cap (ADR-0002 forbids a second copy of
  core behavior; the lane host holds none by design,
  `api/admin_mutation_lane.go:28-30`). A cap, if wanted, belongs upstream
  in core.
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- Contention against a live projector and reducer claim loop, against skip
  and dead-letter over the same rows, and a mixed-fleet core actor.
- Request time at large `limit` values against the 45 s write timeout and
  the drain budget.
- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never expire,
  eshu-hq/eshu#11765).
- The cross-operation 409 on the shared ledger is core's fact
  (`go/coreserve/replay_postgres_test.go:71` at coreserve v0.3.0); the reopen
  lane is not built, so no satellite test drives it.
- PostgreSQL versions other than 18.7; the cold corebootstrap cost on the
  CI runner for a second scratch database (local warm run 1.3 s).
