# Terraform Config-vs-State Drift Census (`#444`)

- **Issue**: `eshu-hq/eshu-api#444` (findings drive Wave 1 PR 2)
- **Route**: `POST /api/v0/terraform/config-state-drift/findings` (and `/api/v1/terraform/config-state-drift/findings` alias)
- **Pinned upstream**: `github.com/eshu-hq/eshu/go@v0.0.0-20261204204624-96d23482bb2d` (`go/coreserve v0.8.2`)
- **Flag**: `ESHU_API_TERRAFORM_DRIFT_COMPUTE` (`"1"` / `"true"`, trimmed, case-insensitive; default OFF)

## Classification & Transport Surface

`POST /api/v0/terraform/config-state-drift/findings` is **P0**: a read-only PostgreSQL query over active reduced drift findings (`fact_kind = 'reducer_terraform_config_state_drift_finding'`).

- **SQL writes**: zero.
- **SQL transactions**: zero.
- **Graph / Neo4j queries**: zero (`serve_router.go:206` passes `reader` — `db.ReadStore` via `pgstatus.NewSQLReadStore(deps.DB)` when non-nil — to `drift.NewPostgresFindingStoreWithReadStore(reader)`, receiving no graph handle).
- **Environment variables read inside the handler/store**: zero.
- **Query count per request**: 2 sequential read queries (`CountActiveFindings` `SELECT COUNT(*)`, then `ListActiveFindings` `SELECT fact_id, scope_id, generation_id, source_system, observed_at, payload ... ORDER BY fact.observed_at DESC, fact.fact_id ASC LIMIT $L OFFSET $O`).
- **Response formats**: `"application/json; charset=utf-8"` default, or `"application/eshu.envelope+json"` when `Accept: application/eshu.envelope+json`.
- **Trailing slash / subpath behavior**: `coreserve.NewCoreServeMux` returns `404` on `/api/v0/terraform/config-state-drift/findings/` and `/findings/*`; `w8aWave` twin registration preserves this parity on the local lane.

## Request & Error Semantics

- Body JSON fields (`internal/query/terraform/drift/handler.go`):
  - `scope_id` (required, must start with `"state_snapshot:"`; invalid JSON or invalid `scope_id` answers `400`).
  - `address` (optional exact filter on `fact.payload->>'address'`).
  - `outcome` (optional; validated enum `{"exact", "derived", "ambiguous", "unresolved"}`, invalid answers `400`).
  - `drift_kinds` (optional slice filtered via `fact.payload->>'drift_kind' IN (...)`).
  - `limit` (default `100`, clamped `1..500`), `offset` (`>= 0`, clamped).
- Store failures (`internal/query/terraform/drift/handler_tracing.go`):
  - Count error -> fixed HTTP `500` `"count Terraform config-vs-state drift findings failed"`.
  - List error -> fixed HTTP `500` `"list Terraform config-vs-state drift findings failed"`.
  - Upstream SQL driver messages / hostnames / credentials never reach HTTP responses.
  - Reader stale/timeout from `querycontract.WriteGraphReadError` answers `503` with `Retry-After`; client cancellation answers `499`.
  - Dest's 30 s `FindingsRequestBudget` expiry with nothing written by the library answers `503` with `Retry-After: 1` (`api/findings_lanes.go`).

## Tables, Columns, and Grant Ruling (`+0 conns`, `+0 grants`, `+0 roles`)

Upstream SQL (`internal/storage/postgres/terraform_config_state_drift_findings.go`):

| Object | Kind | Columns |
| --- | --- | --- |
| `public` | Schema (`USAGE`) | — |
| `public.fact_records` | Table (`SELECT`) | `fact_id`, `fact_kind`, `generation_id`, `is_tombstone`, `observed_at`, `payload`, `scope_id`, `source_system` |
| `public.ingestion_scopes` | Table (`SELECT`) | `active_generation_id`, `scope_id` |

Every schema and column required by `POST /api/v0/terraform/config-state-drift/findings` is already a strict subset of `iacGrants` (`internal/findingsread/grants_iac.go`) and `findingsread.Grants()`.

- **Connection pool**: rides the shared `internal/findingsread` pool (`ESHU_API_FINDINGS_READ_DSN`, `DefaultMaxConns: 2` via `ESHU_API_FINDINGS_READ_MAX_CONNS`, 12th primary-line term sharing the 124 per-replica budget, `"findings read"` store spans) -> **+0 connections**.
- **Database roles & grants**: reuses `eshu_api_findings_read` -> **+0 roles, +0 grants**.
- **Digest & subset pinning**: all 14 consulted upstream Go/SQL files are SHA-256 pinned in `internal/findingsread/grants_terraform_drift_pin_test.go` (`TestPinnedTerraformDriftSources`, `TestTerraformDriftGrantsSubsetOfIaCGrants`).

## Critical Nil-DB & Graph Isolation Guards

1. **Never invoke `coreserve.NewCoreServeMux` when DB is unready**:
   In upstream `go/coreserve` (`v0.8.2`), `assembleCoreRouterStores` leaves the read store `nil` when `deps.DB == nil`, and `drift.NewPostgresFindingStoreWithReadStore(nil)` returns a non-nil `*PostgresFindingStore` wrapping `&postgres.InstrumentedQueryer{Inner: nil}`. Calling that mux directly with a valid JSON body panics on nil `database.Inner.QueryContext`. Dest prevents this in `api.Server.serveFindingsLocalAs(w, r, true, true, false)` (`needsDB=true, needsGraph=false`): `s.core == nil`, `findingsLibrary == nil`, and `!findingsDBReady` all fail closed locally with `503` (no `Retry-After`) before the library mux is ever entered.
2. **Strict zero-Neo4j isolation (`findingsNeedsGraph`)**:
   `cmd/eshu-api/findings_boot.go` defines `findingsNeedsGraph(flags)` strictly as `flags.SecretsIAM || flags.IaC`. Booting with `ESHU_API_TERRAFORM_DRIFT_COMPUTE=1` opens ONLY the shared `findingsread` PostgreSQL pool, never reads `ESHU_API_GRAPH_READ_*`, never opens Neo4j, logs `"graph_ready":false`, and serves locally while `findingsGraphReady` is false.

## Auth Matrix & Shared-Key Identity-Lookup Carve-Out

The route keeps its `w8aWave` entry (`api/w8a_wave.go`) and untouched `w8aReadGate` (`api/w8a_terminate.go`):

| Credential | Flag OFF | Flag ON | Core hits (ON) |
| --- | --- | --- | --- |
| Missing / junk cookie | Local `401` | Local `401` | `0` |
| Foreign `Bearer` (scoped/OIDC) | Relay (`viaRelay`) | Relay (`viaRelay`) | `1` |
| `Cookie: eshu_session=...` / `__Host-eshu_session=...` | Relay (`viaRelay`) | Relay (`viaRelay`) | `1` |
| Shared key (`Bearer <APIKey>`) | Forward (`serveW8aTerminated`) | Local (`serveTerraformDriftFindingsLocal`) | `0` |

Shared-key callers carry `allScopes=true` directly into the pinned `coreserve` mux without calling core's identity store (`cmd/eshu-api/findings_identity_carveout_test.go`), matching sibling `findingsread` routes.

## Rollback

Unset `ESHU_API_TERRAFORM_DRIFT_COMPUTE` (or set it to `0` / `false`) and restart `eshu-api`. Zero database migrations or grant changes occur; traffic returns immediately to the byte-identical `w8aWave` core forward.

## Proof Checklist

- `internal/findingsread/grants_terraform_drift_pin_test.go`: `TestPinnedTerraformDriftSources`, `TestTerraformDriftGrantsSubsetOfIaCGrants`.
- `api/findings_lanes_test.go`: `TestFindingsFlagsParseLikeSiblings`, `TestFindingsSelectorFlipsExactlyTheFiveRoutes`.
- `api/findings_terraform_drift_test.go`:
  - `TestZeroCore_TerraformDriftClaim` (`AssertNoCorePath` on `Server.serveTerraformDriftFindingsLocal`)
  - `TestTerraformDriftProofRead` (`ProofRead`, 2 `findings read` `postgresql/read` spans on `200`, 0 on `401`)
  - `TestTerraformDriftProofPositiveControl` & `TestTerraformDriftOnUsesNoDefaultClient` (`http.DefaultTransport` tripwire)
  - `TestTerraformDriftFlagOffForwardsUnchanged` & `TestTerraformDriftFlagOnZeroCoreAndRelayPreservation`
  - `TestTerraformDriftNotReadyAndNilCoreNeverForwardOrPanic` (nil core, unready DB guarding nil-DB mux on exact and `/` twin, nil library, `dbReady && !graphReady`)
  - `TestTerraformDriftParityShapedAndValidation` & `TestTerraformDriftParityStoreFailureAndRedaction` (`""` & `application/eshu.envelope+json`, standalone & OFF/ON parity, `/api/v1/` alias)
  - `TestTerraformDriftDispatchOutcomes` (`local_ok`, `local_503`, `local_retryable_503`, `denied`)
  - `TestTerraformDriftDeadlineAndConcurrentSafe` (PG budget `500`, silent-library `503` `Retry-After: 1`, concurrent safety)
- `cmd/eshu-api/findings_boot_test.go`, `findings_graph_boot_test.go`, `boot_lane_refusal_boot_test.go`, `findings_identity_carveout_test.go`: boot refusal, label, and zero-Neo4j proofs.
- `cmd/eshu-api/findings_terraform_drift_live_test.go`: `TestTerraformDriftFindingsLive` against live PostgreSQL (`boot.build()`, unreachable core `127.0.0.1:1`, `America/New_York` TZ parity, relay & 401, store spans, missing DSN / weak role `503`, least-privilege read/write matrix across `readerPlanCacheModes`, and 10-column necessity sweep).
