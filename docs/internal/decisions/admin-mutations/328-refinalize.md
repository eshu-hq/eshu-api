# #328 refinalize

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/refinalize` |
| Census row | #328 (`census:279`) |
| Leaf issue | eshu-hq/eshu-api#328 |
| Wave | 4, with #327 |
| Core pin | eshu-hq/eshu `9673ef548772`, coreserve v0.5.0 (`go.mod:8`) |
| Lane flag | `ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE`, default OFF |
| Lane status | Merged dark; enablement blockers in the record |

Status: lane design record with a measured manifest and a live
least-privilege proof; authorizes no enablement and no writer credential.
Common rules, the common harness and the common lane proof are in
[README.md](README.md). This record shares its store and transaction with
[327-recover-generations.md](327-recover-generations.md). Nothing here moves
traffic. Merge is not enablement (`census:685-686`).

## Today

- The route is one of four in `recoveryRoutes` (`api/recovery.go:29-40`),
  registered inside `RequireAuth` with its slash twin
  (`api/router.go:89-92`), and forwards to core after the all-scopes
  authorizer (`api/recovery.go:93-105`). The relay is bounded at 30 s
  (`api/dispatch.go:46`).
- Core re-enqueues projector work for the named scope ids, clears dedup
  state, and returns the reset counts
  (`go/internal/query/admin/handler.go:321-362` at the pinned parent).
- No key, no ledger, no governance audit and no in-handler admin gate. The
  asymmetry with recover-generations is intentional and is kept
  (`census:576`).

## Core handler and store

- Handler: `go/internal/query/admin/handler.go:321-371` at the pinned
  parent. It validates `scope_ids` (missing or empty answers 400
  `scope_ids is required and must not be empty`), answers 503
  `recovery handler not configured` when the recovery handler is absent,
  answers 409 `blocked/claim_fence_busy` when the fence is busy
  (`handler.go:364-367`), and everything else — including a reducer-drain
  abort — falls to the generic failure (`writeMutationFailure`):
  500 `refinalize failed`, 499 only on client cancel
  (`server_failure.go:21`, `writeMutationFailure`).
- The 200 body carries exactly: `status` (`accepted`), `enqueued`,
  `scope_ids`, `reducer_work_deleted`, `shared_intents_reopened`,
  `readiness_phases_cleared`, `generations_retired`,
  `shared_projection_acceptance_cleared`, `skipped_scopes`,
  `delta_active_scopes`, `reindex_requests_written`.
- Store: one transaction in
  `go/internal/storage/postgres/recovery.go:356-415`, retried by
  `go/internal/storage/postgres/rebuild/reset/retry.go:24-89` only on a
  fence lock timeout. The drain option is
  `go/internal/storage/postgres/recovery.go:71-77`.
- Shared handler path for #327:
  `go/internal/query/admin/generations.go:46-175`.
- Mount: `MountAdminRefinalize` (`mutation.go:215-230` in coreserve
  v0.5.0), behind core's shared-principal guard, over the recovery port
  core itself uses. `Deps.Audit` is ignored by the mount
  (`refinalize.go:22-24` at the parent; `mutation.go:25,218-219` in
  coreserve v0.5.0): the handler appends no audit event. No drain or fence
  budget knob exists (`Deps` has only DB/Audit/Instruments; mount godoc:
  "no drain or fence budget: core's defaults apply").

## Tables and verbs

Measured: the 18-row manifest `refinalizeGrants`
(`internal/core/admin/mutation/refinalize.go:56-128` at the pinned
parent), exported as the `AdminMutationRefinalize` row of
`AdminMutationOperations()` with `Audits:false`
(`internal/core/admin/mutation/operation.go:46` at the parent), with core
live proof `TestRefinalizeLeastPrivilegeLive`. Live roles are built only
from `Grant.Statement`, and additionally hold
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

`LOCK TABLE ... IN EXCLUSIVE MODE` needs UPDATE, DELETE, TRUNCATE or
MAINTAIN on `fact_work_items` (README, Role and grant discipline). The
`fact_work_items` DELETE row is also the fence authority — no column
privilege satisfies it (parent `refinalize.go:52-55`). That authority is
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
  operations. The wirer never consults the audit seam: with
  `ESHU_API_ADMIN_WRITE_AUDIT_DSN` absent and only the refinalize flag ON,
  the lane still wires and serves.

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
drains always fail ON; raising global timeouts past the worst-case
drain+fence budget changes every route's blast radius. Neither may be
picked by an implementer. No new env var for a deadline, drain, or fence
budget exists: core exposes no such knob, and inventing one is a NO-GO.

## Lane

- Wirer: `cmd/eshu-api/admin_mut_refinalize_boot.go` registers
  `wireRefinalize` for `api.AdminMutationRefinalize`; the
  `wireRefinalizeWith` seam mirrors the newest sibling
  (`admin_mut_backfill_boot.go:32-48`) except the no-audit divergence:
  the missing-piece set is exactly nil Writer or Probe seam, absent
  writer pool, failed writer probe, or mount error. Registry miss
  (`adminMutationManifest(coreserve.AdminMutationRefinalize)` → false)
  is the only boot refusal.
- Flag `ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE`, read once at boot,
  default OFF. OFF is byte-for-byte today's write-through on the route,
  its slash twin, and the `/api/v1` alias, including the 30 s relay bound
  and its permanent 503 `backend_unavailable` on timeout. ON without a
  configured writer pool is the local 503 `unconfigured`, never a
  forward.
- Writer pool `ESHU_API_ADMIN_WRITE_REFINALIZE_DSN`, ceiling
  `ESHU_API_ADMIN_WRITE_REFINALIZE_MAX_CONNS` (default/min 2,
  `internal/adminwrite/budget.go:11-13`), label `admin_mutation_refinalize`,
  primary-pinned through the existing `adminwrite` connector plus
  `coreserve.NewBoundedConnector`. No key handling, no ledger access, no
  satellite dedup/single-flight/cap/retry/serialization; convergence
  relies on core's one-transaction `ON CONFLICT DO UPDATE` semantics.
- The lane host's `RequireAuth` gate is unchanged: no shared context
  answers the lane 503, a non-shared credential the host 401/403, before
  the body is read.

## Lane proof

Hermetic (`admin_mut_refinalize_boot_test.go`,
`admin_mut_refinalize_guard_test.go`, mirroring the sibling names):
`TestRefinalizeLaneOffForwardsByteForByte` (route, slash twin, `/api/v1`;
DSN set but flag off → forwarded, no pool use),
`TestRefinalizeLaneOnServesCoreHandlerLocally` (zero core calls; audit
DSN absent — the D3 case),
`TestRefinalizeLaneOnServesWithoutAuditDSN` (an audit DSN set changes
nothing),
`TestRefinalizeLaneOnInjectsSharedPrincipal` (writer pool + instruments,
Audit nil),
`TestRefinalizeLaneOnUnconfigured` (each missing piece → local 503, never
forward),
`TestRefinalizeLaneCrossWiredMountFails` (another op's mount leaves the
route unanswered),
`TestRefinalizeLaneRegistryMissRefusesBoot`,
`TestRefinalizeLaneOperationNamesAgree` (api = adminwrite = coreserve =
`refinalize`; row is POST `/api/v0/admin/refinalize`, audits false, 18
grant rows),
`TestRefinalizeLaneRollback` (ON→OFF byte-for-byte),
`TestRefinalizeLaneBinaryProbeFailsClosed` (real `build()`, unreachable
writer, no audit DSN),
`TestRefinalizeLaneWirerDirectSeams` (audit seam never consulted, nil
instruments still mounts, probe runs against the manifest),
`TestRefinalizeLaneMountKeepsCoreGuard` (no shared context → core's guard
503 with zero store contacts).

Live (`TestAdminMutationRefinalizeLive`, PostgreSQL 18.7 at the pinned
parent migration level, roles from `Grant.Statement` only, schema USAGE
with PUBLIC revoked): sufficiency in `force_generic_plan`,
`force_custom_plan`, and `auto`; first run 200 with core's exact body keys
(`status:accepted`, `enqueued` 1, `scope_ids`, `reducer_work_deleted` 1,
`shared_intents_reopened` 2, `readiness_phases_cleared` 2,
`generations_retired` 0, `shared_projection_acceptance_cleared` 2,
unknown `skipped_scopes` total 1, `delta_active_scopes` total 0,
`reindex_requests_written` count 0) and the matching end state (succeeded
reducer row deleted, failed row untouched, one pending projector row,
intents reopened, acceptance and phase rows cleared); second run 200
convergent (same end state, `enqueued` 1, guarded counters zeroed);
unknown-only 200 with `enqueued` 0 and `skipped_scopes` total 1; empty,
missing, null, mistyped, and malformed bodies → 400; wrong key → host 401;
slash twin → library 404; no governance audit row and no
`admin_replay_requests` row after any ON, fail-closed, revoked, fenced, or
OFF call; denial matrix as 42501 with a positive control (DELETE on
`ingestion_scopes`, UPDATE `active_generation_id`, SELECT `payload` on
`fact_work_items`, SELECT `trigger_kind` on `scope_generations`, SELECT
`payload` on `shared_projection_intents`, any `governance_audit_events`
access — each denied column confirmed in `information_schema` first);
fail-closed set (fence DELETE unit removed → probe `incompatible`, one
missing piece → local 503 with rows unchanged; superuser login refused;
writer DSN absent; one login for writer+audit pools refuses the boot);
grant-revoked-after-boot → exact 500 `refinalize failed` with SQLSTATE
42501 only in logs, no role/password/SQL in the body, transaction rolled
back, retry answers the same 500; fence contention per the record below;
lane metrics on `GET /metrics`
(`eshu_api_admin_mutation_lane_total{operation="refinalize"}` ok 3 /
rejected 6 / failed 0 per serves mode — the slash-twin 404 never enters
the lane and files no series; pool gauge `admin_mutation_refinalize` 2;
core `eshu_dp_recovery_scopes_skipped_total` 2). The >45 s drain answer
ON vs the 30 s OFF cut is explicitly scoped out in Unverified below: it
was not measured with a real listener.

## Contention proof

- A `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` hold answers 409
  `blocked/claim_fence_busy` after the cumulative fence budget (measured
  30 s on PostgreSQL 18.7), changes nothing, and the same scope refinalizes
  200 once the hold releases.
- Two replicas overlapping on one scope serialize on the table fence: every
  answer is 200 or the fence 409, at least one wins, later runs converge,
  and a live claim loop updating a claimed row throughout measures claim
  throughput before, during, and after with zero `deadlocks` delta.
- A live reducer lease held through refinalize trips the designed drain,
  not a deadlock: one proof iteration with a continuously renewed claim
  lease answered 500 `refinalize failed` after the ~5-minute drain abort,
  with the transaction rolled back. The contention proof therefore drives
  the claim loop on an expired lease (heartbeat only); the live-lease
  drain path rests on core's proof, as #330 records for its leg.
- Refinalize against reopen/replay/a live claim loop in one burst was not
  run here (zero 40P1 there rests on core's proof, as #330 recorded).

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

1. "Approve a per-operation PostgreSQL writer credential for refinalize in
the internet-facing eshu-api pod, connected as a non-superuser primary role
holding exactly the 18-row coreserve v0.5.0 refinalize manifest plus
schema-probe rows, provisioned by secretKeyRef with
`target_session_attrs=read-write` and a role-level `statement_timeout` you
name (or explicitly none)? Mechanism: N login roles, or one NOINHERIT login
with per-pool SET ROLE?" (README Owner decisions 1.)
2. "Approve granting, from the API tier, table-level DELETE on
`fact_work_items`, `graph_projection_phase_state`, and
`shared_projection_acceptance`, where the `fact_work_items` DELETE also
authorizes `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` — knowing that
while the fence is held every `fact_work_items` writer cluster-wide stalls,
and that the role can DELETE any row of those three tables?" (README Owner
decisions 4.)
3. "Choose the ON-lane route deadline for POST /api/v0/admin/refinalize,
given core's reducer drain is up to 5 minutes per attempt (repeated on
fence retry), today's OFF relay cuts at 30 s with a satellite 503
backend_unavailable, and the server WriteTimeout is 45 s: (A) no satellite
deadline — accept 45 s write truncation / 60 s drain force-close with
rollback as the effective bound; (B) a satellite per-route deadline at or
below 45 s (name the value) — accept that drains needing longer always fail
ON; (C) raise WriteTimeout and the 57 s drain floor (and chart termination
grace) above the worst-case drain+fence budget (name the values); (D)
per-route write-deadline extension via ResponseController plus a matching
drain-floor raise (name both values). Ingress/proxy timeouts in front of
eshu-api are currently unverified — confirm them as part of this answer."
4. "Confirm the drain-abort answer stays core's generic 500
{\"detail\":\"refinalize failed\"} (499 only when the caller cancelled),
with no Retry-After and no new status — or name the replacement
status/body core must grow first (a satellite-only mapping is rejected: the
mount exposes no error seam)."
5. "Approve enabling this P6 lane before P5 is green, per environment,
ops-qa first — or keep it dark until P5?" (README Owner decisions 2.)
6. "Confirm the primary connection budget admits this lane's writer pool
(default 2 per replica) at the planned replica count, summed on the primary
line with the auth and sibling writer pools." (README Owner decisions 6.)

## Unverified

- Whether WriteTimeout or connection close cancels an in-flight refinalize
  context mid-drain in the real binary; ingress/proxy POST timeouts and
  retry behavior; the >45 s drain answer ON (real listener) vs the 30 s
  OFF cut. `httptest.ResponseRecorder` cannot observe `WriteTimeout`, so
  no recorder-based test claims the 45 s behavior.
- Trigger inventory changes since core's proof (the live proof accounts
  for each row at the pinned parent).
- Mixed-fleet behavior against a core-version actor and a true claim loop
  (contention proof cites core's proof for that leg, as #330 recorded).
- No test, build, or live database run backs the shared #327 half of this
  record; #327 gets its own leaf.
