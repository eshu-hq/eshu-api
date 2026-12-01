# #329 reindex

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/reindex` |
| Census row | #329 (`census:280`) |
| Leaf issue | eshu-hq/eshu-api#329 |
| Wave | 5, the D7 four (eshu-hq/eshu#11759 closed by PR eshu-hq/eshu#11783) |
| Core pin | eshu-hq/eshu `6a415f553821` |
| Manifest pin | eshu-hq/eshu `ff8dd3c7b7a7` (the consumed parent; `reindexGrants`, `go/internal/core/admin/mutation/reindex.go:66-99`, and `replayLedgerGrants`, `go/internal/core/admin/mutation/replay_ledger.go:16-29`) |
| Consumed pin | coreserve v0.4.1 (`go.mod:8`), parent eshu-hq/eshu `ff8dd3c7b7a7` (`go.mod:36`) |

Status: lane merged dark (eshu-hq/eshu-api#329; see Lane below). It
authorizes no enablement and no writer credential. "Tables and verbs"
holds core's manifest at the manifest pin, which core's registry exports
through coreserve v0.4.1: the registry lists ten operations, #336, #320,
#331, #330, #328, #327, #318, #323, #334 and #329
(`go/internal/core/admin/mutation/operation.go:29-57` at
`ff8dd3c7b7a7`), so this operation shipped in v0.4.1, not the planned
v0.5.0. Every core citation in this record was re-read at
`ff8dd3c7b7a7` for this lane: `go/internal/core/admin/mutation/`,
`go/internal/query/admin/reindex.go`,
`go/internal/query/admin/reindex_repository.go`,
`go/internal/query/admin/reindex_admission.go`,
`go/internal/query/admin/idempotency_key.go`,
`go/internal/query/admin/server_failure.go`,
`go/internal/storage/postgres/maintenance/requests.go`,
`go/internal/storage/postgres/maintenance/repository_reindex.go` and
`go/internal/query/admin/mutation_mounts.go`. Citations of other core
files are source reads at the core pin. Common rules, the common harness
and the common lane proof are in [README.md](README.md).

## Today

- Flag off (the default), as before: the route is one of four in
  `d7Routes` (`api/d7.go:38-49`), registered inside `RequireAuth` with
  its slash twin (`api/router.go:85-88`), and forwards to core after the
  all-scopes authorizer (`api/d7.go:126-149`).
- Core records a reindex watermark and answers 202. With the default
  `workspace` scope it upserts one fleet watermark for the `repository`
  ingester; with `scope: repository` and 1 to 100 selectors it resolves
  each selector through the repository catalog
  (`go/internal/query/content_reader_repository_catalog.go:147-175`) and
  upserts one watermark per git default-branch scope
  (`go/internal/query/admin/reindex.go:41-64`,
  `go/internal/query/admin/reindex_repository.go:50-88`). The effect is
  asynchronous in the ingesters.
- The optional `Idempotency-Key` header is claimed on the shared
  `admin_replay_requests` ledger and core writes allow and deny audit
  events (`go/internal/query/admin/reindex_admission.go:63-85`).

## Core handler and store

- Handler: `go/internal/query/admin/reindex.go:48-97` (fleet); claim
  before the mutation (`go/internal/query/admin/reindex.go:67-82`);
  repository scope `go/internal/query/admin/reindex_repository.go:54-133`
  (resolve every selector before the claim, `:64-88`; duplicate handling
  `:90-104`).
- Fleet store: `go/internal/storage/postgres/maintenance/requests.go:69-80`
  (one upsert, `GREATEST` with the database clock, never moves backward).
  Repository store:
  `go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`
  (one statement for every scope, deduplicated and locked in `scope_id`
  order; a duplicate inside one statement fails with SQLSTATE 21000, and
  two writers locking overlapping rows in different orders deadlock with
  40P01).
- Catalog matcher: core's `stores.content` reader
  (`go/internal/query/serve_adapters_data.go:275`,
  `go/internal/query/serve_adapters_data.go:301`); the satellite passes
  the lane's single writer pool as the reader's database
  (`MountReindex`, `go/internal/core/admin/mutation/reindex.go:34-56`),
  so no second handle and no satellite SQL.
- In-handler gate: `RequireSharedPrincipal` behind every per-route mount
  (`go/internal/query/admin/mutation_mounts.go:100-105`); a non-shared
  class is refused before the body is read.
- Admission pin: `go/internal/query/admin/reindex_admission.go:63-85`.

## Tables and verbs

Core's data, exported as `coreserve.AdminMutationOperations()` (row
`coreserve.AdminMutationReindex`) and never copied into satellite code.
Basis: core's committed live proof `TestReindexLeastPrivilegeLive`
(`go/internal/core/admin/mutation/reindex_live_test.go:31`: trigger
accounting, sufficiency in three plan modes, per-unit necessity, denials)
was read, not run here. The satellite measured sufficiency of exactly
these rows through the lane (Lane, Proof) and the probe's refusal of one
missing unit.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `runtime_ingester_control` | INSERT | `ingester`, `reindex_request_requested_at`, `reindex_request_status`, `updated_at` | the fleet watermark upsert `ON CONFLICT DO UPDATE` with `GREATEST` and RETURNING |
| `runtime_ingester_control` | SELECT | `ingester`, `reindex_request_requested_at` | the upsert's `COALESCE` read and RETURNING |
| `runtime_ingester_control` | UPDATE | `reindex_request_claimed_at`, `reindex_request_completed_at`, `reindex_request_error`, `reindex_request_requested_at`, `reindex_request_status`, `updated_at` | the upsert's conflict path |
| `ingestion_scopes` | SELECT | `payload`, `scope_id`, `scope_kind` | the repository catalog match |
| `repository_reindex_requests` | INSERT | `requested_at`, `scope_id` | the per-repository watermark upsert `ON CONFLICT DO UPDATE` |
| `repository_reindex_requests` | SELECT | `requested_at`, `scope_id` | the upsert's RETURNING |
| `repository_reindex_requests` | UPDATE | `requested_at` | the upsert's conflict path |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim `INSERT ... ON CONFLICT DO NOTHING` |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the duplicate-key read |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

Eleven rows, 34 units (33 columns plus schema USAGE). The three
`admin_replay_requests` rows are the ledger shared with replay (#331)
(`go/internal/core/admin/mutation/replay_ledger.go:6-15`): a key one
operation used answers 409 on the other, measured here in both directions
(Lane, Proof). Audit events add INSERT on `governance_audit_events`
through the separate audit role (README, Role and grant discipline).

The `ingestion_scopes` SELECT row is a residual, not only a lookup
privilege. Measured as the reindex role:
`SELECT payload FROM ingestion_scopes LIMIT 1` is allowed (SQLSTATE
empty). Core states the same residual as an owner decision: the catalog
matcher reads the whole payload of every scope
(`go/internal/core/admin/mutation/reindex.go:58-65`, owner decision O3).
README Owner decisions 7 stays open.

## Transaction and locks

- Fleet: one autocommit upsert
  (`go/internal/storage/postgres/maintenance/requests.go:69-80`). The
  watermark comes from the database clock and never moves backward, so
  concurrent requests and replicas with skewed clocks cannot lower it.
- Repository: all selectors resolve first and nothing is recorded unless
  every one resolves to exactly one git default-branch scope
  (`go/internal/query/admin/reindex_repository.go:64-88`); then one
  upsert statement covers every scope, deduplicated and locked in
  `scope_id` order
  (`go/internal/storage/postgres/maintenance/repository_reindex.go:27-39`).
  The satellite adds no lock, cap, retry or dedup.
- Conflict domain: a fleet upsert never blocks a repository upsert (two
  tables); concurrent fleets serialize on the one ingester row without
  lowering the watermark. Measured: 40 concurrent fleet posts over two
  replicas never moved the watermark backward, and reversed-order
  overlapping repository lists recorded with zero 40P01 (Lane, Proof).
- Reindex races refinalize on the same `repository_reindex_requests`
  rows: refinalize writes the same shape of row
  (`go/internal/storage/postgres/rebuild/reset/delta_active.go:13-29`).
  Not run (Blocked on).

## Idempotency and ledger

- The key is optional (`Idempotency-Key`, 1 to 255 visible ASCII bytes
  after trimming). Absent, the request runs as before and claims nothing:
  the fleet upsert never lowers the watermark and the repository path
  records nothing unless every selector resolves
  (`go/internal/query/admin/reindex_admission.go:63-77`).
- An invalid header answers 400 with a deny event and never falls back to
  keyless (`go/internal/query/admin/idempotency_key.go:72-97`).
- With a key the request claims it on the shared ledger in one autocommit
  statement before any watermark commits. A same-key retry answers the
  recorded watermarks, a concurrent same-key request answers 409
  in progress, and a key reused for a different request answers 409. A
  failed mutation or finalize leaves the key `in_progress` with no expiry
  (`go/internal/query/admin/reindex_admission.go:63-85`).
- A repository-scoped request resolves every selector before the claim,
  so its all-or-nothing 400
  (`repository_reindex_refused_unresolved_selectors`) leaves the key
  unconsumed, and a keyed request on an instance with no admin store
  answers 503
  (`go/internal/query/admin/reindex_admission.go:74-78`).
- The fingerprint covers the ingester, the scope, and the repository
  selectors trimmed, sorted and deduplicated: order and repeats do not
  change which watermarks are recorded
  (`go/internal/query/admin/idempotency_key.go:244-256`).
- A satellite-side key table, dedup cache or single-flight is forbidden
  (`contracts/d7-admin-four.md:111-114`).

## Audit ordering

- Denials before the claim: an invalid key
  (`reindex_refused_invalid_idempotency_key`); every unresolved selector
  (`repository_reindex_refused_unresolved_selectors`, one event per
  refused request). Decode failures (bad JSON, unknown field, trailing
  data, `force: false`, bad ingester, bad scope, fleet with
  `repositories`, 0 or 101 or blank selectors), the host 401 and the
  library-mux 404 append nothing.
- `reindex_accepted` (fleet) and `repository_reindex_accepted` (per
  repository scope) are appended after the ledger finalize, after the
  commit, on the detached finalize context
  (`go/internal/query/admin/idempotency_key.go:157-182`). A completed
  duplicate records `reindex_idempotent_replay` for either scope; a
  different fingerprint records `reindex_idempotency_key_reused`.
- A failed finalize answers 500 with no accepted event. A failed mutation
  appends nothing.
- Audit is not transactional with the reindex and a nil appender drops
  events (README, Audit).

## Deadlines and drain

- One autocommit upsert, plus up to 100 catalog lookups on the repository
  scope. Inside the 45 s write timeout (`cmd/eshu-api/main.go:156`)
  unless the catalog lookups are slow.
- For keyed requests only, the ledger strand risk applies. SIGTERM no
  longer strands a key: eshu-api drains first (README, Cross-cutting
  risks). A SIGKILL, OOM kill or node loss between claim and finalize
  still does, a forced close cancels a mutation that has not committed,
  and ledger rows never expire
  (`go/internal/query/admin/finalize.go:27-35`).
- The pool sets no `statement_timeout`; a role-level `statement_timeout`
  belongs to provisioning (Blocked on).

## Contention proof

Added to the common harness:

- Concurrent fleet requests never lower the watermark; two replicas with
  writer and audit pools of 4, 40 fleet posts across 8 clients: 0
  failures, the watermark monotonic. Measured (Lane, Proof).
- Reversed-order overlapping repository lists: zero 40P01, all seven
  scopes recorded once. Measured.
- A reindex racing a refinalize that writes the same `repository_reindex_requests`
  rows: zero 40P01. Not run.
- Keyed: the same key across two replicas gives one execution plus
  replays. Measured: one fresh 202, the rest in-progress 409 (the test
  also accepts a completed duplicate 200).

## Lane proof

The common lane proof applies. Operation-specific additions:

- The 202 bodies for both scopes, the 400 for an unresolved selector,
  the unknown-field rejection and the nil-DB 503s match core. The
  repository catalog matcher in the ON lane resolves the same
  repositories as core: the differential against a reference
  `MountAdminReindex` mux answers JSON-equal bodies modulo
  `requested_at`, identical written scope-id sets, and monotonic
  watermarks.
- The seven matcher forms (`repo_id`, scope id, `name`, `repo_name`,
  `repo_slug`, `path`, `local_path`) each resolve one git
  default-branch scope; non-git and non-`repository` scopes, ambiguous
  and unknown selectors refuse with nothing recorded and the key
  unconsumed.
- The optional-key behavior and the audit events match core at the
  consumed pin.

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497) on the #330 pattern
([330-reopen.md](330-reopen.md), Lane). Files:
`cmd/eshu-api/admin_mut_reindex_boot.go` (the wirer, registered from
`init`), its hermetic tests `admin_mut_reindex_boot_test.go` and
`admin_mut_reindex_guard_test.go`, and the live proof
`cmd/eshu-api/admin_mut_reindex_live_test.go`,
`cmd/eshu-api/admin_mut_reindex_live_cases_test.go`,
`cmd/eshu-api/admin_mut_reindex_live_repo_test.go` and
`cmd/eshu-api/admin_mut_reindex_live_db_test.go`. It reuses the shared
two-pass boot (`cmd/eshu-api/admin_mutation_boot.go`), pools
(`cmd/eshu-api/admin_mutation_pools.go`), probe policy
(`cmd/eshu-api/admin_mutation_probe.go`) and the #336, #331 and #330
test helpers unchanged; no existing file changed.

- Flag `ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE`
  (`api.AdminMutationComputeEnvVar`), read once at boot. Off: no pool, no
  probe, today's forward byte for byte on the route, its slash twin and the
  `/api/v1` alias.
- On: one writer pool on `ESHU_API_ADMIN_WRITE_REINDEX_DSN`
  (`ESHU_API_ADMIN_WRITE_REINDEX_MAX_CONNS`, default and minimum 2, pool label
  `admin_mutation_reindex`) and the shared governance audit pool on
  `ESHU_API_ADMIN_WRITE_AUDIT_DSN`, two logins.
- Boot probe: the writer role against the reindex row of
  `AdminMutationOperations` (11 rows), the audit role against
  `GovernanceAuditAppendGrants`; both also hold
  `AdminMutationSchemaProbeGrants`. Only compatible serves; unknown,
  incompatible and failed are missing pieces (local 503).
- Seams: `wireReindex` is `wireReindexWith(deps, adminMutationManifest,
  coreserve.MountAdminReindex)`. The manifest lookup and the mount are
  arguments, not package variables, so the hermetic tests run in parallel
  and change no package state. A registry miss is the only boot refusal;
  a nil Writer, Audit or Probe seam, a missing pool, a failed probe, a nil
  appender or a mount error is a missing piece.
- The handler is `coreserve.MountAdminReindex` on its own mux, behind
  `RequireSharedPrincipal`; the host injects
  `coreserve.ContextWithSharedAuthContext` after `RequireAuth` accepts the
  shared key. `TestReindexLaneMountKeepsCoreGuard` proves the guard: with
  no shared context, core's guard 503 and zero store contacts; with it,
  the same counting store is reached.
- Statements per request (core's), on the writer pool: the catalog match
  (`ingestion_scopes`) and, for a keyed request, the ledger claim
  (`INSERT ... ON CONFLICT DO NOTHING`, then a SELECT of the existing row
  on conflict); the fleet upsert (`runtime_ingester_control`) or the one
  repository upsert statement (`repository_reindex_requests`); the
  finalize UPDATE on the detached 2 s context. Audit appends go through
  the audit pool and are never transactional with the mutation.

Proof (measured, 2026-12-01, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `ff8dd3c7b7a7`):
`TestAdminMutationReindexLive` in the live-postgres CI job, roles built
only from `Grant.Statement`, schema USAGE revoked from PUBLIC. The serves
boot turns on the reindex and replay lanes together (reindex writer,
replay writer and audit role; three probe passes). In `force_generic_plan`,
`force_custom_plan` and `auto` (asserted with `current_setting`):

- Fleet `{}`: 202 with `ingester` `repository`, `scope` `workspace`,
  `force` true and a `requested_at` that parses as RFC 3339; the stored
  watermark equals the answered one and never moves backward. Keyless:
  202, watermark advances. Same key: 202 `duplicate` true, the recorded
  watermark. Same key with a repository body: 409 `Idempotency-Key was
  already used with a different request`.
- Repository by name: 202, one entry with the payload `repo_id` and the
  git scope id, one `repository_reindex_requests` row. Same key: 202
  `duplicate` true with the recorded entries. Same key route and `/api/v1`:
  202 duplicates.
- Bad JSON, unknown field, trailing data, `force: false`, bad ingester,
  bad scope, fleet with `repositories`, 0/empty/blank selectors, unknown,
  ambiguous and non-git selectors: 400, none consumes its key, the
  watermark unmoved. Wrong shared key: host 401. Slash twin: library mux
  404.
- Shared ledger, both directions: a replay-completed key on reindex answers
  409 `Idempotency-Key was already used with a different request`; a
  reindex-completed key on replay answers 409 with
  `different replay parameters`.
- Repository-scope parity through the lane: each of the seven matcher
  forms resolves its own scope (202, one row, the payload `repository_id`);
  non-git scope 400 `not a git default-branch repository`, non-`repository`
  kind and unknown selectors 400 `no repository matched`, ambiguous 400
  `matched multiple repositories` with sorted ids; mixed good/bad lists
  400 naming every problem with zero rows and the key unconsumed;
  selector-form dedup and reversed input record one row with entries
  sorted by scope id; trimmed selectors resolve; 1 and 100 selectors
  pass. The reference-mount differential answers JSON-equal bodies modulo
  `requested_at`.
- Keyed repository contract: fresh and duplicate 202s, fingerprint 409,
  invalid header 400, unresolved-then-same-key 202.
- Audit deltas, actor class `shared_token`: `reindex_accepted` 2,
  `repository_reindex_accepted` 1, `reindex_idempotent_replay` 4,
  `reindex_idempotency_key_reused` 2,
  `repository_reindex_refused_unresolved_selectors` 3, plus
  `replay_accepted` 1 and `replay_idempotency_key_reused` 1; the decode
  400s, the 401 and the 404 append nothing.
- Metrics on `GET /metrics` per boot:
  `eshu_api_admin_mutation_lane_total{operation="reindex"}` ok 7, rejected
  16, failed 0,
  `eshu_api_db_pool_max_open_connections{pool="admin_mutation_reindex"}` 2.
- Denied as 42501 (positive control passes): the writer on the upsert's
  other columns of `runtime_ingester_control` and on `INSERT`/`UPDATE` of
  `fact_work_items`, `repository_reindex_requests` scope moves, `UPDATE` of
  `ingestion_scopes` payload, any `admin_replay_requests` write and any
  `governance_audit_events` access (real columns the manifest does not
  grant, confirmed in `information_schema` first). The audit role on
  `ingestion_scopes`, `fact_work_items`, `admin_replay_requests` and
  `repository_reindex_requests`. The residual read of `payload` is allowed
  (Tables and verbs).
- Fail closed (local 503, watermark unmoved, no ledger row, no audit
  row): the `ingestion_scopes` SELECT(`payload`) unit removed (`schema
  probe for the reindex writer role: incompatible
  (privilege_missing=1)`), a superuser writer login (`failed
  (reason=connect_superuser)`), an audit role without the probe rows,
  either DSN absent; one login for both pools refuses the boot.
- Grant revoked after boot (the probe cannot see it), no role name or
  password in any body, no audit row, `postgres.store.error` with SQLSTATE
  42501 in the log: SELECT(`payload`) on `ingestion_scopes` answers 500
  `repository reindex selector lookup failed` before the claim with the
  fleet path still serving, no ledger row, a retry 500 and `failed` 2.
  UPDATE(`reindex_request_requested_at`) on `runtime_ingester_control`
  and UPDATE(`requested_at`) on `repository_reindex_requests` each answer
  500 (`reindex request failed`, `repository reindex request failed`)
  with the key `in_progress`, a retry 409 and `failed` 1.
  UPDATE(`completed_at`) on `admin_replay_requests` answers 500 `reindex
  applied but recording its idempotency outcome failed` with the mutation
  committed, the key `in_progress`, a retry 409 and `failed` 1.
- OFF with both DSNs set: forwarded to core, no pool, no watermark or row
  change.
- Two replicas, writer and audit pools of 4, fleet posts over 8 clients:
  64 requests, 0 failures, 0 deadlocks, the watermark monotonic, one
  accepted audit row per 200. One key posted 8 times across both replicas:
  one fresh 200 and seven in-progress 409 (the test also accepts a
  completed duplicate 200).
- Mutation checks: mounting `coreserve.MountAdminReplay` in `wireReindex`
  fails the ON hermetic test (restored).

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` set at provisioning: the pool sets none.
- The `ingestion_scopes` SELECT(`payload`) residual (Tables and verbs;
  README, Owner decisions 7).
- A keyed request that waits on a claimed key answers 409 and the first
  request's key stays `in_progress` after a SIGKILL between claim and
  finalize; the caller needs a new key. This is core's behavior; the
  satellite adds no retry or cap.
- Reindex against refinalize (#328) on the same
  `repository_reindex_requests` rows, and against a live ingester claim
  loop (Contention proof): the satellite has no claim loop, so this needs
  a core actor or a cited core proof.
- Re-probe without a restart, as for #336.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Open: the `ingestion_scopes` whole-payload read residual (README, Owner
  decisions 7). Measured: the role reads `payload` on any scope row; it
  cannot write it.
- Decided by the lane: ON requires a non-nil audit appender (README, Lane
  gate), as for #336, #331 and #330.
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- Reindex against refinalize (#328) on the same scope rows; a live
  ingester claim loop; a mixed-fleet core actor.
- A replica SIGKILL between claim and finalize; whether any operator
  procedure clears a stranded `in_progress` key (ledger rows never expire,
  eshu-hq/eshu#11765).
- PostgreSQL versions other than 18.7; the cold corebootstrap cost on the
  CI runner for a fourth scratch database (local warm run 2.4 s).
