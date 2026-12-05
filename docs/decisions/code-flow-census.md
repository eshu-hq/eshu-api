# Code-flow census — P0 record for pilot #383 (`POST /api/v0/code/flow/cfg-summary`)

**Status** — P0 census + decision record. The dark pilot lane it
authorizes has landed behind
`ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE` (default OFF; live
enablement remains BLOCKED on selector parity and the non-budget
gates below; the ops-qa pool re-census landed 2026-12-05, recorded
below). The pdg-summary lane (#384) has since landed dark behind
`ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE` on this same census: same
pin, same 1-method admission, same grant manifest, same reader
pool, same primary-only rule; its classification row below is
updated in that change, and live enablement stays blocked on the
same gates. The reaching-def lane (#385) and taint-path lane
(#386) have since landed dark behind
`ESHU_API_CODE_FLOW_REACHING_DEF_COMPUTE` and
`ESHU_API_CODE_FLOW_TAINT_PATH_COMPUTE` on the same terms; their
classification rows below are updated in those changes, and live
enablement stays blocked on the same gates. This record observes
the four Code-flow read routes and authorizes the pilot lanes
(#383 first, then #384/#385/#386 on the same terms) to proceed dark
(flag default OFF). It changes no behavior,
grants no credential, enables nothing live, and migrates nothing until
the proof checklist below is green. Any lane move after this census
must diff against this table and update it in the same change.

**Baseline identity** — branch
`feat/383-code-flow-cfg-summary-compute`, worktree
`383-code-flow-cfg-summary-compute`. Served-spec posture is unchanged
by this record: the four Code-flow POSTs stay disclosed spec absences
(`contracts/code-flow-termination.md:66-82`), pinned by
`TestSpec_CodeFlowStaysDisclosedAbsent`. A follow-up spec-port lane
claims the fragment keys later; this lane ports no fragment.

**Contracts consumed** — `contracts/code-flow-read-admission.md`
(CodeFlowReadAdmission v0, 1-method `ListCodeFlow`) and
`contracts/code-flow-termination.md` (W6a relay-leg termination). This
census cites no shared or blanket port, and no other family may cite
this pin as coverage (`contracts/code-flow-read-admission.md:11-17`).

## Census scope

The census covers the four Code-flow POSTs behind the W6a wave
(`api/code_flow_wave.go:76-81`):

- `POST /api/v0/code/flow/cfg-summary` (#383, pilot)
- `POST /api/v0/code/flow/pdg-summary`
- `POST /api/v0/code/flow/reaching-def`
- `POST /api/v0/code/flow/taint-path`

All four ride the same wave gate today
(`api/code_flow_wave.go:88-94`, mounted at `api/router.go:201` ahead
of the generic proxy): a shared-key caller terminates on the native
lane via `forwardToCore`, unresolvable credential classes relay
explicitly, credential-less callers keep the standing dest 401, and no
public carve-out exists
(`api/code_flow_terminate.go:98-128`,
`contracts/code-flow-termination.md:36-49`).

Out of scope (deferred, not silent): everything listed in the pilot
ruling DEFER set — the other three flow routes, Neo4j/Content
selector parity, replica-safe routing, scoped-token/OIDC/session
termination, any live flag enablement, and any apilib/code extraction.

## Classification row (ADR-0002 P0 columns)

| # | Operation | Store | Auth classes | Read / mutation | Consistency |
| --- | --- | --- | --- | --- | --- |
| 383 | `POST /api/v0/code/flow/cfg-summary` (pilot) | Postgres-only, `ListCodeFlow` Kind `cfg_summary` (1-method admission `contracts/code-flow-read-admission.md:21-37`; SQL `ListActiveCodeFlowFactsSQL` verified below) | shared-key terminates natively; scoped tokens, OIDC bearers, browser sessions relay explicitly until D8-grade parity; credential-less dest 401 with zero core contact (`api/code_flow_terminate.go:98-128`, `contracts/code-flow-termination.md:36-49`). Shared-key-only until P5; no widening in the pilot | read-query P2-PG, bounded read, no mutation surface (`contracts/code-flow-read-admission.md:39-44`) | primary-pinned pilot; replica DEFERRED (no per-op lag/causal contract pinned; live enablement needs the re-census plus a written consistency contract) |
| 384 | `POST /api/v0/code/flow/pdg-summary` | Postgres-only, `ListCodeFlow` Kind `pdg_summary` (same pin, same 1 method, same `ListActiveCodeFlowFactsSQL` — the kind-parameterized read names the same tables and columns, so the pilot grant manifest below covers this lane unchanged) | same as #383 | read-query P2-PG | primary-pinned, same rule as the pilot; dark lane landed behind `ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE` (default OFF) |
| 385 | `POST /api/v0/code/flow/reaching-def` | Postgres-only, `ListCodeFlow` Kind `reaching_def` (same pin, same 1 method, same `ListActiveCodeFlowFactsSQL` — the kind-parameterized read names the same tables and columns, so the pilot grant manifest below covers this lane unchanged) | same as #383 | read-query P2-PG | primary-pinned, same rule as the pilot; dark lane landed behind `ESHU_API_CODE_FLOW_REACHING_DEF_COMPUTE` (default OFF) |
| 386 | `POST /api/v0/code/flow/taint-path` | Postgres-only, `ListCodeFlow` Kind `taint_path` (same pin, same 1 method, same `ListActiveCodeFlowFactsSQL` — the kind-parameterized read names the same tables and columns, so the pilot grant manifest below covers this lane unchanged; the taint decode shapes the `code_taint_evidence`/`code_interproc_evidence` fact kinds, not the dataflow rows) | same as #383 | read-query P2-PG | primary-pinned, same rule as the pilot; dark lane landed behind `ESHU_API_CODE_FLOW_TAINT_PATH_COMPUTE` (default OFF) |

Kind-to-fact dispatch is core-owned and verified in the parent source:
`CodeFlowKindFactKinds` maps `cfg_summary` to `{code_dataflow_function}`
(`go/internal/query/codemodel/code_flow_postgres.go:244-249` in
`~/personal-repos/eshu`); the pilot read selects only that subset.

## Least-privilege grant manifest (pilot role `eshu_api_code_flow_read`)

Verified column-by-column against the parent SQL text
(`go/internal/query/codemodel/code_flow_postgres.go:97-171` in
`~/personal-repos/eshu` — `ListActiveCodeFlowFactsSQL`, read in full
for this census). The manifest is the exact read surface of that SQL;
`payload` is whole-JSONB (columns cannot be limited inside it), and the
selector tables for non-canonical names are explicitly OUT of this
grant (see Selector section).

```sql
-- Schema use (one statement):
GRANT USAGE ON SCHEMA public TO eshu_api_code_flow_read;

-- Table reads, column-limited to what ListActiveCodeFlowFactsSQL touches:
GRANT SELECT (scope_id, active_generation_id)
  ON ingestion_scopes TO eshu_api_code_flow_read;

GRANT SELECT (scope_id, generation_id, ingested_at, status)
  ON scope_generations TO eshu_api_code_flow_read;

GRANT SELECT (scope_id, stable_fact_key, fact_id, generation_id,
                     fact_kind, observed_at, is_tombstone, payload)
  ON fact_records TO eshu_api_code_flow_read;
```

Why each column (SQL line anchors in the parent file above):

- `ingestion_scopes(scope_id, active_generation_id)` — the
  `active_scope` CTE joins `scope` to its active generation
  (`code_flow_postgres.go:98-108`).
- `scope_generations(scope_id, generation_id, ingested_at, status)` —
  both the `active_generation` leg (`status = 'active'`,
  `:104-107`) and the `generation` leg (`status IN
  ('active','superseded')`, `:124-138`) read these four columns.
- `fact_records(scope_id, stable_fact_key, fact_id, generation_id,
  fact_kind, observed_at, is_tombstone, payload)` — the ranked
  candidate select reads all eight (`:110-121`); the outer select
  returns `fact_id, generation_id, fact_kind, observed_at, payload`
  (`:140-145`); `scope_id` + `stable_fact_key` appear only in the
  `PARTITION BY` (`:118`) and still require SELECT. Payload keys
  decoded for CFG (`repo_id`, `relative_path`, `function_name`,
  `language`, `line_number`, `cfg_blocks`, `cfg_edges`, `def_use`,
  `control_dependencies`, `overflow`, `overflow_reason`) are inside
  the JSONB value, not separate columns (`:272-288`).

No other table, no column more, no write. A role missing any one
column must fail the read. Both directions are proven upstream, not
in this repo: core's live consumer test
`TestCodeFlowConsumerLive` (eshu `go/coreserve/code_postgres_test.go`,
in the pinned coreserve v0.7.0) mounts the flow seams over
exactly this grant and serves all four kinds, fails the same read
with one manifest column withheld, and refuses a write through the
reader pool with 42501; it ran green in the v0.7.0 pin PR. eshu-api carries no local live-Postgres
test of this grant: a local live-PG least-privilege proof (serves
with exactly `CodeFlowReadGrants`, fails with one column withheld)
remains REQUIRED before any live enablement, like the Latency row
below, and is not claimed by the dark lane.

## Pool budget (per-lane manifest + budget block)

- **Ceilings** — `MaxConns` default 2, floor 2. Precedent is the
  collector-failure reader (`internal/failureread/config.go:19-31`:
  floor 2 because a pool of 1 serializes the lane per replica;
  ceilings are design defaults, not measured values). The pilot
  adopts the same numbers: `DefaultMaxConns = 2`, `MinMaxConns = 2`.
  A value of 1 is rejected, not tuned around.
- **Line** — primary-pinned for the pilot (failureread shape).
  Replica-safety is DEFERRED and unproven; the pilot must not move
  to the reader/replica budget line.
- **Joint arithmetic** — every primary-line family sizes against one
  line (`internal/poolbudget/primary.go:56-64`), and the per-replica
  share admitted today is 33
  (`internal/poolbudget/primary.go:43-51`: `(1000 - 873 - 60) / (1 + 1)`).
  The worst-case standing demand at full sibling defaults is auth 26
  + one admin-mutation lane 4 + delta-union reader 3 + collector-failure
  reader 2 + supply-chain reader 2 + code-flow reader 2 = 39 of 33,
  six over the share (`internal/poolbudget/doc.go:22-31`;
  pinned in `internal/poolbudget/budget_test.go:246-256`, share pinned
  at `:283-287`). The boot MUST run one joint `SaturatingAdd` check
  summing auth + adminwrite + delta-union reader + collector-failure
  reader + supply-chain reader + code-flow reader demand
  against `PrimaryLine().Validate()` — two independent 32/33 and 33/33
  checks masking a true 34/33 is the named trap.
- **Dark merge vs live enablement** — dark merge is unblocked: with
  the flag OFF the lane opens no pool. Live enablement on the primary
  line is BLOCKED until the read-only re-census below is recorded in
  this file. The constants are stale QA numbers by their own comment
  (`internal/poolbudget/primary.go:13-22`: 1000 is the post-knob QA
  `max_connections` with no live `SHOW` backing; 873 is the
  pre-knob-change worst-case fleet and was never re-censused).
- **Correction (append-only, dated 2026-12-05):** the read-only
  `ops-qa` primary re-census is recorded in
  `internal/poolbudget/primary.go` (`SHOW max_connections = 1000`,
  `SHOW superuser_reserved_connections = 3`, live client backends =
  `119`, configured-maxima standing fleet = `692`, raising
  `PrimaryPerReplicaShare()` from `33` to `124`; all fourteen
  primary-line defaults = `55` fit with `69` per replica to spare).
  This clears the pool-budget gate for `ops-qa` only (`ops-prod`
  remains uncensused); selector parity, the local live-PG
  least-privilege proof, and the latency gate remain open.

### Re-census procedure (operator-run, read-only, later — NOT run by this census)

There is no live target in scope for this record. When an operator
later prepares a live-enablement ruling, they run exactly these
read-only steps against the target primary (any PG superuser or
monitoring role that can read settings and `pg_stat_activity`), record
the outputs in this file, and re-run the joint arithmetic:

```sql
-- 1. Live server ceiling (read-only):
SHOW max_connections;
-- (or: SELECT setting FROM pg_settings WHERE name = 'max_connections';)

-- 2. Live standing fleet, worst case over a full rollout window (read-only):
SELECT count(*) AS total_backends FROM pg_stat_activity;

-- 3. Standing fleet by role/database/app (read-only; identifies what
--    fills CoreAPIBudget vs headroom):
SELECT usename, datname,
       coalesce(application_name, '') AS application_name,
       count(*) AS backends
  FROM pg_stat_activity
 GROUP BY 1, 2, 3
 ORDER BY 4 DESC;

-- 4. peak check (repeat step 2 at peak/traffic and during a rollout
--    surge; keep the maximum — that maximum replaces 873):
SELECT count(*) AS total_backends FROM pg_stat_activity;
```

Then: replace `PrimaryServerMaxConnections` / `PrimaryStandingFleet`
with the censused numbers (code change + test re-pin, not a silent
reuse), recompute `PrimaryPerReplicaShare()`, re-run the joint
`SaturatingAdd` check with the pilot's 2 included, and record the new
`x/33`-style line (with the new share) in this census before any
enablement ruling. A DSN pointed at the primary must be re-sized
against the primary line; a future replica DSN is a separate sizing
step with its own consistency contract, not a reuse of this one.

## Selector restriction (canonical repo ids only in pilot)

The pilot wires Neo4j and Content as nil, so only canonical
repository ids resolve. Verified against the parent selector
(`go/internal/query/selector/selector.go:186-218` in
`~/personal-repos/eshu`): a canonical selector
(`repo://`, `repo-`, `repository:`) is checked against the grant only
and needs no backend (`:197-201`); any non-canonical selector falls
through to the Content match leg, then the Graph repository lookup
leg — both nil in the pilot, so a name/slug/path selector that prod
resolves to 200 diverges to 400 (or unmatched) on the pilot lane.

Consequences:

- Live enablement is additionally blocked until selector parity is
  wired (GraphQuery/ContentStore aliases plus a conformance case
  proving the divergence is closed). No substitute PG selector may be
  invented in the pilot.
- The pilot carries a conformance case proving the divergence (a
  non-canonical selector returns the documented 400 on the dark lane
  while prod returns 200), so the gap is pinned, not silent.

## Rollback inverse

Flag OFF restores the relay byte-for-byte; no data migrates and no
other family moves. Mechanically: remove the pilot's routed terminal
(or the `s.registerCodeFlowWave(mux)` call at `api/router.go:201`),
and the cfg-summary POST returns to the generic relay behind
`RequireAuth` (`api/code_flow_terminate.go:34-38`;
`contracts/code-flow-termination.md:83-90`). The spec absences stay
disclosed either way. The forward sites that must go silent on the
local lane are the native `forwardToCore` in
`serveCodeFlowTerminatedAs` (`api/code_flow_terminate.go:95`) and the
explicit-relay `forwardToCore` (`api/code_flow_terminate.go:146`);
the rollback keeps both relay legs exactly as they are today.

## Proof checklist (maps to ADR-0002 `docs/decisions/0002-eshu-api-owns-api-compute.md:53-63`)

A route counts as migrated only when `eshu-api` executes the handler
against a store with zero core HTTP calls — forwarding labelled
`viaNative` is not termination (`0002:53-57`). Each leg needs both a
route census showing no reachable `forwardToCore` path and runtime
evidence showing zero core-origin calls plus store-query spans
(`0002:59-63`).

| ADR leg | Pilot proof | Status in this census |
| --- | --- | --- |
| Census: no reachable `forwardToCore` on the ON lane | `AssertNoCorePath` RouteClaim per (pattern, handler, credential class) for cfg-summary ON | LANDED dark with the pilot lane: `TestCodeFlowCfgSummaryCensus` + `TestCodeFlowCfgSummaryWaveTerminalSelector`; pdg-summary joined with #384: `TestCodeFlowPdgSummaryCensus`; reaching-def joined with #385: `TestCodeFlowReachingDefCensus`; taint-path joined with #386: `TestCodeFlowTaintPathCensus` (no flow route still forwards when its flag is on) |
| Runtime: zero core-origin calls | counting-transport / `InstallCoreCallCounter` delta 0 on the P-READ proof (`coreCalls=0`) | LANDED: `TestCodeFlowCfgSummaryProofRead` (positive control `TestZeroCore_PositiveControlRelayCountsOne` retained); pdg-summary: `TestCodeFlowPdgSummaryProofRead`; reaching-def: `TestCodeFlowReachingDefProofRead`; taint-path: `TestCodeFlowTaintPathProofRead` |
| Runtime: store-query spans | >= 1 `postgresql/read` span through the real reader path (coreserve reader over the least-privilege pool) | LANDED: one span per real query at the `internal/codeflowread` connector, proven over the real coreserve reader on a scripted database |
| Differential parity | body + status + selected-headers equal vs core for the corpus outcomes (200 bounded evidence, 400 repo-required/malformed, 403 grant-denied, 501 unsupported profile, fixed-message 500, store-unavailable 503, graph-deadline 504, retryable 503 with `Retry-After`, unfollowed redirect) in both negotiated shapes, cfg-summary only — plus the non-canonical-selector divergence case above. Header parity is body/status/selected-headers only: the dispatch layer sets correlation headers and drops `Content-Length` by design, so "bytes unmodified" never meant all headers | LANDED as byte parity against the directly mounted coreserve handler (same core code) for 200, 400 repo-required/malformed, fixed-message 500, store-unavailable 503, and the unsupported-language 200, in both negotiated shapes, plus the divergence 400 (`TestCodeFlowCfgSummaryOnServesLocally`, `TestCodeFlowCfgSummaryOnCoreOrder`). The OFF lane keeps `TestCodeFlowTerminatedMatchesRelayByteForByte` for the full relay corpus |
| Latency | gate + authorizer overhead bound (`BenchmarkCodeFlowTerminatedPOST` vs `BenchmarkCodeFlowRelayPOST` pattern, `contracts/code-flow-termination.md:62-67`) plus the pilot's store-leg baseline at production scale | REQUIRED before any live enablement; not claimed by the dark lane |
| Live Postgres least-privilege | local live-PG proof that a role holding exactly `coreserve.CodeFlowReadGrants` serves `ListCodeFlow` and fails with one manifest column withheld | REQUIRED before any live enablement; not claimed by the dark lane and no such local test exists in eshu-api today. Upstream evidence only: core's `TestCodeFlowConsumerLive` (eshu `go/coreserve/code_postgres_test.go`, pinned coreserve v0.7.0) proves both directions plus write refusal (42501) for all four flow kinds under the one manifest and ran green in the v0.7.0 pin PR |

Also required with the proofs: route-table / spec-snapshot re-pin only
if a pattern or the spec changes (zero diff expected on the dark
lane — any diff is a regression), and zero unresolved review threads
before merge.

## Refs

Pilot: `eshu-hq/eshu-api#383`. Epic: `eshu-hq/eshu-api#69`. Upstream
pin owner: `eshu-hq/eshu#9669` (W6a). This record files no new issue
and opens no PR.
