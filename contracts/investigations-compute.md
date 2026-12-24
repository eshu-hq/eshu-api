# Investigations family local compute (dark)

Contract and proof summary for the Wave 2D `investigations` routes
(`eshu-hq/eshu-api#240`, `#241`, `#242`, `#243`; epic `#69`). Design and
census record: `docs/internal/decisions/investigations-census.md`.

Status: merged dark (all four `ESHU_API_INVESTIGATIONS_*_COMPUTE` flags
default OFF); live enablement gated on the pre-live checks below.

## Scope

Four per-route flags (`1` or `true`, case-insensitive, trimmed; default
OFF), plus their `/api/v1/...` aliases, `HEAD` requests, and
trailing-slash `404` twins:

- `ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE` ->
  `GET /api/v0/investigations/deployable-unit/packet` (`#240`, `d4ReadGate`,
  PG-only via shared `internal/evidenceread`)
- `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` ->
  `GET /api/v0/investigations/drift/packet` (`#241`, `driftReadGate`,
  PG-only via `internal/findingsread`)
- `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` ->
  `GET /api/v0/investigations/services/{service_name}` (`#242`,
  `entityReadGate`, dual-store via `internal/impactread` + `internal/graphread`)
- `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` ->
  `GET /api/v0/investigations/supply-chain/impact/packet` (`#243`,
  `packetReadGate`, dual-store via `internal/supplyread` + `internal/graphread`)

Zero frozen wave tables (`d4Wave`, `driftWave`, `entityWave`, `packetWave`)
are modified, and `+0` new primary-line `poolbudget` terms are added.

## Behavioral contract

1. **Flag OFF (default):** the shared-key leg runs the route's terminate
   handler, which since ADR-0002 Phase P8 (`#818`) fails closed with the
   locally written 503 (the wave gates keep their ingress separation, but
   there is no core forward). Neither `evidenceReaderFor`, `findingsReader`, `impactReader`,
   `supplyChainReader`, nor `graphReadRuntime` is called for any OFF lane.
2. **Flag ON — Auth matrix (via untouched wave gates):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     (`coreserve v0.9.2`) with zero core-origin HTTP calls (`via="native"`,
     `outcome="local_ok"`, `core_latency_ms=0`).
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at the wave
     gate with zero core contact (post-P8 there is no relay leg),
     never entering the local investigations mux.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     externally answered with dest `401` at the wave gate (`d4ReadGate`,
     `driftReadGate`, `entityReadGate`, `packetReadGate`) with zero core
     contact and zero local handler calls. With empty server
     `ESHU_API_KEY`, boot also logs missing `"enforcement source (shared
     key)"` and leaves the lane unwired without opening stores, so local
     `503 backend_unavailable` (`details.reason="unconfigured"`) is
     defense-in-depth only on direct terminal calls bypassing the wave
     gate.
3. **Strict readiness gates (zero boxed-nil / nil-Inner panics):**
   - `#240` (`dbReady`) and `#241` (`dbReady`): require a non-nil probed
     `*sql.DB` before constructing `coreserve.NewCoreServeMux`. Unset DSN,
     failed probe, or nil reader/DB returns missing so the lane fails
     closed with permanent local `503 backend_unavailable`
     (`details.reason="unconfigured"`, no `Retry-After`, zero core contact).
   - `#242` (`dbReady && graphReady`) and `#243` (`dbReady && graphReady`):
     require both a non-nil probed `*sql.DB` and an open shared graph
     `QueryRunner` (parent-first caller-deadline default and route-specific span name
     `"investigations services graph read"` or
     `"investigations supply-chain graph read"`). If either store is
     missing/unready, the lane fails closed with permanent local `503`
     (no `Retry-After`, zero core contact).
4. **Boot validation and pool-budget contract:**
   - Non-blank `ESHU_QUERY_PROFILE` other than `"production"`, invalid
     reader DSN/config, invalid graph config (`#242`/`#243`), or cumulative
     primary-line budget overflow (checked automatically by
     `validateCurrentPrimaryLine()` after every `waveLaneWirer` returns)
     refuses boot cleanly without echoing secrets.
   - All four lanes pin `GraphDriven: false`, `Profile: "production"`,
     `ScopedTokenResolver: nil`, and `GovernanceAudit: nil`.
   - `#240`, `#241`, and `#242` pass an empty `Getenv` allowlist. `#243`
     passes `supplyChainGateGetenv`, forwarding ONLY
     `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` and
     `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED`.
5. **Request budget:**
   - Every local investigations call runs under `WaveComputeRequestBudget`
     (`30s`). Expiry before headers are written returns retryable `503`
     with `Retry-After: 1` (`details.reason="timeout"`); already-written
     responses pass through unchanged.
6. **`#69` shared-key identity-lookup / zero-audit carve-out:**
   - Excludes three edge cases from byte parity with core: identity store
     unavailable (`503` + `DecisionUnavailable`), other identity-store
     error (`401` + denial row), and shared key also issued as a scoped
     token.
7. **Graph-read consent scope (`#242`, `#243`):**
   - `#240` and `#241` are PG-only and never touch `ESHU_API_GRAPH_READ_*`.
   - Dark merge (flags OFF) of `#242` and `#243` needs no live consent
     (flag OFF opens nothing).
   - QA flag-ON enablement requires recorded owner sign-off extending the
     shared `ESHU_API_GRAPH_READ_*` credential to `#242` and `#243`
     (`internal/graphread/doc.go`).
   - Production remains blocked on a separate read-only Neo4j user
     (Community Edition has no roles, so any user can write) plus
     recorded production consent.
8. **Rollback:** unset the flag(s). No data migrates.

## Proof coverage

| Guarantee | Test |
|---|---|
| Init registration, all-OFF opens nothing, invalid `ESHU_QUERY_PROFILE` refusal, empty `apiKey` (unwired lane: `401` at wave gate externally, local `503` on direct terminal calls) and missing reader/graph fail-closed `503` with zero core calls and zero `#240`/`#241` nil panics, invalid/absent graph config refuses/skips before opening PG (`opens=0`), `#243` allowlist, lazy primary-line overflow refusal across all 4 routes | `cmd/eshu-api/investigations_boot_test.go` |
| Differential parity across `#240,#241,#242,#243` (200, 400, 404, `/api/v1/`, trailing-slash 404, `HEAD`, plain + envelope), `via="native"` / `outcome="local_ok"` / `core_latency_ms=0`, micro-benchmark | `api/investigations_parity_test.go` |
| Static AST zero-core (`AssertNoCorePath`), auth matrix (`401` keyless/junk/empty key plus foreign bearer & session cookie 401 with zero core contact, no relay post-P8), budget-expiry `503` + `Retry-After: 1`, `http.DefaultTransport` tripwire | `api/investigations_zero_test.go` |
| Wave seam flags, auth gates, and untouched sibling isolation | `api/wave_compute_goal69_test.go` |

## Pre-live enablement checks

Before turning any `ESHU_API_INVESTIGATIONS_*_COMPUTE` flag ON in a live
environment:

1. Provision the backing least-privilege PG reader role on the primary
   before setting its DSN (`evidenceread` for `#240`, `findingsread` for
   `#241`, `impactread` for `#242`, `supplyread` for `#243`).
2. Confirm `ESHU_QUERY_PROFILE` (unset or `"production"`),
   `ESHU_API_V0_SUNSET_DATE`, and (for `#243`)
   `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` and
   `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` match `core-api`.
3. Confirm the shared `ESHU_API_KEY` is absent from both the identity
   token table and `ESHU_SCOPED_TOKENS_FILE`, alerting is active on
   `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`,
   and the `#69` carve-out is accepted.
4. Record owner sign-off extending the shared `ESHU_API_GRAPH_READ_*`
   credential to `#242` and `#243` (`internal/graphread/doc.go`) before
   any QA flag-ON enablement; production remains blocked on a separate
   read-only Neo4j user plus recorded production consent.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
