# #327 recover-generations

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/recover-generations` |
| Census row | #327 (`census:278`) |
| Leaf issue | eshu-hq/eshu-api#327 |
| Wave | 4, with #328 |
| Core pin | eshu-hq/eshu `9673ef548772`, coreserve v0.5.0 (`go.mod:8`) |
| Lane flag | `ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE`, default OFF |
| Lane status | Merged dark; enablement blockers in the record |

Status: lane design record with a measured manifest and a live
least-privilege proof; authorizes no enablement and no writer credential.
Common rules, the common harness and the common lane proof are in
[README.md](README.md). This record shares its store and transaction with
[328-refinalize.md](328-refinalize.md). Nothing here moves traffic. Merge
is not enablement (`census:685-686`).

## Today

- The route is one of four in `recoveryRoutes` (`api/recovery.go:30-40`),
  registered inside `RequireAuth` with its slash twin
  (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`). The relay is bounded at 30 s
  (`api/dispatch.go:46`).
- Core runs the same one-transaction refinalize as #328, for a named scope
  list or `all_scopes`, with a mandatory reason and key, a ledger row and
  an audit event. The handler and store citations below are re-read at
  the pinned parent `9673ef548772`
  (`go/internal/query/admin/generations.go`, `go/internal/query/admin/skipped.go`,
  `go/internal/query/admin/handler.go:364-371`,
  `go/internal/query/admin/server_failure.go:30-32`,
  `go/internal/query/admin/finalize.go:51-58`); the older source-read
  citations at core `6a415f553821` they replace are kept in git history.

## Core handler and store

- Handler: `go/internal/query/admin/generations.go:56-175` at the pinned
  parent. It validates `all_scopes` against `scope_ids` (combined answers
  400 `all_scopes cannot be combined with scope_ids ...`), then scope
  presence (missing or empty answers 400 `scope_ids is required and must
  name at least one wedged scope, or set all_scopes ...`), then the
  mandatory reason (400 `reason is required and must explain why the
  recovery is safe`, denied audit
  `recover_generations_refused_missing_reason`), then the mandatory key
  (400 `idempotency_key is required to make recovery safe under
  retries`, denied audit
  `recover_generations_refused_missing_idempotency_key`), then the
  all-scopes principal (a scoped token answers 403
  `recover-generations requires an admin (all-scopes) token`, denied
  audit `recover_generations_refused_unauthorized`). Invalid JSON answers
  400 `invalid JSON ...` with no event, like the scope-selection 400s.
- Duplicate handling
  `generations.go:180-210`: a completed key replays the stored outcome
  with `duplicate: true` and the `recover_generations_idempotent_replay`
  audit event; a reused key with a different fingerprint answers 409
  `idempotency_key was already used with a different scope_ids list or
  all_scopes setting` with the denied audit
  `recover_generations_idempotency_key_reused`; an in-progress key
  answers 409 `a recovery for this idempotency_key is already in
  progress` with no event. Fingerprint
  `generations.go:221-227` separates an all-scopes rebuild from a scoped
  one, so a reused key cannot answer a whole-deployment rebuild with a
  two-scope outcome.
- The 200 body carries exactly: `status` (`recovered`), `enqueued`,
  `scope_ids`, `reducer_work_deleted`, `shared_intents_reopened`,
  `readiness_phases_cleared`, `generations_retired`,
  `shared_projection_acceptance_cleared`, `skipped_scopes`,
  `delta_active_scopes`, `reindex_requests_written`, `idempotency_key`,
  `duplicate` (`false`). A rebuild that left scopes out is still
  accepted, under the `_partial` audit reason
  (`recover_generations_accepted_partial`), else
  `recover_generations_accepted`.
- Store: the shared refinalize transaction (see 328-refinalize.md); fence
  `claim_fence.go:13-21`, `claim_fence.go:150-152`. The ledger claim and
  finalize are core's separate autocommit statements outside it
  (`generations.go:104`, `generations.go:134`).
- Mount: `MountAdminRecoverGenerations` (`mutation.go:231-250` in
  coreserve v0.5.0), behind core's shared-principal guard, over the
  recovery port core itself uses. A nil `deps.DB` still mounts the route,
  and a shared principal then gets 503 `recovery handler not
  configured`. `Deps.Audit` must be a literal nil or a working appender:
  a typed-nil pointer panics at request time
  (`mutation.go:18-25` in coreserve v0.5.0). No drain or fence budget knob
  exists (`Deps` has only DB/Audit/Instruments; mount godoc: "no drain or
  fence budget: core's defaults apply").

## Tables and verbs

Measured: the 21-row manifest `recoverGenerationsGrants`, exported as the
`AdminMutationRecoverGenerations` row of `AdminMutationOperations()` with
`Audits:true`, with core live proof
`TestAdminRefinalizeRecoverConsumerLive` (coreserve v0.5.0
`recovery_postgres_test.go:27-113`: recover runs the same rebuild under a
body key, a repeat answers the recorded outcome with `duplicate: true`,
and a key replay completed answers 409 on the shared ledger). Live roles
are built only from `Grant.Statement`, and additionally hold
`AdminMutationSchemaProbeGrants` (schema USAGE with PUBLIC revoked).

| Privilege | Table | Columns |
| --- | --- | --- |
| USAGE | schema `public` | — |
| SELECT | `ingestion_scopes` | `active_generation_id`, `scope_id`, `status` |
| SELECT | `scope_generations` | `generation_id`, `ingested_at`, `is_delta`, `scope_id`, `status` |
| SELECT | `fact_work_items` | `attempt_count`, `claim_until`, `generation_id`, `reopened_at`, `scope_id`, `stage`, `status`, `updated_at`, `visible_at`, `work_item_id` |
| INSERT | `fact_work_items` | `admission_wait_attempts`, `attempt_count`, `claim_until`, `created_at`, `domain`, `failure_class`, `failure_details`, `failure_message`, `generation_id`, `last_attempt_at`, `lease_owner`, `next_attempt_at`, `payload`, `scope_id`, `source_paced_waits`, `stage`, `status`, `updated_at`, `visible_at`, `work_item_id` |
| UPDATE | `fact_work_items` | `admission_wait_attempts`, `claim_until`, `failure_class`, `failure_details`, `failure_message`, `lease_owner`, `reopened_at`, `replay_attempt_baseline`, `source_paced_waits`, `status`, `updated_at`, `visible_at` |
| DELETE | `fact_work_items` | — (table-level) |
| INSERT | `repository_reindex_requests` | `requested_at`, `scope_id` |
| SELECT | `repository_reindex_requests` | `requested_at`, `scope_id` |
| UPDATE | `repository_reindex_requests` | `requested_at` |
| SELECT | `shared_projection_intents` | `completed_at`, `generation_id`, `scope_id` |
| UPDATE | `shared_projection_intents` | `completed_at`, `reopened_at` |
| SELECT | `graph_projection_phase_state` | `generation_id`, `keyspace`, `scope_id` |
| DELETE | `graph_projection_phase_state` | — (table-level) |
| SELECT | `shared_projection_acceptance` | `generation_id`, `scope_id` |
| DELETE | `shared_projection_acceptance` | — (table-level) |
| SELECT | `relationship_generations` | `generation_id`, `scope`, `status` |
| UPDATE | `relationship_generations` | `status` |
| INSERT | `admin_replay_requests` | `created_at`, `idempotency_key`, `request_fingerprint`, `status` |
| SELECT | `admin_replay_requests` | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` |
| UPDATE | `admin_replay_requests` | `completed_at`, `replayed_count`, `status`, `work_item_ids` |

**Re-census at coreserve v0.8.2 (parent `96d23482bb2d`).** One column
moves in the `fact_work_items` rows; the row count does not change. The
re-enqueue keeps `attempt_count`, the projector claim fence
(eshu-hq/eshu#11185): its DO UPDATE reads the existing count into
`replay_attempt_baseline` and no longer resets it to 0. SELECT gains
`attempt_count` and UPDATE loses it (parent
`internal/core/admin/mutation/refinalize.go`). The table above is the
v0.8.2 manifest. Grant SELECT on `fact_work_items.attempt_count` to the
deployed role before rolling the v0.8.2 build, or its boot probe answers
incompatible with `privilege_missing`. The probe does not report the
UPDATE on `attempt_count` that is now surplus. Revoke it only after no
v0.8.1 build runs and rollback to v0.8.1 is ruled out, because v0.8.1
still writes that column.

The first 18 rows are byte-identical to the #328 refinalize manifest (18
rows, `128e2b1:328-refinalize.md` Tables section); rows 19–21 are the
ledger delta. Exactly three DELETE rows name no columns and render
through `Statement` as table GRANTs (pinned
`mutation_test.go:240,294`). The old source-derived 9-table table above
is superseded by these 21 rows; grants are never copied into satellite
code (core data only, `334-skip.md` precedent).

`LOCK TABLE ... IN EXCLUSIVE MODE` needs UPDATE, DELETE, TRUNCATE or
MAINTAIN on `fact_work_items` (README, Role and grant discipline). The
`fact_work_items` DELETE row is also the fence authority — no column
privilege satisfies it. That authority is an owner decision (README,
Owner decisions 4). Audit events add INSERT on `governance_audit_events`
through the separate audit role.

## Transaction and locks

- Identical to #328: one transaction, the lock-free drain, then the
  `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` fence held to commit, 1 s
  per attempt and 30 s cumulative.
- The ledger claim and finalize are separate autocommit statements
  outside that transaction (`generations.go:104`, `generations.go:134`),
  and the accepted/`_partial` audit is appended after finalize, after the
  commit, on the detached 2 s context.
- An `all_scopes` request lengthens the lock hold with the number of
  scopes; the hold time is a proof item below.

## Idempotency and ledger

- Reason and key are mandatory body fields, and `all_scopes` cannot be
  combined with `scope_ids` (`generations.go:76-93`).
- The key is claimed before the refinalize (`generations.go:103-115`).
  The fingerprint separates an all-scopes rebuild from a scoped one, so
  a reused key cannot answer a whole-deployment rebuild with a two-scope
  outcome (`generations.go:212-227`).
- A failed refinalize leaves the key `in_progress` so a retry answers 409
  (`generations.go:121-128`). A failed finalize does the same
  (`generations.go:134-140`). A completed key replays the stored outcome
  with `duplicate: true` (`generations.go:198-209`). Ledger rows never
  expire (`finalize.go:27-35`).
- The handler claims the body key on the `admin_replay_requests` ledger
  it shares with replay, reopen, and every keyed backfill, dead-letter,
  skip and reindex request: a key one of them completed answers 409 on
  this route (coreserve `doc.go` at v0.5.0; proven for the replay
  direction by `TestAdminRefinalizeRecoverConsumerLive` and again over
  the satellite lane in the live proof below).

## Audit ordering

- Denials before the claim: missing reason, missing key, unauthorized
  (`generations.go:84-101`). Bad scope-selection input answers 400 with
  no event (`generations.go:76-83`).
- `recover_generations_accepted`, or the `_partial` reason when scopes
  were skipped, is appended after the ledger finalize, after the commit,
  on the detached finalize context (`generations.go:130-150`). A failed
  finalize answers 500 with no accepted event.
- Audit is not transactional with the rebuild and a nil appender drops
  events (README, Audit). The satellite therefore requires the audit
  appender at boot (Lane gate: an auditing operation left unconfigured
  without one answers the local 503); it never serves ON with a nil
  appender the way the no-audit #328 lane does.

## Deadlines and drain

DEFERRED by design (arbiter ruling 2026-12-01): the three verified numbers
do not compose. Core's reducer drain waits up to 5 minutes per attempt,
repeated on fence retry, so the worst case exceeds 5 minutes; the OFF
relay cuts at 30 s (`api/dispatch.go:46`); the server write timeout is
45 s (`cmd/eshu-api/main.go:140`) and bounds the response write only — it
is not a handler deadline and does not by itself cancel the request
context. The lane host deliberately holds no deadline
(`api/admin_mutation_lane.go:28-30`) and no leaf adds one.

Therefore the dark build adds no `TimeoutHandler`, no context wrapper, no
write-deadline extension, and no change to `serverWriteTimeout`, the
`minDrainBudget` 57 s floor, or chart grace: ON behavior is exactly core's
handler under the existing server bounds. Differential parity is claimed
only for requests completing within the OFF 30 s bound — beyond it OFF
answers the satellite timeout 503 while ON keeps running until core
finishes, the client disconnects, `WriteTimeout` truncates the write, or
shutdown force-close cancels at the drain budget (default 60 s), rolling
the one transaction back. Flipping the flag ON in any deployed environment
is prohibited until the owner decisions 3–4 below are answered. A
satellite deadline at or below 45 s would make legitimate multi-minute
drains always fail ON and strand their keys; raising global timeouts past
the worst-case drain+fence budget changes every route's blast radius.
Neither may be picked by an implementer. No new env var for a deadline,
drain, or fence budget exists: core exposes no such knob, and inventing
one is a NO-GO.

#327-specific: a force-close (or SIGKILL/OOM/node loss) between ledger
claim and finalize leaves the key `in_progress` forever (rows never
expire); SIGTERM is covered by the drain (README, Cross-cutting risks),
the residue is not.

## Lane

- Wirer: `cmd/eshu-api/admin_mut_recover_generations_boot.go` registers
  `wireRecoverGenerations` for `api.AdminMutationRecoverGenerations`;
  the `wireRecoverGenerationsWith` seam mirrors `wireSkipWith`
  (`admin_mut_skip_boot.go:48-78`) because this operation audits: the
  missing-piece set is exactly nil Writer or Audit or Probe seam, absent
  writer pool, absent audit pool, nil audit appender, failed writer or
  audit probe, or mount error. Registry miss
  (`adminMutationManifest(coreserve.AdminMutationRecoverGenerations)`
  → false) is the only boot refusal.
- Flag `ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE`, read once
  at boot, default OFF. OFF is byte-for-byte today's write-through on
  the route, its slash twin, and the `/api/v1` alias, including the 30 s
  relay bound and its permanent 503 `backend_unavailable` on timeout.
  ON-unconfigured is the local 503 `unconfigured`, never a forward;
  ON-configured makes zero core calls.
- Writer pool `ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN`, ceiling
  `ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_MAX_CONNS` (default/min 2,
  `internal/adminwrite/budget.go:11-13`), label
  `admin_mutation_recover_generations`, primary-pinned through the
  existing `adminwrite` connector plus `coreserve.NewBoundedConnector`.
  The audit pool (`ESHU_API_ADMIN_WRITE_AUDIT_DSN`) is required, on a
  separate login, exactly as for every auditing lane. Key handling is the
  body's mandatory `idempotency_key` (NOT the D7 optional
  `Idempotency-Key` header); the satellite adds no dedup, single-flight,
  cap, retry, timeout, or serialization — convergence and the ledger are
  core's, as for #328.
- The lane host's `RequireAuth` gate is unchanged: no shared context
  answers the lane 503, a non-shared credential the host 401/403, before
  the body is read. Core's `RequireSharedPrincipal` guard stays in the
  mount.

## Lane proof

Hermetic (`admin_mut_recover_generations_boot_test.go`,
`admin_mut_recover_generations_guard_test.go`, mirroring the sibling
names with #327's audit+ledger deltas):
`TestRecoverGenerationsLaneOffForwardsByteForByte` (route, slash twin,
`/api/v1`; both DSNs set but flag off → forwarded, no pool use),
`TestRecoverGenerationsLaneOnServesCoreHandlerLocally` (zero core calls;
validation answers pinned: invalid JSON, missing key, missing reason,
`all_scopes` with `scope_ids`, empty/missing/null/mistyped scope lists →
400; full valid body → core's claim-failure 500 on the unreachable pool),
`TestRecoverGenerationsLaneOnInjectsSharedPrincipal` (writer pool +
audit appender + instruments),
`TestRecoverGenerationsLaneOnUnconfigured` (writer DSN absent; audit DSN
absent; no audit appender; writer probe incompatible/unknown/failed;
audit probe incompatible; mount error — each → local 503, never
forward),
`TestRecoverGenerationsLaneCrossWiredMountFails` (the refinalize mount
leaves the route unanswered 404 — the sensitivity mutation's committed
form),
`TestRecoverGenerationsLaneRegistryMissRefusesBoot`,
`TestRecoverGenerationsLaneOperationNamesAgree` (api = adminwrite =
coreserve = `recover_generations`; row is POST
`/api/v0/admin/recover-generations`, audits true, 21 grant rows, exactly
the three fence DELETE tables, each table-level with no columns),
`TestRecoverGenerationsLaneRollback` (ON→OFF byte-for-byte),
`TestRecoverGenerationsLaneBinaryProbeFailsClosed` (real `build()`,
unreachable writer and audit),
`TestRecoverGenerationsLaneWirerDirectSeams` (audit seam consulted, nil
instruments still mounts, probe runs against the manifest),
`TestRecoverGenerationsLaneMountKeepsCoreGuard` (no shared context →
core's guard 503 with zero store contacts; wrong key → host 401).

Live (`TestAdminMutationRecoverGenerationsLive`, PostgreSQL 18.7 at the
pinned parent migration level, roles from `Grant.Statement` only,
schema USAGE with PUBLIC revoked): sufficiency in `force_generic_plan`,
`force_custom_plan`, and `auto`; first run 200 with core's exact body
(`status:recovered`, `duplicate:false`, `enqueued` 1, `scope_ids`,
`reducer_work_deleted` 1, `shared_intents_reopened` 2,
`readiness_phases_cleared` 2, `generations_retired` 0,
`shared_projection_acceptance_cleared` 2, unknown `skipped_scopes`
total 1, `delta_active_scopes` total 0, `reindex_requests_written`
count 0, `idempotency_key`) and the `_partial` audit reason, with the
matching end state (succeeded reducer row deleted, failed row untouched,
one pending projector row, intents reopened, acceptance and phase rows
cleared, ledger row `completed`, one accepted audit event with actor
class `shared_token`); same-key repeat 200 `duplicate:true` with the
recorded outcome and no rebuild (skipped counter unmoved); scoped key
reused for `all_scopes` → 409; replay-completed key → 409 on
recover-generations (shared ledger); missing key / missing reason →
400 with their refused audit events; bad scope-selection → 400 with no
event; unknown-only 200 with `enqueued` 0 and skipped total 1 with the
`_partial` reason; wrong key → host 401; slash twin → library 404;
audit delta per mode exactly `recover_generations_accepted_partial` 2,
`recover_generations_idempotent_replay` 1,
`recover_generations_idempotency_key_reused` 2,
`recover_generations_refused_missing_reason` 1,
`recover_generations_refused_missing_idempotency_key` 1,
`replay_accepted` 1; lane metrics on `GET /metrics`
(`eshu_api_admin_mutation_lane_total{operation="recover_generations"}`
ok 3 / rejected 11 / failed 0 per serves mode — the slash-twin 404 never
enters the lane and files no series; pool gauge
`admin_mutation_recover_generations` 2; core
`eshu_dp_recovery_scopes_skipped_total` 2, one per rebuild, none on the
duplicate); denial matrix as 42501 with a positive control and every
denied column confirmed in `information_schema` first (DELETE and
UPDATE on `ingestion_scopes`, SELECT of the ungranted `source_key`,
SELECT `payload` on `fact_work_items`, DELETE and ungranted UPDATE on
`shared_projection_intents`, SELECT of the ledger `created_at` /
`completed_at` outside the manifest's SELECT set, any
`governance_audit_events` access as the writer, any access outside the
21 rows; the audit role denied every non-audit read); fail-closed set
(fence DELETE unit removed → probe `incompatible`; audit role without
probe rows → audit `incompatible`; superuser writer login refused;
writer/audit DSN absent; one login shared by writer+audit pools refuses
the boot) → local 503 with rows unchanged and the piece in the log;
grant-revoked-after-boot in three legs (fence DELETE → exact 500
`recover-generations failed` with the key `in_progress` and retry 409,
no rebuild, no audit; ledger-finalize UPDATE → exact 500
`recover-generations applied but recording its idempotency outcome
failed` with the key `in_progress` and retry 409, the rebuild applied
(succeeded row deleted, one pending projector); claim INSERT → exact
500 `recover-generations idempotency claim failed` with no ledger row
and retry answering the same 500) — each with SQLSTATE 42501 only in
logs, no role/password/SQL in the body, transaction rolled back where
the rebuild did not commit; fence contention (held `LOCK TABLE` →
409 `blocked/claim_fence_busy` after the ~30 s cumulative budget, nothing
rebuilt, key `in_progress`, no audit; same key 409 after the release, a
new key 200); two replicas overlapping one scope with distinct keys plus
a live claim loop: 6 ok + 0 fence-busy in 50 ms, 0 deadlocks, claim
heartbeats sustained before/during/after; cross-op burst
(recover+reopen+replay on separate scopes with the claim loop):
200/200/200, 0 deadlocks; `all_scopes` over the shared scratch
database rebuilt every recoverable scope present (enqueued 16, both
seeded scopes' succeeded rows deleted, ledger `completed`, exactly one
`recover_generations_accepted` event, skipped counter unmoved); OFF
rollback byte-for-byte with no ledger row. The >45 s drain answer ON vs
the 30 s OFF cut is explicitly scoped out in Unverified below: it was
not measured with a real listener.

## Contention proof

- A `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` hold answers 409
  `blocked/claim_fence_busy` after the cumulative fence budget
  (measured 30 s on PostgreSQL 18.7), with the key stranded
  `in_progress` (the claim committed before the fence wait) and no
  audit row; a new key rebuilds 200 once the hold releases.
- Two replicas overlapping on one scope with distinct keys serialize on
  the table fence: every answer is 200 or the fence 409 (measured 6 ok +
  0 fence-busy in 50 ms), later runs converge, and a live claim loop
  updating a claimed row throughout measures claim throughput before,
  during, and after with zero `deadlocks` delta.
- Recover vs reopen vs replay on separate scopes in one burst plus the
  live claim loop: 200/200/200 with zero `deadlocks` delta (satellite
  leg; the core-version actor leg rests on core's committed proof, as
  #328 records for its leg).
- A live reducer lease held through the run trips the drain path, not a
  deadlock (drive the claim loop on an expired lease as #328 records;
  the full ~5-minute live-lease drain abort rests on core's proof and is
  named as such — do not burn a live 5-minute wait in CI without the
  coordinator's explicit go-ahead).
- An `all_scopes` request lengthens the lock hold with the number of
  scopes (measured 19 ms wall over the shared scratch database for 16
  enqueued scopes); fleet-wide claim stalls while the fence is held are
  a recorded risk (README).

## Blocked on

- An owner-approved writer role, including table-level DELETE on
  `fact_work_items`, `graph_projection_phase_state`, and
  `shared_projection_acceptance` plus the `LOCK TABLE` authority.
- The route-level deadline design (Owner decisions 3–4): the lane stays
  dark in every environment until they are answered.
- Enabling before P5 is green (Owner decision 5) and the primary
  connection budget (Owner decision 6).

## Owner decisions

Record the answers here. The flag stays OFF in every environment until
decisions 3–4 are answered.

1. "Approve a per-operation PostgreSQL writer credential for
recover-generations in the internet-facing eshu-api pod, connected as a
non-superuser primary role holding exactly the 21-row coreserve v0.5.0
recover-generations manifest plus schema-probe rows, provisioned by
secretKeyRef with `target_session_attrs=read-write` and a role-level
`statement_timeout` you name (or explicitly none)? Mechanism: N login
roles, or one NOINHERIT login with per-pool SET ROLE?" (README Owner
decisions 1.)
2. "Approve granting, from the API tier, table-level DELETE on
`fact_work_items`, `graph_projection_phase_state`, and
`shared_projection_acceptance`, where the `fact_work_items` DELETE also
authorizes `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` — knowing that
while the fence is held every `fact_work_items` writer cluster-wide
stalls, and that the role can DELETE any row of those three tables?"
(README Owner decisions 4.)
3. "Choose the ON-lane route deadline for POST
/api/v0/admin/recover-generations, given core's reducer drain is up to 5
minutes per attempt (repeated on fence retry), today's OFF relay cuts at
30 s with a satellite 503 backend_unavailable, and the server
WriteTimeout is 45 s: (A) no satellite deadline — accept 45 s write
truncation / 60 s drain force-close with rollback as the effective bound,
with #327 key-stranding on kill-between-claim-and-finalize; (B) a
satellite per-route deadline at or below 45 s (name the value) — accept
that drains needing longer always fail ON; (C) raise WriteTimeout and
the 57 s drain floor (and chart termination grace) above the worst-case
drain+fence budget (name the values); (D) per-route write-deadline
extension via ResponseController plus a matching drain-floor raise (name
both values). Ingress/proxy timeouts in front of eshu-api are currently
unverified — confirm them as part of this answer."
4. "Confirm the drain-abort and final answer mapping stays core's
current `generations.go` answers (denials before claim, `_partial`
reason, 409/500 shapes) with no satellite-only status mapping — or name
the replacement core must grow first (the mount exposes no error
seam)."
5. "Approve admitting whole-deployment rebuilds ON on first enablement
(`all_scopes`), or refuse them — knowing the fingerprint already
separates the two outcomes?"
6. "Approve enabling this P6 lane before P5 is green, per environment,
ops-qa first — or keep it dark until P5? And confirm the primary
connection budget admits this lane's writer pool (default 2 per
replica) plus audit pools at planned replica counts, summed on the
primary line (README Owner decisions 2, 6)."

## Unverified

- Whether the 45 s write timeout cancels an in-flight recovery context
  mid-drain in the real binary; ingress/proxy POST timeouts and retry
  behavior (named in Owner decision 3); the >45 s drain answer ON (real
  listener) vs the 30 s OFF cut. `httptest.ResponseRecorder` cannot
  observe `WriteTimeout`, so no recorder-based test claims the 45 s
  behavior.
- The live-lease full-duration drain abort and the mixed-fleet
  (core-version actor) leg, which rest on core's committed proof plus
  the pinned consumer test, not on a new satellite run, until a future
  run executes them; trigger-inventory drift since core's proof is
  re-checked only by the live run that just executed at the pinned
  parent.
- PostgreSQL server version at the deployment (MAINTAIN-vs-DELETE fence
  authority wording, README `261-267`), primary `max_connections`
  headroom, and replica counts.
- #328's merge order: `128e2b1` was read from the local
  `drive/328-admin-refinalize` branch; if `origin/main` moves before the
  #327 branch lands, the implementer rebases, unions the shared doc
  lists, and re-runs the census + manifest-agreement tests on the new
  base — this ruling's D1 facts must be re-measured if the coreserve pin
  changes.
...[truncated 13588 chars]
