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
| `eshu_api_dispatch_total` | `family`, `via` (`native`, `relay`), `outcome` | Which lane served it, and what happened: `core_ok`, `core_503`, `core_retryable_503`, `local_ok`, `local_503`, `local_retryable_503`, `denied`. |
| `eshu_api_core_latency_seconds` | `family`, `via` | Core-side latency. Compare with the request duration to split core-slow from dest-slow. |
| `eshu_api_authorizer_total` | `family`, `decision` (`allow`, `deny`) | Family authorizer judgments. The deny branch is unreachable in production today (shared key maps to AllScopes), so a `deny` here is the canary for the scoped-resolver day. |
| `eshu_api_readiness_total` | `result` (`ready`, `not_ready`), `reason` (`none`, `unconfigured`, `connection_refused`, `timeout`, `other`, `draining`) | Readiness probe verdicts. `draining` is filed once the process has begun its graceful drain: the probe answers `503` without dialing the core. Probes never pass through the instrumented chain, so this is the only series that observes them. A `not_ready` here explains the matching `local_503` spell on `/api/*`. |
| `eshu_api_delta_union_checks_total` | `result` (`ok`, `bad_request`, `unconfigured`, `admission_rejected`, `graph_unavailable`, `graph_deadline`, `cap`, `client_canceled`, `failed`) | Delta-union completeness checks answered by the flag-on local lane (`eshu-hq/eshu-api#169`). `admission_rejected` and `graph_unavailable` both answer 503 with `Retry-After: 2`; only this counter and the log line tell them apart. Silent while the flag is off. |
| `eshu_api_admin_mutation_lane_total` | `operation` (the eleven ops in `api/admin_mutation_lane.go`), `result` (`ok` 2xx, `rejected` 4xx, `failed` any other status or a panicking handler, `unconfigured`) | Admin mutation requests answered by a flag-on local lane (`eshu-hq/eshu-api#497`). `eshu_api_dispatch_total` is keyed by family, and `admin` and `recovery` each hold four mutations, so only this counter names the operation. `unconfigured` means the lane answered the local 503 without running a handler. While every flag is off, `/metrics` shows only its HELP and TYPE lines. |
| `eshu_api_terminal_failure_reads_total` | `operation` (`collector_failures_query`, `acknowledgements_query`), `result` (`ok`, `bad_request`, `denied`, `unconfigured`, `projection_not_current`, `client_canceled`, `failed`) | Terminal-failure reads answered by a flag-on local lane (`eshu-hq/eshu-api#322` collector failures, `eshu-hq/eshu-api#321` acknowledgements). `unconfigured` covers both the unset reader and a standby reader DSN (503); `projection_not_current` is an enabled instance (#322), or the instance of a hosted-sensitive acknowledgement (#321), whose #11715 projection is not current (fixed 500; compare core's `eshu_dp_collector_instance_projection_not_current_rows` gauge). Silent while the flag is off. |
| `eshu_api_audit_drops_total`, `eshu_api_audit_dropped_events_total` | none | Swallowed audit-append failures observed through the Leaf A drop-observer hook. Dest emits no audits today, so these rest at zero until the audit-append port lands. |

Outcome semantics follow the read-transport error rules: a `local_503`
is synthesized by dest (unconfigured origin, unreachable core,
unbuildable request) and never carries `Retry-After`; a
`local_retryable_503` is a dest-side retryable verdict that does carry
it (the flag-on delta-union lane: graph unavailable or its admission
cap full; and the flag-on admin mutation lane, when a handler's 503
carries `Retry-After`); a relayed core
503 keeps the `Retry-After` the core sent only when the verdict was
marked retryable (`core_retryable_503` vs `core_503`). A truncated
mid-body relay keeps the already-sent core status and outcome: the
caller sees a transport error instead of a clean end (Refs
eshu-hq/eshu-api#129).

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
`primary_check`, `instance_read`, `list_read`, `store`), `reason` (a
closed label: `invalid_request`, `not_all_scopes`, `store_unset`,
`replica`, `projection_not_current`, `canceled`, `deadline`,
`grant_missing` for SQLSTATE 42501, `schema_missing` for 42703 or 42P01,
`unclassified`), and `sqlstate`: error level for `failed`,
`unconfigured`, and `projection_not_current`, warn for `bad_request`,
`denied`, and `client_canceled`. A success logs `terminal-failure read`
at info level. `collector_kind` and `instance_id` appear only when the
read proved the instance row matched; scope ids, work item ids, the
cursor, raw failure classes and operations, and backend error text never
do. Its store spans are one `postgresql/read` per successful statement
(`admin collector-failures primary-check`, `instance`, `list`).
The flag-on acknowledgements lane (`eshu-hq/eshu-api#321`) writes the
same line with `operation` `acknowledgements_query`: `items` is the
record count and `truncated` is always false; its `stage` values are
`validate`, `authorize`, `primary_check`, `acks_read`,
`ack_instances_read`, and `store`. It never logs a caller selector;
`collector_kind` and `instance_id` appear only for
`projection_not_current`, taken from the refused instance row. The
acknowledgement reason, actor class, stored correlation ID, scope ids,
and work item ids never reach a log. Its store spans are one
`postgresql/read` per successful statement
(`admin collector-acks primary-check`, `acks`, `instances`): two per
request, three when a record needs its instance.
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
timed out` (error) carries `pool` (`admin_read`, `auth_read`,
`graph_read`) for each pool not closed within the 5 s bound. The drain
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
lane always names who served the bytes.
