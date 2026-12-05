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
  observability (`#246`, `docs/decisions/observability-census.md`) because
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
  prefix `65`); full 21-term `PrimaryDefaultDemand()` is `69` per replica
  across all `21` primary-line consumers (`69 <= 124` on ops-qa 1+1
  replicas, `55` spare; `890 <= 1000` on `1+1`, `959 <= 1000` on `2+1`).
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
