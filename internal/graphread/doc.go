// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package graphread is the satellite's narrow read-only Neo4j adapter.
// It carries two runners over one shared driver pool and one shared
// slots semaphore (Source, query_runner.go): the delta Runner for the
// delta-union completeness lane (eshu-hq/eshu-api#169,
// GET /api/v0/admin/delta-union/completeness, the pinned apilib
// DeltaUnionGraphRunner port), and the general QueryRunner for the
// impact read family (eshu-hq/eshu-api#415 pilot, the pinned coreserve
// GraphQuery port). The findings lane reuses that QueryRunner for the
// secrets/IAM posture-summary grant section (eshu-hq/eshu-api#271) and
// the IaC resources hydration (eshu-hq/eshu-api#230), derived with its
// own store span name (WithSpanName, FindingsSpanName) on the same
// slots. The runtime-declarations lane (eshu-hq/eshu-api#440,
// POST /api/v0/runtime-declarations/query) likewise reuses that
// QueryRunner via ForRuntimeDeclarationsLane (RuntimeDeclarationsSpanName)
// on the same slots, with zero PostgreSQL
// connections. cmd/eshu-api opens the shared source only when a compute
// flag that needs it is on (among them ESHU_API_DELTA_UNION_COMPUTE,
// ESHU_API_IMPACT_COMPUTE, ESHU_API_SECRETS_IAM_COMPUTE,
// ESHU_API_IAC_COMPUTE, ESHU_API_DEPENDENCIES_COMPUTE,
// ESHU_API_RUNTIME_DECLARATIONS_COMPUTE, ESHU_API_GRAPH_ENTITIES_COMPUTE,
// ESHU_API_CODEOWNERS_COMPUTE, ESHU_API_COMPARE_COMPUTE,
// ESHU_API_SERVICES_COMPUTE, ESHU_API_CLOUD_RESOURCES_COMPUTE,
// ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE,
// ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE,
// ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE,
// ESHU_API_INFRA_RELATIONSHIPS_COMPUTE,
// ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE,
// ESHU_API_ECOSYSTEM_COMPUTE,
// ESHU_API_WORKLOADS_CONTEXT_COMPUTE,
// ESHU_API_WORKLOADS_STORY_COMPUTE,
// ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE,
// ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE,
// ESHU_API_IMAGES_COMPUTE,
// ESHU_API_IMAGES_TAG_HISTORY_COMPUTE,
// ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE,
// ESHU_API_RELATIONSHIPS_EDGES_COMPUTE, and
// ESHU_API_ENTITIES_COMPUTE, all dark by default): with every such flag
// off, this package is never loaded or opened, and it has zero runtime
// effect.
// The delta route that mounts its runner adds request-level admission
// and a 30 s deadline around the checker (api/delta_union_store.go);
// the impact seam supplies its own whole-request budget
// (api/impact_compute.go).
//
// # Security boundary
//
// On Neo4j Enterprise or Aura, a read-only role provisioned for
// ESHU_API_GRAPH_READ_USERNAME is the security boundary, not this package.
// Neo4j Community Edition has no roles (CREATE ROLE is rejected), so any
// credential there can write: the in-process controls below reduce
// accidental writes only and do not contain a compromised pod. The owner
// sign-off on eshu-hq/eshu-api#169 allows the shared credential for the
// delta-union route only, on ops-qa; ops-prod needs a separate Community
// user first. Reusing the same credential for the impact routes expands
// that scope: a recorded owner sign-off extending it to the impact read
// routes is required before any impact flag-ON live claim (dark merge
// needs no consent: flag OFF opens nothing).
//
// The shared credential is also extended to GET
// /api/v0/secrets-iam/posture-summary under ESHU_API_SECRETS_IAM_COMPUTE
// (eshu-hq/eshu-api#271). The owner consent for the findings drive is
// recorded at
// https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517
// and covers the QA environment only; production is not granted. It
// covers that one route's five read-only GRANTS_ACCESS_TO aggregate
// statements, which run behind the runtime write-token scanner below;
// the other four secrets/IAM routes never touch the graph. A flag-ON in
// production needs a new owner consent, and the Community caveat above
// still holds: ops-prod needs its own Community user first.
//
// The shared credential is likewise extended to GET
// /api/v0/iac/resources under ESHU_API_IAC_COMPUTE
// (eshu-hq/eshu-api#230). The owner consent for the findings drive is
// recorded at
// https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517
// and covers the QA environment only; production is not granted. It
// covers that route's one hydration statement per request, rendered for
// one of three closed labels (TerraformResource, TerraformModule,
// TerraformDataSource) as a MATCH ... RETURN read; all three renderings
// join the recorded-statement scanner corpus
// (api/iac_compute_corpus_test.go). The Community caveat holds here
// too.
//
// GET /api/v0/dependencies behind ESHU_API_DEPENDENCIES_COMPUTE
// (eshu-hq/eshu-api#212) also runs on the shared QueryRunner;
// its two read-only MATCH ... RETURN
// statements (ForwardCypher and reverseCypher) run behind the runtime
// write-token scanner below and join the recorded-statement scanner
// corpus (api/dependencies_zero_test.go). Dark merge needs no consent
// (flag OFF opens nothing); live flag-ON enablement is gated on recorded
// owner sign-off extending the shared credential to this route and live
// Neo4j proof per docs/decisions/dependencies-census.md, and the
// Community caveat holds here too.
//
// The shared credential is also scoped for POST
// /api/v0/runtime-declarations/query under
// ESHU_API_RUNTIME_DECLARATIONS_COMPUTE (eshu-hq/eshu-api#440, dark
// merge default OFF). It executes only three read-only MATCH ... RETURN
// statements over (:RuntimeDeclaration) and (:Repository) through the
// runtime write-token scanner (recorded in
// api/runtime_declarations_parity_test.go and proven live in
// internal/graphread/runtime_declarations_live_test.go). Flag-ON live
// enablement in QA requires the recorded owner sign-off for the
// ten-section epic #69 drive
// (https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7439438246);
// production is not granted and the Community caveat above still holds.
//
// GET /api/v0/graph/entities under ESHU_API_GRAPH_ENTITIES_COMPUTE
// (eshu-hq/eshu-api#229) shares this runner through ForGraphEntitiesLane
// for its two read-only queries (8-subquery facet counts plus optional
// label-bounded list). Dark merge needs no consent (flag OFF opens
// nothing); live enablement requires a recorded owner sign-off extending
// the shared credential scope, and the Community caveat holds here too.
//
// The shared credential is also wired (dark by default) for POST
// /api/v0/compare/environments under ESHU_API_COMPARE_COMPUTE
// (eshu-hq/eshu-api#399, docs/decisions/compare-census.md). Its four
// read-only MATCH ... RETURN statements (workload lookup by id and by
// name handle ladder, WorkloadInstance lookup, and bounded
// CloudResource traversal) run through QueryRunner
// behind the runtime write-token scanner below and join the scanner
// corpus in api/compare_zero_test.go. Dark merge needs no live consent
// (flag OFF opens nothing); live flag-ON enablement requires recorded
// owner consent and the Community caveat above still holds (ops-prod
// needs its own Community user first).
//
// The shared credential is also wired (dark by default) for the four
// Wave 1 services entity-wave routes under ESHU_API_SERVICES_COMPUTE
// (eshu-hq/eshu-api#277, #278, #279, #281; docs/decisions/services-census.md):
// GET /api/v0/services/{service_name}/api-surface/endpoints,
// GET /api/v0/services/{service_name}/context,
// GET /api/v0/services/{service_name}/downstream-consumers, and
// GET /api/v0/services/{service_name}/story — plus
// GET /api/v0/services/{service_name}/intelligence-report (#280, wired
// independently behind ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE on
// coreserve v0.9.3). All Neo4j statements
// run read-only through QueryRunner behind the
// runtime write-token scanner below. Dark merge needs no live consent
// (flag OFF opens nothing); live flag-ON enablement requires recorded
// owner consent and the Community caveat above still holds (ops-prod
// needs its own Community user first).
//
// The shared credential is also wired (dark by default) for the two
// dual-store Wave 2A cloud family routes (docs/decisions/cloud-census.md):
// GET /api/v0/cloud/resources under ESHU_API_CLOUD_RESOURCES_COMPUTE
// (eshu-hq/eshu-api#203, running buildCloudResourceHydrationQuery over
// (:CloudResource) nodes selected by Postgres) and GET
// /api/v0/cloud/ssm-host-inventory under
// ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE (eshu-hq/eshu-api#204, running
// the four read-only MATCH/UNWIND/OPTIONAL MATCH statements
// ssmCommitSeedAppsCypher, ssmCommitSeedPlatsCypher,
// ssmCommitNodesAppsCypher, and ssmCommitNodesPlatsCypher over
// (:SSMHostApplication) and (:SSMHostPlatform)). All five statements
// execute through QueryRunner.WithSpanName("cloud
// graph read") behind the runtime write-token scanner below and join the
// recorded-statement scanner corpus in api/cloud_zero_test.go (#202 and
// #370 are strictly PG-only and never touch graphread). Dark merge needs
// no live consent (flag OFF opens nothing); live flag-ON usage of the
// shared ESHU_API_GRAPH_READ_* credential for #203 and #204 is scoped to
// the QA environment only — production is not granted and requires a
// dedicated production re-census and owner sign-off — and the Community
// caveat above still holds (ops-prod needs its own Community user first).
//
// The shared credential is likewise wired (dark by default) for the four
// Wave 2C infra routes (eshu-hq/eshu-api#235, #236, #428, #429;
// docs/decisions/infra-census.md, contracts/infra-compute.md):
// GET /api/v0/infra/resources/count (#235, ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE),
// GET /api/v0/infra/resources/inventory (#236, ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE),
// POST /api/v0/infra/relationships (#428, ESHU_API_INFRA_RELATIONSHIPS_COMPUTE), and
// POST /api/v0/infra/resources/search (#429, ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE).
// All four routes run read-only Cypher through
// QueryRunner.WithSpanName("infra graph read")
// behind the runtime write-token scanner below (corpus recorded in
// api/infra_parity_test.go), with GraphDriven: false and an empty Getenv
// allowlist (keeping ESHU_INFRA_SEARCH_KEY_READ off so
// startCoreInfraSearchKeyRead spawns zero fulltext.Readiness.Watch
// goroutines and cypher_scan.go never sees CALL db.index.fulltext.queryNodes).
// Dark merge needs no live consent (flags OFF open nothing); live flag-ON
// enablement requires recorded QA-only owner sign-off extending the
// shared credential to #235, #236, #428, and #429 before flag-ON
// enablement (production is not granted, and the Community caveat above
// still holds).
//
// GET /api/v0/ecosystem/overview (eshu-hq/eshu-api#219) and POST
// /api/v0/ecosystem/graph-summary (eshu-hq/eshu-api#407) under
// ESHU_API_ECOSYSTEM_COMPUTE share this runner through ForEcosystemLane
// (EcosystemSpanName, zero PostgreSQL
// connections) for their 16 read-only MATCH ... RETURN statements
// (four per-label overview counts, five repo-anchored code relationship
// counts, four repo ecosystem counts, repo languages, Neo4j degree
// ranking, and its raw CALLS edge-pass fallback). Dark merge needs no
// live consent (flag OFF opens nothing); live flag-ON enablement
// requires recorded owner consent extending the shared credential scope,
// and the Community caveat above still holds (ops-prod needs its own
// Community user first).
//
// The shared credential is also wired (dark by default) for the two
// dual-store Wave 2G workloads routes (docs/decisions/workloads-census.md):
// GET /api/v0/workloads/{workload_id}/context under
// ESHU_API_WORKLOADS_CONTEXT_COMPUTE (eshu-hq/eshu-api#314) and GET
// /api/v0/workloads/{workload_id}/story under
// ESHU_API_WORKLOADS_STORY_COMPUTE (eshu-hq/eshu-api#315). All 20
// reachable read-only Cypher statement templates (21 MATCH clauses
// including the two-arm UNION in QueryRelatedRepositoryArtifactSources,
// plus the OPTIONAL MATCH on the workload: handle lookup: exact id and
// handle candidate lookup, repository access, runtime/platform topology,
// repo dependencies/infrastructure/API surface/deployment evidence,
// provisioning candidates, consumer name backfill, materialized and
// uncorrelated cloud resources, three-query ingress posture, doc
// overview, and related artifact sources) run through
// QueryRunner behind the runtime write-token
// scanner below and join the recorded-statement scanner corpus in
// api/workloads_compute_test.go. Dark merge needs no live consent (flag
// OFF opens nothing); live flag-ON enablement requires recorded owner
// sign-off extending the shared ESHU_API_GRAPH_READ_* credential to #314
// and #315 (production is not granted), and the Community caveat above
// still holds (ops-prod needs its own Community user first).
//
// The shared credential is also wired (dark by default) for the two
// dual-store Wave 2D investigations routes
// (docs/decisions/investigations-census.md,
// contracts/investigations-compute.md):
//
//   - ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE (eshu-hq/eshu-api#242,
//     GET /api/v0/investigations/services/{service_name}): runs read-only
//     MATCH ... RETURN statements (optional Repository selector lookup,
//     Workload/WorkloadInstance resolution with DEFINES edges,
//     repository dependencies and infrastructure, service API surface and
//     deployment evidence, provisioning candidates/consumers,
//     cloud-resource dependencies, and ingress posture) via
//     QueryRunner.WithSpanName("investigations services graph read")
//     behind the runtime write-token scanner below.
//   - ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE
//     (eshu-hq/eshu-api#243,
//     GET /api/v0/investigations/supply-chain/impact/packet): runs only
//     the two read-only MATCH (r:Repository) ... RETURN statements for
//     non-canonical repository_id selector fallback via
//     QueryRunner.WithSpanName("investigations supply-chain graph read")
//     behind the runtime write-token scanner below.
//
// (#240 deployable-unit/packet and #241 drift/packet are PG-only and
// never touch this package.) Dark merge (flags OFF) needs no live
// consent (flag OFF opens nothing); QA flag-ON enablement requires
// recorded owner sign-off extending ESHU_API_GRAPH_READ_* to #242 and
// #243; and production remains blocked on a separate read-only Neo4j
// user (Community caveat above) plus production consent.
//
// The shared credential is also wired (dark by default) for the two
// strictly Neo4j-only Wave 2D container-image read routes
// (docs/decisions/images-census.md; 0 PostgreSQL connections, 0 poolbudget
// delta): GET /api/v0/images under ESHU_API_IMAGES_COMPUTE
// (eshu-hq/eshu-api#231, running imageListCypher over (:ContainerImage))
// and GET /api/v0/images/tag-history under
// ESHU_API_IMAGES_TAG_HISTORY_COMPUTE (eshu-hq/eshu-api#232, running the
// read-only single-clause statements FirstPageCypher, AfterKeyCypher,
// NullTailCypher, and OffsetCypher over (:ContainerImageTagObservation)).
// Those five shared-key statements execute locally through
// QueryRunner.WithSpanName("images graph read")
// behind the runtime write-token scanner below and join the
// recorded-statement scanner corpus in api/images_compute_test.go;
// scoped-only BuiltFromCypher never runs on the local QueryRunner because
// foreign bearers and scoped tokens relay to core (ScopedTokenResolver is
// nil). Dark merge needs no live consent (flag OFF opens nothing); live
// flag-ON enablement requires recorded owner sign-off extending the shared
// ESHU_API_GRAPH_READ_* credential to #231 and #232, and the Community
// caveat above still holds (ops-prod needs its own Community user first).
//
// The shared credential is also wired (dark by default) for the two
// strictly Neo4j-only Wave 2E relationships routes
// (docs/decisions/relationships-census.md): POST
// /api/v0/relationships/catalog under
// ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE (eshu-hq/eshu-api#433, running
// 23 sequential anonymous-endpoint verb count MATCH ... RETURN statements,
// including SATISFIED_BY and READS_REMOTE_STATE, plus 2 concurrent
// label-grouped source_tool breakdown aggregates over (:Repository) and
// (:WorkloadInstance), for 25 Neo4j statements/spans total) and POST
// /api/v0/relationships/edges under ESHU_API_RELATIONSHIPS_EDGES_COMPUTE
// (eshu-hq/eshu-api#434, running bounded source-label-anchored concrete
// edge slices with keyset cursor pagination — cursor, has_more,
// next_cursor — and LIMIT $limit: 0 Neo4j statements on validation errors,
// empty scoped grants, or source_tool filters on non-source_tool verbs;
// otherwise 1 Neo4j Run per request for single-anchor verbs including
// SATISFIED_BY and READS_REMOTE_STATE and for multi-anchor DEPENDS_ON via
// a single CALL { ... UNION ALL ... } statement over (:Repository) and
// (:Workload), or 2 Neo4j Run calls when an unscoped, unfiltered initial
// or non-null continuation CALLS indexed probe returns <= limit rows and
// falls back to the complete query to preserve null-anchor rows). Both
// lanes run with DB: nil (zero PostgreSQL connections, zero poolbudget
// delta) and GraphDriven: false through
// QueryRunner.WithSpanName("relationships graph read") behind the runtime
// write-token scanner below and join the recorded-statement scanner corpus
// in api/relationships_compute_test.go. Dark merge needs no live consent
// (flag OFF opens nothing); live flag-ON enablement of
// ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE or
// ESHU_API_RELATIONSHIPS_EDGES_COMPUTE requires recorded owner sign-off
// extending the shared ESHU_API_GRAPH_READ_* credential scope (QA-only
// unless production is explicitly granted), and the Community caveat
// above still holds (ops-prod needs its own Community user first).
//
// The shared credential is also wired (dark by default) for the
// dual-store live Kubernetes reads at go/coreserve v0.9.14
// (eshu-hq/eshu#12426, docs/decisions/kubernetes-census.md): under
// ESHU_API_KUBERNETES_COMPUTE, GET /api/v0/kubernetes/topology/{object_id}
// (uid-anchored per-hop topology statements) and the repo_id filter on
// GET /api/v0/kubernetes/resources and /api/v0/kubernetes/resources/summary
// (the two GitOps repo-binding statements) run through
// QueryRunner.WithSpanName("kubernetes graph read") behind the runtime
// write-token scanner below. The graph is optional for that lane: with
// the opt-in absent the PostgreSQL-only reads still serve and those
// three answer core's 503. An observability-only boot
// never reads this package's config. Dark merge needs no live consent
// (flag OFF opens nothing); live flag-ON enablement requires recorded
// owner sign-off extending the shared ESHU_API_GRAPH_READ_* credential to
// these routes (QA only unless production is explicitly granted), and the
// Community caveat above still holds.
//
// Every session is AccessModeRead, but that is defense in depth only: the
// Neo4j Go driver manual states "There is no security guarantee that a
// write query submitted in read mode will be rejected." What this package
// adds on top is a closed door in front of the driver:
//
//   - Exact-statement allowlist (delta Runner): Runner.Run accepts only
//     the byte-exact apilib DeltaUnionGraphFilesCypher constant and only
//     its single repo_id parameter (one non-empty string). Anything else
//     is refused before the driver is touched (statement.go). A test pins
//     the reviewed statement text, so an apilib bump that changes it needs
//     a reviewed re-pin.
//   - Runtime write-token scanner (impact QueryRunner): the pinned impact
//     handlers render library-controlled templates whose byte set is not
//     finite (closed-set fragments, clamped integers, generated unions),
//     so no exact allowlist can name them. Every QueryRunner statement is
//     scanned at runtime before any session opens (cypher_scan.go): data-
//     write clauses, schema/security/admin heads, LOAD CSV, procedure
//     CALLs, and apoc./dbms. namespaces refuse with zero driver contact;
//     CALL { subqueries, Cypher 5 CALL () { and variable-scope
//     CALL (a, b) { subqueries (plain identifiers only; their bodies are
//     still scanned), and statement-internal start/stop variables pass.
//     On Community this scanner is the only in-process write barrier for
//     the QueryRunner, so it fails closed on scanner doubt, never open.
//     The recorded-statement corpus in the api package records
//     statements from the real handlers for all 13 impact operations
//     over shaped rows (shared-key requests), including the
//     data-conditional legs those rows unlock, and the five secrets/IAM
//     posture-summary grant statements
//     (api/secretsiam_summary_corpus_test.go), and asserts each one
//     scans clean; statements behind PG-first legs and scoped-caller
//     variants render nothing there and are not proven (the census
//     Proof section names the closures).
//   - One lone driver importer: only this package imports the Neo4j
//     driver, and only driver.go inside it. Guard tests (guard_test.go)
//     fail CI if a second package imports it, if non-test code references
//     any driver member outside a closed read-only allowlist, if there is
//     more than one SessionConfig literal or it does not set AccessMode to
//     AccessModeRead, or if there is more than one NewSession call site.
//     They also fail if the allowlisted statement ever contains a
//     write-capable Cypher token (see cypher_scan_test.go). QueryRunner
//     needs no new driver surface: one NewDriverWithContext site remains,
//     in the shared newDriverFactory helper both openers use.
//   - Per-attempt READ-mode session. The delta Runner's required caller
//     deadline is further bounded by ReadTimeout (core's per-statement
//     budget), which also sets the server transaction timeout (runner.go).
//     QueryRunner derives the same 10 s bound itself, as core's reader
//     does, because impact handlers pass the bare request context.
//   - One dedicated driver pool sized by an explicit budget, with one cap
//     on in-flight statements per replica equal to the pool, shared by
//     both runners through Source, so nothing ever queues on the driver
//     (budget.go, runner.go, query_runner.go). Admission on that one
//     semaphore is deliberately mixed (#424 bounded-wait ruling (c),
//     superseding the L1 "fail-fast, never queue" for the impact lane
//     only): the delta Runner stays fail-fast — a full cap is its
//     OverflowError at once — while QueryRunner waits for a slot inside
//     its own 10 s statement budget, before any session opens, exactly
//     as core queues on its driver pool under the same read context; a
//     leg that out-waits its budget answers the bridged deadline face.
//     The cap is per statement, not per route: the checker reads
//     repositories serially. A route that mounts the delta Runner must add
//     request-level admission around the store call, or a newcomer can
//     take the slot between two repositories and fail an in-flight walk
//     part-way; impact waiters never hold a slot while waiting, so they
//     cannot widen that window — the delta statement still fails fast
//     past them. Every graph consumer shares these slots: a runner
//     derived with WithSpanName or WithReadTimeout (the findings
//     lane through ForFindingsLane, the runtime-declarations lane
//     through ForRuntimeDeclarationsLane, the graph-entities lane
//     through ForGraphEntitiesLane, the Wave 2A cloud dual-store lane
//     for #203 and #204 under the "cloud graph read" span name, the
//     ecosystem lane through ForEcosystemLane, the Wave 2G workloads
//     dual-store lane for #314 and #315, the dual-store Wave 2D
//     investigations lanes #242/#243 through
//     WithSpanName(...), the Wave 2D images
//     lane for #231 and #232 under the "images graph read" span name,
//     the Wave 2E relationships lanes for #433 and #434 under the
//     "relationships graph read" span name, and the entities compute lane under
//     ESHU_API_ENTITIES_COMPUTE through ForEntitiesLane) is a copy over
//     the same semaphore, so impact, repositories, findings,
//     runtime-declarations, graph-entities, services, cloud ("cloud
//     graph read"), ecosystem, workloads, investigations, images
//     ("images graph read"), relationships ("relationships graph read"),
//     and entities statements queue on each other, and the delta-union
//     Runner (and the status runner derived from it,
//     Runner.StatusRunner) fails fast against all of them, inside the
//     one per-replica cap.
//
// # Configuration
//
// The lane reads only its own environment names (config.go); the legacy
// NEO4J_* variables and ESHU_GRAPH_BACKEND never count as consent, and
// the loader fails closed when the opt-in is set while the graph backend
// is not neo4j. The password never appears in an error, a span, or any
// fmt rendering of Config.
//
// # Errors
//
// Classification consults the caller (parent) context first on
// QueryRunner, as pinned core's reader does: an expired plain caller
// deadline returns the raw context.DeadlineExceeded and a caller cancel
// returns the raw context.Canceled (matching core's neo4j_read_policy.go);
// only the runner's own per-statement budget, core's bounded graph-read
// budget, or a server-side timeout is the bridged deadline verdict
// (CoreGraphError, 504). For the delta Runner (and after the parent
// check on QueryRunner), classification consults the read context before
// the driver error so an expired read context is the deadline verdict
// and a canceled one stays a cancel, because the driver's connectivity
// error does not unwrap to the context error. Then
// connectivity and retryable server failures map to the unavailable
// verdict and are retried once on a fresh session (deadline, cancel, and
// failed reads are never retried); Neo.* transaction timeouts map to the
// deadline verdict; everything else is the failed verdict. The session
// layer classifies into a neutral ReadError (errors.go, driver.go); the
// delta Runner re-faces it as the apilib verdict sentinels (runner.go)
// while QueryRunner re-faces the same verdict as the bridged core
// sentinel text core's handlers classify by (CoreGraphError,
// query_runner.go — coreserve v0.6.2 exports no core sentinel to compare
// against, so the bridge matches by exact text until a pin exports one).
// Errors carry only a closed reason label and the Neo.* status code,
// never driver message text, which can quote hosts or credentials; the
// bridged face renders Error() as exactly the core public text because
// wrapped handler chains can reach the client with it.
package graphread
