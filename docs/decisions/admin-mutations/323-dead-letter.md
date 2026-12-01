# #323 dead-letter

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/dead-letter` |
| Census row | #323 (`census:281`-area) |
| Leaf issue | eshu-hq/eshu-api#323 |
| Wave | 5, the D7 four (eshu-hq/eshu#11759 closed by PR eshu-hq/eshu#11783) |
| Core pin | eshu-hq/eshu `ff8dd3c7b7a7` (the consumed parent; every `go/` citation below is a source read at this commit) |
| Manifest pin | eshu-hq/eshu `ff8dd3c7b7a7` (`deadLetterGrants`, `go/internal/core/admin/mutation/dead_letter.go:48-66`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:12-25`) |
| Consumed pin | coreserve v0.4.1 (`go.mod:8`), parent eshu-hq/eshu `ff8dd3c7b7a7` (`go.mod:36`) |

Status: lane merged dark (eshu-hq/eshu-api#323; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.4.1: the registry lists ten rows including
`AdminMutationDeadLetter` (`coreserve@v0.4.1/mutation.go:110-132`), so this
operation shipped in v0.4.0, not the planned v0.5.0. Every
`go/internal/core/admin/mutation/` citation is at the manifest pin; every
other core citation is a source read at the core pin. Common rules, the
common harness and the common lane proof are in
[README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in `d7Routes`
  (`api/d7.go:37-49`), registered inside `RequireAuth` with its slash
  twin (`api/router.go:85-88`), and forwards to core after the all-scopes
  authorizer (`api/d7.go:126-149`).
  The contract is `contracts/d7-admin-four.md:142-155`.
- Core moves selected `failed` and `dead_letter` `fact_work_items` rows into
  durable `dead_letter` state. At least one of `work_item_ids`, `scope_id`
  or `stage` is required; `failure_class` alone is not a selector. The
  default limit is 100 (`go/internal/query/admin/facts.go:110`,
  `go/internal/query/admin/facts.go:137-139`).
- Core takes the optional `Idempotency-Key` header, claims it on the shared
  ledger and writes allow and deny audit events
  (`go/internal/query/admin/dead_letter_admission.go:70`, implemented on
  the replay pattern of eshu-hq/eshu#11759).

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:110-184`. Key parsing
  (`go/internal/query/admin/idempotency_key.go:96-113`), claim
  (`go/internal/query/admin/idempotency_key.go:115-155`), duplicate answer
  (`go/internal/query/admin/idempotency_key.go:161-169`), post-commit
  finalize (`go/internal/query/admin/idempotency_key.go:171-195`), and the
  dead-letter fingerprint
  (`go/internal/query/admin/idempotency_key.go:216-228`).
- Store: `go/internal/query/admin/store/postgres.go:100-120`, through the
  builder shared with replay
  (`go/internal/query/admin/store/queries.go:50-139`).
- In-handler gate: core's `RequireSharedPrincipal` guard, which the mount
  carries; a shared key always passes.

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` row
`coreserve.AdminMutationDeadLetter` and never copied into satellite code.
Basis: core's committed live least-privilege proof
`TestDeadLetterLeastPrivilegeLive`
(`go/internal/core/admin/mutation/dead_letter_live_test.go`: trigger
accounting, sufficiency in three plan modes, per-unit necessity, denials,
missing-grant and missing-finalize strands, one-key concurrency) was read,
not run here. The satellite measured sufficiency of exactly these rows
through the lane (Lane, Proof) and the probe's refusal of one missing
unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `fact_work_items` | SELECT | `admission_wait_attempts`, `attempt_count`, `container_image_identity_v2_required`, `container_image_identity_v3_required`, `created_at`, `domain`, `failure_class`, `failure_details`, `failure_message`, `generation_id`, `lease_owner`, `replay_attempt_baseline`, `scope_id`, `stage`, `status`, `updated_at`, `visible_at`, `work_item_id` | candidate select, RETURNING |
| `fact_work_items` | UPDATE | `claim_until`, `container_image_identity_v2_authorized_status`, `container_image_identity_v3_authorized_status`, `failure_class`, `failure_details`, `failure_message`, `lease_owner`, `status`, `updated_at`, `visible_at` | the dead-letter UPDATE and its `FOR NO KEY UPDATE` lock |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Six rows, 42 units (41 columns plus schema USAGE). The three
`admin_replay_requests` rows are the ledger shared with replay, reopen,
backfill, skip and reindex: a key one operation used answers 409 on
another. The superseded-generation fence is off for dead-letter
(`go/internal/query/admin/store/postgres.go:102`), so `scope_generations`
is not read. Audit events add INSERT on `governance_audit_events` through
the separate audit role (README, Role and grant discipline): schema USAGE,
INSERT of 15 columns, and SELECT of `event_id` for the `ON CONFLICT` read
(`go/internal/core/admin/mutation/audit_append.go:9-23`).

Write triggers: 5 UPDATE triggers on `fact_work_items`, all exempt with a
stated reason (core `header-keyed-operations.md` §Write triggers,
`deadLetterSkipTriggerExemptions` in
`go/internal/core/admin/mutation/replay_triggers_test.go:105-111`): the
claim-epoch advance (columns), the cross-scope completion WHEN, the
required-replay WHEN, the provenance-upgrade WHEN (all unsatisfiable: no
row leaves `failed`/`dead_letter`), and the provenance update trigger WHEN
(dead-letter sets `dead_letter`, outside its pending/retrying/claimed/
running list).

Residuals, recorded verbatim: the role reads `failure_message`,
`failure_details` and `lease_owner` fleet-wide and can UPDATE the 10
columns including `status` on any row; `admission_wait_attempts` is read
only through the shared selection projection; the ledger rows let the role
read and finalize any operation's keys (core residuals 1, 2 and 4).

## Transaction and locks

- One autocommit UPDATE through the shared select-lock-update builder: up
  to the limit of rows picked newest first without locking, then locked in
  `work_item_id COLLATE "C"` order with `FOR NO KEY UPDATE`, status
  rechecked on the newest row version at the lock step and again at the
  UPDATE (`go/internal/query/admin/store/queries.go:50-139`). That order
  matches replay, the recovery replay and the claim sweep, which removed a
  40P01 between them
  (`go/internal/query/admin/store/queries.go:43-49`). The lock has no
  `SKIP LOCKED`, so a dead-letter can wait on a row another writer holds.
- The ledger claim and finalize are separate autocommit statements around
  the UPDATE, not one atomic unit.

## Idempotency and ledger

- The key is optional. Without an `Idempotency-Key` header the request runs
  as it always has and claims nothing: a re-run sets the same
  `dead_letter` state again, and concurrent duplicates both execute.
  (`go/internal/query/admin/dead_letter_admission.go:70`,
  `go/internal/query/admin/facts.go:137-168`).
- With the header the endpoint claims the key on the shared ledger in one
  autocommit statement before the update. A same-key retry answers the
  recorded count and work item ids without items, a concurrent same-key
  request answers 409 in progress until the first one records its outcome,
  and a key reused for a different request answers 409 with
  `dead_letter_idempotency_key_reused`. The fingerprint covers every
  selector, the limit and the note.
  (`go/internal/query/admin/idempotency_key.go:115-169`,
  `go/internal/query/admin/idempotency_key.go:216-228`).
- An invalid header (not 1–255 visible ASCII after trimming, blank, or
  repeated) answers 400 with `dead_letter_refused_invalid_idempotency_key`
  and never falls back to keyless
  (`go/internal/query/admin/idempotency_key.go:72-113`).
- On a mutation error the UPDATE may already have committed, so the key
  stays `in_progress` by design and a retry answers 409; a claim error
  strands nothing and the retry answers the same 500
  (`go/internal/query/admin/facts.go:156-184`).
- A failed finalize answers 500 with no accepted event and leaves the key
  `in_progress`. Ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`).
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- Denials append before the mutation: an invalid key
  (`dead_letter_refused_invalid_idempotency_key`) and a reused key
  (`dead_letter_idempotency_key_reused`). An in-progress 409 appends
  nothing. A no-selector or bad-JSON 400, the host 401 and the slash-twin
  404 append nothing
  (`go/internal/query/admin/idempotency_key.go:96-155`).
- After the mutation commits, the ledger finalize (keyed only) and the
  accepted event `dead_letter_accepted` run on the detached 2 s finalize
  context; a completed duplicate records `dead_letter_idempotent_replay`
  (`go/internal/query/admin/idempotency_key.go:161-195`).
- Audit is not transactional with the mutation and append errors are
  discarded (README, Audit). The ON lane still requires a non-nil appender,
  stricter than core's nil-disable (README, Lane gate).

## Deadlines and drain

- One autocommit UPDATE over at most the request limit. Inside the relay
  bound of 30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:140`, applied at `:153`) at the default limit of
  100 — but `limit` is uncapped in core, and the ON lane has no relay
  bound, so a very large `limit` is bounded only by the write timeout and
  the drain budget (Owner decisions).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close cancels a mutation that has not
  committed, and ledger rows never expire.

## Contention proof

Added to the common harness:

- Keyed overlapping scope selectors across replicas, plus a keyless cohort:
  counts may overlap (dead-letter is state-convergent — every eligible row
  stays eligible, and the newest-first select re-picks the newest rows),
  so the proof asserts final states and note integrity, not per-request
  exclusivity: every row `dead_letter`, details untouched when the phases
  carry no note, 0 failures, 0 deadlocks.
- One key across replicas dead-letters its rows once: exactly one fresh
  200, the rest duplicate-200 or in-progress 409, the note nested exactly
  once.
- The note nests one level per dead-letter with a note
  (`go/internal/query/admin/store/postgres.go:72-91`); repeated notes on
  the same hot rows grow superexponentially (measured: 213 bytes after the
  first nesting, 53 kB after the eighth — escapes double each fold), so
  bulk contention phases carry no note. A claimed row is never
  dead-lettered: the selection, the lock step and the UPDATE all recheck
  status `failed`/`dead_letter`.
- Keyed (PR eshu-hq/eshu#11783): the same key across replicas gives one
  execution plus replays.
- Zero 40P01 against the shared lock order.

## Lane proof

The common lane proof applies. Operation-specific additions:

- OFF and ON differential parity for keyless requests: same rows, same
  nested note.
- The optional-key behavior and the audit events match core at the
  consumed pin, in both directions against the replay lane on the shared
  ledger.
- The slash twin answers the library mux's 404 through the ON lane, so it
  files a rejected outcome; only the host 401 stays outside the lane.

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #331/#330 pattern
(README, Library vehicle; [331-replay.md](331-replay.md), Lane).
Files: `cmd/eshu-api/admin_mut_dead_letter_boot.go` (the wirer, registered
from `init`), its hermetic tests `admin_mut_dead_letter_boot_test.go` and
`admin_mut_dead_letter_guard_test.go`, and the live proof
`admin_mut_dead_letter_live_test.go`,
`admin_mut_dead_letter_live_cases_test.go` and
`admin_mut_dead_letter_live_db_test.go`. It reuses the shared two-pass boot
(`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`) and probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) unchanged; no existing file
changed.

- Flag `ESHU_API_ADMIN_MUTATION_DEAD_LETTER_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool, no
  probe, today's forward byte for byte on the route, its slash twin, the
  `/api/v1` alias — and an `Idempotency-Key` header crosses untouched — on
  the route, its slash twin and the alias.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_DEAD_LETTER_DSN`
  (`ESHU_API_ADMIN_WRITE_DEAD_LETTER_MAX_CONNS`, default and minimum 2,
  pool label `admin_mutation_dead_letter`) and the shared governance audit
  pool on `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the dead_letter row of
  `AdminMutationOperations` (6 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible and failed are missing pieces (local 503).
- Seams: `wireDeadLetter` is `wireDeadLetterWith(deps,
  adminMutationManifest, coreserve.MountAdminDeadLetter)`. The manifest
  lookup and the mount are arguments, not package variables, so the
  hermetic tests run in parallel and change no package state. A registry
  miss is the only boot refusal; a nil Writer, Audit or Probe seam, a
  missing pool, a failed probe, a nil appender or a mount error is a
  missing piece.
- The handler is `coreserve.MountAdminDeadLetter` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key. `TestDeadLetterLaneMountKeepsCoreGuard` proves the guard:
  with no shared context, core's guard 503 and zero store contacts; with
  it, the same counting store is reached.
- Statements per request (core's), each autocommit on the writer pool: the
  ledger claim (`INSERT ... ON CONFLICT DO NOTHING`, then a SELECT of the
  existing row on conflict), one dead-letter CTE (select, lock in
  `work_item_id COLLATE "C"` order with `FOR NO KEY UPDATE`, update and
  return), and the finalize UPDATE on the detached 2 s context. Audit
  appends go through the audit pool and are never transactional with the
  mutation.

Proof (measured, 2026-12-01, PostgreSQL 18.6, scratch database bootstrapped
by corebootstrap at `ff8dd3c7b7a7` in ~1.8 s wall):
`TestAdminMutationDeadLetterLive` in the live-postgres CI job, roles built
only from `Grant.Statement`, schema USAGE revoked from PUBLIC. In
`force_generic_plan`, `force_custom_plan` and `auto` (asserted with
`current_setting`, `search_path=public`, non-superuser):

- Keyless scope dead-letter of the four `retry_exhausted` rows: 200,
  `count` 4, no key fields. The claimed and succeeded rows stay, and the
  superseded-generation projector row moves too — dead-letter has no fence
  (opposite of reopen).
- Keyed explicit ids (failed, claimed, succeeded): 200, `count` 1, only the
  failed row moves. Same key on the route and on `/api/v1`: 200 duplicate
  with the recorded count, no `items`, and the note nests no further.
  Same key with another note: 409. Invalid header: 400. No selector and
  bad JSON: 400. Wrong shared key: host 401. Slash twin: library mux 404.
- A second note on a dead-lettered row folds the first under
  `prior_failure` (`dead_letter/retry_exhausted/-/second note/dead_letter`
  on the row state).
- Cross-operation, both directions through both lanes: a replay-completed
  key answers 409 on dead-letter, and a dead-letter-completed key answers
  409 on replay.
- Audit deltas, actor class `shared_token`: `dead_letter_accepted` 4,
  `dead_letter_idempotent_replay` 2, `dead_letter_idempotency_key_reused` 2,
  `dead_letter_refused_invalid_idempotency_key` 1, `replay_accepted` 1,
  `replay_idempotency_key_reused` 1; the no-selector and bad-JSON 400s, the
  401, and the 404 append nothing.
- Metrics on `GET /metrics` per boot:
  `eshu_api_admin_mutation_lane_total{operation="dead_letter"}` ok 6 and
  rejected 6 (the five handler 4xx plus the slash-twin 404 through the ON
  lane) and failed 0,
  `eshu_api_db_pool_max_open_connections{pool="admin_mutation_dead_letter"}` 2.
- Denied as 42501 (positive control passes): the writer on `payload`,
  `last_requeue_reason`, `SELECT *`, UPDATE of `domain` and `attempt_count`,
  DELETE, INSERT and TRUNCATE on `fact_work_items`, `SELECT scope_id FROM
  ingestion_scopes`, `SELECT generation_id FROM scope_generations`, `LOCK
  TABLE fact_work_items` (inside a transaction — a bare Exec answers
  25P01), `fact_replay_events` INSERT, `admin_replay_requests`
  `completed_at` SELECT and DELETE, and any `governance_audit_events`
  access; the audit role on `fact_work_items` and `admin_replay_requests`.
- Fail closed (local 503, row unchanged, no ledger row, no audit row): one
  UPDATE unit revoked (`schema probe for the dead_letter writer role:
  incompatible (privilege_missing=1)`), a superuser writer login
  (`failed (reason=connect_superuser)`), an audit role without the probe
  rows, either DSN absent; one login for both pools refuses the boot.
- Grant revoked after boot (the probe cannot see it): 500 with core's fixed
  body and no role name or password. Mutation UPDATE revoked: the row
  stays `failed`, the key strands `in_progress`, a same-key retry answers
  409, no audit row, lane `failed` 1, boot log carries a
  `postgres.store.error` line with SQLSTATE 42501. Finalize UPDATE
  revoked: the row is `dead_letter/operator_dead_letter`, still
  `in_progress`, retry 409. Ledger INSERT revoked: keyed 500s with no
  mutation and no ledger row (retry 500s again), while keyless still 200s
  — the ledger serves only the keyed path.
- OFF with both DSNs set: forwarded to core, no pool, no row or ledger
  change.
- Two replicas, writer and audit pools of 4, `deadlock_timeout` widened to
  2 s per role, 4 clients each with distinct keys plus an 8-request keyless
  cohort, sweeping 200 failed rows: 88 requests, 0 failures, 0 deadlocks,
  final `dead_letter` count 200 with details untouched, one accepted audit
  row per 200. One key posted 8 times across both replicas over 12 rows:
  exactly one fresh 200, seven in-progress 409 (the run also accepts a
  completed duplicate 200), ledger `completed`, mutation applied once (the
  note nested exactly once on all 12 rows).
- Mutation checks: dropping the writer-probe call fails the
  writer-incompatible hermetic case; mounting without the audit appender
  fails the live audit delta. Both outcomes reported.

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` and `lock_timeout` set at provisioning:
  the pool sets neither, and the dead-letter lock has no `SKIP LOCKED`, so
  a dead-letter can wait on a row another writer holds.
- The uncapped client `limit` (Owner decisions).
- A mixed-fleet core actor (Contention proof): the satellite has no claim
  loop, so this needs a core actor or a cited core proof. Live claim-loop
  contention stays enablement-blocked (as #331), and the satellite asserts
  the claimed-row invariant statically instead.
- Re-probe without a restart, as for #336.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided by the lane: ON requires a non-nil audit appender (README, Lane
  gate), as for #336.
- Open: the uncapped `limit`. Core defaults to 100 and applies no upper
  bound, and the ON lane has no relay bound (OFF has 30 s). One request
  runs one UPDATE of up to `limit` rows, so a very large `limit` can
  outlast the 45 s write timeout or the drain budget and strand the key
  `in_progress` with rows already dead-lettered. The satellite adds no cap
  (ADR-0002 forbids a second copy of core behavior; the lane host holds
  none by design, `api/admin_mutation_lane.go:28-30`). A cap, if wanted,
  belongs upstream in core.
- Open: repeated operator notes on the same rows grow failure_details
  superexponentially (each fold re-embeds the whole prior details with its
  escapes doubled; measured 213 bytes after the first nesting, 53 kB after
  the eighth, 54000 past ~268 MB), stranding the key with a 500. Bulk
  contention phases therefore carry no note. A bound, if wanted, belongs
  upstream in core.
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.
- SIGKILL/OOM between claim and finalize strands keyed keys `in_progress`
  forever (ledger rows never expire) — recorded, not mitigated.

## Unverified

- Contention against a live projector and reducer claim loop, against
  replay over the same rows, and a mixed-fleet core actor.
- Request time at large `limit` values against the 45 s write timeout and
  the drain budget.
- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never expire,
  eshu-hq/eshu#11765).
- PostgreSQL versions other than 18.6; the cold corebootstrap cost on the
  CI runner for a second scratch database (local warm run 1.7 s).
