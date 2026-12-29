# Status read census (epic #69, P0)

P0 record for the 13 status read GETs in the `status` section of
eshu-hq/eshu-api#69, taken against `origin/main` c0360a8 (coreserve
v0.6.2, go.mod:8; parent module
v0.0.0-20261202023614-8b87ff529ab3). At that pin every operation
still forwarded to the core origin: the 15 D6 status spellings ride
`api/d6_wave.go` -> `api/d6_terminate.go` -> `forwardToCore`, and the
3 W8a status spellings ride `api/w8a_wave.go` ->
`api/w8a_terminate.go` -> `forwardToCore`. Forwarding behind the
local gate is not compute ownership (ADR-0002 section 1). The D6/W8a
parity suites at the pin proved forward fidelity only, with no
zero-core-call proof for any of these routes; the #289 pilot below
left the other 12 operations on that forward and added the first
zero-core-call proof for the ingesters list.

Handler source below is the pinned parent's
`internal/query/status.go` (`StatusHandler.Mount`), read in the
module cache at the pin. Every operation admits through
`status.Reader` (`ReadStatusSnapshotFiltered` over the guarded
Postgres snapshot reader) unless the row says otherwise; the
snapshot store is `internal/storage/postgres` `StatusStore`.

## Classification

| Issue | Operation | Store class | Semantics |
|---|---|---|---|
| #282 | GET status/answer-narration | handler `NarrationPosture` func (zero PG/Graph handles when `ESHU_API_STATUS_COMPUTE=1`; the terminated local 503 with the flag off) | read — **W8a (landed)** via `coreserve.BuildAsk` `NarrationPosture` export (`v0.9.0+`) |
| #283 | GET status/collector-readiness (+ collector-readiness alias) | PostgreSQL | read |
| #284 | GET status/collectors (+ collectors alias) | PostgreSQL | read |
| #285 | GET status/freshness-causality | PostgreSQL | read |
| #286 | GET status/governance | PostgreSQL + env `GovernanceStatusConfig` | read |
| #287 | GET status/hosted-readiness | PostgreSQL + Neo4j (`internal/graphread` status adapter, `needsStore=true`, `needsGraph=true`) | read — **MIXED, PR5 (landed)** on W8a behind the allowlisted graph adapter |
| #288 | GET status/index (+ index-status alias) | PostgreSQL (snapshot + `repository_retirements`) + Neo4j (`internal/graphread` status adapter, `needsStore=true`, `needsGraph=true`) | read — **MIXED, PR5 (landed)** on D6 behind the allowlisted graph adapter |
| #289 | GET status/ingesters (+ ingesters alias) | static list + optional PostgreSQL enrichment | read — **pilot, PR0 (landed)** |
| #290 | GET status/ingesters/{ingester} (+ alias) | PostgreSQL | read |
| #291 | GET status/operations | PostgreSQL (snapshot + `LiveActivityReader`) | read |
| #292 | GET status/operator-control-plane | PostgreSQL | read |
| #293 | GET status/pipeline | PostgreSQL | read |
| #294 | GET status/semantic-extraction | PostgreSQL | read |

Route homes today: #283, #284, #285, #289, #290, #291, #292, #293,
#294 (and the #288 spellings) terminate on the D6 wave; #282, #286,
#287 terminate on the W8a wave. The seam therefore needs a terminal
switch on both waves (`d6WaveTerminal` exists for supply-chain;
`w8aWaveTerminal` was added in PR0 and now flips all three W8a status
leaves — #286 in PR4, #287 in PR5, and #282 in the W8a answer-narration
leaf, where `NarrationPosture` runs locally with zero PG/Graph handles
when `ESHU_API_STATUS_COMPUTE=1` and answers the terminated local 503
with the flag off (`serveW8aTerminated`, zero core contact)).

Auth classes (all 13, current D6/W8a record): shared-key
(AllScopes) terminates on the native lane; scoped token, OIDC
bearer, and browser-session cookie callers fail closed locally at the
wave gate (the gate 401, zero core contact); credential-less and
junk-cookie callers get the dest 401 with zero core contact. Local
compute must preserve the full matrix, including denial behavior, per
ADR-0002 P5. The compute claim covers the shared-key class only,
exactly as on the supply-chain lane.

Consistency: every status read is an eventual read over
reducer/coordinator-materialized aggregates with no
read-your-writes need, so all 13 are read-replica eligible under
ADR-0002 section 3. The reader pool still pins the primary at this
pin (every sibling reader lane does, and the boot schema probe must
judge the primary's migration state); replica routing is a later
routing change, as recorded for supply-chain.

Read semantics worth naming per leaf:

- The snapshot reads run inside one guarded repeatable-read
  transaction with a 5 s internal limit
  (`snapshotStatusReader` in the pinned parent's
  `internal/runtime/postgres/status_reader.go`); an internal-limit
  expiry is wrapped to the retryable reader-unavailable verdict
  core maps to 503 + Retry-After. That mapping is library behavior
  and rides unchanged.
- Two snapshot sections (active work, coordinator) may be served
  from the stored summary read model (`status_summary_snapshots`)
  instead of the live statements when the operator enables the
  summary reader — see the getenv ruling under Vehicle. The grant
  census unions both paths, as the supply-chain census unions its
  gate states.
- #290 (ingester detail) is the strict sibling of the pilot: same
  filtered snapshot selection, but a nil reader 503s and a read
  failure 500s (`ingester status read failed`) instead of
  degrading. It is the natural `needsStore` probe for the pilot's
  grant sweep.

## Vehicle

ADR-0002 section 2: one extracted implementation, no fork. The
pinned `github.com/eshu-hq/eshu/go/coreserve` library
(`NewCoreServeMux` over `CoreServeDeps`, v0.6.2) already serves
these handlers from stores it builds over `CoreServeDeps.DB`
(`newCoreStatusReader` in the parent's
`internal/query/serve_adapters_core.go`). The dest shape mirrors
the supply-chain lane byte for byte in structure: a seam in `api/`,
a flag-gated boot in `cmd/eshu-api`, and a least-privilege reader
pool in `internal/statusread`.

Arbiter rulings for this lane (binding, recorded on the drive):

- One flag: `ESHU_API_STATUS_COMPUTE`. OFF (default) is
  `serveW8aTerminated` — the terminated local 503 with zero core
  contact (post-P8 there is no forward transport; unsetting the
  flag is the rollback inverse). ON never forwards and never
  surfaces the library's DB-nil 500: a store-backed route whose
  store is not ready answers the lane's local 503 before the
  library is touched.
- Own reader pool: `internal/statusread`, env
  `ESHU_API_STATUS_READ_DSN` / `ESHU_API_STATUS_READ_MAX_CONNS`,
  pool label `status_read`, suggested role `eshu_api_status_read`,
  default and minimum ceiling 2. The pool joins the drain like
  every sibling (`b.opened(name, db.Close)`).
- Own coreserve mux via `NewCoreServeMux` (v0.6.2): `APIKey` +
  `ScopedTokenResolver` + `AuthEnforcementConfigured` from the
  shared scoped-token chain build, `Governance` from
  `GovernanceStatusConfigFromEnv` — never the anonymous dev mux,
  never zero `Governance`. The mux is attached only with an
  enforcement source; ON without one stays unmounted (callers get
  the gate's standing 401 with an empty key, so the unconfigured
  local 503 is a defense-in-depth terminal state pinned by unit
  test, as on supply-chain).
- Filtered mux getenv: an allowlist of exactly
  `ESHU_STATUS_SUMMARY_READ_ENABLED` and
  `ESHU_STATUS_SUMMARY_STALE_AFTER` (the stored-summary reader
  config, `summary.LoadReadConfig` in the pinned parent). The
  whole process environment is never forwarded, and the
  supply-chain two-gate getenv is not reused (different keys,
  different lane). Consequences, disclosed: `NewStatusSummaryReader`
  also loads source-backpressure thresholds from the same getenv;
  under the filter those keys read empty, so the coordinator's
  source-pacing `stuck` verdict stays unevaluated on this lane
  exactly as the zero-value contract documents — core-as-configured
  with thresholds set could mark a latch stuck where dest does
  not. This is the lane's one disclosed env divergence, accepted
  by the allowlist ruling. The claimable-signal statement behind
  an engaged latch still executes, so its tables are in the census.
- Invalid summary config while ON is a boot refusal:
  `LoadReadConfig` rejects an unparsable or sub-minimum
  `ESHU_STATUS_SUMMARY_STALE_AFTER` when the reader is enabled,
  `newCoreStatusReader` propagates it, and `NewCoreServeMux`
  fails, so the boot refuses — the library's own startup contract,
  pinned by boot test.
- `Graph` nil, `GraphVerify`/`GraphDriven` nil/false: every
  graph-backed handler in the mux fails closed and only the wired
  status routes are ever handed a request. #287/#288 stay on their
  forwards until PR5's graph adapter.
- Per-route ready gates: `needsStore` splits store-backed routes
  from store-free ones over ONE mux (DB = the probed reader pool
  when ready, nil otherwise), reported via
  `WithStatusStoreReady`. In this PR `needsStore` is false ONLY
  for the ingesters list; every later leaf wires true.

Pool budget disclosure: the primary line admits a summed
per-replica demand of 33 (`internal/poolbudget/primary.go`). The
eleven existing primary-line consumers already sum to 49 at their
defaults (26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2), sixteen
over the share; this lane's default 2 makes 51. The status
runtime opens before the impact and repositories readers in
`boot()`, so its joint check validates its nine-term prefix and
refuses the boot on overflow, as every earlier opener validates
its prefix; the repositories lane's eleven-term check was then
the final full-sum validation. (Since the findings drive PR1 the
findings reader is the twelfth term and the package-registry reader
the thirteenth, and the content reader now opens after them as the
fourteenth and last: 55 of 33, twenty-two over, and the content
lane's check is the final one; see `content-census.md`.) The over-share defaults are a
standing, previously disclosed condition: a read-only live census
is still required before any primary-line pool is enabled live
(`internal/poolbudget/primary.go` provenance), and this lane adds
its +2 to that disclosure rather than hiding it.

Correction (append-only): the 49 above was the eleven-consumer sum at
the time this lane landed, and the repositories reader was then the
final full-sum validator. The findings reader has since landed as the
twelfth term (51 at defaults) and the package-registry reader as the
thirteenth (53 at defaults, twenty over the share), so the
thirteen-term final validator is now the package-registry lane
(`cmd/eshu-api/package_registry_reader_boot.go`); the parenthetical
above predates it. The repositories lane is the eleventh term and the
findings lane the twelfth, and both checks are prefixes.

Correction (append-only, 2026-12-04): the content reader (#400-#406)
then joined as the fourteenth term (55 at defaults, twenty-two over),
so the final validator is now the content lane
(`cmd/eshu-api/content_reader_boot.go`) and the package-registry check
is a thirteen-term prefix.

Leaf train on this seam: PR0 (this PR) builds the seam and lands
the #289 pilot. Later PRs add the PG-only leaves (#290 first — it
shares the pilot's snapshot selection and grant set), then #286 on
the W8a switch, then #287/#288 in PR5 behind the graph adapter.
#282 landed once coreserve exported `BuildAsk` / `NarrationPosture`
(`v0.9.0+`), with zero PG/Graph handles (`needsStore=false`,
`needsGraph=false`; the terminated local 503 with the flag off). Grant rows
are added per leaf as each leaf's store SQL is opened; no grant is
widened ahead of its leaf.

## Pilot outcome: #289 ingesters list

Settled from the pinned handler source before wiring
(`listIngesters`, `internal/query/status.go` at the pin): the list
is a static one-entry payload (`repository` plus aliases) that the
handler enriches **only if** a status reader is wired and the
filtered snapshot read succeeds — the read error is discarded and
the static 200 stands. So a DB-nil mux answers the route correctly
(`needsStore` false), and a store-backed mux answers the enriched
200 (`health`, `queue_outstanding`, `collector_instances` from
`ingesterStatusSelection()` = zero selection plus
`SkipTerraformStateEvidence`: collector fact evidence and registry
collectors excluded, Terraform-state reads skipped). The detail
sibling (#290) runs the identical selection strictly, which makes
it the sweep oracle: under a candidate role it answers 200 exactly
when every statement the list's enrichment runs is granted.

Landed behind `ESHU_API_STATUS_COMPUTE`: seam
`api/status_compute.go` (terminal swap behind the untouched D6
gate via `d6WaveTerminal` for `/api/v0/status/ingesters` and
`/api/v0/ingesters`; `w8aWaveTerminal` added with the default
terminal for every W8a entry), boot `cmd/eshu-api/status_boot.go` +
`cmd/eshu-api/status_reader_boot.go`, pool `internal/statusread`.
Flag OFF is byte-for-byte the D6 forward; flag ON serves the
shared-key class locally with zero core-origin calls. The lane
still requires a configured core origin (`s.core==nil` answers the
local 503, like the sibling lanes): zero core-origin calls for the
request, not core-independence. Foreign classes keep the D6 relay.

### #289 grant census

Derived from the opened store SQL at the pin (the snapshot
statement set under `ingesterStatusSelection()`, both summary
gate states unioned) and validated by the live sweep in
`cmd/eshu-api/status_ingesters_live_test.go`. The manifest lives in
`internal/statusread/grants.go` in core's grant vocabulary; the
headline shapes:

- `fact_work_items`: **every column** — the active-work statement's
  work input is `SELECT * FROM fact_work_items` (both gate arms),
  so column grants must cover the whole row, the
  container-image-supports precedent.
- `collector_instances` includes `configuration`: the coordinator
  statement selects `configuration::text` (it renders the scan
  interval from it). Unlike the collector-failure reader lane,
  whose projected store never reads it, this lane's parity
  requires it. Recorded here so the widening is a decision, not a
  surprise: the column can carry collector configuration, and the
  role that holds it must be provisioned with that in mind.
- `collector_terminal_failure_acknowledgements` never includes
  `actor_id_hash` (the ack-cover predicate reads kind, instance,
  scope, failure_at, failure_class, acknowledged_at only) — the
  failureread line holds.
- Marker/EXISTS tables (`cross_scope_completion_upgrade_markers`)
  grant their `marker_name` key column: under column grants an
  EXISTS still needs SELECT on at least one column (settled on
  PG18 by the supply-chain sweep). The infra backfill-markers
  marker retired with the fence gate in #12922 (migration 540).
- The dest boot probe needs only schema USAGE (its presence reads
  ride `pg_catalog`); the fixture additionally grants
  `AdminMutationSchemaProbeGrants` as future-proofing, exactly as
  the supply-chain fixture does. Nothing on this lane reads
  `eshu_schema_migrations`.

### DB-nil behavior (executed, not assumed)

Executed against the real pinned mux built with DB nil (pinned by
`TestStatusDBNilMuxSpotCheckNeedsStore500s` in
`api/status_ingesters_parity_test.go`): `GET
/api/v0/status/ingesters` answers the static 200
(`{"count":1,"ingesters":[{"name":"repository",...}]}`), while the
store-backed spot-checks answer the library's own 500 —
`GET /api/v0/status/pipeline` → `pipeline status read failed` and
`GET /api/v0/status/ingesters/repository` → `ingester status read
failed`. That 500 is why every later leaf wires `needsStore` true
and stops at the dest local 503 before the library.

The live sweep (`TestStatusIngestersLive`, PostgreSQL 18) also
corrected this census twice against the first derivation:
`fact_work_items` carries 39 columns at the pin (the later
reopen/pacing/cross-scope migrations), all required by the
statement's `SELECT *` work input, and
`collector_generation_dead_letters.failure_class` is read by the
coordinator's per-class failure counts. Both were caught by the
detail-oracle 500, not by inspection.

## PR1 snapshot-core leaves: #284, #290, #293

Derived before wiring from the pinned handler and store SQL
(coreserve v0.6.2, parent `internal/query/status.go`,
`internal/query/status_mappers.go`,
`internal/storage/postgres/status.go`); the live sweeps in this
PR validate or correct every row below, and the proofs paragraph
at the end of this section records the executed outcome. All
three are PostgreSQL snapshot reads only, read-only, and wire
`needsStore` true: flag ON with no probed reader pool answers
the dest local 503 before the library, never the library's
DB-nil 500. The shared-key class serves locally; foreign
classes keep the D6 relay, and flag OFF is the byte-identical
forward (the rollback inverse), as on the pilot.

### #290 ingester detail

`GET /api/v0/status/ingesters/{ingester}` plus alias
`GET /api/v0/ingesters/{ingester}` (`getIngesterStatus`,
status.go:215-266). The handler validates the name first — an
empty name cannot reach it through the wave pattern, an unknown
name (`repository` is the only known ingester) answers the
library 404 before any store read — then runs
`ingesterStatusSelection()` strictly: a nil reader 503s, a read
failure 500s (`ingester status read failed`, executed DB-nil in
PR0). The selection is identical to the pilot list's, so the
grant delta over PR0 is **zero**; PR0's live sweep already used
this route as its oracle for exactly that reason. Gate verdict:
`needsStore` true (a DB-nil mux 500s this route, so the seam
must not hand it one).

### #284 collectors

`GET /api/v0/status/collectors` plus alias
`GET /api/v0/collectors` (`listCollectors`, status.go:143-172).
The handler runs `operatorStatusSelection()`
(status_mappers.go:64-69): `IncludeCollectorFactEvidence` true,
`SkipTerraformStateEvidence` true, registry collectors excluded.
Against the PR0 selection that adds exactly one statement, the
collector fact-evidence read
(`readCollectorFactEvidence` over
`collectorFactEvidenceQuery`,
`status_collector_evidence.go`): the `activeCollectorScopesCTE`
(`collector_evidence_summary.go`) reads
`ingestion_scopes.collector_kind` beyond the PR0 columns, and
the aggregate reads the resweep-maintained
`collector_evidence_summary` table — `collector_instance_id`,
`collector_kind`, `evidence_source`, `generation_id`,
`last_ingested_at`, `last_observed_at`, `observation_count`,
`scope_id`, `source_system` (never `materialized_at`, which
only the resweep watermark read touches). Despite the section
name, the read never touches `fact_records`: the per-scope
fact aggregate moved into the reducer resweep that maintains
the summary table. Gate verdict: `needsStore` true; the
handler's failure shape is the library 500
`collector status read failed`.

### #293 pipeline

`GET /api/v0/status/pipeline` (`getPipelineStatus`,
status.go:123-141). The handler runs
`pipelineStatusSelection()` (status_mappers.go:43-49):
`IncludeCollectorFactEvidence` true,
`SkipTerraformStateEvidence` false, registry collectors
excluded. Against #284 that adds the Terraform-state evidence
read (`readTerraformState` in `status_read_telemetry.go`,
unioning both summary gate states as the PR0 census does): the
stored `terraform_state` model row rides
`status_summary_snapshots` (already granted), and the live
statements (`ReadTerraformStateAdminEvidence`,
`terraform/state/status.go`) read
`ingestion_scopes` (`collector_kind`, `payload`, `scope_kind`
beyond PR0 — the serial query extracts `locator_hash` /
`backend_kind` from `payload`) and `fact_records` (`fact_id`,
`fact_kind`, `generation_id`, `observed_at`, `payload`,
`scope_id` — the warning query extracts its fields from
`payload`). Gate verdict: `needsStore` true (DB-nil 500
`pipeline status read failed`, executed in PR0).

Disclosed widenings in this delta, recorded as decisions like
`collector_instances.configuration` in PR0: `ingestion_scopes.payload`
and `fact_records.payload` are whole JSONB columns — column
grants cannot narrow below the column, so the reader role can
read scope and fact payloads beyond the keys these statements
extract. The role must be provisioned with that in mind. Three
PR0 least-privilege denials flip to grants by this delta and
their live assertions move with it: `ingestion_scopes.payload`,
`ingestion_scopes.scope_kind`, and `fact_records.fact_id`.

### PR1 proofs (executed)

Recorded after the wiring below landed; see the PR body for the
commands. Unit/parity: per-leaf compute, parity, and bench
suites under `api/status_collectors_*`,
`api/status_ingester_detail_*`, and `api/status_pipeline_*`
(OFF rollback byte-identical on every spelling, ON `local_ok`
with zero core hits by stub counter, `CoreCallCounter`,
default-transport tripwire, and AST `RouteClaims` per spelling,
ON-no-store local 503 never-500 in both Accept shapes against
the real DB-nil library, the D6 gate matrix, and differential
parity against the standalone library mux and the OFF forward
over that mux). Live (PostgreSQL 18):
`TestStatusCollectorsLive`, `TestStatusIngesterDetailLive`,
and `TestStatusPipelineLive` in `cmd/eshu-api/` serve each leaf
through the real boot as a role holding only the extended
manifest, byte-identical to the owner-backed mux over seeded
rows, with least-privilege SQLState sweeps over the new grants,
column-necessity drops for the new columns, grant-revoked-after-
boot legs (a ready boot whose grant is revoked surfaces the
library 500 on these strict routes — the boot probe gates only
at boot), dead-DSN 503 legs, and the OFF pool-never-opened
rollback. Scaled evidence (executed 2026-12-02, shared host, `-race`
build, throwaway PostgreSQL 18 container): the
`scaled measurement` leg of `TestStatusCollectorsLive` — the
widest PR1 snapshot read — seeds a fleet-shaped state (2,000
active `ingestion_scopes` with active generations, 2,000
`collector_evidence_summary` rows, 50 enabled
`collector_instances`, 2,000 pending `fact_work_items`; the
collectors payload is 27,016 bytes at that seed) and times the
flag-ON local lane through the real boot (statusread pool +
library mux, zero core contact) against the flag-OFF forward
to a core serving the owner-DB reference mux, 15 alternating
A/B rounds after 3 warmups per arm, both arms first pinned to
the reference body. Two runs: local median 22,067,181 ns/op
vs relay 26,732,357 ns/op (ratio 0.825), and local 22,067,389
vs relay 22,052,394 (ratio 1.001) — both inside the D6 1.50
stop threshold (`docs/internal/d6-latency.md`), which the leg asserts
on every live run. The snapshot read cost itself is
library-owned and identical on both arms (same coreserve
handler + SQL via `NewCoreServeMux`); the leg proves the dest
lane around it — one reader-pool hop replacing one core HTTP
hop — adds no pathology at scale. No production wall-time
claim rides these numbers. The dest-side bench pairs (local vs
relay over the fixed-body fake library in
`api/status_collectors_bench_test.go`,
`api/status_ingester_detail_bench_test.go`, and
`api/status_pipeline_bench_test.go`; store, core, and network
time excluded by their headers) measured at `-benchtime=100x`
on the same host: collectors local 4,752/4,682 ns/op (status/
alias) vs relay 75,092; ingester-detail local 4,949/4,820 vs
relay 73,722; pipeline local 28,266 vs relay 75,149. The repo
read-latency family gate (`.github/workflows/read-latency.yml`,
D6 terminated-vs-relay legs) runs in CI on this head.

## PR2 projection leaves: #283, #285, #294

Derived before wiring from the pinned handler and store SQL
(coreserve v0.7.0, parent `internal/query/status.go` Mount,
`status_collector_readiness.go`, `status_freshness_causality.go`,
`status_semantic_extraction.go`, `status_mappers.go`,
`internal/storage/postgres/status.go` — the three projection
handlers are rows in `internal/statusread/grants_pin_test.go`,
so a core edit to any of them trips `TestPinnedCensusSource`);
the live sweeps in this
PR validate or correct every row below, and the proofs
paragraph at the end of this section records the executed
outcome. All three are PostgreSQL reads only, read-only, and
wire `needsStore` true: flag ON with no probed reader pool
answers the dest local 503 before the library, never the
library's DB-nil 500. The shared-key class serves locally;
foreign classes keep the D6 relay, and flag OFF is the
byte-identical forward, as on the pilot and PR1.

Headline grant verdict: this PR adds **zero** grant rows. The
only census delta these leaves carry over PR0 — the collector
fact-evidence read behind `operatorStatusSelection()` — landed
with #284 in PR1 (`collector_evidence_summary` 9 columns,
`ingestion_scopes.collector_kind`), and #285/#294 execute only
statements PR0 already censused. No grant is widened here, and
`fact_records` is explicitly not part of #283: the readiness
payload projects the same collector evidence #284 reads, whose
aggregate the resweep maintains in the summary table.

### #283 collector-readiness

`GET /api/v0/status/collector-readiness` plus alias
`GET /api/v0/collector-readiness` (`getCollectorReadiness`,
status_collector_readiness.go). The handler runs
`operatorStatusSelection()` with `DefaultOptions()` — the
identical selection #284 collectors runs — and projects the
report's collector evidence into per-family promotion proofs
(`collector.PromotionProofs`, staleness judged against the
snapshot `AsOf` with the 24 h `DefaultPromotionStaleAfter`), so
its grant delta over the landed PR1 manifest is **zero**. The
handler caches the computed payload for 30 s in two slots
(unscoped and scoped — the scoped payload redacts instance
IDs). The cache lives on the `StatusHandler`, so each
library-mux instance carries its own: the live proof boots a
fresh mux per seed group and never compares across a warmed
cache. Failure shape: the library 500 `collector readiness
status read failed` (a fenced reader maps to the retryable 503
naming `operations.collector_readiness_status` — library
behavior, rides unchanged); a nil reader 503s in the handler
but is unreachable under the mux. Gate verdict: `needsStore`
true.

### #285 freshness-causality

`GET /api/v0/status/freshness-causality`
(`getFreshnessCausality`, status_freshness_causality.go). The
handler runs `causalityStatusSelection()`
(status_mappers.go:75-79): the zero selection with only
`SkipTerraformStateEvidence` set — byte-identical to the
pilot's `ingesterStatusSelection()` (`SnapshotSelection{}` plus
`WithoutTerraformStateEvidence()`, which sets exactly that
bit) — and projects raw+report in memory (generations,
transitions, causes, pending projection; scope/generation IDs
withheld from scoped callers). Grant delta: **zero**, the same
selection PR0's #289/#290 oracle already proved. Standard-mode
snapshot, so the live proof runs both summary gate states as
PR0 did. Failure shape: the library 500 `freshness causality
status read failed`. Gate verdict: `needsStore` true.

### #294 semantic-extraction

`GET /api/v0/status/semantic-extraction`
(`getSemanticExtractionStatus`,
status_semantic_extraction.go:32) → `LoadSemanticExtractionStatus`
→ `SemanticOnlySnapshotSelection()`. The store short-circuits
the semantic-only mode before every other section and before
the summary gates (status.go:149-157): exactly one statement,
`SemanticExtractionObservabilityQuery` over
`semantic_extraction_jobs`, reading exactly the 14 columns PR0
granted (`status`, `source_class`, `provider_kind`,
`provider_profile_id`, `provider_profile_class`, `policy_state`,
`policy_reason`, `guard_state`, `guard_reason`, `actor_class`,
`acl_state`, `failure_class`, `budget_metadata`, `updated_at`).
Grant delta: **zero**. DB-nil nuance: the handler's nil-reader
branch answers a zero-shape 200, but under the mux the reader
is a non-nil guard, so a DB-nil mux answers the library 500
`semantic extraction status read failed` — the degrade is dead
under the mux and this leaf must never wire `needsStore` false
on its account. Gate verdict: `needsStore` true; the live
proof has no summary-gate leg because the semantic-only read
never reaches the gates.

### PR2 proofs (executed)

Recorded after the wiring below landed; see the PR body for
the commands. Unit/parity: per-leaf compute, parity, and bench
suites under `api/status_collector_readiness_*`,
`api/status_freshness_causality_*`, and
`api/status_semantic_extraction_*` (OFF rollback byte-identical
on every spelling, ON `local_ok` with zero core hits by stub
counter, `CoreCallCounter`, default-transport tripwire, and
AST `RouteClaims` per spelling, ON-no-store local 503
never-500 in both Accept shapes against the real DB-nil
library, the D6 gate matrix, and differential parity against
the standalone library mux and the OFF forward over that mux;
the DB-nil spot-check gains the four new spellings' own
read-failed 500s). Live (PostgreSQL 18):
`TestStatusCollectorReadinessLive`,
`TestStatusFreshnessCausalityLive`, and
`TestStatusSemanticExtractionLive` in `cmd/eshu-api/` serve
each leaf through the real boot as a role holding only the
(unchanged) manifest, byte-identical to the owner-backed mux
over seeded rows — a collector-evidence summary row that
carries the readiness payload's git entry, lifecycle
generations plus a dead-letter work item that carry the
causality counts, and semantic jobs whose queue and budget
sections surface — with least-privilege SQLState sweeps (the
readiness sweep pins that `fact_records` stays at its #293
six columns, never wider), column-necessity drops on the
columns each leaf executes, grant-revoked-after-boot legs,
dead-DSN 503 legs, both summary gate states for #283/#285
(none for #294, above), a fresh boot per seed group for #283's
30 s cache, and the OFF pool-never-opened rollback. Scaled
evidence (executed 2026-12-02, shared host, `-race` build,
throwaway PostgreSQL 18 container): each leaf's `scaled
measurement` leg seeds a fleet-shaped state and times the
flag-ON local lane through the real boot (statusread pool +
library mux, zero core contact) against the flag-OFF forward
to a core serving the owner-DB reference mux, 15 alternating
A/B rounds after 3 warmups per arm, both arms first pinned to
the reference body, ratio asserted inside the D6 1.50 stop
threshold on every live run. #283 collector-readiness (2,000
active scopes + 2,000 `collector_evidence_summary` rows spread
over 4 collector kinds, 50 instances, 2,000 work items;
85,332-byte payload): local median 34,772,512 ns/op vs relay
33,488,847 (ratio 1.038). The readiness handler caches its
payload 30 s per mux, so this leg boots a fresh dest — and a
fresh reference mux on the relay arm — for every sample and
never measures across a warmed cache; each local boot's pool
is warmed by an untimed sibling serve first, matching
production's long-lived pool (timing the first request on a
cold pool instead measured 1.80 — connection setup charged to
the lane, not lane cost). #285 freshness-causality (2,000
scopes, 4,000 generations across lifecycle states, 2,000 work
items across 4 domains including `dead_letter`; 3,910-byte
payload): local 17,019,204 vs relay 22,195,609 (ratio 0.767).
#294 semantic-extraction (10,000 `semantic_extraction_jobs`
across 5 statuses, 2 source classes, 3 provider profiles;
2,393-byte payload): local 13,528,190 vs relay 13,634,496
(ratio 0.992). The PR1 collectors leg re-ran on the same head
at local 22,383,313 vs relay 26,602,166 (ratio 0.841). As on
PR1, the read cost itself is library-owned and identical on
both arms; the legs prove the dest lane around it adds no
pathology at scale, and no production wall-time claim rides
these numbers.

## PR3 operations leaves: #291, #292

Derived before wiring from the pinned handler and store SQL
(coreserve v0.7.0, parent `internal/query/status_operations.go`,
`internal/storage/postgres/status_operations.go`,
`internal/query/operator_control_plane.go`,
`internal/query/status_mappers.go`); the live sweeps in this
PR validate or correct every row below, and the proofs
paragraph at the end of this section records the executed
outcome. Both are PostgreSQL reads only, read-only, and wire
`needsStore` true: flag ON with no probed reader pool answers
the dest local 503 before the library, never the library's
DB-nil 500. The shared-key class serves locally; foreign
classes keep the D6 relay, and flag OFF is the byte-identical
forward, as on the pilot, PR1, and PR2.

Headline grant verdict: this PR adds exactly **one** column,
`ingestion_scopes.source_key`, for the #291 live-activity leg.
The leg's census delta over the #283 operator selection is
three `ingestion_scopes` columns (`scope_kind`, `source_key`,
`payload`), but `scope_kind` and `payload` already landed
with #293 in PR1, so only `source_key` is new here; the
snapshot part of both leaves runs `operatorStatusSelection()`,
whose collector fact-evidence read (`collector_evidence_summary`
9 columns, `ingestion_scopes.collector_kind`) landed with
#284 in PR1. The `fact_work_items` columns the live leg
projects ride the whole-row grant PR0 censused for the
statement's `SELECT *` work input, and the `generation_state`
joins read only already-granted `scope_generations` columns
(`ingested_at`, `generation_id`, `scope_id`). One prior
least-privilege denial flips to a grant by this delta and its
live assertions move with it: `ingestion_scopes.source_key`.

### #291 operations

`GET /api/v0/status/operations` (`getOperations`,
status_operations.go:83). The handler validates `limit` first
— the route's sole query parameter: default 100, range
1..500, anything else (0, 501, non-numeric) answers the
library 400 `limit must be between 1 and 500` before any
store read — then runs `operatorStatusSelection()` with
`DefaultOptions()` (the identical selection #284/#283 run)
and composes the bounded live-activity leg behind
`StatusExtraReadAdmission` (`ReadLiveActivity`,
`status_operations.go` in the store): in-flight
`fact_work_items` (`claimed`/`running`/`retrying`) joined to
`ingestion_scopes` on `scope_id`, ordered `updated_at DESC,
work_item_id` under `LIMIT limit+1` (the extra row is the
`truncated` signal), then annotated `generation_state`
(`stale` only for a retrying row whose generation precedes
the scope's active generation) by two `LEFT JOIN`s on
`scope_generations (scope_id, generation_id)`. The leg
projects `scope_kind`, `collector_kind`, `source_system`,
`source_key`, `active_generation_id`, and
`source_display` (`payload->>'repo_slug'` falling back through
`repo_name` to `source_key`); its scoped predicate adds
`source_key = ANY(...)` equality on the same column, no new
column. The live leg executes through the library mux over
the same statusread pool and role as the snapshot (the mux
builds both from `CoreServeDeps.DB`): no dest-side wiring
beyond `needsStore` true, and the grants above must cover it
on that role. The summary gates reach only the snapshot leg,
never the live leg. Envelope `WriteSuccess` (flat/envelope by
`Accept`), capability `operations.status`. Failure shapes:
the library 500s `operations status read failed` (snapshot
leg, which fails first on a DB-nil mux) and `operations live
activity read failed` (live leg); the extra-nil 503 `live
activity reader not configured` is unreachable under the mux.
Gate verdict: `needsStore` true.

Non-PostgreSQL legs (verified at the pin, not re-litigated):
the D6 contract's disclosed unpinned legs do not reach this
route's fields. The narration-posture override is read only
by the answer-narration handler and `getOperations` has zero
references to it (dest wires `CoreServeDeps.NarrationPosture` for #282,
never read by `getOperations`); the env-derived
governance config is read only by the governance handler.
The only environment that reaches either PR3 leaf is the
summary-reader config the boot already mirrors
(`ESHU_STATUS_SUMMARY_READ_ENABLED` /
`ESHU_STATUS_SUMMARY_STALE_AFTER`, plus the disclosed
backpressure-threshold divergence from PR0). The live leg has
no config leg at all.

### #292 operator-control-plane

`GET /api/v0/status/operator-control-plane`
(`getOperatorControlPlane`, operator_control_plane.go). The
handler runs `operatorStatusSelection()` with
`DefaultOptions()` and `DomainLimit 256` — above the default
top-5 backlog cap so a dead-lettered domain never drops —
and projects the report in memory (`status.ControlPlane`):
no extra SQL, no live leg. Grant delta: **zero** over the
landed manifest (the identical selection #284/#283 run).
Flat `WriteJSON` always, on any `Accept`: an envelope accept
still answers the flat body, and the parity suite pins that
byte-identity explicitly. Failure shape: the library 500
`operator control plane status read failed`, capability
`operations.operator_control_plane_status`. Gate verdict:
`needsStore` true.

### PR3 proofs (executed)

Recorded after the wiring below landed; see the PR body for
the commands. Unit/parity: per-leaf compute, parity, and bench
suites under `api/status_operations_*` and
`api/status_operator_control_plane_*` (OFF rollback
byte-identical, ON `local_ok` with zero core hits by stub
counter, `CoreCallCounter`, default-transport tripwire, and
AST `RouteClaims`, ON-no-store local 503 never-500 in both
Accept shapes against the real DB-nil library, the D6 gate
matrix, differential parity against the standalone library
mux and the OFF forward over that mux — for #291 over the
full `limit` matrix (absent, 1, 500, 0→400, 501→400,
non-numeric→400) and for #292 with the envelope-accept-stays-
flat byte pin; the DB-nil spot-check gains both spellings'
own read-failed 500s). Live (PostgreSQL 18):
`TestStatusOperationsLive` and
`TestStatusOperatorControlPlaneLive` in `cmd/eshu-api/` serve
each leaf through the real boot as a role holding only the
extended manifest, byte-identical to the owner-backed mux
over seeded rows — in-flight claimed/running/retrying work
items joined to a repository scope (one retrying row on a
superseded generation carrying `generation_state:"stale"`,
`limit+1` in-flight rows flipping `truncated`) for #291, and
dead-letter work items across more than five domains
surfacing past the default backlog cap for #292 — with
least-privilege SQLState sweeps (`source_key` granted, its
denial retired from every prior sweep), a column-necessity
drop on `ingestion_scopes.source_key`, grant-revoked-after-
boot legs, dead-DSN 503 legs, both summary gate states, and
the OFF pool-never-opened rollback. Scaled evidence (executed
2026-12-02, shared host, `-race` build, throwaway PostgreSQL
18 container): each leaf's `scaled measurement` leg seeds a
fleet-shaped state and times the flag-ON local lane through
the real boot (statusread pool + library mux, zero core
contact) against the flag-OFF forward to a core serving the
owner-DB reference mux, 15 alternating A/B rounds after 3
warmups per arm, both arms first pinned to the reference body,
ratio asserted inside the D6 1.50 stop threshold on every live
run. #291 operations (2,000 active scopes + 2,000
`collector_evidence_summary` rows, 50 instances, 2,000
in-flight claimed/running/retrying work items — retrying rows
on superseded generations — timed at `limit=500` so the
ordered live-activity read truncates on every sample;
236,252-byte payload): local median 51,940,605 ns/op vs relay
58,082,881 (ratio 0.894). #292 operator-control-plane (2,000
scopes + evidence rows, 50 instances, 2,000 work items across
100 domains and 4 statuses including `dead_letter`, far past
the top-5 cap under DomainLimit 256; 20,224-byte payload):
local 25,576,870 vs relay 29,572,806 (ratio 0.865). As on PR1
and PR2, the read cost itself is library-owned and identical
on both arms; the legs prove the dest lane around it adds no
pathology at scale, and no production wall-time claim rides
these numbers.

## PR4 governance leaf: #286 (W8a lane)

Derived before wiring from the pinned handler and store SQL
(coreserve v0.7.0, parent `internal/query/status_governance.go`,
`internal/query/status_mappers.go`,
`internal/storage/postgres/governance/audit/{store,reader,helpers}.go`,
`internal/query/serve_router.go`,
`internal/query/serve_adapters_core.go`); the live sweep in
this PR validates or corrects every row below, and the proofs
paragraph at the end of this section records the executed
outcome. This is the first status leaf on the W8a wave: the
route keeps its frozen `w8aWave` entry and the untouched
`w8aReadGate`, and its terminal swaps through
`w8aWaveTerminal` behind the same `ESHU_API_STATUS_COMPUTE`
flag. The shared-key class serves locally; foreign classes
fail closed locally at `w8aReadGate` (the gate 401, zero core
contact), credential-less and junk-cookie callers keep the
dest 401, and flag OFF is the terminated local 503
(`serveW8aTerminated`, zero core contact). The other
two W8a status routes did not move in PR4: #287 hosted-readiness
landed in PR5 behind the graph adapter, and #282 answer-narration has
since landed on `w8aWaveTerminal` with `NarrationPosture` wired at boot
(zero PG/Graph handles when `ESHU_API_STATUS_COMPUTE=1`, the terminated
local 503 with the flag off).

### #286 governance

`GET /api/v0/status/governance` (`getGovernanceStatus`,
status_governance.go:55). Three legs, all already wired by
the PR0 boot — this PR changes no boot code:

- Snapshot leg: `operatorStatusSelection()` (the identical
  selection #284/#283/#291/#292 run) through
  `StatusHandler.StatusReader`, which the mux builds over
  `CoreServeDeps.DB` (`newCoreStatusReader`,
  serve_router.go:108). A read failure answers the library
  500 `governance status read failed`. The payload projects
  only the report's semantic-extraction section, but the
  full operator selection executes, so its grant set is the
  landed PR1 operator set. In particular the collector
  fact-evidence read behind this selection never touches
  `fact_records` (its aggregate is the resweep-maintained
  `collector_evidence_summary` PR1 granted); the
  `fact_records` columns in the manifest are #293's, not
  this leaf's.
- Audit leg: `StatusHandler.GovernanceAudit.Summary`, built
  by the mux from the same `CoreServeDeps.DB`
  (`CoreGovernanceAuditStore(writer, …)`,
  serve_router.go:128; a nil DB yields a nil reader,
  serve_adapters_core.go:60-62) — no dest-side wiring. One
  statement (`governanceAuditSummarySQL`, store.go:96-124,
  executed by reader.go `Summary`) over
  `governance_audit_events` reading exactly `event_type`,
  `actor_class`, `scope_class`, `decision`, `reason_code`,
  `occurred_at`. A read failure answers the library 500
  `governance audit summary read failed`. A summary with
  values overrides the env seed counts and promotes an
  unset/`not_configured` audit state to `observed`
  (status_governance.go:72-77); an empty table leaves the
  env posture untouched.
- Env leg: `GovernanceStatusConfigFromEnv(getenv, apiKey !=
  "")` over the raw boot getenv (`cmd/eshu-api/status_boot.go:160`
  — the two-key `statusGateGetenv` allowlist filters only
  the mux `Getenv`, never this read). Every
  `ESHU_GOVERNANCE_*` key (mode, state, source kind, policy
  revision hash, auth/tenant/workspace/egress/retention
  modes, redaction/audit states, extension mode, the three
  section/decision counts, reasons, and the three audit
  seed counts) flows through `normalizeGovernanceConfig`
  into the payload, and `Mode` additionally derives
  `all_scope_route_policy`. Zero `Governance` is not the
  env-empty posture (it loses `TokenConfigured`, flipping
  the derived auth mode to `none`), so every parity oracle
  for this route is built with
  `GovernanceStatusConfigFromEnv` over the same env, never
  zero deps. Executed nuance: the governance route is not
  itself refused by a multi-tenant or unrecognized mode —
  a DB-nil mux in those modes still reaches the handler
  (the snapshot 500 below); the mode refusals land on the
  library's grant-bound routes, not this readback.

DB-nil behavior (executed against the real pinned mux
before wiring, correcting the prep note that predicted a
200): both handler legs are nil-guarded in
`getGovernanceStatus`, but under the mux the snapshot
reader is a non-nil guard, so a DB-nil mux answers the
library 500 `governance status read failed` — the handler's
env-only degrade is dead under the mux, exactly like #294's
zero-shape 200. Gate verdict: `needsStore` true; flag ON
with no probed reader pool answers the dest local 503
before the library, never that 500 and never a degraded
env-only answer where core would show real audit counts.

W8a authorizer: the local lane must judge with
`authorizeW8aSharedKey` + `w8aFamilyDenyMessage`, not the
D6 pair `serveStatusLocalAs` hardcodes today. The two
authorizers and messages are textually identical at this
pin, so behavior is unchanged, but the shared core is
generalized (authorizer + deny message as parameters, the
D6 entry keeping its pair) so the W8a lane names its own
authorizer — the per-class D8 divergence hook and the
deny-shape pin depend on it. Outcome filing
(`fileStatusOutcome`) is lane-neutral and reused as-is.

Grant verdict: exactly one new table row —
`governance_audit_events` (`event_type`, `actor_class`,
`scope_class`, `decision`, `reason_code`, `occurred_at`),
the audit summary statement's full projection. Never
`actor_id_hash` (or `scope_id_hash`, `correlation_id`): the
summary is aggregate-only and the failureread line holds.
No function grants (the SQL is inline). The snapshot leg's
operator selection adds nothing over the landed manifest.

### PR4 proofs (executed)

Recorded after the wiring below landed; see the PR body for
the commands. Unit/parity: `api/status_governance_compute_test.go`,
`api/status_governance_parity_test.go`, and
`api/status_governance_bench_test.go` (OFF rollback
byte-identical through `serveW8aTerminated`, ON `local_ok`
with zero core hits by stub counter, `CoreCallCounter`,
default-transport tripwire, and AST `RouteClaims`,
ON-no-store local 503 never-500 in both Accept shapes
against the real DB-nil library, the W8a gate matrix —
foreign relay, junk-cookie 401 — the W8a deny-branch pin,
differential parity against the standalone library mux and
the OFF forward over that mux in both governance env arms
— `ESHU_GOVERNANCE_*` unset, and set
(`hosted_single_tenant`/`enforcing`) — with the oracle
built through `GovernanceStatusConfigFromEnv` in each arm,
never zero deps; the DB-nil spot-check gains this route's
`governance status read failed` 500, and
`TestStatusOnWiresLandedLeavesOnly` drops governance from
the untouched forwards; in PR4 that left #282/#287 pinned there, and
once PR5 (#287) and #282 landed, all 13 status leaves compute locally
so `TestStatusOnWiresLandedLeavesOnly` pins non-status D6/W8a siblings
as the remaining untouched forwards).
Live (PostgreSQL 18): `TestStatusGovernanceLive` in
`cmd/eshu-api/` serves the route through the real boot as a
role holding only the extended manifest, byte-identical to
the owner-backed mux over seeded `governance_audit_events`
rows whose allowed/denied/unavailable decisions carry the
payload's audit counts, in both summary gate states and
both governance env arms (the set arm's mode/state surface
in the payload while the DB summary overrides the env seed
counts), with least-privilege SQLState sweeps (`actor_id_hash`
never granted), column-necessity drops on
`governance_audit_events.decision` and
`governance_audit_events.occurred_at`, a grant-revoked-after-
boot leg surfacing the library's audit-summary 500, a
dead-DSN 503 leg, and the OFF pool-never-opened rollback.
Scaled evidence (executed 2026-12-02, shared host, `-race`
build, throwaway PostgreSQL 18 container): the `scaled
measurement` leg of `TestStatusGovernanceLive` seeds a
fleet-shaped state (2,000 active `ingestion_scopes` with
active generations, 2,000 `collector_evidence_summary` rows,
50 enabled `collector_instances`, 2,000 pending
`fact_work_items`, plus 10,000 `governance_audit_events`
rows spread across 3 decisions, 2 event types, 2 actor
classes, and 3 reason codes — 1,312-byte payload: the
governance projection carries only the semantic-extraction
section plus the audit summary and env posture) and times the
flag-ON local lane through the real boot (statusread pool +
library mux, zero core contact) against the flag-OFF forward
to a core serving the owner-DB reference mux, 15 alternating
A/B rounds after 3 warmups per arm, both arms first pinned to
the reference body, ratio asserted inside the D6 1.50 stop
threshold on every live run: local median 27,769,809 ns/op
vs relay 31,886,898 (ratio 0.871). As on PR1–PR3, the read
cost itself is library-owned and identical on both arms; the
leg proves the dest lane around it adds no pathology at
scale, and no production wall-time claim rides these numbers.
The dest-side bench numbers are not recorded anywhere; the
enforced scaled medians above are this lane's numbers, and
the rest of this record cannot go stale against a re-run.

## PR5 graph leaves: #287 hosted-readiness (W8a), #288 index (D6)

Derived before wiring from the pinned handler, legacy-workload,
and store source (coreserve v0.7.0, parent
`internal/query/status.go`, `status_scoped.go`,
`status_hosted_readiness.go`,
`status_hosted_readiness_leftovers.go`,
`status_index_retirement.go`, `serve_router.go`,
`internal/graph/legacy/workload/{cypher,detect}.go`,
`internal/query/querycontract/repository_authz{,_context}.go`,
`internal/storage/postgres/repository_retirement_reads.go`);
the live proofs in this PR validate or correct every row
below, and the proofs paragraph at the end of this section
records the executed outcome. These are the final two leaves:
#287 keeps its frozen `w8aWave` entry and swaps through
`w8aWaveTerminal` behind the same flag; #288's two spellings
keep their frozen `d6Wave` entries and swap through
`d6WaveTerminal`. The shared-key class serves locally;
foreign classes fail closed locally at each lane's wave gate
(`w8aReadGate`/`d6ReadGate`: the gate 401, zero core contact),
and flag OFF is the terminated local 503 (zero core contact).

Pre-edit gate (recorded): the entry point is
`cmd/eshu-api` `server.build()` (`boot.go`), which runs the
status lane last among the reader lanes
(`applyStatusComputeChained`, `status_boot.go`) after the
delta-union graph lane (`applyDeltaUnionCompute`); requests
reach `d6WaveTerminal`/`w8aWaveTerminal` behind the untouched
wave gates. The status reader probe
(`statusReaderRuntime.source`) and, in this PR, the graph
probe both complete before `buildStatusMux`, so the mux's
`DB`, `Graph`, and `GraphBackend` and the seam's
store/graph-ready reports all reflect probed state. Data
dependencies are the probed statusread pool (snapshot and
retirement legs) and a probed Neo4j graph (count and Detect
legs). The lane is read-only and produces no data other
consumers re-read, so there is no re-trigger; readiness is a
boot-time verdict until the next restart, the sibling lanes'
shape.

### Arbiter rulings for this leaf (binding)

- **Graph-not-ready is the dest local 503, before the
  library.** A graph-less library answers these routes with
  forbidden degraded 200s (below), so both leaves wire
  `needsStore` **and** `needsGraph`: flag ON with no probed
  reader pool or no probed graph answers
  `eshu-api: status compute is not configured` (503) in
  `serveStatusLocalAsAuth` before the library is touched,
  while the graph-free leaves on the same mux keep serving.
- **The adapter is its own reviewed surface.**
  `graphread.Runner`'s owner-signed single statement
  (`internal/graphread/statement.go`) is not widened. The
  status adapter (`internal/graphread/status_statement.go`,
  `status.go`) mirrors its discipline — byte-exact statement
  keys, per-statement parameter shapes checked before any
  session opens, `RunSingle`, repinned guard tests — as a
  separate multi-statement allowlist.
- **Graph config rides the existing `ESHU_API_GRAPH_READ_*`
  discipline** (`graphread.LoadConfig`, honored only when
  `ESHU_GRAPH_BACKEND` is `neo4j`); `CoreServeDeps.GraphBackend`
  takes the config value `neo4j` only when the probe passes,
  Detect stays library-internal, and `GraphVerify` /
  `GraphDriven` stay nil/false (the mux's own `/readyz` is
  never handed a request by the seam).
- **Scoped-branch reachability under the shared key is
  proven by test, not assumed** (below).
- **A non-nil `Graph` on the shared status mux is proven
  behavior-neutral for the already-flipped routes** by the
  standing parity suites plus a dedicated graph-on/off
  differential (PR5 proofs).

### Route legs

`#287 GET /api/v0/status/hosted-readiness`
(`getHostedReadiness`, status_hosted_readiness.go): the
operator-selection snapshot (PostgreSQL, the landed manifest,
zero delta), then the graph repository count (H1), then —
only when the count read succeeded and `GraphBackend` is
`neo4j` — the library-internal legacy-workload Detect
(`MaxExamined` 5000, `PageSize` 500, no IDs; H2–H6). A nil
graph fails the count in-handler (`graph query is not
configured`) and the payload still answers 200 `not_ready`
with `repository_count: 0` — forbidden on this lane, hence
`needsGraph`. `?format=text` renders the same report as
text; it adds no read.

`#288 GET /api/v0/status/index` + `GET /api/v0/index-status`
(`serveIndexStatus`, status_scoped.go): under the shared key
(see Scoped reachability) the handler runs `getIndexStatus`
(status.go): the filtered snapshot with the zero
`SnapshotSelection` (collector fact-evidence and registry
collectors excluded; Terraform-state evidence **not**
skipped, so the #293 live Terraform statements and stored
model row execute — already granted in PR1), then the graph
count (I1), then the retirement legs. Under the mux,
`StatusHandler.Retirements` is auto-built from the same pool
(`pgstatus.NewRetirementStore(reader)`, serve_router.go), so
`extraAdmission().IndexRetirementReader` is non-nil whenever
the snapshot reader is: the by-state graph count (I2) and
the PostgreSQL tombstone aggregate
(`ReadRetirementSummary`, repository_retirement_reads.go)
execute on every store-ready call. A nil graph keeps the
historical 200 with `repository_count: 0` (I1) and a
zero-filled by-state split (I2) — forbidden on this lane,
hence `needsGraph`.

Failure shapes (library behavior, ride unchanged once the
probe has passed): a failed I1/I2 count answers through
`WriteGraphReadError` under capability
`operations.index_status` when the adapter's verdict is
claimed (503 unavailable, 504 deadline — see the sentinel
bridge below), else the fixed 500 `index status repository
count failed`; a failed H1 fails the `query_readback` check
inside the 200 `not_ready` payload, and a failed Detect
fails `workload_identity_leftovers` the same way. Those
post-boot failure shapes are core's own answers; the
`needsGraph` gate governs the not-ready boot states only,
exactly as `needsStore` governs the store states on every
earlier leaf.

### Complete AllScopes Cypher census (byte-exact)

Statement keys below are compared byte for byte — no
parsing, no normalization, no interpolation — and the
`Run`/`RunSingle` column is part of the allowlist: a
statement arriving through the other method is refused
before any session opens. Nine distinct texts (seven from
PR5 plus two `#931` unscoped whole-graph totals `I3`/`I4`):

| # | Statement (byte-exact) | Params | Call | When |
|---|---|---|---|---|
| H1/I1 | `MATCH (r:Repository) RETURN count(r) as count` | nil | `RunSingle` | hosted-readiness always; index when graph non-nil. One shared text, two call sites. |
| H2 | ``MATCH (w:Workload)\nWHERE 'workload:' + w.name = w.id AND w.generation_id IS NULL AND w.id > $after\nRETURN w.id AS id, w.name AS name, w.repo_id AS repo_id\nORDER BY w.id\nLIMIT $limit`` (`candidatePageCypher`) | `{after: string, limit: int}` | `Run` | Detect paging, ≤10 pages + probe rows |
| H3 | ``MATCH (i:WorkloadInstance)-[r:INSTANCE_OF]->(w:Workload)\nWHERE w.id IN $ids\nRETURN DISTINCT w.id AS id`` (`instanceEdgeCypher`) | `{ids: []string}` | `Run` | per non-empty Detect page |
| H4 | ``MATCH (i:WorkloadInstance)\nWHERE i.workload_id IN $ids\nRETURN DISTINCT i.workload_id AS id`` (`instancePropertyCypher`) | `{ids: []string}` | `Run` | per non-empty Detect page |
| H5 | ``MATCH (rp:Repository)-[d:DEFINES]->(t:Workload)\nWHERE t.id IN $twin_ids AND t.generation_id IS NOT NULL\nRETURN t.id AS id, rp.id AS repo_id`` (`twinCypher`) | `{twin_ids: []string}` | `Run` | per page with ≥1 twin id (Detect skips an empty twin set) |
| H6 | ``MATCH (w:Workload)-[r]-(o)\nWHERE w.id IN $ids\nRETURN w.id AS id, type(r) AS type, startNode(r) = w AS outgoing, o.id AS other_id, labels(o) AS other_labels`` (`relationshipsCypher`) | `{ids: []string}` | `Run` | per non-empty Detect page |
| I2 | ``MATCH (r:Repository)\nRETURN r.evidence_source AS src, count(*) AS count`` (`indexStatusRepositoryCountByStateCypher`) | nil | `Run` | index only, behind the auto-built retirements reader |
| I3 | `MATCH (n) RETURN count(n) AS node_count` (`statusGraphNodeCountCypher`) | nil | `RunSingle` | unscoped index-status only (`#931`), whole-graph node count |
| I4 | `MATCH ()-[r]->() RETURN count(r) AS relationship_count` (`statusGraphRelationshipCountCypher`) | nil | `RunSingle` | unscoped index-status only (`#931`), whole-graph relationship count |

(`\n` above is a literal newline in the raw-string
constants; the guard test pins the Go literals themselves,
not this table's rendering.)

Parameter shapes, from `detect.go` at the pin: H1/I1, I2,
I3, and I4 bind no parameters (nil, accepted as nil-or-empty
only). H2
binds exactly `{after, limit}`: `after` is a string (empty
on the first page, then the last id of the previous page)
and `limit` is `want + 1` with `want` in 1..500 (page size
capped at `MaxBatch*5` = 500), so the adapter admits 1..501.
H3/H4/H6 bind exactly `{ids}` and H5 exactly `{twin_ids}`:
a `[]string` built from one page of at most 500 candidates,
never empty (`evaluatePage` returns before any read on an
empty page, and the twin read is skipped when no candidate
names a twin; an empty `IN $ids` binds null and silently
matches nothing in the pinned note). The adapter therefore
admits a slice of 1..500 strings and refuses nil, empty,
over-long, and non-string shapes. Elements may be empty
strings only as data (a candidate row with an empty id
cannot arise from H2's own keyset, and core binds ids as
given); the shape check does not second-guess element
content beyond type.

Explicitly **not** allowlisted, from the same package:
`candidatesByIDsCypher` (reachable only through
`Detect` with `Options.IDs` non-empty — the retirement
dry-run path, never the readiness call, which passes no
IDs) and `DeleteNeo4jCypher` (a write). The guard suite
pins both byte strings as refused, and the write-token scan
over the allowlist stays green.

Scoped reachability: `serveIndexStatus` dispatches on
`RepositoryAccessFilterFromContext(...).Scoped()`. The
shared key resolves to `AuthModeShared`, and
`RepositoryAccessFilterFromContext` returns
`{AllScopes: true}` for that mode (and for an absent auth
context, which the enforced mux never produces), so
`Scoped()` is false and `getScopedIndexStatus` — with its
dynamically built `MATCH (r:Repository) WHERE (r.id IN
$allowed_repository_ids OR r.id IN $allowed_scope_ids)
RETURN count(r) AS count` (note the capital `AS`, a
different byte string from H1) and its
`allowed_repository_ids` / `allowed_scope_ids` /
`scope_grant_N` parameters — is unreachable on this lane.
Foreign credential classes never reach the local terminal
at all: the D6 gate fails them closed (the gate 401, zero
core contact). This is proven,
not assumed: the adapter refuses the scoped byte string and
its parameter shapes in unit tests, and the live proof wraps
the reference mux's graph with a recorder and asserts every
statement the shared-key class actually emits is one of the
nine above. A scoped caller that ever did reach the mux
would fail closed at the adapter (the library's 500 for the
scoped count), never a widened allowlist. Hosted-readiness
has no scoped graph branch: `scopedAuthContext` only
redacts the coordinator section of the payload.

### Adapter design (`internal/graphread`)

`StatusRunner` (status.go) is the `coreserve.GraphQuery`
(`Run` + `RunSingle`) over the same session, slot, timeout,
and one-retry discipline as `Runner` (10 s per statement,
concurrency cap equal to pool size). The dest seam bounds
the request context (30 s), but the handlers pass that
context straight through, so the adapter also bounds a
deadline-less context itself with the same 10 s read timeout
— the core reader's contract — rather than refusing it the
way the delta-union port (whose checker guarantees a
deadline) does; an unbounded read still never runs. This
was settled by execution: the first live matrix failed with
the handlers' count reads refused on a deadline-less
standalone-mux request context. Both methods run
`checkStatusRequest` (status_statement.go) before any
session opens: byte-exact statement key, method match, and
the parameter shapes above; refusal is the closed sentinel
pair `ErrStatusStatementNotAllowed` /
`ErrStatusParamsNotAllowed`, carrying no driver or statement
text. `RunSingle` is `Run` plus the core reader's
first-row-or-nil contract (no rows → `nil, nil`, which each
handler already judges: hosted-readiness reads it as 0,
index answers its no-row 500). The delta-union `checkRequest`
and its single statement are untouched.

Pool and budget: the graph pool is a Bolt pool, budgeted by
`graphread.Budget` (`PoolSize × (1 + 1) ≤ 8` fleet ceiling),
never a PostgreSQL primary-line term — the status lane's
primary-line demand is unchanged (its one reader pool).
When the delta-union lane is also on, it opens the graph
pool first (boot order) and the status adapter is derived
from that same runner — one driver, one pool, one slot set,
no second Bolt demand and no second drain closer. When it
is off, the status lane opens its own runner from the same
`ESHU_API_GRAPH_READ_*` config and registers it with the
drain as `status_graph_read`. Either way the fleet Bolt
demand stays `PoolSize × 2 ≤ 8` at the default 4, disclosed
here rather than silently doubled.

Error verdicts and the sentinel bridge: driver failures map
through the existing `mapDriverError` + `classify` onto
`ReadError` with the apilib verdict sentinels. The library's
`WriteGraphReadError`, however, claims errors by identity
(`errors.Is`) against the parent module's internal
`querycontract` sentinels, which no dest-importable package
re-exports at this pin — the apilib sentinels are distinct
`errors.New` values with identical text. Left unbridged, a
post-boot graph outage on the index route would answer the
fixed 500 where core answers the retryable 503 (and a
deadline the 500 where core answers 504). The status
adapter therefore wraps its unavailable/deadline verdicts in
a `statusVerdictError` whose `Is` also matches a target
whose text equals the pinned verdict text it already
carries, so the library claims the same 503/504 it claims
for core's own reader. The bridge matches exactly those two
closed texts, adds no text of its own, and is pinned by an
executed test against the real mux (a connectivity failure
through the adapter must surface as 503
`backend_unavailable`, never the 500) — if a later pin
rewords either sentinel, that test goes red instead of the
lane silently diverging. Unclassified failures keep the
fixed 500 face, as in core.

### Boot wiring and the probe

While `ESHU_API_STATUS_COMPUTE` is on (and only then), the
boot loads the graph config with
`graphread.LoadConfig(getenv, getenv("ESHU_GRAPH_BACKEND"))`:
a config error refuses the boot (the delta-union precedent —
a half-written graph credential set is an operator error,
not a degradation); no graph variables at all is the
graph-missing outcome. With a config, the boot opens (or
derives, above) the status runner and probes it once with
the allowlisted H1 count under a bounded context: any probe
failure — unreachable graph, refused credential, unusable
database — is a missing piece, logged once with a closed
reason, never a boot refusal, so a graph outage at boot
leaves the two graph leaves on the local 503 until the next
restart while every graph-free leaf serves (the PG probe's
policy). Graph-ready is reported to the seam via
`WithStatusGraphReady`, and only a ready graph is set on
the mux: `CoreServeDeps.Graph` is the adapter and
`GraphBackend` is `neo4j`; otherwise both keep today's zero
values, so the not-ready arm is byte-identical to the
landed mux for every already-flipped route. The log line
gains a `graph_ready` field. The pool the status lane opens
itself joins the drain; a derived adapter closes with the
delta-union runner's existing closer.

Mux neutrality in the ready arm: setting `Graph` fans the
adapter out to every graph-backed handler the library
builds, but the seam only ever hands the status mux the
flipped status routes, and none of the landed leaves
(`#283`–`#286`, `#289`–`#294`) reads the graph — their
handlers execute snapshot, summary, live-activity,
governance-audit, and env legs only. Any other handler
reached in error would fail closed at the allowlist, never
serve widened Cypher. The PR5 proofs pin both halves: the
standing parity suites run against a graph-carrying mux,
and a dedicated differential serves every flipped spelling
through graph-nil and graph-ready muxes over the same fake
store and requires byte-identical answers.

### PostgreSQL grant verdict

Exactly one new table row: `repository_retirements`
(`requested_at`, `readmitted_at`, `retired_at`, `state`) —
the tombstone aggregate's full column set (counts by state
among un-readmitted rows, oldest pending `requested_at`,
last completed `retired_at`). Counts and ages only, never
`repo_id`: the aggregate names no repository, and the
per-repository retirement state the repository handlers
serve rides a different lane. The snapshot legs add
nothing: #287 runs the operator selection PR1 censused, and
#288's zero selection executes only statements already in
the manifest (its Terraform-state read is #293's, granted
in PR1; it runs neither the collector fact-evidence read
nor registry collectors).

### PR5 proofs (executed)

Recorded after the wiring below landed; see the PR body for
the commands. Adapter: `internal/graphread/status_*_test.go`
(byte-exact census of the nine texts with method and
parameter-shape pins, refusal of the scoped count bytes,
`candidatesByIDsCypher`, and the delete statement, RunSingle
first-row/nil semantics, deadline/slot/retry reuse, and the
sentinel-bridge mux execution) plus the standing guard
suite unmodified. Unit/parity: `api/status_hosted_readiness_*`,
`api/status_index_*`, and bench suites (OFF rollback
byte-identical on all three spellings, ON `local_ok` with
zero core hits, the store/graph ready matrix — store-down,
graph-down, both-down all answer the local 503 before a
counting fake library, never the degraded 200s — W8a and D6
gate matrices, differential parity against the standalone
graph-carrying library mux and the OFF forward over it,
the graph-neutrality differential over every flipped
spelling, and the scoped-refusal pins). Live (PostgreSQL 18
+ Neo4j Community): `TestStatusHostedReadinessLive` and
`TestStatusIndexLive` in `cmd/eshu-api/` serve the leaves
through the real boot as a role holding only the extended
manifest, byte-identical to the owner-backed reference mux
over seeded graph state — repository counts and by-state
splits that change with the seed, a name-only Workload with
a scoped twin that flips the leftovers check, tombstone
rows that carry the retirements block — with the recorded
statement census asserted equal to the nine allowlisted
texts, least-privilege and column-necessity sweeps over the
new table, dead-DSN and dead/wrong-credential graph legs
answering the local 503, and the OFF rollback;
`TestLiveStatusGraphProof` in `internal/graphread/` runs
every allowlisted statement through the real driver and the
READ-mode write rejection. Each dual-store proof ends with a
scaled local-vs-relay leg (`status_graph_scaled_live_test.go`):
a fleet graph seed (2000 Repository nodes with an even
canonical/stub split, 1200 name-only Workload candidates each
with a generation-stamped scoped twin and a DEFINES edge, 600
WorkloadInstance edges with workload_id properties — Detect
pages 500+500+200 past two full 500-pages) on top of the
proof's PG seed, timed flag-ON local lane through the real boot
against the flag-OFF forward to a core serving the
owner-backed graph reference mux, 3 warmups plus 15 alternating
rounds per arm, median ratio inside the D6 1.50 bound.
Measured 2026-12-02 against throwaway PostgreSQL 18 +
Community Neo4j: hosted-readiness seed
`pg=collectors+evidence repos=2000 candidates=1200 twins=1200
instances=600` payload 2773 bytes local median 274268583 ns
relay median 272848155 ns ratio 1.005; index seed
`pg=collectors+retirements repos=2000 candidates=1200
twins=1200 instances=600` payload 2430 bytes local median
9506240 ns relay median 8843992 ns ratio 1.075. The
live-postgres-status CI job gains the Neo4j service so the
dual-store proofs run there; the graphread proof stays in
live-neo4j. Further measured numbers land in the PR body, not
here.

## Re-census at coreserve v0.8.1 (parent 6c4ebd579a0a)

Taken against parent `v0.0.0-20261203190035-6c4ebd579a0a`
(`go/coreserve` v0.8.1, tag on eshu-hq/eshu 8de5177c20). Three pinned sources
moved:

- `status_queries.go`: `generationTransitionsQuery` picks the five
  newest transitions in a `MATERIALIZED` CTE over
  `scope_generations` before it joins `ingestion_scopes`. Same
  columns, same output order. No grant change.
- `reducer_queue_readiness_sql.go` (eshu#11941): the readiness gate
  now reads the trigger-maintained `domain_readiness_gates`
  (`gate_class`, `gate_unit_id`, `generation_id`, `ready`,
  `scope_id`) through a new `reducer_claim_readiness_domains` CTE,
  in place of `graph_projection_phase_state`.
- `source_backpressure_probe.go`: the claimable-signal statement
  declares that CTE. Its `claimableReadySQL` uses the new gate, so
  the statement reads `domain_readiness_gates`.

`grants.go` adds one row: SELECT (`gate_class`, `gate_unit_id`,
`generation_id`, `ready`, `scope_id`) on `domain_readiness_gates`.
The `graph_projection_phase_state` row stays, because the blockage
CTEs in `status_blockage.go` (unchanged) still read it directly.
Migration `415_domain_readiness_gates.sql` joins the digest pins
(62 files; the header said 65 before this change while the map held
61). The claimable-signal statement runs whenever core has engaged a
pacing latch. That is database state (an engaged
`workflow_claim_pacing` row), not a setting of this lane, so the new
row is required: without it the status read fails while a latch is
engaged.

## Re-census at coreserve v0.8.2 (parent 96d23482bb2d)

Taken against parent `v0.0.0-20261204204624-96d23482bb2d`
(`go/coreserve` v0.8.2, tag on eshu-hq/eshu d798d26acc). One pinned source moved:
`internal/storage/postgres/terraform/state/status.go`.
`terraformStateRecentWarningsQuery` now reads
`fact_kind = 'terraform_state_warning'` rows in a `warning_facts AS
MATERIALIZED` CTE (eshu-hq/eshu#12029) before it joins
`ingestion_scopes`, so PostgreSQL uses the new
`fact_records_terraform_state_warning_idx` (migration 417) once instead
of re-probing `fact_records` per scope. The CTE reads `fact_records`
(`fact_id`, `fact_kind`, `generation_id`, `observed_at`, `payload`,
`scope_id`), the same columns the old join read and the same ones the
`fact_records` row already grants. The `ingestion_scopes` predicates
are unchanged. `grants.go` is unchanged; only the digest moves. The
index migration needs no grant and is not pinned.

## #282 answer-narration (W8a)

Landed against `github.com/eshu-hq/eshu/go/coreserve v0.9.3` (which
carries the `BuildAsk` / `NarrationPosture()` export introduced in
`v0.9.0`; see `docs/internal/decisions/ask-census.md`). This is the thirteenth
and final status leaf in epic `#69` and the third W8a status leaf
alongside `#286` governance and `#287` hosted-readiness.

### Boot wiring and store/graph independence

- **Single shared `BuildAsk` construction:** `cmd/eshu-api/boot.go`
  calls `buildAskOnceWith` (`cmd/eshu-api/ask_boot.go`) once before
  `status_boot` (`applyStatusComputeWithAsk`,
  `cmd/eshu-api/status_boot.go`) whenever either
  `ESHU_API_STATUS_COMPUTE` or `ESHU_API_ASK_COMPUTE` is ON. When both
  flags are OFF, `buildAskOnceWith` returns `nil` and `coreserve.BuildAsk`
  is never called. When both flags are ON, `BuildAsk` runs once and
  both lanes share the resulting `askBootBuild` (`NarrationPosture()`
  for `#282`, `Handler` for `#338`).
- **Env gating:** `askGateGetenv` exposes only the 5 static Ask keys
  plus at most 1 collision-guarded `credential_source.handle` env var
  name; a colliding handle fails closed so `GET /api/v0/status/answer-narration`
  reports `provider_configured=false`, `state=provider_unavailable`.
- **Zero PG/Graph handles (`needsStore=false`, `needsGraph=false`):**
  `buildStatusMuxGraphWithAsk` threads `askBuild.result.NarrationPosture()`
  into `CoreServeDeps.NarrationPosture`. When `NarrationPosture` is
  wired, the coreserve status handler resolves governed narration
  posture in-process without touching PostgreSQL or Neo4j.
  `api/status_answer_narration_compute.go` swaps the terminal on
  `w8aWaveTerminal` behind `ESHU_API_STATUS_COMPUTE` with
  `needsStore=false` and `needsGraph=false`: zero reader pools opened,
  zero `poolbudget` terms, zero grant rows added. Flag OFF keeps
  `serveW8aTerminated` (the terminated local 503, zero core contact);
  foreign credential classes fail closed locally at `w8aReadGate` (the
  gate 401, zero core contact); the shared-key class serves locally
  with the flag on.

### Proofs (executed)

- **Zero-core proof:** `api/status_answer_narration_compute_test.go`
  (`TestStatusAnswerNarrationOffRollbackRelaysByteForByte`,
  `TestStatusAnswerNarrationOnRoutingAndZeroCore`,
  `TestStatusAnswerNarrationOnUnconfiguredLibrary503`,
  `TestStatusAnswerNarrationOriginFreeLocal200`,
  `TestStatusAnswerNarrationOnBudgetExpiryAnswersRetryable503`,
  `TestStatusAnswerNarrationOnGateMatrix`,
  `TestStatusAnswerNarrationOnDenyBranchShapePinned`, and static AST
  `TestZeroCore_StatusAnswerNarrationClaim`),
  `api/status_answer_narration_parity_test.go`
  (`TestStatusAnswerNarrationOnUsesNoDefaultClient`), and
  `cmd/eshu-api/status_answer_narration_boot_test.go`
  (`TestBootStatusAnswerNarrationAndAskMatrix`,
  `TestBootStatusAnswerNarrationCollisionGuardFailsClosed`,
  `TestAskBuilderFallbackAndNilBuilder`).
- **Parity proof:** `api/status_answer_narration_parity_test.go`
  (`TestStatusAnswerNarrationParityVsLibraryStandalone` and
  `TestStatusAnswerNarrationParityVsCoreForward`) across all three
  env arms (disabled/unavailable, ask-enabled/narration-disabled,
  enabled/configured) and six request shapes (plain, envelope, trailing
  slash, v1 alias, v1 envelope, query param) with RFC3339 `updated_at`
  scrubbing and `storeReady=false`, `graphReady=false`, plus full-boot
  parity in `cmd/eshu-api/status_answer_narration_boot_test.go`.
- **Paired benchmark proof (`api/status_answer_narration_bench_test.go`):**
  Metric boundary: both legs run the real pinned `coreserve` library
  mux (enabled/configured arm, `storeReady=false`, `graphReady=false`)
  through the full production `Handler` chain (deprecation -> v1
  rewrite -> telemetry -> W8a wave gate -> W8a family authorizer ->
  terminal); Local serves in-process (flag ON, zero HTTP hops) and
  Relay forwards over loopback to the identical library mux (flag OFF,
  one HTTP hop). Network transit outside loopback is excluded and no
  production wall-time claim rides these numbers. Executed
  `go test -bench='BenchmarkStatusAnswerNarration' -benchmem -count=5 -run='^$' ./api`
  on linux/arm64 (2026-12-06):
  - `BenchmarkStatusAnswerNarrationLocalRead-16` (5 runs):
    `11877`, `11740`, `11750`, `11786`, `11763` ns/op;
    `9007`, `9008`, `9007`, `9007`, `9008` B/op; `112` allocs/op.
    **Median: `11,763 ns/op`, `9,007 B/op`, `112 allocs/op`.**
  - `BenchmarkStatusAnswerNarrationRelayRead-16` (5 runs):
    `54308`, `54359`, `54507`, `55833`, `54746` ns/op;
    `50706`, `50717`, `50677`, `50623`, `50629` B/op;
    `205`, `205`, `206`, `205`, `205` allocs/op.
    **Median: `54,507 ns/op`, `50,677 B/op`, `205 allocs/op`.**
  - **Local/Relay median ratio: `0.216`** (`11,763 / 54,507`, 4.63x
    faster, -82.2% `B/op`, -45.4% `allocs/op`), well below D6's `1.50`
    stop bound.
