# Destination telemetry (Refs `eshu-hq/eshu#9669`, part of `eshu-hq/eshu#6707`)

Satellite Leaf E. The destination answers the operator question
"which family, native or relay, denied or 503, core slow or dest slow"
from its own signals alone: per-family request and dispatch metrics on
`GET /metrics`, plus one structured log line per dispatch request keyed
on the correlation ID the auth gate echoes-or-mints.

## Signals

`GET /metrics` is public (like the probes) and serves Prometheus text
exposition. Every label is a closed vocabulary: family comes from the
bounded table in `api/family.go`, never from raw path params, so series
cardinality is bounded by (families x classes x lanes x outcomes).

| Instrument | Labels | What it tells the operator |
| --- | --- | --- |
| `eshu_api_requests_total` | `family`, `class` (`2xx`–`5xx`, `unknown`) | Which family, and its status mix (gate 401s count here too). |
| `eshu_api_request_duration_seconds` | `family` | Dest-side latency per family (end to end). |
| `eshu_api_dispatch_total` | `family`, `via` (`native`, `relay`), `outcome` | Which lane served it, and what happened: `core_ok`, `core_503`, `core_retryable_503`, `local_ok`, `local_error` (local 5xx other than 503, including pre-write contained library panics; post-write panics abort with `http.ErrAbortHandler` and never file `local_error`), `local_503`, `local_retryable_503`, `local_unknown_outcome_503` (an auth-G4 write whose outcome is unknown after the request budget; never `Retry-After`), `denied`. |
| `eshu_api_core_latency_seconds` | `family`, `via` | Core-side latency. Compare with the request duration to split core-slow from dest-slow. |
| `eshu_api_authorizer_total` | `family`, `decision` (`allow`, `deny`) | Family authorizer judgments. The deny branch is unreachable in production today (shared key maps to AllScopes), so a `deny` here is the canary for the scoped-resolver day. |
| `eshu_api_readiness_total` | `result` (`ready`, `not_ready`), `reason` (`none`, `unconfigured`, `connection_refused`, `timeout`, `other`, `draining`) | Readiness probe verdicts. `draining` is filed once the process has begun its graceful drain: the probe answers `503` without dialing the core. Probes never pass through the instrumented chain, so this is the only series that observes them. A `not_ready` here explains the matching `local_503` spell on `/api/*`. |
| `eshu_api_delta_union_checks_total` | `result` (`ok`, `bad_request`, `unconfigured`, `admission_rejected`, `graph_unavailable`, `graph_deadline`, `cap`, `client_canceled`, `failed`) | Delta-union completeness checks answered by the flag-on local lane (`eshu-hq/eshu-api#169`). `admission_rejected` and `graph_unavailable` both answer 503 with `Retry-After: 2`; only this counter and the log line tell them apart. Silent while the flag is off. |
| `eshu_api_admin_mutation_lane_total` | `operation` (the eleven ops in `api/admin_mutation_lane.go`), `result` (`ok` 2xx, `rejected` 4xx, `failed` any other status or a panicking handler, `unconfigured`) | Admin mutation requests answered by a flag-on local lane (`eshu-hq/eshu-api#497`). `eshu_api_dispatch_total` is keyed by family, and `admin` and `recovery` each hold four mutations, so only this counter names the operation. `unconfigured` means the lane answered the local 503 without running a handler. While every flag is off, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_terminal_failure_reads_total` | `operation` (`collector_failures_query`, `acknowledgements_query`), `result` (`ok`, `bad_request`, `denied`, `unconfigured`, `projection_not_current`, `client_canceled`, `failed`) | Terminal-failure reads answered by a flag-on local lane (`eshu-hq/eshu-api#322` collector failures, `eshu-hq/eshu-api#321` acknowledgements). `unconfigured` covers the unset reader DSN, a reader role whose boot schema probe did not pass, and a standby (503); `projection_not_current` is an enabled instance (#322), or the instance of a hosted-sensitive acknowledgement (#321), whose #11715 projection is not current (fixed 500; compare core's `eshu_dp_collector_instance_projection_not_current_rows` gauge). Silent while the flag is off. |
| `eshu_api_content_library_panics_total` | `route` (the seven content POST paths in `api/content_compute.go`) | Content compute library panics the local lane contained (`eshu-hq/eshu-api#69` content section). Each contained panic also writes one error log (`content compute library panicked; contained`, with `route`, the panic Go type `panic_type`, and `stack` as `function file:line` frames, never the panic value) and sets error status on that request's `eshu-api.content.local` span, which wraps every local library call and carries `eshu.content.route`. If the library has not written yet, the caller gets a fixed 500. If it has, the connection aborts (`http.ErrAbortHandler`). While every content flag is off, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_library_panics_total` | `route` (storeless local compute paths in `api/library_panic.go`: `/api/v0/surface-inventory`, `/api/v0/visualizations/derive`, `/api/v0/service/report/compose`, `/api/v0/collector-extraction-readiness`, `/api/v0/collector-extraction-readiness/{family}`, `/api/v0/component-extensions`, `/api/v0/component-extensions/{component_id}/diagnostics`, `/api/v0/answer-quality/score`) | Storeless local compute library panics the local lane contained (`eshu-hq/eshu-api#312`, `#445`, `#442`, `#206`, `#207`, `#210`, `#211`, `#337`). `http.ErrAbortHandler` passes straight through after ending the span cleanly with zero panic telemetry and zero `"exception"` events; any other panic records one error log (`local compute library panicked; contained`, with `route`, `panic_type`, and `stack` as `function file:line` frames, never the panic value) and marks error status on that request's `eshu-api.library.local` span, which wraps every bounded local library call (`30s` budget) and carries closed-table `eshu.library.route`. Pre-write panics answer a fixed 500 error envelope; post-write panics end the span cleanly and abort (`http.ErrAbortHandler`). `internal/otelsdk` uses `sdktrace.WithoutPanicRecording()` so boundary and child spans ending inside a panicking library never record panic-value `"exception"` events. With zero panic traffic, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_audit_drops_total`, `eshu_api_audit_dropped_events_total` | none | Swallowed audit-append failures observed through the Leaf A drop-observer hook. Dest emits no audits today, so these rest at zero until the audit-append port lands. |

Outcome semantics follow the read-transport error rules: a `local_503`
is synthesized by dest (unconfigured origin, unreachable core,
unbuildable request) and never carries `Retry-After`; a
`local_retryable_503` is a dest-side retryable verdict that does carry
it (the flag-on delta-union lane: graph unavailable or its admission
cap full; the flag-on admin mutation lane, when a handler's 503
carries `Retry-After`; the flag-on storeless local compute lane when a library exceeds the `30s` dispatch budget with `Retry-After: 1`; the flag-on compare lane when `CompareHandler` exceeds the `30s` `CompareRequestBudget` before headers are written with `Retry-After: 1`; the flag-on services lane when `coreserve` exceeds the `30s` `ServicesRequestBudget` before headers are written with `Retry-After: 1`; the flag-on replatforming lane when `coreserve` exceeds the `30s` `ReplatformingRequestBudget` before headers are written with `Retry-After: 1`; the flag-on ecosystem lane when `coreserve` exceeds the `30s` `EcosystemRequestBudget` before headers are written with `Retry-After: 1`; the flag-on CI/CD lane when `coreserve` exceeds the `30s` `CICDRequestBudget` before headers are written with `Retry-After: 1`; the flag-on freshness lane when `coreserve` exceeds the `30s` `FreshnessRequestBudget` before headers are written with `Retry-After: 1`; the flag-on Wave 2E relationships lanes (`#433`/`#434`) when `WaveComputeRequestBudget` (`30s`) expires and `relationshipsBudgetWriter` suppresses `coreserve`'s `DeadlineExceeded` `500` so `waveComputeTerminal` answers `503` with `Retry-After: 1`; and the flag-on entities lane when `coreserve` exceeds the `30s` `EntitiesRequestBudget` before headers are written with `Retry-After: 1`); a relayed core
503 keeps the `Retry-After` the core sent only when the verdict was
marked retryable (`core_retryable_503` vs `core_503`). A truncated
mid-body relay keeps the already-sent core status and outcome: the
caller sees a transport error instead of a clean end (Refs
eshu-hq/eshu-api#129).

Shared non-content local compute panic containment (`api/local_panic.go`,
`eshu-hq/eshu-api#702`) wraps every non-content, non-storeless local
library dispatch: `http.ErrAbortHandler` passes straight through without
logging; any other panic emits one ERROR log (`local compute library
panicked; contained`, with `family`, `panic_type`, and `stack` as
`function file:line` frames, never the panic value). Pre-write panics
answer a fixed 500 JSON envelope and file `outcome="local_error"`;
post-write panics re-panic `http.ErrAbortHandler` to abort the response
without filing `local_error` (so alert on the `local compute library
panicked; contained` ERROR log alongside `local_error`).

Locally synthesized errors carry the closed reason in
`details.reason`, in both the plain and the negotiated-envelope
shapes: every local `401` names `authentication_required`, every
local `403` names `forbidden`, and a local `503 backend_unavailable`
names `unconfigured` when the origin is not configured and `other`
otherwise. The relay-lane `503` keeps its own closed set
(`connection_refused`, `timeout`, `other`, `unconfigured`; Refs
eshu-hq/eshu-api#129), and relayed core bytes never gain a `details`
field — dest only annotates errors it owns (Refs
eshu-hq/eshu-api#130).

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
(`internal/otelsdk`, `eshu-hq/eshu-api#513`) and `GET /metrics` writes
that registry after every series above. The hand-rolled bytes do not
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
| `eshu_dp_*` | as core defines them, scope `eshu/go/data-plane` | The coreserve library's own series, from the same instruments core-api registers. At zero traffic only `eshu_dp_supply_chain_impact_winners_resweep_in_flight_age_seconds` shows, with one `0` row per `path` (`audit`, `full`, `keyed`): `NewInstruments` registers that gauge for every binary, and it stays `0` here because eshu-api runs no resweep. Library store calls add `eshu_dp_postgres_query_duration_seconds` with `operation` and `store`. |
| `eshu_api_metrics_gather_errors_total` | none beyond the constant labels | Tail families a scrape could not gather. It starts at `0`. When it rises, the healthy families are still served and one ERROR line, `eshu-api metrics scrape dropped OTEL families that failed to gather`, names the failing family (`error_count`, `error`, capped at 2048 bytes). |
| `eshu_api_db_pool_max_open_connections`, `eshu_api_db_pool_open_connections`, `eshu_api_db_pool_in_use_connections`, `eshu_api_db_pool_idle_connections` | `pool` | Gauges read from `sql.DBStats` at scrape time for each pool registered through `otelsdk.Providers.RegisterDBStats`. `in_use` at `max_open` means callers are queueing. |
| `eshu_api_db_pool_waits_total`, `eshu_api_db_pool_wait_duration_seconds_total` | `pool` | Cumulative waits for a free connection and the seconds spent waiting. A rising `rate()` is pool starvation. |
| `eshu_api_db_pool_connect_failures_total` | `pool`, `reason` (`canceled`, `timeout`, `superuser`, `not_primary`, `read_only`, `auth`, `refused`, `dns`, `unavailable`) | Failed pool connects, counted once per dial at the pool's connector, the background opener's dials included. Registered with a `0` row for every `pool` and `reason` (18 series for the two auth-G2 pools, 27 with the auth-G3 admin read pool, 27 with the auth-G4 session write pool instead, 36 with both), so the first failure is an `increase()`. `refused` is a typed `ECONNREFUSED` (nothing listens at the address), `dns` a typed lookup failure, `auth` SQLSTATE class 28, and `superuser`, `not_primary`, `read_only` the primary-pin refusals; `unavailable` is every other failure, a TLS refusal included. Query-time errors, such as a revoked grant (`42501`), are not connect failures and do not move it. Present only when the G2 reads are mounted; the admin read pool's rows only when the G3 reads are mounted too, and the session write pool's only when the G4 routes are mounted. The identity login pool adds nine more rows (`pool="auth_library_identity_login"`) only when the auth-G5a routes are mounted (`eshu-hq/eshu-api#581`), and the identity write pool nine more (`pool="auth_library_identity_write"`) only when the auth-G5b routes are mounted (`eshu-hq/eshu-api#582`). The admin write pool adds nine more (`pool="auth_library_admin_write"`) only when the auth-G6a routes are mounted (`eshu-hq/eshu-api#594`). The provider write pool adds nine more (`pool="auth_library_provider_write"`) only when the auth-G6b routes are mounted (`eshu-hq/eshu-api#597`). The provider read pool adds nine more rows (`pool="auth_library_provider_read"`) only when the auth-G6c provider-config reads are mounted (`eshu-hq/eshu-api#600`), and the provider probe pool nine more (`pool="auth_library_provider_probe"`) only when the auth-G6d routes are mounted (`eshu-hq/eshu-api#603`). The SAML login pool adds nine more (`pool="auth_library_saml_login"`) only when the auth-G7a routes are mounted (`eshu-hq/eshu-api#606`). |
| `eshu_api_auth_audit_events_total` | `result` (`ok`, `error`) | Governance audit events the auth-G2, auth-G3, auth-G4, auth-G5a, auth-G5b, auth-G6a, auth-G6b, auth-G6d and auth-G7a libraries appended through the audit pool (one counter: every mux shares the counted appender, and the auth-G4 wiring's token lifecycle rows the auth-G5a wiring's credential rows, the auth-G5b wiring's identity rows, the auth-G6a wiring's admin identity and sign-in-policy rows, the auth-G6b wiring's provider-config rows and the auth-G6d wiring's enable and test-connection rows count on it through the one audit decorator). Both results start at `0`. The library drops append errors, so a rising `error` rate is lost audit rows; each failed batch also logs `eshu-api auth audit append failed; the library dropped the events` at WARN with `events` and `reason` (`canceled`, `deadline`, `other`), never the driver text. Present only when the G2 reads are mounted. |


`pool` is a code constant matching `^[a-z][a-z0-9_]*$`, registered once
per pool. With the auth-G2 reads mounted (`eshu-hq/eshu-api#514`) the
session and audit pools register as `auth_library_session` and
`auth_library_audit`; otherwise no pool registers. With the auth-G3 admin
reads mounted too (`eshu-hq/eshu-api#557`) the admin read pool registers
as `auth_library_admin_read`. With the auth-G4 session and token
lifecycle routes mounted (`eshu-hq/eshu-api#569`) the session write pool
(`eshu-hq/eshu-api#568`) registers as `auth_library_session_write`. With
the auth-G5a self-service credential routes mounted (`eshu-hq/eshu-api#581`)
the identity login pool (`eshu-hq/eshu-api#579`) registers as
`auth_library_identity_login`, and with the auth-G5b operator and first-run
routes mounted (`eshu-hq/eshu-api#582`) the identity write pool registers as
`auth_library_identity_write`. With the auth-G6a admin identity and
sign-in-policy writes mounted (`eshu-hq/eshu-api#594`) the admin write
pool registers as `auth_library_admin_write`, and with the auth-G6b
provider-config writes mounted (`eshu-hq/eshu-api#597`) the provider
write pool registers as `auth_library_provider_write`, and with the
auth-G6c provider-config reads mounted (`eshu-hq/eshu-api#600`) the
provider read pool registers as `auth_library_provider_read`. With the
auth-G6d provider-config enable and test-connection mounted
(`eshu-hq/eshu-api#603`) the provider probe pool registers as
`auth_library_provider_probe`, and with the auth-G7a SAML routes mounted
(`eshu-hq/eshu-api#606`) the SAML login pool registers as
`auth_library_saml_login`; a pool whose routes are not mounted registers
no series. The OAuth login pool (`eshu-hq/eshu-api#592`) is reserved the
label `auth_library_oauth_login`; no series carries it until the
auth-G7b routes mount on it, so this build emits nothing new for it. An
admin mutation lane turned ON with a
wirer (`eshu-hq/eshu-api#336`, `workflow_retire_unclaimed` first) registers
one writer pool per ON lane as `admin_mutation_<operation>` (for example
`admin_mutation_workflow_retire_unclaimed`) and the separate governance
audit pool as `admin_mutation_audit`; with every lane OFF none registers.
The replay lane (`eshu-hq/eshu-api#331`) registers `admin_mutation_replay`,
and core's handler emits `eshu_dp_reducer_requeue_total{reason="admin_replay"}`
and `eshu_dp_superseded_generation_fence_total` on the lane instruments.

With the `collector_failures_acknowledge` lane on (`eshu-hq/eshu-api#320`),
eshu-api emits `eshu_dp_collector_terminal_failure_acknowledgements_total`
(`outcome` `acknowledged`, `duplicate`, `refused`) and its writer pool
registers as `admin_mutation_collector_failures_acknowledge`.

The reopen lane (`eshu-hq/eshu-api#330`) registers `admin_mutation_reopen`,
and core's store emits `eshu_dp_reducer_requeue_total{reason="admin_reopen"}`
on the lane instruments.

The skip lane (`eshu-hq/eshu-api#334`) registers `admin_mutation_skip`,
and the lane files `eshu_api_admin_mutation_lane_total{operation="skip"}`
per request on the lane instruments.
The reindex lane (`eshu-hq/eshu-api#329`) registers `admin_mutation_reindex`;
core's handler emits no `eshu_dp_*` series on the lane instruments, only the
host's `eshu_api_admin_mutation_lane_total{operation="reindex"}`.
The refinalize lane (`eshu-hq/eshu-api#328`) registers
`admin_mutation_refinalize`; core's handler emits
`eshu_dp_recovery_scopes_skipped_total` on the lane instruments beside the
host's `eshu_api_admin_mutation_lane_total{operation="refinalize"}`.
The recover-generations lane (`eshu-hq/eshu-api#327`) registers
`admin_mutation_recover_generations`; core's handler emits
`eshu_dp_recovery_scopes_skipped_total` on the lane instruments beside the
host's `eshu_api_admin_mutation_lane_total{operation="recover_generations"}`.
The repository-retirements lane (`eshu-hq/eshu-api#333`) registers
`admin_mutation_repository_retirements`; core's handler emits
`eshu_dp_repository_retirements_total` (by trigger outcome) and
`eshu_dp_repository_retirements_purged_total` on the lane instruments
beside the host's
`eshu_api_admin_mutation_lane_total{operation="repository_retirements"}`.
The collector-failure reader pool (`eshu-hq/eshu-api#322`, either read
flag on) registers as `collector_failure_read`, adds 2 at the default
ceiling to the same joint primary-line check, and reuses the auth
library's or the mutation lanes' providers before building its own.
The code-flow reader pool (`eshu-hq/eshu-api#383`, any code-flow
compute flag on) registers as `code_flow_read`, adds 2 at the default ceiling to
the same joint primary-line check (it validates its seven-term
prefix; later openers extend the sum), and reuses an earlier lane's
providers before building its own.
The findings reader pool (findings drive PR1, opened when any of the six
findings compute flags or `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` (`#241`)
is on, or lazily via `b.findingsReader.source()` when
`ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` or
`ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` is on with
`ESHU_API_KEY` set) registers as `findings_read` (store span name
`"findings read"`, shared by the findings lanes, investigations drift
(`#241`), and Wave 2 semantic evidence routes `#274`/`#275` at `+0` grants
and `+0` `poolbudget` terms), adds 2 at the default ceiling as the twelfth
term of the same joint primary-line check (51 of 124 at full sibling
defaults under the 2026-12-05 ops-qa re-census; its check validates that
twelve-term prefix), and reuses an earlier lane's providers (including
`b.waveTelemetry` if lazily warmed later) while exposing
`b.findingsReader.tel` through `existingWaveTelemetry` before building
its own. The package-registry reader
pool (#248-#254, its compute flag on) registers as
`package_registry_read`, adds 2 at the default ceiling as the
thirteenth term (53 of 124 at full sibling defaults; its check
validates that thirteen-term prefix), and reuses an earlier lane's
providers, the findings reader's included, before building its own.
The content reader pool (`eshu-hq/eshu-api#400`-`#406`, any content
compute flag on with a valid local embedder value, a blank or
`production` `ESHU_QUERY_PROFILE`, a shared key and a set
`ESHU_API_CONTENT_READ_DSN`) registers as `content_read`, adds 2
at the default ceiling as the fourteenth term of the same joint
primary-line check (55 across the fourteen-term prefix against the 124
share; its check validates that fourteen-term prefix), and reuses an
earlier lane's providers, the findings and package-registry readers'
included, before building its own. The semantic search reader pool
(`eshu-hq/eshu-api#441`, `ESHU_API_SEMANTIC_SEARCH_COMPUTE` on with a
valid local embedder value, a blank or `production`
`ESHU_QUERY_PROFILE`, a shared key, no provider-profiles block, and a
set `ESHU_API_SEARCH_READ_DSN`) registers as `search_read`, adds 2 at
the default ceiling as the fifteenth term of the same joint
primary-line check (57 across the fifteen-term prefix against the 124
share; its check validates that fifteen-term prefix), and reuses an
earlier lane's providers, the content reader's included, before
building its own. The work-item evidence reader pool
(`eshu-hq/eshu-api#313`, `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` on with
a blank or `production` `ESHU_QUERY_PROFILE`, a shared key, and a set
`ESHU_API_WORK_ITEMS_READ_DSN`) registers as `work_items_read`, adds 2
at the default ceiling as the sixteenth term of the same joint
primary-line check (59 across the sixteen-term prefix against the 124
share; its check validates that sixteen-term prefix), and reuses an
earlier lane's providers before building its own. The service-catalog
reader pool (`eshu-hq/eshu-api#276`, `ESHU_API_SERVICE_CATALOG_COMPUTE`
on with a blank or `production` `ESHU_QUERY_PROFILE`, a shared key, and
a set `ESHU_API_SERVICE_CATALOG_READ_DSN`) registers as
`service_catalog_read`, adds 2 at the default ceiling as the
seventeenth term of the same joint primary-line check (61 across the
seventeen-term prefix against the 124 share; its check validates that
seventeen-term prefix), and reuses an earlier lane's providers before
building its own. The Wave 2 manifest reader pool
(`eshu-hq/eshu-api#268`, `ESHU_API_MANIFEST_COMPUTE` on with a shared
key and a set `ESHU_API_MANIFEST_READ_DSN`) registers as
`manifest_read`, adds 2 at the default ceiling via
`reservePrimaryLinePool` as the eighteenth term (63 across the
eighteen-term prefix against the 124 share; its check validates that
eighteen-term prefix), and reuses an earlier lane's providers before
building its own. The Wave 2 correlations reader pool
(`eshu-hq/eshu-api#244`, `#246`, `ESHU_API_KUBERNETES_COMPUTE` or
`ESHU_API_OBSERVABILITY_COMPUTE` on with a shared key and a set
`ESHU_API_CORRELATIONS_READ_DSN`) registers as `correlations_read`,
adds 2 at the default ceiling via `reservePrimaryLinePool` as the
nineteenth term (65 across the nineteen-term prefix against the 124
share; its check validates that nineteen-term prefix), and reuses an
earlier lane's providers before building its own. The Wave 2 incident
reader pool (`eshu-hq/eshu-api#233`, `ESHU_API_INCIDENT_COMPUTE` on
with a shared key and a set `ESHU_API_INCIDENT_READ_DSN`) registers as
`incident_read`, adds 2 at the default ceiling via
`reservePrimaryLinePool` as the twentieth term (67 across the
twenty-term prefix against the 124 share; its check validates that
twenty-term prefix), and reuses an earlier lane's providers before
building its own. The codeowners reader pool
(`eshu-hq/eshu-api#205`, `ESHU_API_CODEOWNERS_COMPUTE` on with an
enforcement source and a set `ESHU_API_CODEOWNERS_READ_DSN`) registers
as `codeowners_read`, adds 2 at the default ceiling as the twenty-first
term of the same joint primary-line check (69 across the
twenty-one-term prefix against the 124 share; its check validates that
twenty-one-term prefix), and reuses an earlier lane's providers, the
findings, package-registry, content, semantic search, work-item
evidence, service-catalog, Wave 2 manifest, Wave 2 correlations, and
Wave 2 incident readers' included, before building its own. The compare
reader pool (`eshu-hq/eshu-api#399`, `ESHU_API_COMPARE_COMPUTE` on with
an enforcement source and a set `ESHU_API_COMPARE_READ_DSN`) registers
as `compare_read` (store span name `"compare read"`), adds 2 at the
default ceiling as the twenty-second term of the same joint
primary-line check (71 across the twenty-two-term prefix against the 124
share; its check validates that twenty-two-term prefix), and
reuses an earlier lane's providers (work-item evidence, service-catalog,
Wave 2, and codeowners included) before building its own. The services
reader pool (`eshu-hq/eshu-api#277,#278,#279,#281`,
`ESHU_API_SERVICES_COMPUTE` on with a shared key (`ESHU_API_KEY`) and a set
`ESHU_API_SERVICES_READ_DSN`, or lazily warmed via `b.servicesReader` by a
consuming Wave 2 lane during `applyWaveComputeLanes`) registers as `services_read` (store span
name `"services read"`), adds 2 at the default ceiling as the
twenty-third term of the same joint primary-line check (and is included
in `validateCurrentPrimaryLine`, `reservePrimaryLinePool`,
`codeownersPrimaryLine`, and `comparePrimaryLine` whenever lazily opened
before `applyServicesCompute`), logs `services schema probe
passed` / `services schema probe failed` / `services schema probe did
not pass` and `services compute lane wired` (closed vocabularies, never
DSNs), and reuses an earlier lane's providers (work-item evidence,
service-catalog, Wave 2, codeowners, and compare included) before building its own (via
`existingPostServicesTelemetry`, sharing `b.wave5Telemetry` as well and
exposing `b.servicesReader.tel` through `existingWaveTelemetry` and
`existingPostServicesTelemetry` when lazily warmed first). Likewise,
lazy `supply_chain_read` (`supplyChainReaderRuntime`, serialized with
`sync.Mutex`) consults `existingPostServicesTelemetry` when opened lazily
in Wave 5 (for `#280` `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`) so
both `services_read` and `supply_chain_read` share a single OTEL set and
never replace an earlier `/metrics` appender.
The remaining 12 Unit 1A default-OFF dark-compute route seams
(`ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE`,
`ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE`, `ESHU_API_IMAGES_COMPUTE`,
`ESHU_API_IMAGES_TAG_HISTORY_COMPUTE`,
`ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE`,
`ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE`,
`ESHU_API_QUERY_PLAYBOOKS_COMPUTE`,
`ESHU_API_QUERY_PLAYBOOKS_RESOLVE_COMPUTE`,
`ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE`,
`ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE`,
`ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE`,
`ESHU_API_WORKLOADS_CONTEXT_COMPUTE`, and
`ESHU_API_WORKLOADS_STORY_COMPUTE`) add zero new PostgreSQL pools (`+0`
`poolbudget` terms — eight storeless lanes open no backends, `images`
reuses `graphread.QueryRunner` under `"images graph read"`, and
`workloads` lazily reuses `b.servicesReader` + `graphread.QueryRunner`)
and record standard `via="native"` / `via="relay"` dispatch and
authorizer metrics at `waveComputeTerminal`. The Wave 2
semantic evidence lanes (`ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` for
`#274` and `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` for
`#275`, `cmd/eshu-api/semantic_boot.go`, family `semantic`) are wired
via lazy reuse of `b.findingsReader.source()` (`findings_read` pool,
`"findings read"` `postgresql/read` store spans, `+0` grants / `+0`
`poolbudget` terms; `findingsReaderRuntime.build()` reuses an earlier
lane's OTEL providers or builds `otel_providers` once alongside
`findings_read_pool` before `findingsread.Probe`, and `waveTelemetry`
then reuses `existingWaveTelemetry`, including `b.findingsReader.tel`,
after reader readiness), recording `via="native"`
(`local_ok`, `local_503`, `local_retryable_503` on 30 s budget expiry,
`denied`) with `core_latency_ms=0` and `via="relay"` dispatch/authorizer
metrics at `waveComputeTerminal`. The shared cloud reader pool (`internal/cloudread`,
`ESHU_API_CLOUD_READ_DSN`, opened at most once per boot via
`cloudLaneRuntime` for Wave 2A cloud routes `#202`, `#203`, `#204`, and
`#370`) registers as `cloud_read` (store span name `"cloud read"`,
connect-failure counter keyed by closed `adminwrite.ConnectReason`,
drain closer `cloud_read_pool`), adds 2 at the default ceiling via
`reservePrimaryLinePool` as the twenty-fourth primary-line consumer,
logs `cloud reader pool configured` and `cloud schema probe passed` /
`cloud schema probe failed` / `cloud schema probe did not pass` (closed
vocabularies, never DSNs), and reuses an earlier lane's providers before
building its own; dual-store cloud lanes (`#203`, `#204`) emit Neo4j
store spans under `"cloud graph read"` on the shared `graphread`
`QueryRunner`. The shared evidence reader pool (`internal/evidenceread`,
`ESHU_API_EVIDENCE_READ_DSN`, opened at most once per boot via
`evidenceReaderFor` for consuming Wave 2 evidence `#221/#223/#409` and
deployable-unit `#240` lanes) registers as `evidence_read` (store span
name `"evidence read"`), adds 2 at the default ceiling via
`reservePrimaryLinePool` as the twenty-fifth primary-line consumer
alongside pre-allocated `cloud_read` (twenty-fourth, +2) and `infra_read`
(twenty-sixth, +2) — bringing the twenty-six-consumer prefix to 79 of
124 per replica — logs `evidence reader pool configured` and `evidence
schema probe passed` / `evidence schema probe failed` / `evidence schema
probe did not pass` (closed vocabularies, never DSNs), and reuses an
earlier lane's providers before building its own. The live evidence
bundle lane (`eshu-hq/eshu-api#222`, `ESHU_API_EVIDENCE_BUNDLE_COMPUTE`)
opens no new reader package or `poolbudget` term; it reuses `status_read`
(`statusReaderRuntime`, preserving `b.waveTelemetry` on lazy warm) and
`status_graph_read` (`statusGraphRuntime`), failing closed `503` unless
both stores are ready. The infra aggregate reader pool
(`internal/infraread`, `ESHU_API_INFRA_READ_DSN`, opened at most once
per boot by `cmd/eshu-api/infra_boot.go` when
`ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` (`#235`) or
`ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE` (`#236`) is on with a
shared key; never opened when only `#428` relationships and/or `#429`
resources/search are on) registers as `infra_read` (PostgreSQL store
span name `"infra read"`), adds 2 at the default ceiling via
`reservePrimaryLinePool` as the twenty-sixth primary-line consumer
(`poolbudget.InfraReadDefaultMaxConns = 2`; 26-consumer prefix `79`
under single-admin-lane accounting, full 30-consumer
`PrimaryDefaultDemand() = 107` of `124`), logs `infra
reader pool configured` and `infra schema probe passed` / `infra schema
probe failed` / `infra schema probe did not pass` (closed vocabularies,
never DSNs), and reuses an earlier lane's providers before building its
own; all four Wave 2C infra routes (`#235`, `#236`, `#428`, `#429`) emit
Neo4j read store spans named `"infra graph read"` over the shared
`graphread.QueryRunner`. The replatforming reader pool
(`ESHU_API_REPLATFORMING_COMPUTE` on with `ESHU_API_KEY` and
`ESHU_API_REPLATFORMING_READ_DSN` set) registers as
`replatforming_read` (store span name `"replatforming read"`), adds 2 at
the default ceiling via `postServicesPrimaryLineTerms` as the
twenty-seventh primary-line consumer (27-term prefix 81 of 124 per
replica on `1 + 1` replicas, 914 of 1000 server connections, and
`81 <= 82` / 995 of 1000 on `2 + 1` replicas), logs `replatforming
reader pool configured` and `replatforming schema probe passed` /
`replatforming schema probe failed` / `replatforming schema probe did
not pass` (closed vocabularies, never DSNs), and reuses an earlier
lane's providers via `existingPostServicesTelemetry` (caching on
`wave5Telemetry`) before building its own. The CI/CD reader pool
(`internal/cicdread`, `ESHU_API_CICD_COMPUTE` on with a blank or
`production` `ESHU_QUERY_PROFILE`, shared key, and set
`ESHU_API_CICD_READ_DSN`) registers as `cicd_read` (store span name
`"cicd read"`), adds `CicdReadConns = 2` via
`postServicesPrimaryLineTerms` as the twenty-eighth primary-line
consumer (28-term prefix 83 of 124 per replica, 918 of 1000 across
`1 + 1` replicas; on `2 + 1` replicas 83 exceeds the 82 share at
1001 > 1000), logs `cicd reader pool configured`, `cicd schema probe
passed` / `cicd schema probe failed` / `cicd schema probe did not pass`,
and `cicd compute lane wired` (closed vocabularies, never DSNs), and
reuses an earlier lane's providers via `existingPostServicesTelemetry`
(cached on `wave5Telemetry`) before building its own. The four Wave 2D
investigations compute lanes
(`ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE` `#240`,
`ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` `#241`,
`ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` `#242`, and
`ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` `#243`) add zero new
pools (`+0` primary-line demand), reusing `evidence_read` (opened when an
evidence or `#240` compute flag is on), `findings_read` (opened when any
findings compute flag or `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` `#241` is
on), `impact_read` (opened when `ESHU_API_IMPACT_COMPUTE` or
`ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` `#242` is on), and
`supply_chain_read` (opened when `ESHU_API_SUPPLY_CHAIN_COMPUTE` or
`ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` `#243` is on)
respectively (all preserving any prior `waveTelemetry` providers) and
emitting graph store spans `"investigations services graph read"` (`#242`)
and `"investigations supply-chain graph read"` (`#243`) on the shared
`graph_read` slots semaphore. The freshness reader pool (`internal/freshnessread`,
`ESHU_API_FRESHNESS_READ_DSN`, opened when `ESHU_API_FRESHNESS_COMPUTE`
is on with `ESHU_API_KEY`) registers as `freshness_read` (store span
name `"freshness read"`), adds 2 at the default ceiling via
`postServicesPrimaryLineTerms` as the twenty-ninth primary-line consumer
(`FreshnessReadConns = 2`; 29-term prefix 85 of 124 per replica, 922 of
1000 across `1 + 1` replicas), logs `freshness reader pool configured`
and `freshness schema probe passed` / `freshness schema probe failed` /
`freshness schema probe did not pass` (closed vocabularies, never DSNs),
and reuses `existingPostServicesTelemetry` before building its own
`wave5Telemetry`. The strictly Neo4j-only Wave 2E relationships lanes
(`#433` `POST /api/v0/relationships/catalog` behind
`ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE` and `#434` `POST
/api/v0/relationships/edges` behind
`ESHU_API_RELATIONSHIPS_EDGES_COMPUTE`, wired in
`cmd/eshu-api/relationships_boot.go`) open zero PostgreSQL pools (zero
`poolbudget` delta), reuse `deps.waveTelemetry()` (or build lane-owned
`otel_providers` closed via `otel_providers`), emit Neo4j read store
spans named `"relationships graph read"` over the shared
`graphread.QueryRunner`, and wrap `coreserve` with
`relationshipsBudgetWriter` so `WaveComputeRequestBudget` (`30s`) expiry
answers `503 backend_unavailable` + `Retry-After: 1`
(`outcome="local_retryable_503"`) while non-budget `500`s, `504`s, and
`503`s pass through unchanged. The entity reader pool
(`eshu-hq/eshu-api#220,#408`, `ESHU_API_ENTITIES_COMPUTE` on with
`ESHU_API_KEY` and `ESHU_API_ENTITY_READ_DSN`) registers as `entity_read`
(store span name `"entity read"`), adds `EntityReadConns = 2` via
`postServicesPrimaryLineTerms` as the thirtieth and final primary-line
consumer — bringing the thirty-consumer `PrimaryDefaultDemand()` (with
all eleven admin-mutation writer pools plus audit, `24`) to 107 of 124
per replica (leaving 17 spare, 966 of 1000 on `1 + 1` replicas; a
hypothetical `2 + 1` surge share of 82 refuses at 107 / 1073 of 1000
while 82 passes at 998) — logs `entity reader pool configured`, `entity
schema probe passed` / `entity schema probe failed` / `entity schema
probe did not pass`, and `entities compute lane wired` (closed
vocabularies, never DSNs), and reuses `existingPostServicesTelemetry`
before building its own.
Connection budget: the auth library pools' `max_open` ceilings sum
to the per-replica primary-line demand, 26 at the defaults with all
twelve set (session 4, audit 2, admin read 2, session write 2, identity
login 2, identity write 2, admin write 2, provider write 2, provider
read 2, provider probe 2, SAML login 2, OAuth login 2; 14 before the
six G6/G7 pools), out of the 124-per-replica share (2026-12-05 ops-qa
re-census: 1000 max_connections, 692 standing fleet, 60 headroom,
1 + 1 replicas) they split with the admin writer pools and reader
lanes. Only configured pools count. One enabled admin mutation lane
reserves 4 at the defaults (30 of 124 with these pools) and each
further lane adds its own, with 98 the ceiling the joint check admits
next to the twelve auth pools. Re-census before enabling primary-line
pools on another cluster or after changing standing-fleet pool maxima;
capture the live `max_connections` and standing fleet, the backends
per role, the auth audit pool wait (`eshu_api_db_pool_wait_duration_seconds_total{pool="auth_library_audit"}`),
and login p99 with pod CPU throttling at 10 logins/s
([configuration](reference/configuration.md)). A pool closed during
the drain keeps reporting its final counts.

An admin mutation lane turned ON (`eshu-hq/eshu-api#336`) logs two boot
events, both from closed vocabularies and integers (no DSN, role login,
or error text). `admin mutation pools configured` (info) carries
`configured` and `missing` (the operation names with and without a
writer DSN), `audit` (whether the audit DSN is present),
`opens_pools` (false when no writer DSN is set, so no pool opens even if
the audit DSN is present), `per_replica_conns`, and `primary_line_total` (the joint primary-line
demand with the auth library pools). `admin mutation schema probe
passed` (info), `admin mutation schema probe unknown: the database is
ahead of the pinned core; lane left unconfigured` (warn), `admin mutation schema probe
incompatible` (warn) and `admin mutation schema probe failed` (warn) each
carry `role` (`audit`, or `<operation> writer` for a lane's writer role,
for example `replay writer`), `verdict` (`compatible`,
`unknown`, `incompatible`, `failed`), `duration_ms`, and, except `failed`,
the integers `migrations_expected`, `migrations_missing`,
`migrations_changed`, `migrations_unrecognized` and `findings`; `failed`
carries `reason` instead (`input`, `connect_<connect reason>`, `timeout`,
`canceled`, `failed`). `incompatible`, `unknown` and `failed` leave that
lane's route answering the local `503` (`"reason":"unconfigured"`); only
`compatible` serves (the `unknown` policy is owner decision 8 in the
[admin mutations record](decisions/admin-mutations/README.md)).

The auth-G2 reads file the dispatch row on the native lane with
`local_ok` for non-5xx library answers, `local_error` for non-`503`
5xx library answers (including recovered panics), and `local_503` (or
`local_retryable_503` when the library set `Retry-After`) for a library
`503` or the unconfigured lane. They never file a core outcome or a core
latency. The request log line says `retry_after=true` beside
`local_retryable_503`. Families: `browser_session`, `session_list`,
`profile`. With the compute flag on and the G2 reads unmounted (a G2 DSN
unset, or no auth enforcement source), the boot logs one WARN,
`auth-G2 routes are not mounted: ...`, with `flag` and `absent` (the
missing variable names, never a value); the three routes then answer the
local `503` and log no WARN per request.

The auth-G3 admin reads (`eshu-hq/eshu-api#557`) file the same way: the
native lane, `local_ok` for non-5xx library answers, `local_error` for
non-`503` 5xx library answers, and `local_503` or `local_retryable_503`
for `503` answers, never a core outcome.
Their families are the existing ones for those paths (`classifyFamily`).
With the compute flag on and the G3 reads unmounted (the admin read DSN,
a G2 DSN, or an enforcement source absent), the boot logs one WARN,
`auth-G3 routes are not mounted: ...`, with `flag` and `absent`; the nine
routes then answer the local `503` and log no WARN per request. The
library logs a failed store read at ERROR (`admin list ... failed`,
`admin audit summary failed`, `admin sign-in policy read failed`) with
the pool's redacted connect error, which names the pool and a closed
reason, never a host or role. The three provider-config reads keep the
core relay and its signals.

The auth-G4 session and token lifecycle routes (`eshu-hq/eshu-api#569`)
file the same way on the native lane, never a core outcome, with one
addition on the six writes (see the write budget below):
`local_unknown_outcome_503`. With the compute flag on and the G4 routes
unmounted (the session write DSN, a G2 DSN, or an enforcement source
absent), the boot logs one WARN, `auth-G4 routes are not mounted: ...`,
naming the seven routes (from the seam's own list, `api.AuthG4Routes`),
with `flag` and `absent`; the seven routes then answer the local `503`
and log no WARN per request. The four token routes append a
`token_lifecycle` audit row through the auth-G4 wiring's audit decorator,
which runs each append on a context the request's end cannot cancel
(bounded by 500ms) and counts it on `eshu_api_auth_audit_events_total`,
so an append lost to an expired request shows as `result="error"`
instead of disappearing.

The auth-G5a self-service credential routes (`eshu-hq/eshu-api#581`:
local login, password rotate, break-glass session, TOTP begin and
confirm) file on the native lane through the auth-G4 write lane, never a
core outcome: a library `2xx` first written after the deadline (a
login's `Set-Cookie`, a TOTP begin's secret) passes and files `local_ok`
with `failure=late_commit`; any other late answer files
`local_unknown_outcome_503`. With the compute flag on and the G5a routes
unmounted (the identity login DSN, a G2 DSN, or an enforcement source
absent), the boot logs one WARN, `auth-G5a routes are not mounted: ...`,
naming the five routes (from the seam's own list, `api.AuthG5aRoutes`),
with `flag` and `absent`; the routes then answer the local `503` and log
no WARN per request. The library wiring info line carries
`auth_g5a_mounted`. All five routes append a governance audit row on
every outcome, an anonymous failed login included, through the same
audit decorator on the two-connection audit pool; a flood of failed
logins that saturates that pool shows as
`eshu_api_auth_audit_events_total{result="error"}`. The lane never reads
the request body: the request log line, the dispatch series and the pool
series never carry a body, a query, a password, a TOTP or recovery code,
a break-glass code, a `Set-Cookie` or a CSRF value
(`TestAuthG5aRequestLogNeverCarriesBodyOrSecrets`). No metric family is
added.

The ten auth-G5b operator and first-run routes (`eshu-hq/eshu-api#582`:
bootstrap, break-glass enable, invitation create and accept, the admin
password reset, MFA reset and disable, and the setup claim, admin and
MFA steps) file the same way as the auth-G4 writes, never a core
outcome. With the compute flag on and the G5b routes unmounted (the
identity write DSN, a G2 DSN, or an enforcement source absent), the boot
logs one WARN, `auth-G5b routes are not mounted: ...`, naming the ten
routes (from the seam's own list, `api.AuthG5bRoutes`), with `flag` and
`absent` (variable names, never values); the ten routes then answer the
local `503` and log no WARN per request. The library wiring info line
carries `auth_g5b_mounted` and names `auth-G5b` among the mounted waves.
Every G5b route except invitation accept appends its governance audit
rows (some on every outcome, some only on success or denial; see
`docs/decisions/auth-g5b-census.md`) through the same audit-pool
decorator as the auth-G4 token routes, so those rows count on
`eshu_api_auth_audit_events_total`. The G5b answers carry one-time
secrets (invite and break-glass codes, setup recovery codes, the session
cookie and CSRF token): the lane never reads the request body, and the
request log line, spans and metrics carry no body, query, password,
code, `Set-Cookie` or CSRF value
(`TestAuthG5bRequestLogNeverCarriesBodyOrSecrets`).

The six auth-G6a admin identity and sign-in-policy write routes
(`eshu-hq/eshu-api#594`: invitation revoke, role-assignment grant and
revoke, IdP group mapping create and delete, and the sign-in policy
`PATCH`) file the same way as the auth-G4 writes, never a core outcome.
With the compute flag on and the G6a routes unmounted (the admin write
DSN, a G2 DSN, or an enforcement source absent), the boot logs one WARN,
`auth-G6a routes are not mounted: ...`, naming the six routes (from the
seam's own list, `api.AuthG6aRoutes`), with `flag` and `absent` (variable
names, never values); the six routes then answer the local `503` and log
no WARN per request. The library wiring info line carries
`auth_g6a_mounted` and names `auth-G6a` among the mounted waves. Every G6a
route appends its governance audit rows through the same audit-pool
decorator as the auth-G4 token routes, so they count on
`eshu_api_auth_audit_events_total`; the admin write role holds nothing on
the audit table. The bodies carry raw external group names the library
stores only hashed: the lane never reads the request body, and the
request log line, the library's spans and the metrics carry no body,
query, shared key, cookie or CSRF value
(`TestAuthG6aRequestLogNeverCarriesBodyQueryOrSecrets`, and against the
real library `TestFixture_AuthG6aRealLibraryTelemetryCarriesNoSecrets`).
No `eshu_api_*` family is added; a `require_sso` `PATCH` moves core's
`eshu_dp_auth_sign_in_policy_guardrail_total` on the shared library
instruments, as it does on core-api (the `eshu_dp_*` row).

The four auth-G6b provider-config writes (`eshu-hq/eshu-api#597`:
create, update, revert, and disable) file the same way as the auth-G4
writes, never a core outcome. With the compute flag on and the G6b
routes unmounted (the provider write DSN, a G2 DSN, or an enforcement
source absent), the boot logs one WARN, `auth-G6b routes are not mounted:
...`, naming the four routes (from the seam's own list,
`api.AuthG6bRoutes`), with `flag` and `absent` (variable names, never
values); the four routes then answer the local `503` and log no WARN per
request. The library wiring info line carries `auth_g6b_mounted` and
names `auth-G6b` among the mounted waves. Every G6b route appends one
governance audit row on every outcome through the same audit-pool
decorator as the auth-G4 token routes, so those rows count on
`eshu_api_auth_audit_events_total`. The create and update bodies carry
an IdP `client_secret` or SAML `sp_private_key`: the lane never reads the
request body, and the request log line, spans and metrics carry no body,
query, secret, bearer, cookie or CSRF value
(`TestAuthG6bRequestLogNeverCarriesBodyQueryOrSecrets`,
`TestFixture_AuthG6bRealLibraryLogsCarryNoSecrets`). The library's own
store-failure line, `admin provider config write failed`, goes to the
process default `slog` logger (stderr), not the eshu-api JSON logger,
with the driver error text and no request value. No metric family is
added.

The four auth-G7b OIDC and GitHub login routes (`eshu-hq/eshu-api#609`:
login start and callback for each family) file as G1-local outcomes while
the lane stays unmounted, never a core outcome. With the compute flag on
and the G7b routes unmounted (the oauth login DSN, a G2 DSN, an
enforcement source, or the guarded login egress client absent), the boot
logs one WARN, `auth-G7b routes are not mounted: ...`, naming the four
routes (from the seam's own list, `api.AuthG7bRoutes`), with `flag` and
`absent` (variable names, never values); the four routes then answer the
local `503` and log no WARN per request. With either IdP family configured
as live, the boot refuses instead, naming the flag and the guard
requirement, never a value. The library wiring info line carries
`auth_g7b_mounted` (false until the mountable form lands). The login start
legs carry no body; the callback legs carry the OAuth `code` and `state`
in the query, and the lane never logs the query: the request log line,
spans and metrics carry no query, secret, bearer, cookie or CSRF value
(`TestAuthG7bRequestLogNeverCarriesQueryOrSecrets`). No `eshu_api_*`
family is added; the `auth_library_oauth_login` connect-failure rows
appear only with the mountable form. No metric family is added.

The three auth-G6c provider-config reads (`eshu-hq/eshu-api#600`:
`GET /api/v0/auth/admin/provider-configs`, `.../{provider_config_id}`,
and `.../{provider_config_id}/revisions`) file the same way as the
auth-G3 admin reads: `local_ok`, `local_503`, or `local_retryable_503`,
never a core outcome. They take the read lane, so an expired 4s budget
answers the lane's retryable `503` with `failure=timeout`
(`TestAuthG6cBudgetExpiryAnswersLaneRetryable503`). With the compute flag
on and G6c unmounted (the provider read DSN, a G2 DSN, or an enforcement
source absent), the boot logs one WARN, `auth-G6c routes are not
mounted: ...`, naming the three routes (from `api.AuthG6cRoutes`), with
`flag` and `absent` (variable names, never values); the three reads then
answer the local `503` and log no WARN per request. The library wiring
info line carries `auth_g6c_mounted` and names `auth-G6c` among the
mounted waves. The reads append no governance audit row on success; only
the chain's denial rows count on `eshu_api_auth_audit_events_total`. The
answers carry `has_secret`, `secret_fingerprint`, and `key_id`, never the
sealed secret, and no request log line, span, or metric carries the
sealed secret, the provider configuration, the query, the body, or a
credential header
(`TestFixture_AuthG6cRequestLogNeverCarriesBodyQueryOrSecrets`).

The two auth-G6d routes (`eshu-hq/eshu-api#603`: provider-config enable
and test-connection) file the same way as the auth-G4 writes, never a
core outcome. With the compute flag on and the G6d routes unmounted (the
provider probe DSN, a G2 DSN, an enforcement source, or the probe client
absent), the boot logs one WARN, `auth-G6d routes are not mounted:
...`, naming the two routes (from the seam's own list,
`api.AuthG6dRoutes`), with `flag` and `absent` (variable names, never
values; the probe client reads as a reason, not a variable); the two
routes then answer the local `503` and log no WARN per request. The
library wiring info line carries `auth_g6d_mounted` and
`auth_g6d_egress_guard` (`strict` when the mux mounts with the idpegress
guarded client, or the unmounted reason) and names `auth-G6d` among the
mounted waves. No new metric series is added; guard denials are visible
as the existing denied audit rows.
Every G6d route appends one governance audit row on every outcome
through the same audit-pool decorator, so those rows count on
`eshu_api_auth_audit_events_total`. Both routes open the stored provider
secret in process and call the IdP; the lane never reads the request
body, and the request log line, spans and metrics carry no body, query,
decrypted secret, IdP response, bearer, cookie or CSRF value
(`TestAuthG6dRequestLogNeverCarriesBodyQueryOrSecrets`,
`TestFixture_AuthG6dRealLibraryLogsCarryNoSecrets`, which also runs a
test-connection `500` inside a recorded request span: the failure cause
the library marks on it carries no IdP byte or secret). The IdP calls
make no span of their own. No metric family is added.

The three auth-G7a SAML routes (`eshu-hq/eshu-api#606`: metadata, login,
and ACS) file the way the auth-G4 routes do, never a core outcome: login
and ACS through the G7 lane's writer (below), metadata through the read
lane. With the compute flag on and the G7a routes unmounted (the SAML
login DSN, a G2 DSN, or an enforcement source absent), the boot logs one
WARN, `auth-G7a routes are not mounted: ...`, naming the three routes
(from the seam's own list, `api.AuthG7aRoutes`), with `flag` and `absent`
(variable names, never values); the three routes then answer the local
`503` and log no WARN per request. The library wiring info line carries
`auth_g7a_mounted` and `auth_g7a_saml_env` (whether
`ESHU_SAML_PROVIDERS_JSON` was set at boot; `false` means the mounted
routes answer the library's own `503`) and names `auth-G7a` among the
mounted waves. The ACS appends one governance audit row
(`identity_authentication`, allowed or denied with the library's reason
code) on every outcome past its form check through the same audit-pool
decorator as the auth-G4 token routes, so those rows count on
`eshu_api_auth_audit_events_total`; a form without `SAMLResponse` and
`RelayState` (`400`) appends none, and metadata and login append none.
The ACS form carries the attacker-controlled `SAMLResponse` and
`RelayState`, the login query carries `return_to`, and the answers carry
the session cookies and the IdP redirect: the lane never reads the
request body, and the request log line (method and closed labels only),
spans and metrics carry no body, query, `Referer`, `Location`,
`Set-Cookie`, bearer, cookie or CSRF value
(`TestAuthG7aRequestLogNeverCarriesBodyQueryOrSecrets`,
`TestFixture_AuthG7aRealLibraryLogsCarryNoSecrets`). A library step
failure (`failed to consume saml request` and its siblings) answers `500`
with the cause on the request span, never in the body. The library's own
non-admin role-resolution failure line, `saml session role resolution
failed; login denied`, goes to the process default `slog` logger
(stderr) with `subject_class`, `tenant_id` and the driver error text. No
metric family is added.

Each flag-on auth-G2, auth-G3 and auth-G4 library call runs under one request deadline,
`api.AuthG2RequestBudget` (4s, a design default below the 5s pool
connect timeout; `eshu-hq/eshu-api#524`). When the library first writes
after the deadline passed, the lane drops the library's headers and
answers `503` `backend_unavailable` with `Retry-After: 1`, a fixed
message, and `details.reason` `timeout`. It files `local_retryable_503`,
and the request log line says `failure=timeout` with `retry_after=true`.
No metric family is added. An answer the library wrote before the
deadline passes through unchanged, and a canceled caller is not an
expiry. When one request's expiry closes a pooled connection, a sibling
a few microseconds from its own deadline can reach the closed connection
and get the library's own retryable `503` (`identity store temporarily
unavailable; retry shortly`) first; it is still a `503` with
`Retry-After`. The cookie class has one more native answer: the session
resolver answers a bare `401` for any store error, so a cookie request in
that same few-millisecond window around its own deadline (from about 250ms
before it, and for the scheduler slack just after it, where the timer may
not have fired yet when the library writes) can get the library's `401`
(core does too, with no budget at all). Anywhere earlier than that window
the budget never lets a stalled store turn into a `401`; once the deadline
has passed at the library's first write, the lane answers its `503`. The
six auth-G4 writes (`eshu-hq/eshu-api#569`) differ after the deadline,
because their answer may carry a committed result: a library `2xx` first
written after it passes through unchanged (status, headers including
`Set-Cookie`, body) and files `local_ok` with `failure=late_commit` on the
request log line; any other first write after it, or none, answers `503`
`backend_unavailable` with no `Retry-After`, the message `eshu-api: the
auth write did not finish within the request budget; outcome unknown,
verify before retrying`, and `details.reason` `outcome_unknown`, and files
`local_unknown_outcome_503` with `failure=outcome_unknown`. A caller must
check the result (list its tokens, read its session) before retrying: a
retried create mints a second row. The G4 token list keeps the retryable
`503`. All ten auth-G5b routes are writes and follow the same rule
(`failure=late_commit` or `failure=outcome_unknown`): a late setup MFA
`200` keeps its recovery codes and session cookie, and a late invitation
or break-glass `201` keeps its one-time code. The six auth-G6a routes are
writes and follow the same rule. All four auth-G6b routes
are writes and follow the same rule: a late create or update `200` keeps
its new revision id. Both auth-G6d routes take the same write lane: a
late enable `200` keeps the status flip it committed, and the 4s
deadline also cancels an IdP call still in flight. The auth-G7 login routes (`eshu-hq/eshu-api#606`)
take their own lane (`api/auth_g7_budget.go`) with the rule widened: a
login finishes with a redirect that carries the session cookies, so a
library `2xx` OR `3xx` first written after the deadline (the SAML ACS
`303`, the login `302`, the ACS `201` JSON session) passes through
unchanged and files `local_ok` with `failure=late_commit`; any other
first write after it, or none, answers the outcome-unknown `503` with no
`Retry-After`, the message `eshu-api: the auth login did not finish within
the request budget; outcome unknown, verify before retrying`, and
`details.reason` `outcome_unknown`, filing `local_unknown_outcome_503`
with `failure=outcome_unknown`. The AuthnRequest may already be consumed,
so the user restarts the login. SAML metadata, a read, keeps the
retryable `503`. Flag off, the d8 lane gets no deadline. After a stalled
handshake, `eshu_api_db_pool_open_connections` and
`eshu_api_db_pool_in_use_connections` can stay up after the `503`s went
out. database/sql counts a dial in progress as open and in use, and a
request that queued for a connection hands its dial to the pool's single
background opener. That opener dials outside any request deadline, one
dial at a time, each bounded only by the 5s connect timeout, so a pool can
read in use for up to its ceiling times 5s after the last `503` (20s at the
default session ceiling of 4). A pool with a connection for every
concurrent request drains at once.

Traces: the library's store spans (`postgres.exec`, `postgres.query`,
with `db.system`, `db.operation`, and `eshu.store`) use the otel global
tracer. The boot installs its tracer provider as the global only when
`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or `OTEL_EXPORTER_OTLP_ENDPOINT` is
set, and only after the whole flag-on wiring has built. Otherwise the
global stays a no-op and no span leaves the process. eshu-api opens no
server span yet, so library spans are trace roots unless the caller's
context already carries a span. OTEL SDK errors, such as a dead
collector or a dropped batch, log `eshu-api otel sdk error` at WARN.

## Logs

One `api request` line per dispatch request at info level with
`method`, `family`, `via`, `status`, `status_class`, `outcome`,
`failure`, `duration_ms`, `core_latency_ms`, `retry_after`, and
`correlation_id`. `failure` is the closed relay-failure reason
(`connection_refused`, `timeout`, `other`, `unconfigured`); it tells a
dead core apart from a slow one and stays empty on success and on
lanes that terminate without a relay failure. A mid-copy abort files
`timeout` or `other` beside the already-filed core outcome. A copy
failure also emits one `relay body copy failed` error line keyed on
the same correlation ID.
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
statement attempt on the same shared runner and statement cap. The
flag-on ecosystem lane (`ESHU_API_ECOSYSTEM_COMPUTE`,
`GET /api/v0/ecosystem/overview` and `POST /api/v0/ecosystem/graph-summary`)
files `graphread.ecosystem_query` (`neo4j`/`read`,
`graphread.EcosystemSpanName`) once per driver statement attempt on the
same shared runner and statement cap. The flag-on Wave 2E relationships
lanes (`ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE` for `#433` `POST
/api/v0/relationships/catalog` and `ESHU_API_RELATIONSHIPS_EDGES_COMPUTE`
for `#434` `POST /api/v0/relationships/edges`) file `"relationships graph
read"` (`neo4j`/`read`) once per driver statement attempt on the same
shared `graphread.QueryRunner` and statement cap. The flag-on entities lane
(`ESHU_API_ENTITIES_COMPUTE`, `GET /api/v0/entities/{entity_id}/context`
and `POST /api/v0/entities/resolve`) files `graphread.entities_query`
(`neo4j`/`read`, `graphread.EntitiesSpanName`, derived via
`ForEntitiesLane()`) once per driver statement attempt on the same shared
runner and statement cap.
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
`primary_check`, `store`; since `eshu-hq/eshu-api#322` PR 1 the lane
reads through core's collector-failure reader, so `store` covers every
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
on the writer lanes. Since coreserve v0.8.2 (eshu-hq/eshu#12068) that
text is withheld for a SQLSTATE class 22 error and for a failure that is
neither a server error nor a connect error.
The flag-on content lanes (`eshu-hq/eshu-api#69` content section) read
through the same bounded connector, so a failed content statement writes
that `postgres.store.error` record while span error texts stay fixed.
On the dockerfile-installs and php-config searches a cursor `start_line`
past `int4` fails argument encoding; since coreserve v0.8.2
(eshu-hq/eshu#12068) that record is at `WARN` and its
`postgres_store.error` withholds the driver text, so the number reaches
no dest log line (it was a declared log carve-out at v0.8.1 and
earlier). core-api's content pool at the pin is not bounded: on the
forward core holds the number in a span exception event and eshu-api
writes no such record. The record, its proof and the content search
live-enablement condition are
in `contracts/content-search-dockerfile-php-compute.md`.
The flag-on acknowledgements lane (`eshu-hq/eshu-api#321`) writes the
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
The shared collector-failure reader pool (both lanes, opened once when
either flag is on) logs `collector-failure reader pool configured` with
`per_replica_conns` and `primary_line_total` at boot, and its schema
probe logs the admin mutation probe lines with `role`
`collector_failure reader`. Its gauges and
`eshu_api_db_pool_connect_failures_total` register under
`pool="collector_failure_read"`. The dedicated delta-union reader pool
logs `delta-union reader pool configured` with `per_replica_conns` and
`primary_line_total` at boot, and the wired lane logs `delta-union
compute lane wired`; no `eshu_api_db_pool_*` series and no
connect-failure counter exist for `delta_union_read` (pgxpool exposes
no `sql.DB` for `RegisterDBStats` and no connector hook).
The flag-on code-flow lanes (`eshu-hq/eshu-api#383`, `#384`, `#386`) add no log
line of its own per query: the request line files its dispatch
outcome on the native lane (`local_ok` for non-5xx library answers,
`local_error` for non-`503` 5xx library answers, `local_503`, or
`local_retryable_503` when the 503 carries `Retry-After`) with
`core_latency_ms` 0, and its store
span is one `postgresql/read` per statement core's reader runs
(`code-flow read`, emitted at the pool connector). Core's bounded
connector on the reader pool also writes its own
`postgres.store.error` record for a failed statement, as on the
sibling reader lanes. The code-flow reader pool logs
`code-flow reader pool configured` with `per_replica_conns` and
`primary_line_total` at boot, and its schema probe logs the admin
mutation probe lines with `role` `code-flow reader`. Its gauges
and `eshu_api_db_pool_connect_failures_total` register under
`pool="code_flow_read"`.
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
Core's handlers also open their own route spans. The findings reader
pool logs `findings reader pool configured` with `per_replica_conns`
and `primary_line_total` at boot; its schema probe logs `findings
schema probe passed` (info) or `findings schema probe did not pass;
PG-legged reads left unconfigured` / `findings schema probe failed`
(warn) with `role` `findings reader`, `verdict`, `missing` (a count),
`reason` (failed only), and `duration_ms`. The boot logs `findings
compute lane wired` with `flag`, `db_ready`, `graph_ready`, and
`request_budget_ms`, or one error line naming the missing piece. Its
gauges and `eshu_api_db_pool_connect_failures_total` register under
`pool="findings_read"`.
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
The flag-on Terraform config-vs-state drift lane
(`ESHU_API_TERRAFORM_DRIFT_COMPUTE`: `POST
/api/v0/terraform/config-state-drift/findings`, `#444`) files `local_ok`,
`local_503` (missing core origin, missing library, or unready DB),
`local_retryable_503` (budget expiry with nothing written), and `denied`
on the native lane under family `terraform`, while keeping `w8aReadGate`
foreign-credential relays on `viaRelay`. Every successful serve emits two
`findings read` `postgresql/read` spans (count and list), and never reads
or opens Graph/Neo4j (`graph_ready:false` when `ESHU_API_SECRETS_IAM_COMPUTE`
and `ESHU_API_IAC_COMPUTE` are off).
The flag-on AWS runtime-drift findings lane
(`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`: `POST
/api/v0/aws/runtime-drift/findings`, `#369`) files the same outcomes
(`local_ok`, `local_503` on missing core origin, missing library, or
unready DB, `local_retryable_503` on budget expiry with nothing written,
and `denied`) on the native lane under family `iac`, while keeping
`w8aReadGate` foreign-credential relays on `viaRelay`. Every successful
serve emits two `findings read` `postgresql/read` spans (count and list)
and never reads or opens Graph/Neo4j (`graph_ready:false` when
`ESHU_API_SECRETS_IAM_COMPUTE` and `ESHU_API_IAC_COMPUTE` are off).

The flag-on semantic search lane (`ESHU_API_SEMANTIC_SEARCH_COMPUTE`,
`eshu-hq/eshu-api#441`: `POST /api/v0/search/semantic` and its
trailing-slash twin, which the library 404s like core) adds no log line of its own per query; the
request line files its dispatch outcome under family `semantic_search`
on the native lane (`local_ok` for non-5xx library answers,
`local_error` for non-`503` 5xx library answers,
`local_503` when `s.core == nil`, unconfigured/probe-failed reader, or
the provider-profiles block guard, `local_retryable_503` when the 30 s
request budget expires with nothing written carrying `Retry-After: 1`,
and `denied` on the family authorizer's deny branch) with
`core_latency_ms` 0. Its store spans are one `postgresql/read` per
statement core's reader runs (`search read`, emitted at the pool
connector), and core's bounded connector also writes `postgres.store.error`
for failed statements. The search reader pool logs
`search reader pool configured` (info) with `per_replica_conns` and
`primary_line_total` at boot, and its schema probe logs
`search schema probe passed` (info), `search schema probe did not pass;
semantic search reads left unconfigured` (warn), or
`search schema probe failed` (warn) with `role` `search reader`,
`verdict`, `missing` (a count; `reason` on `failed` only), and
`duration_ms`. The boot logs `semantic search compute lane wired` (info)
with `library_ready`, or one error line naming the missing piece
(`enforcement source (shared key)`, `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`
with blank embedder, or `missing` reader items). Its gauges and
`eshu_api_db_pool_connect_failures_total` register under
`pool="search_read"`.

The flag-on work-item evidence (`ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE`,
`eshu-hq/eshu-api#313`, `GET /api/v0/work-items/evidence`, family
`work_items`) and service-catalog correlations
(`ESHU_API_SERVICE_CATALOG_COMPUTE`, `eshu-hq/eshu-api#276`,
`GET /api/v0/service-catalog/correlations`, family `service_catalog`)
lanes execute exact `GET`/`HEAD` in the pinned `coreserve` mux for
shared-key callers (matching Go's `GET` pattern parity with core);
trailing-slash `GET`/`HEAD .../` reach the pinned `coreserve` mux and
answer `404` matching core's exact-path mount; `GET`/`HEAD` subpaths
beyond `/` (e.g. `/extra`) answer `404` locally for shared-key callers
with zero library and zero core contact; foreign credentials (scoped/OIDC
bearer, browser session cookies) relay to core at `w8bNarrowReadGate`
(including on `GET`/`HEAD` subpaths beyond `/`) with zero local library
contact; and non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) do
not match the `GET` pattern on `w8bNarrowWave` and fall through to the
generic `/api/` core relay (identical to flag-OFF, never invoking the
local library). On the native lane, dispatch records `local_ok` for
non-5xx library answers, `local_error` for non-`503` 5xx library
answers, `local_503` on missing core origin or unconfigured/unready
reader (no `Retry-After`), `local_retryable_503` carrying `Retry-After: 1`
only when the `30s` request budget expires with nothing written by the
library (any status written by the pinned library on context deadline, for
example `500`, passes through unchanged with no `Retry-After`), and
`denied` on the family authorizer's deny branch. Their store spans are
`work item read` and `service catalog read` `postgresql/read` spans, and
their pool stats and connect failures register under
`pool="work_items_read"` and `pool="service_catalog_read"`.
Shutdown drain (`eshu-hq/eshu-api#499`) logs at most four kinds of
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
timed out` (error) carries `pool` (`otel_providers`, `auth_library_pools`,
`admin_mutation_pools`, `collector_failure_read_pool`, `supply_chain_read_pool`, `code_flow_read_pool`, `impact_read_pool`, `findings_read_pool`, `content_read_pool`, `search_read_pool`, `work_items_read_pool`, `service_catalog_read_pool`, `evidence_read_pool`, `infra_read_pool`, `codeowners_read_pool`, `compare_read_pool`, `services_read_pool`, `replatforming_read_pool`, `cicd_read_pool`, `freshness_read_pool`, `entity_read_pool`, `delta_union_read_pool`, `admin_read`, `auth_read`, `graph_read`) for each closer not finished
within the 5 s bound. `auth_library_pools` is the auth library session,
audit, admin read, session write, identity login, identity write, admin write, provider write, provider read, provider probe, SAML login, and OAuth login pools, opened only with `ESHU_API_AUTH_COMPUTE` on
and one of their DSNs set; it closes last, because pools close in reverse open order and
it opens first. `admin_mutation_pools` is the admin mutation writer and
audit pools, opened only for an ON lane with a wirer.
`collector_failure_read_pool` is the collector-failure reader pool, opened
only when a collector-failure read flag is on and
`ESHU_API_COLLECTOR_FAILURE_READ_DSN` is set. `delta_union_read_pool`
is the delta-union reader pool, opened only when
`ESHU_API_DELTA_UNION_COMPUTE` is on and
`ESHU_API_DELTA_UNION_READ_DSN` is set. `code_flow_read_pool` is
the code-flow reader pool, opened only when
`ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE`,
`ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE`, or
`ESHU_API_CODE_FLOW_REACHING_DEF_COMPUTE`, or
`ESHU_API_CODE_FLOW_TAINT_PATH_COMPUTE` is on and
`ESHU_API_CODE_FLOW_READ_DSN` is set. `supply_chain_read_pool` is the
supply-chain reader pool, opened only when `ESHU_API_SUPPLY_CHAIN_COMPUTE`
or `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` (`#243`) is on
and `ESHU_API_SUPPLY_CHAIN_READ_DSN` is set. `impact_read_pool` is the
impact reader pool, opened only when `ESHU_API_IMPACT_COMPUTE` or
`ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` (`#242`) is on and
`ESHU_API_IMPACT_READ_DSN` is set. `findings_read_pool` is the
findings reader pool, opened only when a findings compute flag or
`ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` (`#241`) is on (or lazily via
`b.findingsReader.source()` when `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` or
`ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` is on with
`ESHU_API_KEY` set) and `ESHU_API_FINDINGS_READ_DSN` is set. `search_read_pool` is the
semantic search reader pool, opened only when
`ESHU_API_SEMANTIC_SEARCH_COMPUTE` is on (with valid embedder/profile,
shared key, and no provider-profiles block) and
`ESHU_API_SEARCH_READ_DSN` is set. `compare_read_pool` is the compare
reader pool, opened only when `ESHU_API_COMPARE_COMPUTE` is on (with an
enforcement source) and `ESHU_API_COMPARE_READ_DSN` is set.
`services_read_pool` is the services reader pool, constructed lazily
before `applyWaveComputeLanes` (zero DSN reads or opens when OFF) and
opened at most once per boot when `ESHU_API_SERVICES_COMPUTE` is on (with
an enforcement source), `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`
is on, or a consuming Wave 2 lane warms `b.servicesReader` with
`ESHU_API_SERVICES_READ_DSN` set (likewise `supply_chain_read_pool` may
open lazily in Wave 5 for `#280`, sharing telemetry via
`existingPostServicesTelemetry` under `sync.Mutex`). `replatforming_read_pool` is the
replatforming reader pool, opened only when
`ESHU_API_REPLATFORMING_COMPUTE` is on (with an enforcement source) and
`ESHU_API_REPLATFORMING_READ_DSN` is set. `entity_read_pool` is the entity
reader pool, opened only when `ESHU_API_ENTITIES_COMPUTE` is on (with an
enforcement source) and `ESHU_API_ENTITY_READ_DSN` is set. `evidence_read_pool` is the shared
evidence reader pool, opened at most once per boot when a consuming
evidence or deployable-unit compute flag is on and
`ESHU_API_EVIDENCE_READ_DSN` is set. `infra_read_pool` is the infra
aggregate reader pool, opened at most once per boot when
`ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` (`#235`) or
`ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE` (`#236`) is on (with a
shared key `ESHU_API_KEY`) and `ESHU_API_INFRA_READ_DSN` is set (never
opened when only `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE` (`#428`) and/or
`ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE` (`#429`) are on). `cicd_read_pool`
is the CI/CD reader pool, opened only when `ESHU_API_CICD_COMPUTE` is on
(with an enforcement source) and `ESHU_API_CICD_READ_DSN` is set.
`freshness_read_pool` is the freshness reader pool, opened only when
`ESHU_API_FRESHNESS_COMPUTE` is on (with an enforcement source) and
`ESHU_API_FRESHNESS_READ_DSN` is set. When the
reader builds its own
OTEL providers (no auth library and no mutation runtime), `otel_providers` is
opened first and closes after this pool, which closes in reverse open order.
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
200, a relay as `local_503`, a delta-union check as `client_canceled`) because
the abort happens after that record; the ERROR `drain forced` line carries the
true count.
The credential never appears. The correlation ID is the caller's
`X-Correlation-ID` (or `X-Request-ID`) when supplied, minted otherwise,
and the dispatch response echoes it back on the `X-Correlation-ID`
header; probes never carry it. Trace context (`traceparent`,
`tracestate`) crosses to the core untouched — dest forwards, never
interprets — and the correlation ID is guaranteed upstream. Dest
invents no truth levels or error codes: the only synthetic error stays
the versioned `backend_unavailable` 503.

## Family table

Prefixes live in `api/family.go`, longest match wins, everything else
is `other`. Route evidence: `contracts/upstream/*-wire-shapes.txt`
for the mutation families, the read-transport Native-now wave for the
read families. The native lane carries the tier-C dispatch families
plus the D2 Native-now wave (capabilities, CLI support, ask, service
intelligence, auth providers, sign-in-policy reads, provider-config
reads, doc UI, served spec) plus the D3 admin/identity/recovery reads
wave (admin query POSTs, admin identity GETs, governance-audit GETs,
terminal-failure query POSTs) plus the D7 admin-four tier-C clones
(backfill, dead-letter, reindex, skip POSTs, family `admin`,
`via="native"`) plus the D8 session-resolver tier-C clones
(browser-session lifecycle `browser_session`, session-list
`session_list`, profile `profile`, local-identity/token/TOTP
`local_identity`, and the invitations create/accept routes that keep
the pre-existing `admin_identity` prefix — all `via="native"`) plus
the D9 OIDC-login tier-C clones (login start and callback GETs,
family `oidc_login`, `via="native"`) plus the D9 GitHub-login tier-C
clones (login start and callback GETs, family `github_login`,
`via="native"`) plus the D9 SAML-login tier-C clones (metadata and
login-start GETs plus the ACS POST, family `saml_login`,
`via="native"`) plus the setup carve-out (family `setup`,
`via="native"`: the state GET terminates via the SetupNeeded port
while the three credential POSTs terminate as writers filing
native-lane outcomes (dest-local local_503, forwarded legs via the
shared path) — same lane and outcome vocabulary, extended transport,
no renames);
every other family crosses the relay lane until its
native route lands, and the `via` label tells the two apart. Wave-gated routes that relay explicitly for unresolvable
identity classes file on `via="relay"` with their wave family, so the
lane always names who served the bytes. When `ESHU_API_ASK_COMPUTE=1`
(`eshu-hq/eshu-api#338`, family `ask`), shared-key `POST /api/v0/ask`
terminates locally on `via="native"` with `core_latency_ms=0`,
`local_latency_ms` measuring the local Ask execution (both sync JSON and
SSE streaming through `statusWriter.Unwrap` + `askStatusWriter.Flush`),
and `outcome="local_ok"` (or `outcome="local_503"` on default-off `503`,
engine failure `503`, or unconfigured seam; `outcome="local_retryable_503"`
when a `503` carries `Retry-After`), while foreign credentials still
relay on `via="relay"`.
