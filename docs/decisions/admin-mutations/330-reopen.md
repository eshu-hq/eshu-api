# #330 reopen

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/reopen` |
| Census row | #330 (`census:281`) |
| Leaf issue | eshu-hq/eshu-api#330 |
| Wave | 3, with #331 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and not measured. Core's
registry lists only #336
(`go/internal/core/admin/mutation/operation.go:26-37` at `5170221d7359`);
core's exported manifest and live least-privilege test replace this
record's manifest when this operation's core PR of eshu-hq/eshu#11666
merges (planned for coreserve v0.4.0; README, Library vehicle).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `recoveryRoutes` (`api/recovery.go:26-40`),
  registered inside `RequireAuth` with its slash twin
  (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`).
- Core reopens completed work for one scope: succeeded reducer rows for
  `workload_materialization` and `submodule_pin`, or completed shared
  projection intents for `repo_dependency`. Reason and key are mandatory;
  the default bound is 1000 rows
  (`go/internal/query/admin/reopen.go:25-38`,
  `go/internal/query/admin/reopen.go:109-132`).

## Core handler and store

- Handler: `go/internal/query/admin/reopen.go:93-250`; resolve before
  claim `go/internal/query/admin/reopen.go:143-171`.
- Store: `go/internal/query/admin/store/reopen.go:163-256`; queries
  `go/internal/query/admin/store/reopen.go:33-141`; scope resolver
  `go/internal/query/admin/store/scope_selector.go:18-58`.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/reopen.go:137-141`); a shared key always passes.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `ingestion_scopes` | SELECT, UPDATE on at least one column | selector resolve, and the rollover fence `FOR UPDATE` row lock, which needs UPDATE | `go/internal/query/admin/store/reopen.go:267-272`, `go/internal/query/admin/store/scope_selector.go:18-25` |
| `scope_generations` | SELECT | active-generation resolve | `go/internal/query/admin/store/reopen.go:33-41` |
| `fact_work_items` | SELECT, UPDATE | candidate select, `FOR UPDATE SKIP LOCKED`, reset to pending | `go/internal/query/admin/store/reopen.go:45-87` |
| `shared_projection_intents` | SELECT, UPDATE | candidate select, lock, clear `completed_at` | `go/internal/query/admin/store/reopen.go:96-141` |
| `shared_projection_acceptance` | SELECT | accepted-unit join | `go/internal/query/admin/store/reopen.go:96-114` |
| `admin_replay_requests` | INSERT, SELECT, UPDATE | ledger claim, existing-row read and finalize | `go/internal/query/admin/store/idempotency.go:25-51`, `go/internal/query/admin/store/idempotency.go:106-114` |

The UPDATE on an `ingestion_scopes` column is an owner residual (README,
Owner decisions 7). Audit events add INSERT on `governance_audit_events`
through the separate audit role.

## Transaction and locks

- One transaction with `SET LOCAL lock_timeout = '5s'`
  (`go/internal/query/admin/store/reopen.go:23`,
  `go/internal/query/admin/store/reopen.go:192-225`). The timeout fires only
  on a relation-level wait, for example behind DDL
  (`go/internal/query/admin/store/reopen.go:20-23`).
- Rollover fence: the scope row is locked with `FOR UPDATE`, then the
  active generation is re-resolved inside the transaction
  (`go/internal/query/admin/store/reopen.go:205-224`,
  `go/internal/query/admin/store/reopen.go:264-272`). A rollover moves the
  active-generation pointer under the same row lock, so none can land
  between the resolve and the commit.
- Every row lock after the fence is `SKIP LOCKED`, so the fence cannot
  deadlock against workers
  (`go/internal/query/admin/store/reopen.go:57-67`,
  `go/internal/query/admin/store/reopen.go:116-124`). The WHERE of each
  UPDATE rechecks the selection predicate after the lock.

## Idempotency and ledger

- Expected refusals (unknown domain, unknown scope, ambiguous scope, no
  active generation) happen before the claim and leave the key unconsumed
  (`go/internal/query/admin/reopen.go:143-171`).
- The claim comes next, then the one-transaction reopen
  (`go/internal/query/admin/reopen.go:173-191`). A refusal from the store
  after the claim is a resolve race: the key stays `in_progress`
  (`go/internal/query/admin/reopen.go:198-225`). A store error maps to a
  fixed failure with the key `in_progress`, so a retry answers 409.
- Finalize records the combined reducer and intent ids on the detached 2 s
  context (`go/internal/query/admin/reopen.go:227-241`). Ledger rows never
  expire (`go/internal/query/admin/finalize.go:27-35`).

## Audit ordering

- Denials before the claim: unknown domain, missing reason, missing key,
  unauthorized, unknown scope, ambiguous scope, no active generation
  (`go/internal/query/admin/reopen.go:109-165`).
- `reopen_accepted` is appended after the ledger finalize, after the
  commit, on the detached finalize context
  (`go/internal/query/admin/reopen.go:230-241`). A failed finalize answers
  500 with no accepted event.
- Audit is not transactional with the reopen and a nil appender drops
  events (README, Audit).

## Deadlines and drain

- One transaction bounded by the 1000-row default and `SKIP LOCKED`; the
  5 s `lock_timeout` is the only relation-level wait. Inside the relay
  bound of 30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:156`).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close at the end of the drain budget
  cancels a mutation that has not committed, and ledger rows never expire.

## Contention proof

Added to the common harness:

- Same key and different keys on one scope: rows reopen once, and the
  second request finds nothing left to reopen.
- A concurrent claim by a live worker on candidate rows: the row is
  skipped, never reopened blind.
- A concurrent generation rollover: reopen acts on the generation active at
  the fence, never the superseded one.
- Reopen against refinalize on the same scope (README, #328): the lock
  hold and the loser's outcome are recorded, zero 40P01.
- A replica SIGKILL before finalize leaves the key `in_progress`.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The 422 refusal bodies (unknown domain, no active generation) and the
  409 ambiguous-scope body match core.
- The reopen stamps `reopened_at` and the admin-reopen requeue reason; the
  schema gate must cover the migration level that adds them.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.4.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountReopen` (`go/internal/query/admin/mutation_mounts.go:71-75` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role, including the `ingestion_scopes` UPDATE
  residual.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- The `ingestion_scopes` UPDATE residual (README, Owner decisions 7).
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- No test, build or live database run backs this record.
- How a `lock_timeout` (55P03) maps to an HTTP status: the store error goes
  to `writeMutationFailure` (`go/internal/query/admin/reopen.go:223`) and
  no 55P03 mapping was found in non-test files under
  `go/internal/query/admin`.
- The column list of `ReopenSucceededReducerSetClause` was not read.
