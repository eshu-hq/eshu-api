# #318 backfill

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/backfill` |
| Census row | #318 (`census:275`) |
| Leaf issue | eshu-hq/eshu-api#318 |
| Wave | 5, the D7 four, after eshu-hq/eshu#11759 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `d7Routes` (`api/d7.go:36-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:129-139`.
- Core inserts one durable operator backfill request row. At least one of
  `scope_id` or `generation_id` is required
  (`go/internal/query/admin/facts.go:212-264`).
- There is no in-handler admin gate, no key, no ledger and no audit.

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:212-264`.
- Store: `go/internal/query/admin/store/postgres.go:211-242`.
- Admission pin: `go/internal/query/admin/backfill_admission.go:56-67`.

## Tables and verbs

Source-derived, superseded by core's exported manifest.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_backfill_requests` | INSERT | one row per request; no `RETURNING`, no `ON CONFLICT` | `go/internal/query/admin/store/postgres.go:231-242` |

Audit events, once core adds them, need INSERT on `governance_audit_events`
through the separate audit role. A ledger needs the `admin_replay_requests`
verbs once the optional key lands (see below).

## Transaction and locks

- One autocommit `INSERT`, no transaction, no lock beyond the row insert
  (`go/internal/query/admin/store/postgres.go:240`).
- The row id is generated in the store, so two identical requests insert
  two rows (`go/internal/query/admin/store/postgres.go:211-217`).

## Idempotency and ledger

- Today: claims no key, holds no ledger row, and is not even
  state-idempotent: a re-run inserts a second row
  (`go/internal/query/admin/facts.go:240-241`,
  `go/internal/query/admin/backfill_admission.go:56-60`).
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger like replay, reopen and acknowledge;
  when absent it behaves as today. A keyless retry of backfill therefore
  stays non-idempotent by decision.
- The core pin still says termination MUST mint a per-request key claimed
  before the insert commits, append the allow and deny audit event, bound
  the finalize at 2 s, and that until the arbiter reviews it the route stays
  relay-only (`go/internal/query/admin/backfill_admission.go:61-67`). The
  satellite contract repeats that
  (`contracts/d7-admin-four.md:129-136`). This record states the decision
  and the unresolved pin wording and does not resolve it.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:98-101`). Everything lands once in core.

## Audit ordering

- Today: no audit event, allow or deny
  (`go/internal/query/admin/backfill_admission.go:56-60`).
- Per eshu-hq/eshu#11759, core writes allow and deny audit events after
  the mutation, ordered and detached as replay does, with a bounded
  finalize. Until that lands the lane has nothing to preserve.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit insert. The relay bound of 30 s (`api/dispatch.go:46`)
  and the write timeout of 45 s (`cmd/eshu-api/main.go:224`) both exceed it.
- With the optional key and a ledger row, the strand risk of the
  ledger-backed records applies to keyed requests: a pod kill between
  claim and finalize, with no graceful shutdown (`cmd/eshu-api/main.go:211`)
  and no ledger expiry (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Today: N identical POSTs give N rows. The proof records that, with row
  counts before and after.
- After eshu-hq/eshu#11759: N identical keyed POSTs across replicas give
  one row plus replays; N keyless POSTs still give N rows by decision.
- Backfill against a live claim loop: no shared locks beyond the insert,
  zero 40P01.

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON parity for the keyless request, including the second-row
  behavior.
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
- Findings from the eshu-hq/eshu#11759 ruling that touch this route: a backfill of an unknown `scope_id` fails on the foreign key (SQLSTATE 23503) and answers 500 instead of a 4xx, and with a key it strands the key `in_progress`; the `idempotency_key` length is unbounded on body-key routes.
- The carrier and wire shape of the optional key (header or body field) is
  core's to define on eshu-hq/eshu#11759.
- The `fact_backfill_requests` DDL and any consumer of the rows were not
  read.
