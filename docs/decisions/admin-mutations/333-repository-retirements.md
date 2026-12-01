# #333 repository-retirements

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/repository-retirements` |
| Census row | #333 (`census:283`) |
| Leaf issue | eshu-hq/eshu-api#333 |
| Wave | 6, last |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and not measured. Core's
registry lists only #336
(`go/internal/core/admin/mutation/operation.go:26-37` at `5170221d7359`);
core's exported manifest and live least-privilege test replace this
record's manifest when this operation's core PR of eshu-hq/eshu#11666
merges (landed in pinned coreserve v0.5.0 by eshu-hq/eshu-api#628; the
lane stays unwired and this record's source-derived manifest table stays
superseded-at-leaf until eshu-hq/eshu-api#333 wires it).
Common rules, the common harness and the common lane proof are in
[README.md](README.md). This is the least verified record: read the
Unverified section before relying on the table manifest.

## Today

- The route is registered inside `RequireAuth` with its slash twin
  (`api/native_singles.go:43-44`) and forwards to core after the all-scopes
  authorizer (`api/retirement.go:55-60`).
- Core retires 1 to 25 repositories per request through a resumable
  sequence that is not one transaction: mark a tombstone, fence the
  repositories, purge each repository in its own transaction. Reason and key
  are mandatory. The answer is 202 with one outcome per repository, and a
  designed purge exit appears as a `blocked` outcome, not an error
  (`go/internal/query/admin/retirement/handler.go:98-194`,
  `go/internal/query/admin/retirement/handler.go:288-313`).
- Graph retraction is deferred; the keys are captured in PostgreSQL
  (`census:580`).

## Core handler and store

- Handler: `go/internal/query/admin/retirement/handler.go:114-171`; the
  selector resolve is `go/internal/query/admin/retirement/handler.go:205-224`.
- Trigger: `go/internal/query/admin/retirement/trigger.go:153-198` (mark),
  `go/internal/query/admin/retirement/trigger.go:207-247` (fence, purge).
- Mark: `go/internal/storage/postgres/repository_retirements.go:144-151`.
  Fence: `go/internal/storage/postgres/repository_retirements_fence_attempt.go:20-102`
  with SQL in `go/internal/storage/postgres/repository_retirements_fence_sql.go:14-110`.
  Purge: `go/internal/storage/postgres/repository_retirements_purge.go:184-322`
  with SQL in `go/internal/storage/postgres/repository_retirements_purge_sql.go:13-184`
  and leftovers in
  `go/internal/storage/postgres/repository_retirements_purge_sweep.go:75-107`.
- Wiring: `go/internal/query/serve_adapters_data.go:308-318`. The repository
  catalog matcher is core's `stores.content` reader
  (`go/internal/query/serve_adapters_data.go:275`,
  `go/internal/query/serve_adapters_data.go:309`); its handle in the
  satellite is unverified.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/retirement/handler.go:134-138`); a shared key
  always passes.

## Tables and verbs

Source-derived, incomplete and not measured; core's exported manifest
replaces it when merged. The
purge deletes exactly 33 distinct tables, one `DELETE FROM` each, in
`go/internal/storage/postgres/repository_retirements_purge_sql.go`: 29
leftover deletes before the scope delete, `ingestion_scopes` itself, then
`supply_chain_impact_scope_pass_state` and
`package_manifest_consumption_key_dirty_scopes` and
`relationship_generations` after the cascade. Each is its own row below
(`ingestion_scopes` is in the fence row, with its fence verbs).

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `repository_retirements` | INSERT, UPDATE, SELECT (FOR UPDATE) | mark: pending/fenced tombstone with `ON CONFLICT (repo_id, idempotency_key_hash) DO UPDATE` (same-key resume); purge claims it `FOR UPDATE` and completes it | `go/internal/storage/postgres/repository_retirements.go:144-151`, `go/internal/storage/postgres/repository_retirements_purge_sql.go:17-18`, `go/internal/storage/postgres/repository_retirements_purge_sql.go:180-183` |
| `ingestion_scopes` | SELECT, UPDATE, DELETE (FOR NO KEY UPDATE, NOWAIT) | fence: resolve, row lock, null the active-generation pointer; purge: NOWAIT scope lock and the scope delete | `go/internal/storage/postgres/repository_retirements_fence_sql.go:35-36`, `go/internal/storage/postgres/repository_retirements_fence_sql.go:69-70`, `go/internal/storage/postgres/repository_retirements_purge_sql.go:26-27`, `go/internal/storage/postgres/repository_retirements_purge_sql.go:163` |
| `scope_generations` | SELECT, UPDATE | fence: precheck count, generation pairs, supersede; purge: terminal-gate read | `go/internal/storage/postgres/repository_retirements_fence_sql.go:37-38`, `go/internal/storage/postgres/repository_retirements_fence_sql.go:67-68`, `go/internal/storage/postgres/repository_retirements_purge_sql.go:33-35` |
| `fact_work_items` | SELECT, UPDATE, LOCK TABLE EXCLUSIVE | fence: lease checks, the table fence, supersede projector and reducer rows | `go/internal/storage/postgres/repository_retirements_fence_sql.go:29-34`, `go/internal/storage/postgres/repository_retirements_fence_sql.go:63`, `go/internal/storage/postgres/repository_retirements_fence_sql.go:75-83`, `go/internal/storage/postgres/repository_retirements_fence_sql.go:90-98` |
| `fact_work_item_leases` | DELETE | fence: clear lease-mirror rows of the marked reducer rows | `go/internal/storage/postgres/repository_retirements_fence_sql.go:101-105` |
| `repository_reindex_requests` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:53` |
| `repository_selection_observations` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:54` |
| `content_files` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:59` |
| `content_entities` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:60` |
| `content_file_references` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:61` |
| `repository_refs` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:62` |
| `shared_projection_intents` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:69` |
| `shared_projection_unroutable_intents` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:71` |
| `collector_generation_dead_letters` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:77` |
| `supply_chain_impact_write_admission` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:91` |
| `reducer_readiness_waits` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:110` |
| `reducer_waiting_items` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:114` |
| `projection_decision_evidence` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:117` |
| `projection_decisions` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:119` |
| `crossplane_satisfied_by_redrive_state` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:120` |
| `crossplane_satisfied_by_redrive_target_ledger` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:121` |
| `service_materialization_generations` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:122` |
| `code_function_fingerprint` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:123` |
| `code_fingerprint_band` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:124` |
| `function_summaries` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:125` |
| `function_sources` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:126` |
| `function_graph_ids` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:127` |
| `content_file_ref_deltas` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:128` |
| `content_file_ref_delta_bases` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:129` |
| `config_artifact_paths` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:130` |
| `infra_resource_entities` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:131` |
| `infra_resource_entity_dirty_repos` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:132` |
| `package_manifest_consumption_key_dirty_scopes` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:133` |
| `relationship_generations` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:134` |
| `relationship_evidence_facts` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:143` |
| `relationship_candidates` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:144` |
| `supply_chain_impact_scope_pass_state` | DELETE | purge leftover | `go/internal/storage/postgres/repository_retirements_purge_sql.go:173` |
| `tenant_scope_grants` | SELECT | purge pre-count; the rows are removed by the scope-delete cascade, whose privilege need is UNKNOWN | `go/internal/storage/postgres/repository_retirements_purge_sql.go:42-48` |
| `tenant_repository_grants` | SELECT | purge pre-count; the rows are removed by the scope-delete cascade, whose privilege need is UNKNOWN | `go/internal/storage/postgres/repository_retirements_purge_sql.go:42-48` |
| `identity_role_scope_targets` | SELECT | purge pre-count; the rows are removed by the scope-delete cascade, whose privilege need is UNKNOWN | `go/internal/storage/postgres/repository_retirements_purge_sql.go:42-48` |
| `identity_role_repository_targets` | SELECT | purge pre-count; the rows are removed by the scope-delete cascade, whose privilege need is UNKNOWN | `go/internal/storage/postgres/repository_retirements_purge_sql.go:42-48` |
| `service_evidence_snapshots` | SELECT | purge pre-count; the rows are removed by the scope-delete cascade, whose privilege need is UNKNOWN | `go/internal/storage/postgres/repository_retirements_purge_sql.go:42-48` |

The scope delete cascades generations and every generation-FK and scope-FK
table, and the per-fact key sidecars are pruned first by
`factkeys.DeleteGenerations`
(`go/internal/storage/postgres/repository_retirements_purge.go:280-297`).
Neither the cascade set nor the sidecar tables are enumerated here; both
are UNKNOWN. The purge SQL header states the narrowing:
`go/internal/storage/postgres/repository_retirements_purge_sql.go:6-12`.

`LOCK TABLE ... IN EXCLUSIVE MODE` on `fact_work_items` needs UPDATE,
DELETE, TRUNCATE or MAINTAIN, and the retirement role needs DELETE on 33
tables plus the cascade. That is the purge-authority owner decision (README,
Owner decisions 3). The type comment of the mark store says wiring passes
the read store, but production wiring passes the writer handle
(`go/internal/storage/postgres/repository_retirements.go:124-128`,
`go/internal/query/serve_adapters_data.go:311`), so the mark INSERT needs a
writer grant.

## Transaction and locks

- Mark: one autocommit statement per repository, committed before the
  fence
  (`go/internal/query/admin/retirement/trigger.go:171-206`,
  `go/internal/storage/postgres/repository_retirements.go:173`).
- Fence: one transaction for the whole request after a lock-free drain.
  Order: advisory key, scope row locks, under-lock budget recheck, 1 s
  `LOCK TABLE fact_work_items IN EXCLUSIVE MODE`, live-lease recheck,
  marks, marker rows, assertion, commit
  (`go/internal/storage/postgres/repository_retirements_fence_attempt.go:111-203`,
  `go/internal/storage/postgres/repository_retirements_fence_attempt.go:212-259`).
- The advisory lock is taken per repository, sorted, with
  `pg_advisory_xact_lock(hashtext($1), hashtext($2))` in the namespace
  `deferred_relationship_maintenance`
  (`go/internal/storage/postgres/repository_retirements_fence_attempt.go:122-130`,
  `go/internal/storage/postgres/lock/deferred_maintenance.go:20`,
  `go/internal/storage/postgres/lock/deferred_maintenance.go:32`,
  `go/internal/storage/postgres/lock/deferred_maintenance.go:60-79`).
  The line `go/internal/storage/postgres/repository_retirements_fence_sql.go:63`
  is the table lock only; the advisory SQL is not in that file.
- The scope locks use `FOR NO KEY UPDATE`
  (`go/internal/storage/postgres/repository_retirements_fence_sql.go:35-36`).
  While the EXCLUSIVE lock is held through the marks, marker write and
  assertion, every `fact_work_items` writer cluster-wide stalls
  (`go/internal/storage/postgres/repository_retirements_fence.go:195-203`).
- Purge: one transaction per repository. It claims the tombstone `FOR
  UPDATE`, takes the scope rows with `FOR NO KEY UPDATE NOWAIT` (a miss is
  the designed `scope_lock_busy` exit), reads the terminal gate, takes two
  derive advisory locks, deletes the leftovers, prunes key sidecars,
  deletes the scopes and completes the tombstone
  (`go/internal/storage/postgres/repository_retirements_purge.go:184-322`,
  `go/internal/storage/postgres/repository_retirements_purge_sql.go:26-27`).
- The two derive advisory locks are the infra inventory lock and the
  config-artifact lock, taken before any content delete and bounded by a
  transaction-local `lock_timeout`
  (`go/internal/storage/postgres/repository_retirements_purge_sweep.go:195-243`).
  The lock SQL itself lives in packages not read here.

## Idempotency and ledger

- The key is not in `admin_replay_requests`. It is stored hashed in the
  tombstone (`idempotency_key_hash`), and a same-key retry resumes the open
  row; a different key while a row is open fails with the already-open
  refusal, answered as 409
  (`go/internal/storage/postgres/repository_retirements.go:153-156`,
  `go/internal/query/admin/retirement/handler.go:180-183`).
- The handler refuses before any write: 1 to 25 selectors, reason, key,
  authorization, selector resolution, with a denial audit each
  (`go/internal/query/admin/retirement/handler.go:114-150`). Resolution is
  all-or-nothing and records nothing
  (`go/internal/query/admin/retirement/handler.go:202-224`).
- Each step commits on its own, so a cancel after a step answers 499 with
  that step's work durable and a re-POST with the same key resumes
  (`go/internal/query/admin/retirement/handler.go:166-171`). A repository
  whose purge is `blocked` stays fenced and the operator's re-POST retries
  the same fenced row
  (`go/internal/storage/postgres/repository_retirements_purge.go:38-47`).
- The actor class and hash are persisted in the tombstone row
  (`go/internal/query/admin/retirement/trigger.go:176-180`).

## Audit ordering

- Per repository, never one event per request. `accepted` is appended after
  each mark commits, then per repository `refused` at the fence, `failed` or
  `blocked`, or `completed` after the purge
  (`go/internal/query/admin/retirement/trigger.go:204-205`,
  `go/internal/query/admin/retirement/trigger.go:223-246`,
  `go/internal/query/admin/retirement/trigger.go:264-276`).
- Handler denials: invalid request, missing reason, missing key,
  unauthorized, selector problems
  (`go/internal/query/admin/retirement/handler.go:115-146`). Events carry
  the hashed key as the correlation id and the hashed scope id
  (`go/internal/query/admin/retirement/trigger.go:406-430`).
- Each append is bounded at 500 ms, its error is discarded, a nil appender
  drops events, and none is transactional with a step (README, Audit).

## Deadlines and drain

Four numbers apply, and the fence deadline alone exceeds what eshu-api allows today:

1. The fence deadline is 5 minutes 30 seconds from request start, with a
   5 minute reducer-drain bound, a 30 second fenced-section budget and a 1 s table
   lock attempt
   (`go/internal/storage/postgres/repository_retirements_fence.go:36-50`).
2. The purge waits up to 10 s per derive lock and 30 s per request, then
   100 ms attempts
   (`go/internal/storage/postgres/repository_retirements_purge_sweep.go:109-127`,
   `go/internal/storage/postgres/repository_retirements_purge.go:44-53`).
   Its comment sizes that margin inside core's 6 minute API write deadline
   (`go/internal/storage/postgres/repository_retirements_purge_sweep.go:114-120`).
3. eshu-api bounds the relay at 30 s (`api/dispatch.go:46`) and the server
   write timeout at 45 s (`cmd/eshu-api/main.go:156`). The OFF lane already
   cuts at 30 s.
4. A request is capped at 25 repositories, 5000 generations and 20000
   reducer rows
   (`go/internal/storage/postgres/repository_retirements_fence.go:25-34`).

The route-level deadline is an open design item of this leaf. A handler
budget above the 45 s write timeout must raise the 57 s eshu-api drain
floor in the same change (`cmd/eshu-api/drain_config.go:30-38`,
`cmd/eshu-api/drain_config.go:50-54`). An open tombstone left by a pod kill
is resumed only by the same key. SIGTERM no longer strands a key: eshu-api
drains first (README, Cross-cutting risks). A SIGKILL, OOM kill or node
loss still does, and ledger rows never expire. A request still running when
the default 60 s drain budget ends is force-closed; its fence deadline is 5
minutes 30 seconds, far above that budget. A forced close cancels a step
that has not committed.

## Contention proof

Added to the common harness; build on core's proof matrix
(`go/internal/storage/postgres/retirement-proof-matrix.md:1-118`):

- Same-key resume from two replicas gives one tombstone per repository; a
  different key gets 409.
- Retirement against refinalize, live claims and an ingester write over the
  same repositories: measure the table-lock hold and claim recovery, zero
  40P01.
- Purge against a derive holding the advisory locks reports
  `derive_lock_busy` with nothing written, and against retention reports
  `scope_lock_busy`.
- Two requests with overlapping repository sets, locked in sorted order.
- A replica SIGKILL between mark, fence and purge: the same key resumes.

## Lane proof

The common lane proof applies. Operation-specific additions:

- All outcomes (`accepted`, `completed`, `blocked`, `refused`, `failed`)
  and the per-repository audit events match core.
- The ON lane's behavior at the 30 s, 45 s and fence-deadline bounds is
  proven, not assumed.
- The 33 DELETE targets in the manifest equal core's purge at the consumed
  pin, checked by the live least-privilege test.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest, plus a
  constructor for the repository catalog matcher and the fencer and purger
  wiring (planned v0.6.0, not merged; eshu-hq/eshu#11666). Core already has
  the guarded mount `MountRetireRepository`
  (`go/internal/query/admin/retirement/handler.go:88-95` at `5170221d7359`),
  in an internal package.
- The owner's purge-authority decision (README, Owner decisions 3).
- The route-level deadline design (above).

## Owner decisions

- Purge authority across 33 DELETE targets and the scope cascade: grant it,
  redesign it, or name a carve-out (README, Owner decisions 3).
- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- `LOCK TABLE` and DELETE authority from the API tier (README, Owner
  decisions 4).

## Unverified

- No test, build or live database run backs this record.
- The purge manifest is the 33 DELETE statements plus the cascade. The FK
  cascade set, the key-sidecar tables that `factkeys.DeleteGenerations`
  prunes, the two derive lock statements (infra inventory and config
  artifact), and the derived-scope ledger reads
  (`go/internal/storage/postgres/repository_retirements_purge.go:276-279`)
  were not read.
- Whether the privilege needed for an FK cascade is the cascading role's or
  the table owner's.
- Which database handle the repository catalog matcher reads in the
  satellite. Core derives it from the same writer database
  (`go/internal/query/serve_router.go:96-106`); the coreserve
  constructor is not decided, and this belongs in the eshu-hq/eshu#11666
  needs. The matcher's SQL was not read.
- How an operator abandons an open tombstone whose key is lost.
