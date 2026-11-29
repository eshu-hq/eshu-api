# #334 skip

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/skip` |
| Census row | #334 (`census:284`) |
| Leaf issue | eshu-hq/eshu-api#334 |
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

- The route is one of four in `d7Routes` (`api/d7.go:39-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:134-138` and
  `contracts/d7-admin-four.md:159-162`.
- Core dead-letters one repository's pending, retrying or failed
  `fact_work_items` rows (up to 100) and leaves claimed, running,
  succeeded, superseded and already dead-lettered work alone
  (`go/internal/query/admin/facts.go:164-208`). An unknown selector skips
  nothing and answers a zero count
  (`go/internal/query/admin/store/postgres.go:142-149`).
- At the core pin there is no in-handler admin gate, no key and no ledger.
  Only the deny path audits. Since PR eshu-hq/eshu#11783, core takes the
  optional `Idempotency-Key` header, claims it on the shared ledger and
  writes allow and deny audit events
  (`go/internal/query/admin/skip_admission.go:61-81` at `5170221d7359`). The
  satellite's pinned core `f0b5ae9a3661` (`go.mod:35`) contains it. There is
  still no in-handler gate; the guarded mount `MountSkip` sits on the route
  (`go/internal/query/admin/mutation_mounts.go:89-92` at `5170221d7359`).

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:167-208`.
- Store: `go/internal/query/admin/store/postgres.go:122-209`; selector
  resolver `go/internal/query/admin/store/scope_selector.go:18-58`.
- Admission pin: `go/internal/query/admin/skip_admission.go:57-74` at the
  core pin; amended by PR eshu-hq/eshu#11783 to
  `go/internal/query/admin/skip_admission.go:61-81` at `5170221d7359`.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `ingestion_scopes` | SELECT | selector resolve by scope id or source key, and the join in the selection | `go/internal/query/admin/store/scope_selector.go:18-25`, `go/internal/query/admin/store/postgres.go:151-207` |
| `fact_work_items` | SELECT, UPDATE | select, `FOR NO KEY UPDATE`, dead-letter UPDATE with RETURNING | `go/internal/query/admin/store/postgres.go:151-207` |

Audit events add INSERT on `governance_audit_events` through the separate
audit role; core writes allow and deny events since PR
eshu-hq/eshu#11783. A keyed request needs the `admin_replay_requests`
verbs. Neither is measured.

## Transaction and locks

- The selector resolve is one autocommit read with `LIMIT 2` as the
  ambiguity detector
  (`go/internal/query/admin/store/scope_selector.go:14-25`). The skip
  itself is one autocommit statement
  (`go/internal/query/admin/store/postgres.go:208`).
- Lock order: the selected step picks up to 100 rows without locking, the
  locked step locks the rows still in their selected state in
  `work_item_id COLLATE "C"` order, and the UPDATE joins only those rows.
  That is the order replay and the claim sweep lock in; a claim, replay or
  admin skip over the same rows no longer deadlocks
  (`go/internal/query/admin/store/postgres.go:129-141`). The lock is
  `FOR NO KEY UPDATE OF work` without `SKIP LOCKED`
  (`go/internal/query/admin/store/postgres.go:160-167`), so a skip can wait
  on a row another writer holds.
- The UPDATE rechecks the selected state and eligibility on the locked
  row, so a row another worker claimed after selection is dropped
  (`go/internal/query/admin/store/postgres.go:184-188`).

## Idempotency and ledger

- At the core pin: claims no key, holds no ledger row, and is
  state-idempotent: a re-run touches only rows still pending, retrying or
  failed (`go/internal/query/admin/facts.go:197-200`). Concurrent duplicates
  both execute.
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today.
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
  (`go/internal/query/admin/skip_admission.go:61-81` at
  `5170221d7359`).
- A keyed skip resolves the selector first, so an ambiguous selector
  answers 409 with the key unconsumed
  (`go/internal/query/admin/skip_admission.go:72-74` at
  `5170221d7359`).
- The satellite contract still carries the pre-#11783 wording
  (`contracts/d7-admin-four.md:142-162`); its refresh is outside this
  folder.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- At the core pin the only event is the deny path: an ambiguous selector
  appends `skip_refused_ambiguous_scope` inline on the request context
  before the 409 (`go/internal/query/admin/facts.go:190-196`). The pin
  records that there is no allow-path event
  (`go/internal/query/admin/skip_admission.go:62-66`).
- Since PR eshu-hq/eshu#11783, deny events (an invalid or reused key)
  append before any mutation. After the mutation commits, the ledger
  finalize (keyed only) and the accepted event `skip_accepted` run on the
  detached finalize context bounded at 2 s
  (`go/internal/query/admin/skip_admission.go:75-81` at
  `5170221d7359`). The ON lane must preserve them.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit UPDATE over at most 100 rows. Inside the relay bound of
  30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:156`), unless the row lock waits on another writer.
- For keyed requests only, the ledger strand risk applies. SIGTERM no longer
  strands a key: eshu-api drains first (README, Cross-cutting risks). A
  SIGKILL, OOM kill or node loss between claim and finalize still does, a
  forced close cancels a mutation that has not committed, and ledger rows
  never expire (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Overlapping selectors across replicas against replay, dead-letter and
  claims over the same rows. A claimed row is never skipped
  (`go/internal/query/admin/store/postgres.go:138-141`). Zero 40P01.
- A selector matching two scopes answers 409 with the deny event and
  changes nothing.
- Keyed (PR eshu-hq/eshu#11783): the same key across replicas gives one
  execution plus replays.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The deny event and the 409 body match core; the allow event and the
  optional-key behavior match core at the consumed pin.
- An unknown selector answers 200 with a zero count in both lanes.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.5.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountSkip` (`go/internal/query/admin/mutation_mounts.go:89-92` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5).
- Moot: whether the lane is enabled before the keyed behavior and the
  allow event exist.
  The guarded mount commit `ed721d444f2b` already contains PR
  eshu-hq/eshu#11783, so no coreserve release can carry this mount
  without it.

## Unverified

- No test, build or live database run backs this record.
- The keyed handler body at `5170221d7359` was not re-read line by line;
  only the amended pin and `go/internal/query/admin/idempotency_key.go`
  were.
- The `PriorFailureWorkSQL` note fold was not read.
