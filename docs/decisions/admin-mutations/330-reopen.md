# #330 reopen

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/reopen` |
| Census row | #330 (`census:281`) |
| Leaf issue | eshu-hq/eshu-api#330 |
| Wave | 3, with #331 |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `f0b5ae9a3661` (the consumed parent; `reopenGrants`, `go/internal/core/admin/mutation/reopen.go:47-90`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:12-25`) |
| Consumed pin | coreserve v0.3.0 (`go.mod:7`), parent eshu-hq/eshu `f0b5ae9a3661` (`go.mod:35`) |

Status: lane merged dark (eshu-hq/eshu-api#330; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.3.0: the registry lists four operations, #336, #320,
#331 and #330 (`go/internal/core/admin/mutation/operation.go:29-46` at
`f0b5ae9a3661`), so this operation shipped in v0.3.0, not the planned
v0.4.0. Every core citation in this record was re-read at `f0b5ae9a3661`
for this lane: `go/internal/core/admin/mutation/`,
`go/internal/query/admin/reopen.go`,
`go/internal/query/admin/store/reopen.go`,
`go/internal/query/admin/store/scope_selector.go`,
`go/internal/query/admin/server_failure.go` and
`go/internal/query/admin/mutation_mounts.go`. Citations of other core
files are source reads at the core pin. Common rules, the common harness
and the common lane proof are in [README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in
  `recoveryRoutes` (`api/recovery.go:33-40`), registered inside
  `RequireAuth` with its slash twin (`api/router.go:89-92`), and forwards
  to core after the all-scopes authorizer (`api/recovery.go:93-105`).
- Core reopens completed work for one scope: succeeded reducer rows for
  `workload_materialization` and `submodule_pin`, or completed shared
  projection intents for `repo_dependency` (one intent per accepted unit).
  Domain, scope, reason and key are mandatory; `limit` defaults to 1000
  and is clamped to 1000 (`go/internal/query/admin/reopen.go:25-38`,
  `go/internal/query/admin/reopen.go:329-340`).

## Core handler and store

- Handler: `go/internal/query/admin/reopen.go:93-256`; resolve before
  claim `go/internal/query/admin/reopen.go:143-171`; duplicate handling
  `go/internal/query/admin/reopen.go:263-292`.
- Store: `go/internal/query/admin/store/reopen.go:145-256`; queries
  `go/internal/query/admin/store/reopen.go:33-141`; scope resolver
  `go/internal/query/admin/store/scope_selector.go:18-58`; fence
  `go/internal/query/admin/store/reopen.go:267-293`.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/reopen.go:137-141`); a shared key always passes.
- Mount: `MountReopen` behind `RequireSharedPrincipal`
  (`go/internal/query/admin/mutation_mounts.go:32-45`, `:71-75`).

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` (row
`coreserve.AdminMutationReopen`) and never copied into satellite code.
Basis: core's committed live proof `TestReopenLeastPrivilegeLive`
(`go/internal/core/admin/mutation/reopen_live_test.go:30`: trigger
accounting, sufficiency in three plan modes, per-unit necessity, denials)
was read, not run here. The satellite measured sufficiency of exactly these
rows through the lane (Lane, Proof) and the probe's refusal of one
missing unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `ingestion_scopes` | SELECT | `active_generation_id`, `scope_id`, `source_key` | the scope selector and the active-generation resolve |
| `ingestion_scopes` | UPDATE | `ingested_at` | the rollover fence's `FOR UPDATE` row lock only |
| `scope_generations` | SELECT | `generation_id`, `ingested_at`, `scope_id` | the active-generation resolve |
| `fact_work_items` | SELECT | `container_image_identity_v2_required`, `container_image_identity_v3_required`, `domain`, `generation_id`, `scope_id`, `stage`, `status`, `updated_at`, `work_item_id` | candidate select, the lock, the UPDATE's predicate and CASE arms |
| `fact_work_items` | UPDATE | `attempt_count`, `claim_until`, `container_image_identity_v2_authorized_status`, `container_image_identity_v3_authorized_status`, `failure_class`, `failure_details`, `failure_message`, `last_requeue_reason`, `lease_owner`, `next_attempt_at`, `reopened_at`, `status`, `updated_at`, `visible_at` | the `FOR UPDATE SKIP LOCKED` lock and the reset to pending |
| `shared_projection_intents` | SELECT | `acceptance_unit_id`, `completed_at`, `created_at`, `intent_id`, `projection_domain`, `scope_id`, `source_run_id` | candidate select, lock, RETURNING |
| `shared_projection_intents` | UPDATE | `completed_at`, `reopened_at` | the lock and the reopen |
| `shared_projection_acceptance` | SELECT | `acceptance_unit_id`, `scope_id`, `source_run_id`, `updated_at` | the accepted-unit join |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Twelve rows, 57 units (56 columns plus schema USAGE). The three
`admin_replay_requests` rows are the ledger shared with replay (#331)
(`go/internal/core/admin/mutation/replay_ledger.go:6-11`): a key one
operation used answers 409 on the other, measured here in both directions
(Lane, Proof). Audit events add INSERT on `governance_audit_events`
through the separate audit role (README, Role and grant discipline).

The `ingestion_scopes` UPDATE row is a residual, not only a lock
privilege. Measured as the reopen role:
`UPDATE ingestion_scopes SET ingested_at = '2000-01-01' WHERE scope_id = 'x'`
is allowed (SQLSTATE empty, zero rows), while `SET ingested_at = ingested_at`
and `SET active_generation_id = NULL` are 42501. Core states the same
residual: such a write fires the SECURITY DEFINER trigger
`scanner_advisory_scope_authority_epoch`
(`go/internal/core/admin/mutation/README.md:316-318`,
`go/internal/core/admin/mutation/replay_triggers_test.go:74-84`). README
Owner decisions 7 stays open.

## Transaction and locks

- The scope selector and the first active-generation resolve run
  autocommit before the claim (`go/internal/query/admin/reopen.go:147`,
  `go/internal/query/admin/store/reopen.go:145-155`).
- After the claim, one transaction with `SET LOCAL lock_timeout = '5s'`
  (`go/internal/query/admin/store/reopen.go:23`, `:192-204`). Core's comment
  says the timeout fires only on a relation-level wait
  (`go/internal/query/admin/store/reopen.go:20-22`); measured otherwise:
  the scope fence is a plain `FOR UPDATE`, so a scope row held by another
  transaction makes the reopen wait, and after 5.002 s it answers 500
  (Lane, Proof).
- Rollover fence: the scope row is locked with `FOR UPDATE`, then the
  active generation is re-resolved inside the transaction
  (`go/internal/query/admin/store/reopen.go:205-224`,
  `go/internal/query/admin/store/reopen.go:267-293`). A rollover moves the
  active-generation pointer under the same row lock, so none can land
  between the resolve and the commit. Measured: a rollover committed while
  the reopen waited (`Lock/transactionid`) made the reopen act on the new
  generation only.
- Every row lock after the fence is `FOR UPDATE SKIP LOCKED`
  (`go/internal/query/admin/store/reopen.go:61-67`, `:118-124`), so the
  fence cannot deadlock against workers; a held row is skipped, never
  reopened blind. The WHERE of each UPDATE rechecks the selection
  predicate after the lock.
- Conflict domain: reopens on one scope serialize on the `ingestion_scopes`
  row lock; other scopes do not block. The satellite adds no lock, cap,
  retry or dedup.

## Idempotency and ledger

- Expected refusals (unknown domain, unknown scope, ambiguous scope, no
  active generation) happen before the claim and leave the key unconsumed
  (`go/internal/query/admin/reopen.go:109-171`).
- The fingerprint covers domain, scope selector and the clamped limit
  (`go/internal/query/admin/reopen.go:309-320`): the same key with
  `limit` 5 answers 409, with `limit` 5000 the completed duplicate (5000
  clamps to the default 1000).
- The claim comes next, then the one-transaction reopen
  (`go/internal/query/admin/reopen.go:173-191`). A store error after the
  claim answers 500 with the key `in_progress`, so a retry answers 409
  (`go/internal/query/admin/reopen.go:192-225`). This includes the 5 s
  lock timeout: the caller needs a new key.
- Finalize records the combined reducer and intent ids on the detached 2 s
  context (`go/internal/query/admin/reopen.go:227-239`). Ledger rows never
  expire (`go/internal/query/admin/finalize.go:27-35`; eshu-hq/eshu#11765).

## Audit ordering

- Denials before the claim: unknown domain, missing reason, missing key,
  unauthorized, unknown scope, ambiguous scope, no active generation
  (`go/internal/query/admin/reopen.go:109-165`). A missing `scope_id`
  answers 400 with no event (`go/internal/query/admin/reopen.go:119-122`).
- `reopen_accepted` is appended after the ledger finalize, after the
  commit, on the detached finalize context
  (`go/internal/query/admin/reopen.go:241`). A completed duplicate records
  `reopen_idempotent_replay`; a different fingerprint
  `reopen_idempotency_key_reused`
  (`go/internal/query/admin/reopen.go:263-292`). A failed finalize answers
  500 with no accepted event.
- Audit is not transactional with the reopen and a nil appender drops
  events (README, Audit).

## Deadlines and drain

- One transaction bounded by the 1000-row clamp and `SKIP LOCKED`; the
  5 s `lock_timeout` bounds the fence wait. Inside the 45 s write timeout
  (`cmd/eshu-api/main.go:140`, applied at `:153`). The ON lane has no relay
  bound (OFF has 30 s, `api/dispatch.go:46`).
- The pool sets no `statement_timeout`; only core's 5 s `lock_timeout`
  inside its transaction bounds waits. A role-level `statement_timeout`
  belongs to provisioning (Blocked on).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close at the end of the drain budget
  cancels a mutation that has not committed, and ledger rows never expire.

## Contention proof

Added to the common harness:

- Same key and different keys on one scope: rows reopen once, and the
  second request finds nothing left to reopen. Measured (Lane, Proof).
- A concurrent lock on candidate rows: the row is skipped, never reopened
  blind. Measured with a superuser `FOR UPDATE`, not a live worker.
- A concurrent generation rollover: reopen acts on the generation active at
  the fence, never the superseded one. Measured.
- Reopen against refinalize on the same scope (README, #328): the lock
  hold and the loser's outcome are recorded, zero 40P01. Not run.
- A replica SIGKILL before finalize leaves the key `in_progress`. Not run.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The 422 refusal bodies (unknown domain, no active generation) and the
  409 ambiguous-scope body are core's own, served by core's handler.
- The reopen stamps `reopened_at` and the `admin_reopen` requeue reason;
  the scratch database is bootstrapped at the consumed parent, which
  carries those columns.

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #331 pattern
([331-replay.md](331-replay.md), Lane). Files:
`cmd/eshu-api/admin_mut_reopen_boot.go` (the wirer, registered from
`init`), its hermetic tests `admin_mut_reopen_boot_test.go` and
`admin_mut_reopen_guard_test.go`, and the live proof
`admin_mut_reopen_live_test.go`, `admin_mut_reopen_live_cases_test.go`,
`admin_mut_reopen_live_fence_test.go` and
`admin_mut_reopen_live_db_test.go`. It reuses the shared two-pass boot
(`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`), probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) and the #336 and #331 test
helpers unchanged; no existing file changed.

- Flag `ESHU_API_ADMIN_MUTATION_REOPEN_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool, no
  probe, today's forward byte for byte on the route, its slash twin and the
  `/api/v1` alias.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_REOPEN_DSN`
  (`ESHU_API_ADMIN_WRITE_REOPEN_MAX_CONNS`, default and minimum 2, pool label
  `admin_mutation_reopen`) and the shared governance audit pool on
  `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the reopen row of
  `AdminMutationOperations` (12 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible and failed are missing pieces (local 503).
- Seams: `wireReopen` is `wireReopenWith(deps, adminMutationManifest,
  coreserve.MountAdminReopen)`. The manifest lookup and the mount are
  arguments, not package variables, so the hermetic tests run in parallel
  and change no package state. A registry miss is the only boot refusal;
  a nil Writer, Audit or Probe seam, a missing pool, a failed probe, a nil
  appender or a mount error is a missing piece.
- The handler is `coreserve.MountAdminReopen` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key. `TestReopenLaneMountKeepsCoreGuard` proves the guard: with
  no shared context, core's guard 503 and zero store contacts; with it,
  the same counting store is reached.
- Statements per request (core's), on the writer pool: the scope selector
  (`ingestion_scopes`) and active-generation resolve (`scope_generations`
  LEFT JOIN `ingestion_scopes`), autocommit; the ledger claim
  (`INSERT ... ON CONFLICT DO NOTHING`, then a SELECT of the existing row
  on conflict); one transaction with `SET LOCAL lock_timeout = '5s'`, the
  scope row `FOR UPDATE`, the re-resolve, then either the
  `fact_work_items` candidate select, `FOR UPDATE SKIP LOCKED` and
  UPDATE, or the `shared_projection_intents` JOIN
  `shared_projection_acceptance` select, `FOR UPDATE SKIP LOCKED` and
  UPDATE; the finalize UPDATE on the detached 2 s context. Audit appends
  go through the audit pool and are never transactional with the
  mutation.

Proof (measured, 2026-11-29, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `f0b5ae9a3661`):
`TestAdminMutationReopenLive` in the live-postgres CI job, roles built only
from `Grant.Statement`, schema USAGE revoked from PUBLIC. The serves boot
turns on the reopen and replay lanes together (reopen writer, replay
writer and audit role; three probe passes). In `force_generic_plan`,
`force_custom_plan` and `auto` (asserted with `current_setting`):

- `workload_materialization` by source key: 200, `duplicate` false, the
  one active-generation row reopened on the active generation; the row is
  `pending` with `last_requeue_reason` `admin_reopen`, `reopened_at` set,
  `attempt_count` 0; the superseded-generation row and the claimed row are
  untouched; ledger `completed`. Same key on the route and on `/api/v1`:
  200 `duplicate` true, total 1. Same key with `limit` 5: 409; with `limit`
  5000: the duplicate 200.
- `submodule_pin`: 200, one row reopened. `repo_dependency`: 200, two
  intents reopened (`completed_at` cleared, `reopened_at` set). The
  workload domain again with a new key: 200, total 0.
- Unknown scope 404, unknown domain 422, a scope with no generation 422,
  an ambiguous selector (one scope's id is another's source key) 409; none
  consumes its key. Missing reason, missing key, missing `scope_id` and
  bad JSON: 400. Wrong shared key: host 401. Slash twin: library mux 404.
- Shared ledger, both directions: a replay-completed key on reopen answers
  409 `idempotency_key was already used with different reopen
  parameters`; a reopen-completed key on replay answers 409 with
  `different replay parameters`.
- Audit deltas, actor class `shared_token`: `reopen_accepted` 4,
  `reopen_idempotent_replay` 3, `reopen_idempotency_key_reused` 2, and 1
  each of `reopen_refused_unknown_scope`, `reopen_refused_unknown_domain`,
  `reopen_refused_no_active_generation`, `reopen_refused_ambiguous_scope`,
  `reopen_refused_missing_reason`, `reopen_refused_missing_idempotency_key`,
  plus `replay_accepted` 1 and `replay_idempotency_key_reused` 1; the
  missing-scope 400, bad JSON, 401 and 404 append nothing.
- Metrics on `GET /metrics` per boot:
  `eshu_dp_reducer_requeue_total{reason="admin_reopen"}` 2,
  `eshu_api_admin_mutation_lane_total{operation="reopen"}` ok 7, rejected
  11, failed 0, `eshu_api_db_pool_max_open_connections{pool="admin_mutation_reopen"}` 2.
- Denied as 42501 (positive control passes): the writer on UPDATE of
  `active_generation_id` and `SET ingested_at = ingested_at`, SELECT of
  `payload` and `ingested_at`, and DELETE on `ingestion_scopes`; `payload`,
  `SELECT *`, `failure_message`, UPDATE of `domain` and DELETE on
  `fact_work_items`; `payload`, UPDATE of `payload` and DELETE on
  `shared_projection_intents`; UPDATE on `shared_projection_acceptance` and
  `scope_generations`; SELECT of `status` and `payload` on
  `scope_generations`, of `generation_id` and `accepted_at` on
  `shared_projection_acceptance`, of `created_at` and `completed_at` on
  `admin_replay_requests` (real columns the manifest does not grant,
  confirmed in `information_schema` first); INSERT on `fact_replay_events`; DELETE on
  `admin_replay_requests`; SELECT on `workflow_work_items`; any
  `governance_audit_events` access. The audit role on `ingestion_scopes`,
  `fact_work_items`, `shared_projection_intents` and
  `admin_replay_requests`. The residual write of `ingested_at` is allowed
  (Tables and verbs).
- Fail closed (local 503, row unchanged, no ledger row, no audit row): the
  `ingestion_scopes` UPDATE(`ingested_at`) unit removed (`schema probe for
  the reopen writer role: incompatible (privilege_missing=1)`), a superuser
  writer login (`failed (reason=connect_superuser)`), an audit role without
  the probe rows, either DSN absent; one login for both pools refuses the
  boot.
- Grant revoked after boot (the probe cannot see it), no role name or
  password in any body, no audit row, `postgres.store.error` with SQLSTATE
  42501 in the log: UPDATE(`last_requeue_reason`) on `fact_work_items`,
  UPDATE(`reopened_at`) on `shared_projection_intents` and
  UPDATE(`ingested_at`) on `ingestion_scopes` each answer 500
  `{"detail":"reopen failed","error":"Internal Server Error"}` with nothing
  changed, the key `in_progress`, a retry 409 and the lane counter `failed`
  1. UPDATE(`completed_at`) on `admin_replay_requests` answers 500 `reopen
  applied but recording its idempotency outcome failed` with the row
  already `pending`, the key `in_progress`, a retry 409 and `failed` 1.
  SELECT(`source_key`) on `ingestion_scopes` answers 500 `reopen scope
  resolution failed` before the claim: no ledger row, a retry answers 500
  again, `failed` 2.
- Scope fence: a succeeded row held `FOR UPDATE` by another transaction is
  skipped (200, nothing reopened, the row still `succeeded`). A rollover
  (old generation superseded, a new active generation with a succeeded row,
  the pointer moved) committed while the reopen waited on
  `Lock/transactionid`: 200 on the new generation, reopening only the new
  row; the old row untouched. The scope row held past the timeout: 500
  `reopen failed` after 5.002 s, key `in_progress`, row unchanged, retry
  409, `failed` up by 1.
- OFF with both DSNs set: forwarded to core, no pool, no row or ledger
  change.
- Two replicas, writer and audit pools of 4, four clients each with
  distinct keys, `limit` 10, 251 succeeded rows on one scope: counts sum to
  251 over 34 requests (under 100 ms wall over local warm runs),
  0 failures, 0 deadlocks, every row
  `pending` with `admin_reopen`, one accepted audit row per 200. One key
  posted 8 times across both replicas: one fresh 200 and seven in-progress
  409 (the test also accepts a completed duplicate 200), the row reopened
  once.
- Mutation checks: mounting without the audit appender fails the audit
  delta; dropping the writer probe call fails the writer-incompatible
  hermetic case; mounting `coreserve.MountAdminReplay` in `wireReopen`
  fails the ON hermetic test.

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` set at provisioning: the pool sets none.
- The `ingestion_scopes` UPDATE(`ingested_at`) residual (Tables and verbs;
  README, Owner decisions 7).
- A reopen that waits more than 5 s on the scope row (a slow rollover, or
  many reopens on one scope) answers 500 and strands its key
  `in_progress` for good; the caller needs a new key. This is core's
  behavior; the satellite adds no retry or cap.
- Reopen against refinalize (#328) on one scope, and against a live
  reducer and projector claim loop (Contention proof): the satellite has
  no claim loop, so this needs a core actor or a cited core proof.
- Re-probe without a restart, as for #336.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Open: the `ingestion_scopes` UPDATE residual (README, Owner decisions
  7). Measured: the role can write `ingested_at` on any scope row, which
  fires the SECURITY DEFINER `scanner_advisory_scope_authority_epoch`
  trigger; it cannot move `active_generation_id`.
- Decided by the lane: ON requires a non-nil audit appender (README, Lane
  gate), as for #336 and #331.
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- Reopen against refinalize (#328) on one scope; a live reducer or
  projector claim loop; a mixed-fleet core actor.
- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never expire,
  eshu-hq/eshu#11765).
- PostgreSQL versions other than 18.7; the cold corebootstrap cost on the
  CI runner for a third scratch database (local warm run 1.3 s; the live
  test adds about 8.5 s, 5 s of it the lock-timeout case).
