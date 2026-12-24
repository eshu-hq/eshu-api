# Repository manifest dependencies census — design record for `GET /api/v0/repository/manifest-dependencies` (#268)

**Status** — Wave 2 dark-compute ownership implemented behind `ESHU_API_MANIFEST_COMPUTE` (default OFF). No flag is enabled on any deployment. Implements the Wave 0 Arbiter Ruling (Option 1): dedicated primary-pinned PostgreSQL reader pool (`internal/manifestread`), Wave 2 lane boot wirer (`cmd/eshu-api/manifest_dependencies_boot.go`), pinned `coreserve.NewCoreServeMux` local serving on shared-key requests, fail-closed local `503` on missing/incompatible prerequisites, and zero core-origin calls when ON.

**Pins** (`go.mod`):
- `github.com/eshu-hq/eshu/go/coreserve v0.8.2`
- `github.com/eshu-hq/eshu/go v0.0.0-20261204204624-96d23482bb2d`

All 21 core source and migration files backing this census are SHA-256 digest-pinned in `internal/manifestread/grants_pin_test.go`.

## 1. Route & P0 store class

| Route | Method | Capability | P0 Store Class | Graph Calls | Mutations |
| --- | --- | --- | --- | --- | --- |
| `/api/v0/repository/manifest-dependencies` (plus `/api/v1/repository/manifest-dependencies` alias) | `GET` | `manifest.dependencies.list` | `fact_records_collector` + `read_table:generation_retention_events` (PostgreSQL read-only) | None (`Graph: nil`) | None |

Core executes `manifest.Handler.listManifestDependencies` (`internal/query/manifest/handler.go`) through the versioned admission port `manifest.ManifestDependenciesReadAdmission` (`v0`) backed by `manifest.NewPostgresManifestDependencyStore(writer, instruments, logger)` (`internal/query/serve_router.go`).

## 2. Auth classes & carve-out

The route stays behind the existing G2 read wave gate (`api/g2_wave.go` + `api/wave_compute_terminal.go`):

| Caller credential | Flag OFF (default) | Flag ON + wired & ready | Flag ON + unwired / unready |
| --- | --- | --- | --- |
| Missing or malformed `Authorization` (`""`, `"Bearer "`, `"Basic ..."`) | Local `401` (zero core calls) | Local `401` (zero core calls) | Local `401` (zero core calls) |
| Foreign bearer token (scoped token / OIDC) or session cookie | Relay to core | Relay to core | Relay to core |
| Shared key (`AllScopes`) | Relay to core | Local `coreserve.NewCoreServeMux` (zero core calls) | Fail-closed local `503` `backend_unavailable` (`reason=unconfigured`, zero core calls; never falls back to relay) |

**Shared-key identity lookup carve-out:** Matching the content and D4 lanes, the local manifest mux runs with `Graph: nil`, `GovernanceAudit: nil`, `Getenv: func(string) string { return "" }`, `Profile: "production"`, and no scoped-token or browser-session resolver. Shared-key requests therefore skip core-api's scoped-token table pre-lookup and emit no read-authz governance audit rows. Parity excludes the three carve-out cases (identity store unavailable, identity store error, or shared key also issued as a scoped token). Before live enablement, confirm `ESHU_QUERY_PROFILE` is unset or `production` on both `core-api` and `eshu-api` (non-production values in `eshu-api` refuse boot when `ESHU_API_MANIFEST_COMPUTE` is ON).

## 3. Consistency & read-only semantics

- **Snapshot consistency:** `FactStore.ListActiveRepositoryManifestDependencyFacts` executes all up-to-seven SQL statements (active page, delta-overlay targets, derived base page, delta-union base resolution, retention prune probe, freshness lookup, delta-overlay inputs) inside a single `BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY` snapshot (`withDeltaOverlaySnapshot`), so active rows, base rows, and freshness metadata observe the same active generations without tearing.
- **Refusal-aware delta overlay:** If a delta-active repository's base generation is missing, retention-pruned, or lacks a `delta_generation` repository fact, core fails closed with `503 backend_unavailable` (`repository manifest dependency base generation unavailable`) rather than serving a partial delta-only page. If the retention prune probe itself fails transiently, core fails closed with `500` so the caller retries.
- **Primary pinning & read-only enforcement:** `internal/manifestread.Open` opens via `adminwrite.OpenPinnedWith` (`application_name=eshu-api-manifest-read`, forced `search_path=public`), refusing superusers (`ErrSuperuser`), standbys (`ErrNotPrimary`), and read-only primaries (`ReasonReadOnly`). Write refusal (`42501` on `CREATE`/`INSERT`/`UPDATE`/`DELETE`/`TRUNCATE`) rests strictly on the least-privilege PostgreSQL grants.
- **Request budget:** Bounded at `api.WaveComputeRequestBudget` (30 s outer bound; core handler also enforces `manifestDependenciesReadTimeout = 10 s`). Expiry answers retryable `503` with `Retry-After: 1` and `reason=timeout`.

## 4. Least-privilege grant manifest (`internal/manifestread.Grants`)

Suggested login role: `eshu_api_manifest_read` (`CREATE ROLE ... LOGIN NOSUPERUSER`, plus `GRANT CONNECT ON DATABASE <core>`).

Exact grants rendered via `coreserve.AdminMutationGrant.Statement`:

```sql
GRANT USAGE ON SCHEMA "public" TO "eshu_api_manifest_read";
GRANT SELECT (
  "collector_kind", "fact_id", "fact_kind", "fencing_token",
  "generation_id", "is_tombstone", "observed_at", "payload",
  "schema_version", "scope_id", "source_confidence", "source_fact_key",
  "source_record_id", "source_system", "source_uri", "stable_fact_key"
) ON TABLE "public"."fact_records" TO "eshu_api_manifest_read";
GRANT SELECT ("generation_id_hash", "scope_id_hash")
  ON TABLE "public"."generation_retention_events" TO "eshu_api_manifest_read";
GRANT SELECT ("active_generation_id", "scope_id")
  ON TABLE "public"."ingestion_scopes" TO "eshu_api_manifest_read";
GRANT SELECT (
  "activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha",
  "generation_id", "ingested_at", "is_delta", "observed_at",
  "scope_id", "source_commit_sha", "status"
) ON TABLE "public"."scope_generations" TO "eshu_api_manifest_read";
```

- **4 tables, 30 columns total** (`fact_records`: 16, `generation_retention_events`: 2, `ingestion_scopes`: 2, `scope_generations`: 10) plus `USAGE` on `public`. Zero custom PostgreSQL functions are executed and `eshu_schema_migrations` is never read.
- **Note on `scope_generations` column count:** Empirical inspection of all seven SQL statements plus the live request-time column-necessity sweep confirms strictly 10 columns are read (`deltaunionread`'s 9 columns plus `observed_at` for `repositoryManifestFreshnessQuery`); `trigger_kind`, `freshness_hint`, `superseded_at`, `payload`, `projection_write_started_at`, and `committed_lsn` are intentionally omitted.
- **Boot probe (`manifestread.Probe`):** Single-statement probe over world-readable `pg_catalog` OID joins (`has_schema_privilege(n.oid, 'USAGE')`, `has_column_privilege(rel.relid, a.attnum, 'SELECT')` — never `to_regclass('public.t')` or text-form privilege calls, satisfying PostgreSQL 18.7 schema-USAGE rules), enforcing real tables (`relkind IN ('r', 'p')`) and `fact_records.payload` type `pg_catalog.jsonb` (checking `typnamespace`).

## 5. Pool-budget impact (`internal/poolbudget`)

- Env vars: `ESHU_API_MANIFEST_READ_DSN` (secret, unread when flag OFF), `ESHU_API_MANIFEST_READ_MAX_CONNS` (default/min `2`, max `1000`).
- Pool name: `manifest_read` (`eshu_api_db_pool_*` gauges + connect-failure counter by closed reason; `"manifest read"` `postgresql/read` OTel store spans).
- Primary-line registration (`internal/poolbudget/primary.go`):
  - `ManifestReadDefaultMaxConns = 2` (18th primary-line consumer, opened after `service_catalog_read` in `applyWaveComputeLanes` via `reservePrimaryLinePool`, ahead of `correlations_read` 19th, `incident_read` 20th, `codeowners_read` 21st, and `compare_read` 22nd and final).
  - 18-term prefix `63` (`878 <= 1000` on `1 + 1`); full 22-term `PrimaryDefaultDemand()` is `71` per replica (`<= 124` share under the 2026-12-05 ops-qa standing-fleet census of 692, leaving `53` connections/replica spare).
  - Full 22-term demand across `1 + 1` surge replicas: `71 * 2 + 692 + 60 = 894 <= 1000`.
  - Full 22-term demand across `2 + 1` surge replicas: `71 * 3 + 692 + 60 = 965 <= 1000` (`71 <= 82` share).
  - Atomic boot validation pinned by `TestBootOpenOrderPinsPrimaryLineChecks/service-catalog_reader_before_manifest_reader` (`63 + 63 = 126 > 124` refuses boot and unwinds prior pools).

## 6. Hermetic parity & latency benchmark (`api/manifest_dependencies_parity_test.go`)

Measured via `CGO_CFLAGS=-std=gnu17 go test -run '^$' -bench 'BenchmarkManifestDependenciesLocalVsRelay' -benchmem -count=3 ./api/` (`linux/arm64`, 16 cores; excludes real PG and network time — isolates dest-side seam + real `coreserve.NewCoreServeMux` + `manifest.Handler` overhead against loopback relay):

| Leg | Run 1 | Run 2 | Run 3 | Bytes/op | Allocs/op |
| --- | --- | --- | --- | --- | --- |
| `Local` (flag ON, wired `coreserve` mux) | 31,233 ns/op | 33,479 ns/op | 31,422 ns/op | 41,280–41,286 B/op | 283 |
| `Relay` (flag OFF, loopback stub core) | 50,159 ns/op | 51,901 ns/op | 56,087 ns/op | 49,021–49,108 B/op | 128 |

Local median (`31.4 µs/op`) is ~39% faster and allocates ~16% fewer bytes than loopback relay before network RTT.

`TestManifestDependenciesZeroCoreDefaultTransport` confirms `0` calls on `http.DefaultTransport` and `0` core-origin hits during flag-ON serving.

## 7. Live PostgreSQL 18.7 proof

Executed against disposable `ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267ab5a509022df9319c77be365cef335adb71556c75f60f5360ee247e71` (`-race -count=1 -v`), registered in CI job `live-postgres` (no new job; frozen 25-job workflow preserved):

- `internal/manifestread` `TestManifestReadProbeLive` (**1.28s**):
  - Compatible role (`manifestread.Grants()` only) opens via `manifestread.Open` with `search_path=public`, non-superuser, primary, and probes `compatible`.
  - Withholding each of the 30 columns or `schema public` `USAGE` probes `incompatible` naming the exact missing piece (no PG 18.7 schema-permission query error).
  - Superuser (`ErrSuperuser`) and read-only primary (`ReasonReadOnly`) refused at connect.
  - Same-named view in place of `generation_retention_events` probes `incompatible` naming `table generation_retention_events`.
  - User domain `public.jsonb` over `text` on `fact_records.payload` probes `incompatible` naming `fact_records.payload`.
  - Dropped table probes `absent` naming only the absent table.
- `cmd/eshu-api` `TestManifestDependenciesLive` (**4.89s**, including `corebootstrap` 2.63s):
  - Real `eshu-api` boot flag-ON with least-privilege role serves non-empty `200` on full-generation repo (runtime=2, `include_dev_dependencies=true`=3, paginated `limit=1` with `next_cursor`), delta-active repo with superseded full base + `generation_retention_events` (overlaid `axios`), and unknown repo empty page — byte-for-byte identical to direct `coreserve.NewCoreServeMux`.
  - `400` and `401` denial parity verified with zero core-origin calls.
  - Least-privilege write refusal (`42501` on `CREATE TABLE` and `DELETE` across all 4 tables).
  - Full request-time column-necessity sweep (1.86s): withholding any single one of the 30 columns or `schema public` `USAGE` probes `incompatible` AND causes HTTP `500` on at least one of the full/delta requests when the probe is bypassed.
  - Flag-OFF forward rollback verified against live stub core.

## 8. Rollback

Unset `ESHU_API_MANIFEST_COMPUTE` (or set it to `0` / `false`) and restart `eshu-api`. With the flag OFF, `applyWaveComputeLanes` reads only the wave flags, never invokes `wireManifestCompute`, never reads `ESHU_API_MANIFEST_READ_DSN`, opens zero pools, and routes `GET /api/v0/repository/manifest-dependencies` back through the untouched G2 core forward byte-for-byte.
