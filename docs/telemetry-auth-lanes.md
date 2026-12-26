# Destination telemetry: auth compute lanes and budgets

Part of [Destination telemetry](telemetry.md). See also
[OTEL tail, pools, and traces](telemetry-otel-tail.md) for the shared
OTEL metrics and cohesive pools, and
[Structured logs and store spans](telemetry-logs.md) for the per-request
log format.

## Auth compute lanes (G2 through G7b)

### Session, admin read, and token lifecycle (G2–G4)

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
reason, never a host or role. The three provider-config reads serve
through the auth-G6c local compute lane (or fail closed locally with
`503 backend_unavailable` and `outcome="local_503"` when unconfigured).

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

### Self-service and operator identity writes (G5a–G6a)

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

The eleven auth-G5b operator and first-run routes (`eshu-hq/eshu-api#582`:
bootstrap, break-glass enable, invitation create and accept, the admin
password reset, MFA reset and disable, the setup claim, admin and MFA
steps, and, since coreserve v0.9.22, the setup complete step) file the same way as the auth-G4 writes, never a core
outcome. With the compute flag on and the G5b routes unmounted (the
identity write DSN, a G2 DSN, or an enforcement source absent), the boot
logs one WARN, `auth-G5b routes are not mounted: ...`, naming the eleven
routes (from the seam's own list, `api.AuthG5bRoutes`), with `flag` and
`absent` (variable names, never values); the eleven routes then answer the
local `503` and log no WARN per request. The library wiring info line
carries `auth_g5b_mounted` and names `auth-G5b` among the mounted waves.
Every G5b route except invitation accept appends its governance audit
rows (some on every outcome, some only on success or denial; see
`docs/internal/decisions/auth-g5b-census.md`) through the same audit-pool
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
instruments, as it does on core-api (the `eshu_dp_*` row in
[OTEL tail, pools, and traces](telemetry-otel-tail.md#otel-tail-compute-flag-on)).

### Provider configuration and probes (G6b–G6d)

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

### SAML and OAuth login routes (G7a–G7b)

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

## Request deadlines and write or login budgets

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
`503`. All eleven auth-G5b routes are writes and follow the same rule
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
