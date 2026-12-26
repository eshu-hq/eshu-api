# Destination telemetry

Satellite Leaf E. The destination answers the operator question
"which family, route outcome, denied or 503, and local or readiness
failure reason" from its own signals alone: per-family request and
dispatch metrics on `GET /metrics`, plus one structured log line per
dispatch request keyed on the correlation ID the auth gate echoes-or-mints.

## Telemetry reference map

| Page | Covers |
| --- | --- |
| [Signals](#signals) and [Family table](#family-table) (this page) | Hand-rolled `/metrics` series, outcome semantics, panic containment, locally synthesized errors, and family prefix routing |
| [OTEL tail, pools, and traces](telemetry-otel-tail.md) | OTEL tail `/metrics` instruments, cohesive Postgres pools (`pg_read`, `pg_auth_write`, `pg_admin_write`, `pg_audit_write`), connection budget, admin mutation boot logs, and OTEL traces |
| [Auth compute lanes and budgets](telemetry-auth-lanes.md) | Auth-G2 through auth-G7b dispatch outcomes, unmounted boot warnings, governance audit counts, secret redaction, and request or write/login budgets |
| [Structured logs and store spans](telemetry-logs.md) | The `api request` log line, per-lane logs and store spans, shutdown drain logs, and correlation ID / trace context rules |

## Signals

`GET /metrics` is public (like the probes) and serves Prometheus text
exposition. Every label is a closed vocabulary: family comes from the
bounded table in `api/family.go`, never from raw path params, so series
cardinality is bounded by (families x classes x lanes x outcomes).

| Instrument | Labels | What it tells the operator |
| --- | --- | --- |
| `eshu_api_requests_total` | `family`, `class` (`2xx`–`5xx`, `unknown`) | Which family, and its status mix (gate 401s count here too). |
| `eshu_api_request_duration_seconds` | `family` | Dest-side latency per family (end to end). |
| `eshu_api_dispatch_total` | `family`, `via` (`native`, `relay`), `outcome` | Which lane served it, and what happened: `local_ok`, `local_error` (local 5xx other than 503, including pre-write contained library panics; post-write panics abort with `http.ErrAbortHandler` and never file `local_error`), `local_503`, `local_retryable_503`, `local_unknown_outcome_503` (an auth-G4 write whose outcome is unknown after the request budget; never `Retry-After`), `denied`. Mounted routes file under `via="native"`; only the unmounted `/api/` fallback catch-all files `via="relay"` with `outcome="local_503"` (`failure="unconfigured"`). Historical `core_ok`, `core_503`, and `core_retryable_503` constants remain in the closed metric schema for backward compatibility and never emit after P8 deleted the core relay. |
| `eshu_api_core_latency_seconds` | `family`, `via` | Legacy upstream latency histogram retained for schema compatibility (always observes `0` in P8 standalone zero-relay mode; compare `eshu_api_request_duration_seconds` for local execution duration). |
| `eshu_api_authorizer_total` | `family`, `decision` (`allow`, `deny`) | Family authorizer judgments across shared-key, scoped-token, OIDC, and session-backed credentials. |
| `eshu_api_readiness_total` | `result` (`ready`, `not_ready`), `reason` (`none`, `unconfigured`, `connection_refused`, `timeout`, `other`, `draining`) | Readiness probe verdicts. `draining` is filed once the process has begun its graceful drain: the probe answers `503`. When `localReadyCheck` fails (such as the 2 s auth-pool check under unified auth), the error classifies into the closed reason set. Probes never pass through the instrumented chain, so this is the only series that observes them. |
| `eshu_api_delta_union_checks_total` | `result` (`ok`, `bad_request`, `unconfigured`, `admission_rejected`, `graph_unavailable`, `graph_deadline`, `cap`, `client_canceled`, `failed`) | Delta-union completeness checks answered by the flag-on local lane (`eshu-hq/eshu-api#169`). `admission_rejected` and `graph_unavailable` both answer 503 with `Retry-After: 2`; only this counter and the log line tell them apart. Silent while the flag is off. |
| `eshu_api_admin_mutation_lane_total` | `operation` (the eleven ops in `api/admin_mutation_lane.go`), `result` (`ok` 2xx, `rejected` 4xx, `failed` any other status or a panicking handler, `unconfigured`) | Admin mutation requests answered by a flag-on local lane (`eshu-hq/eshu-api#497`). `eshu_api_dispatch_total` is keyed by family, and `admin` and `recovery` each hold four mutations, so only this counter names the operation. `unconfigured` means the lane answered the local 503 without running a handler. While every flag is off, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_terminal_failure_reads_total` | `operation` (`collector_failures_query`, `acknowledgements_query`), `result` (`ok`, `bad_request`, `denied`, `unconfigured`, `projection_not_current`, `client_canceled`, `failed`) | Terminal-failure reads answered by a flag-on local lane (`eshu-hq/eshu-api#322` collector failures, `eshu-hq/eshu-api#321` acknowledgements). `unconfigured` covers the unset reader DSN, a reader role whose boot schema probe did not pass, and a standby (503); `projection_not_current` is an enabled instance (#322), or the instance of a hosted-sensitive acknowledgement (#321), whose #11715 projection is not current (fixed 500; compare core's `eshu_dp_collector_instance_projection_not_current_rows` gauge). Silent while the flag is off. |
| `eshu_api_content_library_panics_total` | `route` (the seven content POST paths in `api/content_compute.go`) | Content compute library panics the local lane contained (`eshu-hq/eshu-api#69` content section). Each contained panic also writes one error log (`content compute library panicked; contained`, with `route`, the panic Go type `panic_type`, and `stack` as `function file:line` frames, never the panic value) and sets error status on that request's `eshu-api.content.local` span, which wraps every local library call and carries `eshu.content.route`. If the library has not written yet, the caller gets a fixed 500. If it has, the connection aborts (`http.ErrAbortHandler`). While every content flag is off, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_library_panics_total` | `route` (storeless local compute paths in `api/library_panic.go`: `/api/v0/surface-inventory`, `/api/v0/visualizations/derive`, `/api/v0/service/report/compose`, `/api/v0/collector-extraction-readiness`, `/api/v0/collector-extraction-readiness/{family}`, `/api/v0/component-extensions`, `/api/v0/component-extensions/{component_id}/diagnostics`, `/api/v0/answer-quality/score`) | Storeless local compute library panics the local lane contained (`eshu-hq/eshu-api#312`, `#445`, `#442`, `#206`, `#207`, `#210`, `#211`, `#337`). `http.ErrAbortHandler` passes straight through after ending the span cleanly with zero panic telemetry and zero `"exception"` events; any other panic records one error log (`local compute library panicked; contained`, with `route`, `panic_type`, and `stack` as `function file:line` frames, never the panic value) and marks error status on that request's `eshu-api.library.local` span, which wraps every bounded local library call (`30s` budget) and carries closed-table `eshu.library.route`. Pre-write panics answer a fixed 500 error envelope; post-write panics end the span cleanly and abort (`http.ErrAbortHandler`). `internal/otelsdk` uses `sdktrace.WithoutPanicRecording()` so boundary and child spans ending inside a panicking library never record panic-value `"exception"` events. With zero panic traffic, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_audit_drops_total`, `eshu_api_audit_dropped_events_total` | none | Swallowed audit-append failures observed through the Leaf A drop-observer hook. Dest emits no audits today, so these rest at zero until the audit-append port lands. |

Outcome semantics record `local_503` whenever a local compute lane is
off/unconfigured or unready (never carrying `Retry-After`) and
`local_retryable_503` when a compute lane budget expires before writing
headers (`Retry-After: 1`). Zero outbound core HTTP relay exists after
ADR-0002 Phase P8.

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
names `unconfigured` when a compute lane is unconfigured and `other`
otherwise.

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
(both setup state GET and the three credential POSTs run locally via
auth-G5b handlers or fail closed with `local_503` when disabled or
unconfigured — same lane and outcome vocabulary, extended transport, no
renames);
every mounted family runs on `via="native"`, while the unmounted `/api/`
fallback catch-all files `via="relay"` with `outcome="local_503"` and
`failure="unconfigured"` (zero core contact). When `ESHU_API_ASK_COMPUTE=1`
(`eshu-hq/eshu-api#338`, family `ask`), `POST /api/v0/ask` terminates
locally on `via="native"` with `core_latency_ms=0`, `local_latency_ms`
measuring local Ask execution (both sync JSON and SSE streaming through
`statusWriter.Unwrap` + `askStatusWriter.Flush`), and `outcome="local_ok"`
(or `outcome="local_503"` on default-off `503`, engine failure `503`, or
unconfigured seam; `outcome="local_retryable_503"` when a `503` carries
`Retry-After`), while unauthorized or unscoped credentials fail closed
locally (`401`/`403`) with zero outbound core relay.
