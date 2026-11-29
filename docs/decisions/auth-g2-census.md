# Auth G2 census — session and self reads (3 operations)

**Status** — Living P0 record. This record observes the flag-gated G2
library lane (`eshu-hq/eshu-api#514`, auth-G2 L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/514-g2-l1-mount`, base
`origin/main 04fbf0d` ("Merge pull request #520"). Pinned library
`go/coreserve v0.2.0` (bumped to v0.3.0 by `eshu-hq/eshu-api#562`, core
`f0b5ae9a3661`; the SQL behind these reads is byte-identical across the
bump, see the G3 census), whose `go.mod` pinned the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261128230627-78c0eae629d2` when this
leaf merged. Every `core:` reference below is a path inside that module
at that pin.

**Ruling** — the auth-G2 arbiter ruling on epic #69 (one
`NewCoreServeMux` at flag-ON boot with DB, Graph, and Getenv nil, serving
only the three patterns and their trailing-slash twins; flag ON bypasses
`d8Gate` and the N3 front for these routes; a DSN unset answers the G1
local 503; never a nil-DB library; no post-processing of library bytes).

## Census scope

| # | Operation | Row |
| --- | --- | --- |
| #183 | `GET /api/v0/auth/browser-session` | filled below |
| #194 | `GET /api/v0/auth/sessions` | filled below |
| #190 | `GET /api/v0/auth/profile` | filled below |

Each pattern also carries its trailing-slash twin (`.../browser-session/`,
`.../sessions/`, `.../profile/`), a subtree pattern, so
`GET /api/v0/auth/browser-session/context` rides the lane too. The wave
golden `api/testdata/route_table_auth_g2.golden` pins all nine probes.

## The lanes (definitions)

- **Flag OFF (default)** — the D8 lane, unchanged: `d8Gate` (shared key
  native write-through, foreign classes relay, credential-less 401, or the
  N3 front when `ESHU_LOCAL_AUTH` is on) then the core write-through.
  `authG2Seam` (`api/auth_g2_wave.go:80`) hands the d8 chain back
  untouched, and the registered patterns are identical (the shared
  `api/testdata/route_table.golden` is byte-for-byte unchanged).
- **Flag ON, library mux wired** — `serveAuthG2Routed`
  (`api/auth_g2_wave.go:93`) skips `d8Gate` and the N3 front and the
  library mux (`cmd/eshu-api/auth_g2_boot.go:109`) judges every
  credential class and answers. The library writes straight to the
  client through a status-only observer (`authG2StatusWriter`): no
  capture, no re-encoding, no header rewrite. Nothing relays to core.
- **Flag ON, no library mux** — either G2 DSN unset (or both), or no
  auth enforcement source (an empty `ESHU_API_KEY` and no scoped-token
  file): the G1 local 503, byte-identical to the providers lane with no
  store (`backend_unavailable`, `eshu-api: auth compute store is not
  configured`, never a `Retry-After`). Nil core origin answers the G1
  nil-core 503. A nil-database library is never served.

The seam is the single change to the shared router:
`api/router_auth.go:85` wraps the d8 chain in `authG2Seam`. Only the
three G2 patterns reach the library; every other route in the server
keeps its lane (`TestAuthG2FlagOnMountsNoOtherRoute`).

## Boot wiring (all three rows)

Flag ON with both `ESHU_API_AUTH_SESSION_DSN` and `ESHU_API_AUTH_AUDIT_DSN`
(`cmd/eshu-api/auth_g2_boot.go`):

1. The existing nil-DB `BuildAuthWiring` probe runs first, so
   provider-login settings (OIDC, GitHub, SAML) still refuse the boot:
   login flows stay dark.
2. `NewGovernanceAuditStore` over the audit pool, then
   `NewGovernanceAuditAppender`, wrapped in `countingAuditAppender`
   (`cmd/eshu-api/auth_g2_audit.go`).
3. `BuildAuthWiring` over the session pool with that audit store.
4. `BuildScopedTokenAuth` over the session pool with the shared key.
   When it reports `EnforcementConfigured=false` (an empty
   `ESHU_API_KEY` and no scoped-token file), the boot stops here and
   leaves G2 unmounted. A mux on that chain would open dev-mode reads
   (`core: internal/query/auth.go:178`): a valid cookie would get 200,
   while the flag-off D8 gate fails closed on the empty key and answers
   401 (`api/d8.go:261`). The guard sits at the mux build, which
   later waves reuse.
5. One `NewCoreServeMux` with DB, Graph, and Getenv nil, the shared key,
   the scoped-token chain, `NewBrowserSessionResolver(session pool)`, the
   counted appender, `GovernanceStatusConfigFromEnv`, and the wiring.
6. `RegisterDBStats` for `auth_library_session` and `auth_library_audit`.

Fail-closed states, each logged once at boot (never per request: the
flag is shared with G1 and the serving lane logs no WARN):

- Flag on with one or both DSNs unset, zero included: mounts nothing and
  logs one WARN, `auth-G2 routes are not mounted`, naming every absent
  variable and saying the three routes answer the local 503.
- Flag on with both DSNs and no enforcement source: mounts nothing and
  logs that WARN naming `ESHU_API_KEY` (never a value).
- `ESHU_AUTH_RESOURCE_URI` set with both DSNs refuses the boot (OIDC
  bearer resolution stays dark after G2). The refusal reads only
  eshu-api's own environment; see Disclosed divergences.

No error or log carries a DSN, user, password, or host
(`TestAuthG2BootRefusesOIDCBearerAudience`,
`TestAuthG2BootWithoutBothPoolsMountsNothing`,
`TestAuthG2BootRequiresAnEnforcingKey`).

## Credential classes and denial shapes (all three rows)

The auth chain is `core: internal/query/auth.go:142`
(`authMiddlewareWithRoutePolicy`) with the cookie branch at `:288`
(`tryBrowserSessionAuth`). All three routes are `scopedRouteIdentityBound`
(`core: internal/query/auth_scoped_routes_completeness.go:104,107,108`),
so an all-scope caller enters without the governance route policy. The
fixture observed these answers on both the dest and the reference
(`TestFixture_AuthG2Differential`):

| Credential | browser-session | sessions | profile |
| --- | --- | --- | --- |
| none, junk cookie, expired cookie, revoked cookie, cookie on a tombstoned tenant, non-Bearer scheme, empty Bearer, expired scoped token, unknown Bearer | 401 | 401 | 401 |
| valid cookie (`__Host-eshu_session` or `eshu_session`), all-scope or narrow | 200 | 200 | 200 |
| shared key (with or without `?tenant_id=`) | 400 | 401 | 401 |
| valid scoped token | 400 | 401 | 200 |

- **401** — `{"correlation_id","error_code":"unauthenticated","message":
  "authentication is required"}` with `WWW-Authenticate: Bearer`, no
  `details` member (the dest D8 401 carries `details.reason`; that is how
  the boot tests tell the two apart). With `Accept:
  application/eshu.envelope+json` the envelope form `{"data":null,
  "truth":null,"error":{"code":"unauthenticated",...}}`.
- **400** — `{"detail":"browser session cookie authentication is
  required","error":"Bad Request"}` (`core:
  internal/query/browser_session_handler.go:216`: a non-cookie caller).
- **Twins** — after the same chain, an all-scope or shared-key caller gets
  the library mux `404 page not found`; a narrow cookie or scoped token
  gets the route-policy 403 `{"error_code":"permission_denied","message":
  "scoped authorization is not yet enabled for this route"}`, which
  appends one `read_authorization` row (`actor_class=browser_session`
  or `scoped_token`, `decision=denied`,
  `reason_code=scoped_route_not_enabled`).
- **Store down** (both dest pools and the reference on the same dead
  port, `127.0.0.1:1`, `TestFixture_AuthG2StoreDown`) — every class
  answers 401, the shared key included: the scoped identity resolver
  errors before the shared-key compare, and a refused connection on an
  unbounded pool is not classified as the retryable identity-store 503.
  Same on the reference. A raw-pool reference is representative of
  core-api here: core-api opens its identity pool unbounded
  (`core: cmd/core-api/main.go:76` to
  `core: internal/runtime/data_stores.go:180` to
  `core: internal/storage/postgres/infra/inventory/fence.go:131`,
  `stdlib.OpenDB`, no bounded connector), and
  `identityStoreOutageClass` (`core: internal/scopedtoken/identity.go:188`)
  does not claim a bare connect error. No core fallback. See Known
  upstream gap.

## P0 row: #183 `GET /api/v0/auth/browser-session`

- **Handler** — `BrowserSessionHandler.handleCurrent` (`core:
  internal/query/browser_session_handler.go:216`): the cookie caller's
  auth context as `{"auth":{...}}` (mode, tenant, workspace, subject
  class and hash, policy revision, roles, all_scopes, grants). No store
  call beyond the resolver.
- **Tables and columns (session pool)** — the cookie resolve, which every
  cookie request runs on all three routes (`core:
  internal/storage/postgres/browser_sessions.go:158`):
  1. `revokeStaleOIDCBrowserSessionQuery` — `UPDATE browser_sessions SET
     revoked_at, updated_at WHERE session_hash, revoked_at, subject_class,
     external_auth_validated_at, external_auth_stale_after`. It runs on
     every resolve, before the read; the fixture caught a grant set that
     lacked `UPDATE (revoked_at)`.
  2. `resolveBrowserSessionQuery` — `SELECT` and a refresh `UPDATE ...
     RETURNING` on `browser_sessions` (session_hash, csrf_token_hash,
     tenant_id, workspace_id, subject_id_hash, subject_class,
     policy_revision_hash, role_ids, all_scopes,
     permission_catalog_enforced, allowed_scope_ids,
     allowed_repository_ids, allowed_permission_features,
     allowed_permission_data_classes, issued_at, last_seen_at,
     idle_expires_at, absolute_expires_at, revoked_at,
     external_auth_validated_at, external_auth_stale_after; sets
     last_seen_at, idle_expires_at, updated_at), joined to `tenants`
     (tenant_id, status, tombstoned_at) and `workspaces` (tenant_id,
     workspace_id, status, tombstoned_at, policy_revision_hash).
  - Bearer callers resolve through the scoped-token chain (see #190).
- **Audit events (audit pool)** — every 401 appends one
  `read_authorization` row (`actor_class=anonymous`,
  `scope_class=admin`, `decision=denied`,
  `reason_code=authentication_required`, the request correlation ID).
  200 and 400 append nothing. The fixture compares the rows each request
  appends on both lanes.

## P0 row: #194 `GET /api/v0/auth/sessions`

- **Handler** — `BrowserSessionListHandler.handleListSessions` (`core:
  internal/query/browser_session_list.go:71`): cookie callers only (any
  other mode is 401 from the handler), metadata-only rows, `limit`
  default 20 capped at 100, `offset`, and `prev`/`next` links. Rows list
  every session of the subject, revoked ones and other tenants' included
  (the fixture shows the tombstoned-tenant row), with `current` computed
  in SQL. A store error answers 500 (`failed to list browser sessions`),
  499 on a client cancel.
- **Tables and columns (session pool)** — the cookie resolve above, then
  `listBrowserSessionsBySubjectQuery`: `browser_sessions` (issued_at,
  last_seen_at, idle_expires_at, absolute_expires_at, tenant_id,
  workspace_id, revoked_at, session_hash compared, subject_id_hash).
- **Body comparison** — `last_seen_at` and `idle_expires_at` move on
  every resolve, so the differential checks they parse and blanks them;
  every other byte must match.
- **Audit events** — the 401 row as in #183.

## P0 row: #190 `GET /api/v0/auth/profile`

- **Handler** — `ProfileHandler.handleProfile` (`core:
  internal/query/profile_handler.go:45`): any caller with a subject hash
  (cookie or scoped token; the shared key has none, so 401). MFA status
  is read only when the caller carries a tenant; a store error answers
  500 (`failed to fetch mfa status`), never `has_active_mfa:false`.
- **Tables and columns (session pool)** — the cookie resolve above, or
  the scoped-token chain (`core:
  internal/storage/postgres/identity_api_tokens_sql.go`):
  `identity_token_metadata` (token_hash, token_class, tenant_id,
  workspace_id, user_id, service_principal_id, policy_revision_hash,
  status, revoked_at, expires_at; `UPDATE last_used_at, updated_at` on a
  match), `tenants`, `workspaces`, `identity_users` (user_id,
  subject_id_hash, status, disabled_at, tombstoned_at),
  `identity_service_principals`, `identity_tenant_memberships`,
  `identity_membership_roles`, `identity_service_principal_roles`,
  `identity_roles`, `identity_role_grants`, `identity_role_scope_targets`,
  `identity_role_repository_targets` (status, tombstone, effective and
  expiry columns plus the join keys). Then
  `getLocalIdentityMFAStatusQuery`: `identity_mfa_factors` (user_id,
  factor_kind, status, revoked_at, created_at) joined to
  `identity_users.subject_id_hash`.
- **Audit events** — the 401 row as in #183. A valid scoped token appends
  nothing on this mux (no allowed-read appender is wired, same as core).

## Grants (derived, fixture-proven)

The fixture creates both roles with exactly the column grants
`cmd/eshu-api/auth_g2_fixture_db_test.go` lists (`authG2SessionGrants`,
`authG2AuditGrants`), runs the dest pools on them, and requires answers
identical to the owner-backed reference, so the set is sufficient.
`TestFixture_AuthG2NegativeGrants` proves it is not wider: the session
role cannot append audit rows, read external-identity or credential
columns, set `all_scopes` or `csrf_token_hash`, insert or delete
sessions, or revoke tokens; the audit role can only `INSERT` and read
`event_id` (the `ON CONFLICT (event_id) DO NOTHING` target). L0a carries
these grants to iac; diff it against this list.

## Telemetry

- Dispatch: the lane files `local_ok` for any library answer except a
  503, `local_503` (or `local_retryable_503` with `Retry-After`) for a
  library 503 and for the unconfigured lane, never a core outcome
  (`TestAuthG2FlagOnFilesLocalOutcomes`). The request log line says
  `retry_after=true` beside `local_retryable_503` and `false` otherwise,
  as the delta-union lane does (`TestAuthG2RequestLogRetryAfterIsTruthful`).
  Families `browser_session`, `session_list`, `profile`.
- New tail series: `eshu_api_auth_audit_events_total{result}` and the
  `eshu_api_db_pool_*{pool="auth_library_session"|"auth_library_audit"}`
  gauges. See `docs/telemetry.md`.
- The library's own `eshu_dp_*` series and store spans cover the SQL.

## Disclosed divergences

- **OIDC bearer** — dark. The mux has no OIDC bearer resolver, so a core
  deployment that accepts OIDC bearers on these routes would see them 401
  here. The boot refuses `ESHU_AUTH_RESOURCE_URI` with both DSNs set; L2
  must confirm no OIDC bearer traffic hits these routes before the flip.
- **Telemetry** — OFF `core_ok` vs ON `local_ok`; ON adds no core latency.
- **Pool budget** — the two pools are the #512 budget,
  `(4 + 2) x (1 + 1) = 12` on the primary line at the defaults.
- **Request budget** — the G2 lane bounds each library call with one
  deadline, `api.AuthG2RequestBudget` (4s, a design default below the 5s
  pool connect timeout), applied once in `serveAuthG2Local` and never per
  store (`eshu-hq/eshu-api#524`). The library has no budget of its own,
  and on a context error its cookie path answers a bare 401: a false
  denial of a valid cookie. So when the library first writes after the
  deadline, the lane drops the library's headers and answers its own
  `503` `backend_unavailable` with `Retry-After`, filed
  `local_retryable_503` with `failure=timeout`. This is a recorded N1
  deviation limited to answers written after expiry; core has no budget,
  so there is no core answer to match. An answer written before the
  deadline passes through byte for byte, a canceled caller is not an
  expiry, and flag off the d8 lane gets no deadline
  (`TestAuthG2StalledStoreReturnsWithinBudget`, the
  `TestAuthG2Budget*` unit tests).
- **Credential-less traffic writes audit rows** — flag off, a
  credential-less request answers the D8 401 with no database contact.
  Flag on, every such request reaches the library and `INSERT`s one
  `governance_audit_events` row through the 2-connection audit pool. A
  scanner or a misconfigured client now drives primary writes at its
  request rate. See the L2 checklist.
- **`ESHU_AUTH_RESOURCE_URI` refusal sees only eshu-api's environment**
  — a value set only on the core-api side is invisible to this boot
  check, and OIDC bearers on these routes then get silent 401s. The L2
  preflight (`eshu-hq/eshu-api#525`) must compare both sides.

## Closure golden

Unchanged at this leaf: `scripts/coreserve-v0.2.0-closure.txt` (495 lines; now
`scripts/coreserve-v0.3.0-closure.txt`, 496 lines, after #562) and
`scripts/check-parity.sh` pass. The leaf adds no import outside the
pinned set (`go.mod`/`go.sum` untouched; the fixture's
`github.com/jackc/pgx/v5/stdlib` is part of the direct pgx requirement).

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g2_wave_test.go` (`TestAuthG2*`), `TestRouteTableGolden`, `TestAuthWaveRouteTableGoldens/g2` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g2_boot_test.go`, `auth_g2_audit_test.go` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g2_fixture_test.go` (`TestFixture_AuthG2Differential`, `StoreDown`, `NegativeGrants`, `Contention`), `auth_g2_fixture_key_test.go` (`TestFixture_AuthG2EmptyKeyNeverServesAValidCookie`) | the `auth-g2-fixtures` job, a throwaway `postgres:18-alpine` under `-race`, fails on any skip |

The fixture applies the pinned core migrations (`001`, `006b`-`006g`,
`050`-`053`, `061`, `063`) verbatim from the module cache, so the DDL is
the exact bytes `go.sum` pins.

## Known upstream gap (shared, not a divergence)

Both binaries answer 401 on a refused identity-store connection, where
`core: internal/scopedtoken/README.md` documents a retryable 503 for "a
lost or refused connection". Two upstream facts produce it:

- Core-api's identity pool is unbounded (the trace in the store-down
  bullet), so a refused connection reaches `identityStoreOutageClass` as
  a bare connect error, which it does not claim. Only SQLSTATE class 53,
  a bare deadline, `driver.ErrBadConn` or `sql.ErrConnDone`, or a
  bounded-connector unavailable or timeout class
  (`core: internal/storage/postgres/boundederr/error.go:92-108`) gets the
  503 (`ErrIdentityStoreUnavailable`, `core: internal/query/auth.go:211-236`).
- The shared chain builder builds the identity resolver without
  `WithTelemetry` (`core: internal/core/auth/scoped_token.go:74-81`), so
  a classified outage files no
  `eshu_dp_auth_identity_store_unavailable_total` count on either
  binary. The `auth.identity_store.unavailable` log event is still
  emitted: with no logger attached `classifyStoreError` falls back to
  `slog.Default()` (`core: internal/scopedtoken/identity.go:148-174`), so
  the line goes to the process default logger, not the logger the boot
  injected, and an operator reading only the injected logger's output
  does not see it.

eshu-api's pools are unbounded too (`internal/adminwrite/errors.go`
`ConnectError`, the `internal/adminwrite/pool.go` connector seam).
Tracked by `eshu-hq/eshu-api#522` (upstream tracking, not an L2 gate)
and an upstream eshu issue.

**Disclosed unknown** — eshu-api's pools set a 5s connect timeout when
the DSN sets none (`internal/adminwrite/pool.go:19`, `:84-86`), so a
blackholed primary surfaces as a deadline and answers the retryable 503.
Core-api's DSN may set no connect timeout, in which case the same
blackhole holds the request until the client gives up. The live core-api
DSN was not inspected.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no G2 DSNs, an image at or past this
change turns the three routes that relay to core today into permanent
local 503s (and logs the boot WARN). Never run the flag on such an image
without both G2 DSNs set in the same change.

## L2 checklist (enablement leaf)

- Both G2 DSNs set in the same change that rolls an image at or past
  this commit with the flag on (Upgrade trap).
- A non-empty `ESHU_API_KEY` (or a scoped-token file), or G2 stays
  unmounted with the boot WARN.
- `ESHU_AUTH_RESOURCE_URI` compared on the core-api and eshu-api sides
  (`eshu-hq/eshu-api#525`); no OIDC bearer traffic on these routes.
- Capacity and rate: credential-less and denied requests each `INSERT`
  one audit row through the 2-connection audit pool. Measure the live
  denial rate on the three routes and confirm the audit pool and the
  primary absorb it, and watch
  `eshu_api_auth_audit_events_total{result="error"}`.
- Gates: `eshu-hq/eshu-api#523` (B2, connect-failure counter), `#524`
  (B3, request budget: the lane has none yet), and `#525` (B4, preflight)
  land before the flip. `#522` is upstream tracking, not a gate.

## Rollback

Unsetting a G2 DSN does not restore service: with the flag on, the three
routes then answer the local 503. The only rollback to a working lane is
unsetting `ESHU_API_AUTH_COMPUTE`, which also reverts G1. Flag off
returns the D8 lane byte for byte. No data migration involved: the lane
writes only what core writes on the same requests (the session refresh,
the token `last_used_at`, the stale OIDC revoke, and denial audit rows).
