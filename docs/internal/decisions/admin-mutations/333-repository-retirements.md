# #333 repository-retirements

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/repository-retirements` |
| Census row | #333 (`census:283`, `census:586`) |
| Leaf issue | eshu-hq/eshu-api#333 |
| Wave | 6, last |
| Core pin | eshu-hq/eshu `9673ef548772`, coreserve v0.5.0 (`go.mod:8`) |
| Lane flag | `ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE`, default OFF |
| Lane status | Merged dark; enablement blockers in the record |

Status: lane design record with a measured manifest and a live
least-privilege proof; authorizes no enablement and no writer
credential. Core's exported manifest and live least-privilege test
replace the old source-derived manifest table. Common rules, the
common harness and the common lane proof are in
[README.md](README.md). Nothing here moves traffic. Merge is not
enablement (`census:685-686`).

## Today

- The route is registered inside `RequireAuth` with its slash twin
  (`api/native_singles.go:43-44`) and forwards to core after the
  all-scopes authorizer (`api/retirement.go:55-60`). The relay is
  bounded at 30 s (`api/dispatch.go:46`).
- Core retires 1 to 25 repositories per request through a resumable
  sequence that is not one transaction: mark a tombstone, fence the
  repositories, purge each repository in its own transaction. Reason
  and key are mandatory. The answer is 202 with one outcome per
  repository, and designed purge exits answer as `blocked` outcomes,
  not errors
  (`go/internal/query/admin/retirement/handler.go:98-194`,
  `go/internal/query/admin/retirement/handler.go:288-313` at the
  pinned parent).
- Graph retraction is deferred; the keys are captured in PostgreSQL
  (`census:580`).

## Core handler and store

- Handler: `go/internal/query/admin/retirement/handler.go:114-171`
  at the pinned parent; the selector resolve is
  `handler.go:205-224`. The request body carries `repositories`
  (1–25 selectors), `reason`, and `idempotency_key`, all mandatory
  (`handler.go:100-138`). Resolution is all-or-nothing before any
  write; a cancel after a committed step answers 499 with that step
  durable and the same key resumes
  (`handler.go:166-171`).
- Mark: `go/internal/storage/postgres/repository_retirements.go:144-151`.
  Fence: `repository_retirements_fence_attempt.go:20-102` with SQL in
  `repository_retirements_fence_sql.go:14-110`. Purge:
  `repository_retirements_purge.go:184-322` with SQL in
  `repository_retirements_purge_sql.go:13-184`.
- Mount: `MountAdminRepositoryRetirements`
  (`mutation.go:312-334` in coreserve v0.5.0), behind core's
  shared-principal guard, over the writer pool DB including the
  catalog matcher `query.NewContentReader(deps.DB)` — the matcher
  handle is the writer pool DB; the satellite constructs no matcher,
  fencer, or purger. `Deps.Audit` receives per-repository
  `admin_retirement_action` events. No fence or purge budget knob
  exists: the mount godoc says "no fence or purge budget: core's
  defaults apply".
- Exactly ONE route is owned: `POST
  /api/v0/admin/repository-retirements`. The brief's keyless GET does
  not exist: the census lists no GET for #333, the mount registers
  only the POST pattern (`mutation_mounts_test.go`), and GET on the
  mounted mux answers 405. Do not add, map, or special-case any GET.

## Tables and verbs

Measured: the 105-row manifest (at parent `10c387243189`), exported as
the `AdminMutationRepositoryRetirements` row of
`AdminMutationOperations()` with `Audits:true`
(`coreserve/mutation.go:130` since v0.5.0), with core live proof
`TestRepositoryRetirementsLeastPrivilegeLive` (180 necessity units on
PostgreSQL 18.7). Privileges: SELECT 51 / INSERT 5 / UPDATE 7 /
DELETE 40 / USAGE 2. Evolution from the v0.5.0 baseline (104 rows:
SELECT 50, DELETE 40, 179 units): v0.8.1 (`6c4ebd579a`) added
`supply_chain_impact_asset_dirty_triggers` SELECT + DELETE (106 rows);
v0.9.14 added `repository_content_coverage_summaries` SELECT + DELETE
(108 rows, 42 DELETE tables); `1717f0338109` (`eshu#12937`) replaced
`LOCK TABLE fact_work_items IN EXCLUSIVE MODE` with ordered per-scope
`FOR NO KEY UPDATE` row locks and dropped `fact_work_items` DELETE
(107 rows, 41 DELETE tables); `10c387243189` (`eshu#12944` / `#12918`
PR 2) removed `fact_work_item_leases` dual-writes and dropped
`fact_work_item_leases` SELECT (`work_item_id`) and DELETE (105 rows,
180 units, 40 DELETE tables). Live roles are built only from
`Grant.Statement` plus `AdminMutationSchemaProbeGrants` (schema USAGE,
PUBLIC revoked). DELETE is table-level on exactly 40 tables; no DELETE
on the tombstone table or `fact_work_items`, and no
`fact_work_item_leases`, `admin_replay_requests`, or
`governance_audit_events` row in the writer manifest.

| Table | Grants |
| --- | --- |
| schema `public` | USAGE |
| `code_fingerprint_band` | DELETE (table-level); SELECT (repo_id) |
| `code_function_fingerprint` | DELETE (table-level); SELECT (repo_id) |
| `collector_generation_dead_letters` | DELETE (table-level); SELECT (scope_id) |
| `config_artifact_content_versions` | INSERT (bumped_at, bumped_xid, repo_id, version trigger `config_artifact_fence_pending_commit`); SELECT (bumped_at, bumped_xid, repo_id, version trigger `config_artifact_fence_pending_commit`); UPDATE (bumped_at, bumped_xid, version trigger `config_artifact_fence_pending_commit`) |
| `config_artifact_fence_pending` | DELETE (— trigger `config_artifact_fence_pending_commit`); INSERT (bumped_xid, repo_id trigger `content_files_version_fence_delete`); SELECT (bumped_xid, repo_id trigger `config_artifact_fence_pending_commit`) |
| `config_artifact_paths` | DELETE (table-level); SELECT (repo_id) |
| `container_image_identity_activation_epoch_seq` | USAGE (— trigger `ingestion_scopes_container_image_identity_state_reset`) |
| `container_image_identity_scope_state` | INSERT (activation_epoch, active_generation_id, scope_id trigger `ingestion_scopes_container_image_identity_state_reset`); SELECT (activation_epoch, active_generation_id, scope_id trigger `ingestion_scopes_container_image_identity_state_reset`); UPDATE (activation_epoch, active_generation_id, active_set_id, fencing_token, published_claim_epoch, source_fact_key, updated_at trigger `ingestion_scopes_container_image_identity_state_reset`) |
| `content_entities` | DELETE (table-level); SELECT (repo_id) |
| `content_file_ref_delta_bases` | DELETE (table-level); SELECT (repo_id) |
| `content_file_ref_deltas` | DELETE (table-level); SELECT (repo_id) |
| `content_file_references` | DELETE (table-level); SELECT (repo_id) |
| `content_files` | DELETE (table-level); SELECT (repo_id) |
| `crossplane_satisfied_by_redrive_state` | DELETE (table-level); SELECT (xrd_scope_id) |
| `crossplane_satisfied_by_redrive_target_ledger` | DELETE (table-level); SELECT (target_scope_id) |
| `fact_records` | SELECT (scope_id) |
| `fact_work_items` | SELECT (claim_until, failure_class, failure_details, failure_message, generation_id, scope_id, stage, status, updated_at, work_item_id); UPDATE (claim_until, failure_class, failure_details, lease_owner, status, updated_at) |
| `function_graph_ids` | DELETE (table-level); SELECT (repo) |
| `function_sources` | DELETE (table-level); SELECT (repo) |
| `function_summaries` | DELETE (table-level); SELECT (repo) |
| `identity_role_repository_targets` | SELECT (scope_id) |
| `identity_role_scope_targets` | SELECT (scope_id) |
| `infra_resource_entities` | DELETE (table-level); SELECT (repo_id) |
| `infra_resource_entity_dirty_repos` | DELETE (table-level); INSERT (marked_at, repo_id trigger `content_entities_infra_dirty_delete`); SELECT (marked_at, repo_id); UPDATE (marked_at trigger `content_entities_infra_dirty_delete`) |
| `ingestion_scopes` | DELETE (table-level); SELECT (partition_key, payload, scope_id, scope_kind); UPDATE (active_generation_id) |
| `package_manifest_consumption_key_dirty_scopes` | DELETE (table-level); SELECT (scope_id) |
| `package_manifest_consumption_keys` | DELETE (table-level); SELECT (generation_id, scope_id) |
| `package_registry_identity_keys` | DELETE (table-level); SELECT (generation_id, scope_id) |
| `projection_decision_evidence` | DELETE (table-level); SELECT (decision_id) |
| `projection_decisions` | DELETE (table-level); SELECT (decision_id, repository_id) |
| `reducer_readiness_waits` | DELETE (table-level); SELECT (scope_id) |
| `reducer_waiting_items` | DELETE (table-level); SELECT (scope_id) |
| `relationship_candidates` | DELETE (table-level); SELECT (generation_id) |
| `relationship_evidence_facts` | DELETE (table-level); SELECT (generation_id) |
| `relationship_generations` | DELETE (table-level); SELECT (generation_id, scope) |
| `relationship_reference_candidate_keys` | DELETE (table-level); SELECT (generation_id, scope_id) |
| `repository_content_coverage_summaries` | DELETE (table-level); SELECT (repo_id) |
| `repository_refs` | DELETE (table-level); SELECT (repo_id) |
| `repository_reindex_requests` | DELETE (table-level); SELECT (scope_id) |
| `repository_retirements` | INSERT (actor_class, actor_id_hash, generation_ids_hash, idempotency_key_hash, phase, reason_code, reason_hash, repo_id, requested_at, retirement_id, scope_id, scope_id_hash, state, updated_at); SELECT (idempotency_key_hash, phase, readmitted_at, repo_id, retirement_id, rows_deleted, scope_id, state); UPDATE (phase, retired_at, rows_deleted, state, updated_at) |
| `repository_selection_observations` | DELETE (table-level); SELECT (scope_id) |
| `scope_generations` | SELECT (generation_id, scope_id, status); UPDATE (status, superseded_at) |
| `security_alert_reconciliation_keys` | DELETE (table-level); SELECT (generation_id, scope_id) |
| `service_evidence_snapshots` | SELECT (generation_id) |
| `service_materialization_generations` | DELETE (table-level); SELECT (generation_id, scope_id) |
| `shared_projection_intents` | DELETE (table-level); SELECT (repository_id, scope_id) |
| `shared_projection_unroutable_intents` | DELETE (table-level); SELECT (repository_id, scope_id) |
| `supply_chain_impact_asset_dirty_triggers` | DELETE (table-level); SELECT (asset_scope_id) |
| `supply_chain_impact_scope_pass_state` | DELETE (table-level); SELECT (scope_id) |
| `supply_chain_impact_write_admission` | DELETE (table-level); SELECT (scope_id) |
| `tenant_repository_grants` | SELECT (scope_id) |
| `tenant_scope_grants` | SELECT (scope_id) |

Since `eshu#12937`, the fence no longer takes `LOCK TABLE
fact_work_items IN EXCLUSIVE MODE`: it takes ordered per-scope
`FOR NO KEY UPDATE` row locks on the retiring scopes' non-terminal
`fact_work_items` rows (`ORDER BY work_item_id COLLATE "C"`) alongside
the sorted per-repository transaction advisory locks, using only the
existing column `SELECT` and `UPDATE` privileges (no `DELETE` privilege
required on `fact_work_items`). The sequence row covers the
cascade-queued invoker trigger
`ingestion_scopes_container_image_identity_state_reset`, which fires as
the calling role on the fence's active-pointer null pre-18 semantics
(parent `repository-retirements.md` Cascade + Residual 8); that is why
the wirer adds the D5 satellite guard.

## Transaction and locks

- Mark: one autocommit statement per repository, committed before the
  fence
  (`go/internal/query/admin/retirement/trigger.go:171-206`,
  `go/internal/storage/postgres/repository_retirements.go:173` at the
  pinned parent).
- Fence: one transaction for the whole request after a lock-free
  drain. Order: advisory key, scope row locks, under-lock budget
  recheck, 1 s ordered per-scope `FOR NO KEY UPDATE` row locks on
  non-terminal `fact_work_items` rows (`eshu#12937` replaced the prior
  `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`), live-lease recheck,
  marks, marker rows, assertion, commit
  (`repository_retirements_fence_attempt.go:111-203`,
  `repository_retirements_fence_attempt.go:212-259`).
- The advisory lock is taken per repository, sorted, with
  `pg_advisory_xact_lock(hashtext($1), hashtext($2))` in the namespace
  `deferred_relationship_maintenance`.
- Both the scope locks and the `fact_work_items` fence locks use
  `FOR NO KEY UPDATE` (so unrelated scopes continue claiming freely
  instead of stalling cluster-wide under a table lock, per
  `eshu#12937`).
- Purge: one transaction per repository. It claims the tombstone `FOR
  UPDATE`, takes the scope rows with `FOR NO KEY UPDATE NOWAIT` (a miss
  is the designed `scope_lock_busy` exit), reads the terminal gate,
  takes two derive advisory locks, deletes the leftovers, prunes key
  sidecars, deletes the scopes and completes the tombstone
  (`repository_retirements_purge.go:184-322`).
- Lock order is core's (sorted advisory repo keys -> sorted scope rows
  `FOR NO KEY UPDATE` -> sorted non-terminal `fact_work_items` rows
  `FOR NO KEY UPDATE`; per purge: tombstone `FOR UPDATE` -> scope
  `NOWAIT` -> derive advisory locks -> deletes in core order). No
  `fact_work_items` `DELETE` privilege is required (`eshu#12937`).

## Idempotency and ledger

- The key is not in `admin_replay_requests`. It is stored hashed in the
  tombstone (`idempotency_key_hash`), and a same-key retry resumes the
  open row; the terminal duplicate semantics are strict: same-key
  re-POST after completion is 400 `no repository matched`
  (selectors no longer resolve) and opens nothing
  (`repository_retirements.go:153-156`,
  `handler.go:180-183`). Do not smooth this into a 202 replay.
- The handler refuses before any write: 1 to 25 selectors, reason, key,
  authorization, selector resolution, with a denial audit each
  (`handler.go:114-150`). Resolution is all-or-nothing and records
  nothing (`handler.go:202-224`).
- Each step commits on its own, so a cancel after a step answers 499
  with that step's work durable and a re-POST with the same key resumes
  the open row (`handler.go:166-171`). A repository whose purge is
  `blocked` stays fenced and the operator's re-POST retries the same
  fenced row (`repository_retirements_purge.go:38-47`).
- Success is 202, one entry per repo, `completed` or `blocked` with
  `blocked_reason` in `scope_lock_busy`, `derive_lock_busy`, or
  `terminal_not_reached`; `duplicate:true` marks resumed repos.
  Fence refusal (over-budget/drain/lock-budget) is 409; any other
  mark/fence/purge error is 500 with per-repo `failed`/`refused` /
  `not_attempted` entries and core's fixed detail.
- Measured deviation at the pin: a different key while a tombstone is
  open answers 500 `failed`, not 409. Core's handler maps an unwrapped
  `ErrRetirementAlreadyOpen` to 409, but the bounded store masks the
  open-index name (`postgres store statement failed`), so the mark
  fails generically and no second row opens. Core's 409 proof is
  fake-marker-only at the pin. The satellite preserves the measured
  behavior exactly. Upstream: https://github.com/eshu-hq/eshu/issues/11949.
- A blocked exit measured deterministically is `derive_lock_busy` (a
  held derive advisory lock; the purge's bounded wait expires and the
  row stays). A same-request scope-row hold cannot reach the purge's
  NOWAIT gate: the fence takes the scope locks blocking-first ahead of
  the purge, so it stalls the fence instead (measured: the fenced
  request waited out the hold and then answered gracefully).

## Audit ordering

- Per repository, never one event per request. `accepted` is appended
  after each mark commits, then per repository `refused` at the fence,
  `failed` or `blocked`, or `completed` after the purge
  (`trigger.go:204-205`, `trigger.go:223-246`,
  `trigger.go:264-276`). The event type is `admin_retirement_action`;
  handler denials carry `repository_retire_refused_*` reason codes
  (`handler.go:115-156`). Events carry the hashed key as the
  correlation id and the hashed scope id
  (`trigger.go:406-430`).
- Each append is bounded at 500 ms, its error is discarded, a nil
  appender drops events, and none is transactional with a step (README,
  Audit). The lane requires the appender anyway (unlike #328): ON with
  no audit DSN is the local 503, never a silent no-audit serve.
- A mark-failure that is not already-open audits nothing (only the
  already-open arm audits `refused`); the fence-error arm audits
  `refused` per repo; the purge-error arm audits `failed` per repo.

## Deadlines and drain

DEFERRED by design (arbiter ruling 2026-12-01), mirroring #328's
ruling verbatim in structure. No satellite deadline is added: no
`TimeoutHandler`, no context wrapper, no `ResponseController`
extension, no change to `serverWriteTimeout` (45 s), the 57 s
`minDrainBudget` floor, drain budget, or chart grace; no
deadline/drain/fence/purge-budget env var (core exposes no such knob
— mount godoc: "no fence or purge budget: core's defaults apply").
Verified non-composing numbers: core fence deadline 5m30s from request
start (drain bound 5m, fenced-section budget 30s, 1 s table-lock
attempts; parent `repository_retirements_fence.go:39-47`), purge
derive-lock waits bounded inside core's defaults, OFF relay cut 30 s
(`api/dispatch.go:46`), server WriteTimeout 45 s (bounds the write,
not by itself the handler ctx), drain force-close at default 60 s.
Differential parity is claimed only for requests completing within
the OFF 30 s bound. Critical #333-specific consequence (contrast
#328): past those bounds ON does NOT roll back as one unit — each
committed step (mark / fence / per-repo purge) stays durable, an
uncommitted step cancels, and convergence is by same-key re-POST.
Flipping ON in any deployed environment is prohibited until owner
decisions 1–4 below are answered.

## Lane

- Wirer: `cmd/eshu-api/admin_mut_repository_retirements_boot.go`
  registers `wireRepositoryRetirements` for
  `api.AdminMutationRepositoryRetirements`; the
  `wireRepositoryRetirementsWith` seam mirrors the auditing siblings
  (`admin_mut_skip_boot.go:32-48`), plus the D5 version seam: after the
  writer probe passes and before mounting, one bounded
  `server_version_num` read over the writer DB refuses anything below
  PostgreSQL 18 with a missing piece (the sole satellite-added runtime
  check; core's Residual 8 explicitly recommends the satellite host
  check).
- Flag `ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE`, read
  once at boot, default OFF. OFF is byte-for-byte today's write-through
  on the route, its slash twin, and the `/api/v1` alias, including the
  30 s relay bound and its permanent 503 on timeout. ON without a
  configured writer pool, audit appender, passing probes, PG18, or a
  clean mount is the local 503 `unconfigured`, never a forward.
- Writer pool `ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN`,
  ceiling `ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_MAX_CONNS`
  (default/min 2, `internal/adminwrite/budget.go:11-13`), label
  `admin_mutation_repository_retirements`, primary-pinned through the
  existing `adminwrite` connector plus `coreserve.NewBoundedConnector`.
  No new env vars of any kind.
- Missing-piece set (each answers local 503, never forward, never
  boot refusal): nil Writer/Audit/Probe seam; writer pool absent;
  audit appender absent/nil without missing text; writer probe not
  `compatible` (`unknown`/`incompatible`/failed all fail closed);
  audit probe failure; D5 version guard failure; mount error. ONLY a
  registry miss
  (`adminMutationManifest(coreserve.AdminMutationRepositoryRetirements)`
  → false) refuses the boot. `AdminMutationDeps{DB, Audit,
  Instruments-or-nil}` — Audit is passed, never nil-swallowed.
- Probe and role construction: roles are built ONLY from
  `Grant.Statement` over `manifest.Grants` (writer) and
  `GovernanceAuditAppendGrants()` (audit), each additionally holding
  `AdminMutationSchemaProbeGrants`, schema USAGE with PUBLIC revoked.
  The probe call passes `manifest.Grants` unchanged (sequence row
  included); never filter, reorder, or augment rows satellite-side.
- The lane host's `RequireAuth` gate is unchanged: no shared context
  answers core's own guard 503 (not the lane's), a non-shared
  credential the host 401/403, before the body is read.

## Lane proof

Hermetic (`admin_mut_repository_retirements_boot_test.go`,
`admin_mut_repository_retirements_guard_test.go`, mirroring the
sibling names):
`TestRepositoryRetirementsLaneOffForwardsByteForByte` (route, slash
twin, `/api/v1`; DSN set but flag off → forwarded, pool unused),
`TestRepositoryRetirementsLaneOnServesCoreHandlerLocally` (zero core
calls; slash twin and subpath → library 404),
`TestRepositoryRetirementsLaneOnInjectsSharedPrincipal` (writer pool,
non-nil audit appender, lane instruments),
`TestRepositoryRetirementsLaneOnUnconfigured` (each D3 missing piece
plus the D5 version cases → local 503),
`TestRepositoryRetirementsLaneVersionGuard` (170000/read-error refuse,
180007 mounts),
`TestRepositoryRetirementsLaneCrossWiredMountFails` (another op's
mount leaves the route 404),
`TestRepositoryRetirementsLaneRegistryMissRefusesBoot`,
`TestRepositoryRetirementsLaneOperationNamesAgree` (api = adminwrite
= coreserve = `repository_retirements`; POST route; audits true; 105
grants; 40 DELETE tables exactly; exactly 1 sequence row; no
`admin_replay_requests`/`governance_audit_events`/`fact_work_item_leases`/
`repository_retirements`-DELETE row),
`TestRepositoryRetirementsLaneRollback` (ON→OFF byte-for-byte),
`TestRepositoryRetirementsLaneBinaryProbeFailsClosed` (real `build()`,
unreachable writer),
`TestRepositoryRetirementsLaneWirerDirectSeams` (nil instruments still
mounts; probe runs against the manifest incl. the sequence row),
`TestRepositoryRetirementsLaneMountKeepsCoreGuard` (no shared context
→ core's guard 503 with zero store contacts; GET → 405 from the
library mux).

Sensitivity mutation (exactly one, recorded): cross-wire the
production wirer to `coreserve.MountAdminSkip` and observe
`TestRepositoryRetirementsLaneOnServesCoreHandlerLocally` red (404
where core's 400 belongs); restore and observe green.
(`TestRepositoryRetirementsLaneOperationNamesAgree` is
mount-independent — manifest data, not wiring — so it stays green
under the mutation; that is expected, not a gap.)

Live (`TestAdminMutationRepositoryRetirementsLive`, disposable
PostgreSQL 18.6 scratch database asserting `server_version_num >=
180000` at setup, core bootstrap at the pinned parent, roles from
`Grant.Statement` only, schema USAGE with PUBLIC revoked; full run
49 s):
serves in all three plan modes (202 `completed` `duplicate:false`;
all seeded rows gone; tombstone complete with a counted ledger;
exactly one tombstone; audit accepted + completed as `shared_token`;
no ledger row; lane ok counter moves; pool gauge is 2; core funnel
accepted 1 and completed 1);
duplicate matrix (keyless, missing reason, 0 and 26 selectors,
unknown and mixed selectors with nothing opened, malformed bodies →
400; same-key-after-completion → 400 no-repo-matched opening nothing;
header `Idempotency-Key` without body key → 400; wrong key → host
401; slash twin ON → library 404);
resume fence-interrupt (sequence USAGE revoked post-boot → 500 with a
`refused` entry, tombstone pending/fenced open, exactly one
tombstone; different key → measured 500 `failed` with no second row —
see the deviation note; restore + same key → 202 `completed`
`duplicate:true`, one tombstone, scope gone; audit delta accepted x2,
refused x1, completed x1);
resume purge-interrupt (DELETE on `content_files` revoked → 500,
content intact, tombstone open; restore + same key → 202
`completed` `duplicate:true`, full end state);
resume blocked (held infra derive lock → 202
`blocked`/`derive_lock_busy` in ~10 s with nothing purged; release →
202 `completed`);
fence-hold (LOCK TABLE held → graceful non-deadlock answer with no
leaked internals; release → 202 `completed`; deadlocks delta 0;
observed 37.8 s wall);
denial matrix as 42501 with a positive control, every denied column
first confirmed in `information_schema` (11 writer denials incl.
tombstone DELETE/UPDATE, any governance/ledger access, withheld
payload/status/trigger columns, cascade-only `fact_records` DELETE,
sequence `setval`, TRUNCATE; 4 audit denials);
fail-closed set (sequence-unit-removed and one-purge-DELETE-removed
provision → probe `incompatible` → local 503, rows unchanged;
superuser writer login refused; audit role without probe rows;
either DSN absent with the anti-#328 audit row; one login serving
writer+audit refuses the boot);
grant-revoked-after-boot (DELETE on `content_files` revoked → core's
fixed 500 with no role/password/SQL/grants/42501 in the body, durable
state exactly the committed steps, retry same 500, re-grant + same key
converges; lane failed counter moves; logs carry the store error
with SQLSTATE 42501);
contention (six concurrent same-key posts: at least one `completed`,
every 202 naming the one tombstone `completed` or `blocked`, every
non-202 core's fixed body (post-purge 400, bounded fence 409, fixed
500), exactly one opener (`duplicate:false` with the row's id; any
other fresh answer a lost-race mark 500), exactly one tombstone,
scope ledger `ingestion_scopes=1` matching the reference seed, scopes
gone, deadlocks delta 0; overlapping different-key sets serialize on
the open index with exactly one 202 naming exactly its own selectors,
every repo's tombstone matching what the answers promise, then each
repo converges on one sequential retry under its owning key, with
zero deadlocks).
Retirement-vs-refinalize and SIGKILL-between-steps legs were not run;
the record states they rest on core's proof
(`TestRepositoryRetirementsLeastPrivilegeLive` plus the stages and
concurrency proofs at the pin).

## Contention proof

- Six concurrent same-key posts for one repo (2 replicas x 4 conns):
  invariants, not counts — observed completed 1 every run, blocked 0
  to 5 (1,600 `-race` runs on PostgreSQL 18.7), scope
  ledger `ingestion_scopes=1` equal to the sequential reference,
  exactly one tombstone, deadlocks delta 0. Exactly one answer is the
  opener (`duplicate:false` with the row's `retirement_id`). Measured
  once in 1,600 runs: a same-key mark can lose the insert race at its
  first repo and answer 500 `failed` with `duplicate:false` and its
  own id, recording nothing (core logged `retirement insert: postgres
  store statement failed`, `marked_repo_ids=[]`). This is accepted as
  current core behaviour, not intended: a same-key retry should resume
  the open row. Upstream: https://github.com/eshu-hq/eshu/issues/11949.
  The proof accepts only that shape besides the opener. The full-ledger equality
  is deliberately NOT pinned: the merge is winner-takes-all, so
  fence-attributed leftover counts vary with fence interleaving while
  the scope half stays exact.
- Overlapping different-key sets serialize on the open-tombstone
  index, which holds one non-readmitted row per repo, so exactly one
  request answers 202. Two pairs run: a concurrent pair takes
  whichever interleaving core produces (observed over 1,599 `-race`
  runs: the later-sorted request wins and the other 500s after
  marking its first repo in 1,594, the reverse in 5), and a sequential
  pair forces the post-purge 400 and its no-row repo every run without
  a timing assumption. Its body is held to core's contract: `status`
  `accepted`, its own key, `duplicate:false`, one entry per requested
  repository in repository-id order (the selector set exactly, no
  duplicate, none missing), each entry's `retirement_id` the row's.
  Both directions between outcome and row are checked against a
  snapshot taken before any retry: `completed` means `complete/done`
  with the scope gone, `blocked` means `pending/fenced` with the scope
  intact, and every row is explained by an answer. The loser either
  500s on the masked already-open mark (core's fixed detail, its
  marked prefix and failing repo `failed`, the rest `not_attempted`;
  the prefix keeps open `pending/fenced` rows, the failing repo is
  the winner's) or 400s naming only selectors the winner completed,
  recording nothing. A repo no answer marked has no row and keeps its
  scope. It never deadlocks.
- Each repo then converges on one sequential retry under its owning
  key: a completed repo's same-key re-POST is the strict terminal 400
  and changes nothing, an open row resumes (`duplicate:true`, same
  `retirement_id`) and completes, and a repo with no row opens a fresh
  one (`duplicate:false`) and completes. Zero 40P01 throughout.
- Each clause is pinned by a mutant table over fake responses
  (`admin_mut_repository_retirements_contention_mutants_test.go`,
  `admin_mut_repository_retirements_contention_converge_burst_test.go`):
  every interleaving core can produce passes, and each mutant (a 202
  naming one repo twice, `blocked` for a completed row, `completed`
  for an open row, a 400 naming an unpurged selector, a row no answer
  explains, and the rest) fails on its clause.
- While `LOCK TABLE fact_work_items IN EXCLUSIVE MODE` is held, a
  retirement answers gracefully (no 40P01, no leaked internals) and
  the same key completes after release with recovery after commit.
- A held infra derive advisory lock answers 202
  `blocked`/`derive_lock_busy` after the bounded derive wait
  (observed ~10 s) with nothing written.
- Not run here: retirement-vs-refinalize and SIGKILL-between-steps
  (rest on core's proof, as recorded above).

## Blocked on

- An owner-approved writer role, including table-level DELETE on 40
  tables where the `ingestion_scopes` DELETE cascades into 111 tables
  (113-table closure, about half of `public`), `LOCK TABLE` authority
  on `fact_work_items`, and the sequence / probe / trigger posture.
- The route-level deadline design (Owner decisions 1–4): the lane
  stays dark in every environment until they are answered.
- Enabling before P5 is green (Owner decision 7, first half) and the
  primary connection budget (Owner decision 7, second half).
- Live enablement is additionally blocked until eshu-hq/eshu#11949
  ships in a new coreserve pin with the live resume leg re-pinned to
  409, or the owner records explicit acceptance of the 500 semantics.

## Owner decisions

Record the answers here. The flag stays OFF in every environment
until decisions 1–4 are answered.

1. "Purge authority (README Owner decision 3): grant, redesign, or
carve-out for a role that can DELETE any row of 40 tables, where
`ingestion_scopes` DELETE cascades into 111 tables (113-table
closure, about half of `public` — the whole ingested corpus), take up
to ACCESS EXCLUSIVE on those 40, hold EXCLUSIVE on `fact_work_items`
fence-to-commit stalling every writer cluster-wide, null any scope's
active pointer / supersede any generation or work item / open a
tombstone blocking a repo's ingest, burn activation epochs via
sequence USAGE, and read every `ingestion_scopes.payload` plus every
`fact_work_items.failure_message/failure_details` (core Residuals 1-7
at the pin)."
2. "Writer credential in the internet-facing pod + mechanism (N login
roles vs one NOINHERIT login + per-pool SET ROLE), secretKeyRef
provisioning, `target_session_attrs=read-write`, role-level
`statement_timeout` named or explicitly none (README OD 1)."
3. "`LOCK TABLE`/DELETE authority from the API tier incl. the
`fact_work_items` DELETE-as-lock-authority (MAINTAIN alternative
needs PG17+ and probe support; core notes it narrows nothing in
Residual 1) (README OD 4)."
4. "Route deadline choice among the #328-record option shapes (no
satellite deadline / <=45s per-route cut / raise WriteTimeout+drain
floor+chart grace above 5m30s fence+purge / per-route
ResponseController extension + drain raise), with ingress/proxy
timeouts confirmed — noting that for #333 a cut strands resumable
durable state rather than rolling back."
5. "PostgreSQL 18 floor for this manifest vs a second pre-18 manifest
(core Residual 8); the D5 guard enforces the floor until/unless the
owner chooses otherwise."
6. "Abandoned-tombstone procedure: how an operator retires/abandons
an open `pending/fenced` tombstone whose key is lost (role cannot
delete/readmit one; core's commit gate treats the repo as retiring
until a same-key completion). Live evidence: a loser of an
overlapping different-key race keeps its non-conflicting repos as
open-pending rows that converge only on subset retries under their
own key."
7. "Enable before P5 green, per environment, ops-qa first (README OD
2); primary connection budget admitting a default-2 writer pool per
replica whose connections can be held through a 5-minute fence drain,
summed on the primary line (README OD 6)."

## Unverified

- WriteTimeout/connection-close effect on an in-flight multi-minute
  fence in the real binary and the >30 s OFF-cut vs ON answers (no
  recorder test may claim 45 s behavior); ingress/proxy POST timeouts
  and retry behavior.
- Live PG17 behavior of D5 (seam-tested only; core's pre-18 grant set
  was measured on a model, not the production schema).
- Mixed-fleet (core-version actor) and reducer/projector claim-loop
  interplay beyond the legs actually run in contention; trigger
  inventory drift since core's proof at `9673ef548772` (the satellite
  live proof re-measures at the consumed pin and is the evidence).
- Production server version, replica counts, and primary
  `max_connections`.
- The defeated expectations, kept as findings (satellite preserves
  core's measured answers exactly): different-key-while-open is 500,
  not 409 (bounded store masks the open index; core's 409 proof is
  fake-marker-only); same-request scope-row hold stalls the fence
  instead of reaching the purge NOWAIT gate (deterministic blocked
  proof uses the derive lock); full-ledger equality under concurrent
  same-key bursts is not pinned (winner-takes-all merge; only the
  scope half is asserted).
