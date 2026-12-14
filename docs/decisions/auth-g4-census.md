# Auth G4 census — session and token lifecycle (7 operations)

**Status** — Living P0 record. This record observes the flag-gated G4
library lane (`eshu-hq/eshu-api#569`, auth-G4 L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/569-g4-l1-session-token-mux`, base
`origin/main 319c8e6` ("Merge pull request #575", the #331 replay lane,
on top of "Merge pull request #572" `42e0198`, the pool-budget note
refresh; "Merge pull request #566" `0bdfa32`, the #336 lane; and
"Merge pull request #571" `bc7a425`, the `session_write` pool of
`eshu-hq/eshu-api#568`). The drift since #566 is comments, docs and the
dark admin mutation lanes: no census table changes. Pinned library `go/coreserve v0.3.0`,
whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the auth-G4 arbiter ruling (on top of the G3..G7 wave
ruling): seven routes on a new `session_write` pool, one mux per
privilege class with no fork (the chain on the session and audit pools,
the handlers on the session_write pool), the wiring's governance audit
store on the AUDIT pool (the opposite of G3), the DSN unset answers the
G1 local 503 and never the relay, no post-processing of library bytes
(ADR-0002 N1), and one new rule: the lane never replaces a library 2xx on
a write after the budget expires.

## Census scope

| # | Operation | Library handler | Legacy lane (flag off) |
| --- | --- | --- | --- |
| #348 | `POST /api/v0/auth/browser-session` | `BrowserSessions.handleCreate` | D8 gate (`api/d8.go`, `d8Gate`) |
| #168 | `DELETE /api/v0/auth/browser-session` | `BrowserSessions.handleLogout` | D8 gate |
| #317 | `PATCH /api/v0/auth/browser-session/context` | `BrowserSessions.handleSwitch` | D8 gate |
| #186 | `GET /api/v0/auth/local/api-tokens` | `LocalIdentity.handleListAPITokens` | D8 gate |
| #349 | `POST /api/v0/auth/local/api-tokens` | `LocalIdentity.handleCreateAPIToken` | D8 gate |
| #350 | `POST /api/v0/auth/local/api-tokens/{token_id}/revoke` | `LocalIdentity.handleRevokeAPIToken` | D8 gate |
| #351 | `POST /api/v0/auth/local/api-tokens/{token_id}/rotate` | `LocalIdentity.handleRotateAPIToken` | D8 gate |

The library mounts the session routes in
`core: internal/query/browser_session_handler.go` (`Mount`) and the
token routes in `core: internal/query/local/api_tokens.go`
(`mountAPITokenRoutes`). All seven are `d8GatedRoutes` with a
trailing-slash twin (none is a `d8SlashSkip` entry). The wave golden
`api/testdata/route_table_auth_g4.golden` pins all 21 probes; the shared
`api/testdata/route_table.golden` is byte-identical. The seam's own list
is `api.AuthG4Routes()`; the boot WARN names the routes from it.

## The lanes (definitions)

- **Flag OFF (default)** — the d8 lane, unchanged. `authG4Seam`
  (`api/auth_g4_wave.go`) hands the d8 chain back untouched for every
  route but the seven, and it wraps the `authG2Seam` call in the d8 loop
  (`registerAuthMounts`, `api/router_auth.go`), the one seam edit.
- **Flag ON, G4 mux wired** — `serveAuthG4Routed` skips `d8Gate` and the
  N3 front; the session_write library mux (`buildAuthG4`,
  `cmd/eshu-api/auth_g4_boot.go`) judges every credential class and
  answers. The six writes go through `serveAuthLibraryWrite`
  (`api/auth_g4_budget.go`), the GET list through `serveAuthLibraryLocal`
  (`api/auth_library_lane.go`): status-only observers, no capture, no
  re-encoding, no header rewrite. Nothing relays to core.
- **Flag ON, no G4 mux** — the session_write DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503 (`backend_unavailable`,
  `eshu-api: auth compute store is not configured`, no `Retry-After`).
  Never the relay. A nil-database library is never served.

No pattern is in two waves (`TestAuthG4NoRouteInTwoWaves`): G2 owns the
three session/self reads, G3 the nine admin reads, G4 these seven.

## The write budget

The 4s lane deadline (`api.AuthG2RequestBudget`, cause
`errAuthG2Budget`) applies to all seven, once per request at the lane. A
pre-commit expiry rolls the library's transaction back (the rotate is one
transaction: `core: internal/storage/postgres/identity_api_token_lifecycle.go`,
`RotateLocalIdentityAPIToken`). The G2 writer
(`api/auth_g2_budget.go`, untouched) would replace the first commit after
expiry with a retryable 503 and the lane-entry headers. On a write that
hides a committed result: a rotate has already revoked the old token and
the new secret would be dropped; a session create would lose its
`Set-Cookie`. The write writer (`authG4WriteWriter`) therefore:

| First commit | Answer | Dispatch | Log `failure` |
| --- | --- | --- | --- |
| before the deadline, any status | the library's, verbatim | `local_ok`, `local_503`, or `local_retryable_503` | none |
| after the deadline, a 2xx | the library's, verbatim (status, headers, body) | `local_ok` | `late_commit` |
| after the deadline, anything else, or no answer | `503` `backend_unavailable`, **no `Retry-After`**, message `eshu-api: the auth write did not finish within the request budget; outcome unknown, verify before retrying`, `details.reason` `outcome_unknown`, the lane-entry headers only | `local_unknown_outcome_503` | `outcome_unknown` |

The GET list keeps the G2 retryable 503 (`Retry-After: 1`,
`local_retryable_503`, `failure=timeout`). Unit tests:
`TestAuthG4WriteBudgetPassesCommitted2xxAfterExpiry`,
`TestAuthG4WriteBudgetUnknownOutcomeHasNoRetryAfter`,
`TestAuthG4WriteBudgetNeverTouchesAnAnswerCommittedInTime`,
`TestAuthG4ListKeepsRetryable503`. Against a real stalled store:
`TestFixture_AuthG4AuditSurvivesExpiredRequest` (the create answers the
outcome-unknown 503, the list the retryable 503).

Whether a context cancel during an in-flight commit can still commit
under the pinned driver is unverified (ruling section 7); the rule above
assumes it can, which is why a late 2xx passes and every other late
answer says "verify before retrying" instead of "retry".

## Boot wiring

Flag ON with `ESHU_API_AUTH_SESSION_WRITE_DSN`,
`ESHU_API_AUTH_SESSION_DSN`, `ESHU_API_AUTH_AUDIT_DSN`, and an
enforcement source (`buildAuthG4`, after `buildAuthG2` and `buildAuthG3`
in `buildLibraryAuthWith`, `cmd/eshu-api/auth_library_boot.go`):

1. The shared auth chain from the G2 step, unchanged
   (`buildAuthLibraryChain`, `cmd/eshu-api/auth_mux_build.go`): cookie
   resolve, the CSRF check and scoped tokens over the session pool; the
   counted appender over the audit pool. The session role is not widened.
2. `NewGovernanceAuditStore` over the **audit** pool, wrapped in the
   eshu-api decorator `authG4AuditStore` (`cmd/eshu-api/auth_g4_audit.go`).
3. `BuildAuthWiring` over the session_write pool with that decorator as
   `GovernanceAudit` (`buildAuthLibraryMux` with
   `authMuxClass{wave: "auth-G4"}`).
4. One `NewCoreServeMux` with DB, Graph, and Getenv nil, the shared key,
   the shared chain, the counted appender, `GovernanceStatusConfigFromEnv`,
   and the G4 wiring.
5. `RegisterDBStats` and the connect-failure rows for
   `auth_library_session_write` (`registerAuthPoolTelemetry`; one connect
   observer covers every pool).

Any precondition absent mounts nothing and logs one WARN,
`auth-G4 routes are not mounted: ...` naming the seven routes from
`api.AuthG4Routes()`, with `flag` and `absent` (the session_write DSN,
the G2 DSNs, then `ESHU_API_KEY` when no enforcement source is set; never
a value) (`TestAuthG4BootWithoutSessionWritePoolMountsNothing`,
`TestAuthG4UnmountedWarnNamesExactlyTheSeamRoutes`).

### The audit pool and the expired request

The three session routes append nothing in the handler; only the chain's
authorization rows go through the counted appender. The four token routes
append a `token_lifecycle` row through the wiring's `GovernanceAudit`
(`core: internal/query/local/helpers.go`, `auditLocalIdentity`) with the
raw request context and the error dropped. Two traps:

- The store must be on the audit pool: the session_write role holds no
  grant on `governance_audit_events`.
- The raw store is uncounted and dies with an expired lane context, so a
  token write that committed as the request expired would lose its audit
  row silently. The decorator runs `Append` on `context.WithoutCancel`
  bounded by core's own 500ms (`authG4AuditAppendTimeout`,
  `core: internal/query/auth_audit.go` `governanceAuditAppendTimeout`)
  and counts on the shared `eshu_api_auth_audit_events_total`
  (`TestAuthG4AuditAppendSurvivesExpiredRequest`). The fixture
  `TestFixture_AuthG4AuditSurvivesExpiredRequest` stalls the
  session_write store: the expired create's `api_token_issue_failed` row
  lands; the control mux with the raw store loses it.

## Credential classes (observed)

`TestFixture_AuthG4Differential` runs every class on every spelling
through the dest boot and the owner-backed reference mux, each on its own
identically seeded database in the same order, and requires equal
status, observable headers (minted cookie values and `Expires`
normalized), body (minted secrets, token ids and clock values
normalized), audit rows, and table state after every request. It
observed, on both sides:

| Credential | list #186 | create #349 | rotate #351, revoke #350 | session create #348 | switch #317, logout #168 |
| --- | --- | --- | --- | --- | --- |
| none, expired or revoked cookie, expired scoped token, unknown Bearer | 401 | 401 | 401 | 401 | 401 |
| shared key | 401 (no subject) | 201 (body names the user and tenant) | first 201 / 204 with the tenant in the body, then 400 | 400 (no tenant) | 400 (cookie required) |
| all-scopes cookie with CSRF | 200, own tokens | 201 | 400 when the row is gone or another tenant's | 400 (needs an explicit API credential) | 200 / 204 |
| cookie without or with a wrong CSRF header | 200 (GET needs none) | 403 `csrf token is required` | 403 | 403 | 403 |
| non-admin cookie | 200, own tokens | 403 `tokens.create` | 403 | 400 | switch 401 (not all-scopes), logout 204 |
| valid scoped token (personal) | 200 | 403 `tokens.create` | 403 | 201 | 400 (cookie required) |
| cross-tenant admin cookie | 200, own tenant only | 400 (the named user is not in its tenant) | 400 on the other tenant's token | 400 | 200 / 204 |

- **Twins** — an all-scopes cookie or the shared key gets the library
  mux `404 page not found`; a narrow cookie or scoped token gets the
  route-policy 403 `scoped authorization is not yet enabled for this
  route`.
- **Cross-tenant switch** — an all-scopes session of `t-xtn` switching
  to a workspace of `t-active` answers 200 on both sides:
  `switchBrowserSessionWorkspaceQuery`
  (`core: internal/storage/postgres/browser_sessions_schema.go`) checks
  the workspace and tenant are active and the session is all-scopes, not
  that the subject is a member of the target tenant. This is core
  behavior, equal on the dest and the reference, and reported upstream
  rather than changed here (ADR-0002 N1).
- **Store down** (every dest pool and the reference on `127.0.0.1:1`,
  `TestFixture_AuthG4StoreDown`) — equal answers on both sides, never a
  2xx, no core fallback. With only the session_write pool down, the chain
  still resolves, no request answers 2xx, the tables do not change, and
  no answer names the pool address or role.
- **Session timeouts** — a session minted on the session_write pool
  honours the tenant sign-in policy (`TestFixture_AuthG4SessionTimeoutOverride`:
  idle 3600s, absolute 86400s, cookie `Max-Age=86400`, equal to the
  reference). The control revokes the policy SELECT from the role and the
  library silently falls back to the 12h default
  (`core: internal/query/auth/session/timeouts.go`,
  `ResolveSessionTimeouts`), so the grant is what carries the override.
- **Read-your-writes** — `TestFixture_AuthG4ReadYourWrites`: a minted
  cookie resolves on the G2 read at once, a switch shows on the next
  read, a logout denies the cookie at once; a minted token authenticates
  at once, a rotate denies the old token and admits the new one at once,
  a revoke denies it at once. Every auth library pool is primary-pinned
  (`authwrite.Open` through `adminwrite.OpenPinned`), so this holds on a
  replicated primary when both DSNs point at it.

## Idempotency and contention

The library has no idempotency on these routes: a retried #348 or #349
mints a second row. eshu-api adds no mutex, singleflight, advisory lock,
queue, dedup cache, pool of 1, or retry; the session_write pool runs at
its production default of 2. `TestFixture_AuthG4Contention` runs two dest
replicas (separate pools, one database) with 32 parallel requests each on
one row, and the reference mux with the same 64-way burst on its own
database:

| Scenario | Observed (dest and reference) |
| --- | --- |
| rotate one token (shared key) | one 201, 63 x 400; one new active row, the old revoked, no orphan; status multisets equal |
| revoke one token | one 204, 63 x 400; status multisets equal |
| rotate against revoke on one token | exactly one winner, 63 x 400; never the old and a new token both active |
| logout one session | only 204 or the chain's 401; `revoked_at` is no later than the first 204 |
| switch one session to w-1 and w-2 | 200 or the chain's 401; tenant, workspace and policy revision from one target |
| create sessions (scoped token), create tokens (shared key) | 64 x 201 each, 64 distinct rows each |

No answer is a 5xx and the dest database records no deadlock
(`pg_stat_database.deadlocks` after the pools close).

## Grants (census-derived, fixture-proven)

The single source is the iac census
`scripts/auth_g4_session_write_census.py` (`eshu-hq/eshu-api#567`, L0a,
`boatsgroup/iac-eks-eshu#829`). The fixture ports it column for column as
`authG4SessionWriteGrants` (`cmd/eshu-api/auth_g4_fixture_db_test.go`):
203 column privileges, none table-level (146 before the coreserve
v0.9.22 amendment below).

| Privilege | Table | Columns |
| --- | --- | --- |
| INSERT | `browser_sessions` | all 26 columns of `createBrowserSessionQuery` |
| INSERT | `identity_users` | `user_id, subject_id_hash, status, profile_handle_hash, created_at, updated_at, disabled_at, tombstoned_at` (v0.9.22) |
| INSERT | `identity_tenant_memberships` | `tenant_id, workspace_id, user_id, status, membership_source, policy_revision_hash, effective_at, expires_at, disabled_at, tombstoned_at, created_at, updated_at` (v0.9.22) |
| INSERT | `identity_membership_roles` | `tenant_id, workspace_id, user_id, role_id, assignment_source, status, policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at` (v0.9.22) |
| INSERT | `identity_token_metadata` | `token_id, token_hash, token_class, tenant_id, workspace_id, user_id, service_principal_id, status, display_handle_hash, display_label, policy_revision_hash, issued_at, expires_at, revoked_at, last_used_at, created_at, updated_at` |
| UPDATE | `browser_sessions` | the 24 `ON CONFLICT (session_hash) DO UPDATE` SET columns (every column but `session_hash`, `created_at`) |
| UPDATE | `identity_token_metadata` | `status, revoked_at, updated_at` |
| UPDATE | `identity_tenant_memberships` | `policy_revision_hash, updated_at` (v0.9.22) |
| UPDATE | `identity_membership_roles` | `status, assignment_source, policy_revision_hash, tombstoned_at, updated_at` (v0.9.22) |
| SELECT | `browser_sessions` | those 24 plus `session_hash` (the conflict target) |
| SELECT | `identity_token_metadata` | `token_id, token_class, tenant_id, workspace_id, user_id, service_principal_id, status, display_handle_hash, display_label, policy_revision_hash, issued_at, expires_at, revoked_at` |
| SELECT | `identity_users` | `user_id, subject_id_hash, status, disabled_at, tombstoned_at` |
| SELECT | `identity_tenant_memberships` | `user_id, tenant_id, workspace_id, status, disabled_at, tombstoned_at, effective_at, expires_at`, plus `policy_revision_hash, updated_at` (v0.9.22) |
| SELECT | `identity_membership_roles` | `tenant_id, workspace_id, user_id, role_id, assignment_source, status, tombstoned_at, effective_at, expires_at, policy_revision_hash, updated_at` (v0.9.22) |
| SELECT | `identity_roles` | `tenant_id, role_id, status, tombstoned_at` (v0.9.22) |
| SELECT | `identity_local_credentials` | `user_id` (v0.9.22) |
| SELECT | `identity_service_principals` | `service_principal_id, tenant_id, workspace_id, owner_user_id, status, disabled_at, tombstoned_at` |
| SELECT | `identity_sign_in_policies` | `tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds, absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash, updated_at` |
| SELECT | `tenants` | `tenant_id, status, tombstoned_at` |
| SELECT | `workspaces` | `tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash` |

The differential runs the dest on this role and requires answers and
table state identical to the owner-backed reference, so the set is
sufficient: the fixture found no missing or extra column, so the census
stands unchanged. `TestFixture_AuthG4NegativeGrants` proves it is exact
and not wider: the role holds exactly these 203 column privileges
(`pg_attribute.attacl`) and no table-level privilege (`pg_class.relacl`);
every census SELECT column is readable; and the role is refused (`42501`)
every `DELETE` and `TRUNCATE`, `SELECT (token_hash)` and
`SELECT (last_used_at)` on `identity_token_metadata`, any write on
`identity_sign_in_policies`, any read or write of
`governance_audit_events`, the password, MFA, provider-config,
invitation and bootstrap secret columns, and columns the census leaves
out. It is a member of no role. Because of the upsert, the role can
rewrite any session row (including `all_scopes` and `csrf_token_hash`);
that is inherent in a role that may insert sessions. The session and
audit roles keep their G2 sets; the overlap of UPDATE on
`browser_sessions` with the session role is harmless.

### Amended at coreserve v0.9.22 (core #12783 SSO token provisioning)

Core #12783 lets a GitHub or OIDC browser session create (and rotate)
its own personal API token without a local account. Before it does, the
self-service path calls `EnsureExternalIdentityUser` on this pool: it
inserts the subject's `identity_users` row when none exists (no local
credential; it reads only `identity_local_credentials.user_id` to refuse
a subject that has one), upserts the tenant membership and the synced
role assignments (`ON CONFLICT ... DO UPDATE`, so the arbiter and
`EXCLUDED`-read columns need SELECT), and checks the session's role ids
against `identity_roles`. Each new grant was probed on PostgreSQL 18
against the pinned SQL (`EXPLAIN EXECUTE` under the role, 42501 without
it), and `TestFixture_AuthG4ExternalSSOTokenProvision` drives the route:
on the pre-amendment set the dest answered `500` (`permission denied for
table identity_users`, SQLSTATE 42501) where the reference answered
`201`; with the amendment both answer `201` twice and write the same
user, membership, role and token rows. The amendment adds 57 column
privileges (32 INSERT, 7 UPDATE, 18 SELECT) and eight grant lines. Still
no DELETE anywhere, no UPDATE on `identity_users`, no write on
`identity_roles`, and nothing on `identity_local_credentials` beyond
`user_id`; the negative test pins each. This widens session_write from
session and token rows to identity provisioning: a compromised pool can
now create users, memberships and role assignments for existing role
ids. That is the upstream design (the SSO subject is made durable on the
token pool); the widening is recorded for review.

**Grant before deploy (ops-qa):**

```sql
GRANT INSERT (user_id, subject_id_hash, status, profile_handle_hash, created_at, updated_at, disabled_at,
  tombstoned_at) ON identity_users TO eshu_api_authlib_session_write;
GRANT INSERT (tenant_id, workspace_id, user_id, status, membership_source, policy_revision_hash, effective_at,
  expires_at, disabled_at, tombstoned_at, created_at, updated_at),
  UPDATE (policy_revision_hash, updated_at),
  SELECT (policy_revision_hash, updated_at) ON identity_tenant_memberships TO eshu_api_authlib_session_write;
GRANT INSERT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, policy_revision_hash,
  effective_at, expires_at, tombstoned_at, created_at, updated_at),
  UPDATE (status, assignment_source, policy_revision_hash, tombstoned_at, updated_at),
  SELECT (tenant_id, workspace_id, user_id, role_id, assignment_source, status, tombstoned_at, effective_at,
  expires_at, policy_revision_hash, updated_at) ON identity_membership_roles TO eshu_api_authlib_session_write;
GRANT SELECT (tenant_id, role_id, status, tombstoned_at) ON identity_roles TO eshu_api_authlib_session_write;
GRANT SELECT (user_id) ON identity_local_credentials TO eshu_api_authlib_session_write;
```

## Telemetry

- Dispatch: `local_ok`, `local_503`, `local_retryable_503`, and on the
  writes `local_unknown_outcome_503`; never a core outcome
  (`TestAuthG4FlagOnFilesLocalOutcomes`). The request log line carries
  `failure=late_commit` or `failure=outcome_unknown` on the writes'
  post-expiry answers. Families are the existing ones for these paths.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_session_write"}`
  and its nine `eshu_api_db_pool_connect_failures_total` rows
  (`TestAuthG4BootRegistersPoolStats`,
  `TestAuthG4ConnectFailuresCountSessionWrite`). Token lifecycle audit
  rows count on the shared `eshu_api_auth_audit_events_total` (still two
  rows). See `docs/telemetry.md`.
- Flag-off `/metrics` is the base golden byte for byte
  (`api/testdata/metrics_flag_off.golden` unchanged).

## Disclosed divergences

- **Write budget** — the post-expiry answers in "The write budget" are
  eshu-api's own (core has no budget). The late 2xx passes verbatim; the
  outcome-unknown 503 is the recorded N1 deviation for writes.
- **Telemetry** — OFF `core_ok` vs ON `local_ok`; ON adds no core latency.
- **Pool budget** — session_write takes 2 connections per replica at the
  default: 10 auth library connections per replica (session 4, audit 2,
  admin read 2, session write 2) within the 33-per-replica share; 32
  with a 22-connection admin writer reservation, leaving 1. Auth-G5 and
  later need a fresh primary census first.
- **OIDC bearer** — dark, as on G2.
- **Primary pin** — ruling section 6 says the preflight must check that
  the session_write DSN is primary-pinned (`target_session_attrs=read-write`).
  `cmd/eshu-api-l2-preflight` (`flagDSNs` in `internal/l2preflight`)
  checks presence only: the DSN arrives through a `secretKeyRef`, and the
  preflight never reads a secret value. The pin is enforced at boot
  instead: `authwrite.Open` opens every pool through
  `adminwrite.OpenPinned`, which refuses a standby or read-only server on
  connect (`TestPinRefusalsThroughOpenPinned` in `internal/authwrite`
  proves the refusal on that shared path, which session_write takes too).
  A misrouted DSN fails closed on its first connect rather than serving
  stale reads.

## Closure golden

Unchanged by this leaf: `scripts/coreserve-v0.3.0-closure.txt` and
`scripts/check-parity.sh` pass. No new import; `go.mod` and `go.sum` are
untouched.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g4_wave_test.go`, `api/auth_g4_budget_test.go` (`TestAuthG4*`), `TestRouteTableGolden`, `TestAuthWaveRouteTableGoldens/g4` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g4_boot_test.go`, `auth_g4_audit_test.go` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g4_fixture_test.go` (`Differential`, `StoreDown`), `auth_g4_fixture_grants_test.go` (`NegativeGrants`), `auth_g4_fixture_lifecycle_test.go` (`SessionTimeoutOverride`, `ReadYourWrites`), `auth_g4_fixture_stall_test.go` (`AuditSurvivesExpiredRequest`), `auth_g4_contention_test.go` (`Contention`) | the `auth-g4-fixtures` job, the pinned PostgreSQL 18.7 under `-race`, fails on any skip |

The fixture builds on the G2 fixture (the same pinned core migrations,
applied verbatim from the module cache), adds the G3 seed, and creates
the session_write role per run with the census name plus a per-run
suffix, so reruns on one cluster never collide.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no session_write DSN, an image at or
past this change turns the seven routes that relay to core today into
permanent local 503s (and logs the boot WARN). On ops-qa, where the flag
is on, that breaks logout, workspace switch, and token management. The
session_write role, secret (`eshu-api-authlib-session-write/dsn`), and DSN
(L0a) must be live on ops-qa before an image at or past this merge rolls
there, and the image bump sets the DSN in the same iac change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without
`ESHU_API_AUTH_SESSION_WRITE_DSN` (and without
`ESHU_API_AUTH_ADMIN_READ_DSN`).

## L2 checklist (enablement leaf)

- `ESHU_API_AUTH_SESSION_WRITE_DSN` set, primary-pinned
  (`target_session_attrs=read-write`, like the session DSN), in the same
  change that rolls an image at or past this commit with the flag on.
- The iac census grants applied and diffed against
  `authG4SessionWriteGrants`; owner sign-off on the CREATE ROLE (the
  first role that can mint sessions and tokens).
- The pool budget re-run jointly with any admin writer reservation.
- Capacity: token lifecycle audit rows through the 2-connection audit
  pool; watch `eshu_api_auth_audit_events_total{result="error"}` and
  `eshu_api_dispatch_total{outcome="local_unknown_outcome_503"}`.

## Rollback

Unset `ESHU_API_AUTH_COMPUTE` (every auth wave returns to the d8 lane and
the core write-through), or roll back the image. Unsetting only the
session_write DSN with the flag on does not roll back: the seven routes
then answer the local 503.
