# IaC read census (epic #69, P0)

P0 record for six IaC operations of eshu-hq/eshu-api#69, taken against
`origin/main` b8b089e. At that point all six forward to the core
origin (`iacWriteThrough`, `api/iac.go`). This record changes no code.

Pins (`go.mod`): `coreserve` v0.8.0, `apilib` v0.5.0, upstream module
`github.com/eshu-hq/eshu/go` `v0.0.0-20261202222436-ee2db95fe2ec`.
Re-verified at `coreserve` v0.8.1 (parent `6c4ebd579a0a`): the sources
digest-pinned in `internal/findingsread/grants_iac_pin_test.go` are
byte-identical, so only its version constants move.
Re-census at `coreserve` v0.8.2 (tag on eshu-hq/eshu d798d26acc), parent `96d23482bb2d`:
three pinned sources moved and one file was added, none of them SQL.
`doc.go` changed a comment only. `handler.go` bounds `POST
/api/v0/iac/dead` (eshu-hq/eshu#12048): a body over 1 MiB or more than
10 repository selectors answers 400, and a content fallback past
128 MiB answers 422. The new `dead_bounds.go` holds those bounds and
the moved `loadIaCDeadFiles`, which calls the same `ListRepoFiles` and
`GetFileContent`. The dead route still forwards, so these bounds are
core's until #410 lands. `import_plan.go` changes
`terraformImportScopeParts`: an `aws:<account>:<region>` scope with an
optional non-empty fourth part yields an import scope; five or more
parts, or an empty account or region, yield none. That route is served
locally under `ESHU_API_IAC_COMPUTE`, and core at the same parent
answers the same way. No table or column is read that was not read
before, so `grants_iac.go` is unchanged; `dead_bounds.go` joins the
digest pins (48 files).
Upstream paths below are relative to that module's `internal/`.

| Issue | Operation | Short name |
|---|---|---|
| #230 | `GET /api/v0/iac/resources` | resources |
| #410 | `POST /api/v0/iac/dead` | dead |
| #411 | `POST /api/v0/iac/management-status` | status |
| #412 | `POST /api/v0/iac/management-status/explain` | explain |
| #413 | `POST /api/v0/iac/terraform-import-plan/candidates` | tfplan |
| #414 | `POST /api/v0/iac/unmanaged-resources` | unmanaged |

Anything marked UNVERIFIED was not proven from code or from the probe.

## Arbiter ruling (binding)

- Vehicle: `coreserve.NewCoreServeMux` at the pinned v0.8.0, with a
  per-route selector, one case per route.
- One mux shared with the documentation and secrets-iam families.
- No upstream PR. `GovernanceAudit` is nil. `Getenv` is filtered to
  named keys.
- One shared reader, `internal/findingsread` (not built yet): DSN
  `ESHU_API_FINDINGS_READ_DSN`, `ESHU_API_FINDINGS_READ_MAX_CONNS`
  (default 2), one SELECT-only column-grant role, one `poolbudget`
  term, pinned to the primary. IaC grants live in `grants_iac.go`
  with a digest pin.
- Graph: the existing `graphread` source and `QueryRunner`. Only
  resources uses it. It answers a local 503 while the graph is not
  ready. Its Cypher joins the write-token scanner corpus.
- Flags, default off: `ESHU_API_IAC_COMPUTE` (the five routes other
  than dead) and `ESHU_API_IAC_DEAD_COMPUTE` (dead only).
- Credentials: flag on keeps today's 401 for everything but the shared
  key. No new relay.
- Dead migrates last, behind its own flag and the pre-declared gate
  below. A failed gate defers only that leaf. The blocker is then an
  upstream bound in eshu-hq/eshu. No destination-side concurrency cap
  or queue.
- Wiring needs no `api/router.go` edit. The six routes are not D4 wave
  entries, so `d4FamilyTerminal` never sees them: they register inside
  `RequireAuth` on `iacWriteThrough` (`api/iac.go`), which hands a
  request to the IaC selector (`api/findings_iac.go`) by the pattern the
  router matched. The boot wiring is the findings boot
  (`cmd/eshu-api/findings_boot.go`), so the lane is not blocked on PR
  #699.

## Read or mutation

All six are reads. None is a P6 mutation.

- Every SQL statement on the six paths is a `SELECT` or
  `WITH ... SELECT`. The probe recorded every statement it saw and
  found no other kind.
- The only Cypher is one `MATCH ... RETURN` (resources). The
  production scanner `graphread.WriteFindings` returns no findings for
  it, for all three labels.
- No handler appends audit rows or writes through the content store.
- The five POSTs use POST to carry a body. Dead and tfplan only
  compute findings and HCL text. Nothing runs Terraform or touches a
  cloud account (`query/iac/import_plan.go`).

## Handlers, store class, pin methods

Handlers are in `query/iac/`. `BuildCoreRouter`
(`query/serve_router.go`) wires `IaC` with `Content`, `Reachability`,
`Management`, `Inventory` and `Graph`.

| Route | Handler | Store class | Pin methods |
|---|---|---|---|
| resources | `listResources` | PG + graph | `SearchActive`, `Summary` (only with `include_facets=true`), `GraphQuery.Run` |
| unmanaged | `handleUnmanagedCloudResources` | PG | `CountUnmanagedCloudResources`, `ListUnmanagedCloudResources` |
| status | `handleIaCManagementStatus` | PG | same two |
| explain | `handleIaCManagementExplanation` | PG | same two |
| tfplan | `handleTerraformImportPlanCandidates` | PG | same two |
| dead | `handleDeadIaC` | PG + content | `CountLatestCleanupFindings`, `ListLatestCleanupFindings`, `HasLatestRows`, `MatchRepositories`, `ListRepoFiles`, `GetFileContent`, `ListRepositories` |

These match the three pins in `contracts/iac-read-admission.md`
(`IaCReadAdmission`, `IaCInventorySearchAdmission`,
`IaCDeadContentAdmission`).

## SQL bodies: tables and columns

Every column referenced anywhere in a statement (select list, join,
filter, order, expression) is listed.

| Statement (source) | Route | Table: columns |
|---|---|---|
| `readModelReadySQL` (`storage/postgres/infra/inventory/fence.go`) | resources | `infra_resource_entity_backfill_markers`: marker_name. `infra_resource_entity_dirty_repos`: no named column (`SELECT 1`) |
| `iacSearchSQL` (`.../infra/inventory/list.go`) | resources, read model ready | `infra_resource_entities`: entity_id, entity_name, generation_id, label, relative_path, resource_type, data_type, provider, repo_id |
| `iacSummarySQL` (same file) | resources facets, ready | `infra_resource_entities`: entity_id, entity_name, label, repo_id, resource_type, data_type, provider |
| `inventorySearchSQL`, `inventorySummarySQL` over `currentInventoryCTE` (`query/iac/inventory_postgres.go`) | resources, not ready | `scope_generations`: scope_id, generation_id, status, ingested_at. `fact_records`: scope_id, generation_id, fact_kind, is_tombstone, payload, fact_id |
| `buildAWSCloudRuntimeDriftFindingQuery`, count and list (`storage/postgres/aws_cloud_runtime_drift_findings.go`) | unmanaged, status, explain, tfplan | `fact_records`: fact_id, scope_id, generation_id, source_system, observed_at, payload, fact_kind, is_tombstone. `ingestion_scopes`: scope_id, active_generation_id |
| count, list, has-rows builders (`storage/postgres/iac/reachability.go`) | dead | `iac_reachability_rows`: scope_id, generation_id, repo_id, family, artifact_path, artifact_name, reachability, finding, confidence, evidence, limitations, observed_at, updated_at. `scope_generations`: scope_id, generation_id, status |
| `ListStatement`, `GetFileStatement` (`content/artifacts/statements.go`) | dead fallback | `content_files`: repo_id, relative_path, commit_sha, content, content_hash, line_count, language, artifact_type |
| `ListRepositories`, `MatchRepositories` (`query/content_reader_repository_catalog.go`) | dead | `ingestion_scopes`: payload, scope_id, scope_kind |

### `grants_iac.go` union (SELECT only)

| Table | Columns |
|---|---|
| `fact_records` | fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system |
| `ingestion_scopes` | active_generation_id, payload, scope_id, scope_kind |
| `scope_generations` | generation_id, ingested_at, scope_id, status |
| `iac_reachability_rows` | artifact_name, artifact_path, confidence, evidence, family, finding, generation_id, limitations, observed_at, reachability, repo_id, scope_id, updated_at |
| `content_files` | artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id |
| `infra_resource_entities` | data_type, entity_id, entity_name, generation_id, label, provider, relative_path, repo_id, resource_type |
| `infra_resource_entity_backfill_markers` | marker_name |
| `infra_resource_entity_dirty_repos` | repo_id |

- `infra_resource_entity_dirty_repos` needs a grant on at least one
  column because the statement reads no named column. UNVERIFIED on a
  live server; the grant leaf's privilege test must prove it.
- SQL functions needing an EXECUTE grant: none. The statements call
  only `pg_catalog` built-ins (`count`, `row_number`, `strpos`,
  `lower`, `split_part`, `substr`) plus `coalesce` and JSON operators.
- No migration enables row-level security.
- `dead` columns can be granted with the dead leaf. Until then the
  role does not need `content_files` or `iac_reachability_rows`.
- If the shared reader copies the sibling readers' schema probe, it
  also needs `eshu_schema_migrations` (probe rows only). That is a
  `findingsread` decision.
- A permission error is not the "not installed" case. `ReadModelReady`
  swallows only undefined-table (42P01), so a missing marker grant
  makes resources answer 500.

## Cypher (resources only)

Rendered by `buildIaCResourceQuery`; captured by the probe:

```cypher
MATCH (n:TerraformResource) WHERE n.uid IN $candidate_ids RETURN coalesce(n.id, '') AS id, coalesce(n.name, '') AS name, coalesce(n.resource_name, '') AS resource_name, coalesce(n.resource_type, n.data_type, '') AS type, coalesce(n.provider, '') AS provider, coalesce(n.resource_service, '') AS resource_service, coalesce(n.resource_category, '') AS resource_category, coalesce(n.repo_id, '') AS repo_id, coalesce(n.relative_path, '') AS relative_path, coalesce(n.line_number, 0) AS line_number, coalesce(n.generation_id, '') AS generation_id ORDER BY n.name, n.id LIMIT $limit
```

- The label is one of `TerraformResource`, `TerraformModule`,
  `TerraformDataSource` (closed map, never raw input).
- Params: `candidate_ids` (the Postgres page), `limit` (limit + 1).
- No graph call happens when Postgres returns no candidates.
- All three renderings join the scanner corpus in the resources leaf.

## Authentication matrix

All six register inside `RequireAuth` (`api/router.go:63-70`,
`api/auth.go`).

| Caller | Flag off (today) | Flag on |
|---|---|---|
| Valid shared key | forward to core | local compute |
| No credential, wrong bearer, empty configured key | 401 | 401 |
| Scoped token, OIDC bearer, browser session | 401 | 401 |

- Zero-core claim: `RouteClaim{Credential: "shared-key"}`. There is no
  foreign-credential relay lane on these routes.
- The library mux must be built with the same `APIKey` and
  `AuthEnforcementConfigured: true`. The probe saw it answer 401 to a
  headerless call.
- The shared key maps to all scopes. The scoped-grant branches
  (`bindIaCManagementFilterAccess`, the empty-grant page, the scoped
  inventory CTE) are unreachable on this lane.
- Proposal: no scoped-token chain is needed for these routes, because
  the destination refuses every other credential first. The shared mux
  decision for the other two families may differ.

## Environment keys

No IaC handler reads the environment.

`NewCoreServeMux` asked `Getenv` for these 16 keys in the probe (all
empty, construction succeeded). None changes an IaC route:

- `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED`
- `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED`
- `ESHU_INFRA_SEARCH_KEY_READ`
- `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`
- `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER`
- `ESHU_SOURCE_BACKPRESSURE_DEPTH_FLOOR`
- `ESHU_SOURCE_BACKPRESSURE_ENGAGE_AGE`
- `ESHU_SOURCE_BACKPRESSURE_GRANT_DELAY`
- `ESHU_SOURCE_BACKPRESSURE_MAX_ENGAGEMENT`
- `ESHU_SOURCE_BACKPRESSURE_RELEASE_AGE`
- `ESHU_SOURCE_BACKPRESSURE_SIGNAL_CACHE_TTL`
- `ESHU_SSM_HOST_MAX_CAPTURE_AGE`
- `ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW`
- `ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE`
- `ESHU_STATUS_SUMMARY_READ_ENABLED`
- `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`

`ESHU_SEMANTIC_SEARCH_PROVIDER_PROFILE_ID` and
`ESHU_SEMANTIC_EXTRACTION_POLICY_JSON` are read only when provider
profiles are set (`searchembedruntime/config.go`). IaC therefore adds
no key to the filtered `Getenv`.

The destination boot reads: the two IaC flags,
`ESHU_API_FINDINGS_READ_DSN`, `ESHU_API_FINDINGS_READ_MAX_CONNS`, the
existing `ESHU_API_GRAPH_READ_{URI,USERNAME,PASSWORD,DATABASE,MAX_CONNS}`,
the existing shared-key setting, and `ESHU_GOVERNANCE_*` if governance
is derived from the unfiltered environment as the impact boot does.

Deployment values must be explicit: `Profile: "production"`,
`GraphBackend: "neo4j"`.

## P1 probe (v0.8.0)

Method: a temporary `api/` test, `TestP1ProbeIaC`, built
`coreserve.NewCoreServeMux` with a fake `GraphQuery` and called all
six routes with the shared key. It was run with a dead non-nil
`*sql.DB`, a nil DB, and a recording `database/sql` driver. The probe
files were deleted afterwards; the tree was clean.

| Route | Dead DB | Nil DB | Recording driver, empty |
|---|---|---|---|
| resources | 500 `IaC resource inventory search failed` | 500 same | 200 |
| dead | 500 `count dead-IaC findings failed` | **panic** (nil pointer) | 200 |
| status | 500 `IaC management status read failed` | **panic** | 200 |
| explain | 500 `IaC management explanation read failed` | **panic** | 200 |
| tfplan | 500 `count Terraform import-plan findings failed` | **panic** | 200 |
| unmanaged | 500 `count unmanaged cloud resources failed` | **panic** | 200 |

- Zero mux 404s for the six exact paths.
- Trailing-slash spellings (`/resources/`, `/dead/` tried) answer
  `404 page not found` from the library. Core shares this router, so
  this is parity. The differential suite must pin it.
- A nil DB does **not** fail closed on five routes, despite the
  `CoreServeDeps` comment. The seam must answer a local 503 before the
  library whenever the findings reader is not ready. This gate is
  mandatory, not cosmetic.

## Differential request set

Observed through the probe unless marked.

| Case | Request | Expected |
|---|---|---|
| success | each route with a seeded row | 200 |
| empty | each route, stores return no rows | 200 |
| dead, materialized | rows present | 200, `analysis_status: materialized_reachability` |
| dead, fallback | no materialized rows | 200, `derived_candidate_analysis` |
| resources facets | `include_facets=true`, read model ready and not ready | 200 |
| 400 | resources `kind=x`; `limit=201` | 400 |
| 400 | dead `{}`; truncated JSON; unknown selector | 400 |
| 400 | status, explain without `arn`/`resource_id` | 400 |
| 400 | tfplan non-ARN `resource_id` | 400 |
| 400 | unmanaged `{}`; bad `finding_kinds`; bad `region` | 400 |
| 400 | non-12-digit `account_id` (from code, not probed) | 400 |
| 401 | no credential | 401 |
| 404 | trailing slash | 404 |
| 500 | resources: Postgres candidates but the graph disagrees | 500 `current inventory and graph projection disagree` |
| 501 | each route, profile `local_lightweight` | 501 |
| 503 | local: graph not ready, reader not ready, library missing | seam 503 (new, not probed) |
| 503 / 504 | reader fence or graph outage (503), graph deadline (504) | not probed |
| 500 | PostgreSQL leg deadline, including budget expiry | the library's fixed 500; not probed |

The pinned `production` profile supports every IaC capability, so a
deployed lane cannot produce 501. The 501 cases are differential
fixtures only.

## Error shapes

- Library errors: `{"error": "<status text>", "detail": "<message>"}`.
  Callers sending `Accept: application/eshu.envelope+json` get the
  envelope on contract errors.
- Library 401 and destination 401: `error_code`, `message`,
  `correlation_id`.
- Destination 503: the shared local shape with `details.reason`
  (`writeError`).
- Store text never reaches the client. A client cancel records 499.
  A reader fence or graph outage maps to 503 with `Retry-After`; a
  graph deadline (the runner's own statement budget or a server-side
  timeout) maps to 504 (`writeIaCReadFailure`). A caller deadline that
  expires inside the graph leg, including the seam's request budget,
  answers the fixed 500 "IaC resource graph read failed", as core
  does. A PostgreSQL deadline, including the seam's request budget,
  answers the fixed 500; the seam writes its own 503 only when the
  library wrote nothing. Expiry during the ignored `ListRepositories` call or
  during `Analyze` can still answer 200.
- Dead selector errors, including an ambiguous selector, are 400.
- The graph errors resources sees come from `graphread.CoreGraphError`,
  which matches core's sentinels by text.
- Arbiter ruling (resources live claim): this `CoreGraphError` text
  bridge is accepted for `GET /api/v0/iac/resources`. Three tests run
  through the real pinned handler and a real `graphread.QueryRunner`
  and are its drift guard on every coreserve or parent pin bump
  (`api/iac_compute_graph_status_test.go`): graph unavailable answers
  503 with `Retry-After`, graph deadline answers 504, and an
  unclassified failure answers the fixed 500. Changing the bridge text
  turns the first two into the 500, so a moved sentinel fails there.
- Budget expiry inside the graph leg: possible. The PostgreSQL legs
  finish first, then the 30 s seam budget can run out during the
  hydration statement. The findings runner is derived by
  `graphread.QueryRunner.ForFindingsLane`, which applies core's
  caller-deadline policy (`docs/decisions/secrets-iam-graph-errors.md`,
  "Deadlines inside the graph leg"): the expired plain caller deadline
  passes through as the raw `context.DeadlineExceeded`, which core's
  handler maps to no status, so the answer is the fixed 500 "IaC
  resource graph read failed", as core answers it. 504 stays only the
  runner's own statement budget or a server-side timeout. The seam's
  503 does not apply because the library wrote. The boot and the test
  fakes derive the runner through the same method, so a fake cannot
  drop the policy. Proven by
  `TestIaCResourcesBudgetExpiresInsideTheGraphLeg`, which answers 504
  when the policy is removed from `ForFindingsLane`.

## Consistency

- Reader pinned to the primary (ruling).
- No route uses a snapshot or transaction. Count and list can disagree
  across a concurrent generation activation.
- resources with facets probes read-model readiness twice, so the page
  and the facets can come from different stores.
- The 500 mismatch is reachable during normal projection lag. It is
  existing behavior.
- Read-model candidates carry an empty generation, so hydration checks
  only id and name.
- dead: if any requested repository has materialized rows, the answer
  is materialized and repositories without rows contribute nothing.
- dead fallback: `ListRepoFiles` stops at 10,000 files without saying
  so. An omitted reference can make a used artifact look unused.
- dead: a canonical-looking selector (`repository:`, `repo-`,
  `repo://`) is not checked for existence.

## Pool cost

Statements run one after another, so one request holds at most one
connection at a time.

| Route | Postgres statements | Graph |
|---|---|---|
| resources | 2 (readiness, search) | 0 or 1 |
| resources with facets | 4 | 0 or 1 |
| unmanaged, status, explain, tfplan | 2 (count, list) | 0 |
| dead, materialized | 2, +1 has-rows when the page is empty, +1 catalog when findings exist, +1 per non-canonical selector | 0 |
| dead, fallback | 3 + R × (1 + F) + 1, + selectors | 0 |

R is the number of repositories in the body. F is the relevant files
per repository, up to 10,000. `ListStatement` returns empty content,
so **every** relevant file costs one `GetFileContent` round trip. For
R = 3 and F = 10,000 that is 30,007 statements.

## Dead route gate (proposed, declared before coding)

Status: amended by arbiter ruling (2026-12-05) and not run; the dead
leaf is deferred (eshu-api#410, eshu-hq/eshu#12145). At parent
`96d23482bb2d`, G7 measured 2.5 to 2.7 s against its 2 s limit. On
resume: G1 to G4 and G6 as written; add fixtures at the 10-repository
and 128 MiB bounds; G5 is peak RSS at most 1.5 GiB with 16 concurrent
boundary requests; G7 applies to every fixture and a cancel must return
within 1 s; new G8, at most 600 statements per request.

Fixture: real PostgreSQL on the same host (not a fake driver), the
production reader with `MAX_CONNS=2`, no materialized reachability
rows. Repositories of 10,000 relevant files at 4 KiB mean content.
Two bodies: R = 1 and R = 3. Concurrent victim load: four workers
looping status and unmanaged on the same pool. Dead concurrency N = 1
and N = 2 (the pool size). Baseline: the same victim load with no dead
request. Five runs; compare medians.

| # | Measure | Pass | Why |
|---|---|---|---|
| G1 | dead wall time, N = 1 | R = 1: p95 ≤ 10 s. R = 3: p95 ≤ 15 s | 15 s is half the 30 s request budget used by the sibling lanes, leaving room for network round trips the loopback fixture lacks |
| G2 | victim p50 and p95, N = 1 and 2 | ≤ 1.50 × baseline | the ratio budget the latency docs already enforce (`docs/dead-code-latency.md`, `scripts/measure-iac-latency.sh`) |
| G3 | pool wait added per victim request (`sql.DBStats.WaitDuration`) | ≤ 0.50 × baseline victim p95 | pool wait alone must not consume the whole G2 allowance |
| G4 | victim errors and budget expiries | zero | a starved read is a regression at any latency |
| G5 | peak `HeapInuse` growth, R = 3 | N = 1: ≤ 256 MiB. N = 2: ≤ 512 MiB | raw content is about 117 MiB per request; the bound allows about 2 × that |
| G6 | cancel mid-load, and budget expiry | no new statement after the in-flight one; return ≤ 1 s; expiry during a content read answers the library's 500 | proves `ctx` stops the loop |
| G7 | CPU time of `iacreachability.Analyze` on R = 3 | ≤ 2 s | `Analyze` takes no `ctx`, so the budget cannot interrupt it |

- Any miss means DEFER of dead only. The five other routes proceed.
- The blocker is then an upstream bound in eshu-hq/eshu (batch content
  read, file or repository cap, `ctx` in the analyzer). The batch
  statement `GetFilesStatement` already exists upstream but this
  handler does not use it.
- Report statements per request. At 0.5 ms network round trip, 30,007
  statements add about 15 s; G1 on loopback does not prove a live
  deployment.
- The pod memory limit is UNVERIFIED (no manifest in this
  repository). Check G5 against it before enabling.
- G5 assumes the fixture's 4 KiB mean. Real file sizes are UNVERIFIED.

## Leaves

| Leaf | Content | Depends on |
|---|---|---|
| L0 | this census | none |
| L1 | `grants_iac.go` + digest pin, added to the shared `internal/findingsread` | the secrets-iam seam PR, which creates the package, probe and `poolbudget` term |
| L2 | shared mux, `ESHU_API_IAC_COMPUTE`, selector, db-ready seam; pilot unmanaged (#414) | L1 |
| L3 | status, explain (#411, #412) | L2 |
| L4 | tfplan (#413) | L2 |
| L5 | resources (#230): graph-ready seam, scanner corpus | L2 |
| L6 | live least-privilege and store-span proofs | L3–L5 |
| L7 | dead (#410), `ESHU_API_IAC_DEAD_COMPUTE`, gate G1–G7 | L2, accepted gate; last |

Each flip leaf adds one selector case per route, a `RouteClaim` zero-core
entry, a differential suite, and trailing-slash parity. Rollback is
the flag: off restores the forward, with no data migration.

## Implementation status (L1–L6)

Landed dark behind `ESHU_API_IAC_COMPUTE` for resources and the four
management POSTs; dead (L7) is not started and keeps its forward.

- L1: `internal/findingsread/grants_iac.go` with its digest pin
  (`grants_iac_pin_test.go`). It is the union above minus the dead-only
  rows: no `content_files`, no `iac_reachability_rows`, and
  `ingestion_scopes` carries only `active_generation_id` and
  `scope_id` (`payload` and `scope_kind` serve the dead repository
  catalog alone).
- L2–L5: one selector case per route in `api/findings_iac.go`.
  `iacWriteThrough` (`api/iac.go`) hands the request to it on the
  pattern the router matched (`r.Pattern`), so `api/router.go` and
  `RequireAuth` are unchanged. `api/iac_compute_pattern_test.go` pins
  every registered IaC pattern and slash twin to its terminal.
  The db-ready gate covers all five; the graph-ready gate covers
  resources alone.
- L6: `TestIaCResourcesCombinedLive`
  (`cmd/eshu-api/findings_iac_combined_live_test.go`, on the shared
  findings dual-store harness, live-impact job) boots the real binary
  against PostgreSQL and Community Neo4j. It proves the role sufficient
  for all five routes and every one of its 25 IaC columns necessary,
  including the `infra_resource_entity_dirty_repos.repo_id` grant
  (without it the `NOT EXISTS (SELECT 1 ...)` probe is `42501` and
  resources answers the fixed 500), and the graph leg for all three
  labels.
- Finding 4 is answered for the span name: `findingsOpenGraph` derives
  the findings mux's runner with `graphread.FindingsSpanName`
  (`graphread.findings_graph_query`, from the posture-summary leaf), so
  IaC reads no longer look like impact reads. The four slots stay
  shared with the impact lane by design. Finding 5 is answered: the pool
  connector emits one `findings read` span per statement for every
  store the library builds from `CoreServeDeps.DB`, inventory and
  reachability included.
- Measured: a PostgreSQL statement that outlives the request budget
  answers the library's fixed 500 on all five routes
  (`TestIaCPostgresDeadline`).

## Findings against the ruling

None overturns it. Each needs an answer in the leaf named.

1. Dead (L7): `repo_ids` and the request body have no upper bound
   upstream. With no destination cap or queue, no finite benchmark
   bounds the worst case. The gate proves only its declared fixture.
2. Dead (L7): `ctx` cancels the load loop but not `Analyze`.
3. Nil DB (L2): five routes panic. The db-ready seam is required.
4. Graph (L5): `QueryRunner` names every span
   `graphread.impact_graph_query` and shares its four slots with the
   impact lane. IaC reads would appear as impact reads in traces.
5. Telemetry (L2, L5): the pinned reachability and inventory stores
   built by `BuildCoreRouter` are not wrapped in an instrumented
   queryer. ADR-0002 asks for store spans from `eshu-api`. Whether the
   reader pool wrapper covers this is a `findingsread` design item
   (UNVERIFIED).
6. Contract (L2, L7): `contracts/iac-read-admission.md` says these
   routes forward, and that the dead content reads stay core-side.
   Each flip must amend it for the flag-on lane.

## Live-enablement blockers

1. **Grant first.** Create the role and the grants above, then set the
   DSN, then set a flag.
2. **Pool budget.** `internal/poolbudget/primary.go` records 55
   connections per replica against a share of 33 at the fourteen
   defaults. The findings term's 2 makes 51 (eighteen over), the
   package-registry reader's thirteenth term adds 2 more, making 53
   (twenty over), and the
   content reader's fourteenth term adds 2 more, making 55
   (twenty-two over), so the required reduction of sibling pools is
   22. A read-only census of the primary is required before enabling
   any pool.
3. **Tables present.** `iac_reachability_rows` (migration 016) and the
   `infra_resource_entit*` tables (migration 109) must exist in the
   target database, and the read-model backfill state should be known.
   UNVERIFIED for any deployment.
4. **Query plans and timings** on production-size data are UNVERIFIED,
   notably the not-ready inventory CTE and the drift count.
5. **Graph config** for resources, as for the other graph lanes. The
   shared graph credential is extended to resources by owner consent
   recorded at
   https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517,
   for the QA environment only, not production.

## Rollback

Unset the flag. The route forwards as before. There is no data
migration and no write to undo.
