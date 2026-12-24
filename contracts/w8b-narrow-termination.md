# W8b-narrow satellite termination

Satellite termination of the 15 W8b-narrow reads (Refs
`eshu-hq/eshu#9669`, satellite `eshu-hq/eshu-api#101`). The wave table
lives in `api/w8bnarrow_wave.go`; the serving contract in
`api/w8bnarrow_terminate.go`; the router registration in
`api/router.go` (`registerW8bNarrowWave`, ahead of the /api/
dispatch catch-all). The scope-honesty label rides this record: the dest
authorizer covers the shared-key (AllScopes) identity only; no
forwarded call exists post-P8, so there is no backstop re-judging —
denials are dest-synthesized (the gate 401, the family 403).

## Pins

Fourteen deliberate core pins, each recorded byte-identical at the
core HEAD `eshu-hq/eshu#76240fda9f` and re-verified in-lane with zero
drift since its mint. The vendored `.go` port plus the frozen
method-set contract test are whole-file byte-identical at that HEAD
(gated in `scripts/check-parity.sh`); the `-read-wire-shapes.txt`
excerpt carries the version-const stanza, the in-scope route list,
the interface, and the surrounding contract comment, line-verbatim
from the pin file at the same HEAD.

| Pin | Record | Upstream mirrors | Methods | Covers |
| --- | --- | --- | --- | --- |
| `KubernetesCorrelationReadAdmission v0` | `contracts/kubernetes-correlation-read-admission.md` | `contracts/upstream/kubernetes_correlation_read_admission.go` (`177f031…`), `contracts/upstream/kubernetes_correlation_read_admission_contract_test.go` (`f333cae…`) | 1 | `GET /api/v0/kubernetes/correlations` |
| `ObservabilityCoverageCorrelationReadAdmission v0` | `contracts/observability-coverage-correlation-read-admission.md` | `contracts/upstream/observability_coverage_correlation_read_admission.go` (`77d9f61…`), `contracts/upstream/observability_coverage_correlation_read_admission_contract_test.go` (`84e662c…`) | 1 | `GET /api/v0/observability/coverage/correlations` |
| `WorkItemEvidenceReadAdmission v0` | `contracts/work-item-evidence-read-admission.md` | `contracts/upstream/workitem_evidence_read_admission.go` (`cc3c56d…`), `contracts/upstream/workitem_evidence_read_admission_contract_test.go` (`316d3fd…`) | 1 | `GET /api/v0/work-items/evidence` |
| `SemanticEvidenceReadAdmission v0` | `contracts/semantic-evidence-read-admission.md` | `contracts/upstream/semantic_evidence_read_admission.go` (`ffdc66d…`), `contracts/upstream/semantic_evidence_read_admission_contract_test.go` (`9690e92…`) | 1 | `GET /api/v0/semantic/code-hints`, `GET /api/v0/semantic/documentation-observations` |
| `DependencyReadAdmission v0` | `contracts/dependency-read-admission.md` | `contracts/upstream/dependency_read_admission.go` (`5278561…`), `contracts/upstream/dependency_read_admission_contract_test.go` (`78794e2…`) | 1 | `GET /api/v0/dependencies` |
| `ImageReadAdmission v0` | `contracts/image-read-admission.md` | `contracts/upstream/image_read_admission.go` (`b14633b…`), `contracts/upstream/image_read_admission_contract_test.go` (`77ceb88…`) | 1 | `GET /api/v0/images` |
| `GraphEntityInventoryReadAdmission v0` | `contracts/graph-entity-inventory-read-admission.md` | `contracts/upstream/graph_entity_inventory_read_admission.go` (`9114eb6…`), `contracts/upstream/graph_entity_inventory_read_admission_contract_test.go` (`99cb6ad…`) | 1 | `GET /api/v0/graph/entities` |
| `TagHistoryReadAdmission v0` | `contracts/tag-history-read-admission.md` | `contracts/upstream/tag_history_read_admission.go` (`5dc8e78…`), `contracts/upstream/tag_history_read_admission_contract_test.go` (`a4b3852…`) | 1 | `GET /api/v0/images/tag-history` |
| `RuntimeDeclarationReadAdmission v0` | `contracts/runtime-declaration-read-admission.md` | `contracts/upstream/runtime_declaration_read_admission.go` (`4c4507c…`), `contracts/upstream/runtime_declaration_read_admission_contract_test.go` (`05d9393…`) | 1 | `POST /api/v0/runtime-declarations/query` |
| `CloudInventoryReadAdmission v0` | `contracts/cloud-inventory-read-admission.md` | `contracts/upstream/cloud_inventory_read_admission.go` (`a2f232e…`), `contracts/upstream/cloud_inventory_read_admission_contract_test.go` (`c5fd866…`) | 2 | `GET /api/v0/cloud/inventory` |
| `IncidentContextReadAdmission v0` | `contracts/incident-context-read-admission.md` | `contracts/upstream/incident_context_read_admission.go` (`41992d6…`), `contracts/upstream/incident_context_read_admission_contract_test.go` (`c6ddac1…`) | 2 | `GET /api/v0/incidents/{incident_id}/context` |
| `SSMHostInventoryReadAdmission v0` | `contracts/ssm-host-inventory-read-admission.md` | `contracts/upstream/ssm_host_inventory_read_admission.go` (`2163b49…`), `contracts/upstream/ssm_host_inventory_read_admission_contract_test.go` (`e7b2a97…`) | 2 | `GET /api/v0/cloud/ssm-host-inventory` |
| `ServiceCatalogCorrelationReadAdmission v0` | `contracts/service-catalog-correlation-read-admission.md` | `contracts/upstream/service_catalog_correlation_read_admission.go` (`fa97393…`), `contracts/upstream/service_catalog_correlation_read_admission_contract_test.go` (`01415c3…`) | 3 | `GET /api/v0/service-catalog/correlations` |
| `CodeownersOwnershipReadAdmission v0` | `contracts/codeowners-ownership-read-admission.md` | `contracts/upstream/codeowners_ownership_read_admission.go` (`1ff07ee…`), `contracts/upstream/codeowners_ownership_read_admission_contract_test.go` (`75e862d…`) | 3 | `GET /api/v0/codeowners/ownership` |

The lane consumes only these narrow pins and cites no shared-port
pin; no other family may cite these pins as coverage. Recording a pin
whole never authorizes terminating routes beyond the 15: the
unconsumed pin methods on these routes (none — every pinned read is
exercised by its route) stay disclosed per pin record.

## Explicitly OUT (outside this lane's 15)

- The 2 drift routes (`POST /api/v0/cloud/runtime-drift/findings`,
  `GET /api/v0/investigations/drift/packet`) already terminated in
  the Wave-4 Drift lane under `eshu-hq/eshu-api#117` on the
  `CloudRuntimeDriftReadAdmission v0` pin (see
  `contracts/cloud-runtime-drift-termination.md`). This lane does not
  touch them.
- The component-extensions pair (`GET /api/v0/component-extensions`,
  `GET /api/v0/component-extensions/{component_id}/diagnostics`)
  terminated in the Wave-1b lane on the `ComponentExtensionReadAdmission v0`
  pin (see `contracts/component-extension-termination.md`).
  The TODO(w8b-followup) above is done.
- The 6 no-port routes rode the generic relay pre-P8 — each named
  an owed item. Four terminated in the G2 lane
  (api/g2_wave.go, contracts/g2-wave.md); the readiness pair below
  takes the dispatch catch-all local 503 (no relay leg exists post-P8):
  - TODO(w8b-followup): readiness x2 (`GET
    /api/v0/collector-readiness`, `GET
    /api/v0/status/collector-readiness`) — owed: a readiness
    read-admission mint; the #130 readiness probe behavior is
    unchanged.
  - DONE (G2 wave): fact-schema x2 (`GET
    /api/v0/fact-schema-versions`, `GET
    /api/v0/fact-schema-versions/{fact_kind}`) — terminated on the
    FactSchemaReadAdmission v0 pin.
  - DONE (G2 wave): surface-inventory (`GET
    /api/v0/surface-inventory`) — terminated on the
    SurfaceInventoryReadAdmission v0 pin.
  - DONE (G2 wave): visualizations/derive (`POST
    /api/v0/visualizations/derive`) — terminated on the
    VisualizationReadAdmission v0 pin.

## Census (per route per method)

Every wave route admits its read through exactly the pinned method
named below; grant checks, fixed failure messages, packet bounds, and
QueryProfile are handler behavior OUT of every pin.

| Route | Pin method |
| --- | --- |
| `GET /api/v0/kubernetes/correlations` | `ListKubernetesCorrelations` |
| `GET /api/v0/observability/coverage/correlations` | `ListObservabilityCoverageCorrelations` |
| `GET /api/v0/work-items/evidence` | `ListWorkItemEvidence` |
| `GET /api/v0/semantic/code-hints` | `SemanticEvidence` |
| `GET /api/v0/semantic/documentation-observations` | `SemanticEvidence` |
| `GET /api/v0/dependencies` | `Run` (dependency-scoped re-declaration) |
| `GET /api/v0/graph/entities` | `Run` (graph-entity-scoped re-declaration) |
| `GET /api/v0/images` | `Run` (image-scoped re-declaration) |
| `GET /api/v0/images/tag-history` | `Run` (tag-history-scoped re-declaration) |
| `GET /api/v0/incidents/{incident_id}/context` | `ReadIncidentContext`, `ResolveDurableIncidentRepositories` |
| `POST /api/v0/runtime-declarations/query` | `Run` (declaration-scoped re-declaration) |
| `GET /api/v0/cloud/inventory` | `CloudInventoryIdentities`, `CloudInventoryPreRolloutEvidenceExists` |
| `GET /api/v0/cloud/ssm-host-inventory` | `SSMHostActiveFacts`, `Run` (SSM-scoped re-declaration) |
| `GET /api/v0/service-catalog/correlations` | `ListServiceCatalogCorrelations`, `ListServiceCatalogLocalDescriptorEvidence`, `MatchRepositories` |
| `GET /api/v0/codeowners/ownership` | `Run`, `RunSingle`, `ListServiceCatalogCorrelations` (ownership-scoped re-declaration) |

## Dark local compute overrides

Fifteen of the 15 W8b-narrow routes carry dark, flag-gated local compute paths
dispatched via `w8bNarrowWaveTerminal` (default OFF; OFF keeps the
terminated local 503 post-P8 — there is no versioned forward transport
anymore — and foreign credential classes fail closed locally at
`w8bNarrowReadGate` even when ON):

- Direct switch overrides (2):
  - `GET /api/v0/work-items/evidence` (`#313`, `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE`): see `contracts/work-items-compute.md` and `docs/internal/decisions/work-items-census.md`.
  - `GET /api/v0/service-catalog/correlations` (`#276`, `ESHU_API_SERVICE_CATALOG_COMPUTE`): see `contracts/service-catalog-compute.md` and `docs/internal/decisions/service-catalog-census.md`.
- Dark local-compute opt-ins (3, detailed below): `GET /api/v0/dependencies` (`#212`), `GET /api/v0/graph/entities` (`#229`), and `GET /api/v0/codeowners/ownership` (`#205`).
- Shared `waveComputeTerminal` lanes (10, detailed below): `POST /api/v0/runtime-declarations/query` (`#440`), `GET /api/v0/kubernetes/correlations` (`#244`), `GET /api/v0/observability/coverage/correlations` (`#246`), `GET /api/v0/incidents/{incident_id}/context` (`#233`), `GET /api/v0/cloud/inventory` (`#202`, `ESHU_API_CLOUD_INVENTORY_COMPUTE`, `contracts/cloud-compute.md`), `GET /api/v0/cloud/ssm-host-inventory` (`#204`, `ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE`, `contracts/cloud-compute.md`), `GET /api/v0/images` (`#231`, `ESHU_API_IMAGES_COMPUTE`, `cmd/eshu-api/images_boot.go`, Neo4j-only via `graphread.QueryRunner`, `docs/internal/decisions/images-census.md`), `GET /api/v0/images/tag-history` (`#232`, `ESHU_API_IMAGES_TAG_HISTORY_COMPUTE`, `cmd/eshu-api/images_boot.go`, Neo4j-only via `graphread.QueryRunner`, `docs/internal/decisions/images-census.md`), `GET /api/v0/semantic/code-hints` (`#274`, `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE`, `cmd/eshu-api/semantic_boot.go`, reusing `b.findingsReader` at `+0` grants / `+0` `poolbudget`, `docs/internal/decisions/semantic-census.md`), and `GET /api/v0/semantic/documentation-observations` (`#275`, `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE`, `cmd/eshu-api/semantic_boot.go`, reusing `b.findingsReader` at `+0` grants / `+0` `poolbudget`, `docs/internal/decisions/semantic-census.md`).

## Relay posture (post-P8: no relay leg)

Shared-key callers terminate on the native lane; foreign credential
classes (scoped token, OIDC bearer, session cookie) fail closed
locally at `w8bNarrowReadGate` with zero core contact — `unifiedAuth`
ON judges them locally through `coreserve.WrapCoreAuth`
(`api/unified_auth.go:170-180`), OFF falls back to legacy
`RequireAuth`; `viaRelay` survives only as the telemetry lane label
on the dispatch local-503 fallback (`api/dispatch.go:42`).
Credential-less callers — and junk-cookie carriers — keep the standing
dest 401 with zero core contact. On the terminated path the only
dest-synthesized errors are the gate 401, the future-resolver family
403, and the permanent local 503 (no local compute lane wired, never
Retry-After); an opted-in local-compute lane additionally synthesizes a
local not-configured 503 when its backend is unready and a
`Retry-After: 1` 503 when the per-request library budget expires without
a response. Rollback: unsetting the compute flag returns the route to
the terminated local 503; removing `registerW8bNarrowWave` returns all
15 to the /api/ dispatch catch-all local 503 behind RequireAuth —
never to a generic relay, which no longer exists (`api/dispatch.go:40`,
`api/server.go:21-22`).

## Dark local-compute opt-ins

`w8bNarrowWaveTerminal` (`api/wave_compute_terminal.go`) defaults every frozen
entry to `serveW8bNarrowTerminated` and routes opted-in leaves to their
flag-gated local compute handlers behind the untouched `w8bNarrowReadGate`
(all default OFF, keeping the terminated local 503 when unset — post-P8
there is no core forward):

- **`GET /api/v0/dependencies`** (`eshu-hq/eshu-api#212`,
  `ESHU_API_DEPENDENCIES_COMPUTE`, default OFF): implemented in
  `api/dependencies_compute.go` and wired in
  `cmd/eshu-api/dependencies_boot.go` over the shared `graphread`
  `QueryRunner` (`DB: nil`, zero PostgreSQL pools, zero `poolbudget`
  delta). Flag ON serves shared-key callers locally via the pinned
  `coreserve` mux (or answers local 503 when unready, never falling back
  to core); `w8bNarrowReadGate` stays untouched so foreign credentials
  fail closed locally (the gate 401) and unauthenticated callers still
  receive the standing dest 401. The readiness gate is
  `library != nil && graphReady` (`api/dependencies_compute.go:171`).
  Rollback is unsetting `ESHU_API_DEPENDENCIES_COMPUTE`.
- **`GET /api/v0/graph/entities`** (`eshu-hq/eshu-api#229`,
  `ESHU_API_GRAPH_ENTITIES_COMPUTE`, default OFF): implemented in
  `api/graph_entities_compute.go` and wired in
  `cmd/eshu-api/graph_entities_boot.go` over the shared Neo4j
  `internal/graphread` runtime (`DB: nil`, zero PG, zero `poolbudget`
  delta, 30 s end-to-end request budget, fail-closed local 503 when
  unconfigured or `!graphReady`); foreign credential classes fail
  closed locally at `w8bNarrowReadGate` (the gate 401) and
  credential-less / junk-cookie callers keep the standing dest 401.
  The readiness gate is `library != nil && graphReady`
  (`api/graph_entities_compute.go:182`). Rollback is unsetting
  `ESHU_API_GRAPH_ENTITIES_COMPUTE`.
- **`GET /api/v0/codeowners/ownership`** (`eshu-hq/eshu-api#205`,
  `ESHU_API_CODEOWNERS_COMPUTE`, default OFF; Option 3A recorded in
  `docs/internal/decisions/codeowners-census.md`): implemented in
  `api/codeowners_compute.go` and wired in
  `cmd/eshu-api/codeowners_boot.go` over the shared
  `graphread.QueryRunner` and the dedicated primary-pinned
  `internal/codeownersread` pool (11 column `SELECT` grants across
  `fact_records`, `ingestion_scopes`, and `scope_generations`, 21st
  `poolbudget` term `67 -> 69 <= 124`, ahead of the 22nd and final
  compare reader term `69 -> 71 <= 124`, 53 spare, 894 of 1000 on 1+1
  replicas, 965 of 1000 on 2+1 replicas). Flag ON enforces
  mandatory dual-store readiness (`library != nil && graphReady &&
  dbReady`, `api/codeowners_compute.go:166`), answering dest local
  `503` (no `Retry-After`) whenever either store is unready, and bounds
  each local library call to the 30 s `CodeownersRequestBudget`
  (`Retry-After: 1` on silent expiry). Foreign credential classes fail
  closed locally at `w8bNarrowReadGate` (the gate 401); `viaRelay`
  survives only as the telemetry lane label on the dispatch local-503
  fallback (`api/dispatch.go:42`). Rollback is unsetting
  `ESHU_API_CODEOWNERS_COMPUTE`.

With every compute flag at its default OFF state, all 15 frozen wave
entries default to `serveW8bNarrowTerminated` (all 15 — the 2 switch
overrides and 3 opt-ins above plus 10 shared `waveComputeTerminal`
entries: `POST /api/v0/runtime-declarations/query`,
`GET /api/v0/kubernetes/correlations`,
`GET /api/v0/observability/coverage/correlations`,
`GET /api/v0/incidents/{incident_id}/context`,
`GET /api/v0/cloud/inventory`, `GET /api/v0/cloud/ssm-host-inventory`,
`GET /api/v0/images`, `GET /api/v0/images/tag-history`,
`GET /api/v0/semantic/code-hints`, and
`GET /api/v0/semantic/documentation-observations` — switch to local
compute when their own flags are enabled, leaving 0 forward-only
entries).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
P8 (`#818`) there is no relay leg that flushes as it copies, so both
flag legs on every flipped route here are single buffered writes with
no flush (OFF via `writeError` through `writeJSON` in
`serveW8bNarrowTerminated`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. This lane's parity proofs (including the
shared `waveComputeTerminal` rows) compare status, headers and body
through a recorder, which is framing-neutral by design; the shared wire
mechanism is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`. The 2 direct-switch and 10
shared-lane rows' own compute contracts state the same delta for their
leaves.
