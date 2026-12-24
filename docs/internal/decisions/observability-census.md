# Observability coverage correlations read census (epic #69, Wave 2, #246)

Census record for `GET /api/v0/observability/coverage/correlations`
(`eshu-hq/eshu-api#246`), taken against `github.com/eshu-hq/eshu/go`
`v0.0.0-20261204204624-96d23482bb2d` and
`github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`.

Before Wave 2 local compute, the route terminated at the W8b-narrow wave gate
(`api/w8bnarrow_wave.go`) and forwarded to core-api. Wave 2 flips compute
ownership locally behind `ESHU_API_OBSERVABILITY_COMPUTE` (default OFF) while
keeping `w8bNarrowReadGate` untouched.

## Binding arbiter ruling (Wave 0 Option 1)

- **Vehicle**: `coreserve.NewCoreServeMux` at `v0.8.2`, wired through the
  Wave 2 lane registry (`cmd/eshu-api/correlations_boot.go` via
  `registerWaveLaneWirer(api.WaveLaneObservability, ...)`).
- **Shared reader pool**: `internal/correlationsread`, shared with kubernetes
  (`#244`, `docs/internal/decisions/kubernetes-census.md`) because both routes execute
  the identical active-fact join over the same 3 tables and 11 columns.
  - Env vars: `ESHU_API_CORRELATIONS_READ_DSN`,
    `ESHU_API_CORRELATIONS_READ_MAX_CONNS` (default/min `2`).
  - Pool label: `correlations_read`, suggested role
    `eshu_api_correlations_read`, `application_name`
    `eshu-api-correlations-read`.
  - Pool sharing: when both `ESHU_API_KUBERNETES_COMPUTE` and
    `ESHU_API_OBSERVABILITY_COMPUTE` are ON in one boot, the runtime opens
    one pool, runs one probe, and builds one `coreserve.NewCoreServeMux`
    shared by both lanes.
- **Per-section rollback**: `ESHU_API_OBSERVABILITY_COMPUTE` (default OFF)
  toggles `#246` independently of `ESHU_API_KUBERNETES_COMPUTE`.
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
| #246 | `GET /api/v0/observability/coverage/correlations` | PG only | `ObservabilityCoverageCorrelationReadAdmission` v0 (`ListObservabilityCoverageCorrelations`) | `internal/query/observability/coverage/handler.go`, `correlations.go` |

Router wiring: `internal/query/serve_router.go:376-380` builds
`ObservabilityCoverageHandler{Content: contentReader, Correlations: coverage.NewPostgresCorrelationStoreWithReadStore(reader), Profile: profile}`
over `CoreServeDeps.DB`.

**Unused `Handler.Content` confirmation**: `serve_router.go` populates
`Handler.Content`, but `internal/query/observability/coverage/handler.go`
never reads `h.Content`. `correlationsread.Grants()` grants zero privileges on
any `content_*` table, and `TestCorrelationsLive` proves `200 OK` responses
against PostgreSQL 18.7 under a role holding strictly those 11 column grants.

## PostgreSQL leg and grant manifest

`listObservabilityCoverageCorrelationsQuery`
(`internal/query/observability/coverage/correlations.go`) executes one
read-only `SELECT`:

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
  AND ($10 = '' OR fact.payload->>'source_class' = $10 OR fact.payload->'source_classes' ? $10)
  ...
ORDER BY fact.fact_id ASC
LIMIT $13
```

- `fact_kind`: `reducer_observability_coverage_correlation`
- Required query params: `limit` (`1..200`) and at least one scope anchor
  (`scope_id`, `provider`, `coverage_signal`, `observability_object_ref`,
  `target_uid`, or `target_service_ref`).
- Optional filters: `outcome`, `coverage_status`, `source_class` (matches both
  scalar `payload->>'source_class'` and JSONB array `payload->'source_classes' ? $10`),
  `resource_class`, keyset cursor `after_correlation_id`.
- Exact least-privilege grants (`internal/correlationsread/grants.go`):
  - `USAGE` on schema `public`
  - `SELECT (fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id)` on `public.fact_records`
  - `SELECT (active_generation_id, scope_id)` on `public.ingestion_scopes`
  - `SELECT (generation_id, scope_id, status)` on `public.scope_generations`
- Digest pin: `internal/correlationsread/grants_pin_test.go` pins every
  non-test source in `internal/query/observability/coverage`,
  `serve_router.go`, `querycontract/repository_authz*.go`, and migrations
  `001`–`003`.

## Pool budget and boot probe

- `internal/poolbudget/primary.go`: `CorrelationsReadDefaultMaxConns = 2`,
  shared with `#244` (zero additional pool connections for `#246`, 19th
  primary-line consumer via Wave 2 `reservePrimaryLinePool`, 19-term prefix
  `65`); full 22-term `PrimaryDefaultDemand()` is `71` per replica across
  all `22` primary-line consumers (`71 <= 124` on ops-qa 1+1 replicas, `53`
  spare; `894 <= 1000` on `1+1`, `965 <= 1000` on `2+1`).
- `internal/correlationsread/probe.go`: PostgreSQL 18.7 safe single-statement
  probe using world-readable `pg_catalog` OID joins
  (`has_schema_privilege(n.oid, 'USAGE')`,
  `has_column_privilege(rel.relid, a.attnum, 'SELECT')`), table `relkind IN
  ('r', 'p')` check, and `pg_catalog.jsonb` check on `fact_records.payload`
  (load-bearing for the `?` JSONB operator on `source_classes`).

## Proofs

- Package unit + digest pin + PG 18.7 live probe necessity/view/absent/refusal:
  `internal/correlationsread/*_test.go` (`TestCorrelationsReadProbeLive`).
- Wave boot wiring, shared-pool memoization, independent flip/rollback, and
  fail-closed 503s: `cmd/eshu-api/correlations_boot_test.go`.
- End-to-end live PostgreSQL 18.7 differential parity against direct
  `coreserve.NewCoreServeMux` (filtering including JSONB `source_classes ?`,
  pagination, exclusions, denials, independent flag flips, shared pool, zero
  `content_*` grants): `cmd/eshu-api/correlations_live_test.go`
  (`TestCorrelationsLive`).
- Hermetic differential parity, `400`/`401`/`403`/`503` denial shapes, zero
  core-origin calls (`http.DefaultTransport` tripwire), and benchmarks:
  `api/correlations_parity_test.go`.

## Note at coreserve v0.9.14 (parent 5bbb7e7a89bd)

The shared correlations mux carries the shared graph runner when
`ESHU_API_KUBERNETES_COMPUTE` is on and `ESHU_API_GRAPH_READ_*` is set
(`docs/internal/decisions/kubernetes-census.md`, "Re-census at coreserve v0.9.14").
`GET /api/v0/observability/coverage/correlations` still reads no graph, and
an observability-only boot never reads the graph-read config, so this
lane's `Graph` stays nil. The shared role's census grows by the 22-column
`kubernetes_live_objects_current` row (4 tables / 33 columns); an
observability-only deployment must still grant it, because one probe
judges the whole shared census.
