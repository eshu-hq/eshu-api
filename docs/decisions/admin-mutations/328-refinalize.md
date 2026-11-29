# #328 refinalize

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/refinalize` |
| Census row | #328 (`census:279`) |
| Leaf issue | eshu-hq/eshu-api#328 |
| Wave | 4, with #327 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and not measured. Core's
registry lists only #336
(`go/internal/core/admin/mutation/operation.go:26-37` at `5170221d7359`);
core's exported manifest and live least-privilege test replace this
record's manifest when this operation's core PR of eshu-hq/eshu#11666
merges (planned for coreserve v0.5.0; README, Library vehicle).
Common rules, the common harness and the common lane proof are in
[README.md](README.md). This record shares its store and transaction with
[327-recover-generations.md](327-recover-generations.md).

## Today

- The route is one of four in `recoveryRoutes` (`api/recovery.go:29-40`),
  registered inside `RequireAuth` with its slash twin
  (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`). The relay is bounded at 30 s
  (`api/dispatch.go:46`).
- Core re-enqueues projector work for the named scope ids, clears dedup
  state, and returns the reset counts
  (`go/internal/query/admin/handler.go:321-362`).
- No key, no ledger, no governance audit and no in-handler admin gate. The
  asymmetry with recover-generations is intentional and is kept
  (`census:576`).

## Core handler and store

- Handler: `go/internal/query/admin/handler.go:321-362`. It validates
  `scope_ids`, answers 503 when the recovery handler is absent, and reports
  the outcome by log and counter only
  (`go/internal/query/admin/skipped.go:36-64`). A busy fence answers 409
  `blocked/claim_fence_busy`
  (`go/internal/query/admin/handler.go:364-367`).
- Store: one transaction in
  `go/internal/storage/postgres/recovery.go:356-415`, retried by
  `go/internal/storage/postgres/rebuild/reset/retry.go:24-89` only on a
  fence lock timeout. The drain option is
  `go/internal/storage/postgres/recovery.go:71-77`.
- Shared handler path for #327:
  `go/internal/query/admin/generations.go:46-175`.

## Tables and verbs

Source-derived and incomplete: the full refinalize manifest is UNKNOWN
beyond the statements below, and core's exported manifest replaces it.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `ingestion_scopes` | SELECT | affected-generation read | `go/internal/storage/postgres/rebuild/reset/reset.go:75-123` |
| `scope_generations` | SELECT | affected-generation read and active-generation lateral | `go/internal/storage/postgres/rebuild/reset/reset.go:75-123` |
| `fact_work_items` | SELECT, INSERT, UPDATE, DELETE, LOCK TABLE EXCLUSIVE | in-flight drain count, projector re-enqueue with `ON CONFLICT DO UPDATE`, delete of succeeded reducer rows, the table fence | `go/internal/storage/postgres/rebuild/reset/refinalize.go:71-72`, `go/internal/storage/postgres/rebuild/reset/refinalize.go:141-150`, `go/internal/storage/postgres/rebuild/reset/reset.go:147-152`, `go/internal/storage/postgres/rebuild/reset/claim_fence.go:150-152` |
| `shared_projection_intents` | UPDATE | clear `completed_at` and stamp `reopened_at` | `go/internal/storage/postgres/rebuild/reset/reset.go:167-173` |
| `graph_projection_phase_state` | DELETE | re-arm readiness gates except the cross-repo evidence keyspace | `go/internal/storage/postgres/rebuild/reset/reset.go:186-190` |
| `shared_projection_acceptance` | DELETE | drop acceptance rows of the refinalized generations | `go/internal/storage/postgres/rebuild/reset/reset.go:199-202` |
| `relationship_generations` | UPDATE | supersede active generations behind a live-lease guard | `go/internal/storage/postgres/rebuild/reset/reset.go:231-246` |
| `repository_reindex_requests` | INSERT, UPDATE, SELECT | per-repository reindex watermark for delta-active scopes, `ON CONFLICT DO UPDATE` | `go/internal/storage/postgres/rebuild/reset/delta_active.go:22-29` |

`LOCK TABLE ... IN EXCLUSIVE MODE` needs UPDATE, DELETE, TRUNCATE or MAINTAIN
on `fact_work_items` (README, Role and grant discipline). That authority is
an owner decision (README, Owner decisions 4).

## Transaction and locks

- One transaction: begin, affected-generation read, drain, fence, enqueue,
  delta-active reindex request, pre-retirement resets, retirement, fence
  assertion, commit
  (`go/internal/storage/postgres/recovery.go:356-415`). The transaction is
  begun before the drain, so a writer-pool connection is held through the
  whole drain.
- Fence: `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`, deliberately
  EXCLUSIVE because claim UPDATEs take ROW EXCLUSIVE and claim-fenced
  activation takes ROW SHARE
  (`go/internal/storage/postgres/rebuild/reset/claim_fence.go:144-152`).
  It is held until commit and taken after the lock-free drain and before
  any write.
- Each lock attempt is bounded at 1 s and the admission budget at 30 s
  cumulative
  (`go/internal/storage/postgres/rebuild/reset/claim_fence.go:13-21`);
  the budget timer starts at the first lock attempt
  (`go/internal/storage/postgres/rebuild/reset/claim_fence.go:39-41`).
- While the fence is held, every `fact_work_items` writer cluster-wide
  stalls behind it. Fleet-wide claim stalls are a recorded risk (README).

## Idempotency and ledger

- No key and no ledger row. The second run is convergent: the enqueue
  `ON CONFLICT (work_item_id) DO UPDATE` resets the same rows to pending
  and the guarded statements report zero
  (`go/internal/storage/postgres/rebuild/reset/refinalize.go:60-70`,
  `go/internal/storage/postgres/rebuild/reset/reset.go:154-161`).
- An aborted refinalize rolls back, so nothing is half-retired and a re-run
  is safe
  (`go/internal/storage/postgres/rebuild/reset/refinalize.go:25-32`).
- Smoothing this into a keyed operation is out of scope and would change
  core semantics.

## Audit ordering

- There is no governance audit event. The outcome is a log line and the
  `RecoveryScopesSkipped` counter only
  (`go/internal/query/admin/skipped.go:36-64`). Keep that asymmetry with
  #327 (`census:576`); do not add an audit in the satellite.
- The lane therefore needs no audit appender to run, unlike the auditing
  operations.

## Deadlines and drain

Three numbers apply, and the OFF lane already cuts at the second:

1. Core's reducer drain waits up to 5 minutes
   (`go/internal/storage/postgres/rebuild/reset/refinalize.go:32`). The
   drain runs inside every attempt, so a fence retry repeats it
   (`go/internal/storage/postgres/rebuild/reset/retry.go:50-51`,
   `go/internal/storage/postgres/recovery.go:377`). The worst case therefore
   exceeds 5 minutes.
2. Today's relay bound is 30 s (`api/dispatch.go:46`, used through
   `forwardToCore` at `api/recovery.go:104`). The OFF lane cuts at 30 s.
3. The server write timeout is 45 s (`cmd/eshu-api/main.go:156`).

The route-level deadline for the ON lane is an open design item of this
leaf: what bound the local handler applies, and what status it answers when
the bound or the reducer drain ends first. A reducer-drain abort has no
mapping under `go/internal/query/admin` and falls to the generic failure
(`go/internal/query/admin/handler.go:364-370`). A handler budget above the
45 s write timeout must raise the 57 s eshu-api drain floor in the same
change (`cmd/eshu-api/drain_config.go:30-38`,
`cmd/eshu-api/drain_config.go:50-54`); a request still running at the end
of the 60 s shutdown drain budget is force-closed (README, Cross-cutting
risks).

## Contention proof

Added to the common harness:

- Two overlapping refinalizes plus live claims on the same scopes. The
  loser gets 409 `blocked/claim_fence_busy` or succeeds later.
- Measure the table-lock hold time and the claim-throughput recovery after
  commit; the second run is convergent.
- A refinalize while a reducer holds a live lease: the drain waits, then the
  retirement guard refuses to retire under a live lease.
- Refinalize against reopen, replay and a live claim loop: zero 40P01.

## Lane proof

The common lane proof applies. Operation-specific additions:

- No audit event appears in ON or OFF.
- The 409 body, the reset counts and the `skipped_scopes` shape match core.
- The ON lane's behavior at the 30 s, 45 s and reducer-drain bounds is proven, not
  assumed.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.5.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountRefinalize` (`go/internal/query/admin/mutation_mounts.go:53-57` at
  `5170221d7359`), in an internal package.
- The route-level deadline design (above).
- An owner-approved writer role, including `LOCK TABLE` and DELETE authority.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- `LOCK TABLE` and DELETE authority from the API tier (README, Owner
  decisions 4).
- The route-level deadline and the status for a drain abort.

## Unverified

- No test, build or live database run backs this record.
- The complete table manifest: only the statements read above.
- Whether the 45 s write timeout cancels the handler's request context. It
  bounds the response write; it was not tested as a handler deadline.
- The in-flight-reducers abort status: no mapping found in non-test files
  under `go/internal/query/admin`.
