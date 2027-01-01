# kubernetes

## Purpose

Serves `GET /api/v0/kubernetes/correlations`: reducer-owned Kubernetes
workload correlations (workload to image and source digest). Also owns the
Postgres store the supply-chain runtime probe reads for current Kubernetes
workloads. See `doc.go` for the contract.

## Ownership boundary

Owns the route, its request validation, the correlation read model over
`reducer_kubernetes_correlation` facts, and the runtime workload inventory
store. The reducer that writes the facts
(`internal/reducer/kubernetescorrelation`), the supply-chain probe that calls
the inventory store (`internal/query/supply/chain`), and the MCP tool in
`internal/mcp/kubernetes` are outside this package.

This is not `internal/query/querycontract/kubernetes`, which holds the
Kubernetes selector contract other query families share. A file that needs
both imports one of them under an alias.

## Layout

- `handler.go` — `Handler`, `CorrelationResult`, limit and anchor
  validation, access scoping and paging.
- `correlations.go` — `WorkloadCorrelationStore`, `CorrelationFilter`,
  `CorrelationRow`, `CorrelationQueryer`, `PostgresCorrelationStore` and its
  SQL.
- `runtime_workload_store.go` — `PostgresRuntimeWorkloadStore` and
  `BuildRuntimeWorkloadQuery`.
- `capability.go` — `Capability` and `Support`, the single declaration of the
  `kubernetes.correlations.list` row.
- `handler_tracing.go` — this package's handler span seam.

## Dependencies

`internal/query/querycontract`, `internal/storage/postgres/facts/payload`
(exact-int64 fact payload decoding), `internal/query/supply/chain` (the probe port types and candidate budgets), `internal/query/tracing`, `internal/telemetry`.
`supply/chain` does not import this package, so there is no cycle.

## Telemetry

Span `telemetry.SpanQueryKubernetesCorrelations` per request, with
`http.route` and `eshu.capability` attributes, from the shared handler tracer.
Unchanged by the move.

## Gotchas / invariants

- The store interface is named `WorkloadCorrelationStore`, not
  `CorrelationStore`: `internal/mcp`'s route-serves-data registry matches store
  types by substring, and a bare `CorrelationStore` is a substring of every
  other family's correlation store type (`CICDRunCorrelationStore`, `CatalogCorrelationStore`, `ObservabilityCorrelationStore`,...).
- `internal/mcp/route_serves_data_registry_routes.go`,
  `route_serves_data_registry.go` and `route_serves_data_structural_test.go`
  pin this route's file paths and type names; a rename or file move here must
  update them.
- `kubernetes_runtime_workload_store_fairness_live_test.go` and the
  supply-chain runtime-probe performance pair stay in root: they wire root's
  `SupplyChainHandler` to this package's store.

## Move evidence

`kubernetes.go`, `kubernetes_correlations.go`,
`kubernetes_runtime_workload_store.go` and four of their tests moved here as
`handler.go`, `correlations.go`, `runtime_workload_store.go`,
`correlations_test.go`, `runtime_workload_store_test.go`,
`runtime_workload_store_bench_test.go` and
`runtime_workload_store_live_test.go` (`git mv`). Exported names dropped the
`Kubernetes` prefix the path now carries. Root forwarders became direct
`querycontract` and `supplychain` calls, and root's two unused
`supplyChainKubernetesRuntimeProbeMax*` constants were deleted.

## Failed reads

A failed store read on `GET /api/v0/kubernetes/correlations` answers the
fixed `list kubernetes correlations failed`, never the backend error text.
`querycontract.WriteGraphReadError` runs first (a stale or timed-out reader answers the retryable 503 with `Retry-After`), then
`tracing.WriteServerFailure`: `500` with the error on the handler span, or
`499` when the caller canceled the request.

## Related docs

- Remote validation: `specs/remote-validation-proofs.v1.yaml` (`prod-kubernetes-correlations`)

The correlation and runtime-workload stores expose `WithReadStore` constructors
that accept guarded query-only readers. The existing constructors preserve
legacy SQL callers.

## Live Kubernetes objects

- `resources.go` — `LiveObjectStore`, `ResourceFilter`, `ResourceRow`,
  summary and lookup types, filter validation.
- `resources_sql.go` — `BuildListResourcesQuery`, `BuildResourceSummaryQuery`
  and `BuildLookupLiveObjectsQuery`; the exact SQL the live EXPLAIN proof in
  `resources_plan_live_test.go` (with `resources_plan_live_fixture_test.go`)
  checks.
- `resources_store.go` — `PostgresLiveObjectStore`; reads use
  `pgx.QueryExecModeCacheDescribe` so each run gets a custom plan (a generic plan skips the trigram and GIN indexes).
- `resources_cursor.go` — opaque, versioned keyset cursor tied to a digest of
  the filter, so a cursor cannot be replayed against a different filter.
- `resources_handler.go` — `GET /api/v0/kubernetes/resources` and
  `/resources/summary`, `RepoLiveObjectBinder`. Both routes share one
  freshness policy (`applyLiveObjectObservedAtFreshness`): empty matches
  report `unavailable` (`no live kubernetes objects matched the filter`),
  non-empty matches with zero observation timestamps also report `unavailable`
  (`live kubernetes objects carry no observation timestamp`), and non-zero
  timestamps apply `querycontract.ApplyObservedAtFreshness` with
  `DefaultSnapshotStaleAfter` (24h) and `missing_collector_completion`.
- `enrich.go` — `LiveEnricher`, `LiveSection` and `GrantFromAccess`: the
  bounded live section other answers attach (the repository deployed-infrastructure trace first). One binding read plus at most one
  keyed lookup, `LiveEnrichmentMaxObjects` objects; errors come back with a
  `read_failed` section so callers keep their own answer.
- `enrich_target.go` — `LiveEnricher.ForGraphTarget`,
  `TargetLiveObjectBinder` and `TargetBindingCypherFor`: live objects that
  reach a CloudResource or DNSRecord through the bridges. One statement per
  bridge (uid seek, one typed reverse hop, label-restricted source); the
  closed `targetBridges` table is the only place a target label gains a key.
- `topology_hops.go`, `topology_rollup.go`, `topology_cypher.go`, `graph_grant.go`,
  `topology_graph.go`, `topology_handler.go` —
  `GET /api/v0/kubernetes/topology/{object_id}`: kind-to-label mapping, direct
  and fixed-length 1-/2-hop `OWNS_WORKLOAD` rollup hop tables with `rolled_up_from`
  attribution and per-section neighbor/withheld deduplication, the per-hop
  Cypher (`TopologyCypherFor`), the graph grant rules and parameters,
  `GraphTopologyReader`, and the repo binding Cypher (`RepoBindingCypher`).

Gotchas:

- `owning_repo_id` is not read from `kubernetes_live_objects_current` (its
  column is legacy and stays only for expand-contract). It comes from
  `kubernetes_live_object_ownership_current` (eshu migration 558, written by
  the Kubernetes topology reducer, one row per `(cluster_id, object_id)`), and
  every live-object read projects it only from there. `repo_id` unions that
  table's rows for the repository with the graph binding (`DEPLOYS_FROM`
  applications and their `SYNCS_RESOURCE` workloads), capped at
  `RepoBindingMaxObjects`; a capped binding adds a `repo_binding` omission.
  The grant runs inside both binding statements before `LIMIT`, so ungranted
  clusters neither evict granted objects nor mark the binding truncated.
- A `repo_id` outside the caller's grant reads nothing (`RepoBinding.NotGranted`):
  the handler skips the store, returns an empty exact page or summary under a
  `no_backend_read` truth with `repo_binding.not_granted`, and
  `ForRepository` returns `not_granted`. The store and both SQL builders gate
  it again (`repoReadable`, `errRepoNotGranted`), so a direct store caller
  cannot reach the owner arm either: the ownership rows of an ungranted
  repository would otherwise list objects to a caller whose scope merely
  contains them.
- `owning_repo_id` is redacted in SQL, not after the read: an all-scopes caller
  gets `COALESCE(own.owning_repo_id, '')`, a scoped caller gets the owner only
  when it is in the `$grant_ids` union (`ResourceGrant.grantIDs`, the exact SQL
  twin of `allowsID`, minus its whitespace trim: the reducer writes canonical
  ids, so SQL can only be stricter), else `''`. `TestOwnerRedactionMatchesAllowsID`
  pins the parity; `ResourceRow` JSON is unchanged.
- Topology grants run in Cypher, before each hop's `LIMIT`
  (`graph_grant.go`, `topology_cypher.go`). Each hop admits its neighbor by
  one `hopGrant` rule that mirrors `query/impact/ownership`; the withheld
  subquery reuses the same predicate, so `grant_filtered` is an exact count
  of distinct withheld neighbors, and `WITH a WHERE NOT $all_scopes` stops it
  before it expands for an unscoped caller. A CloudResource is admitted by
  the source cloud `scope_id` its canonical writers stamp, matched
  against the grant's scope ids only, as the Postgres cloud resource read
  model does, or by a granted `USES` owner. A node written before the stamp
  has no `scope_id` and needs the `USES` owner. The stamped scope is the
   owner-ledger winner's, so a caller granted only another observing
  scope does not see the node by scope. The DNSRecord `owning_repo_id` arm
  is live: the DNS reducer fills it from the target or zone AWS resource's
  `eshu:repo_id` tag.
  `reader_grant_live_test.go` and `reader_profile_live_test.go` in
  `storage/cypher/kubernetes/topology` pin both on Neo4j.
- The repo binding runs as two statements, not a `UNION`: NornicDB drops the
  second `UNION` branch.
- Every live-object read has one shape: a `MATERIALIZED` fence (`page`, or
  `bound` for keyed reads) that holds the browse or filter scan of
  `kubernetes_live_objects_current` with its `ORDER BY` and `LIMIT`, then the
  ownership table joined outside the fence, one primary-key probe per fenced
  row, and browse order re-applied. A `repo_id` list or summary and a keyed
  lookup first build a `keys` CTE (the ownership rows for `repo_id`, served by
  `(owning_repo_id, cluster_id, object_id)`, `UNION` the zipped `UNNEST`
  pairs of the graph binding; a lookup uses `SELECT DISTINCT` over the zipped
  pairs) and probe the objects table once per key. Both joins are
  `LATERAL (... LIMIT 1)` on purpose: at 52k objects and 20k owners the
  planner hashes the whole table with a sequential scan for a plain
  `LEFT JOIN` or `JOIN keys`, which costs the table size instead of the page or
  key count. A summary without `repo_id` joins nothing. Do not drop the fence
  or the `LIMIT 1`. `resources_plan_live_test.go` (gated on
  `ESHU_TEST_PG_DSN`) plans every shape with `EXPLAIN (ANALYZE, BUFFERS)` and
  fails on a sequential scan of either table; the shape tests in
  `resources_sql_test.go` and `resources_ownership_sql_test.go` pin the text.
  An all-scopes caller's `repo_id` cost grows with the repository's own rows
  plus bound keys; a scoped caller's grant filters inside each probe.
- Kinds with no graph label (ConfigMap, HPA, NetworkPolicy, PDB, PV) return
  the anchor and a `graph` omission instead of an error.
- An object id seen in more than one cluster without `cluster_id` answers
  409 `ambiguous`.
- Telemetry: spans `query.kubernetes_resources`,
  `query.kubernetes_resource_summary` and `query.kubernetes_topology`.
