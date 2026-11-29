# #318 backfill

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/backfill` |
| Census row | #318 (`census:275`) |
| Leaf issue | eshu-hq/eshu-api#318 |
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

- The route is one of four in `d7Routes` (`api/d7.go:36-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:142-152`.
- Core inserts one durable operator backfill request row. At least one of
  `scope_id` or `generation_id` is required
  (`go/internal/query/admin/facts.go:212-264`).
- At the core pin there is no in-handler admin gate, no key, no ledger and
  no audit. Since PR eshu-hq/eshu#11783, core takes the optional
  `Idempotency-Key` header, claims it on the shared ledger and writes allow
  and deny audit events
  (`go/internal/query/admin/backfill_admission.go:56-74` at `5170221d7359`).
  The satellite's pinned core `f0b5ae9a3661` (`go.mod:35`) contains it.
  There is still no in-handler gate; the guarded mount `MountBackfill` sits
  on the route (`go/internal/query/admin/mutation_mounts.go:94-98` at
  `5170221d7359`).

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:212-264`.
- Store: `go/internal/query/admin/store/postgres.go:211-242`.
- Admission pin: `go/internal/query/admin/backfill_admission.go:56-67` at
  the core pin; amended by PR eshu-hq/eshu#11783 to
  `go/internal/query/admin/backfill_admission.go:56-74` at
  `5170221d7359`.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_backfill_requests` | INSERT | one row per request; no `RETURNING`, no `ON CONFLICT` | `go/internal/query/admin/store/postgres.go:231-242` |

Core writes audit events since PR eshu-hq/eshu#11783; they need INSERT on
`governance_audit_events` through the separate audit role. A keyed request
needs the `admin_replay_requests` verbs (see below). Neither is measured.

## Transaction and locks

- One autocommit `INSERT`, no transaction, no lock beyond the row insert
  (`go/internal/query/admin/store/postgres.go:240`).
- The row id is generated in the store, so two identical requests insert
  two rows (`go/internal/query/admin/store/postgres.go:211-217`).

## Idempotency and ledger

- At the core pin: claims no key, holds no ledger row, and is not even
  state-idempotent: a re-run inserts a second row
  (`go/internal/query/admin/facts.go:240-241`,
  `go/internal/query/admin/backfill_admission.go:56-60`).
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger like replay, reopen and acknowledge;
  when absent it behaves as today. A keyless retry of backfill therefore
  stays non-idempotent by decision.
- Carrier, at `5170221d7359`: the `Idempotency-Key` header, one value of 1
  to 255 visible ASCII bytes after trimming. An invalid header answers 400
  with a deny event and never falls back to keyless
  (`go/internal/query/admin/idempotency_key.go:21-29`,
  `go/internal/query/admin/idempotency_key.go:72-97`).
- The amended pin (PR eshu-hq/eshu#11783): a keyed request claims the key
  on the shared ledger in one autocommit statement before the insert. A
  same-key retry answers the recorded request id and creation time, a
  concurrent same-key request answers 409 in progress, and a key reused for
  a different request answers 409. A failed mutation or finalize leaves the
  key `in_progress` with no expiry
  (`go/internal/query/admin/backfill_admission.go:56-74` at
  `5170221d7359`).
- The satellite contract still carries the pre-#11783 wording
  (`contracts/d7-admin-four.md:142-162`); its refresh is outside this
  folder.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`). Everything lands once in core.

## Audit ordering

- At the core pin: no audit event, allow or deny
  (`go/internal/query/admin/backfill_admission.go:56-60`).
- Since PR eshu-hq/eshu#11783, deny events (an invalid or reused key)
  append before any mutation. After the mutation commits, the ledger
  finalize (keyed only) and the accepted event `backfill_accepted` run on
  the detached finalize context bounded at 2 s
  (`go/internal/query/admin/backfill_admission.go:68-74` at
  `5170221d7359`). The ON lane must preserve them.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit insert. The relay bound of 30 s (`api/dispatch.go:46`)
  and the write timeout of 45 s (`cmd/eshu-api/main.go:156`) both exceed it.
- For keyed requests only, the strand risk of the ledger-backed records
  applies. SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close cancels a mutation that has not
  committed, and ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Keyless: N identical POSTs give N rows. The proof records that, with row
  counts before and after.
- Keyed (PR eshu-hq/eshu#11783): N identical keyed POSTs across replicas give
  one row plus replays; N keyless POSTs still give N rows by decision.
- Backfill against a live claim loop: no shared locks beyond the insert,
  zero 40P01.

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON parity for the keyless request, including the second-row
  behavior.
- The optional-key behavior and the audit events match core at the
  consumed pin.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.5.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountBackfill` (`go/internal/query/admin/mutation_mounts.go:94-98` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5).
- Moot: whether the lane is enabled before the keyed behavior exists. The
  guarded mount commit `ed721d444f2b` already contains PR
  eshu-hq/eshu#11783, so no coreserve release can carry this mount without
  it.

## Unverified

- No test, build or live database run backs this record.
- Findings from the eshu-hq/eshu#11759 ruling that touch this route: a
  backfill of an unknown `scope_id` fails on the foreign key (SQLSTATE
  23503) and answers 500 instead of a 4xx, and with a key it strands the
  key `in_progress` (eshu-hq/eshu#11778, open). The `idempotency_key`
  length is unbounded on the body-key routes; this route's header key is
  bounded at 255 bytes
  (`go/internal/query/admin/idempotency_key.go:27-29` at `5170221d7359`).
- The keyed handler body at `5170221d7359` was not re-read line by line;
  only the amended pin and `go/internal/query/admin/idempotency_key.go`
  were.
- The `fact_backfill_requests` DDL and any consumer of the rows were not
  read.
