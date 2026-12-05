# Metrics Time-Series Compute Census (`eshu-api#245`)

- **Issue / Epic:** `eshu-hq/eshu-api#245` (`GET /api/v0/metrics/timeseries`, `/api/v1/metrics/timeseries` alias, `/api/v0/metrics/timeseries/` trailing-slash twin; Wave 2F, epic `eshu-hq/eshu-api#69`).
- **Arbiter Ruling / Vehicle:** Full dark-compute ownership behind `ESHU_API_METRICS_COMPUTE` (default OFF), served in-process via `coreserve.NewCoreServeMux` (`CoreServeDeps.Metrics`) registered on `api.WaveLaneMetrics` (`cmd/eshu-api/metrics_boot.go`).
- **Linked Parent Pin (`go.mod`):** `github.com/eshu-hq/eshu/go/coreserve@v0.9.0`, `github.com/eshu-hq/eshu/go/apilib@v0.5.0`, upstream `github.com/eshu-hq/eshu/go@v0.0.0-20261205165236-2a7f38a1b7d7`.

## 1. Route, Capability, Query Parameters, and Allow-List

| Operation | Alias / Twin | Capability | Env Flag (default OFF) |
| --- | --- | --- | --- |
| `GET /api/v0/metrics/timeseries` | `GET /api/v1/metrics/timeseries` (rewritten by `v1PrefixAliasMiddleware`), `GET /api/v0/metrics/timeseries/` (trailing-slash twin, `404` parity with core) | `platform_metrics.timeseries` | `ESHU_API_METRICS_COMPUTE` |

- **Query Parameters (`internal/query/metrics/handler.go`, `prometheus.go`):**
  - `metric` (required): closed allow-list of 8 logical metrics mapped to constant PromQL expressions:
    - `ingest_rate` (`facts/min`)
    - `queue_depth` (`items`)
    - `dead_letters` (`items`)
    - `graph_nodes` (`count`)
    - `graph_edges` (`count`)
    - `query_p50` (`ms`)
    - `query_p95` (`ms`)
    - `query_p99` (`ms`)
  - `window` (optional, default `24h`): positive Go or Prometheus duration, maximum `30d` (`720h`).
  - `step` (optional, default `30m`): positive Go or Prometheus duration, minimum `10s`.
  - **Sample bound:** `window/step` bounded to at most `2000` samples; violations answer `400 Bad Request` before any outbound Prometheus/Mimir request.

## 2. Store Class and Pool-Budget Impact

- **Store class:** External Prometheus/Mimir HTTP read only (optional) — **zero PostgreSQL pools, zero Neo4j drivers, zero `poolbudget` impact**.
- `CoreServeDeps.DB` is explicitly `nil`; `CoreServeDeps.Graph` is explicitly `nil`; `reservePrimaryLinePool` is never called.
- `CoreServeDeps.Getenv` is filtered to `func(string) string { return "" }`; `CoreServeDeps.Profile` is fixed to `coreserve.QueryProfile("production")`; `CoreServeDeps.GovernanceAudit` stays `nil`.
- OTEL providers are acquired or reused via `deps.waveTelemetry()` and passed into `CoreServeDeps.Instruments` (installing `WithMetricsAppender` and globals only when owned and after `NewCoreServeMux` succeeds).

## 3. Environment Variables and Boot Validation

| Variable | Read When | Semantics |
| --- | --- | --- |
| `ESHU_API_METRICS_COMPUTE` | Always (at `applyWaveComputeLanes`) | Default OFF; `"1"` or `"true"` (trimmed, case-insensitive) arms local compute. |
| `ESHU_QUERY_PROFILE` | Flag ON only | Must be empty or `"production"` (trimmed); any other value refuses boot before reading collector config or initializing telemetry. |
| `ESHU_COLLECTOR_INSTANCES_JSON` | Flag ON + non-empty `APIKey` only | Passed to `coreserve.NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient` to resolve the single enabled `prometheus_mimir` instance and target. |
| `ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID` | Flag ON + non-empty `APIKey` only | Optional disambiguator when multiple enabled `prometheus_mimir` instances exist in `ESHU_COLLECTOR_INSTANCES_JSON`. |
| `<target.token_env>`, `<target.tenant_id_env>` | Flag ON + enabled target only | Resolved by `coreserve` for `Authorization: Bearer <token>` and `X-Scope-OrgID: <tenant>` headers on outbound `query_range` calls. |

- **Flag OFF:** Reads zero collector/metrics or profile env vars, builds no HTTP client or mux, registers zero closers, and keeps byte-for-byte W8a core forward.
- **Invalid/Ambiguous Collector Config:** Refuses boot (`wireMetricsCompute` returns error). `sanitizeMetricsSourceError` maps every collector-inventory and URL parse error (including `*url.Error` carrying embedded credentials and unresolved `token_env`/`tenant_id_env` values) to fixed, secret-free error messages so bearer tokens, passwords, and raw JSON never appear in boot errors or logs.

## 4. Bounded Non-Redirect HTTP Client

When `ESHU_API_METRICS_COMPUTE` is ON, `newMetricsHTTPClient()` builds a dedicated `*http.Client` (never using `http.DefaultClient` or `http.DefaultTransport`) passed into `coreserve.NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient`:

- **End-to-end timeout:** `api.WaveComputeRequestBudget` (`30s`), matching the local Wave 2 lane context budget.
- **Redirect policy:** `CheckRedirect` unconditionally returns `http.ErrUseLastResponse`. Redirects (`3xx`) are never followed, preventing redirect-based SSRF boundary escapes and preventing `Authorization` / `X-Scope-OrgID` header leakage to alternate hosts; `PrometheusTimeSeriesSource.RangeQuery` rejects any status `>= 300`, and `metrics.Handler` answers its fixed `500` `"metrics query failed"` with zero upstream body/URL disclosure.
- **Transport bounds:**
  - `Proxy: nil` (ambient `HTTP_PROXY`/`HTTPS_PROXY` are never consulted).
  - `DialContext`: `Timeout: 5s`, `KeepAlive: 30s`.
  - `TLSHandshakeTimeout: 5s`, `ResponseHeaderTimeout: 10s`, `ExpectContinueTimeout: 1s`, `IdleConnTimeout: 60s`.
  - `MaxIdleConns: 16`, `MaxIdleConnsPerHost: 8`, `ForceAttemptHTTP2: true`.
  - `TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}`.
- **Shutdown cleanup:** When a target source is configured, `tr.CloseIdleConnections` is registered on boot drain (`metrics_http_client`). When no target is configured or resolution fails, `CloseIdleConnections` runs immediately and no HTTP closer is retained.

## 5. Unconfigured vs Configured Parity

| Env Posture (Flag ON, Shared Key Configured) | `NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient` | Local `coreserve.NewCoreServeMux` Behavior (Zero Core Calls) |
| --- | --- | --- |
| No enabled `prometheus_mimir` target (`ESHU_COLLECTOR_INSTANCES_JSON` unset/empty — matches live QA `eshu-core`) | `(nil, nil)` | Mounted with `Metrics: nil`. Valid `metric` answers core's exact `200 OK` with `points: []` (and in `application/eshu.envelope+json`: `truth.level: "fallback"`, `truth.freshness.state: "unavailable"`, `truth.freshness.cause: "missing_collector_completion"`). Missing/unsupported `metric` answers `400 Bad Request`. Trailing slash answers `404`. |
| Single enabled `prometheus` / `mimir` target | `(src, nil)` | Mounted with `Metrics: src`. Queries `<base_url>/<path_prefix>/api/v1/query_range` over the bounded non-redirect client (`200 OK` `fresh` when points exist, `200 OK` `building` on empty matrix, `400` on invalid metric/window/step/sample bound, fixed `500` `"metrics query failed"` on upstream HTTP `>= 300`, redirect, or transport failure). |
| Malformed JSON, ambiguous instances/targets, invalid provider, unresolved env ref, invalid/credentialed `base_url` | `(nil, err)` | Boot refused with sanitized secret-free error. |

## 6. Auth Classes (`w8aReadGate` + `authorizeW8aSharedKey`)

| Request Credential Class | Flag OFF | Flag ON (Wired, `APIKey` set) | Flag ON (Unwired / Unready, `APIKey` set) | Flag ON (Empty `APIKey`) |
| --- | --- | --- | --- | --- |
| Keyless / malformed bearer / junk non-session cookie | Local `401` (0 core calls) | Local `401` (0 core, 0 Prometheus calls) | Local `401` (0 core calls) | Local `401` (0 core calls) |
| Shared key (`Authorization: Bearer <API_KEY>`) | W8a core forward | Local `coreserve` mux (0 core calls) | Local fail-closed `503 backend_unavailable` (`reason: unconfigured`, 0 core calls) | Local `401` at `w8aReadGate` (direct handler `503` defense-in-depth, 0 core calls) |
| Foreign bearer token (scoped token / OIDC) | Explicit core relay | Explicit core relay (`w8aRelayExplicit`) | Explicit core relay (`w8aRelayExplicit`) | Local `401` at `w8aReadGate` (0 core calls) |
| Browser session cookie (`eshu_session` / `__Host-eshu_session`) | Explicit core relay | Explicit core relay (`w8aRelayExplicit`) | Explicit core relay (`w8aRelayExplicit`) | Local `401` at `w8aReadGate` (0 core calls) |
| Local authorizer deny (`allScopes == false`) | Local `403` | Local `403` (0 core, 0 handler) | Local `403` (0 core, 0 handler) | Local `401` at `w8aReadGate` (direct handler `403`) |

When `ESHU_API_METRICS_COMPUTE=1` and `APIKey == ""` at boot, `wireMetricsCompute` returns missing `["enforcement source (shared key)"]` without reading collector env vars or opening telemetry; `w8aReadGate` rejects callers with `401 Unauthorized` and `serveWaveComputeLocalAs` keeps local `503` fail-closed defense-in-depth.

### Shared-key identity-lookup carve-out and pre-live checks (#69)

Because `cmd/eshu-api/metrics_boot.go` mounts `coreserve.NewCoreServeMux` with `ScopedTokenResolver: nil` and `GovernanceAudit: nil` and `w8aReadGate` routes bearers matching `ESHU_API_KEY` directly to the local lane, no PostgreSQL identity-token lookup runs locally and zero governance-audit rows are appended. By contrast, `eshu-core` evaluates `ResolveScopedToken` before comparing the shared key. Parity for shared-key callers therefore excludes three behaviors by design:

1. **Identity store unavailable**: `eshu-core` answers `503` and writes a `DecisionUnavailable` governance-audit row; the local lane continues serving locally with zero audit rows.
2. **Other identity-store resolution error**: `eshu-core` answers `401` and writes a denial audit row; the local lane continues serving locally with zero audit rows.
3. **Shared key also issued as a scoped token**: `eshu-core` resolves and serves the request as that scoped principal; the local lane treats it as the shared-key principal.

**Pre-live enablement checks** (required before flipping `ESHU_API_METRICS_COMPUTE` on in any live environment):
- Confirm owner acceptance of the `#69` shared-key identity-lookup / zero-audit carve-out for this route.
- Verify the active shared key hash is absent from the PostgreSQL identity token table and the shared key value is absent from `ESHU_SCOPED_TOKENS_FILE`.
- Confirm operator alerting is active on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total` on `eshu-core`.
- Verify `eshu-core` runs `ESHU_QUERY_PROFILE` unset or `"production"` and `ESHU_API_V0_SUNSET_DATE` matches `eshu-api`.

## 7. Verification Evidence

- **Boot & Client Tests (`cmd/eshu-api/metrics_boot_test.go`, `-race -count=1`):**
  - `100.0%` statement coverage across every function in `cmd/eshu-api/metrics_boot.go`.
  - Proves flag-OFF zero collector env reads and core forward; flag-ON unconfigured `Metrics: nil` local parity with zero core hits; flag-ON configured Prometheus real range samples over `/api/v0` and `/api/v1` with dead core (`127.0.0.1:1`); trailing-slash `404` parity; `302 Found` redirect refusal (`0` redirect target hits, fixed `500`, zero secret leakage); `APIKey == ""` fail-closed; 12 invalid-config boot refusals with zero canary secret leakage; OTEL provider reuse and error propagation.
- **Differential Parity & Zero-Core Tripwire (`api/metrics_parity_test.go`, `-race -count=1`):**
  - Byte-for-byte parity (status, headers, normalized body) against standalone `coreserve.NewCoreServeMux` and flag-OFF core forward across plain JSON and `application/eshu.envelope+json` for both configured Prometheus (`200` fresh, `200` building, `/api/v1` alias, `404` trailing slash, `400` missing/unsupported/invalid range, fixed `500` upstream failure) and unconfigured `Metrics: nil` (`200` unavailable fallback, `/api/v1` alias, `400`, `404`).
  - `InstallCoreCallCounter` and `http.DefaultTransport` tripwire both stay at `0`.
- **Hermetic Benchmark (`go test -run '^$' -bench '^BenchmarkMetricsTimeSeriesLocal$' -benchmem -count=1 ./api`, `linux/arm64`):**

| Mode | Iterations | ns/op | B/op | allocs/op |
| --- | --- | --- | --- | --- |
| `local-unconfigured` (`Metrics: nil`, matches live QA) | `161,390` | `7,047` | `10,679` | `75` |
| `local-configured` (bounded client -> stub Prometheus) | `23,583` | `49,765` | `23,310` | `236` |
| `relay-configured` (flag OFF loopback relay -> stub Prometheus) | `14,233` | `83,465` | `66,012` | `340` |

## 8. Flag-OFF Rollback Procedure

1. Unset `ESHU_API_METRICS_COMPUTE` (or set it to `0` / `false`) and restart `eshu-api`.
2. `applyWaveComputeLanes` skips `wireMetricsCompute`, reads zero `ESHU_COLLECTOR_INSTANCES_JSON` / `ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID` env vars, builds no metrics HTTP client or mux, and restores the untouched W8a core forward byte-for-byte.
3. No schema changes, no poolbudget changes, and no sibling-route side effects exist.
