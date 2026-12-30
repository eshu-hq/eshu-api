# Destination telemetry: structured logs and store spans

Part of [Destination telemetry](telemetry.md). See also
[OTEL tail, pools, and traces](telemetry-otel-tail.md) and
[Auth compute lanes and budgets](telemetry-auth-lanes.md).

## Per-request log line

One `api request` line per dispatch request at info level with
`method`, `family`, `via`, `status`, `status_class`, `outcome`,
`failure`, `duration_ms`, `core_latency_ms`, `retry_after`, and
`correlation_id`. The line is emitted through the canonical process
logger on the request context, so it also carries the canonical
identity fields and — now that the handler chain opens an HTTP
server span per request (issue #943) — that span's `trace_id` and
`span_id`; see the
[telemetry reference](reference/telemetry.md#canonical-json-logs). `failure` is the closed 503 failure reason
(`connection_refused`, `timeout`, `other`, `unconfigured`); it records
why an unconfigured fallback lane failed (`unconfigured` on the
unmounted `/api/` catch-all or disabled compute lanes) or stays empty on
normal local `2xx`/`4xx`/`500` answers. Zero outbound core relay copy or
`relay body copy failed` error path remains in P8.

## Delta-union and graph-backed read lanes

The flag-on delta-union lane adds one line per check, keyed on the
same correlation ID. A failure logs `delta-union completeness check
failed` at error level with `result` (the counter label), `stage`
(`validate`, `admission`, `active_read`, `graph_read`), `reason` (a
closed label: the PG step such as `facts` or `facts_deadline`, the graph
reason such as `connectivity` or `deadline`, or `admission_full`,
`scope_cap`, `repo_cap`, `fact_row_cap`, `replica`, `scope_required`,
`store_unset`), `neo4j_code`, `sqlstate`, `scope_count`, and
`duration_ms`; never backend error text. A success logs `delta-union
completeness check` at info level with `repos`, `mismatches`, `skipped`,
and `duration_ms`. Its store spans are one `postgresql/read` per
statement (`admin delta-union primary-check`, `active-generations`,
`base-generations`, `facts`, `delta-paths`) plus
`graphread.delta_union_graph_files` per repository read.

The flag-on impact lane's graph reads file
`graphread.impact_graph_query` (`neo4j`/`read`) once per
driver statement attempt. The flag-on secrets/IAM posture-summary
graph leg files `graphread.findings_graph_query` (`neo4j`/`read`)
the same way, on the same shared runner and statement cap. The flag-on
graph-entities lane (`ESHU_API_GRAPH_ENTITIES_COMPUTE`,
`GET /api/v0/graph/entities`) files `graphread.graph_entities_query`
(`neo4j`/`read`, `graphread.GraphEntitiesSpanName`) once per driver
statement attempt on the same shared runner and statement cap. The flag-on
ecosystem lane (`ESHU_API_ECOSYSTEM_COMPUTE`,
`GET /api/v0/ecosystem/overview` and `POST /api/v0/ecosystem/graph-summary`)
files `graphread.ecosystem_query` (`neo4j`/`read`,
`graphread.EcosystemSpanName`) once per driver statement attempt on the
same shared runner and statement cap. The relationships
lanes (`POST /api/v0/relationships/catalog` and `POST /api/v0/relationships/edges`)
file `"relationships graph read"` (`neo4j`/`read`) once per driver statement attempt on the same
shared `graphread.QueryRunner` and statement cap. The flag-on entities lane
(`ESHU_API_ENTITIES_COMPUTE`, `GET /api/v0/entities/{entity_id}/context`
and `POST /api/v0/entities/resolve`) files `graphread.entities_query`
(`neo4j`/`read`, `graphread.EntitiesSpanName`, derived via
`ForEntitiesLane()`) once per driver statement attempt on the same shared
runner and statement cap.

## Admin mutation, terminal-failure, and content lanes

A flag-on admin mutation lane adds one `admin mutation lane request`
line per request, keyed on the same correlation ID. It carries
`operation`, `result` (the counter label), `status`, `duration_ms`, and
`correlation_id`, and nothing else. It logs at info for `ok`, warn for
`rejected`, and error for `failed` and `unconfigured`. It never logs
the request or response body, the Authorization header, the
idempotency key, or the reason text. The same request also files its
dispatch outcome on the native lane (`local_ok`, `local_503`, or
`local_retryable_503` when the handler's 503 carries `Retry-After`)
with `core_latency_ms` 0.

The flag-on collector-failures lane adds one line per query, keyed on
the same correlation ID, with `operation`, `result` (the counter label),
`items`, `truncated`, and `duration_ms`. A failure logs
`terminal-failure read failed` with `stage` (`validate`, `authorize`,
`primary_check`, `store`; the lane
reads through the local collector-failure reader, so `store` covers every
statement core runs and `instance_read` and `list_read` are no longer
emitted), `reason` (a
closed label: `invalid_request`, `not_all_scopes`, `store_unset`,
`replica`, `projection_not_current`, `canceled`, `deadline`,
`grant_missing` for SQLSTATE 42501, `schema_missing` for 42703 or 42P01,
`unclassified`), and `sqlstate`: error level for `failed`,
`unconfigured`, and `projection_not_current`, warn for `bad_request`,
`denied`, and `client_canceled`. A success logs `terminal-failure read`
at info level. `collector_kind` and `instance_id` appear only when the
read proved the instance row matched (items returned or a not-current
refusal; a generic store failure no longer logs them); scope ids, work
item ids, the cursor, raw failure classes and operations, and backend
error text never do. Its store spans are one `postgresql/read` per
successful step (`admin collector-failures primary-check`,
`admin collector-failures read`). Core's bounded connector on the
reader pool also writes its own `postgres.store.error` record for a
failed statement (statement head, SQLSTATE, driver text truncated), as
on the writer lanes. That
text is withheld for a SQLSTATE class 22 error and for a failure that is
neither a server error nor a connect error.

The content lanes read
through the same bounded connector, so a failed content statement writes
that `postgres.store.error` record while span error texts stay fixed.
On the dockerfile-installs and php-config searches a cursor `start_line`
past `int4` fails argument encoding; that
record is at `WARN` and its `postgres_store.error` withholds the driver
text, so the number reaches no dest log line. The record, its proof and
the content search live-enablement condition are
in `contracts/content-search-dockerfile-php-compute.md`.

The acknowledgements lane writes the
same line with `operation` `acknowledgements_query`: `items` is the
record count and `truncated` is always false; its `stage` values are
`validate`, `authorize`, `primary_check`, and `store`. It never logs an
unmatched caller selector; for `projection_not_current`,
`collector_kind` and `instance_id` carry the filter's trimmed selectors,
so they are named only when the filter pinned them (core's error fields
are not exported). The acknowledgement reason, actor class, stored
correlation ID, scope ids, and work item ids never reach a log. Its
store spans are `admin collector-acks primary-check` and
`admin collector-acks read`.

Both collector-failure lanes and the delta-union lane read through
the cohesive `pg_read` pool: the boot logs `pg pools configured` and
the `read role` probe line once for it (see
[Cohesive Postgres pools and connection budget](telemetry-otel-tail.md#cohesive-postgres-pools-and-connection-budget)),
its gauges and `eshu_api_db_pool_connect_failures_total` register under
`pool="pg_read"`, and the wired delta-union lane logs `delta-union
compute lane wired`.

## Query read lanes

The code-flow lanes add no log
line of its own per query: the request line files its dispatch
outcome on the native lane (`local_ok` for non-5xx library answers,
`local_error` for non-`503` 5xx library answers, `local_503`, or
`local_retryable_503` when the 503 carries `Retry-After`) with
`core_latency_ms` 0, and its store
span is one `postgresql/read` per statement core's reader runs
(`code-flow read`, emitted at the pool connector). Core's bounded
connector on the reader pool also writes its own
`postgres.store.error` record for a failed statement, as on the
sibling reader lanes. Its pool gauges and
`eshu_api_db_pool_connect_failures_total` register under
`pool="pg_read"`, probed once as the `read role`.

The flag-on findings lanes (findings drive: the five secrets/IAM GETs
and the six documentation GETs) add no log line of their own per
query. The request line files its dispatch outcome on the native lane
under family `secrets_iam` or `documentation`: `local_ok` for non-5xx
library answers, `local_error` for non-`503` 5xx library answers,
`local_503` for the not-configured answer (no library, no
probed reader, or no graph for `posture-summary`),
`local_retryable_503` when the 30 s request budget expires with nothing
written (`Retry-After: 1`) or the library's 503 carries `Retry-After`
(the graph-unavailable answer of `posture-summary` does), and `denied`
on the family authorizer's deny branch, with `core_latency_ms` 0. A
PostgreSQL leg the budget cancels answers the library's fixed `500` and
files `local_error`, as on the sibling lanes. A `posture-summary` graph
deadline (504, the runner's statement budget or a server-side timeout)
and a caller deadline in the graph leg (the fixed 500, as core) both
file `local_error`, like every non-`503` 5xx library answer. Its store spans are one `postgresql/read` per
statement the library runs (`findings read`, emitted at the pool
connector; one per secrets/IAM list request, five per
`posture-summary`, one to four per documentation request — four on
`findings/count`, up to three on `facts` (a `repo=` lookup, the page,
and a scope label) — and none on a 401, a 400, or a local 503) and,
for `posture-summary`, one `neo4j/read` `graphread.findings_graph_query`
per graph statement attempt (five on success; none on a 401 or a local
503). The connector covers statements core's library leaves unspanned
(the documentation aggregate store and the scope and generation label
reads).
Core's handlers also open their own route spans. The boot logs
`findings compute lane wired` with `flag`, `db_ready`,
`graph_ready`, and `request_budget_ms`, or one error line naming the
missing piece. Its pool gauges and
`eshu_api_db_pool_connect_failures_total` register under
`pool="pg_read"`, probed once as the `read role`.

The flag-on IaC findings lane (`ESHU_API_IAC_COMPUTE`:
`GET /api/v0/iac/resources` and the four management POSTs) files the
same outcomes under family `iac` on the native lane: `local_ok`,
`local_503` (no library, no probed reader, or, on resources only, no
opened graph), and `local_retryable_503` (budget expiry with nothing
written). There is no `denied` row: these routes sit inside the
shared-key gate, whose 401 files before the terminal. Store spans: two
`findings read` `postgresql/read` spans per served request (resources:
read-model readiness and search, plus two more with
`include_facets=true`; the POSTs: drift count and list), and on
resources one `neo4j/read` span per hydration statement from the shared
`QueryRunner`, named `graphread.findings_graph_query`
(`graphread.FindingsSpanName`, the same runner posture-summary uses;
census finding 4). Core's
management store also opens its own `iac_management` store spans and
its handlers their route spans through the global tracer. A PostgreSQL
statement that outlives the 30 s budget answers the library's fixed
500 (the library writes it), not the seam's 503. A resources graph deadline (504, the runner's statement budget or a
server-side timeout) and a budget that expires inside the graph leg
(the fixed 500, as core) both file `local_error`, like every non-`503`
5xx library answer. When the IaC flag is
on the boot also logs the graph step: `findings compute is on but the
graph reads are unconfigured` (error, `missing` names
`ESHU_API_GRAPH_READ_URI`) when the graph is absent.

The Terraform config-vs-state drift lane
(`POST /api/v0/terraform/config-state-drift/findings`) files `local_ok`,
`local_503` (missing library or unready DB),
`local_retryable_503` (budget expiry with nothing written), and `denied`
on the native lane under family `terraform`. Every successful serve emits two
`findings read` `postgresql/read` spans (count and list), and never reads
or opens Graph/Neo4j (`graph_ready:false` when `ESHU_API_SECRETS_IAM_COMPUTE`
and `ESHU_API_IAC_COMPUTE` are off).

The AWS runtime-drift findings lane
(`POST /api/v0/aws/runtime-drift/findings`) files the same outcomes
(`local_ok`, `local_503` on missing library or unready DB,
`local_retryable_503` on budget expiry with nothing written,
and `denied`) on the native lane under family `iac`. Every successful
serve emits two `findings read` `postgresql/read` spans (count and list)
and never reads or opens Graph/Neo4j (`graph_ready:false` when
`ESHU_API_SECRETS_IAM_COMPUTE` and `ESHU_API_IAC_COMPUTE` are off).

The semantic search lane (`POST /api/v0/search/semantic` and its
trailing-slash twin, which the library 404s like core) adds no log line of its own per query; the
request line files its dispatch outcome under family `semantic_search`
on the native lane (`local_ok` for non-5xx library answers,
`local_error` for non-`503` 5xx library answers,
`local_503` for unconfigured/probe-failed reader or
the provider-profiles block guard, `local_retryable_503` when the 30 s
request budget expires with nothing written carrying `Retry-After: 1`,
and `denied` on the family authorizer's deny branch) with
`core_latency_ms` 0. Its store spans are one `postgresql/read` per
statement core's reader runs (`search read`, emitted at the pool
connector), and core's bounded connector also writes `postgres.store.error`
for failed statements. The boot logs `semantic search compute lane wired` (info)
with `library_ready`, or one error line naming the missing piece
(`enforcement source (shared key)`, `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`
with blank embedder, or `missing` reader items). Its pool gauges and
`eshu_api_db_pool_connect_failures_total` register under
`pool="pg_read"`, probed once as the `read role`.

The work-item evidence (`GET /api/v0/work-items/evidence`, family
`work_items`) and service-catalog correlations
(`GET /api/v0/service-catalog/correlations`, family `service_catalog`)
lanes execute exact `GET`/`HEAD` in the local `internal/query` mux for
authenticated callers (matching Go's `GET` pattern semantics);
trailing-slash `GET`/`HEAD .../` reach the local `internal/query` mux and
answer `404` matching the exact-path mount; `GET`/`HEAD` subpaths
beyond `/` (e.g. `/extra`) answer `404` locally for shared-key callers
with zero library contact; and unconfigured or flag-OFF lanes fail closed
locally with `503 backend_unavailable` (`local_503`). On the native lane, dispatch records `local_ok` for
non-5xx library answers, `local_error` for non-`503` 5xx library
answers, `local_503` on unconfigured/unready
reader (no `Retry-After`), `local_retryable_503` carrying `Retry-After: 1`
only when the `30s` request budget expires with nothing written by the
local handler (any status written by the local handler on context deadline, for
example `500`, passes through unchanged with no `Retry-After`), and
`denied` on the family authorizer's deny branch. Their store spans are
`work item read` and `service catalog read` `postgresql/read` spans, and
their pool stats and connect failures register under
`pool="pg_read"`.

## Shutdown drain

Shutdown drain logs at most four kinds of
line, all closed vocabularies or integers (no DSN, key, or error
text). `eshu-api drain started` (info) carries `signal` (`SIGTERM`,
`SIGINT`), `inflight`, `readiness_delay_ms`, and `drain_budget_ms`.
`eshu-api drain complete` carries `outcome`, `abandoned_requests`
(tracked handlers still running after the 5 s settle, so the pools
closed under them), `shutdown_error` (`none`, `listener_close`),
`inflight_at_shutdown`, `drain_ms` (from the Shutdown call until the settle wait and the pool close finish), and `total_ms`. It
logs at info with outcome `clean`, and at warn with outcome
`abandoned` (any abandoned request, which wins) or `shutdown_error`
(Shutdown failed to close the listener); the process exits `0` in all
three, since no request was forced.
`eshu-api drain forced` (error) carries `reason` (`budget_exceeded`,
`second_signal`), `forced_requests` (in flight when the forced close
began), `abandoned_requests` (still running after the 5 s settle), and
`drain_budget_ms`; the process then exits `1`. `eshu-api pool close
timed out` (error) carries `pool` (`otel_providers`, `pg_pools`,
`graph_read`, `status_graph_read`, `code_stores_graph`,
`metrics_http_client`) for each closer not finished
within the 5 s bound. `pg_pools` is the one closer for every cohesive
Postgres pool: read, auth writer, admin writer, and the
optional audit writer close together, in reverse open order.
`graph_read`, `status_graph_read`, and `code_stores_graph` are the
Neo4j runner closers; `metrics_http_client` closes the metrics
scrape client's idle connections. `otel_providers` closes first
whenever a lane built its own OTEL providers, ahead of the pools
behind it.

The storeless local compute lanes (`ESHU_API_SURFACE_INVENTORY_COMPUTE`,
`ESHU_API_VISUALIZATIONS_COMPUTE`, `ESHU_API_SERVICE_REPORT_COMPUTE`,
`ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE`,
`ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` with
non-empty `ESHU_API_KEY`) reuse any
earlier active lane's providers or build lane-owned `otel_providers` (with
no DB pool) and wire `WithLibraryTracerProvider` + `installGlobals()` so
`eshu-api.library.local` spans export when an OTLP endpoint is set.
With the compute flag on, `otel_providers` closes first: it
flushes queued spans and stops the OTEL providers within its own 2 s
sub-bound, so a stuck collector cannot starve the pools behind it. If
that flush is cut short, it logs `eshu-api otel providers shutdown
incomplete` (warn) with `closer` and `reason` (`deadline`, `other`). The drain
adds no metric: the listener is closed by then and nothing would scrape
it, so the scrapeable drain signal is the readiness `draining` reason. Requests
cut by a forced drain are recorded by the request telemetry with the status
their handler had reached (a handler that returned without writing counts as
200, an unconfigured fallback as `local_503`, a delta-union check as `client_canceled`) because
the abort happens after that record; the ERROR `drain forced` line carries the
true count.

## Collector inventory reconciliation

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

## Correlation IDs, trace context, and redaction

The credential never appears. The correlation ID is the caller's
`X-Correlation-ID` (or `X-Request-ID`) when supplied, minted otherwise,
and the dispatch response echoes it back on the `X-Correlation-ID`
header; probes never carry it. Trace context (`traceparent`,
`tracestate`, `baggage`) is extracted by the HTTP server
middleware into the request's server span, whose context downstream
OTEL spans and the `api request` line inherit (zero outbound core
relay exists after ADR-0002 Phase P8), and `X-Correlation-ID` is
always echoed or minted on the dispatch response. Dest invents no truth
levels or error codes: the synthetic unconfigured error stays the
versioned `backend_unavailable` 503.
