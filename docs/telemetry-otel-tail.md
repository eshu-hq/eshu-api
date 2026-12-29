# Destination telemetry: OTEL tail, pools, and traces

Part of [Destination telemetry](telemetry.md). See also
[Auth compute lanes and budgets](telemetry-auth-lanes.md) and
[Structured logs and store spans](telemetry-logs.md).

## OTEL tail (compute flag on)

With `ESHU_API_AUTH_COMPUTE` on — or any active compute lane that
initializes or reuses `otelsdk` providers (the reader/writer lanes, or the
storeless local compute lanes `ESHU_API_SURFACE_INVENTORY_COMPUTE` /
`ESHU_API_VISUALIZATIONS_COMPUTE` / `ESHU_API_SERVICE_REPORT_COMPUTE` /
`ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE` /
`ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` with
a non-empty `ESHU_API_KEY`) — the
boot builds an OpenTelemetry SDK
meter provider over a private Prometheus registry
(`internal/otelsdk`) and `GET /metrics` writes
that registry after every hand-rolled series in
[Destination telemetry](telemetry.md#signals). The hand-rolled bytes do not
change: with every compute flag off there is no tail and the body matches
`api/testdata/metrics_flag_off.golden`. No family is declared in both
halves. Every tail series carries the constant labels
`service_name="eshu-api"` and `service_namespace="eshu"` (core-api is
`eshu-core-api`, so the two never share a series) plus the exporter's
scope labels `otel_scope_name`, `otel_scope_version`, and
`otel_scope_schema_url`. The tail adds no Go runtime or process
collectors.

| Instrument | Labels | What it tells the operator |
| --- | --- | --- |
| `target_info` | `service_name`, `service_namespace` | Always `1` while the providers run. A scrape with the flag on and no `target_info` means the tail is missing. |
| `eshu_dp_*` | defined in `internal/telemetry`, scope `eshu/go/data-plane` (`telemetrycontract.DefaultSignalName`) | The in-repo query and store telemetry series registered by `internal/telemetry.NewInstruments`. At zero traffic, `RecordGOMEMLIMIT` registers `eshu_dp_gomemlimit_bytes` so Prometheus scrapes always declare an `eshu_dp_*` family. Store calls add `eshu_dp_postgres_query_duration_seconds` with `operation` and `store`. |
| `eshu_api_metrics_gather_errors_total` | none beyond the constant labels | Tail families a scrape could not gather. It starts at `0`. When it rises, the healthy families are still served and one ERROR line, `eshu-api metrics scrape dropped OTEL families that failed to gather`, names the failing family (`error_count`, `error`, capped at 2048 bytes). |
| `eshu_api_db_pool_max_open_connections`, `eshu_api_db_pool_open_connections`, `eshu_api_db_pool_in_use_connections`, `eshu_api_db_pool_idle_connections` | `pool` | Gauges read from `sql.DBStats` at scrape time for each pool registered through `otelsdk.Providers.RegisterDBStats`. The `pool` label is one of the four cohesive labels `pg_read`, `pg_auth_write`, `pg_admin_write`, `pg_audit_write`, one series per configured role. `in_use` at `max_open` means callers are queueing. |
| `eshu_api_db_pool_waits_total`, `eshu_api_db_pool_wait_duration_seconds_total` | `pool` | Cumulative waits for a free connection and the seconds spent waiting. A rising `rate()` is pool starvation. |
| `eshu_api_db_pool_connect_failures_total` | `pool`, `reason` (`canceled`, `timeout`, `superuser`, `not_primary`, `read_only`, `auth`, `refused`, `dns`, `unavailable`) | Failed pool connects, counted once per dial at the pool's connector, the background opener's dials included. Registered with a `0` row for every configured pool and `reason` (nine series per pool, up to 36 with all four cohesive pools), so the first failure is an `increase()`. `refused` is a typed `ECONNREFUSED` (nothing listens at the address), `dns` a typed lookup failure, `auth` SQLSTATE class 28, and `superuser`, `not_primary`, `read_only` the primary-pin refusals; `unavailable` is every other failure, a TLS refusal included. Query-time errors, such as a revoked grant (`42501`), are not connect failures and do not move it. Present for each cohesive pool whose DSN is configured (`pg_read`, `pg_auth_write`, `pg_admin_write`, and `pg_audit_write` when the optional audit pool is set). |
| `eshu_api_auth_audit_events_total` | `result` (`ok`, `error`) | Governance audit events the auth-G2, auth-G3, auth-G4, auth-G5a, auth-G5b, auth-G6a, auth-G6b, auth-G6d and auth-G7a libraries appended through the audit pool (one counter: every mux shares the counted appender, and the auth-G4 wiring's token lifecycle rows the auth-G5a wiring's credential rows, the auth-G5b wiring's identity rows, the auth-G6a wiring's admin identity and sign-in-policy rows, the auth-G6b wiring's provider-config rows and the auth-G6d wiring's enable and test-connection rows count on it through the one audit decorator). Both results start at `0`. The library drops append errors, so a rising `error` rate is lost audit rows; each failed batch also logs `eshu-api auth audit append failed; the library dropped the events` at WARN with `events` and `reason` (`canceled`, `deadline`, `other`), never the driver text. Present only when the G2 reads are mounted. |

## Cohesive Postgres pools and connection budget

`pool` is a code constant matching `^[a-z][a-z0-9_]*$`, registered once
per pool. Every Postgres pool registers under one of the
four cohesive labels: the read pool as `pg_read`, the auth library's
one writer (sessions, identity, providers, SAML/OAuth login) as
`pg_auth_write`, every admin mutation lane's shared writer as
`pg_admin_write`, and the optional append-only audit pool as
`pg_audit_write`. A role whose DSN is unset registers no series. The
per-lane labels the telemetry docs used to enumerate (`auth_library_*`,
`admin_mutation_<operation>`, and the `*_read` reader labels) are
retired with the per-lane pools; admin mutation lanes still count
requests per operation on
`eshu_api_admin_mutation_lane_total{operation=...}` over the shared
`pg_admin_write` pool.

The lanes' core series are unchanged by the pool consolidation:
`collector_failures_acknowledge` emits
`eshu_dp_collector_terminal_failure_acknowledgements_total`
(`outcome` `acknowledged`, `duplicate`, `refused`); replay
and reopen emit `eshu_dp_reducer_requeue_total` with
`reason="admin_replay"` / `reason="admin_reopen"` (replay also
`eshu_dp_superseded_generation_fence_total`); refinalize
and recover-generations emit
`eshu_dp_recovery_scopes_skipped_total`; repository-retirements
emits `eshu_dp_repository_retirements_total` (by trigger
outcome) and `eshu_dp_repository_retirements_purged_total`; reindex
emits no `eshu_dp_*` series on the lane instruments.

Every read lane that used to open its own reader pool now resolves
the one cohesive read pool: `pg_read` over `ESHU_API_READ_DSN`,
opened and probed once per boot in `cmd/eshu-api/pgpools_boot.go`
alongside `pg_auth_write` (`ESHU_API_AUTH_WRITE_DSN`),
`pg_admin_write` (`ESHU_API_ADMIN_WRITE_DSN`), and the optional
`pg_audit_write` (`ESHU_API_AUDIT_WRITE_DSN`). The boot logs `pg
pools configured` (info) with `configured` (the role names) and
`per_replica_conns`, then one probe line per configured role: `pg
pool schema probe passed` (info), `pg pool schema probe did not
pass; role lanes left unconfigured` (warn), or `pg pool schema probe
failed` (warn), each with `role` (`read role`, `auth_write role`,
`admin_write role`, `audit_write role`), `verdict`, `missing` (a
count; `reason` on `failed` only), and `duration_ms` — closed
vocabularies and integers, never DSNs. A role whose probe does not
pass leaves its lanes unconfigured (the local 503) without refusing
the boot. Read-lane pool gauges and connect failures all register
under `pool="pg_read"`; writers under their cohesive labels above.
No lane adds a connection-budget term beyond the cohesive pools:
storeless lanes open no Postgres pool at all, and graph-backed lanes
keep emitting their Neo4j store spans over the shared `graphread`
`QueryRunner` under their lane names (`"kubernetes graph read"`,
`"incident graph read"`, `"cloud graph read"`, `"infra graph read"`,
`"relationships graph read"`, `"investigations services graph
read"`, `"investigations supply-chain graph read"`, `"images graph
read"`). With the graph opt-in absent, the correlations and incident
boots log `correlations graph reads are unconfigured` /
`incident graph reads are unconfigured` at warn and their
graph-backed reads degrade or answer 503 as each lane documents.
Connection budget: the cohesive ceilings sum to the per-replica
primary-line demand — read 12 + auth writer 6 + admin writer 4 = 22
at the defaults, 24 with the optional audit pool
(`poolbudget.PrimaryDefaultDemand()` /
`PrimaryDefaultDemandWithAudit()`) — inside the 124-per-replica
share (2026-12-05 ops-qa re-census: 1000 max_connections, 692
standing fleet, 60 headroom, 1 + 1 replicas). Only configured pools
count. Re-census before enabling the pools on another cluster or
after changing standing-fleet pool maxima; capture the live
`max_connections` and standing fleet, the backends per role, the
auth audit pool wait
(`eshu_api_db_pool_wait_duration_seconds_total{pool="pg_audit_write"}`),
and login p99 with pod CPU throttling at 10 logins/s
([configuration](reference/configuration.md)). A pool closed during
the drain keeps reporting its final counts.

## Admin mutation lane boot events

An active admin mutation lane logs two boot
events, both from closed vocabularies and integers (no DSN, role login,
or error text). `admin mutation pools configured` (info) carries
`configured` (whether the cohesive `pg_admin_write` pool is
configured), `audit` (whether the optional `pg_audit_write` pool is
present), `per_replica_conns`, and `primary_line_total` (the
cohesive pools' joint primary-line demand). `admin mutation schema probe
passed` (info), `admin mutation schema probe unknown: the database is
ahead of the pinned core; lane left unconfigured` (warn), `admin mutation schema probe
incompatible` (warn) and `admin mutation schema probe failed` (warn) each
carry `role` (`audit`, or `<operation> writer` for a lane's writer role,
for example `replay writer`), `verdict` (`compatible`,
`unknown`, `incompatible`, `failed`), `duration_ms`, and, except `failed`,
the integers `migrations_expected`, `migrations_missing`,
`migrations_changed`, `migrations_unrecognized`, `migrations_floor`
(count of `incompatible_floor` findings returned by core, capped at 16
per migration kind), and
`findings`; `failed`
carries `reason` instead (`input`, `connect_<connect reason>`, `timeout`,
`canceled`, `failed`). `incompatible`, `unknown` and `failed` leave that
lane's route answering the local `503` (`"reason":"unconfigured"`); only
`compatible` serves (the `unknown` policy is owner decision 8 in the
[admin mutations record](internal/decisions/admin-mutations/README.md)).

## Traces

The library's store spans (`postgres.exec`, `postgres.query`,
with `db.system`, `db.operation`, and `eshu.store`) use the otel global
tracer. The boot installs its tracer provider as the global only when
`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or `OTEL_EXPORTER_OTLP_ENDPOINT` is
set, and only after the whole flag-on wiring has built. Otherwise the
global stays a no-op and no span leaves the process. Since issue #943
the production handler chain opens one `otelhttp` server span per
non-probe request: the boot also installs the standard W3C
TraceContext + Baggage propagator as the otel global, inbound
`traceparent`/`tracestate`/`baggage` headers become the server span's
remote parent, and library store spans opened from the request context
hang under it (see the
[telemetry reference](reference/telemetry.md#w3c-trace-propagation-and-http-server-spans)).
While those providers run, instrumented requests also file the
`http_server_request_duration_seconds` histogram (by
`http_request_method`, `http_response_status_code`, and the bounded
`http_route` pattern) into the tail. OTEL SDK errors, such as a dead
collector or a dropped batch, log `eshu-api otel sdk error` at WARN.
