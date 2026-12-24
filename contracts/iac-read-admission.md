# IaC read admission contract

Versioned admission-contract port for the IaC reads (`GET
/api/v0/iac/resources`, `GET /api/v0/replatforming/selectors`, and the
IaC POST family) (Refs `eshu-hq/eshu#9669`, O6 pin 3, AM-D4-IAC).
Canonical reads persist through explicit core-owned admission
contracts: `eshu-api` keeps the HTTP shape and calls this versioned
port, which the core-owned graph, inventory, management, selector,
and reachability stores satisfy jointly, composed by the consumer.
`eshu-api` never takes a direct store handle.

This is the deliberate widened pin: the widened shape carries the two
POST-only stores alongside the GET legs. The pin re-declares the eight
mirrored signatures in this IaC-scoped shape instead of embedding or
aliasing `querycontract.GraphQuery`, `InventoryStore`,
`ManagementStore`, `ReplatformingSelectorStore`, or
`ReachabilityStore`, so no other family can cite it as coverage.

## Version

`IaCReadAdmissionContractVersion = "v0"`, with the port defined as:

```go
type IaCReadAdmission interface {
	Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error)
	Summary(ctx context.Context, access querycontract.RepositoryAccessFilter, limit int) (InventorySummary, error)
	ListReplatformingSelectors(ctx context.Context, limit int, allowedScopeIDs []string) (ReplatformingSelectorPage, error)
	ListUnmanagedCloudResources(ctx context.Context, filter ManagementFilter) ([]ManagementFindingRow, error)
	CountUnmanagedCloudResources(ctx context.Context, filter ManagementFilter) (int, error)
	ListLatestCleanupFindings(ctx context.Context, repoIDs []string, families []string, includeAmbiguous bool, limit int, offset int) ([]ReachabilityFindingRow, error)
	CountLatestCleanupFindings(ctx context.Context, repoIDs []string, families []string, includeAmbiguous bool) (int, error)
	HasLatestRows(ctx context.Context, repoIDs []string, families []string) (bool, error)
}
```

The version line, the interface, the one-directional compile-time
mirror assertion, and the surrounding contract comment (narrow by
construction, explicitly OUT, rollback) are vendored verbatim in
`contracts/upstream/iac-read-wire-shapes.txt`. The frozen method set
is `frozenIaCReadAdmission` in
`contracts/upstream/iac_read_admission_contract_test.go`
(8 methods: `Run`, `Summary`, `ListReplatformingSelectors`,
`ListUnmanagedCloudResources`, `CountUnmanagedCloudResources`,
`ListLatestCleanupFindings`, `CountLatestCleanupFindings`,
`HasLatestRows`).

## Read surface

The seam is read-only on purpose: every declared method is a bounded
read and the port carries no mutation surface, so a dest consumer
implementing only this contract can serve the IaC reads but cannot
acquire a write it did not bargain for through it.

## In scope

- The IaC routes admit their bounded inventory graph read through
  `Run` (mirroring `querycontract.GraphQuery`, with `RunSingle`
  deliberately excluded), their inventory facet read through
  `Summary` (mirroring `InventoryStore`), their selector inventory
  read through `ListReplatformingSelectors` (mirroring
  `ReplatformingSelectorStore`), their cloud-management finding reads
  through `ListUnmanagedCloudResources` and
  `CountUnmanagedCloudResources` (mirroring `ManagementStore`), and
  their materialized cleanup reads through
  `ListLatestCleanupFindings`, `CountLatestCleanupFindings`, and
  `HasLatestRows` (mirroring the `ReachabilityStore` surface).

Explicitly OUT of this pin: grant checks and fixed failure messages
are handler behavior, not port shape; `GraphQuery.RunSingle` is
deliberately excluded; the v0 `ContentStore` leg rides the frozen
`CoreReadContractsVersion v0`; no suppression leg exists on these
routes.

## Supplemental pin: IaCInventorySearchAdmission v0

The resources candidate page (`GET /api/v0/iac/resources`) clears on
its own supplemental pin, `IaCInventorySearchAdmission v0`
(eshu-hq/eshu#10578, merge `d9deb65433`), recorded byte-identical in
`contracts/upstream/iac_search_admission.go`,
`contracts/upstream/iac_search_admission_contract_test.go`, and
`contracts/upstream/iac_search_admission_external_test.go`. The pin
adopts exactly one read — `SearchActive` over the exported
`IaCInventorySearch` shape plus the three-const kind seam (unknown
kinds rejected at the seam), witnessed by the Postgres-composing
witness — and `IaCReadAdmission v0` stays untouched beside it. The
version line, the single-method interface, the `InventoryStore`
mirror assertion, and the surrounding contract comment (narrow by
construction, unwired, rollback) are vendored verbatim in
`contracts/upstream/iac-search-wire-shapes.txt`. The frozen method set
is `frozenIaCInventorySearchAdmission` in
`contracts/upstream/iac_search_admission_contract_test.go`
(1 method: `SearchActive`).

Explicitly OUT of the supplemental pin: grant checks and fixed failure
messages are handler behavior, not port shape; every other
`InventoryStore` method stays unadopted; no dest authorizer rides on
these routes (dest carries no scoped/session resolver, so a
dest-side gate would deny scoped callers the core allows — pre-P8 core
re-judged every forwarded request as backstop, but post-P8 dest never
forwards: foreign credentials answer the local 401 at `RequireAuth`).

## Supplemental pin: IaCDeadContentAdmission v0

The dead route (`POST /api/v0/iac/dead`) clears on its own
supplemental pin, `IaCDeadContentAdmission v0`
(eshu-hq/eshu#10642, merge `8b28c0db`), recorded byte-identical in
`contracts/upstream/iac_dead_content_admission.go`,
`contracts/upstream/iac_dead_content_admission_contract_test.go`, and
`contracts/upstream/iac_dead_content_admission_external_test.go`. The
pin adopts exactly the four `ContentStore` reads the dead route
exercises when the reducer-materialized rows are absent or empty —
`ListRepositories` for the repo-name enrichment, `MatchRepositories`
for the access-filtered selector resolution, `ListRepoFiles` for the
bounded per-repo file page (capped at the core `deadFileLimit`
10,000-file worst case the latency gate measures), and
`GetFileContent` for the blank-file reload — re-declared here in this
IaC-scoped shape instead of embedding `ContentStore`, so the pin
grants nothing beyond those four reads and no other family can cite
it as coverage. The version line, the four-method interface, the
`ContentStore` mirror assertion, and the surrounding contract comment
(narrow by construction, unwired, rollback) are vendored verbatim in
`contracts/upstream/iac-dead-content-wire-shapes.txt`. The frozen
method set is `frozenIaCDeadContentAdmission` in
`contracts/upstream/iac_dead_content_admission_contract_test.go`
(4 methods: `ListRepositories`, `MatchRepositories`,
`ListRepoFiles`, `GetFileContent`).

Explicitly OUT of the supplemental pin: grant checks and fixed failure
messages are handler behavior, not port shape; every other
`ContentStore` method stays unadopted; no dest authorizer rides on
these routes (dest carries no scoped/session resolver, so a
dest-side gate would deny scoped callers the core allows — pre-P8 core
re-judged every forwarded request as backstop, but post-P8 dest never
forwards: foreign credentials answer the local 401 at `RequireAuth`);
no dest-side store, port, or parse of `Content` rides on the lane (the
four reads resolve in the pinned library mux when the flag is on; with
the flag off every leg answers the local 503 with zero core contact).

## Terminated posture (post-P8; "relay posture" is the pre-P8 name)

W3 IaC-6 (Refs eshu-hq/eshu-api#102) terminates all six legs ahead of
the catch-all dispatch on native terminated routes (`api/iac.go`,
registered in `api/router.go`; family label `iac` in `api/family.go`):
`POST
/api/v0/iac/unmanaged-resources`, `POST /api/v0/iac/management-status`,
`POST /api/v0/iac/management-status/explain`, and `POST
/api/v0/iac/terraform-import-plan/candidates` cleared on
`IaCReadAdmission v0`, the resources candidate page `GET
/api/v0/iac/resources` on its supplemental
`IaCInventorySearchAdmission v0` pin (`iacResourcesRoutes` in
`api/iac.go`, same terminated handler), and `POST /api/v0/iac/dead`
on its supplemental `IaCDeadContentAdmission v0` dual pin (this
section, same terminated handler). Pre-P8 these were HTTP
write-through routes (method, path, query, headers, and body forwarded
to the same core route, core bytes back unmodified); since ADR-0002
Phase P8 (`#818`) `iacWriteThrough` and `iacForward` answer the locally
written 503 with zero core contact — the write-through transport is
gone.
Termination proof: byte-parity (`api/iac_dispatch_test.go`,
`api/iac_resources_test.go`, and `api/iac_dead_test.go`, each
including the native-vs-native equivalence, plus a catch-all-dispatch
comparison leg for the dead route —
`TestIaCDeadNative_MatchesUnconfigured503`, where both
sides answer the local 503; together they double as the
revert-to-dispatch proof),
resilience (`api/iac_resilience_test.go` plus the resources and dead
cancel/parallel probes in `api/iac_resources_test.go`,
`api/iac_dead_test.go`, and `api/iac_dead_relay_test.go`), and the
latency gate (`api/iac_latency_test.go` with
`scripts/measure-iac-latency.sh`, resources leg and dead leg —
including its derived-branch 10k-file worst case — gated beside the
POST legs). No IaC read rides any relay now (post-P8 there is no
generic relay); the remaining
IaC 5 ride W8a on the same pin. No traffic flip, no deploy, no
in-tree removal in this lane:
the arbiter ruling precedes satellite consumption per the Compare
gap-04 standing.

## Flag-ON local lane (findings drive)

`ESHU_API_IAC_COMPUTE` (dark by default, read once at boot;
eshu-hq/eshu-api#230, #411–#414; census
`docs/internal/decisions/iac-census.md`) amends the terminated posture above for
five of the six routes when it is on: `GET /api/v0/iac/resources`,
`POST /api/v0/iac/unmanaged-resources`,
`POST /api/v0/iac/management-status`,
`POST /api/v0/iac/management-status/explain`, and
`POST /api/v0/iac/terraform-import-plan/candidates` stop forwarding and
are served locally by the pinned coreserve library mux (v0.9.3) over
the shared findings reader pool (`internal/findingsread`, column-level
SELECT grants in `grants_iac.go`) and, for resources only, the shared
graph `QueryRunner` (`internal/graphread`).

`ESHU_API_IAC_DEAD_COMPUTE` (dark by default, read once at boot;
eshu-hq/eshu-api#410; gate `docs/internal/decisions/iac-census-dead-gate.md`)
flips `POST /api/v0/iac/dead` (and `/api/v1/iac/dead`) independently to
the same pinned coreserve v0.9.3 library mux (parent `17d640193f8d`,
`#12198` streaming dead-IaC reachability) over the shared findings
reader pool (`iacGrants` 43 columns across 8 tables / `Grants()` union
47 columns across 8 tables: adding `iac_reachability_rows` 13 cols,
`content_files.{content,relative_path,repo_id}` ONLY via
`ListRepoFilePaths`/`GetFileBodies`, and
`ingestion_scopes.{payload,scope_kind}`), PG-only (`needsGraph=false`,
zero Neo4j contact). G1–G8 passed at `go/coreserve v0.9.3` with
`ESHU_API_FINDINGS_READ_MAX_CONNS >= 4` (`Arbiter-410-Lift-Defer`,
staging-ready: G5 peak RSS `0.167 GiB` at `16x R=3` and `0.288 GiB` at
`16x R=10 <= 1.5 GiB`; at `MAX_CONNS=4`, G2 victim p95
`1.062x–1.127x` at `N=1,2` and `1.351x–1.383x` at `N=4 <= 1.50x`, G3
wait `0.020x–0.209x <= 0.50x`, G4 `0` errors across `1,178,805` victim
and `1,745` dead requests, G6 cancel `30–38 µs` / `0` extra statements,
G7 CPU `<= 201 ms`, G8 `584 <= 600` statements). `cmd/eshu-api` enforces
`ESHU_API_FINDINGS_READ_MAX_CONNS >= 4` at boot when
`ESHU_API_IAC_DEAD_COMPUTE` is on and `ESHU_API_FINDINGS_READ_DSN` is
configured; an unset DSN still boots degraded (`db_ready=false`) and
serves local `503`.

- Selector: one case per route in `api/findings_iac.go`
  (`iacTerminal`). `iacWriteThrough` hands the request to it on the
  pattern the router matched (`r.Pattern`, route or slash twin);
  `api/router.go` and `RequireAuth` are unchanged. OFF runs `iacForward`,
  which since ADR-0002 Phase P8 (`#818`) is the locally written 503 with
  zero core contact (no write-through forward remains). These six routes
  are not D4 wave
  entries, so `d4FamilyTerminal` (`api/d4_family_terminal.go`) never
  sees them.
- HEAD rides the GET pattern: Go's `ServeMux` matches HEAD to a
  `GET ...` registration, so the resources flag switch serves HEAD too;
  the five POST registrations never match HEAD. With the flag on, a
  shared-key HEAD on resources is answered locally with the GET's
  status, an empty body, and zero core calls. With the flag off there
  is no forward to differ from: post-P8 the OFF branch is `iacForward`,
  the locally written 503, so the HEAD answer is that 503 with an
  empty body. Framing on both legs follows the lane rule
  (`eshu-hq/eshu-api#716`): net/http strips the HEAD body but keeps the
  `Content-Length` the buffered write produced at or below 2048 bytes;
  above 2048 bytes a HEAD answer carries neither `Content-Length` nor
  `Transfer-Encoding` (net/http never chunks a HEAD response).
  `TestIaCParityHead` pins the status and empty body over real wire;
  `TestDispatchFallbackHeadFramingCarriesNoTransferCoding` pins the
  framing half on the same single-write production path.
- One auth difference from core: core-api builds its auth chain over
  its database (`cmd/core-api/main.go`,
  `internal/core/auth/scoped_token.go`), so its middleware resolves the
  Bearer against the identity tables before it compares the shared key
  (`internal/query/auth.go`, `authMiddlewareWithRoutePolicy`; these
  paths are in the pinned `github.com/eshu-hq/eshu/go` module). The
  local lane builds its chain with no database
  (`cmd/eshu-api/supplychain_boot.go`), so it has no such resolver.
  When that identity lookup fails, core refuses a shared-key call and
  the local lane still answers it. Core answers 503 `identity store
  temporarily unavailable` for the failures it classes as an outage
  (`internal/scopedtoken/identity.go`, `identityStoreOutageClass`:
  SQLSTATE class 53, an expired deadline, or a bad connection, among
  others) and 401 for the rest, a refused connection on core-api's
  unbounded pool included. `TestFindingsLaneSkipsTheIdentityStoreCoreConsults`
  (`cmd/eshu-api/`) pins this over the pinned library.
- One subtree answer differs while the flag is on and the graph is not
  ready: `GET /api/v0/iac/resources/<anything>` answers the local 503,
  where core answers 404. Read from the code; no test pins it.
- Credentials: flag ON keeps the standing 401 for every credential but
  the shared key. There is no relay lane and no scoped-token path on
  these routes; the scoped-grant handler branches stay unreachable.
- Readiness: the seam answers the local not-configured 503 before the
  library whenever the findings reader was not probed compatible (a
  nil-DB library panics on five of these routes), and on resources
  whenever the graph was not opened. ON never falls back to core.
- What the destination now reads directly: under `ESHU_API_IAC_COMPUTE`,
  the `Run`, `SearchActive`, `Summary`, `ListUnmanagedCloudResources`, and
  `CountUnmanagedCloudResources` legs; under `ESHU_API_IAC_DEAD_COMPUTE`,
  `ListLatestCleanupFindings`, `CountLatestCleanupFindings`,
  `HasLatestRows`, `ListRepositories`, `MatchRepositories`, and the
  streaming `ListRepoFilePaths` + `GetFileBodies` fallback (reading only
  `content_files.{content,relative_path,repo_id}`). The contract shapes
  are unchanged; only the host serving them moves. Rollback is the flag:
  off leaves the terminated local 503 (post-P8 there is no forward to
  restore), with no data migration.
- Proof: `api/iac_compute_zero_test.go` (zero-core claims, auth gate,
  readiness 503s, tripwire), `api/iac_compute_parity_test.go`
  (differential parity of the ON leg against the standalone library,
  plus the OFF leg's local-503 pin with zero core hits),
  `api/iac_compute_ops_test.go` (replica safety, dispatch
  outcomes, PostgreSQL deadline), `api/iac_compute_corpus_test.go`
  (scanner corpus), `api/iac_compute_pattern_test.go` (every registered
  pattern and slash twin to its terminal),
  `api/findings_head_parity_test.go` (`TestIaCParityHead`),
  `cmd/eshu-api/findings_identity_carveout_test.go` (the identity-store
  difference),
  `api/iac_compute_graph_status_test.go` (graph 503 with `Retry-After`,
  504, the fixed 500, and the fixed 500 for a budget that expires in
  the graph leg, through the real `QueryRunner` derived as the boot
  derives it),
  and `cmd/eshu-api/findings_iac_combined_live_test.go`
  (`TestIaCResourcesCombinedLive`: the real boot against PostgreSQL as
  the least-privilege role and Community Neo4j, in the dual-store
  live-impact job), `api/iac_dead_compute_test.go` (#410 flag
  isolation, zero-core claims, auth gate, readiness 503s, graph
  independence, `/api/v1/iac/dead` alias, materialized and
  content-fallback differential parity), and
  `cmd/eshu-api/findings_iac_dead_live_test.go` (`TestIaCDeadLive`:
  PG-only live proof in `live-postgres`, `MAX_CONNS >= 4` boot
  enforcement, and `42501` denial on the 6 ungranted `content_files`
  columns).

## Enforcement

`TestIaCReadAdmissionContractIsVersioned` pins the version and the
frozen method set. A renamed, added, removed, or re-signed method
fails the frozen test until the list is deliberately updated; bump
`IaCReadAdmissionContractVersion` alongside (manually — the bump is
convention, the frozen list is the enforcement), and this repository
records the new pin before consuming it.
