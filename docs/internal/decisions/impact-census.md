# Impact read census (epic #69, P0)

P0 record for the 13 `POST /api/v0/impact/*` operations in the
`impact` section of eshu-hq/eshu-api#69 (#415–#427), taken against
`origin/main` c0360a8. At that pin every operation still forwards
to the core origin: `api/impact_wave.go:129-136` mounts all 13 rows
(plus trailing-slash twins) on one shared terminal,
`api/impact_terminate.go:94` ends in `forwardToCore(viaNative)`,
and the gate at `api/impact_terminate.go:116-141` relays foreign
credential classes explicitly. Forwarding behind the local gate is
not compute ownership (ADR-0002 section 1). The impact parity and
conformance tests at the pin prove forward fidelity only
(`api/impact_conformance_test.go` asserts `core.hits == 1`); no
zero-core-call proof exists for any of these routes, and no
`RouteClaim` for impact exists in `api/zerocore_census_test.go`.

Pins: `github.com/eshu-hq/eshu/go/coreserve` v0.6.2 and
`github.com/eshu-hq/eshu/go` v0.0.0-20261202023614-8b87ff529ab3
(`go.mod:7-8,36`). The pin's impact mount
(`internal/query/impact/handler.go:189-201`, 13 POSTs) matches the
satellite wave table (`api/impact_wave.go:105-119`) exactly. The
pin surface is `ImpactReadAdmission` v0
(`contracts/impact-read-admission.md`, 14 re-declared read methods,
no transport constructor by design). All 13 handlers are
read-only: no `INSERT`/`UPDATE`/`DELETE`/`CREATE`/`MERGE`/`Exec`,
no audit append, no work claiming in the pinned impact handler
files; no handler reads `os.Getenv` directly. Every operation is
therefore a read-query POST (P3 graph legs, P4 content/code legs
per ADR-0002:121-124); none is a P6 mutation. All 13 issues were
verified OPEN with every acceptance box unchecked at c0360a8; none
is already satisfied.

## Classification

Store class is the pinned handler's actual store use, opened at
the pin. `Run`/`RunSingle` are the pin's `GraphQuery` methods.
Phase is the handler's capability/profile gate
(`RequiredProfile=local_authoritative`; the pin carries no
migration-phase number for these ops).

| Issue | Operation | Store class | Pin methods exercised | Semantics |
|---|---|---|---|---|
| #415 | blast-radius | Graph only | `Run` only: repository 1× `DEPENDS_ON*1..5`, terraform_module 2×, crossplane_xrd 1×, sql_table 1× CALL-UNION, +1 tier `Run` best-effort. No PG, content, K8s/ECS, `RunSingle` | read |
| #416 | change-surface (legacy) | Graph only | `Run` only: sequential resolver probes, per-depth outgoing traversal (+Repository consumer `Run`s). No content legs | read |
| #417 | change-surface/investigate | Hybrid PG+Graph, each conditional | Topic-only: `InvestigateCodeTopic` (`content_entities`+`content_files`); changed-paths-only: `ListRepoEntitiesByPaths` (`content_entities`); graph-target-only: resolver + traversal `Run`. No `RunSingle`/K8s/ECS | read |
| #418 | contracts | Graph only | `Run` only (`Repository-[:EXPOSES_ENDPOINT]->Endpoint`); non-http families return deferred empty 200 with no graph call | read |
| #419 | deployment-config-influence | Hybrid + Entity dual-pin | `Run` + `RunSingle` (workload selector) + `SearchEntitiesByName`/`ListRepoEntitiesByIDs`/`ListRepoK8sSelectCandidates`/`ListRepoEntities`; `TraceContext` enrichment rides the Entity pin, not the impact pin. No live/ECS | read |
| #420 | developer-change-plan | Hybrid, identical to #423 | Exactly the #423 subset; the rest is pure shaping (`read_only:true`), `developer_intent` never reaches a store | read |
| #421 | entity-map | Graph only | `Run` only: resolver + outgoing/incoming traversal. No PG, no PathProbe | read |
| #422 | explain-dependency-path | Graph only | PathProbe `ResolveAnchor` (`RunSingle`)/candidates (`Run`), `shortestPath` `RunSingle`, `PathNodes`/`PathHasNodes`/`DependencyHops`. No PG | read |
| #423 | pre-change | Hybrid, same subset as #417 | `FetchCodeSurface` legs as #417 + resolver + traversal `Run`; base/head refs echoed only, no git read | read |
| #424 | resource-investigation | Graph only | Selector `Run` fan-out + section reads; PathProbe `ResourceInvestigationHops` only. No PG | read |
| #425 | trace-deployment-chain | Hybrid + Entity dual-pin + live/ECS | `Run` + `RunSingle` (workload selector) + `SearchEntitiesByName`/`ListRepoEntitiesByIDs`/`ListRepoK8sSelectCandidates`/`ListRepoEntities`/`ListRepoEntitiesByType` + `HasLiveIdentityMatch`/`ListLiveIdentityMatches` + `ListRunningTasks`; `TraceContext` rides the Entity pin | read |
| #426 | trace-exposure-path | Hybrid PG-anchor + Graph | `GetEntityContent` or exact-candidate resolve (`content_entities`), then `Run` only (CALLS traversal). No PathProbe/`RunSingle` | read |
| #427 | trace-resource-to-code | Graph only | PathProbe `ResolveAnchor` (`RunSingle`)/candidates (`Run`) + repo-path `Run` + `PathNodes`/`TraceHops`. No direct PG | read |

REQUIRED (closed at L7, see L7 outcome): the exact
`TraceContext`/Entity-pin method subset and its secondary Neo4j
reads for #419/#425, and the individual `ListRepoEntities*` SQL
bodies (grant columns) — settled at L7 with digest pinning
(`internal/impactread/grants.go`,
`internal/impactread/grants_pin_test.go`, 62 pinned files).

Consistency: eventual reads over reducer-materialized graph and
content; 1–3 separate auto-commit graph reads per request, no
cross-store transaction, no read-your-writes need. PG legs follow
the primary-pinned sibling precedent
(`internal/supplyread/doc.go:20-27`); read-replica eligibility is
not inherited and is claimed per leaf only with proof. Neo4j
sessions are `AccessModeRead`.

## Auth matrix and the zero-core carve-out

Scoped-token support core-side covers 12 of 13 operations
(pin `auth/scoped_routes_impact.go:52-74`); grants are pushed into
Cypher/SQL before `LIMIT`, an empty grant yields an empty 200
with no store call, and an explicitly ungranted `repo_id` yields
404 before any content read (#417/#423/#420; #425/#419 per spec).
#421 entity-map is the separate row: scoped-token is NOT
supported core-side (no `x-scoped-token-support`, absent from the
scoped allowlist, no repository-access filter in the entity-map
handler files). No scoped support may be claimed for #421.

Arbiter ruling (recorded on this drive's issues and PRs; ADR-0002
sequences reads P2–P4 before the P5 auth matrix, and the census
unit is per-credential-class, `api/zerocore_census_test.go:18`):

> Zero-core scope: shared-key class only (RouteClaim
> Credential=shared-key). Scoped-token, OIDC, and browser-session
> callers relay explicitly, core-judged including grant filtering,
> until the P5 auth-matrix move; credential-less 401 with zero
> core contact. Read-query P3/P4; GovernanceAudit unwired — the
> local lane appends no read-authz audit rows, relayed classes
> keep core audit. Epic tick pending flag-on live shared-key
> proof.

`CoreServeDeps.GovernanceAudit` stays nil in the impact boot
(mirroring `cmd/eshu-api/supplychain_boot.go:226-235`). Wiring it
would append zero events on the shared-key class yet
reclassify every leaf to a P6 audit-writing leaf (writer pool,
primary budget term, parallel-replica contention proof). The
boot still wires `Governance: GovernanceStatusConfigFromEnv` for
mode-dependent denial parity.

## Vehicle

ADR-0002 section 2: one extracted implementation, no fork. The
pinned coreserve library already serves these handlers:
`query.BuildCoreRouter` (pin `serve_router.go:217-228`) builds the
impact handler internally from `deps.Graph`, a content reader
over `deps.DB`, Postgres K8s/ECS stores, and internal
CodeSurface/TraceContext/PathProbe adapters. The dest owes boot
wiring and one adapter, not handlers.

- Flag `ESHU_API_IMPACT_COMPUTE` in the `api` package (pattern:
  `api/supplychain_compute.go:78,155-159`), read once at boot.
  Flag OFF is byte-for-byte today's forward — the rollback
  inverse for the whole family, no data migration. Flag ON
  without ready stores serves the local 503, never the relay.
- An impact-specific mux builder in `cmd/eshu-api`. The shared
  `buildSupplyChainMuxForFlag` hardcodes `Graph:nil` and must not
  gain a Graph: that would silently change the supply-chain
  read and suppression mux surfaces.
- A per-route terminal selector behind the untouched
  `impactReadGate` (pattern: `api/supplychain_compute.go:209-226`).
  The arbiter rejected a single all-13 switch: each leaf flips
  only its named routes to local.
- `CoreServeDeps` the impact boot sets: `DB` borrowed-or-nil
  for the pilot (the probed supply reader's handle iff already
  built in this boot; arbiter ruling Q2.1 — construction is
  nil-tolerant, and the graph-only pilot never touches it),
  `Graph`, `APIKey` with `AuthEnforcementConfigured=true`,
  `Governance` from env, `GovernanceAudit=nil`, an exactly-N
  filtered `Getenv` (pattern: `supplychain_boot.go:175-200`; the
  pilot set is empty, later key sets are censused per handler
  at their leaf — never the whole env), `Profile` and
  `GraphBackend` set explicitly (no dest precedent sets them
  today; pin deployment values are production/neo4j).
- Graph adapter (the one local gap): the pinned coreserve
  (v0.6.2 at census time, v0.7.0 since the #654 pin bump — the
  pilot suites pass unchanged on v0.7.0) exports
  the `GraphQuery` alias (`Run`+`RunSingle`) but no Neo4j graph
  builder (`serve.go:46-48`: built by the binary), and no
  graph-read sentinel — the identity trap the bridged face
  exists for. Settled by the arbiter ruling (Q1): a general
  `graphread.QueryRunner` on the existing session seam, every
  statement passed through the production write-token scanner
  before any session opens (exact allowlisting rejected: the
  rendered byte set is not finite), failures re-faced as
  text-bridged core sentinels so handlers keep answering
  503/504, `RunSingle` matching core semantics exactly (pin
  `neo4j.go:178-192`: `nil,nil` on zero rows, else `rows[0]`;
  driver values passed through unnormalized — handlers
  type-switch on driver node values). The delta `Runner`, its
  byte-exact allowlist, and every driver-import guard count
  survive unchanged; both runners share one driver and one
  slots semaphore via `graphread.Source`.
- PG reader: borrow-or-nil now; `internal/impactread` at the
  first PG leaf (L5 head), mirroring `internal/supplyread`
  (config, redacted DSN, `[]AdminMutationGrant` rendered via
  `Grant.Statement` — never hand-written `GRANT` — dest probe,
  digest-pinned grant test, lazy primary-pinned pool). No grant
  is widened ahead of its leaf and `supplyread` grants never
  gain content columns; grant first, deploy second.
- Pool budget: the eight current primary consumers sum to
  43/replica against `PrimaryPerReplicaShare` 33
  (`internal/poolbudget/primary.go:6-59`) — already ten over
  before impact adds a term (45/33 at the default 2; impact
  adds no term in this PR). A new term
  joins as the last `SaturatingAdd` in the last boot opener, and
  the mandatory read-only re-census (`primary.go:25-26`) must
  clear it before any live enablement. Dark merge is unblocked:
  flag OFF opens no pool.
  Correction (append-only, 2026-12-05): the ops-qa primary re-census
  is now recorded in `internal/poolbudget/primary.go` (`max_connections`
  1000, standing fleet 692, raising `PrimaryPerReplicaShare()` from 33
  to 124; all fourteen defaults = 55 fit with 69 per replica to spare).
  The pool-budget gate is cleared for `ops-qa` (`ops-prod` remains
  uncensused).
- Boot inserts after the last reader lane (the status reader,
  whose joint check is the final full-sum validation) and before
  localAuth; impact adds no term to that sum in this PR, so the
  status lane's check stays the full-sum validator.
  Correction (append-only, 2026-12-04): impact later joined as the
  tenth term, repositories as the eleventh, the findings reader as the
  twelfth, and the package-registry reader as the thirteenth; the
  package-registry lane's check is now the final full-sum validator.
  Correction (append-only, 2026-12-04): the content reader (#400-#406)
  then joined as the fourteenth term; the content lane's check is now
  the final full-sum validator, and the package-registry lane's check
  validates a thirteen-term prefix.

Leaf train (serialized on `api/impact_wave.go`, `api/server.go`,
the boot chain, and this census — never parallel PRs):

- L0: this census (no behavior change, no credential).
- L1+L3+pilot: ONE dark PR, internally sequenced in commits
  (arbiter ruling Q3, superseding the separate L1/L3/L4-pilot
  split): (i) the general `graphread.QueryRunner` — runtime
  write-token scanner, bridged core sentinels, `RunSingle` —
  plus the shared graph boot source and the doc.go boundary
  restatement, guard counts unchanged; (ii) the L3 vehicle dark
  — flag `ESHU_API_IMPACT_COMPUTE`, impact-specific mux builder,
  per-route selector behind the untouched gate, boot step after
  code-flow with the borrowed-or-nil supply DB and graph-only
  readiness — all 13 routes still forwarding; (iii) the #415
  pilot flip (selector entry for blast-radius only,
  `RouteClaim{Credential:"shared-key"}`, dual differential,
  paired bench). A separate dark seam merge was rejected: the
  bridged-sentinel and scanner-corpus proofs only exist through
  a real mux route, #415 needs the vehicle wiring regardless,
  and OFF-byte-identical gives the same runtime rollback either
  way.
- L4: remaining graph-only leaves #421, #418, #424, #427, #422,
  each adding selector entries + corpus; #424 re-censuses the
  shared graph pool under its paired bench before flipping.
- L5 (headed by the former L2): `internal/impactread` — own
  DSN, role, probe, digest-pinned grants, 9th poolbudget term
  (the status reader is already the eighth) as the last
  `SaturatingAdd` in impact boot as last opener —
  then the change-surface quartet #416/#417/#423/#420 as one
  closure (see Grouping), adding the PG content grants. L2's
  decision content is the arbiter ruling: borrow-or-nil now,
  `impactread` at the first PG leaf, never permanent
  supply-riding and never widened `supplyread` grants.
- L6: #426 (PG anchor); closes the trace-exposure-path
  scanner-corpus debt (see Proof).
- L7: dual-pin pair #419+#425 together, last (Entity-pin closure
  + live/ECS grants, widest surface).
- L8: combined live PG+Neo4j lane and live proof (see Proof).

## Grouping: the change-surface quartet is one closure

#416, #417, #423, and #420 share one handler family. #416 uses
resolver + traversal only; #417 adds conditional
`FetchCodeSurface` before the same resolver +
`ChangeSurfaceImpactRows`; #423 reuses `FetchCodeSurface` +
resolve + `ChangeSurfaceImpactRows` verbatim
(pin `prechange.go:298-333`); #420 is pure shaping over the #423
payload (pin `developer_change_plan.go:57,71-99`) and cannot land
without #423. No operation in the quartet adds a store beyond
graph `Run` plus conditional `InvestigateCodeTopic`/
`ListRepoEntitiesByPaths`, so splitting would re-pin the
identical Cypher/PG surface per leaf. Capabilities stay distinct
per route, so the per-route selector still gates each route
individually. (Arbiter Amendment B: one PR, or this closure
justifies the grouping — this section is that justification.)

## P1 empirical settlement

Settled before any wiring, per the supply-chain precedent: a
throwaway probe built `coreserve.NewCoreServeMux` over a
dead-but-non-nil DB (nil DB panics) and a fake `GraphQuery`, and
POSTed a spec-valid body to all 13 routes
(`go test -run TestP1Probe ./api/`, PASS; probe deleted, tree
clean). Verdict: v0.6.2 as pinned mounts and reaches handlers
for all 13 routes standalone — zero panics, zero mux 404s (an
unknown-route control returned the plain-text mux 404). **No new
pin and no core PR are owed for mounting or reachability**; the
owed work is the local `RunSingle` adapter and boot wiring
above. A core PR would only be owed if the project prefers
coreserve to export a canonical Neo4j builder — a policy choice,
not a blocker.

Per-route probe outcomes (fake-graph empty-ok / fake-graph
error) prove store/graph reachability only: #415 200/500,
#416 200/500, #417 503/503 (content leg first, graph-independent),
#418 200/500, #419 500/500, #420 200/500, #421 200/500,
#422 handler-404/500, #423 200/500, #424 200/500, #425 500/500,
#426 500/500, #427 200/500. The empty-ok 500s on #419/#425/#426
are a fake-`RunSingle` artifact (empty map vs core `nil,nil`
no-row); the #416/#427 200s are unresolved-anchor 200s. REQUIRED:
the probe's #423/#420 bodies were graph-target bodies, so their
PG legs were not exercised — L5 re-probes them with the
spec-canonical PG bodies below before claiming parity.

## Valid differential bodies

`api/impact_conformance_test.go` parity bodies are a
forward-to-stub corpus and are NOT spec-valid against the real
handlers; differentials must use handler-valid bodies from
`openapi/paths/impact/`: #415 `{target,target_type:repository}`,
#416 `{target,kind:repository}`, #417 `{repo_id,topic}` (or a
target form), #418 `{provider_repo_id}` (`service_name` alone is
handler-invalid despite the OpenAPI anyOf), #419
`{service_name}`, #420 = #423 body + `developer_intent?`,
#421 `{from,from_type:repository}`, #422 `{source,target}`,
#423 `{repo_id,changed_paths:[...]}` or `{repo_id,changes:[...]}`
or a target/topic form (handler accepts more than the OpenAPI
anyOf — spec/handler drift), #424 `{resource_id}`,
#425 `{service_name}`, #426 `{source_entity_id}` or
`{source,repo_id}` (schema lacks `required[]`; handler requires
one), #427 `{start}`. Differentials copy the suppression parity
shape (`api/supplychain_suppression_parity_test.go`): dest
flag-ON vs the same mux standalone, and dest ON vs OFF-forward
to a core origin running the same mux — byte-equal status,
headers, and body over both Accept shapes, the v1 alias, and
trailing slash, including denial cases.

## Proof

LANDED at this census: per-operation classification for all 13
operations with pinned-handler evidence; the P1 probe verdict;
the #421 scoped-negative; the arbiter carve-out and
`GovernanceAudit` rulings; documented spec/handler drifts
(#418, #423/#420, #426) and the stale spec-absence text (the
OpenAPI port exists at HEAD: `openapi/paths/impact/*.go` carries
all 13 operationIds — `contracts/impact-termination.md:84-86`
and `api/impact_wave.go:18` are superseded by this note).

REQUIRED per leaf before any flag-ON claim: `make ci` green;
`AssertNoCorePath` `RouteClaim{Credential:"shared-key"}` plus
runtime zero-core evidence (transport counter, stub-core
hits==0, DefaultTransport tripwire — patterns in
`api/zerocore_transport_test.go` and
`api/supplychain_suppression_compute_test.go`); the dual
differential above; flag-ON relay preservation for foreign
credential classes and flag-OFF byte-for-byte; paired bench vs
the relay bound (`api/impact_latency_test.go`,
`scripts/measure-w5-latency.sh`); live least-privilege store
proof. Multi-replica safety is by construction while leaves stay
stateless read-queries with `GovernanceAudit` unwired; any leaf
that gains shared state re-opens this census.

The scanner-corpus debt for trace-exposure-path (#426) is
closed at L6 (see the L6 outcome below): the corpus records
the real handler's `buildExposurePathCypher` traversal at
per-leg minimums and the `pgGatedZero` asserted-zero
exception is removed.

DEFER (telemetry signal): no dest-side consumer yet
distinguishes the bridged graph verdicts in dest logs
(`GraphReason`/`GraphStatusCode` — connectivity vs deadline;
slot saturation under the bounded wait surfaces as the impact
504 rate under the existing per-attempt store span); that
signal is required before any flag-ON live claim (L8) and is
deliberately not built in the pilot.

DEFER (live proof): data-plane correctness — real Neo4j rows,
live Postgres content/K8s/ECS loads, byte parity against live
core — is not probed by the P1 settlement. No CI lane today
combines Postgres and Neo4j in one job; L8 adds that lane
(both service containers, fail-on-skip, `ci-complete` membership,
live-proof registration guards extended, DSN-set count 4→5).
Leaves merge dark (flag OFF) and the epic #69 checklist lines
stay unticked until flag-on live shared-key proof exists
(zero core-origin calls plus eshu-api store spans, ADR-0002:61)
and the pool re-census clears 45/33 (the nine-term sum once
impactread's term joined at L5); the exact blocker and
merged-dark state ride each issue as an arbiter `DEFER:` ruling
rather than a completion claim.

## L4 outcome

LANDED (dark, flag `ESHU_API_IMPACT_COMPUTE`, stacked on the
pilot): #421 entity-map, #418 contracts (non-http families
keep the deferred empty 200), #422 explain-dependency-path,
and #427 trace-resource-to-code each take a selector entry in
`impactWaveTerminal` on the pilot's two-branch shape
(`api/impact_compute_l4.go`), with per-route
`RouteClaim{Credential:"shared-key"}` `AssertNoCorePath`,
runtime counter + DefaultTransport tripwire at zero with the
impact store span as local evidence, the dual differential
(ON vs standalone mux, ON vs OFF-forward) byte-equal over the
census valid bodies, handler-invalid bodies, both Accept
shapes, trailing slash, and the v1 alias
(`api/impact_l4_parity_test.go`,
`api/impact_l4_path_parity_test.go`,
`api/impact_l4_zero_test.go`), flag-ON relay preservation for
foreign classes, and flag-OFF byte-identity via the untouched
forward branch. Scoped denial shapes are proven by ON-relay
vs OFF-relay equality (core judges empty-grant and ungranted-
endpoint verdicts in both states); #421 claims no scoped
support, per the scoped-negative above.

LANDED (#424 resource-investigation, L4-followup dark): the
re-census above (lone request peaks at 4 in-flight statements —
the entire 4-slot shared semaphore; concurrency 2 and 4 served
0 under fail-fast admission, every request losing a leg to the
retryable verdict while the relay served from core's own pool)
went to the arbiter, who ruled (c): flip on the existing
shared 4-slot pool by changing `QueryRunner` slot acquisition
from fail-fast to a bounded wait under its own 10 s statement
context — no second pool, raised cap, env name, or fleet term
(the ceiling in `internal/graphread/budget.go` stands
unmeasured against the server, so (a)/(b) were rejected for
moving the collapse threshold, not removing it). This
supersedes the L1 ruling's "shared semaphore is fail-fast,
never queue-and-serialize" and its "overflow → unavailable"
proof item **for `QueryRunner` only**; the delta `Runner`
stays byte-for-byte fail-fast with its `OverflowError` on the
same semaphore, and `doc.go` restates the mixed policy. The
wait-bound proofs (queued leg answers the bridged 504
byte-equal standalone on the pilot and #421;
cancel-during-wait opens zero sessions and drains the fan-out
WaitGroups; a delta statement under impact saturation still
fails fast) ride the admission commit
(`internal/graphread/query_runner_wait_test.go`,
`api/impact_wait_bound_test.go`); the flip commit adds the
selector entry with `RouteClaim{Credential:"shared-key"}`,
runtime zero-core, and the dual differential over shaped
single-candidate rows so the 3-wide sections run, plus the
fuzzy phase (`api/impact_resource_parity_test.go`). The
inverted probe serves every request at concurrency 2, 4, and
8 with peak ≤ 4, peak recorded across selector and sections
(`api/impact_resource_pool_test.go`), and the paired bench
now counts served 200s (`api/impact_resource_bench_test.go`,
docs/internal/w5-latency.md). Fan-out width is now a latency term for
future leaves, never again a graph-pool correctness gate;
each leaf still records its measured peak width. Live latency
of queued selector waves and any pool split/raise stay L8
evidence, and the standing flag-ON DEFERs (credential
consent, sentinel export, and caller-deadline parity for the
impact and repositories lanes, eshu-hq/eshu-api#713) still gate
any live claim. Amended by
the arbiter ruling recorded in
`docs/internal/decisions/secrets-iam-graph-errors.md`: the sentinel export retires the `CoreGraphError`
text bridge at the next coreserve bump made for another reason; it
still gates the impact lane's flag-ON live claim, but gates none
for the findings (secrets/IAM posture-summary) and IaC resources
lanes, whose 503/504/500 status-class tests through the real pinned
handler and `QueryRunner` are the drift guard to run on every pin
bump.

## L5-head: impactread integration

LANDED (dark, flag `ESHU_API_IMPACT_COMPUTE`): `internal/impactread`
is wired at boot (`cmd/eshu-api/impact_reader_boot.go`, mirroring
`internal/supplyread`): its own `ESHU_API_IMPACT_READ_DSN` /
`ESHU_API_IMPACT_READ_MAX_CONNS` (default/min 2), role
`eshu_api_impact_read`, lazy primary-pinned pool, dest-owned
probe, and store-ready reporting into the impact mux as
`CoreServeDeps.DB` + `Instruments`. The borrowed supply handle
of the pilot era is removed (ruling Q2.4): no lane rides
another lane's role. Readiness splits as the pilot comment
foreshadowed — graph-only routes require `graphReady`, PG-legged
routes additionally require `dbReady` (`WithImpactDBReady`,
`api/impact_compute.go`) — and flag ON without a ready reader
answers the local 503 on PG legs, never the relay. The reader
joins the primary line as the ninth and last `SaturatingAdd`
term in impact boot as last opener (45/33 at sibling defaults;
the status lane's joint check becomes the eight-term prefix),
and the boot inserts the impact reader before
`applyImpactCompute`, after the status reader. The grant census
was re-verified at the current pin (coreserve v0.8.2, tag on
eshu-hq/eshu d798d26acc /
eshu/go 96d23482bb2d, superseding the v0.8.1/6c4ebd5 census): all
62 digest-pinned source files are
byte-identical across the bump, so no grant row changed and
only the module-version assertions moved
(`internal/impactread/grants_pin_test.go`).

Grant census of the impact reader role (from
`internal/impactread.Grants`; the live fixture additionally
grants the schema-probe rows, USAGE plus SELECT on
`eshu_schema_migrations`, exactly as the sibling reader lanes):

| Object | Privilege | Columns |
|---|---|---|
| `public` (schema) | `USAGE` | — |
| `public.content_entities` | `SELECT` | `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` |
| `public.content_files` | `SELECT` | `content, language, line_count, relative_path, repo_id` (L7 adds `artifact_type, commit_sha, content_hash` — see L7 outcome) |
| `public.content_substring_index_state` | `SELECT` | `singleton, state` |

The live least-privilege proof sits in
`cmd/eshu-api/impact_reader_live_test.go` (`ESHU_TEST_PG_DSN`-gated,
fail-on-skip): a role holding only `Grants` probes compatible
and reads the granted columns, while ungranted columns and
every write are `42501`. It registers in the existing
`live-postgres` lane (a `TestImpact…Live` name in `cmd/eshu-api`
is selected by that lane's `-run 'Live'` census and excluded
from no sibling), so no new CI job is added here; the L8
combined lane still owes the live PG+Neo4j serve proof.

## L5 outcome

LANDED (dark, flag `ESHU_API_IMPACT_COMPUTE`, stacked on L4,
in the Grouping order — #416, #417, #423, then #420, which
cannot precede #423): the change-surface quartet flips to
the local lane (`api/impact_compute_l5.go`), each on the
pilot's two-branch shape. #416 change-surface is graph-only
(graphReady); #417 investigate, #423 pre-change, and #420
developer-change-plan are PG-legged and additionally require
dbReady over the impact reader (L5-head above). Per route:
selector entry, `RouteClaim{Credential:"shared-key"}`
`AssertNoCorePath`, runtime counter + DefaultTransport
tripwire at zero with the impact store span as local
evidence (graph-target bodies), the dual differential (ON
vs standalone mux, ON vs OFF-forward) byte-equal over the
census valid bodies, handler-invalid bodies, both Accept
shapes, trailing slash, and the v1 alias over an empty fake
graph and a dead DB (`api/impact_l5_parity_test.go`,
`api/impact_l5_zero_test.go`), flag-ON relay preservation
for foreign classes, scoped verdicts by ON-relay vs OFF-relay
equality, the dbReady gate (PG routes answer the
not-configured 503 before the library while the reader is
unready; #416 serves without it), and paired dest-side
benches per route (`api/impact_quartet_bench_test.go`,
docs/internal/w5-latency.md: local below the relay bound on every
route).

REQUIRED re-probe closed hermetically (the P1 gap at
"P1 empirical settlement"): the spec-canonical PG bodies —
`{repo_id,topic}` and `{repo_id,changed_paths}` for #417,
`{repo_id,changed_paths}`, `{repo_id,changes}`, refs and
topic forms for #423, and the same plus `developer_intent`
for #420 — are now exercised differentially. Over the dead
DB the content leg fails first on every hybrid route and
the handlers answer their fixed 503 mapping locally,
byte-equal to the standalone mux and the OFF forward with
zero core contact; graph legs are proven shaped over the
empty fake graph. The scanner corpus is unchanged and
stays honest: the quartet's graph statements already record
through the graph-target probes at their per-leg minimums,
and the PG-first probes still record zero (content legs are
SQL, not Cypher; graph statements after content legs need
content success, which the dead DB never grants), so no
minimum moved.

DEFER (live-PG data parity, L8): shaped content rows are
not available hermetically beyond the dead DB, so byte
parity over real content rows — topic rankings,
changed-path entity surfaces, and the graph legs that
follow content success — remains the combined live
PG+Neo4j lane's proof (L8), with the bridged-verdict
telemetry signal. Leaves stay merged dark; epic ticks still
wait on flag-on live shared-key proof and the pool
re-census clearing 45/33.

## L6 outcome

LANDED (dark, flag `ESHU_API_IMPACT_COMPUTE`, stacked on
L5): #426 trace-exposure-path flips to the local lane
(`api/impact_compute_l6.go`) on the pilot's two-branch
shape, behind the dbReady gate — its PG content anchor
(`GetEntityContent`, or the exact-name resolve over
`content_entities`) resolves before any graph read, and its
columns were already in the impact reader's grant census,
so no grant row changed. Per the Proof requirements:
selector entry, `RouteClaim{Credential:"shared-key"}`
`AssertNoCorePath`, runtime counter + DefaultTransport
tripwire at zero with the impact store span as local
evidence, the dual differential (ON vs standalone mux, ON
vs OFF-forward) byte-equal over both census valid bodies
(`{source_entity_id}` and `{source,repo_id}`),
handler-invalid bodies, both Accept shapes, trailing slash,
and the v1 alias over the empty fake graph and the dead DB,
flag-ON relay preservation for foreign classes, scoped
verdicts (including a source outside the grant rendering
exactly like a missing one) by ON-relay vs OFF-relay
equality for both body forms, the dbReady gate, and paired
dest-side benches (`api/impact_exposure_bench_test.go`,
docs/internal/w5-latency.md: local below the relay bound on both
body forms).

Scanner-corpus debt CLOSED (the REQUIRED marker at Proof):
the corpus harness carries no injectable ContentStore — the
mux builds its content reader over `CoreServeDeps.DB` only
— so the anchor is shaped hermetically at the
database/sql driver seam (`api/impact_corpus_fake_db_test.go`):
a fake content DB answers the pinned `content_entities`
point read and exact-name search with one classified
handler row (`dead_code_root_kinds` naming an HTTP-handler
token), the real handler resolves, classifies, and renders
`buildExposurePathCypher` into the recording graph. The
route flips from the `pgGatedZero` asserted zero to per-leg
minimums (the traversal leg on both body forms plus a
`max_depth` depth-rendered variant): 3 recorded statements
for the route, corpus total 118 → 121, all zero-finding
under the production scanner. The same fake DB carries the
classified anchor-resolved differential and the runtime
zero-core span evidence
(`api/impact_l6_parity_test.go`, `api/impact_l6_zero_test.go`),
so content success past the anchor is proven hermetically
for this route; no pin Cypher is hand-copied anywhere.

DEFER (live-PG data parity, L8): byte parity over real
content rows — the classified-source ranking and any
materialized code-to-cloud sink paths — remains the
combined live PG+Neo4j lane's proof (L8), with the
bridged-verdict telemetry signal. The leaf stays merged
dark; the epic tick still waits on flag-on live shared-key
## L7 outcome

LANDED (dark, flag `ESHU_API_IMPACT_COMPUTE`, stacked on
L5): the dual-pin pair flips together, last
(`api/impact_compute_l7.go`), each on the pilot's
two-branch shape behind both gates — graphReady and
dbReady, since both routes are hybrid. #425
trace-deployment-chain additionally reads the live
pod-template and ECS stores; #419
deployment-config-influence has no live/ECS leg; both ride
the same `DeploymentTraceContext` backend (pin
`family_impact_trace_deployment.go`: workload selector, then
entity workload context, then service enrichment at
operation `deployment_trace`).

Entity/TraceContext closure (the REQUIRED above, settled
first, before either flip): the exact ContentStore subset
the TraceContext backend and its enrichment legs read at
this pin, each traced to its SQL (full method-by-method
record in `internal/impactread/grants.go`; 62 digest-pinned
sources in `grants_pin_test.go`). Beyond the impact legs
already granted at L5 (the wide-ten entity reads), the
closure is: `ResolveRepository` (scope catalog),
the `RepositoryReadModelSummary` facet (scope/workload-name/
platform reads plus a relationship dependency count),
`ListRepoEntitiesByTypes`, `ListFrameworkRoutes` (fact
payload), the file legs `ListRepoFiles`, `GetFileContent`,
`GetFileContents`, `NonBlankRepoFilePaths` (one shared
statement set — the `commit_sha`/`content_hash`/
`artifact_type` columns the L5 census left fail-closed are
actually read and are now granted), the consumer search
(`SearchFileReferenceAnyRepo` facet over
`content_file_references` plus the substring fallback, only
when consumers are included), sequential `ListRepoEntities`
provisioning chains, and the `RepositoryDeploymentEvidence`
facet fast path — whose CTE selects `r.*` from
`resolved_relationships`, so that one table is granted all
twelve of its migration-010 columns and no other table is
widened by it. Checked and excluded at the pin:
`ServiceStoryTargetSupportEvidence` and
`DocumentationFindings` are gated to operation
`service_story` and never run under `deployment_trace`;
`ListCICDRunCorrelations` is not called by the artifact
loader chain; the remaining Entity-pin reads belong to
entity routes this lane does not serve. Secondary Neo4j
reads are `Run`/`RunSingle` only (selector, workload
lookup, DEFINES resolve, topology, dependencies,
provisioning candidates, cloud and ingress legs), already
the lane's graph surface. The L5-recorded fact rows were
re-verified byte for byte at this pin and are granted
unchanged. Grant census of the role at L7 (from
`internal/impactread.Grants`; the L5-head table above gains
the marked columns and these rows):

| Object | Privilege | Columns |
|---|---|---|
| `public.content_file_references` | `SELECT` | `reference_kind, reference_value, relative_path, repo_id` |
| `public.fact_records` | `SELECT` | `fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id` |
| `public.ingestion_scopes` | `SELECT` | `active_generation_id, payload, scope_id, scope_kind, source_key` |
| `public.relationship_generations` | `SELECT` | `generation_id, scope, status` |
| `public.resolved_relationships` | `SELECT` | all twelve (the `r.*` CTE): `confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id` |
| `public.scope_generations` | `SELECT` | `generation_id, scope_id, status` |

The boot probe judges the widened manifest unchanged (it
flattens `Grants`; its payload jsonb shape check now also
covers `fact_records.payload` and `ingestion_scopes.payload`).
The live least-privilege proof
(`cmd/eshu-api/impact_reader_live_test.go`) extends to the
new rows in the existing `live-postgres` lane: granted
columns (including the `r.*` expansion) read, ungranted
columns and every write are `42501`.

Per route: selector entry, `RouteClaim{Credential:"shared-key"}`
`AssertNoCorePath`, runtime counter + DefaultTransport
tripwire at zero with the impact store span as local
evidence, the dual differential (ON vs standalone mux, ON
vs OFF-forward) byte-equal over the census valid bodies,
the #425 selection surface (`evidence_detail`, `sections`,
`direct_only`, `include_related_module_usage`, `max_depth`)
and the #419 selector surface (`workload_id`, `environment`,
`limit`), handler-invalid bodies, both Accept shapes,
trailing slash, and the v1 alias over an empty fake graph
and a dead DB (`api/impact_l7_parity_test.go`,
`api/impact_l7_zero_test.go`), flag-ON relay preservation
for foreign classes (scoped cross-repo withholding shapes
stay core-judged on that relay, proven by ON-relay vs
OFF-relay equality), the dbReady gate on both routes, and
paired dest-side benches (`api/impact_l7_bench_test.go`,
docs/internal/w5-latency.md: local below the relay bound on both).
The scanner corpus now shapes the workload-selector and
workload-context legs, so both routes record their
deployment statements to the first PG facet boundary at
per-leg minimums (8 statements on the resolved probe, was
2; `api/impact_corpus_test.go` `workloadContextLegs`).

Consumer-search fan-out census (arbiter-424 ruling note 6):
the pin's consumer search fans out one goroutine per search
with no semaphore — one service-name search plus at most
`IndirectEvidenceHostnameLimit` (4) hostname searches, so
concurrent width ≤ 5 statements per request (total statements
reach ~10-15 through sequential EXISTS/JOIN/fallback per search) — against the impactread
pool (2 connections by default and at minimum). Measured
(`api/impact_trace_pgfanout_test.go`, stub driver at 10 ms
per statement, pool 2): a lone 5-wide request peaks at
exactly 2 in flight and completes in 3 waves (~30 ms);
2 and 4 concurrent requests all serve (~51 ms, ~101 ms)
with zero refusals. Verdict: not the #424 collapse class —
`database/sql` waits bounded by the request context where
the graph slots semaphore refuses fail-fast, so the cost is
a latency multiplier (paired bench: ~3.7 ms/op at pool 2 vs
~1.4 ms/op at pool 5 on 1 ms statements), never a lost leg.
Neither flip is stopped by the fan-out; raising
`ESHU_API_IMPACT_READ_MAX_CONNS` toward the fan-out width
is an operator latency lever, still owed to the 45/33 pool
re-census before any live enablement (pool-budget gate cleared for
`ops-qa` by the 2026-12-05 re-census in `internal/poolbudget/primary.go`:
share 124 per replica; `ops-prod` remains uncensused).

DEFER (live data parity, L8): shaped deployment rows are
not available hermetically beyond the dead DB, so byte
parity over real workload-context, live/ECS, and
enrichment data — and the graph legs behind the PG facets
— remains the combined live PG+Neo4j lane's proof, with
the bridged-verdict telemetry signal. With L7 landed, the
only routes still forwarding behind the flag are #424
(held on the graph-pool decision, L4 outcome) and #426
(L6, not yet landed on this stack). Leaves stay merged
dark; epic ticks still wait on flag-on live shared-key
proof and the pool re-census clearing 45/33.

## L8 outcome (local combined proof + dual-store lane)

LANDED (dark; no production-code behavior change):
`TestImpactCombinedLive`
(`cmd/eshu-api/impact_live_test.go`, seed helpers in
`cmd/eshu-api/impact_live_seed_test.go`) boots the real
`build()` flag-ON (`ESHU_API_IMPACT_COMPUTE`, shared key as
the enforcement source, `ESHU_API_GRAPH_READ_*` +
`ESHU_GRAPH_BACKEND=neo4j`, `ESHU_API_IMPACT_READ_DSN` as a
role holding only `impactread.Grants()` plus the schema-probe
rows) over a disposable PostgreSQL (corebootstrap schema at
the pin, seeded `content_entities`/`content_files` rows) and
a disposable Neo4j (seeded Repository DEPENDS_ON chain,
Workload, Endpoint, CloudResource, File/Function, SqlTable),
with a counting core origin. It asserts graph+db readiness in
the boot log, then per route a 200 carrying seeded markers
with core hits still 0, and a flag-OFF control boot that
forwards (hits > 0, the stub's relayed body). The test reads
both live envs inside the Test function and skips cleanly
when either is absent.

Verifier-run (this machine, disposable `postgres:18-alpine`
on 127.0.0.1:55432 — not 5432, taken on this host — and the
pinned Community Neo4j image on bolt://localhost:7687;
containers left running for the coordinator):

```
ESHU_TEST_PG_DSN='postgres://postgres:liveproof@localhost:55432/postgres?sslmode=disable' \
ESHU_TEST_NEO4J_URI=bolt://localhost:7687 ESHU_TEST_NEO4J_USERNAME=neo4j \
ESHU_TEST_NEO4J_PASSWORD=liveproof CGO_CFLAGS=-std=gnu17 \
go test -race -count=1 -run '^TestImpactCombinedLive$' -timeout 5m -v ./cmd/eshu-api/
--- PASS: TestImpactCombinedLive (3.08s)
```

Controls the same day: `TestImpactReaderLive` PASS (5.22s,
PG only) and `TestLiveGraphReadProof` PASS (graphread,
Neo4j only), each under `-race` with only its own env.

Route outcomes (flag ON, shared-key, hits 0 throughout):
blast-radius 200 with both dependent repos at hops 1/2;
entity-map 200, relationship_count 1 (the workload's
DEPLOYS_FROM — Repository anchors take no DEPENDS_ON family);
explain-dependency-path 200, depth-2 DEPENDS_ON hops through
the middle repo; change-surface 200, count 8 impacted;
trace-resource-to-code 200, count 8 paths to the seeded
repository; contracts 200 with the seeded endpoint path;
resource-investigation 200 resolved, path_count 11
(workload_count 0: no workload-usage sections seeded);
change-surface/investigate 200 with the seeded file/entity
evidence (PG topic leg); pre-change 200 with seeded entity
handles (changed-paths PG leg); developer-change-plan 200
with the seeded changed file in affected entities (the
entity `name` renders empty in that shaping — recorded, not
asserted); trace-exposure-path 200, paths_found 1 to the
seeded SqlTable sink; deployment-config-influence 200 with
the seeded workload subject and influencing repository, all
config-artifact sections empty; trace-deployment-chain 200
with the seeded endpoint in api_surface and the DEPENDS_ON
deployment evidence.

CI registration: as written the proof violated exactly one
hermetic guard — `TestLiveNeo4jRegistersEveryProof` (no lane
selecting a `cmd/eshu-api` Neo4j proof; the PG guard assigned
it to `live-postgres`, which carries no graph and would have
failed on its skip). Rather than record-and-defer, this leaf
adds the lane the DEFER above owed: job `live-impact`
(dual-store like `live-postgres-status`, run-test gate,
fail-on-skip, `ci-complete` need), `live-postgres` excludes
the proof by name, both registration guards extended, DSN-set
count 5→6, URI-set count 2→3, shape + fail-on-skip guards in
`ci_live_impact_test.go`, classifier lane sets and the
postgres image census extended (eighteen lanes). No guard was
weakened: every extended list still requires exactly-one-lane
selection.

DEFER (still owed before any deployed flag-ON claim): this
is a disposable-store proof, not deployed-env evidence. The
dual-pin pair's deep sections stay unseeded — no
TraceContext-shaped PG rows (scope catalog payloads,
framework routes, file legs beyond one file), no K8s-select
candidates, no live pod-template or ECS fact rows
(`ecs_service_identity_missing` in the chain answer) — so
byte parity over real workload-context/live/ECS data,
parity against a live core origin, the bridged-verdict
telemetry signal, and the 45/33 pool re-census remain open.
Leaves stay merged dark; epic ticks wait on those, not on
this section.

## Re-census at coreserve v0.9.14 (parent 5bbb7e7a89bd)

`go/coreserve v0.9.14` (tag `9cca049a9c6d`, parent `5bbb7e7a89bd`, 498
migrations; mirrored by `eshu-hq/eshu#12426`) attaches core's
`live_kubernetes` section to `POST /api/v0/impact/resource-investigation`
(`investigate_resource`) and `POST /api/v0/impact/trace-resource-to-code`
(`trace_resource_to_code`) (`#12427`/`#12428`). Core reads it through
`kubernetes.LiveEnricher.ForGraphTarget`
(`impact/resource_investigation.go` `attachLiveKubernetes`): the graph
binder resolves the object keys, then the keyed lookup
(`kubernetes/resources_sql.go` `BuildLookupLiveObjectsQuery`) projects the
20 live-object columns and filters on `cluster_id`, `object_id`, and
`scope_id`, all inside those 20.

The DevSecOps security reads that also landed at this pin ride
`ESHU_API_SUPPLY_CHAIN_COMPUTE` (`eshu-hq/eshu-api#841`), so their stores
are censused in `internal/supplyread`, not here. The impact lane gains only:

```sql
GRANT SELECT (api_version, argocd_app, cluster_id, desired_replicas, hostnames,
  image_refs, kind, labels, lb_hostnames, name, namespace, node_name, object_id,
  observed_at, owning_repo_id, pod_phase, ready_replicas, scope_id,
  service_account, workload_id)
  ON TABLE public.kubernetes_live_objects_current TO eshu_api_impact_read;
```

A role without the row probes incompatible, so the lane drops to its
graph-only routes and no live section is attached. Grant before deploy.
`TestImpactCombinedLive/v0914_live_kubernetes_enrichment` (`cmd/eshu-api`) runs both
impact answers over a role holding only `impactread.Grants()` and asserts
`attached`; see `docs/internal/decisions/kubernetes-census.md`.
