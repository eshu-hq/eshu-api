# Telemetry reference: eshu-api

This is the canonical telemetry reference for `eshu-api`. It covers the
public probe and scrape endpoints, hand-rolled and OpenTelemetry
`/metrics` series, cohesive PostgreSQL pool budgets, canonical JSON logs,
W3C trace propagation, per-lane store spans, auth compute-lane budgets,
and graceful shutdown drain logs.

## Probe and scrape endpoints

All four endpoints are public (no credential), answer locally with no
backing-store dependency beyond the configured readiness check, and are
excluded from HTTP server instrumentation for `GET` and `HEAD` requests
(matched on the cleaned path, so unclean spellings such as `//metrics`
stay excluded). Such requests open no server span and record no
`http_server_*` metric, even when they carry a `traceparent` header. Any
other method on a probe path is traced like normal traffic (the router
answers `405`).

| Endpoint | Answers |
| --- | --- |
| `GET /health` | `200` with the service identity and served contract versions. Never reflects backing-store reachability. |
| `GET /healthz` | Exact alias of `GET /health`: same handler, same status, same body bytes. |
| `GET /readyz` | `200` while accepting traffic; `503` with a closed failure reason when a configured readiness check fails or the process is draining. Records one `eshu_api_readiness_total` row per verdict. |
| `GET /metrics` | Prometheus text exposition (`text/plain; version=0.0.4`): hand-rolled `eshu_api_*` series first, followed by the OTEL tail when providers are built. Without OTEL providers, the output is pinned byte-for-byte by `api/testdata/metrics_flag_off.golden`. |

## Hand-rolled `/metrics` signals

Every label uses a closed vocabulary. `family` comes from the bounded
prefix table in `api/family.go` (longest match wins; unmatched paths use
`other`), never from raw path parameters, so series cardinality stays
bounded.

| Instrument | Labels | Meaning |
| --- | --- | --- |
| `eshu_api_requests_total` | `family`, `class` (`2xx`–`5xx`, `unknown`) | Status mix per route family, including auth-gate `401`s. |
| `eshu_api_request_duration_seconds` | `family` | End-to-end API server latency per family. |
| `eshu_api_dispatch_total` | `family`, `via` (`native`, `relay`), `outcome` | Execution lane and outcome: `local_ok`, `local_error` (non-`503` 5xx including pre-write contained panics), `local_503`, `local_retryable_503`, `local_unknown_outcome_503` (auth write or login whose outcome is unknown after budget expiry; never carries `Retry-After`), `denied`. Mounted routes record `via="native"`; the `/api/` fallback catch-all records `via="relay"` with `outcome="local_503"` (`failure="unconfigured"`) for unmounted paths and `outcome="local_ok"` when it answers `405 Method Not Allowed` for a registered path under a disallowed method. Legacy `core_ok`, `core_503`, and `core_retryable_503` labels remain in the closed schema for compatibility and never emit in standalone mode. |
| `eshu_api_core_latency_seconds` | `family`, `via` | Legacy upstream latency histogram retained for schema compatibility (always observes `0` in standalone zero-relay mode; use `eshu_api_request_duration_seconds` for local duration). |
| `eshu_api_authorizer_total` | `family`, `decision` (`allow`, `deny`) | Family authorizer decisions across shared-key, scoped-token, OIDC, and session credentials. |
| `eshu_api_readiness_total` | `result` (`ready`, `not_ready`), `reason` (`none`, `unconfigured`, `connection_refused`, `timeout`, `other`, `draining`) | Readiness probe verdicts. `draining` is filed once graceful drain starts. Probes bypass the request chain, so this is the only series observing them. |
| `eshu_api_delta_union_checks_total` | `result` (`ok`, `bad_request`, `unconfigured`, `admission_rejected`, `graph_unavailable`, `graph_deadline`, `cap`, `client_canceled`, `failed`) | Local delta-union completeness checks. `admission_rejected` and `graph_unavailable` both return `503` with `Retry-After: 2`; this counter and the log line distinguish them. |
| `eshu_api_admin_mutation_lane_total` | `operation` (eleven ops in `api/admin_mutation_lane.go`), `result` (`ok`, `rejected`, `failed`, `unconfigured`) | Per-operation admin mutation outcomes (`admin` and `recovery` families each hold multiple mutations). |
| `eshu_api_terminal_failure_reads_total` | `operation` (`collector_failures_query`, `acknowledgements_query`), `result` (`ok`, `bad_request`, `denied`, `unconfigured`, `projection_not_current`, `client_canceled`, `failed`) | Local terminal-failure and acknowledgement reads. `projection_not_current` returns `500` (compare `eshu_dp_collector_instance_projection_not_current_rows`). |
| `eshu_api_content_library_panics_total` | `route` (seven content POST paths in `api/content_compute.go`) | Contained content-compute panics. Logs `content compute library panicked; contained` (`route`, `panic_type`, `stack`, never the panic value) and marks `eshu-api.content.local` error status. |
| `eshu_api_library_panics_total` | `route` (storeless compute paths in `api/library_panic.go`) | Contained storeless-compute panics. `http.ErrAbortHandler` passes through with zero panic telemetry; other panics log `local compute library panicked; contained` and mark `eshu-api.library.local` error status. |
| `eshu_api_audit_drops_total`, `eshu_api_audit_dropped_events_total` | none | Swallowed audit-append failures observed via the audit drop-observer hook. |

### Outcomes, panic containment, and synthetic error reasons

- `local_503` records an unconfigured or unready local lane (never
  carries `Retry-After`). `local_retryable_503` records a compute budget
  expiry before headers are written (`Retry-After: 1`) or a retryable
  library `503`. No outbound core HTTP relay exists.
- Shared non-content panic containment (`api/local_panic.go`) wraps local
  library dispatches: `http.ErrAbortHandler` passes through unlogged; any
  other panic logs `local compute library panicked; contained` (`family`,
  `panic_type`, `stack`, never the panic value). Pre-write panics answer a
  fixed `500` envelope and record `outcome="local_error"`; post-write
  panics abort with `http.ErrAbortHandler` without filing `local_error`.
- Locally synthesized errors carry closed `details.reason` values in both
  plain and negotiated-envelope shapes: `401` uses
  `authentication_required`, `403` uses `forbidden`, and local
  `503 backend_unavailable` uses `unconfigured` when a lane is
  unconfigured and `other` otherwise.
- Route families in `api/family.go` cover all mounted native read,
  mutation, admin, session, login (`oidc_login`, `github_login`,
  `saml_login`), setup, and `ask` endpoints (including SSE streaming on
  `POST /api/v0/ask` via `statusWriter.Unwrap` and
  `askStatusWriter.Flush`).

## OpenTelemetry tail, cohesive Postgres pools, and traces

When active compute lanes initialize `internal/otelsdk` providers, boot
builds an OpenTelemetry meter provider over a private Prometheus registry
and appends it after the hand-rolled series on `GET /metrics`. Every tail
series carries `service_name="eshu-api"` and `service_namespace="eshu"`
plus scope labels (`otel_scope_name`, `otel_scope_version`,
`otel_scope_schema_url`), with no Go runtime or process collectors added.

| Instrument | Labels | Meaning |
| --- | --- | --- |
| `target_info` | `service_name`, `service_namespace` | Always `1` while OTEL providers run. |
| `http_server_request_duration_seconds` | `http_request_method`, `http_response_status_code`, `http_route` | Bounded HTTP server request duration histogram (emitted after the first instrumented request). |
| `eshu_dp_*` | defined in `internal/telemetry` (scope `eshu/go/data-plane`) | Query, store, and admin-mutation instruments (`eshu_dp_gomemlimit_bytes`, `eshu_dp_postgres_query_duration_seconds`, `eshu_dp_collector_terminal_failure_acknowledgements_total`, `eshu_dp_reducer_requeue_total`, `eshu_dp_superseded_generation_fence_total`, `eshu_dp_recovery_scopes_skipped_total`, `eshu_dp_repository_retirements_total`, `eshu_dp_repository_retirements_purged_total`, `eshu_dp_auth_sign_in_policy_guardrail_total`). |
| `eshu_api_metrics_gather_errors_total` | constant labels only | Tail families a scrape failed to gather; healthy families still serve and one ERROR log (`eshu-api metrics scrape dropped OTEL families that failed to gather`) records the failure (capped at 2048 bytes). |
| `eshu_api_db_pool_{max_open,open,in_use,idle}_connections` | `pool` | `sql.DBStats` gauges per configured cohesive pool (`pg_read`, `pg_auth_write`, `pg_admin_write`, `pg_audit_write`). |
| `eshu_api_db_pool_waits_total`, `eshu_api_db_pool_wait_duration_seconds_total` | `pool` | Cumulative waits and wait time for a free pooled connection. |
| `eshu_api_db_pool_connect_failures_total` | `pool`, `reason` (`canceled`, `timeout`, `superuser`, `not_primary`, `read_only`, `auth`, `refused`, `dns`, `unavailable`) | Failed pool dials (pre-registered at `0` for every configured pool and reason; nine series per pool). Query-time errors such as SQLSTATE `42501` do not increment it. |
| `eshu_api_auth_audit_events_total` | `result` (`ok`, `error`) | Governance audit rows appended through the shared counted audit-pool decorator. Failed batches log `eshu-api auth audit append failed; the library dropped the events` at WARN (`events`, closed `reason`: `canceled`, `deadline`, `other`). |

### Cohesive PostgreSQL pools and connection budget

All PostgreSQL access uses four cohesive pools opened and probed once at
boot in `cmd/eshu-api/pgpools_boot.go`:

| Pool label | Environment variable | Default max open conns |
| --- | --- | --- |
| `pg_read` | `ESHU_API_READ_DSN` | `12` |
| `pg_auth_write` | `ESHU_API_AUTH_WRITE_DSN` | `6` |
| `pg_admin_write` | `ESHU_API_ADMIN_WRITE_DSN` | `4` |
| `pg_audit_write` | `ESHU_API_AUDIT_WRITE_DSN` (optional) | `2` |

Default per-replica primary-line demand is `22` connections (`24` with
`pg_audit_write`; `poolbudget.PrimaryDefaultDemand()` /
`PrimaryDefaultDemandWithAudit()`). Unset roles register no series.

Boot logs `pg pools configured` (INFO: `configured`, `per_replica_conns`)
followed by one probe line per configured role (`pg pool schema probe
passed` at INFO, or `pg pool schema probe did not pass; role lanes left
unconfigured` / `pg pool schema probe failed` at WARN, carrying closed
`role`, `verdict`, `missing`/`reason`, and `duration_ms`, never DSNs).
Admin mutation boots additionally log `admin mutation pools configured`
(INFO) and `admin mutation schema probe {passed,unknown,incompatible,failed}`
with migration counts; only `compatible` serves (`unknown`,
`incompatible`, and `failed` leave the route at local `503`
`unconfigured`). Storeless lanes open no Postgres pool, and graph-backed
lanes share `internal/graphread` `QueryRunner`.

### W3C trace propagation and HTTP server spans

`eshu-api` stitches inbound traces from callers such as `eshu-console`,
`eshu-mcp`, and `eshu-cli`:

- Boot installs `eshu-sdk/otel` `NewPropagator` (W3C `traceparent`,
  `tracestate`, and `baggage`) as the OpenTelemetry global propagator
  whenever a compute lane builds telemetry, even without an OTLP endpoint.
- `api/otel_http.go` wraps the handler chain outside the `/api/v1` alias
  rewrite while capturing the matched route pattern inside the mux. It
  opens one server span per non-probe request named
  `<method> <route pattern>` (for example
  `POST /api/v0/admin/work-items/query`) with the inbound remote parent
  and only bounded attributes (`http.request.method`, `url.scheme`,
  `http.route`, `http.response.status_code`). It never records raw paths,
  query strings, or headers (`url.path`, `url.query`, `url.full`,
  `user_agent.original`, `http.request.header.*`).
- A global tracer provider is installed only when
  `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or `OTEL_EXPORTER_OTLP_ENDPOINT` is
  set (gRPC only; any other `OTEL_EXPORTER_OTLP[_TRACES]_PROTOCOL` refuses
  boot). It runs with `sdktrace.WithoutPanicRecording()`, so panicking
  handlers never attach panic values as span exception events. Without an
  endpoint, the global tracer stays a no-op and no spans are exported.
- OTEL SDK errors (dead collector, dropped batch) log
  `eshu-api otel sdk error` at WARN.

## Canonical JSON logs and store spans

The process logger (`cmd/eshu-api` `initDefaultLogger`) installs Eshu's
canonical JSON logger (`telemetrycontract.NewLoggerWithWriter`) as
`slog.Default`. Stock `slog` keys `time`, `level`, and `msg` never appear.

| Field | Value |
| --- | --- |
| `timestamp` | UTC RFC 3339 with nanoseconds |
| `severity_text` | `DEBUG`, `INFO`, `WARN`, or `ERROR` |
| `message` | Log message |
| `service_name` | `eshu-api` |
| `service_namespace` | `eshu` |
| `component` | `api` |
| `runtime_role` | `api` |
| `trace_id`, `span_id` | Present when logged with an active span context |
| `severity_number` | OpenTelemetry severity number paired with `trace_id` (`INFO` is `9`) |

### Per-request log line and correlation IDs

Each dispatch logs one `api request` INFO line through the request context
carrying `method`, `family`, `via`, `status`, `status_class`, `outcome`,
`failure` (closed `503` reason: `connection_refused`, `timeout`,
`other`, `unconfigured`, `late_commit`, `outcome_unknown`, or empty),
`duration_ms`, `core_latency_ms`, `retry_after`, `correlation_id`, plus
canonical identity and active span `trace_id`/`span_id`.

`X-Correlation-ID` is independent of W3C trace context: `eshu-api` echoes
inbound `X-Correlation-ID` (or `X-Request-ID`) or mints one, returns it on
every dispatch response (never on probes), and never logs credentials,
request bodies, query parameters, cookies, or CSRF tokens.

### Lane logs and store spans

| Lane | Structured logs | Store spans |
| --- | --- | --- |
| Delta-union | `delta-union completeness check` (INFO) or `delta-union completeness check failed` (ERROR: closed `result`, `stage`, `reason`, `neo4j_code`, `sqlstate`, `scope_count`, `duration_ms`); boot logs `delta-union compute lane wired` | `postgresql/read` (`admin delta-union primary-check`, `active-generations`, `base-generations`, `facts`, `delta-paths`) + `neo4j/read` (`graphread.delta_union_graph_files`) |
| Admin mutations | `admin mutation lane request` (INFO `ok`, WARN `rejected`, ERROR `failed`/`unconfigured`: `operation`, `result`, `status`, `duration_ms`, `correlation_id`; never logs bodies, headers, idempotency keys, or reason text) | `postgres.exec` / `postgres.query` (`db.system`, `db.operation`, `eshu.store`) |
| Terminal-failure and acknowledgement reads | `terminal-failure read` (INFO) or `terminal-failure read failed` (ERROR/WARN with closed `operation`, `result`, `stage`, `reason`, `sqlstate`; `collector_kind` and `instance_id` only when matched/pinned; never logs scope IDs, work-item IDs, cursors, or backend text) | `postgresql/read` (`admin collector-failures primary-check`/`read`, `admin collector-acks primary-check`/`read`) |
| Findings, IaC, Terraform drift, AWS drift | Boot logs `findings compute lane wired` or missing-dependency ERROR; no extra per-query log | `postgresql/read` (`findings read`), `iac_management` spans, plus `neo4j/read` (`graphread.findings_graph_query`) for `posture-summary` and IaC resources |
| Code-flow, semantic search, content, work-items, service-catalog | Boot logs `semantic search compute lane wired` (or missing-dependency ERROR); bounded connector logs `postgres.store.error` on statement failure (withholding driver text for SQLSTATE class 22) | `postgresql/read` (`code-flow read`, `search read`, `work item read`, `service catalog read`) |
| Graph-backed read lanes | Unconfigured graph boots log `correlations graph reads are unconfigured` / `incident graph reads are unconfigured` at WARN | `neo4j/read` over shared `graphread.QueryRunner` (`graphread.impact_graph_query`, `graphread.graph_entities_query`, `graphread.ecosystem_query`, `graphread.entities_query`, `"relationships graph read"`, `"kubernetes graph read"`, `"incident graph read"`, `"cloud graph read"`, `"infra graph read"`, `"investigations services graph read"`, `"investigations supply-chain graph read"`, `"images graph read"`) |

### Collector inventory reconciliation

When `/api/v0/collector-readiness` (or `/api/v0/status/collector-readiness`)
reconciles `collector_counts.readiness_entry_count` against the rendered
promotion-proof entry list and detects drift
(`reconcileCollectorCountsWithEntries`), it annotates the active request span
with `eshu.collector_counts.readiness_drift` (`bool`),
`eshu.collector_counts.derived_readiness_entries` (`int`), and
`eshu.collector_counts.actual_readiness_entries` (`int`), and emits a
structured warn log `collector_counts readiness_entry_count diverged from
promotion proof entries` carrying `derived_readiness_entries` and
`actual_readiness_entries`.

## Auth compute lanes and request budgets

Auth compute lanes cover session reads (`auth-G2`: `browser_session`,
`session_list`, `profile`), admin reads (`auth-G3`), session/token
lifecycle (`auth-G4`), self-service credentials (`auth-G5a`), operator and
first-run setup writes (`auth-G5b`), admin identity and sign-in policy
writes (`auth-G6a`), provider-config writes/reads/probes (`auth-G6b`,
`auth-G6c`, `auth-G6d`), SAML metadata/login/ACS (`auth-G7a`), and
OIDC/GitHub login routes (`auth-G7b`).

- **Unmounted boot warnings:** When a lane is missing a required DSN,
  enforcement source, or guarded egress client, boot logs one WARN
  (`auth-<lane> routes are not mounted: ...` with `flag` and missing
  variable names, never values); its routes return local `503`
  `unconfigured` with no per-request WARN. Mounted waves appear on the
  library wiring INFO line (`auth_g5a_mounted` through `auth_g7b_mounted`,
  plus `auth_g6d_egress_guard` and `auth_g7a_saml_env`).
- **Governance audit counting:** Auth write, token-lifecycle, probe, and
  SAML ACS routes append governance audit rows on a bounded 500 ms
  request-independent context through the shared `pg_audit_write`
  decorator counted on `eshu_api_auth_audit_events_total`.
- **Secret redaction:** Auth lanes never read request bodies for
  telemetry; logs, spans, and metrics never record passwords, TOTP or
  recovery codes, OAuth codes/states, SAML assertions, `client_secret`,
  `sp_private_key`, `Set-Cookie`, `Referer`, `Location`, or CSRF tokens.
- **Read budget (`api.AuthG2RequestBudget`, 4 s):** Auth read lanes
  (`auth-G2`, `auth-G3`, `auth-G6c`, SAML metadata, G4 token list) enforce
  a 4 s deadline (below the 5 s pool connect timeout). If the library
  first writes after expiry, the lane drops headers and returns `503`
  `backend_unavailable` with `Retry-After: 1`, `details.reason="timeout"`,
  `outcome="local_retryable_503"`, and `failure=timeout`.
- **Write budget (auth-G4 writes, G5a, G5b, G6a, G6b, G6d):** Because a
  late write may have committed, a first write of `2xx` after the 4 s
  deadline passes through unchanged and records `outcome="local_ok"` with
  `failure=late_commit`. Any other late write (or none) answers `503`
  `backend_unavailable` with no `Retry-After`,
  `details.reason="outcome_unknown"`,
  `outcome="local_unknown_outcome_503"`, and `failure=outcome_unknown`
  (callers must verify before retrying).
- **Login budget (`api/auth_g7_budget.go`, auth-G7 login/ACS):** Widens
  the late-commit pass-through to `2xx` and `3xx` (preserving session
  cookies on login redirects) with `failure=late_commit`; any other late
  outcome returns `outcome="local_unknown_outcome_503"` with no
  `Retry-After`.
- **Background dial visibility:** After a stalled handshake,
  `eshu_api_db_pool_open_connections` and
  `eshu_api_db_pool_in_use_connections` can stay elevated while
  `database/sql`'s single background opener drains queued dials (up to
  pool ceiling times the 5 s connect timeout).

## Graceful shutdown drain logs

Shutdown drain emits closed-vocabulary JSON logs (never DSNs, keys, or
error text) and adds no metrics (readiness switches to `reason="draining"`
before listener close):

| Event | Level | Key fields and exit behavior |
| --- | --- | --- |
| `eshu-api drain started` | `INFO` | `signal` (`SIGTERM`, `SIGINT`), `inflight`, `readiness_delay_ms`, `drain_budget_ms` |
| `eshu-api drain complete` | `INFO` (`clean`) / `WARN` (`abandoned`, `shutdown_error`) | `outcome`, `abandoned_requests`, `shutdown_error` (`none`, `listener_close`), `inflight_at_shutdown`, `drain_ms`, `total_ms`; exits `0` |
| `eshu-api drain forced` | `ERROR` | `reason` (`budget_exceeded`, `second_signal`), `forced_requests`, `abandoned_requests`, `drain_budget_ms`; exits `1` |
| `eshu-api otel providers shutdown incomplete` | `WARN` | `closer`, `reason` (`deadline`, `other`) when the 2 s OTEL flush sub-bound cuts short |
| `eshu-api pool close timed out` | `ERROR` | `pool` (`otel_providers`, `auth_lifecycle`, `pg_pools`, `graph_read`, `status_graph_read`, `code_stores_graph`, `metrics_http_client`) for any closer exceeding the 5 s close bound (when `pg_pools` owns the shared telemetry, closers run in reverse open order: `auth_lifecycle` and later lane pools close before `otel_providers`, which closes immediately before `pg_pools`; `otel_providers` is prepended first only when a separate `libraryAuth` telemetry instance is used) |
