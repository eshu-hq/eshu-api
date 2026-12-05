# Work-item evidence compute census (`GET /api/v0/work-items/evidence`, `#313`)

Status: Censused and implemented behind `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (dark by default).

## Surface & ownership

- Route: `GET /api/v0/work-items/evidence` (v0 canonical and v1 alias via `Server.Handler`).
- Flag: `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (`1` / `true`, trimmed, case-insensitive). Default OFF forwards byte-for-byte to core.
- Auth: `w8bNarrowReadGate` terminates valid shared-key callers locally, relays scoped/OIDC bearers and session cookies to core, and rejects keyless or junk-cookie callers locally with `401`.
- Graph dependency: None (`CoreServeDeps.Graph = nil`).
- Query profile: `ESHU_QUERY_PROFILE` must be empty or `"production"`; any other value refuses boot.

## Least-privilege Postgres role (`internal/workitemread`)

- Suggested role: `eshu_api_work_items_read` (`PoolName = "work_items_read"`, `DefaultMaxConns = 2`, `MinMaxConns = 2`).
- DSN / max conns: `ESHU_API_WORK_ITEMS_READ_DSN`, `ESHU_API_WORK_ITEMS_READ_MAX_CONNS`.
- Required grants (`internal/workitemread.Grants()`):
  - `USAGE ON SCHEMA public`
  - `SELECT (fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence) ON public.fact_records` (9 columns)
  - `SELECT (active_generation_id, scope_id) ON public.ingestion_scopes` (2 columns)
  - `SELECT (generation_id, scope_id, status) ON public.scope_generations` (3 columns)
- Boot probe (`workitemread.Probe`): verifies `public` `USAGE`, table `relkind IN ('r','p')`, exact 14 column `SELECT` privileges via `pg_catalog` OIDs, and `pg_catalog.jsonb` type on `fact_records.payload`; never queries `eshu_schema_migrations`.

## Primary-line pool budget

- Opens as the **15th** primary-line term after `contentReader` (`PrimaryDefaultDemand()` updated from `55 -> 59` across 16 consumers, `65` connections per replica spare on the `124` share).

## Upstream digest pins (`coreserve v0.8.2`)

Pinned in `internal/workitemread/grants_pin_test.go` against `github.com/eshu-hq/eshu/go@v0.0.0-20261204204624-96d23482bb2d`:
- `internal/query/workitem/{handler,sql,store,evidence,scope,page,read_kinds,state,capability,evidence_read_admission}.go`
- `internal/query/serve_router.go`
- `internal/storage/postgres/migrations/{001_ingestion_scopes,002_scope_generations,003_fact_records}.sql`
