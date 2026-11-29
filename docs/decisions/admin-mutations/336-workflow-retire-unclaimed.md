# #336 workflow-retire-unclaimed

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/workflow-retire-unclaimed` |
| Census row | #336 (`census:285`) |
| Leaf issue | eshu-hq/eshu-api#336 |
| Wave | 1, first lane after scaffolding |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is registered with its slash twin inside `RequireAuth` ahead of
  the generic relay (`api/router.go:55-56`) and forwards to core after the
  all-scopes authorizer (`api/retireunclaimed.go:76-88`).
- Core retires at most 100 never-claimed pending `workflow_work_items` rows
  of one deconfigured collector instance to `failed_terminal`. An unknown
  instance answers 404, a still-configured instance answers 409
  (`go/internal/query/admin/retire_unclaimed.go:46-102`).
- There is no in-handler admin gate; the only guard besides input checks
  is the nil-store 503 (`go/internal/query/admin/retire_unclaimed.go:47-50`).
  For a non-shared class the route policy is the gate (README, Auth).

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

Source-derived, superseded by core's exported manifest.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `collector_instances` | SELECT | gate probe: known and active; and the NOT EXISTS recheck inside the retire statement | `go/internal/storage/postgres/control_retire_unclaimed_sql.go:14-29`, `go/internal/storage/postgres/control_retire_unclaimed_sql.go:39-46` |
| `workflow_work_items` | SELECT, UPDATE | candidate select, `FOR NO KEY UPDATE ... SKIP LOCKED`, terminal update and RETURNING | `go/internal/storage/postgres/control_retire_unclaimed_sql.go:71-116` |

Audit events add INSERT on `governance_audit_events` through the separate
audit role (README, Role and grant discipline).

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
  write timeout (`cmd/eshu-api/main.go:224`) both exceed it.
- No ledger row exists, so a pod kill leaves nothing stranded. The lack of
  graceful shutdown (`cmd/eshu-api/main.go:211`) is not a blocker for this
  record.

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

## Blocked on

- Scaffolding: writer pool, lane host and flag switch, audit appender and
  instruments wiring, coreserve v0.3.0 consume, harness, schema gate.
- coreserve v0.3.0 (eshu-hq/eshu#11666; the issue title still says apilib):
  a per-operation mount and a constructor taking `*sql.DB`.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Whether ON must require a non-nil audit appender, which is stricter than
  core's nil-disable.

## Unverified

- No test, build or live database run backs this record.
- The grant manifest omits RETURNING-only columns beyond what the SQL
  shows; the full column list is core's exported manifest to fix.
- The retire statement was not run against a database here, so the claim
  that a claim and a retire never deadlock rests on the lock-order comment
  and core's own tests, which were not read.
