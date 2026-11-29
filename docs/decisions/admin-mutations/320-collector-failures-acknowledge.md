# #320 collector-failures/acknowledge

| Field | Value |
| --- | --- |
| Route | `POST /api/v0/admin/collector-failures/acknowledge` |
| Census row | #320 (`census:276`) |
| Leaf issue | eshu-hq/eshu-api#320 |
| Wave | 2, after #336 |
| Core pin | eshu-hq/eshu `6a415f553821` |

Status: source-read design record; authorizes no enablement and no writer
credential; grant manifests are source-derived and not measured. Core's
registry lists only #336
(`go/internal/core/admin/mutation/operation.go:26-37` at `5170221d7359`);
core's exported manifest and live least-privilege test replace this
record's manifest when this operation's core PR of eshu-hq/eshu#11666
merges (planned for coreserve v0.4.0; README, Library vehicle).
Common rules, the common harness and the common lane proof are in
[README.md](README.md).

## Today

- The route is registered inside `RequireAuth` with its slash twin
  (`api/native_singles.go:51-52`) and forwards to core after the all-scopes
  authorizer (`api/terminalfailure.go:68-73`).
- Core records an operator acknowledgement of the newest unresolved
  `failed_terminal` row of one collector instance and scope. Key and reason
  are mandatory. A refused request leaves its key unconsumed
  (`go/internal/query/admin/acknowledgement/handler.go:140-244`).

## Core handler and store

- Handler: `go/internal/query/admin/acknowledgement/handler.go:142-244`;
  duplicate handling `go/internal/query/admin/acknowledgement/handler.go:249-275`;
  store-error mapping
  `go/internal/query/admin/acknowledgement/refusals.go:39-71`.
- The handler's Mount registers the acknowledge route and the two read
  routes of rows #321 and #322 together
  (`go/internal/query/admin/acknowledgement/handler.go:113-117`). A
  per-operation mount for this lane must mount acknowledge only. Core added
  `MountAcknowledge`, which registers only the acknowledge route, behind
  `admin.RequireSharedPrincipal`
  (`go/internal/query/admin/acknowledgement/handler.go:119-128` at
  `5170221d7359`).
- Store: `go/internal/storage/postgres/collector_terminal_failure_ack.go:189-242`.
- Ledger: `go/internal/query/admin/store/idempotency.go:25-51` and
  `go/internal/query/admin/store/idempotency.go:106-114`.
- In-handler gate: Mode set and not all-scopes is refused
  (`go/internal/query/admin/acknowledgement/handler.go:177-181`); a shared key
  always passes.

## Tables and verbs

Source-derived and not measured; core's exported manifest replaces it
when merged.

| Table | Verbs | Reason | Citation |
| --- | --- | --- | --- |
| `collector_instances` | SELECT | instance resolve: kind match, enabled, not deactivated | `go/internal/storage/postgres/workflow_status.go:27-43` |
| `workflow_work_items` | SELECT | newest unresolved `failed_terminal` target and the resolved-by probe | `go/internal/storage/postgres/collector_terminal_failure_ack.go:112-131` |
| `collector_terminal_failure_acknowledgements` | INSERT, UPDATE, SELECT | last-writer upsert; `ON CONFLICT DO UPDATE` needs SELECT on the key columns | `go/internal/storage/postgres/collector_terminal_failure_ack.go:133-152` |
| `admin_replay_requests` | INSERT, SELECT, UPDATE | ledger claim, existing-row read and finalize | `go/internal/query/admin/store/idempotency.go:25-51`, `go/internal/query/admin/store/idempotency.go:106-114` |

Audit events add INSERT on `governance_audit_events` through the separate
audit role (README, Role and grant discipline).

## Transaction and locks

- The target read before the claim is autocommit
  (`go/internal/query/admin/acknowledgement/handler.go:194`).
- The acknowledgement itself is one READ COMMITTED transaction: re-resolve,
  upsert, commit
  (`go/internal/storage/postgres/collector_terminal_failure_ack.go:212-240`).
  The actor class, actor hash and correlation id are written in the row
  inside that transaction
  (`go/internal/storage/postgres/collector_terminal_failure_ack.go:231-234`).
- It writes only the acknowledgement row, so it shares no lock with the
  failure writers, which update claimed `workflow_work_items` rows
  (`go/internal/storage/postgres/collector_terminal_failure_ack.go:196-203`).

## Idempotency and ledger

- Key and reason are mandatory; refusals happen before the claim
  (`go/internal/query/admin/acknowledgement/handler.go:157-181`). The target
  resolves before the claim as well
  (`go/internal/query/admin/acknowledgement/handler.go:190-197`).
- Claim, then the transaction, then finalize
  (`go/internal/query/admin/acknowledgement/handler.go:199-211`,
  `go/internal/query/admin/acknowledgement/handler.go:213-223`).
  A race refusal after the claim consumes the key and answers with the
  consumed-key fields
  (`go/internal/query/admin/acknowledgement/handler.go:219-220`,
  `go/internal/query/admin/acknowledgement/refusals.go:43-53`).
- A claim whose insert committed before a cancel, a store error after the
  claim, or a failed finalize leaves the ledger row `in_progress`; a retry
  with the same key answers 409
  (`go/internal/query/admin/acknowledgement/handler.go:202-206`,
  `go/internal/query/admin/acknowledgement/handler.go:229-233`).
- Two keys on the same target both commit and the last writer's row stands
  (`go/internal/storage/postgres/collector_terminal_failure_ack.go:133-137`).
- The ledger row never expires (`go/internal/query/admin/finalize.go:27-35`).

## Audit ordering

- Refusals audit before any claim: invalid request, missing reason, missing
  key, unauthorized, instance not found, no terminal failure, key reused
  (`go/internal/query/admin/acknowledgement/handler.go:157-181`,
  `go/internal/query/admin/acknowledgement/handler.go:259-263`).
- The accepted event `ack_recorded` is appended after the ledger finalize,
  after the commit, on the detached 2 s context
  (`go/internal/query/admin/acknowledgement/handler.go:225-236`).
  A failed finalize answers 500 with no accepted event.
- A completed duplicate records `ack_idempotent_replay`
  (`go/internal/query/admin/acknowledgement/handler.go:268-269`). The
  event carries hashes only, never the reason, instance or scope
  (`go/internal/query/admin/acknowledgement/handler.go:331-355`).
- Audit is not transactional with the upsert and a nil appender drops it
  (README, Audit).

## Deadlines and drain

- One short transaction plus two autocommit statements; well inside the
  relay bound of 30 s (`api/dispatch.go:46`) and the 45 s write timeout
  (`cmd/eshu-api/main.go:156`).
- Finalize and accepted audit run on a detached 2 s context, so a client
  cancel after the commit cannot strand the key
  (`go/internal/query/admin/finalize.go:36-42`).
- SIGTERM no longer strands a key: eshu-api drains first (README,
  Cross-cutting risks). A SIGKILL, OOM kill or node loss between claim and
  finalize still does, a forced close at the end of the drain budget
  cancels a mutation that has not committed, and ledger rows never expire.

## Contention proof

Added to the common harness:

- Same key from two replicas gives exactly one claim; the loser gets 409
  in progress or a duplicate 200.
- Different keys on the same target follow the last-writer upsert, both are
  audited, and one acknowledgement row remains.
- Deactivation or resolution of the failure between the resolve and the
  transaction gives the post-claim 404 or 422 with the key consumed.
- Acknowledge against a live failure writer on `workflow_work_items`: no
  shared lock, zero 40P01.
- A replica SIGKILL between claim and finalize leaves the key `in_progress`
  and answers 409 on retry.

## Lane proof

The common lane proof applies. Operation-specific additions:

- The ON lane mounts acknowledge only, so the two read routes keep their
  current lane.
- The refusal reason codes and the `ack_recorded` event match core.
- The consumed-key 404 body matches core.

## Blocked on

- The common blockers (README, Operations): scaffolding and the coreserve
  release that exports this operation's mount and manifest (planned v0.4.0,
  not merged; eshu-hq/eshu#11666). Core already has the guarded mount
  `MountAcknowledge`
  (`go/internal/query/admin/acknowledgement/handler.go:119-128` at
  `5170221d7359`), in an internal package.
- An owner-approved writer role for this operation.

## Owner decisions

- Writer credential in the internet-facing pod, and enabling before P5 is
  green (README, Owner decisions 1 and 2).
- Closed: whether the lane must refuse to enable before eshu-api drains
  on shutdown. Drain is unconditional in the binary since PR
  eshu-hq/eshu-api#507.

## Unverified

- No test, build or live database run backs this record.
- Whether a ledger row stranded by a pod kill is cleaned by any operator
  procedure; no expiry or prune was found in the files read.
- Core wires the acknowledger and the ledger as two stores over the writer
  handle (`go/internal/query/serve_adapters_data.go:319-324`). Whether the
  lane uses one role or two for them is open.
