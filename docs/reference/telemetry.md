# Telemetry reference: eshu-api

This is the standard telemetry entry point for `eshu-api`
(`docs/reference/telemetry.md`, the path every Eshu runtime uses).
It states the exact probe endpoints, log schema, and trace
propagation behavior an operator can rely on, and links to the
detailed signal pages that carry the full inventories. Those pages
stay the source of truth for their tables; nothing here restates
them.

| Topic | Detail page |
| --- | --- |
| Hand-rolled `/metrics` series (`eshu_api_*`), outcome semantics, panic containment, family table | [Destination telemetry](../telemetry.md) |
| Flag-conditional OTEL tail on `/metrics`, cohesive Postgres pools and connection budget, admin mutation boot events, trace export | [OTEL tail, pools, and traces](../telemetry-otel-tail.md) |
| Auth-G2 through auth-G7b dispatch outcomes, unmounted boot warnings, governance audit counts, request/write/login budgets | [Auth compute lanes and budgets](../telemetry-auth-lanes.md) |
| The `api request` line and per-lane logs, store spans, shutdown drain logs, correlation ID rules | [Structured logs and store spans](../telemetry-logs.md) |

## Probe and scrape endpoints

All four endpoints are public (no credential), answer locally with
no backing-store dependency beyond the documented readiness check,
and are excluded from HTTP server instrumentation for `GET` and
`HEAD` requests (matched on the cleaned path, so unclean spellings
such as `//metrics` stay excluded): such a request opens no server
span and records no `http_server_*` metric, even when it carries a
`traceparent` header. Any other method on a probe path is traced
like normal traffic (the router answers `405`).

| Endpoint | Answers |
| --- | --- |
| `GET /health` | `200` with the service identity and the contract versions this build serves. Never reflects backing-store reachability. |
| `GET /healthz` | The standard spelling of the health probe. An exact alias of `GET /health`: same handler, same status, same body bytes. |
| `GET /readyz` | `200` while the process accepts traffic; `503` with a closed failure reason when a configured readiness check fails or the process is draining. Each verdict also files one `eshu_api_readiness_total` row. |
| `GET /metrics` | Prometheus text exposition (`text/plain; version=0.0.4`): the hand-rolled `eshu_api_*` series first, then the flag-conditional OTEL tail described below. With no OTEL providers built, the body is exactly the hand-rolled series (pinned byte-for-byte by `api/testdata/metrics_flag_off.golden`). |

## Canonical JSON logs

The process logger (`cmd/eshu-api` `initDefaultLogger`) is Eshu's
canonical JSON logger
(`telemetrycontract.NewLoggerWithWriter`) installed as
`slog.Default`, so process and library records share one schema.
Every record carries:

| Field | Value |
| --- | --- |
| `timestamp` | Record time in UTC, RFC 3339 with nanoseconds |
| `severity_text` | `DEBUG`, `INFO`, `WARN`, or `ERROR` |
| `message` | The log message |
| `service_name` | `eshu-api` |
| `service_namespace` | `eshu` |
| `component` | `api` |
| `runtime_role` | `api` |
| `trace_id`, `span_id` | Present only when the record is logged with an active span context; taken from that span |
| `severity_number` | Present beside `trace_id`; the OpenTelemetry severity number for the level (INFO is 9) |

The legacy stock-`slog` keys `time`, `level`, and `msg` never
appear. The per-request `api request` line is logged through the
request context, so it carries the `trace_id` and `span_id` of the
HTTP server span that served the request; its remaining fields are
listed in
[Structured logs and store spans](../telemetry-logs.md#per-request-log-line).

## W3C trace propagation and HTTP server spans

`eshu-api` stitches inbound traces from callers such as
`eshu-console`, `eshu-mcp`, and `eshu-cli`:

- The boot installs Eshu's standard composite W3C propagator
  (`eshu-sdk/otel` `NewPropagator`: TraceContext plus Baggage) as the
  OpenTelemetry global text-map propagator
  (`internal/otelsdk` `InstallTextMapPropagator`, called from
  `installGlobals` whenever a compute lane builds telemetry, even
  when no OTLP endpoint is configured). Its fields are
  `traceparent`, `tracestate`, and `baggage`.
- The production handler chain is wrapped in the local HTTP server
  tracing middleware in `api/otel_http.go` (outermost middleware in
  `api.Server.Handler`, with route tracking captured around the
  route mux inside the `/api/v1` alias rewrite). It is a thin local
  middleware rather than `otelhttp.NewHandler` because upstream
  `otelhttp` stamps the raw path and query string onto every span.
  Each non-probe request opens a server span whose remote parent is
  the extracted inbound span context, named
  `<method> <route pattern>` once the router has matched (for
  example `POST /api/v0/admin/work-items/query`, for both the
  `/api/v0/*` and `/api/v1/*` spellings), and downstream store spans
  opened from the request context are its children. Server spans
  and the request-duration metric record only bounded values — the
  standardized `http.request.method`, `url.scheme`, the same
  pattern as the `http.route` attribute and `http_route` metric
  label, and `http.response.status_code` — and never record the raw
  path, the query string, or any header value (`url.path`,
  `url.query`, `url.full`, `user_agent.original`,
  `http.request.header.*`), so no query-string, path-segment,
  header, or body secret can reach trace or metric storage.
- `GET`/`HEAD` requests to `/health`, `/healthz`, `/readyz`, and
  `/metrics` (on the cleaned path) are filtered out before any span
  or metric is recorded, so probe and scrape traffic never appears
  in traces and a scrape never instruments itself.

Server spans are recorded by the OpenTelemetry global tracer
provider the boot installs, which exists only when a compute lane
has built the OTEL providers and an OTLP trace endpoint is
configured — the flag-conditional tail below. Without them the
global provider is a no-op: propagation headers are still parsed,
but no span is recorded or exported.

## Flag-conditional OTEL tail

The OTEL SDK providers exist only when an active compute lane
builds them (the auth library wiring, any reader/writer lane, or a
storeless local compute lane — the full trigger list is in
[OTEL tail, pools, and traces](../telemetry-otel-tail.md#otel-tail-compute-flag-on)).
When they exist:

- `GET /metrics` appends the providers' private-registry exposition
  after the hand-rolled series: `target_info`, the `eshu_dp_*`
  instruments, pool gauges, and — after the first instrumented
  request — the HTTP server histogram
  `http_server_request_duration_seconds` labeled by
  `http_request_method`, `http_response_status_code`, and the
  bounded `http_route` pattern. Every tail series carries
  `service_name="eshu-api"` and `service_namespace="eshu"`. With no
  providers there is no tail and the `/metrics` bytes are the
  pinned flag-off golden.
- A tracer provider is installed as the OpenTelemetry global only
  when `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or
  `OTEL_EXPORTER_OTLP_ENDPOINT` is set (gRPC only; any other
  `OTEL_EXPORTER_OTLP[_TRACES]_PROTOCOL` refuses the boot). It is
  built with panic recording disabled, so a span ending under a
  library panic never carries a panic-value exception event. Only
  then do server spans and library store spans leave the process;
  otherwise they are trace roots under a no-op provider.
- SDK errors (a dead collector, a dropped batch) log
  `eshu-api otel sdk error` at WARN, and an incomplete provider
  shutdown during the drain logs
  `eshu-api otel providers shutdown incomplete` with a closed
  reason.

The `X-Correlation-ID` contract is unchanged and separate from
trace context: it is echoed or minted on every dispatch response
and keys the `api request` line, while `traceparent` keys the
spans and the line's `trace_id`/`span_id`.
