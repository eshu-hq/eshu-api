# Kubernetes correlations read census (epic #69, Wave 2, #244)

Census record for `GET /api/v0/kubernetes/correlations` (`eshu-hq/eshu-api#244`),
taken against `github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`
and `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`.

Before Wave 2 local compute, the route terminated at the W8b-narrow wave gate
(`api/w8bnarrow_wave.go`) and forwarded to core-api. Wave 2 flips compute
ownership locally behind `ESHU_API_KUBERNETES_COMPUTE` (default OFF) while
keeping `w8bNarrowReadGate` untouched.

## Binding arbiter ruling (Wave 0 Option 1)

- **Vehicle**: `coreserve.NewCoreServeMux` at `v0.8.2`, wired through the
  Wave 2 lane registry (`cmd/eshu-api/correlations_boot.go` via
  `registerWaveLaneWirer(api.WaveLaneKubernetes, ...)`).
- **Shared reader pool**: `internal/correlationsread`, shared with
  observability (`#246`, `docs/internal/decisions/observability-census.md`) because
  both routes read the identical 3 tables and 11 columns.
  - Env vars: `ESHU_API_CORRELATIONS_READ_DSN`,
    `ESHU_API_CORRELATIONS_READ_MAX_CONNS` (default/min `2`).
  - Pool label: `correlations_read`, suggested role
    `eshu_api_correlations_read`, `application_name`
    `eshu-api-correlations-read`.
  - Pool sharing: when both `ESHU_API_KUBERNETES_COMPUTE` and
    `ESHU_API_OBSERVABILITY_COMPUTE` are ON in one boot, the runtime opens
    one pool, runs one probe, and builds one `coreserve.NewCoreServeMux`
    shared by both lanes.
- **Per-section rollback**: `ESHU_API_KUBERNETES_COMPUTE` (default OFF)
  toggles `#244` independently of `ESHU_API_OBSERVABILITY_COMPUTE`.
  OFF keeps the untouched W8b-narrow forward. ON without a configured DSN or
  compatible boot probe fails closed locally with `503` (`reason=unconfigured`)
  and zero core calls; it never falls back to relay.
- **Credential scope**: shared-key (`AllScopes`) serves locally; foreign
  bearers and session cookies relay explicitly at `w8bNarrowReadGate`;
  keyless and junk-cookie callers answer `401` with zero core calls.
- **`GovernanceAudit` / `Graph` / `Getenv`**: `GovernanceAudit` nil, `Graph`
  nil, `Getenv` closed to the empty set (handler reads zero env vars),
  `Profile` pinned to `"production"`.

## Route and store classification

| Issue | Method & Path | Store class | Pin surface | Handler / SQL source |
|---|---|---|---|---|
| #244 | `GET /api/v0/kubernetes/correlations` | PG only | `KubernetesCorrelationReadAdmission` v0 (`ListKubernetesCorrelations`) | `internal/query/kubernetes/handler.go`, `correlations.go` |

Router wiring: `internal/query/serve_router.go:363-366` builds
`KubernetesHandler{Correlations: kubernetes.NewPostgresCorrelationStoreWithReadStore(reader), Profile: profile}`
over `CoreServeDeps.DB`.

## PostgreSQL leg and grant manifest

`listKubernetesCorrelationsQuery` (`internal/query/kubernetes/correlations.go`)
executes one read-only `SELECT`:

```sql
SELECT fact.fact_id, fact.payload
FROM fact_records AS fact
JOIN ingestion_scopes AS scope
  ON scope.scope_id = fact.scope_id
 AND scope.active_generation_id = fact.generation_id
JOIN scope_generations AS generation
  ON generation.scope_id = fact.scope_id
 AND generation.generation_id = fact.generation_id
WHERE fact.fact_kind = $1
  AND fact.is_tombstone = FALSE
  AND generation.status = 'active'
  ...
ORDER BY fact.fact_id ASC
LIMIT $11
```

- `fact_kind`: `reducer_kubernetes_correlation`
- Required query params: `limit` (`1..200`) and at least one scope anchor
  (`scope_id`, `cluster_id`, `workload_object_id`, `namespace`, `image_ref`,
  or `source_digest`).
- Optional filters: `outcome`, `drift_kind`, keyset cursor
  `after_correlation_id`.
- Exact least-privilege grants (`internal/correlationsread/grants.go`):
  - `USAGE` on schema `public`
  - `SELECT (fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id)` on `public.fact_records`
  - `SELECT (active_generation_id, scope_id)` on `public.ingestion_scopes`
  - `SELECT (generation_id, scope_id, status)` on `public.scope_generations`
- Digest pin: `internal/correlationsread/grants_pin_test.go` pins every
  non-test source in `internal/query/kubernetes`, `serve_router.go`,
  `querycontract/repository_authz*.go`, and migrations `001`–`003`.

## Pool budget and boot probe

- `internal/poolbudget/primary.go`: `CorrelationsReadDefaultMaxConns = 2`
  (19th primary-line consumer via Wave 2 `reservePrimaryLinePool`, 19-term
  prefix `65`); full 22-term `PrimaryDefaultDemand()` is `71` per replica
  across all `22` primary-line consumers (`71 <= 124` on ops-qa 1+1
  replicas, `53` spare; `894 <= 1000` on `1+1`, `965 <= 1000` on `2+1`).
- `internal/correlationsread/probe.go`: PostgreSQL 18.7 safe single-statement
  probe using world-readable `pg_catalog` OID joins
  (`has_schema_privilege(n.oid, 'USAGE')`,
  `has_column_privilege(rel.relid, a.attnum, 'SELECT')`), table `relkind IN
  ('r', 'p')` check, and `pg_catalog.jsonb` check on `fact_records.payload`.

## Proofs

- Package unit + digest pin + PG 18.7 live probe necessity/view/absent/refusal:
  `internal/correlationsread/*_test.go` (`TestCorrelationsReadProbeLive`).
- Wave boot wiring, shared-pool memoization, independent flip/rollback, and
  fail-closed 503s: `cmd/eshu-api/correlations_boot_test.go`.
- End-to-end live PostgreSQL 18.7 differential parity against direct
  `coreserve.NewCoreServeMux` (filtering, pagination, exclusions, denials,
  independent flag flips, shared pool): `cmd/eshu-api/correlations_live_test.go`
  (`TestCorrelationsLive`).
- Hermetic differential parity, `400`/`401`/`403`/`503` denial shapes, zero
  core-origin calls (`http.DefaultTransport` tripwire), and benchmarks:
  `api/correlations_parity_test.go`.

## Re-census at coreserve v0.9.14 (parent 5bbb7e7a89bd)

`go/coreserve v0.9.14` (tag `9cca049a9c6d`, parent `5bbb7e7a89bd`, 498
migrations) adds three live Kubernetes reads (`eshu-hq/eshu#12417`,
`#12429`, mirrored by `eshu-hq/eshu#12426`). They ride
`ESHU_API_KUBERNETES_COMPUTE` and the same shared mux:

| Method & Path | Store class | Handler / SQL source |
|---|---|---|
| `GET /api/v0/kubernetes/resources` | PG, plus graph for `repo_id` | `internal/query/kubernetes/resources_handler.go`, `resources_sql.go` |
| `GET /api/v0/kubernetes/resources/summary` | PG, plus graph for `repo_id` | `resources_handler.go`, `resources_sql.go` (`BuildResourceSummaryQuery`) |
| `GET /api/v0/kubernetes/topology/{object_id}` | PG + graph | `topology_handler.go`, `topology_graph.go`, `topology_cypher.go` |

Each route is also served under `/api/v1`. An escaped `object_id`
(`%2F`) reaches core undecoded.

**Grant delta.** `internal/correlationsread.Grants` gains one row: column
`SELECT` on `kubernetes_live_objects_current` (migration 466). It covers
the 20 `liveObjectColumns` the list and lookup read, plus `environment`
(a list filter) and `node_instance_type` (a summary grouping). That makes
22 columns; the lane total is 4 tables / 33 columns.

```sql
GRANT SELECT (api_version, argocd_app, cluster_id, desired_replicas, environment,
  hostnames, image_refs, kind, labels, lb_hostnames, name, namespace,
  node_instance_type, node_name, object_id, observed_at, owning_repo_id,
  pod_phase, ready_replicas, scope_id, service_account, workload_id)
  ON TABLE public.kubernetes_live_objects_current TO eshu_api_correlations_read;
```

The other columns (`generation_id`, `fencing_token`, `uid`,
`group_version_resource`, `available_replicas`, `observation_source`,
`metadata_summary`, `updated_at`) are never read and stay ungranted.
`internal/correlationsread/probe_live_test.go` sweeps all 33 columns: it
revokes each one and confirms the probe names it.
`cmd/eshu-api/v0914_kubernetes_routes_combined_live_test.go`
(`TestImpactCombinedLive/v0914_kubernetes_routes`, live-impact job) serves all three
routes through the real boot over a role holding only these grants, on the
bootstrapped migration-466 schema and Neo4j. It covers the list, the
`repo_id` filter, both summary groupings, and topology with an escaped
slash on `/api/v0` and `/api/v1`, each byte-compared to a reference mux.
Revoking `environment` turns the `group_by=environment` summary into a 500.

**Graph.** At v0.9.14 (and expanded for fleet observability graph binding at
v0.9.18, `eshu#12237`) the mux is no longer graph-free.
`cmd/eshu-api/correlations_boot.go` asks the shared `graphReadRuntime`
when `ESHU_API_KUBERNETES_COMPUTE` or `ESHU_API_OBSERVABILITY_COMPUTE` is ON.
It uses `QueryRunner().WithSpanName("kubernetes graph read")` when kubernetes
compute is ON (or `"observability graph read"` when only observability compute
is ON), `GraphBackend: neo4j`, and passes an untyped nil when the opt-in is
absent. Core's `NewGraphReaders` checks `graph == nil`, so a boxed nil would
panic on the first topology read. Behaviour:

- **Graph present:** topology, `resources?repo_id=`, `resources/summary?repo_id=`,
  and fleet observability graph-bound filters (`repo_id`, `workload_id`,
  `pagerduty_service_id`) serve.
- **Graph absent:** those graph-backed reads answer core's own `503 backend_unavailable`;
  the PostgreSQL-only reads still serve, and the boot logs
  `correlations graph reads are unconfigured`.
- **Invalid graph config or failed open:** refuses the boot before the
  reader pool opens.
- **Observability-only boot (v0.9.18):** loads the optional graph-read config
  if set (for QA-authorized fleet observability binding) and degrades cleanly
  to an untyped nil when unconfigured.

Using the shared graph-read credential for these routes needs the same
recorded owner consent as the other graph lanes. It ships dark, and QA
flag-ON needs a recorded owner sign-off.

**Live enrichment.** Core attaches `live_kubernetes` (status `attached`
when the graph binds live objects and the keyed lookup succeeds) on four
answers, each served by a different eshu-api lane:

| MCP tool | Route | Lane |
|---|---|---|
| `investigate_resource` | `POST /api/v0/impact/resource-investigation` | impact (`internal/impactread`) |
| `trace_resource_to_code` | `POST /api/v0/impact/trace-resource-to-code` | impact |
| `trace_repo_to_infrastructure` | `GET /api/v0/repositories/{repo_id}/deployed-infrastructure` | repositories (`internal/repositoriesread`) |
| `get_service_story` | `GET /api/v0/services/{service_name}/story` | services (`internal/servicesread`) |

Each of those lanes gains the 20-column `kubernetes_live_objects_current`
row (`LookupLiveObjects` reads `liveObjectColumns` only).
`get_entity_context` (`GET /api/v0/entities/{entity_id}/context`) attaches
no live section at this pin: core's `GetEntityContext` never calls
`LiveKubernetes`. So `internal/entityread` gains no grant.

**Proofs.**

- `cmd/eshu-api/v0914_live_kubernetes_combined_live_test.go` boots the real
  binary on PostgreSQL 18 and Community Neo4j, with each lane on a role
  holding only its own census. It asserts `attached` on all four answers
  and byte parity with a reference mux.
  - Mutation check: dropping the k8s row from all three roles turns every
    leg red. The repositories and services boot probes fail closed with
    503. The impact probe drops the lane to graph-only, so no live section
    is attached.
- `cmd/eshu-api/correlations_boot_graph_test.go` pins the graph wiring.
