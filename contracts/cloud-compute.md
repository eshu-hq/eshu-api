# Cloud family local compute (dark)

Contract and proof summary for the four `cloud` family routes
. Design and
census record: `docs/internal/decisions/cloud-census.md`.

Status: merged dark (all four flags default OFF); live enablement gated
on the pre-live checks below.

## Scope

Four independently flag-gated routes (`1` or `true`, case-insensitive, trimmed; default OFF):

- `GET /api/v0/cloud/inventory` (`ESHU_API_CLOUD_INVENTORY_COMPUTE`, PG-only behind `w8bNarrowReadGate`)
- `GET /api/v0/cloud/resources` (`ESHU_API_CLOUD_RESOURCES_COMPUTE`, dual-store PG + Neo4j behind `d4ReadGate`)
- `GET /api/v0/cloud/ssm-host-inventory` (`ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE`, dual-store PG + Neo4j behind `w8bNarrowReadGate`)
- `POST /api/v0/cloud/runtime-drift/findings` (`ESHU_API_CLOUD_RUNTIME_DRIFT_COMPUTE`, PG-only behind `driftReadGate`)
- Plus their `/api/v1/cloud/...` aliases, `HEAD` on GET routes, and
  trailing-slash `404` spellings.

## Behavioral contract

1. **Flag OFF (default):** the route's terminate handler fails closed
   with the locally written 503 (post-P8 there is no wave forward).
   Neither `internal/cloudread` nor `internal/graphread` opens
   for a cloud lane, and `ESHU_API_CLOUD_READ_*` env vars remain unread.
2. **Flag ON — Auth matrix (via untouched wave gates):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     with zero core-origin HTTP calls (`via="native"`, `outcome="local_ok"`, `core_latency_ms=0`).
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at the wave
     gate with zero core contact (post-P8 there is no relay leg),
     never touching the local cloud mux.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     dest `401` with zero core contact.
3. **Strict readiness guards (fail-closed `503`):**
   - and require `dbReady`: unset `ESHU_API_CLOUD_READ_DSN` or
     non-compatible boot probe returns permanent local
     `503 backend_unavailable` (`details.reason="unconfigured"`, no `Retry-After`, zero core contact — never falls back to relay, never calls `coreserve` with `DB == nil`). An empty server `ESHU_API_KEY`
     yields `401` externally at the wave gate, with the local
     `503 backend_unavailable` applying only to direct terminal calls.
   - and require `dbReady && graphReady`: missing Neo4j
     config (`ESHU_API_GRAPH_READ_URI`) fails closed local `503` on
     and without affecting or, preventing
     boxed-nil `500` and silent active-facts-only downgrade.
4. **Strict `Getenv` allowlist & `GraphDriven: false`:**
   -, and receive an empty `Getenv` allowlist.
   - receives a 3-variable allowlist forwarding ONLY
     `ESHU_SSM_HOST_MAX_CAPTURE_AGE`,
     `ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW`, and
     `ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE` so unset bounds match
     core's `503 read_model_unavailable` and set bounds match core's host
     freshness rules.
   - `GraphDriven: false` prevents background goroutine startup.
5. **Request budget:**
   - Each local call runs under `api.WaveComputeRequestBudget` (`30s`).
   - Budget expiry before headers are written answers retryable `503` with
     `Retry-After: 1` (`outcome="local_retryable_503"`).
6. **Boot, shared pool, and `poolbudget` contract:**
   - Enabling any subset of the four flags opens at most ONE shared
     `internal/cloudread` pool (`cloud_read_pool` closer, `PoolName = "cloud_read"`, store span `"cloud read"`, `DefaultMaxConns = 2`, 24th primary-line consumer in `internal/poolbudget`, total 26-consumer default `79 <= 124`).
   - Non-blank `ESHU_QUERY_PROFILE` other than `production`, unparseable
     `ESHU_API_CLOUD_READ_DSN`, `ESHU_API_CLOUD_READ_MAX_CONNS` without
     DSN or out of range, invalid `ESHU_API_GRAPH_READ_*`, or primary-line
     budget overflow refuses boot cleanly without echoing secrets.
7. ** shared-key identity-lookup / zero-audit carve-out & QA-only graph consent:**
   - `ScopedTokenResolver: nil`, `GovernanceAudit: nil` (same three excluded core edge cases as prior compute lanes).
   - Shared `graphread` consent for and covers **the QA
     environment only** (production not granted).
8. **Rollback:** unset the target `ESHU_API_CLOUD_*_COMPUTE` flag(s). No
   data migrates.

## Proof coverage

| Guarantee | Test |
|---|---|
| Least-privilege 4-table / 26-column grants, PG 18 OID/relkind/jsonb probe, config redaction, span emission | `internal/cloudread/{config,grants,pool,pool_span,probe}_test.go` |
| 19-file upstream SHA-256 census pin at `coreserve v0.9.1` | `internal/cloudread/grants_pin_test.go` |
| Live PG 18 role probe, column necessity sweep, write/superuser/read-only refusals | `internal/cloudread/probe_live_test.go` (`live-postgres` CI) |
| Boot wirers, single shared pool across 4 flags, strict readiness guards, profile/DSN/graph/budget refusals, SSM bounds allowlist parity | `cmd/eshu-api/cloud_boot_test.go` |
| Differential parity across, (200, 400, 503 unset SSM bounds, HEAD, `/api/v1/`, trailing-slash 404, plain + envelope) | `api/cloud_parity_test.go` |
| Zero core-origin hits, `via="native"` / `outcome="local_ok"` / `core_latency_ms=0`, 401 auth matrix (foreign credentials 401, no relay post-P8), budget-expiry `503 + Retry-After: 1`, dispatch micro-benchmark | `api/cloud_zero_test.go`, `api/wave_compute_goal69_test.go` |

## Pre-live enablement checks

1. Provision `eshu_api_cloud_read` with `internal/cloudread.Grants` on
   the primary before setting `ESHU_API_CLOUD_READ_DSN`.
2. Match `ESHU_QUERY_PROFILE` (unset or `"production"`),
   `ESHU_API_V0_SUNSET_DATE`, and all three
   `ESHU_SSM_HOST_MAX_*` variables with `core-api`.
3. Complete the shared-key carve-out checks (owner acceptance, shared key hash absent from identity token table and `ESHU_SCOPED_TOKENS_FILE`, alerting confirmed on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`).
4. Keep and within the QA-only `graphread` consent scope
   until a separate production re-census and owner sign-off are recorded.

## Wire framing (post-P8)

Since ADR-0002 Phase P8 there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through `writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
