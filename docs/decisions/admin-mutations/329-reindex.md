# #329 reindex

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/reindex` |
| Census row | #329 (`census:280`) |
| Leaf issue | eshu-hq/eshu-api#329 |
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

- The route is one of four in `d7Routes` (`api/d7.go:38-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:128-133`.
- Core records a reindex watermark and answers 202. With the default
  workspace scope it upserts one fleet watermark for the `repository`
  ingester; with `scope: repository` and 1 to 100 selectors it resolves
  each selector through the repository catalog and upserts one watermark
  per git default-branch scope
  (`go/internal/query/admin/reindex.go:44-75`,
  `go/internal/query/admin/reindex.go:122-134`,
  `go/internal/query/admin/reindex_repository.go:49-111`). The effect is
  asynchronous in the ingesters.
- At the core pin there is no in-handler admin gate, no key, no ledger and
  no audit. Since PR eshu-hq/eshu#11783, core takes the optional
  `Idempotency-Key` header, claims it on the shared ledger and writes allow
  and deny audit events
  (`go/internal/query/admin/reindex_admission.go:63-85` at `5170221d7359`).
  The satellite's pinned core `f0b5ae9a3661` (`go.mod:35`) contains it.
  There is still no in-handler gate; the guarded mount `MountReindex` sits
  on the route (`go/internal/query/admin/mutation_mounts.go:100-105` at
  `5170221d7359`).

## Core handler and store

- Handler: `go/internal/query/admin/reindex.go:44-75`; repository scope
  `go/internal/query/admin/reindex_repository.go:52-59`. The handler holds
  no SQL: it calls the catalog matcher and the stores.
- Fleet store: `go/internal/storage/postgres/maintenance/requests.go:69-80`.
  Repository store:
  `go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`.
- Wiring: `go/internal/query/serve_adapters_data.go:295-302`. The catalog
  matcher is core's `stores.content` reader
  (`go/internal/query/serve_adapters_data.go:275`,
  `go/internal/query/serve_adapters_data.go:301`).
- Admission pin: `go/internal/query/admin/reindex_admission.go:63-77` at
  the core pin; amended by PR eshu-hq/eshu#11783 to
  `go/internal/query/admin/reindex_admission.go:63-85` at
  `5170221d7359`.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `runtime_ingester_control` | INSERT, UPDATE, SELECT | fleet watermark upsert, `ON CONFLICT DO UPDATE` with `GREATEST` and RETURNING | `go/internal/storage/postgres/maintenance/requests.go:69-80` |
| `repository_reindex_requests` | INSERT, UPDATE, SELECT | per-repository watermark upsert, `ON CONFLICT DO UPDATE` | `go/internal/storage/postgres/maintenance/repository_reindex.go:27-39` |

The repository catalog matcher's tables are UNKNOWN: its SQL was not read.
The census says the catalog resolve is `ingestion_scopes` SQL despite the
ContentReader name (`census:580`); that is a census claim, not a verified
grant, so no row is given for it. Core writes audit events since PR
eshu-hq/eshu#11783; they need INSERT on `governance_audit_events` through
the separate audit role. A keyed request needs the
`admin_replay_requests` verbs. Neither is measured.

## Transaction and locks

- Fleet: one autocommit upsert
  (`go/internal/storage/postgres/maintenance/requests.go:69-80`). The
  watermark comes from the database clock and never moves backward, so
  concurrent requests and replicas with skewed clocks cannot lower it.
- Repository: all selectors resolve first and nothing is recorded unless
  every one resolves to one git repository
  (`go/internal/query/admin/reindex_repository.go:57-80`); then one upsert
  statement covers every scope. The input is deduplicated and locked in
  `scope_id` order, because a duplicate inside one statement fails with
  SQLSTATE 21000 and two writers locking overlapping rows in different
  orders deadlock with 40P01
  (`go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`).
  Refinalize writes the same shape of row
  (`go/internal/storage/postgres/rebuild/reset/delta_active.go:13-29`).

## Idempotency and ledger

- At the core pin: claims no key, holds no ledger row. A re-run is
  watermark-safe: the fleet upsert never lowers the watermark and the
  repository path records nothing unless every selector resolves
  (`go/internal/query/admin/reindex_admission.go:63-68`). Concurrent
  duplicates both execute.
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today.
- Carrier, at `5170221d7359`: the `Idempotency-Key` header, one value of 1
  to 255 visible ASCII bytes after trimming. An invalid header answers 400
  with a deny event and never falls back to keyless
  (`go/internal/query/admin/idempotency_key.go:21-29`,
  `go/internal/query/admin/idempotency_key.go:72-97`).
- The amended pin (PR eshu-hq/eshu#11783): a keyed request claims the key
  on the shared ledger in one autocommit statement before any watermark
  commits. A same-key retry answers the recorded watermarks, a concurrent
  same-key request answers 409 in progress, and a key reused for a
  different request answers 409. A failed mutation or finalize leaves the
  key `in_progress` with no expiry
  (`go/internal/query/admin/reindex_admission.go:63-85` at
  `5170221d7359`).
- A repository-scoped request resolves every selector before the claim,
  so its all-or-nothing 400 leaves the key unconsumed, and a keyed request
  on an instance with no admin store answers 503
  (`go/internal/query/admin/reindex_admission.go:74-78` at
  `5170221d7359`).
- The satellite contract still carries the pre-#11783 wording
  (`contracts/d7-admin-four.md:142-162`); its refresh is outside this
  folder.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- At the core pin: no audit event, allow or deny
  (`go/internal/query/admin/reindex_admission.go:63-70`).
- Since PR eshu-hq/eshu#11783, deny events (an invalid or reused key)
  append before any mutation. After the mutation commits, the ledger
  finalize (keyed only) and the accepted event (`reindex_accepted` or
  `repository_reindex_accepted`) run on the detached finalize context
  bounded at 2 s (`go/internal/query/admin/reindex_admission.go:78-85` at
  `5170221d7359`). The ON lane must preserve them.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit upsert, plus up to 100 catalog lookups on the repository
  scope. Inside the relay bound of 30 s (`api/dispatch.go:46`) and the
  write timeout of 45 s (`cmd/eshu-api/main.go:156`) unless the catalog
  lookups are slow.
- For keyed requests only, the ledger strand risk applies. SIGTERM no longer
  strands a key: eshu-api drains first (README, Cross-cutting risks). A
  SIGKILL, OOM kill or node loss between claim and finalize still does, a
  forced close cancels a mutation that has not committed, and ledger rows
  never expire (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Concurrent fleet requests never lower the watermark.
- Reversed-order overlapping repository scope lists do not deadlock
  (`go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`).
- A reindex racing a refinalize that writes the same `scope_id` rows: zero
  40P01 (`go/internal/storage/postgres/rebuild/reset/delta_active.go:13-29`).
- Keyed (PR eshu-hq/eshu#11783): the same key across replicas gives one
  execution plus replays.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The 202 bodies for both scopes, the 400 for an unresolved selector and
  the unknown-field rejection match core.
- The catalog matcher in the ON lane resolves the same repositories as core
  (see Unverified).
- The optional-key behavior and the audit events match core at the
  consumed pin.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest, plus a
  constructor for the repository catalog matcher (planned v0.5.0, not
  merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountReindex` (`go/internal/query/admin/mutation_mounts.go:100-105` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5).
- Whether the repository scope may be enabled before the fleet scope.

## Unverified

- No test, build or live database run backs this record.
- Which database handle the repository catalog matcher reads. Core builds
  `stores.content` from the writer database
  (`go/internal/query/serve_router.go:96-106`); which handle the
  coreserve constructor takes for the satellite is not decided and
  belongs in the eshu-hq/eshu#11666 needs. The matcher's SQL was not read.
- The keyed handler body at `5170221d7359` was not re-read line by line;
  only the amended pin and `go/internal/query/admin/idempotency_key.go`
  were.
