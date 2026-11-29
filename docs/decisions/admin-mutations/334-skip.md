# #334 skip

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/skip` |
| Census row | #334 (`census:284`) |
| Leaf issue | eshu-hq/eshu-api#334 |
| Wave | 5, the D7 four, after eshu-hq/eshu#11759 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `d7Routes` (`api/d7.go:39-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:121-125` and
  `contracts/d7-admin-four.md:146-149`.
- Core dead-letters one repository's pending, retrying or failed
  `fact_work_items` rows (up to 100) and leaves claimed, running,
  succeeded, superseded and already dead-lettered work alone
  (`go/internal/query/admin/facts.go:164-208`). An unknown selector skips
  nothing and answers a zero count
  (`go/internal/query/admin/store/postgres.go:142-149`).
- There is no in-handler admin gate, no key and no ledger. Only the deny
  path audits.

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:167-208`.
- Store: `go/internal/query/admin/store/postgres.go:122-209`; selector
  resolver `go/internal/query/admin/store/scope_selector.go:18-58`.
- Admission pin: `go/internal/query/admin/skip_admission.go:57-74`.

## Tables and verbs

Source-derived, superseded by core's exported manifest.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `ingestion_scopes` | SELECT | selector resolve by scope id or source key, and the join in the selection | `go/internal/query/admin/store/scope_selector.go:18-25`, `go/internal/query/admin/store/postgres.go:151-207` |
| `fact_work_items` | SELECT, UPDATE | select, `FOR NO KEY UPDATE`, dead-letter UPDATE with RETURNING | `go/internal/query/admin/store/postgres.go:151-207` |

Audit events add INSERT on `governance_audit_events` through the separate
audit role; a ledger needs the `admin_replay_requests` verbs once the
optional key lands.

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

- Today: claims no key, holds no ledger row, and is state-idempotent: a
  re-run touches only rows still pending, retrying or failed
  (`go/internal/query/admin/facts.go:197-200`). Concurrent duplicates both
  execute.
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today.
- The core pin still says termination MUST mint a per-request key claimed
  before the update commits, append the allow-path audit event beside the
  existing deny-path event, bound the finalize at 2 s, and that until the
  arbiter reviews it the route stays relay-only
  (`go/internal/query/admin/skip_admission.go:57-74`). The satellite
  contract repeats it (`contracts/d7-admin-four.md:129-136`). This record
  states the decision and the unresolved pin wording and does not resolve
  it.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:98-101`).

## Audit ordering

- Today the only event is the deny path: an ambiguous selector appends
  `skip_refused_ambiguous_scope` inline on the request context before the
  409 (`go/internal/query/admin/facts.go:190-196`). The pin records that
  there is no allow-path event
  (`go/internal/query/admin/skip_admission.go:62-66`).
- Per eshu-hq/eshu#11759, core adds the allow-path event after the
  mutation, ordered and detached as replay does, with a bounded finalize.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit UPDATE over at most 100 rows. Inside the relay bound of
  30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:224`), unless the row lock waits on another writer.
- A keyed request gains the ledger strand risk: a pod kill between claim
  and finalize, with no graceful shutdown (`cmd/eshu-api/main.go:211`) and
  no ledger expiry (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Overlapping selectors across replicas against replay, dead-letter and
  claims over the same rows. A claimed row is never skipped
  (`go/internal/query/admin/store/postgres.go:138-141`). Zero 40P01.
- A selector matching two scopes answers 409 with the deny event and
  changes nothing.
- After eshu-hq/eshu#11759: the same key across replicas gives one
  execution plus replays.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The deny event and the 409 body match core; the allow event and the
  optional-key behavior match core once eshu-hq/eshu#11759 lands.
- An unknown selector answers 200 with a zero count in both lanes.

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
- Whether the lane is enabled before the keyed behavior and the allow
  event exist.

## Unverified

- No test, build or live database run backs this record.
- The carrier and wire shape of the optional key is core's to define on
  eshu-hq/eshu#11759.
- The `PriorFailureWorkSQL` note fold was not read.
