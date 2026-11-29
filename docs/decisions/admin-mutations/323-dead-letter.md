# #323 dead-letter

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/dead-letter` |
| Census row | #323 (`census:277`) |
| Leaf issue | eshu-hq/eshu-api#323 |
| Wave | 5, the D7 four, after eshu-hq/eshu#11759 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `d7Routes` (`api/d7.go:37-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:129-142`.
- Core moves selected `failed` and `dead_letter` `fact_work_items` rows into
  durable `dead_letter` state. At least one of `work_item_ids`, `scope_id`
  or `stage` is required; `failure_class` alone is not a selector. The
  default limit is 100 (`go/internal/query/admin/facts.go:109-162`).
- There is no in-handler admin gate, no key, no ledger and no audit.

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:109-162`.
- Store: `go/internal/query/admin/store/postgres.go:100-120`, through the
  builder shared with replay
  (`go/internal/query/admin/store/queries.go:21-33`,
  `go/internal/query/admin/store/queries.go:61-138`).
- Admission pin: `go/internal/query/admin/dead_letter_admission.go:58-71`.

## Tables and verbs

Source-derived, superseded by core's exported manifest.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_work_items` | SELECT, UPDATE | candidate select, `FOR NO KEY UPDATE` lock, dead-letter UPDATE with RETURNING | `go/internal/query/admin/store/postgres.go:100-120`, `go/internal/query/admin/store/queries.go:61-138` |

The superseded-generation fence is off for dead-letter
(`go/internal/query/admin/store/postgres.go:102`), so `scope_generations` is
not read. Audit events, once core adds them, need INSERT on
`governance_audit_events` through the separate audit role; a ledger needs
the `admin_replay_requests` verbs once the optional key lands.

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

- Today: claims no key, holds no ledger row, and is state-convergent: a
  re-run sets the same `dead_letter` state again
  (`go/internal/query/admin/facts.go:150-153`). Concurrent duplicates both
  execute, and a repeat with an operator note nests the prior note one
  level deeper under `prior_failure` each time; nothing is lost
  (`go/internal/query/admin/store/postgres.go:76-82`).
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today
  (server-side convergence).
- The core pin still says termination MUST mint a per-request key claimed
  before the update commits so a retried POST replays the recorded outcome,
  append the allow and deny audit event, bound the finalize at 2 s, and
  that until the arbiter reviews it the route stays relay-only
  (`go/internal/query/admin/dead_letter_admission.go:58-71`). The
  satellite contract repeats it (`contracts/d7-admin-four.md:129-136`).
  This record states the decision and the unresolved pin wording and does
  not resolve it.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:98-101`).

## Audit ordering

- Today: no audit event, allow or deny
  (`go/internal/query/admin/dead_letter_admission.go:58-62`).
- Per eshu-hq/eshu#11759, core writes allow and deny audit events after
  the mutation, ordered and detached as replay does, with a bounded
  finalize.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit UPDATE over at most the request limit. Inside the relay
  bound of 30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:224`) at the default limit of 100.
- A keyed request gains the ledger strand risk: a pod kill between claim
  and finalize, with no graceful shutdown (`cmd/eshu-api/main.go:211`) and
  no ledger expiry (`go/internal/query/admin/finalize.go:27-35`).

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
- After eshu-hq/eshu#11759: the same key across replicas gives one
  execution plus replays.
- Zero 40P01 against a live claim loop.

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON parity for the keyless request: same rows, same nested note.
- The optional-key behavior and the audit events match core once
  eshu-hq/eshu#11759 lands.

## Blocked on

- Pins amended by eshu-hq/eshu#11759 plus arbiter review.
- The common blockers (README, Operations): scaffolding and coreserve
  v0.3.0 with a per-operation mount (eshu-hq/eshu#11666; its title still
  says apilib).
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5).
- Whether the lane is enabled before the keyed behavior exists.

## Unverified

- No test, build or live database run backs this record.
- The carrier and wire shape of the optional key is core's to define on
  eshu-hq/eshu#11759.
- The note-nesting SQL helper (`PriorFailureWorkSQL`) was not read; the
  nesting claim rests on the comment at
  `go/internal/query/admin/store/postgres.go:76-82`.
