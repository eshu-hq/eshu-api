# #318 backfill

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/backfill` |
| Census row | #318 (`census:279`) |
| Leaf issue | eshu-hq/eshu-api#318 |
| Wave | 5, the D7 four (eshu-hq/eshu#11759 closed by PR eshu-hq/eshu#11783) |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `ff8dd3c7b7a7` (the consumed parent; `backfillGrants`, `go/internal/core/admin/mutation/backfill.go:45-57`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:6-11`) |
| Consumed pin | coreserve v0.4.1 (`go.mod:8`), parent eshu-hq/eshu `ff8dd3c7b7a7` (`go.mod:36`) |

Status: lane merged dark (eshu-hq/eshu-api#318; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.4.1: the registry lists ten operations with backfill
7th (`go/internal/core/admin/mutation/operation.go:26-37` at
`ff8dd3c7b7a7`), so this operation shipped in v0.4.0, not a planned
v0.5.0. Every core citation in this record was re-read at `ff8dd3c7b7a7`
for this lane: `go/internal/core/admin/mutation/`,
`go/internal/query/admin/facts.go:282-352` (the backfill handler),
`go/internal/query/admin/idempotency_key.go` (key parse, claim,
finish and `withKey`), `go/internal/query/admin/keyed_outcome.go:36-80`
(backfill outcome and replay bodies),
`go/internal/query/admin/server_failure.go:53-55` (backfill failure
texts), `go/internal/query/admin/finalize.go:20,43` (detached 2 s
finalize context), `go/internal/query/admin/audit/correlation.go:21`
(500 ms append bound), `go/internal/query/admin/mutation_mounts.go:94-100`
and `go/internal/query/admin/replay.go:203` (audit append path).
Citations of other core files are source reads at the core pin. Common
rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in
  `d7Routes` (`api/d7.go:36-49`), registered inside `RequireAuth` with
  its slash twin (`api/router.go:85-88`), and forwards to core after the
  all-scopes authorizer (`api/d7.go:126-149`). The contract is
  `contracts/d7-admin-four.md:142-152`.
- Core records one durable operator backfill request row per accepted
  request. At least one of `scope_id` or `generation_id` is required
  (`go/internal/query/admin/facts.go:294-304`); both are nullable
  foreign keys (`scope_id` to `ingestion_scopes`, `generation_id` to
  `scope_generations`, either `ON DELETE SET NULL`).
- The key is the optional `Idempotency-Key` header: one value of 1 to
  255 visible ASCII bytes after trimming. An invalid header answers 400
  with a deny event and never falls back to keyless
  (`go/internal/query/admin/idempotency_key.go:72-97`). Keyless runs as
  before: a re-run records a second row, by owner decision of
  2026-11-29 on eshu-hq/eshu#11759.

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:282-352`. Keyless answers
  carry no `idempotency_key` or `duplicate` fields; a fresh keyed answer
  carries both (`duplicate: false`), a same-key retry replays the
  recorded row (`duplicate: true`)
  (`go/internal/query/admin/keyed_outcome.go:41-80`,
  `go/internal/query/admin/idempotency_key.go:186-192`).
- Store: `RequestBackfill`
  (`go/internal/query/admin/backfill_admission.go:79-83`), one autocommit
  `INSERT` into `fact_backfill_requests`.
- Mount: `MountBackfill` behind `RequireSharedPrincipal`
  (`go/internal/query/admin/mutation_mounts.go:94-100`).
- The store persists only non-empty trimmed inputs, so the duplicate
  answer rebuilds `scope_id`, `generation_id` and `operator_note` from
  the request's own inputs plus the recorded id and time
  (`go/internal/query/admin/keyed_outcome.go:62-80`).

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` (row
`coreserve.AdminMutationBackfill`) and never copied into satellite code.
Basis: core's committed live proof `TestBackfillLeastPrivilegeLive`
(`go/internal/core/admin/mutation/backfill_live_test.go:27`: trigger
accounting, sufficiency in three plan modes, per-unit necessity,
denials) was read, not run here. The satellite measured sufficiency of
exactly these rows through the lane (Lane, Proof) and the probe's
refusal of one missing unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `fact_backfill_requests` | INSERT | `backfill_request_id`, `created_at`, `generation_id`, `operator_note`, `scope_id` | one row per keyless request, one row per key |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the keyed ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Five rows (the table has exactly these five columns: `scope_id` and
`generation_id` are nullable foreign keys, so scope-only and
generation-only requests both insert). The three `admin_replay_requests`
rows are the ledger shared with replay, reopen, recover-generations,
dead-letter, skip and reindex
(`go/internal/core/admin/mutation/replay_ledger.go:6-11`): a key one
operation used answers 409 on another, measured here in both directions
(Lane, Proof). Audit events add INSERT on `governance_audit_events`
through the separate audit role (README, Role and grant discipline).

## Transaction and locks

- One autocommit `INSERT`, no transaction, no lock beyond the row insert.
  The row id is generated in the store, so two identical keyless
  requests insert two rows.
- A keyed request claims the key on the shared ledger in one autocommit
  statement before the insert
  (`go/internal/query/admin/idempotency_key.go:119-156`). The satellite
  adds no lock, cap, retry or dedup.

## Idempotency and ledger

- Keyless: no claim, no ledger row, never state-idempotent. A re-run
  inserts a second row, by decision.
- The fingerprint covers every input a backfill row persists: operation,
  `scope_id`, `generation_id`, `operator_note`
  (`go/internal/query/admin/idempotency_key.go:206-214`). The same key
  with another note answers 409, as does a key another ledger operation
  completed (fingerprint `another-request`, never equal to a backfill
  fingerprint).
- A store error after the claim answers 500 with the key `in_progress`,
  so a retry answers 409
  (`go/internal/query/admin/server_failure.go:53-55`: `backfill request
  failed`, `backfill idempotency claim failed`,
  `backfill applied but recording its idempotency outcome failed`).
  Ledger rows never expire.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`). Everything lands once in core.

## Audit ordering

- Denials before the mutation: an invalid header
  (`backfill_refused_invalid_idempotency_key`) and a reused key
  (`backfill_idempotency_key_reused`), each appended before the 400/409
  answer (`go/internal/query/admin/idempotency_key.go:89-97`).
- `backfill_accepted` is appended after the ledger finalize, after the
  commit, on the detached finalize context
  (`go/internal/query/admin/idempotency_key.go:157-184`). A completed
  duplicate records `backfill_idempotent_replay`
  (`go/internal/query/admin/idempotency_key.go:137-156`). A failed
  finalize answers 500 with no accepted event.
- A missing `scope_id`/`generation_id`, bad JSON, the host 401 and the
  slash-twin 404 append nothing: the handler returns before the audit
  path (`go/internal/query/admin/facts.go:294-304`).
- Audit is not transactional with the backfill, each append is bounded at
  500 ms (`go/internal/query/admin/audit/correlation.go:21`), and a nil
  appender drops events (README, Audit). The ON lane requires the
  appender anyway (Lane gate), so the nil drop is unreachable when
  configured.

## Deadlines and drain

- One autocommit insert sits well inside the relay bound of 30 s
  (`api/dispatch.go:46`) and the 45 s write timeout. The ON lane has no
  relay bound (OFF has 30 s). No route-level deadline design is needed.
- The pool sets no `statement_timeout`; a role-level one belongs to
  provisioning (Blocked on).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim
  and finalize still does, a forced close cancels a mutation that has
  not committed, and ledger rows never expire
  (`go/internal/query/admin/finalize.go:20-43`).

## Contention proof

Added to the common harness:

- Keyless: N identical POSTs give N rows. Measured: 40 concurrent
  keyless posts over two replicas record 40 rows, 0 failures, 0
  deadlocks, one accepted audit row per 200 (Lane, Proof).
- Keyed: one key posted 8 times across two replicas records one row:
  exactly one fresh 200, the other seven the in-progress 409 (a
  completed duplicate 200 is also accepted but did not occur).
- Backfill against a live claim loop: no shared locks beyond the
  insert, zero 40P01. The satellite has no claim actor (README,
  Contention).

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON parity for the keyless request, including the second-row
  behavior and the `Idempotency-Key` header reaching core verbatim
  (absent, one value, blank, repeated) on the OFF forward.
- The optional-key behavior, the five grant rows, and the exact audit
  event names and counts match core at the consumed pin.
- The unknown-`scope_id` 500 and the stranded key are core's own
  behavior, served by core's handler (eshu-hq/eshu#11778 stays open).

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #331/#330
pattern ([331-replay.md](331-replay.md), Lane; "arguments, not package
variables"). Files: `cmd/eshu-api/admin_mut_backfill_boot.go` (the
wirer, registered from `init`),
its hermetic tests `admin_mut_backfill_boot_test.go` and
`admin_mut_backfill_guard_test.go`, and the live proof
`admin_mut_backfill_live_test.go`,
`admin_mut_backfill_live_cases_test.go` and
`admin_mut_backfill_live_db_test.go`. It reuses the shared two-pass boot
(`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`), probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) and the #336/#331 test helpers
unchanged; no existing Go file changed.

- Flag `ESHU_API_ADMIN_MUTATION_BACKFILL_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool,
  no probe, today's forward byte for byte on the route, its slash twin
  and the `/api/v1` alias, forwarding `Idempotency-Key` untouched.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_BACKFILL_DSN`
  (`ESHU_API_ADMIN_WRITE_BACKFILL_MAX_CONNS`, default and minimum 2,
  pool label `admin_mutation_backfill`) and the shared governance audit
  pool on `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the backfill row of
  `AdminMutationOperations` (5 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible, refused input and failed are missing pieces
  (local 503).
- Seams: `wireBackfill` is `wireBackfillWith(deps, adminMutationManifest,
  coreserve.MountAdminBackfill)`. The manifest lookup and the mount are
  arguments, not package variables, so the hermetic tests run in
  parallel and change no package state. A registry miss is the only boot
  refusal; a nil Writer, Audit or Probe seam, a missing pool, a failed
  probe, a nil appender or a mount error is a missing piece.
- The handler is `coreserve.MountAdminBackfill` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts
  the shared key. `TestBackfillLaneMountKeepsCoreGuard` proves the
  guard: with no shared context, core's guard 503 and zero store
  contacts; with it, the same counting store is reached.
- Statements per request (core's), on the writer pool: the ledger claim
  (`INSERT ... ON CONFLICT DO NOTHING`, then a SELECT of the existing
  row on conflict) for keyed requests only; one autocommit INSERT into
  `fact_backfill_requests`; the finalize UPDATE on the detached 2 s
  context for keyed requests. Audit appends go through the audit pool
  and are never transactional with the mutation.

Proof (measured, 2026-12-01, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `ff8dd3c7b7a7`):
`TestAdminMutationBackfillLive` in the live-postgres CI job, roles built
only from `Grant.Statement`, schema USAGE revoked from PUBLIC. The
serves boot turns on the backfill and replay lanes together (backfill
writer, replay writer and audit role; three probe passes). In
`force_generic_plan`, `force_custom_plan` and `auto` (asserted with
`current_setting`):

- Keyless backfill by `scope_id` and `generation_id`: 200 with a
  recorded `backfill_request_id`, one `fact_backfill_requests` row, no
  key fields. Immediate keyless retry: 200, a second row (the defining
  non-idempotence proof). By `generation_id` alone: 200, one row.
  Neither field, or both blank: 400. Bad JSON: 400.
- Keyed first: 200 `duplicate: false`, `idempotency_key` echoed, ledger
  `completed`. Same key and body on the route and on `/api/v1`: 200
  `duplicate: true`, the same `backfill_request_id`, still one row.
  Same key with another note: 409 `Idempotency-Key was already used
  with a different request`. A key another request completed (planted
  `completed` row, foreign fingerprint): 409. Invalid header (blank,
  repeated, 256 bytes, non-ASCII): 400 `Idempotency-Key must be a single
  value of 1 to 255 visible ASCII characters`, a deny event each, no row
  and no ledger claim.
- Unknown `scope_id`: the foreign key fails (23503), so core answers 500
  `backfill request failed` instead of a 4xx; with a key the claim
  strands the key `in_progress` and a retry answers 409
  (eshu-hq/eshu#11778, inherited core behavior, not fixed here). Wrong
  shared key: host 401. Slash twin: library mux 404.
- Shared ledger, both directions: a replay-completed key on backfill
  answers 409; a backfill-completed key on replay answers 409 with
  `different replay parameters`.
- Audit deltas, actor class `shared_token`: `backfill_accepted` 4,
  `backfill_idempotent_replay` 2, `backfill_idempotency_key_reused` 3,
  `backfill_refused_invalid_idempotency_key` 4, plus `replay_accepted` 1
  and `replay_idempotency_key_reused` 1; bad-JSON, missing-selector,
  401 and 404 paths stay silent.
- Metrics on `GET /metrics` per boot:
  `eshu_api_admin_mutation_lane_total{operation="backfill"}` ok 6,
  rejected 12 (7 bad-request 400s, 4 reused/in-progress 409s, the
  slash-twin 404 the lane terminal files), failed 2,
  `eshu_api_db_pool_max_open_connections{pool="admin_mutation_backfill"}`
  2.
- Denied as 42501 (positive control passes): the writer on
  `governance_audit_events` access, SELECT/UPDATE/DELETE on
  `fact_backfill_requests`, `created_at`/`completed_at` SELECT on
  `admin_replay_requests` (real columns the manifest does not grant,
  confirmed in `information_schema` first), DELETE on
  `admin_replay_requests`, `scope_id` on `ingestion_scopes`,
  `generation_id` on `scope_generations`, any `fact_work_items` access.
  The audit role on `fact_backfill_requests` and
  `admin_replay_requests`.
- Fail closed (local 503, no row, no ledger row, no audit row): one
  manifest unit revoked (`schema probe for the backfill writer role:
  incompatible (privilege_missing=1)`), a superuser writer login
  (`failed (reason=connect_superuser)`), an audit role without the
  probe rows, either DSN absent; one login for both pools refuses the
  boot.
- Grant revoked after boot (the probe cannot see it), no role name or
  password in any body, no audit row, `postgres.store.error` with
  SQLSTATE 42501 in the log: INSERT(`operator_note`) on
  `fact_backfill_requests` answers 500 `backfill request failed` with
  nothing recorded, the key `in_progress`, a retry 409 and the lane
  counter `failed` 1. UPDATE(`completed_at`) on `admin_replay_requests`
  answers 500 `backfill applied but recording its idempotency outcome
  failed` with the row already recorded, the key `in_progress`, a retry
  409 and `failed` 1.
- OFF with both DSNs set: forwarded to core, no pool, no row or ledger
  change.
- Two replicas, writer and audit pools of 4, four clients each posting
  identical keyless requests: 40 posts record 40 rows (about 20 ms wall
  local warm runs), 0 failures, 0 deadlocks, one accepted audit row per
  200. One key posted 8 times across both replicas: one fresh 200 and
  seven in-progress 409, the row recorded once.
- Mutation checks: mounting `coreserve.MountAdminReplay` in
  `wireBackfill` fails the ON hermetic test (the replay mount answers
  the backfill path 404); dropping the writer probe call fails the
  writer-incompatible hermetic case (the lane serves core's 500 instead
  of the local 503).

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` set at provisioning: the pool sets none.
- A backfill that waits on a hot ledger row answers 500 and strands its
  key `in_progress` for good; the caller needs a new key. This is core's
  behavior; the satellite adds no retry or cap.
- Backfill against a live claim loop, and a mixed-fleet core actor (no
  satellite claim actor, so this needs a core actor or a cited core
  proof).
- Re-probe without a restart, as for #336.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5
  is green (README, Owner decisions 1 and 2).
- Decided, not open: the optional key (README, Owner decisions 5). A
  keyless retry records a second row; a keyed retry replays the first.
- Decided by the lane: ON requires a non-nil audit appender (README,
  Lane gate), as for #336, #331 and #330.
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never
  expire, eshu-hq/eshu#11765).
- PostgreSQL versions other than 18.7; the cold corebootstrap cost on
  the CI runner for the live test's scratch database (local warm run
  2.4 s, corebootstrap build and apply; the live test adds about 0.8 s
  on top).
- `fact_backfill_requests` consumers.
- History: the v0.5.0/`5170221d7359`-registry/`f0b5ae9a3661`
  (`go.mod:35`) framing of earlier revisions of this record described
  the lane before its mount and registry row existed; the v0.4.0/v0.4.1
  lines above supersede it.
