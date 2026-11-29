# #331 replay

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/replay` |
| Census row | #331 (`census:282`) |
| Leaf issue | eshu-hq/eshu-api#331 |
| Wave | 3, with #330 |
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

- The route is one of four in `recoveryRoutes`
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

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_work_items` | SELECT, UPDATE | candidate select, `FOR NO KEY UPDATE` lock, requeue UPDATE with RETURNING | `go/internal/query/admin/store/queries.go:61-138`, `go/internal/query/admin/store/replay.go:28-49` |
| `scope_generations` | SELECT | the superseded-generation fence on projector rows, and the explicit-id superseded check | `go/internal/query/admin/store/queries.go:15-19`, `go/internal/query/admin/store/unsafe_replay.go:116-117` |
| `fact_replay_events` | INSERT | one event per replayed item | `go/internal/query/admin/store/replay.go:172-184` |
| `admin_replay_requests` | INSERT, SELECT, UPDATE | ledger claim, existing-row read and finalize | `go/internal/query/admin/store/idempotency.go:25-51`, `go/internal/query/admin/store/idempotency.go:106-114` |

Audit events add INSERT on `governance_audit_events` through the separate
audit role (README, Role and grant discipline).

## Transaction and locks

- The replay UPDATE and the event insert are not one atomic unit. The
  UPDATE is autocommit and the event inserts run afterwards
  (`go/internal/query/admin/store/replay.go:67-86`).
- The select-lock-update statement picks up to 100 rows newest first without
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

- One autocommit UPDATE over at most 100 rows plus per-row event inserts.
  Well inside the relay bound of 30 s (`api/dispatch.go:46`) and the write
  timeout of 45 s (`cmd/eshu-api/main.go:156`) at the default limit.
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

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.4.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountReplay` (`go/internal/query/admin/mutation_mounts.go:65-69` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- No test, build or live database run backs this record.
- The full column list of the UPDATE and RETURNING shape is core's manifest
  to fix; `queuestore.ReplayRetryAllowanceAssignments` was not read.
- Whether any operator procedure clears a stranded `in_progress` key.
