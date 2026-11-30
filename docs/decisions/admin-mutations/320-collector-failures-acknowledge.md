# #320 collector-failures/acknowledge

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/collector-failures/acknowledge` |
| Census row | #320 (`census:276`) |
| Leaf issue | eshu-hq/eshu-api#320 |
| Wave | 2, after #336 |
| Core pin | eshu-hq/eshu `6a415f553821` (the record's first source read) |
| Manifest pin | eshu-hq/eshu `f0b5ae9a3661`, the consumed parent |
| Consumed pin | coreserve v0.3.0 (`go.mod:7`), parent eshu-hq/eshu `f0b5ae9a3661` (`go.mod:35`) |

Status: lane merged dark (eshu-hq/eshu-api#320; see Lane below). It
authorizes no enablement and no writer credential. Every core citation in
this record is at the consumed parent `f0b5ae9a3661`, re-read for the lane;
the line numbers of the first source read at `6a415f553821` are replaced.
"Tables and verbs" holds core's exported manifest. `(measured)` marks a
value this repository's live proof asserts. Common rules, the common harness
and the common lane proof are in [README.md](README.md).

## Today

- Flag off (the default), as before: the route is registered inside
  `RequireAuth` with its slash twin (`api/native_singles.go:51-52`) and
  forwards to core after the all-scopes authorizer
  (`api/terminalfailure.go:68-73`).
- Core records an operator acknowledgement of the newest unresolved
  `failed_terminal` row of one collector instance and scope. Key and reason
  are mandatory. A refusal before the claim leaves its key unconsumed
  (`go/internal/query/admin/acknowledgement/handler.go:153-255`).
- Flag on: the lane below runs core's own handler in eshu-api.

## Core handler and store

- Handler: `go/internal/query/admin/acknowledgement/handler.go:153-255`;
  pre-claim refusals `:168-192`, with the in-handler gate (Mode set and not
  all-scopes is refused; a shared key always passes) at `:188-192`; resolve
  `:201-208`; claim `:210-222`; the acknowledgement transaction call
  `:224-234`; finalize and the accepted audit `:236-254`; duplicate handling
  `respondDuplicate` `:260-286`; the audit event `record` `:346-366`.
- Store-error mapping:
  `go/internal/query/admin/acknowledgement/refusals.go:39-71`.
- Mount: `Mount` registers the acknowledge route and the two read routes of
  rows #321 and #322 together (`handler.go:113-117`); `MountAcknowledge`
  registers only the acknowledge route, behind `admin.RequireSharedPrincipal`
  (`handler.go:119-128`).
- coreserve v0.3.0 exports the operation ID
  `AdminMutationCollectorFailuresAcknowledge` (`go/coreserve/mutation.go:78`),
  the manifest through `AdminMutationOperations` (`mutation.go:92-94`) and
  `MountAdminCollectorFailuresAcknowledge` (`mutation.go:132-134`). The
  mount builds its own store and ledger over `deps.DB`:
  `pgstorage.NewProjectedTerminalFailureAckStore(writer, writer)` and
  `query.NewPostgresAdminStore`
  (`go/internal/core/admin/mutation/acknowledge.go:38-43`), so the lane
  wires no store constructor.
- Store: `go/internal/storage/postgres/collector_terminal_failure_ack.go`;
  target query `:177-196`, upsert `:203-217`, `Acknowledge` `:269-307`,
  `resolveTarget` `:312-347`. The instance read is the projected
  primary-key read
  (`go/internal/storage/postgres/collector_terminal_failure_projected.go:46-48`,
  `:82-114`), never the configuration-derived read; the role never reads
  `configuration`.
- Ledger: `go/internal/query/admin/store/idempotency.go`; claim `:20-86`,
  complete `:91-128`.

## Tables and verbs

Source: `collectorFailuresAcknowledgeGrants`,
`go/internal/core/admin/mutation/acknowledge.go:56-93`. Core's committed
proof is `TestCollectorFailuresAcknowledgeLeastPrivilegeLive`
(`go/internal/core/admin/mutation/acknowledge_live_test.go:59`). Here the
role built from these rows plus the probe rows serves every answer in all
three plan modes (measured); per-unit necessity rests on core's proof and
is not re-measured.

| Object | Privilege | Columns | Needed by (read) |
| --- | --- | --- | --- |
| schema `public` | USAGE | none | name lookup for every statement |
| `collector_instances` | SELECT | `collector_kind`, `deactivated_at`, `enabled`, `extension_hosted`, `instance_id`, `projection_current`, `scan_interval_ns` | the projected instance read |
| `workflow_work_items` | SELECT | `collector_instance_id`, `collector_kind`, `last_failure_class`, `last_failure_operation`, `scope_id`, `status`, `updated_at`, `work_item_id` | the target read and its resolved-by probe |
| `collector_terminal_failure_acknowledgements` | INSERT | `acknowledged_at`, `actor_class`, `actor_id_hash`, `collector_instance_id`, `collector_kind`, `correlation_id`, `failure_at`, `failure_class`, `reason`, `scope_id`, `work_item_id` | the upsert |
| `collector_terminal_failure_acknowledgements` | SELECT | the same 11 columns | `ON CONFLICT DO UPDATE` reads every `EXCLUDED` column |
| `collector_terminal_failure_acknowledgements` | UPDATE | `acknowledged_at`, `actor_class`, `actor_id_hash`, `correlation_id`, `failure_at`, `failure_class`, `reason`, `work_item_id` | the conflict update |
| `admin_replay_requests` | INSERT | `created_at`, `idempotency_key`, `request_fingerprint`, `status` | the ledger claim |
| `admin_replay_requests` | SELECT | `idempotency_key`, `replayed_count`, `request_fingerprint`, `status`, `work_item_ids` | the existing-row read of a losing claim |
| `admin_replay_requests` | UPDATE | `completed_at`, `replayed_count`, `status`, `work_item_ids` | the finalize |

9 rows, 59 units (measured: the manifest pin test and the live run).
Audit events add the separate audit role (README, Role and grant
discipline): `GovernanceAuditAppendGrants`, 3 rows and 17 units. Core states
no trigger fires on either written table (`acknowledge.go:48-55`); not
re-measured here.

## Transaction and locks

Statements per request, all core's, in order:

1. The projected instance SELECT on `collector_instances` by primary key,
   autocommit.
2. The target SELECT on `workflow_work_items` with the `NOT EXISTS`
   resolved-by probe, autocommit.
3. The ledger `INSERT ... ON CONFLICT (idempotency_key) DO NOTHING
   RETURNING` on `admin_replay_requests`, and for a loser the existing-row
   SELECT.
4. One READ COMMITTED transaction on one connection: 1 and 2 again, then the
   upsert `ON CONFLICT (collector_kind, collector_instance_id, scope_id) DO
   UPDATE` on `collector_terminal_failure_acknowledgements`, commit
   (`collector_terminal_failure_ack.go:269-307`). The actor class, actor
   hash and correlation id are written in the row inside that transaction.
5. The ledger UPDATE finalize on a detached 2 s context
   (`go/internal/query/admin/finalize.go:36-42`).
6. The audit `INSERT ... ON CONFLICT (event_id) DO NOTHING` on the audit
   pool.

No row lock is taken on `workflow_work_items` or `collector_instances`. At
most one writer connection is held at a time per request, so the default
ceiling of 2 cannot self-deadlock. Concurrent keys on one target serialize
only on the acknowledgement row's conflict update.

## Idempotency and ledger

- Key and reason are mandatory; the pre-claim refusals answer 400 before
  any store contact (`handler.go:168-192`).
- The target resolves before the claim (`handler.go:201-208`). So "409 on a
  key another operation used" holds only when the target resolves: a used
  key sent for a scope with no failure answers 422 and the key stays as it
  was (measured). A ledger row with a foreign fingerprint answers 409 with
  audit `ack_idempotency_key_reused` (`handler.go:270-273`; measured, and
  measured for a key from target A reused on a second acknowledgeable
  target B).
- Claim, then the transaction, then finalize (`handler.go:210-254`). A race
  refusal after the claim consumes the key and answers with the
  consumed-key fields (`refusals.go:42-64`).
- A claim failure and a finalize failure answer 500 with no audit
  (`handler.go:212-218`, `:240-245`). A store fault in the transaction
  appends `ack_failed` and answers 500 (`refusals.go:67-69`). The 409
  "already in progress" answer appends no audit and moves no counter
  (`handler.go:275-278`). Each leaves the ledger row `in_progress`; a retry
  with the same key answers 409.
- Two keys on the same target both commit; one acknowledgement row remains
  with the last writer's reason (measured).
- The `admin_replay_requests` ledger is shared with replay (#331) and
  reopen (#330); a key one of them used answers 409 here once the target
  resolves. The ledger row never expires
  (`go/internal/query/admin/finalize.go:27-35`).

## Audit ordering

- Refusals audit before any claim: `ack_refused_invalid_request`,
  `ack_refused_missing_reason`, `ack_refused_missing_idempotency_key`,
  `ack_refused_unauthorized`, `ack_refused_instance_not_found`,
  `ack_refused_no_terminal_failure`, `ack_idempotency_key_reused`
  (`handler.go:168-192`, `refusals.go:39-71`, `handler.go:270-273`).
  Bad JSON appends nothing.
- The accepted event `ack_recorded` is appended after the ledger finalize,
  after the commit, on the detached 2 s context (`handler.go:236-254`). A
  completed duplicate records `ack_idempotent_replay` (`handler.go:279-281`).
- Every event is `admin_recovery_action` with actor class `shared_token`
  through the lane and carries hashes only: no audit row text contains the
  instance id, the scope id or the reason (measured; `handler.go:346-366`).
- Audit is not transactional with the upsert (README, Audit).

## Deadlines and drain

- One short transaction plus three autocommit statements; well inside the
  relay bound of 30 s (`api/dispatch.go:46`) and the 45 s write timeout
  (`cmd/eshu-api/main.go:156`). The lane has no deadline of its own.
- Finalize and the accepted audit run on a detached 2 s context, so a client
  cancel after the commit cannot strand the key
  (`go/internal/query/admin/finalize.go:36-42`).
- eshu-api drains on SIGTERM (README, Cross-cutting risks). A SIGKILL, OOM
  kill or node loss between claim and finalize still strands the key, a
  forced close at the end of the drain budget cancels a mutation that has
  not committed, and ledger rows never expire.

## Contention proof

- Same key from two replicas (measured): exactly one acknowledged, the rest
  duplicate 200 or 409 in progress, zero 5xx, `ack_recorded` +1 and one
  `ack_idempotent_replay` per duplicate.
- Different keys on the same target (measured): all acknowledged, one
  acknowledgement row, one `ack_recorded` per key, every ledger row
  completed, zero deadlocks; run while a fixture writer (not core's failure
  writer) holds the scope's `workflow_work_items` row locks: zero 5xx, zero
  40P01.
- Not reproducible through the mount (Unverified): deactivation or
  resolution between the resolve and the transaction (post-claim 404 or
  422 with the key consumed), and a SIGKILL between claim and finalize.

## Lane proof

The common lane proof applies (README). Operation-specific additions:

- The ON lane mounts acknowledge only (`MountAcknowledge`), so the two read
  routes keep their current lane.
- The refusal reason codes and the `ack_recorded` event match core: the
  lane runs core's handler.
- The fail-closed 500 for an instance whose projection is not current is
  core's answer, not a satellite check (see Blocked on).

## Lane

Built dark on the S3 host (eshu-hq/eshu-api#497), the #336 pattern. File:
`cmd/eshu-api/admin_mut_collector_failures_acknowledge_boot.go` (the
wirer, registered from `init`). It reuses `cmd/eshu-api/admin_mutation_pools.go`
(writer and audit pools), `cmd/eshu-api/admin_mutation_probe.go` (boot
probe policy) and the host's two-pass boot in
`cmd/eshu-api/admin_mutation_boot.go` unchanged.

- Flag `ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE`,
  read once at boot. Off: no pool, no probe, today's forward byte for byte.
- On: one writer pool on
  `ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN` (ceiling
  `..._MAX_CONNS`, default 2, minimum 2) and the shared governance audit
  pool on `ESHU_API_ADMIN_WRITE_AUDIT_DSN`. One role, one pool for the store
  and the ledger (`acknowledge.go:40-42`). The writer pool's
  `eshu_api_db_pool_*` label is
  `admin_mutation_collector_failures_acknowledge` (measured). With the
  retire lane on too, the retire writer, this writer and the audit pool must
  be three different logins or the boot refuses.
- Boot probe: the writer role against the `AdminMutationOperations` row
  (9 rows, 59 units), the audit role against `GovernanceAuditAppendGrants`;
  both also hold `AdminMutationSchemaProbeGrants`. Only compatible serves;
  unknown, incompatible and failed are the local 503.
- The handler is `coreserve.MountAdminCollectorFailuresAcknowledge` on its
  own mux, behind `RequireSharedPrincipal`, with the host injecting
  `ContextWithSharedAuthContext` after the shared key passes.
  `TestCollectorFailuresAcknowledgeLaneMountKeepsCoreGuard`
  (`cmd/eshu-api/admin_mut_collector_failures_acknowledge_guard_test.go`)
  pins core's guard: with no shared context, core's 503 answers before any
  store contact or audit event; the paired run reaches the store and
  records `ack_failed`.
- ON requires the audit appender (README, Lane gate), as for #336.
- Per boot: at most three read-only SELECTs per probed role.

Proof (measured, 2026-11-29, PostgreSQL 18.7, scratch database
bootstrapped by corebootstrap at `f0b5ae9a3661`, 1.3 s warm):
`TestAdminMutationCollectorFailuresAcknowledgeLive`
(`cmd/eshu-api/admin_mut_ack_live_test.go`,
`cmd/eshu-api/admin_mut_ack_live_cases_test.go`) in the live-postgres CI
job, roles built only from `Grant.Statement`, schema USAGE revoked from
PUBLIC. In `force_generic_plan`, `force_custom_plan` and `auto` (asserted
with `current_setting`), seeded like coreserve v0.3.0's
`collector_failure_postgres_test.go` with `projection_current` TRUE:

- 200 acknowledged (`ack_recorded`; ledger row completed, replayed_count 1,
  8 outcome strings; acknowledgement row actor class `shared_token`); 200
  duplicate on the same key and over `/api/v1` (`ack_idempotent_replay`,
  same acknowledgement object); a second key 200 acknowledged, one row with
  the last reason.
- 409 `ack_idempotency_key_reused` for the key reused on a second
  acknowledgeable target and for a foreign-fingerprint ledger row; 422 for
  that key on a scope with no failure.
- 400: bad JSON (no audit), missing ids and a 513-character reason
  (`ack_refused_invalid_request`), missing reason, missing key. 404 unknown
  and disabled instance. 422 no failure and a 30-day-old failure, key not
  consumed (no ledger row for any refused key). 500 `ack_failed` for an
  instance whose projection is not current, with no acknowledgement and no
  ledger row. Host 401, slash twin and subpath 404, no audit. No answer
  carries the seeded `last_failure_message`.
- Per boot on `GET /metrics`:
  `eshu_dp_collector_terminal_failure_acknowledgements_total` acknowledged
  2, duplicate 2, refused 11;
  `eshu_api_admin_mutation_lane_total{operation="collector_failures_acknowledge"}`
  ok 4, rejected 14, failed 1.
- Denied as 42501 for the writer: `configuration`,
  `projection_source_sha256`, `projection_version` and any UPDATE on
  `collector_instances`; `last_failure_message`, `last_failure_status_code`,
  `SELECT *` and any UPDATE on `workflow_work_items`; DELETE and UPDATE of
  `scope_id` on the acknowledgement table; DELETE, SELECT of `created_at` and
  `completed_at`, UPDATE of `request_fingerprint` on `admin_replay_requests`;
  `fact_work_items`; `governance_audit_events`. For the audit role: the
  acknowledgement table, `admin_replay_requests` (read and insert),
  `collector_instances`, `workflow_work_items`.
- Fail closed (local 503, no row, no audit): UPDATE `completed_at` revoked
  on the ledger and SELECT `reason` revoked on the acknowledgement table
  (both `incompatible (privilege_missing=1)`), a superuser writer login
  (`failed (reason=connect_superuser)`), an audit role without the probe rows
  (`incompatible (privilege_missing=3, ledger_unread)`), either DSN absent;
  one login for both pools refuses the boot without the password.
- Contention: two boots with writer and audit pools of 4, four clients each:
  same key x8 gave 1 acknowledged, 6 duplicate, 1 in progress; distinct
  keys x8 gave 8 acknowledged over a held fixture row lock; zero 5xx, zero
  deadlocks.
- Mutation checks (not committed): mounting
  `MountAdminWorkflowRetireUnclaimed` in this wirer fails the serves legs
  (404) and three hermetic tests; skipping the writer probe fails the
  fail-closed legs (the revoked ledger unit then answers 500 "acknowledged
  but recording its idempotency outcome failed", stranding the key).

## Blocked on

Merging the lane enables nothing. Enablement waits on:

- An owner-approved writer role and audit role per environment, with a
  role-level `statement_timeout` set at provisioning: the lane has no
  deadline of its own, so a hung statement holds one of the 2 default
  connections per replica until the 45 s write timeout.
- Projection currency for every enabled instance. OFF/ON divergence
  (measured): core-api wires the configuration-derived store
  (`go/internal/query/serve_adapters_data.go:401`), so for an enabled, live
  instance whose migration 367 projection is not current the forward
  acknowledges, while the ON lane answers 500 "collector terminal failure
  acknowledgement failed", appends `ack_failed`, and writes no
  acknowledgement and no ledger row. That is fail-closed and correct, and
  the lane must not add a fallback; watch core's
  `eshu_dp_collector_instance_projection_not_current_rows` gauge at zero
  before enabling.
- Core's success log line `collector terminal failure acknowledged`
  (`handler.go:248-253`) goes to `slog.Default`: no `slog.SetDefault` exists
  in this repository and `AdminMutationDeps` has no logger. Shared with
  #336, #331 and #330.
- Re-probe without a restart: a primary outage at boot leaves the lane on
  the local 503 until the pod restarts.
- README Owner decisions 1 and 2.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Decided by the lane: ON requires a non-nil audit appender (Lane).
- Closed: one role or two for the store and the ledger. The mount builds
  both over one `*sql.DB` (`acknowledge.go:40-42`), so one role.
- Closed: whether the lane must refuse to enable before eshu-api drains on
  shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- The v0.3.0 tag commit identity (README says `945e87d9266c`).
- Post-claim race refusals (404 or 422 with the key consumed) and a SIGKILL
  between claim and finalize: not reproducible through the mount; they rest
  on core's own tests.
- Per-unit necessity of all 59 units and the no-trigger claim on the
  written tables: core's committed live proof, not re-measured here.
- Header-level OFF versus ON parity against a running core-api.
- Whether a ledger row stranded by a pod kill is cleaned by any operator
  procedure; no expiry or prune was found.
- PostgreSQL versions other than 18.7; the CI runner time of the extra
  corebootstrap run.
- The live proof runs core's internal corebootstrap command (see #336,
  Unverified).
