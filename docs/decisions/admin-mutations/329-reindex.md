# #329 reindex

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/reindex` |
| Census row | #329 (`census:280`) |
| Leaf issue | eshu-hq/eshu-api#329 |
| Wave | 5, the D7 four, after eshu-hq/eshu#11759 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and are superseded by core's
exported manifest and live least-privilege test (eshu-hq/eshu#11666).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is one of four in `d7Routes` (`api/d7.go:38-49`), registered
  inside `RequireAuth` with its slash twin (`api/router.go:85-88`), and
  forwards to core after the all-scopes authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:115-120`.
- Core records a reindex watermark and answers 202. With the default
  workspace scope it upserts one fleet watermark for the `repository`
  ingester; with `scope: repository` and 1 to 100 selectors it resolves
  each selector through the repository catalog and upserts one watermark
  per git default-branch scope
  (`go/internal/query/admin/reindex.go:44-75`,
  `go/internal/query/admin/reindex.go:122-134`,
  `go/internal/query/admin/reindex_repository.go:49-111`). The effect is
  asynchronous in the ingesters.
- There is no in-handler admin gate, no key, no ledger and no audit.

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
- Admission pin: `go/internal/query/admin/reindex_admission.go:63-77`.

## Tables and verbs

Source-derived, superseded by core's exported manifest.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `runtime_ingester_control` | INSERT, UPDATE, SELECT | fleet watermark upsert, `ON CONFLICT DO UPDATE` with `GREATEST` and RETURNING | `go/internal/storage/postgres/maintenance/requests.go:69-80` |
| `repository_reindex_requests` | INSERT, UPDATE, SELECT | per-repository watermark upsert, `ON CONFLICT DO UPDATE` | `go/internal/storage/postgres/maintenance/repository_reindex.go:27-39` |

The repository catalog matcher's tables are UNKNOWN: its SQL was not read.
The census says the catalog resolve is `ingestion_scopes` SQL despite the
ContentReader name (`census:580`); that is a census claim, not a verified
grant, so no row is given for it. Audit events, once core adds them, need
INSERT on `governance_audit_events` through the separate audit role; a
ledger needs the `admin_replay_requests` verbs once the optional key lands.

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

- Today: claims no key, holds no ledger row. A re-run is watermark-safe:
  the fleet upsert never lowers the watermark and the repository path
  records nothing unless every selector resolves
  (`go/internal/query/admin/reindex_admission.go:63-68`). Concurrent
  duplicates both execute.
- Owner decision of 2026-11-29 on eshu-hq/eshu#11759: the idempotency key
  is optional. When an `Idempotency-Key` is sent the request dedupes on the
  shared `admin_replay_requests` ledger; when absent it behaves as today.
- The core pin still says termination MUST mint a per-request key claimed
  before any watermark commits, append the allow and deny audit event,
  bound the finalize at 2 s, and that until the arbiter reviews it the
  route stays relay-only
  (`go/internal/query/admin/reindex_admission.go:63-77`). The satellite
  contract repeats it (`contracts/d7-admin-four.md:129-136`). This record
  states the decision and the unresolved pin wording and does not resolve
  it.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:98-101`).

## Audit ordering

- Today: no audit event, allow or deny
  (`go/internal/query/admin/reindex_admission.go:63-70`).
- Per eshu-hq/eshu#11759, core writes allow and deny audit events after
  the mutation, ordered and detached as replay does, with a bounded
  finalize.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit).

## Deadlines and drain

- One autocommit upsert, plus up to 100 catalog lookups on the repository
  scope. Inside the relay bound of 30 s (`api/dispatch.go:46`) and the
  write timeout of 45 s (`cmd/eshu-api/main.go:224`) unless the catalog
  lookups are slow.
- A keyed request gains the ledger strand risk: a pod kill between claim
  and finalize, with no graceful shutdown (`cmd/eshu-api/main.go:211`) and
  no ledger expiry (`go/internal/query/admin/finalize.go:27-35`).

## Contention proof

Added to the common harness:

- Concurrent fleet requests never lower the watermark.
- Reversed-order overlapping repository scope lists do not deadlock
  (`go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`).
- A reindex racing a refinalize that writes the same `scope_id` rows: zero
  40P01 (`go/internal/storage/postgres/rebuild/reset/delta_active.go:13-29`).
- After eshu-hq/eshu#11759: the same key across replicas gives one
  execution plus replays.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The 202 bodies for both scopes, the 400 for an unresolved selector and
  the unknown-field rejection match core.
- The catalog matcher in the ON lane resolves the same repositories as core
  (see Unverified).
- The optional-key behavior and the audit events match core once
  eshu-hq/eshu#11759 lands.

## Blocked on

- Pins amended by eshu-hq/eshu#11759 plus arbiter review.
- The common blockers (README, Operations): scaffolding and coreserve
  v0.3.0 with a per-operation mount and a constructor for the repository
  catalog matcher (eshu-hq/eshu#11666; its title still says apilib).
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
  coreserve v0.3.0 constructor takes for the satellite is not decided and
  belongs in the eshu-hq/eshu#11666 needs. The matcher's SQL was not read.
- The carrier and wire shape of the optional key is core's to define on
  eshu-hq/eshu#11759.
