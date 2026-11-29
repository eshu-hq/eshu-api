# #336 workflow-retire-unclaimed

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/workflow-retire-unclaimed` |
| Census row | #336 (`census:285`) |
| Leaf issue | eshu-hq/eshu-api#336 |
| Wave | 1, first lane after scaffolding |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `5170221d7359` (merge of PR #11803) |
| Consumed pin | coreserve v0.3.0 (`go.mod:7`), parent eshu-hq/eshu `f0b5ae9a3661` (`go.mod:35`) |

Status: lane merged dark (PR-B of eshu-hq/eshu-api#336; see Lane below).
It authorizes no enablement and no writer credential.
"Tables and verbs" holds core's measured manifest at the manifest pin, and
any `go/internal/core/admin/mutation/` citation or `(measured)` label in
the record is at that pin; every other section is a source read at the core
pin. Common rules, the common
harness and the common lane proof are in [README.md](README.md).

## Today

- Flag off (the default), as before: the route is registered with its slash twin inside `RequireAuth` ahead of
  the generic relay (`api/router.go:55-56`) and forwards to core after the
  all-scopes authorizer (`api/retireunclaimed.go:76-88`).
- Core retires at most 100 never-claimed pending `workflow_work_items` rows
  of one deconfigured collector instance to `failed_terminal`. An unknown
  instance answers 404, a still-configured instance answers 409
  (`go/internal/query/admin/retire_unclaimed.go:46-102`).
- There is no in-handler admin gate; the only guard besides input checks
  is the nil-store 503 (`go/internal/query/admin/retire_unclaimed.go:47-50`).
  For a non-shared class the route policy is the gate (README, Auth). Core's
  per-route mount for this operation adds the `RequireSharedPrincipal`
  guard (`go/internal/core/admin/mutation/retire_unclaimed.go:17-35`,
  `go/internal/query/admin/mutation_mounts.go:77-81`, both at the manifest
  pin).
- Flag on: the lane below runs core's own handler in eshu-api.

## Core handler and store

- Handler: `go/internal/query/admin/retire_unclaimed.go:46-102`. The store
  wrapper maps core's sentinel refusals onto the admin port
  (`go/internal/query/admin/store/retire_unclaimed.go:24-53`).
- Store: `go/internal/storage/postgres/control_retire_unclaimed.go:72-116`.
  The gate probe runs first (`go/internal/storage/postgres/control_retire_unclaimed.go:90-99`),
  then one retire statement (`go/internal/storage/postgres/control_retire_unclaimed.go:109`).
- The admission pin freezes the shape
  (`go/internal/query/admin/retire_unclaimed_admission.go:97-118`).

## Tables and verbs

Basis: measured is asserted by core's committed live proof
`TestWorkflowRetireUnclaimedLeastPrivilegeLive` or
`TestAuditAppendLeastPrivilegeLive` at `5170221d7359` on PostgreSQL 18.7;
measured ad hoc is a one-off run with no committed test; read is a source
read. Source: `go/internal/core/admin/mutation/retire_unclaimed.go:42-77`
(`workflowRetireUnclaimedGrants`); this section cites `5170221d7359`.
Object, Privilege, Columns and Trigger cells are measured (sufficient in
all three plan modes, every unit necessary under `force_generic_plan`);
Needed by cells are read.

| Object | Privilege | Columns | Needed by (read) | Trigger |
| --- | --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement | none |
| `collector_instances` | SELECT | `collector_kind`, `deactivated_at`, `enabled`, `instance_id` | gate probe and the active recheck (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:14-29`, `go/internal/storage/postgres/control_retire_unclaimed_sql.go:39-46`) | none |
| `workflow_work_items` | SELECT | `attempt_count`, `collector_instance_id`, `collector_kind`, `current_claim_id`, `scope_id`, `status`, `updated_at`, `work_item_id` | candidate select and lock-step rechecks (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:72-92`), RETURNING (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:111-113`) | none |
| `workflow_work_items` | UPDATE | `current_claim_id`, `current_owner_id`, `last_failure_class`, `last_failure_message`, `last_failure_operation`, `last_failure_terminal`, `lease_expires_at`, `status`, `updated_at` | the terminal UPDATE (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:94-103`) and the `FOR NO KEY UPDATE` row lock (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:92`) | none |
| `scanner_advisory_public_registrations` | SELECT | `active`, `advisory_scope_id`, `collector_instance_id` | first IF of `eshu_security.guard_public_advisory_completion_v1`, under a generic plan only (`go/internal/storage/postgres/migrations/260_scanner_public_advisory_completion_guard.sql:11-18`) | `scanner_public_advisory_completion_guard` |
| `scanner_image_target_attempts` | SELECT | `scan_scope_id`, `work_item_id` | WHERE and RETURNING of the attempt UPDATE in `mark_scanner_image_target_attempt` (`go/internal/storage/postgres/migrations/240a_scanner_image_targets.sql:64-81`) | `workflow_scanner_image_attempt_state` |
| `scanner_image_target_attempts` | UPDATE | `finished_at`, `status` | SET of that attempt UPDATE (`go/internal/storage/postgres/migrations/240a_scanner_image_targets.sql:68-73`) | `workflow_scanner_image_attempt_state` |

Measured (`go/internal/core/admin/mutation/retire_unclaimed_live_test.go`,
modes `:40-50`): 4 relations plus schema USAGE, 29 units (28 columns).

- `last_failure_message` is write-only: its UPDATE unit is necessary and
  SELECT on it is denied (`:59`). `configuration`, `last_failure_status_code`,
  SELECT `*`, UPDATE of `attempt_count`, DELETE, INSERT, `fact_work_items` and
  `governance_audit_events` are denied (`:58-76`).
- Without that UPDATE unit the route answers 500, no row changes, no audit
  row (`:79-92`). The non-internal UPDATE triggers on updated tables are
  exactly the Trigger column's two (`:95-132`).

Registrations row: necessary under `force_generic_plan` (measured). The
guard trigger is `BEFORE UPDATE OF status` with no WHEN clause
(`go/internal/storage/postgres/migrations/260_scanner_public_advisory_completion_guard.sql:86-89`,
read). Retention (read): kept until core migration 372 is applied in every
target environment. Correction: 372 is embedded at the consumed parent
`f0b5ae9a3661`. A corebootstrap run at that parent applied 398 migrations,
the last `372_scanner_public_advisory_completion_guard_when.sql` (measured
ad hoc, 2026-11-29, PostgreSQL 18.7). The row carries `RetiredBy` that
migration (`go/internal/core/admin/mutation/retire_unclaimed.go` at
`f0b5ae9a3661`): it still renders and is still granted, but the necessity
check exempts it rather than deleting it
(`go/internal/core/admin/mutation/AGENTS.md:33-38`,
`go/internal/core/admin/mutation/README.md:57-60`, both at the manifest
pin). The earlier "core main ends at 371" line was true at the manifest
pin only.

Attempts rows: without any one of the 4 attempts units the git retire
works and the `scanner_worker` retire is denied with no row changed
(measured, same test file, `:181-213`). The trigger's `WHEN
(NEW.collector_kind = 'scanner_worker' AND OLD.status IS DISTINCT FROM
NEW.status)` (`go/internal/storage/postgres/migrations/240a_scanner_image_targets.sql:82-86`)
makes them needed for every `scanner_worker` retire and no other kind (read).
They stay necessary in all three plan-mode runs below (measured ad hoc).

### Plan cache mode

- Finding (read): a custom plan folds the guard's registrations subquery
  away, a generic plan keeps it, and `auto` can switch to generic later
  (`go/internal/core/admin/mutation/README.md:81-85`).
- Measured ad hoc, 2026-11-29, on a scratch copy of core at `5170221d7359`
  changing only `minimalityMode` and the seed's ANALYZE (`:72`, `:310` of
  `go/internal/core/admin/mutation/harness_test.go`): `force_custom_plan`,
  and `auto` without the ANALYZE (a fresh database), report the 3
  registrations units "not needed"; `auto` with it passes all 35 subtests (29 necessity units).
- Consequence: a role without the registrations row passes on a fresh
  database and fails later with 42501 (core's 500) once the plan goes
  generic; hence necessity under `force_generic_plan` only
  (`go/internal/core/admin/mutation/harness_test.go:65-72`).

### Audit role

Source: `auditAppendGrants`,
`go/internal/core/admin/mutation/audit_append.go:9-23`. Measured by
`TestAuditAppendLeastPrivilegeLive`: an insert and its `ON CONFLICT` replay
pass in all three plan modes; all 17 units are necessary (generic plan).

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | the insert |
| `governance_audit_events` | INSERT | `actor_class`, `actor_id_hash`, `correlation_id`, `decision`, `event_id`, `event_type`, `occurred_at`, `persisted_at`, `policy_revision_hash`, `reason_code`, `scope_class`, `scope_id_hash`, `service_principal_id`, `tenant_id`, `workspace_id` | the insert (`go/internal/storage/postgres/governance/audit/store.go:73-94`) |
| `governance_audit_events` | SELECT | `event_id` | the `ON CONFLICT (event_id)` target |

No operation role holds anything on `governance_audit_events` and the audit
role holds nothing else (read,
`go/internal/core/admin/mutation/audit_append.go:25-28`). An operation-role
INSERT there and an audit-role read of `workflow_work_items` are denied
(measured, `go/internal/core/admin/mutation/retire_unclaimed_live_test.go:67`, `:74`).

## Transaction and locks

- No explicit transaction. The gate probe and the retire statement are two
  autocommit statements on the store's database handle
  (`go/internal/storage/postgres/control_retire_unclaimed.go:109`,
  `go/internal/storage/postgres/control_retire_unclaimed.go:168`).
- The retire statement selects up to 100 candidates newest first without
  locking, then locks the still-eligible rows in `work_item_id COLLATE "C"`
  order with `FOR NO KEY UPDATE ... SKIP LOCKED`
  (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:71-92`).
  That is the order the claim path locks in, so a claim and a retire over
  one row serialize on the row lock and never deadlock
  (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:60-70`).
- The reactivation recheck shares the statement snapshot with the row
  locks: a reactivation that commits after the gate probe retires nothing
  (`go/internal/storage/postgres/control_retire_unclaimed_sql.go:31-46`).

## Idempotency and ledger

- No key, no ledger row, no detached finalize, and none is permitted by the
  pin. The mutation is state-idempotent: a re-run touches only rows still
  pending with no claim, concurrent duplicates both execute on disjoint
  row sets, and a duplicate returns the residue or a zero count
  (`go/internal/query/admin/retire_unclaimed_admission.go:97-108`).
- Do not copy a ledger onto this writer: the first count would replay
  instead of draining (same lines). Idempotency is "state-idempotent, not
  exactly-once".

## Audit ordering

- The audit set is frozen at 3 events and 3 silent paths
  (`go/internal/query/admin/retire_unclaimed_admission.go:110-118`).
- Events: allowed `retire_unclaimed_accepted` after the autocommit UPDATE
  succeeds (`go/internal/query/admin/retire_unclaimed.go:90`); denied
  `retire_unclaimed_refused_unknown_instance` on 404
  (`go/internal/query/admin/retire_unclaimed.go:74`); denied
  `retire_unclaimed_refused_instance_active` on 409
  (`go/internal/query/admin/retire_unclaimed.go:79`).
- Silent: 400 validation, the 503 nil-store answer and 500 or 499 store
  failure. The lane must preserve that set, not add audits.
- Each append runs inline on the request context, bounded at 500 ms, and an
  append error is discarded (README, Audit). The event is not transactional
  with the UPDATE.

## Deadlines and drain

- One short autocommit statement over at most 100 rows; no drain and no
  long wait. The relay bound of 30 s (`api/dispatch.go:46`) and the 45 s
  write timeout (`cmd/eshu-api/main.go:156`) both exceed it.
- No ledger row exists, so a process death leaves nothing stranded.
  eshu-api drains on SIGTERM since PR eshu-hq/eshu-api#507 (README,
  Cross-cutting risks); this record never depended on it.

## Contention proof

Added to the common harness:

- Concurrent retires across replicas, a collector claim and a
  reactivation flip over one instance. Every row has exactly one winner,
  the sum of returned counts equals the rows retired, and a committed
  reactivation retires nothing.
- Retire against the claim path on the same `workflow_work_items` rows with a
  live claim loop: zero 40P01.
- Two identical requests at once: both execute, the counts sum to the rows
  retired, and no response replays another's count.

## Lane proof

The common lane proof applies (README). Operation-specific additions:

- The three audit events and the three silent paths match core exactly.
  The `eshu_dp_workflow_unclaimed_retired_total` counter increments only on
  a nonzero count, labeled by collector kind and instance
  (`go/internal/query/admin/retire_unclaimed_admission.go:120-122`), and is
  emitted by the eshu-api process: the store takes its instruments from the
  wiring (`go/internal/query/admin/store/postgres.go:47-58`).
- Once the lane is ON, eshu-api is the sole audit author for this route;
  the pin's single-author rule is about the forwarded path
  (`go/internal/query/admin/retire_unclaimed_admission.go:117-118`).
- The 404 and 409 bodies keep the `collector_kind/collector_instance_id`
  text.
- The live grant proof sets `plan_cache_mode` per pool and asserts it with
  `current_setting`: sufficiency under all three modes, necessity under
  `force_generic_plan` only. Production must not pin a mode to dodge a grant.
- Column-unit necessity rule: a unit is one column of one table row, or the
  schema row. The manifest minus one unit fails the retire with 42501
  (42P01 for the schema row) and changes no row; a unit only the attempt
  trigger needs fails the `scanner_worker` retire and leaves git working; a
  row left with no columns is dropped, never widened
  (`go/internal/core/admin/mutation/harness_test.go:179-226`,
  `go/internal/core/admin/mutation/retire_unclaimed_live_test.go:181-213`).
- The proof seeds a deconfigured `scanner_worker` instance with an attempt
  chain (`go/internal/core/admin/mutation/AGENTS.md:39-41`) and runs pools
  with `search_path` `public` (`go/internal/core/admin/mutation/harness_test.go:153`):
  the attempt function pins none (`go/internal/storage/postgres/migrations/240a_scanner_image_targets.sql:64-65`).

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497). Files:
`cmd/eshu-api/admin_mut_workflow_retire_unclaimed_boot.go` (the wirer),
`cmd/eshu-api/admin_mutation_pools.go` (writer and audit pools, the only
production importer of `internal/adminwrite`),
`cmd/eshu-api/admin_mutation_probe.go` (boot probe policy) and the host's
two-pass boot in `cmd/eshu-api/admin_mutation_boot.go`.

- Flag `ESHU_API_ADMIN_MUTATION_WORKFLOW_RETIRE_UNCLAIMED_COMPUTE`, read once
  at boot. Off: no pool, no probe, today's forward byte for byte.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN`
  and one governance audit pool on `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two
  logins, `search_path` forced to `public`, primary pin, opened lazily
  through `coreserve.NewBoundedConnector`. The two ceilings join the auth
  library pools on the primary line (`validatePrimaryLine`).
- Boot probe (`ProbeAdminMutationSchema`, 5 s): the writer role against the
  `AdminMutationOperations` row (7 rows, 29 units), the audit role against
  `GovernanceAuditAppendGrants` (3 rows, 17 units); both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves. Unknown (a
  database ahead of the pinned core) logs one WARN and, like incompatible
  or a failed probe, is a missing piece (local 503): a host policy that
  core does not set, decided by the owner (README, Owner decision 8).
- The handler is `coreserve.MountAdminWorkflowRetireUnclaimed` on its own
  mux, behind `RequireSharedPrincipal`. The host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key, which closes the #497 injector item. Non-shared callers get
  the host 401 before the guard, so the guard's 403 is unreachable here.
  No test drives that 403. The replacement proof is the host 401 test plus
  `TestRetireUnclaimedLaneMountKeepsCoreGuard`
  (`cmd/eshu-api/admin_mut_workflow_retire_unclaimed_guard_test.go`): with no
  shared context injected, core's own guard answers its 503, which differs
  from the lane's `"reason":"unconfigured"` 503, and a counting store is
  never reached. A paired run with the shared context does reach it. The test
  fails if the mount skipped the guard.
- ON requires the audit appender (README, Lane gate), stricter than
  core's nil-disable. That owner decision is taken here: a nil appender is a
  missing piece.
- Statements per request (core's): the gate SELECT on
  `collector_instances`, one retire statement on `workflow_work_items`
  (candidate SELECT, `FOR NO KEY UPDATE SKIP LOCKED`, UPDATE RETURNING) with
  the two invoker triggers, and the audit INSERT ... `ON CONFLICT (event_id)
  DO NOTHING` on the audit pool. Per boot: at most three read-only SELECTs
  per probed role.

Proof (measured, 2026-11-29, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `f0b5ae9a3661`):
`TestAdminMutationWorkflowRetireUnclaimedLive` in the live-postgres CI
job, roles built only from `Grant.Statement`, schema USAGE revoked from
PUBLIC. In `force_generic_plan`, `force_custom_plan` and `auto` (asserted
with `current_setting`): 200 count 8, re-run 200 count 0, `/api/v1` alias
200, `scanner_worker` 200 count 2 with both attempts finished, 404 and 409
naming `kind/instance`, 400, host 401, slash twin and subpath 404; audit
rows +4 accepted, +1 per refusal, actor class `shared_token`. Denied as
42501: the writer on `configuration`, `last_failure_message`, `SELECT *`,
UPDATE of `attempt_count` and any `governance_audit_events` access; the
audit role on `workflow_work_items` and `configuration`. Fail closed (local
503, no row, no audit): one UPDATE unit revoked, a superuser writer login,
an audit role without the probe rows, either DSN absent; one login for both
pools refuses the boot. Contention: two boots with writer and audit pools of
4, four clients each, 250 items: counts sum to 250, every row retired once,
zero 5xx, zero deadlocks, one accepted audit row per 200; a committed
reactivation then answers 409 and changes nothing. Mutation check: with the
probe policy passing incompatible, the revoked-unit boot answered 500 and
the unprobed audit role served, so the fail-closed subtests fail.
Cold corebootstrap build: 13.0 s wall, 78 s user on 16 cores (measured
locally; the CI runner cost is NOT_CHECKED until the first CI run).

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` set at provisioning: the lane has no
  deadline of its own (Deadlines and drain), so a hung statement holds one
  of the 2 default connections per replica.
- Re-probe without a restart: a primary outage at boot leaves the lane on
  the local 503 until the pod restarts.
- The retire against the live claim path (Contention proof, second
  bullet): no core claim actor is exported to the satellite, so that proof
  needs one or a cited core proof.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided by the lane: ON requires a non-nil audit appender (Lane).
- Closed by the probe: the boot probe needs the full manifest, so the
  writer role holds the attempts rows. The options as they stood: grant SELECT(`scan_scope_id`, `work_item_id`) and
  UPDATE(`finished_at`, `status`) on `scanner_image_target_attempts` to the
  #336 role, or refuse `scanner_worker` instances in the lane. Grant: column
  grants are table-wide, so the role can set `status` and `finished_at` on
  any attempt row (read). Refuse: without the rows every `scanner_worker`
  retire fails with 42501 (measured) and core's 500 (read), and refusing needs a
  satellite check ahead of core's handler, unlike the OFF path, README
  "Lane gate" and "Common lane proof" (read).

## Unverified

- Retire against a live claim loop on the same rows: no claim actor is
  exported, so the lock-order claim rests on the lock-order comment and
  core's own tests.
- PostgreSQL versions other than 18.7; whether 372 is applied in any
  deployed environment; the `role` startup parameter behind a connection
  pooler.
- Sufficiency under `auto` is a positive check only.
- The cold corebootstrap build on a 4-vCPU CI runner.
- The live proof runs `go run .../coreserve/internal/corebootstrap`, an
  internal command of the nested coreserve module, not an export. Its README
  names `scripts/run-coreserve-live-consumer.sh` as the intended caller, and a
  later coreserve tag could move it (the proof would then fail loudly). Ask
  core (eshu-hq/eshu#11666) to bless this caller or export a bootstrap entry.
- Core's retire log line goes to `slog.Default`, outside the boot's JSON
  logger unless the process default is set; not checked in `main.go`.
