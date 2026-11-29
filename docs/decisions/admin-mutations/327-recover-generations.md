# #327 recover-generations

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/recover-generations` |
| Census row | #327 (`census:278`) |
| Leaf issue | eshu-hq/eshu-api#327 |
| Wave | 4, with #328 |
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
[328-refinalize.md](328-refinalize.md); read that record for the table
manifest detail.

## Today

- The route is one of four in `recoveryRoutes` (`api/recovery.go:30-40`),
  registered inside `RequireAuth` with its slash twin
  (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`). The relay is bounded at 30 s
  (`api/dispatch.go:46`).
- Core runs the same one-transaction refinalize as #328, for a named scope
  list or `all_scopes`, with a mandatory reason and key, a ledger row and an
  audit event (`go/internal/query/admin/generations.go:46-175`).

## Core handler and store

- Handler: `go/internal/query/admin/generations.go:56-175`; validation
  `go/internal/query/admin/generations.go:66-93`; duplicate handling
  `go/internal/query/admin/generations.go:180-210`; fingerprint
  `go/internal/query/admin/generations.go:221-227`.
- Store: `go/internal/storage/postgres/recovery.go:356-415`; drain option
  `go/internal/storage/postgres/recovery.go:71-77`; fence
  `go/internal/storage/postgres/rebuild/reset/claim_fence.go:13-21`,
  `go/internal/storage/postgres/rebuild/reset/claim_fence.go:150-152`.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/generations.go:97-101`); a shared key always
  passes.

## Tables and verbs

Source-derived and incomplete; core's exported manifest replaces it. The
refinalize statements are the same as #328:

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `fact_work_items` | SELECT, INSERT, UPDATE, DELETE, LOCK TABLE EXCLUSIVE | drain count, projector re-enqueue, delete of succeeded reducer rows, the table fence | `go/internal/storage/postgres/rebuild/reset/refinalize.go:71-72`, `go/internal/storage/postgres/rebuild/reset/reset.go:147-152`, `go/internal/storage/postgres/rebuild/reset/claim_fence.go:150-152` |
| `shared_projection_intents` | UPDATE | reopen completed intents | `go/internal/storage/postgres/rebuild/reset/reset.go:167-173` |
| `graph_projection_phase_state` | DELETE | re-arm readiness gates | `go/internal/storage/postgres/rebuild/reset/reset.go:186-190` |
| `shared_projection_acceptance` | DELETE | drop acceptance rows | `go/internal/storage/postgres/rebuild/reset/reset.go:199-202` |
| `relationship_generations` | UPDATE | supersede active generations | `go/internal/storage/postgres/rebuild/reset/reset.go:231-246` |
| `repository_reindex_requests` | INSERT, UPDATE, SELECT | delta-active reindex watermark | `go/internal/storage/postgres/rebuild/reset/delta_active.go:22-29` |
| `ingestion_scopes` | SELECT | affected-generation read, all scopes or a list | `go/internal/storage/postgres/rebuild/reset/reset.go:75-123` |
| `scope_generations` | SELECT | affected-generation read | `go/internal/storage/postgres/rebuild/reset/reset.go:75-123` |
| `admin_replay_requests` | INSERT, SELECT, UPDATE | ledger claim, existing-row read and finalize | `go/internal/query/admin/store/idempotency.go:25-51`, `go/internal/query/admin/store/idempotency.go:106-114` |

`all_scopes` drops the scope predicate and rebuilds every recoverable scope
(`go/internal/storage/postgres/rebuild/reset/reset.go:248-260`). `LOCK TABLE`
and DELETE authority from the API tier is an owner decision (README, Owner
decisions 4). Audit events add INSERT on `governance_audit_events` through
the separate audit role.

## Transaction and locks

- Identical to #328: one transaction, the lock-free drain, then the
  `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` fence held to commit, 1 s
  per attempt and 30 s cumulative
  (`go/internal/storage/postgres/recovery.go:356-415`,
  `go/internal/storage/postgres/rebuild/reset/claim_fence.go:13-21`).
- The ledger claim and finalize are separate autocommit statements outside
  that transaction
  (`go/internal/query/admin/generations.go:104`,
  `go/internal/query/admin/generations.go:134`).
- An `all_scopes` request lengthens the lock hold with the number of
  scopes; the hold time is a proof item below.

## Idempotency and ledger

- Reason and key are mandatory and `all_scopes` cannot be combined with
  `scope_ids`
  (`go/internal/query/admin/generations.go:76-93`).
- The key is claimed before the refinalize
  (`go/internal/query/admin/generations.go:103-115`). The fingerprint
  separates an all-scopes rebuild from a scoped one, so a reused key cannot
  answer a whole-deployment rebuild with a two-scope outcome
  (`go/internal/query/admin/generations.go:212-227`).
- A failed refinalize leaves the key `in_progress` so a retry answers 409
  (`go/internal/query/admin/generations.go:121-128`). A failed finalize does
  the same (`go/internal/query/admin/generations.go:134-140`). A completed
  key replays the stored outcome with `duplicate: true`
  (`go/internal/query/admin/generations.go:198-209`). Ledger rows never
  expire (`go/internal/query/admin/finalize.go:27-35`).

## Audit ordering

- Denials before the claim: missing reason, missing key, unauthorized
  (`go/internal/query/admin/generations.go:84-101`). Bad scope-selection
  input answers 400 with no event
  (`go/internal/query/admin/generations.go:76-83`).
- `recover_generations_accepted`, or the `_partial` reason when scopes were
  skipped, is appended after the ledger finalize, after the commit, on the
  detached finalize context
  (`go/internal/query/admin/generations.go:130-150`). A failed finalize
  answers 500 with no accepted event.
- Audit is not transactional with the rebuild and a nil appender drops
  events (README, Audit).

## Deadlines and drain

Three numbers apply, and the OFF lane already cuts at the second:

1. Core's reducer drain waits up to 5 minutes
   (`go/internal/storage/postgres/rebuild/reset/refinalize.go:32`); a fence
   retry repeats the drain
   (`go/internal/storage/postgres/rebuild/reset/retry.go:50-51`).
2. Today's relay bound is 30 s (`api/dispatch.go:46`, used through
   `forwardToCore` at `api/recovery.go:104`).
3. The server write timeout is 45 s (`cmd/eshu-api/main.go:156`).

The route-level deadline for the ON lane is an open design item of this
leaf. A handler budget above the 45 s write timeout must raise the 57 s
eshu-api drain floor in the same change
(`cmd/eshu-api/drain_config.go:30-38`,
`cmd/eshu-api/drain_config.go:50-54`). Finalize and accepted audit are
detached at 2 s (`go/internal/query/admin/finalize.go:36-42`). SIGTERM no
longer strands a key: eshu-api drains first (README, Cross-cutting risks).
A SIGKILL, OOM kill or node loss between claim and finalize still does, a
forced close at the end of the default 60 s drain budget cancels a refinalize that
has not committed, and ledger rows never expire.

## Contention proof

Added to the common harness, and to the #328 scenarios:

- The same-key ledger proof: two replicas, one claim, the loser gets 409 or
  a duplicate 200 with `duplicate: true`.
- A key reused between a scoped and an `all_scopes` request answers 409.
- Two overlapping recoveries plus live claims: 409
  `blocked/claim_fence_busy` or a later success
  (`go/internal/query/admin/handler.go:364-367`); measure the table-lock
  hold, the claim-throughput recovery, and the hold on an `all_scopes`
  request.
- A replica SIGKILL between claim and finalize leaves the key `in_progress`.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The accepted and `_partial` audit reasons and the response counts match
  core.
- The ON lane's behavior at the 30 s, 45 s and reducer-drain bounds is proven.
- The schema gate covers the migration level of the refinalize statements.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.5.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountRecoverGenerations`
  (`go/internal/query/admin/mutation_mounts.go:59-63` at `5170221d7359`), in
  an internal package.
- The route-level deadline design.
- An owner-approved writer role, including `LOCK TABLE` and DELETE authority.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- `LOCK TABLE` and DELETE authority from the API tier, including
  `all_scopes` (README, Owner decisions 4).
- The route-level deadline, and whether `all_scopes` is admitted on the
  first enablement.

## Unverified

- No test, build or live database run backs this record.
- The complete table manifest: only the statements read above.
- Whether the 45 s write timeout cancels the handler's request context. It
  bounds the response write; it was not tested as a handler deadline.
- The in-flight-reducers abort status: no mapping found in non-test files
  under `go/internal/query/admin`.
