# #334 skip

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/skip` |
| Census row | #334 (`census:284`) |
| Leaf issue | eshu-hq/eshu-api#334 |
| Wave | 5, the D7 four (eshu-hq/eshu#11759 closed by PR eshu-hq/eshu#11783) |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `ff8dd3c7b7a7` (the consumed parent; `skipGrants`, `go/internal/core/admin/mutation/skip.go:50-81`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:16-28`) |
| Consumed pin | coreserve v0.4.1 (`go.mod:8`), parent eshu-hq/eshu `ff8dd3c7b7a7` (`go.mod:35`) |

Status: lane merged dark (eshu-hq/eshu-api#334; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.4.1: the registry lists ten operations, #336, #320,
#331, #330, #328, #327, #318, #323, #334 and #329 (`AdminMutationSkip` at
index 8), so this operation shipped in v0.4.0, not the planned v0.5.0.
Every `go/internal/core/admin/mutation/` citation is at the manifest pin;
every other core citation is a source read at the core pin. Common rules,
the common harness and the common lane proof are in
[README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in `d7Routes`
  (`api/d7.go:39-49`), registered inside `RequireAuth` with its slash twin
  (`api/router.go:85-88`), and forwards to core after the all-scopes
  authorizer (`api/d7.go:126-149`). The contract is
  `contracts/d7-admin-four.md:134-138` and
  `contracts/d7-admin-four.md:159-162`.
- Flag on and configured: the route runs core's own handler
  (`coreserve.MountAdminSkip`, behind core's shared-principal guard) in
  this process; see Lane. Flag on and unconfigured answers the local 503.
- Core dead-letters one repository's pending, retrying or failed
  `fact_work_items` rows (up to 100, on every generation of the scope) and
  leaves claimed, succeeded and already dead-lettered work alone. An unknown
  selector skips nothing and answers a zero count.
- The key is optional (README, Owner decisions 5): core takes the
  `Idempotency-Key` header, claims it on the shared ledger and writes allow
  and deny audit events. The satellite's pinned coreserve carries it.

## Core handler and store

- Handler: `go/internal/query/admin/facts.go:189-258` (skip), selector
  pre-claim resolve `go/internal/query/admin/facts.go:260-280`.
- Store: `go/internal/query/admin/store/postgres.go:122-209`; selector
  resolver `go/internal/query/admin/store/scope_selector.go:18-58`.
- Admission pin: `go/internal/query/admin/skip_admission.go:61-81` at the
  manifest pin, implemented on the replay pattern.
- Guarded mount: exported `coreserve.MountAdminSkip`
  (`go/coreserve/mutation.go:268-278`).

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` (row
`coreserve.AdminMutationSkip`) and never copied into satellite code.
Basis: core's committed live least-privilege test
`TestSkipLeastPrivilegeLive`
(`go/internal/core/admin/mutation/skip_live_test.go`: trigger accounting,
sufficiency in three plan modes, per-unit necessity, denials). The satellite
measured sufficiency of exactly these rows through the lane (Lane, Proof)
and the probe's refusal of one missing unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `ingestion_scopes` | SELECT | `active_generation_id`, `scope_id`, `source_key` | selector resolve by scope id or source key, and the join in the selection |
| `scope_generations` | SELECT | `generation_id`, `ingested_at`, `scope_id` | the active-generation read the keyed resolve runs (keyless skips read no generation row) |
| `fact_work_items` | SELECT | `attempt_count`, `container_image_identity_v2_required`, `container_image_identity_v3_required`, `created_at`, `domain`, `failure_class`, `failure_details`, `failure_message`, `generation_id`, `lease_owner`, `replay_attempt_baseline`, `scope_id`, `stage`, `status`, `updated_at`, `visible_at`, `work_item_id` | candidate select, `FOR NO KEY UPDATE`, and RETURNING |
| `fact_work_items` | UPDATE | `claim_until`, `container_image_identity_v2_authorized_status`, `container_image_identity_v3_authorized_status`, `failure_class`, `failure_details`, `failure_message`, `lease_owner`, `status`, `updated_at`, `visible_at` | the dead-letter UPDATE and its lock |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Eight rows, 46 columns plus schema USAGE. The three
`admin_replay_requests` rows are the ledger shared with replay, reopen and
every other keyed D7 operation: a key one operation used answers 409 on
another. Audit events add INSERT on `governance_audit_events` through the
separate audit role (README, Role and grant discipline).

## Transaction and locks

- The selector resolve is one autocommit read with `LIMIT 2` as the
  ambiguity detector. The skip itself is one autocommit statement. The
  ledger claim (keyed only) is one autocommit statement before the update,
  and the finalize one autocommit UPDATE by primary key after it.
- Lock order: the selected step picks up to 100 rows without locking, the
  locked step locks the rows still in their selected state in
  `work_item_id COLLATE "C"` order, and the UPDATE joins only those rows.
  That is the order replay and the claim sweep lock in; a claim, replay or
  admin skip over the same rows no longer deadlocks. The lock is
  `FOR NO KEY UPDATE` without `SKIP LOCKED`, so a skip can wait on a row
  another writer holds.
- The UPDATE rechecks the selected state and eligibility on the locked
  row, so a row another worker claimed after selection is dropped.

## Idempotency and ledger

- The key is optional and header-only. Without an `Idempotency-Key` header
  the request runs as before and claims nothing: a re-run touches only
  rows still pending, retrying or failed, and concurrent duplicates both
  execute. Keyless writes no ledger row (the silent-ledger ban, measured
  in the lane proof).
- Carrier: the `Idempotency-Key` header, one value of 1 to 255 visible
  ASCII bytes after trimming. An invalid header answers 400 with a deny
  event and never falls back to keyless.
- A keyed request first resolves the selector, so an ambiguous selector
  answers 409 with the key unconsumed. Unknown and generation-less
  selectors proceed: they answer 200 with a zero count and complete their
  key, in both lanes.
- A keyed request claims the key on the shared ledger in one autocommit
  statement before the update. A same-key retry answers the recorded count
  and work item ids with `duplicate: true`, a concurrent same-key request
  answers 409 in progress, and a key reused for a different request answers
  409. A failed mutation or finalize leaves the key `in_progress` with no
  expiry.
- After the mutation commits, the ledger finalize (keyed only) and the
  accepted event `skip_accepted` run on the detached finalize context
  bounded at 2 s. A failed finalize answers 500 with no accepted event.
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- Deny events (an invalid or reused key, an ambiguous selector) append
  before any mutation: `skip_refused_invalid_idempotency_key`,
  `skip_idempotency_key_reused`, `skip_refused_ambiguous_scope`.
- After the mutation commits, the ledger finalize (keyed only) and the
  accepted event `skip_accepted` run on the detached finalize context. The
  duplicate answer appends `skip_idempotent_replay`. The ON lane preserves
  them; the actor class is `shared_token`.
- Audit stays non-transactional and a nil appender drops events (README,
  Audit). The ON lane still requires a non-nil appender (README, Lane
  gate): the lane never runs with audit off, which is stricter than core.

## Deadlines and drain

- One autocommit UPDATE over at most 100 rows. Inside the relay bound of
  30 s (`api/dispatch.go:46`) and the write timeout of 45 s
  (`cmd/eshu-api/main.go:156`), unless the row lock waits on another writer.
- No drain-floor raise and no route deadline work: unlike #327/#328/#333
  this lane performs no table lock and no multi-statement drain.
- For keyed requests only, the ledger strand risk applies. SIGTERM no longer
  strands a key: eshu-api drains first (README, Cross-cutting risks). A
  SIGKILL, OOM kill or node loss between claim and finalize still does, a
  forced close cancels a mutation that has not committed, and ledger rows
  never expire.

## Contention proof

Added to the common harness:

- Overlapping selectors across replicas against replay, dead-letter and
  claims over the same rows. A claimed row is never skipped. Zero 40P01.
- A selector matching two scopes answers 409 with the deny event and
  changes nothing, and the key stays unconsumed.
- Keyed: the same key across replicas gives one execution plus replays.
- N distinct correlation ids yield N audit rows.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The deny events and the 409 bodies match core; the allow event and the
  optional-key behavior match core at the consumed pin. Unlike replay,
  there is no superseded-generation fence: a superseded-generation row in
  a failing state is skipped.
- An unknown selector answers 200 with a zero count in both lanes.
- Keyless answers carry no key fields; keyed fresh answers echo the key
  with `duplicate: false`, duplicates answer the recorded outcome with
  `duplicate: true`.

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #331 pattern
(README, Library vehicle; [331-replay.md](331-replay.md), Lane).
Files: `cmd/eshu-api/admin_mut_skip_boot.go` (the wirer, registered from
`init`), its hermetic tests `admin_mut_skip_boot_test.go` and
`admin_mut_skip_guard_test.go`, and the live proof
`admin_mut_skip_live_test.go`, `admin_mut_skip_live_cases_test.go` and
`admin_mut_skip_live_db_test.go`. It reuses the shared two-pass boot
(`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`), probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) and the shared live harness
(`newRetireLiveDB`, `bootRetireLane`) unchanged; no existing file changed.

- Flag `ESHU_API_ADMIN_MUTATION_SKIP_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool, no
  probe, today's forward byte for byte on the route, its slash twin and the
  `/api/v1` alias.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_SKIP_DSN`
  (`ESHU_API_ADMIN_WRITE_SKIP_MAX_CONNS`, default and minimum 2, pool label
  `admin_mutation_skip`) and the shared governance audit pool on
  `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the skip row of
  `AdminMutationOperations` (8 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible and failed are missing pieces (local 503).
- Seams: `wireSkip` is `wireSkipWith(deps, adminMutationManifest,
  coreserve.MountAdminSkip)`. The manifest lookup and the mount are
  arguments, not package variables, so the hermetic tests run in parallel
  and change no package state. A registry miss is the only boot refusal;
  a nil Writer, Audit or Probe seam, a missing pool, a failed probe, a nil
  appender or a mount error is a missing piece.
- The handler is `coreserve.MountAdminSkip` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key. `TestSkipLaneMountKeepsCoreGuard` proves the guard:
  with no shared context, core's guard 503 and zero store contacts; with
  it, the same counting store is reached.
- Statements per request (core's), each autocommit on the writer pool:
  the keyed selector resolve, the ledger claim (`INSERT ... ON CONFLICT
  DO NOTHING`, then a SELECT of the existing row on conflict), one
  select-lock-update dead-letter (select, lock in `work_item_id COLLATE
  "C"` order with `FOR NO KEY UPDATE`, update and RETURNING, with no
  generation fence), and the finalize UPDATE on the detached 2 s context.
  Audit appends go through the audit pool and are never transactional
  with the mutation.

Proof (measured, PostgreSQL from the CI postgres:18-alpine image, scratch
database bootstrapped by corebootstrap at `ff8dd3c7b7a7`):
`TestAdminMutationSkipLive` in the live-postgres CI job, roles built only
from `Grant.Statement`, schema USAGE revoked from PUBLIC. In
`force_generic_plan`, `force_custom_plan` and `auto` (asserted with
`current_setting`):

- Keyless skip by scope id: 200, `count` 5 (failed, pending and retrying
  rows on the active generation plus a failed row on the superseded
  generation), no key fields, no ledger row. Re-run: 200 `count` 0.
  Skipped rows are `dead_letter`; claimed, succeeded and already
  dead-lettered rows unchanged. Skip by source key resolves the same.
- Keyed fresh: 200 `count` 5, `duplicate` false, key echoed, ledger
  `completed`. Same key and body on the route and on `/api/v1`: 200
  `duplicate` true, still one skip. Same key with another note: 409.
  Blank, spaced and repeated headers: 400 each. Wrong shared key: host
  401. Slash twin: library mux 404.
- Unknown selector keyless and keyed, generation-less keyed: 200 `count`
  0; the keyed ones complete their key. Ambiguous keyed: 409 with the key
  unconsumed (no ledger row); ambiguous keyless: 409.
- Audit deltas, actor class `shared_token`: `skip_accepted` 7,
  `skip_idempotent_replay` 2, and 1 `skip_idempotency_key_reused`, 3
  `skip_refused_invalid_idempotency_key`, 2
  `skip_refused_ambiguous_scope`; the 401 and 404 append nothing.
- Metrics on `GET /metrics` per boot:
  `eshu_api_admin_mutation_lane_total{operation="skip"}` ok 9 and rejected
  7, `eshu_api_db_pool_max_open_connections{pool="admin_mutation_skip"}` 2.
- Denied as 42501 (positive control passes): the writer on `payload` and
  `admission_wait_attempts` reads, `SELECT *`, UPDATE of `domain`, DELETE
  on `fact_work_items` and `admin_replay_requests`, `payload` on
  `ingestion_scopes`, UPDATE and status reads on `scope_generations`, and
  any `governance_audit_events` access; the audit role on `fact_work_items`
  and `admin_replay_requests`.
- Fail closed (local 503, row unchanged, no ledger row, no audit row): one
  UPDATE unit revoked (`schema probe for the skip writer role:
  incompatible (privilege_missing=1)`), a superuser writer login
  (`failed (reason=connect_superuser)`), an audit role without the probe
  rows, either DSN absent; one login for both pools refuses the boot.
- Grant revoked after boot (the probe cannot see it): 500 naming the skip
  failure with no role name or password in the body. Work-item select and
  update revokes each leave the row failed. In both, the key stays
  `in_progress`, a retry answers 409, no audit row is written, the lane
  counter records `failed` 1, and the boot log carries a
  `postgres.store.error` line with SQLSTATE 42501.
- OFF with both DSNs set: forwarded to core, no pool, no row or ledger
  change.
- Two replicas, writer and audit pools of 4, four clients each with
  distinct correlation ids, one scope, 205 rows: counts sum to 205 over the
  requests, 0 failures, 0 deadlocks, every row dead-lettered exactly once,
  the claimed row never skipped, one accepted audit row per 200. One key
  posted 8 times across both replicas over 25 rows: one fresh 200 and
  seven in-progress 409 or duplicate 200s (the test also accepts completed
  duplicates), 25 rows dead-lettered.
- Mutation checks: mounting without the audit appender fails the audit
  delta; dropping the writer probe call fails the writer-incompatible
  hermetic case.

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` and `lock_timeout` set at provisioning:
  the pool sets neither, and the requeue lock has no `SKIP LOCKED`, so a
  skip can wait on a row another writer holds.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided by the lane: ON requires a non-nil audit appender (README, Lane
  gate), as for #331.
- Decided, not open: the optional key (README, Owner decisions 5). A
  keyed skip resolves the selector before the claim, so an ambiguous
  selector leaves the key unconsumed; a keyless skip writes no ledger row.
- Moot: whether the lane is enabled before the keyed behavior and the
  allow event exist. The guarded mount and the keyed behavior both ship in
  the consumed coreserve v0.4.1.
- Open: primary `max_connections`, core-api's writer budget and replica
  counts (README, Owner decisions 6).
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- Contention against a live projector and reducer claim loop, against
  replay and dead-letter over the same rows with a mixed-fleet core actor,
  and overlapping-selector contention beyond the two-replica lane proof.
- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never expire).
