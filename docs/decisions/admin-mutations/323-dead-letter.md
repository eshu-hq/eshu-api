# #323 dead-letter

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/dead-letter` |
| Census row | #323 (`census:277`) |
| Leaf issue | eshu-hq/eshu-api#323 |
| Wave | 5, the D7 four (eshu-hq/eshu#11759 closed by PR eshu-hq/eshu#11783) |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and not measured. Core's
registry lists only #336
(`go/internal/core/admin/mutation/operation.go:26-37` at `5170221d7359`);
core's exported manifest and live least-privilege test replace this
record's manifest when this operation's core PR of eshu-hq/eshu#11666
merges (planned for coreserve v0.5.0; README, Library vehicle).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `d7Routes` (`api/d7.go:37-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:142-155`.
- Core moves selected `failed` and `dead_letter` `fact_work_items` rows into
  durable `dead_letter` state. At least one of `work_item_ids`, `scope_id`
  or `stage` is required; `failure_class` alone is not a selector. The
  default limit is 100 (`go/internal/query/admin/facts.go:109-162`).
- At the core pin there is no in-handler admin gate, no key, no ledger and
  no audit. Since PR eshu-hq/eshu#11783, core takes the optional
  `Idempotency-Key` header, claims it on the shared ledger and writes allow
  and deny audit events
  (`go/internal/query/admin/dead_letter_admission.go:58-75` at
  `5170221d7359`). The satellite's pinned core `f0b5ae9a3661` (`go.mod:35`)
  contains it. There is still no in-handler gate; the guarded mount
  `MountDeadLetter` sits on the route
  (`go/internal/query/admin/mutation_mounts.go:83-87` at `5170221d7359`).

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:109-162`.
- Store: `go/internal/query/admin/store/postgres.go:100-120`, through the
  builder shared with replay
  (`go/internal/query/admin/store/queries.go:21-33`,
  `go/internal/query/admin/store/queries.go:61-138`).
- Admission pin: `go/internal/query/admin/dead_letter_admission.go:58-71`
  at the core pin; amended by PR eshu-hq/eshu#11783 to
  `go/internal/query/admin/dead_letter_admission.go:58-75` at
  `5170221d7359`.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_work_items` | SELECT, UPDATE | candidate select, `FOR NO KEY UPDATE` lock, dead-letter UPDATE with RETURNING | `go/internal/query/admin/store/postgres.go:100-120`, `go/internal/query/admin/store/queries.go:61-138` |

The superseded-generation fence is off for dead-letter
(`go/internal/query/admin/store/postgres.go:102`), so `scope_generations` is
not read. Core writes audit events since PR eshu-hq/eshu#11783; they need
INSERT on `governance_audit_events` through the separate audit role. A
keyed request needs the `admin_replay_requests` verbs. Neither is
measured.

## Transaction and locks

- One autocommit UPDATE through the shared select-lock-update builder: up
  to the limit of rows picked newest first without locking, then locked in
  `work_item_id COLLATE "C"` order with `FOR NO KEY UPDATE`, status
  rechecked on the newest row version
  (`go/internal/query/admin/store/queries.go:21-33`,
  `go/internal/query/admin/store/queries.go:61-108`).
- That order matches replay, the recovery replay and the claim sweep, which
  removed a 40P01 between them
  (`go/internal/query/admin/store/queries.go:43-49`). The lock has no
  `SKIP LOCKED`, so a dead-letter can wait on a row another writer holds.

## Idempotency and ledger

- At the core pin: claims no key, holds no ledger row, and is
  state-convergent: a re-run sets the same `dead_letter` state again
  (`go/internal/query/admin/facts.go:150-153`). Concurrent duplicates both
  execute, and a repeat with an operator note nests the prior note one level
  deeper under `prior_failure` each time; nothing is lost
  (`go/internal/query/admin/store/postgres.go:76-82`).
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today
  (server-side convergence).
- Carrier, at `5170221d7359`: the `Idempotency-Key` header, one value of 1
  to 255 visible ASCII bytes after trimming. An invalid header answers 400
  with a deny event and never falls back to keyless
  (`go/internal/query/admin/idempotency_key.go:21-29`,
  `go/internal/query/admin/idempotency_key.go:72-97`).
- The amended pin (PR eshu-hq/eshu#11783): a keyed request claims the key
  on the shared ledger in one autocommit statement before the update. A
  same-key retry answers the recorded count and work item ids, a
  concurrent same-key request answers 409 in progress, and a key reused
  for a different request answers 409. A failed mutation or finalize
  leaves the key `in_progress` with no expiry
  (`go/internal/query/admin/dead_letter_admission.go:58-75` at
  `5170221d7359`).
- The satellite contract still carries the pre-#11783 wording
  (`contracts/d7-admin-four.md:142-162`); its refresh is outside this
  folder.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- At the core pin: no audit event, allow or deny
  (`go/internal/query/admin/dead_letter_admission.go:58-62`).
- Since PR eshu-hq/eshu#11783, deny events (an invalid or reused key)
  append before any mutation. After the mutation commits, the ledger
  finalize (keyed only) and the accepted event `dead_letter_accepted` run
  on the detached finalize context bounded at 2 s
  (`go/internal/query/admin/dead_letter_admission.go:69-75` at
  `5170221d7359`). The ON lane must preserve them.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit UPDATE over at most the request limit. Inside the relay
  bound of 30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:156`) at the default limit of 100.
- For keyed requests only, the ledger strand risk applies. SIGTERM no longer
  strands a key: eshu-api drains first (README, Cross-cutting risks). A
  SIGKILL, OOM kill or node loss between claim and finalize still does, a
  forced close cancels a mutation that has not committed, and ledger rows
  never expire (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Overlapping selectors across replicas against replay and claims over the
  same rows. A claimed row is never dead-lettered: the selection, the
  lock step and the UPDATE recheck all filter on status `failed` or
  `dead_letter`
  (`go/internal/query/admin/store/queries.go:61-66`,
  `go/internal/query/admin/store/queries.go:26-33`,
  `go/internal/query/admin/store/queries.go:104-108`).
- Concurrent duplicate requests both execute and the note nesting is
  preserved, not corrupted
  (`go/internal/query/admin/store/postgres.go:76-82`).
- Keyed (PR eshu-hq/eshu#11783): the same key across replicas gives one
  execution plus replays.
- Zero 40P01 against a live claim loop.

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON parity for the keyless request: same rows, same nested note.
- The optional-key behavior and the audit events match core at the
  consumed pin.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.5.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountDeadLetter` (`go/internal/query/admin/mutation_mounts.go:83-87` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5).
- Moot: whether the lane is enabled before the keyed behavior exists.
  The guarded mount commit `ed721d444f2b` already contains PR
  eshu-hq/eshu#11783, so no coreserve release can carry this mount
  without it.

## Unverified

- No test, build or live database run backs this record.
- The keyed handler body at `5170221d7359` was not re-read line by line;
  only the amended pin and `go/internal/query/admin/idempotency_key.go`
  were.
- The note-nesting SQL helper (`PriorFailureWorkSQL`) was not read; the
  nesting claim rests on the comment at
  `go/internal/query/admin/store/postgres.go:76-82`.
