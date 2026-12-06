# Auth G7b census — OIDC and GitHub login (4 routes)

**Status** — Living P0 record. This record observes the flag-gated G7b
library lane (`eshu-hq/eshu-api#609`, auth-G7b L1). The mountable form
has landed: with the flag on, the oauth_login pool, the shared chain,
and the guarded login egress client, the boot builds the oauth_login
mux (below). The code still lands dark — it authorizes no enablement,
sets no DSN, and the live roll on ops-qa is the separate L2 leaf
(`eshu-hq/eshu-api#611`). Any lane move after this census must diff
against this table and update it in the same change.

**Baseline identity** — the unmounted leaf landed on branch
`drive/609-g7b-l1-oauth-login`; the mountable flip landed on top of it;
the grant census was reconciled to the live 216-column role in
`eshu-hq/eshu-api#642`. Pinned library `go/coreserve v0.9.3`, whose
`go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261206054943-17d640193f8d`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the auth-G6/G7 arbiter ruling (on top of the G3, G4 and G5
rulings): six privilege classes; G7b is the four OIDC and GitHub login and
callback routes on their own `oauth_login` pool and role, which reads the
sealed secret (opened with the DEK) and writes the login state rows; one
mux per privilege class with no fork (the chain on the session and audit
pools, the handlers on the oauth_login pool); the G4 audit decorator over
the AUDIT pool, unchanged; the G7 budget lane (`api/auth_g7_budget.go`,
owned by G7a), unchanged, with the 4s budget not raised; the DSN unset
answers the G1 local 503 and never the relay; no serialization in
eshu-api. The SAML triple is G7a; enable (#343) and test-connection
(#345) are G6d; the three provider-config GET reads are G6c.

## Census scope

| # | Route | Library handler (core) | Store (core) |
| --- | --- | --- | --- |
| #189 | `GET /api/v0/auth/oidc/login` | `internal/oidclogin/service.go` login start | `internal/storage/postgres/oidc_login_schema.go` `createOIDCLoginStateQuery` |
| #188 | `GET /api/v0/auth/oidc/callback` | `internal/oidclogin/service.go` callback | `consumeOIDCLoginStateQuery`, `resolveOIDCGroupRolesQuery`, `resolveOIDCActiveRolesQuery`, `resolveOIDCRoleScopeTargetsQuery`, `resolveOIDCRoleRepositoryTargetsQuery`, `externalSubjectActiveQuery` |
| #185 | `GET /api/v0/auth/github/login` | `internal/githublogin/service.go` login start | `internal/storage/postgres/github_login_schema.go` `createGitHubLoginStateQuery` |
| #184 | `GET /api/v0/auth/github/callback` | `internal/githublogin/service.go` callback | `consumeGitHubLoginStateQuery` (grant resolution reads the same mapping tables) |

The wave golden `api/testdata/route_table_auth_g7b.golden` pins 12
probes (the four routes, each slash twin resolving to the relay, and the
unmatched `probe` spellings); the shared `api/testdata/route_table.golden`
is byte-identical. The seam's own list is `api.AuthG7bRoutes()`; the boot
WARN names the routes from it. No pattern is in two waves
(`TestAuthG6G7NoRouteInTwoWaves`).

## The lanes

- **Flag OFF (default)** — every spelling keeps its legacy terminated
  lane byte for byte (`TestAuthG7bFlagOffKeepsLegacyLanes`).
- **Flag ON, G7b mux wired (mountable form)** — the G7 seam sends the
  four patterns to the oauth_login library mux (`buildAuthG7b`,
  `cmd/eshu-api/auth_g7b_boot.go`) through the G7 lane. Nothing relays
  to core. Full preconditions mount regardless of IdP environment; with
  no IdP family configured the library's own login handlers answer
  their own 503 (`TestAuthG7bBootMountsTheLibrary`,
  `TestAuthG7bBootMountsWithLiveIdP`).
- **Flag ON, no G7b mux** — the oauth_login DSN, a G2 DSN, an enforcement
  source, or the guarded login egress client absent (and no IdP family
  live): the G1 local 503, never the relay
  (`TestAuthG7bFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G7b routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG7bBootMountsNothingWithoutFullPreconditions`,
  `TestAuthG7bBootRefusesWithoutGuardWhenNotLive`).

## Boot wiring

Flag ON with `ESHU_API_AUTH_OAUTH_LOGIN_DSN`, the two G2 DSNs, an
enforcement source, and the login client built: the boot builds the
oauth_login mux on the shared chain, hands the wiring the strict
`internal/idpegress` login client through `LoginHTTPClient` (only the
G7b class carries it; every other wave's wiring gets nil and builds no
login handler — with a database present core logs
`auth.oidc.login_client_missing` / `auth.github.login_client_missing`
per enabled family and those muxes answer login 503s), and mounts
regardless of IdP environment. The DB-nil boot probe hides exactly the
four OAuth activation variables (`ESHU_AUTH_OIDC_ENABLED`,
`ESHU_AUTH_OIDC_CONFIG_FILE`, `ESHU_AUTH_GITHUB_ENABLED`,
`ESHU_AUTH_GITHUB_CONFIG_FILE` — the exact core
`internal/core/auth/env.go` names at the pin) when the oauth_login pool
exists, composing independently with the SAML hide
(`TestAuthLibraryProbeGetenvHidesOAuthVars`); without the pool the
probe's refusal stands. Flag ON with any of those variables live and
any mount precondition absent (pool, chain, client nil, or client
error) refuses the boot — at the probe without the pool, at the G7b
gate otherwise — naming the flag, the live variables, and every absent
variable, never a DSN or secret value
(`TestAuthG7bBootFailsFastWhenLiveIdPAndPreconditionAbsent`,
`TestAuthG7bGateRefusesLiveIdPWithBrokenGuard`,
`TestAuthG7bGateRefusesLiveIdPWithoutPools`). A live config file the
wirings cannot read refuses at the G2 wiring
(`TestAuthG7bBootRefusesUnusableIdPConfigFile`).
`TestAuthG7bBootIdPDisabledValuesAreNotLive` pins the liveness boundary
(explicit false-y values and blank paths are not live).

## SSRF: probe versus login, closed by the login seam

G6d's test-connection (#345) is an authenticated tenant-admin probe of one
stored URL. G7b's login start and callback are unauthenticated: anyone can
trigger pod egress to the stored OIDC issuer and GitHub endpoints
repeatedly (oracle plus amplification), so the guard bar is higher, not
lower, than #603's. Upstream `eshu#11862` threaded an injectable HTTP
client through the three testers only, which was insufficient for login.
That gap is now closed: pinned `go/coreserve v0.6.0` carries the
login-path injectable HTTP client (`Deps.LoginHTTPClient` threaded to the
oidclogin connector — `oidc.ClientContext` for discovery, exchange, and
the lazy JWKS key set — and the githublogin connector; nil builds no
login handler and never falls back to `DefaultClient`), and this leaf
feeds it `internal/idpegress.NewLoginClient` — the #603 guarded dialer
(https-only, resolve-all, non-global dial refused, pinned-IP dial with
ServerName=hostname, Proxy=nil, redirect cap 5 re-validated per hop)
under the login client's own timeout (15s), redirect cap, and refusal
errors, so login policy stays tunable apart from the probe's. The pin
bump and the guard wiring land in this same series, and the mux mounts
only with the client built. Proof: the seven `TestLoginClient*`
tripwires in `internal/idpegress` (the mixed-DNS leg runs there, through
the same guarded builder — the shipped client has no resolver seam by
design), and `TestFixture_AuthG7bMountedLoginGuard`, which boots the
mounted mux under the census role against a loopback mock issuer: the
strict client writes its state row, then discovery is denied before any
dial (zero issuer hits, no redirect), while the `_test.go`-only
permissive client discovers once and redirects. The env-file provider
keeps that positive leg inside the census grants (no DB revision read);
`TestAuthG7bNoEgressWhileUnmounted` still trips a seam-layer change that
makes the api-terminated routes fetch while unmounted.

## FINDING: the login start upserts provider config (owner sign-off)

`createOIDCLoginStateQuery` and `createGitHubLoginStateQuery` begin with
an `INSERT INTO identity_provider_configs ... ON CONFLICT
(provider_config_id) DO UPDATE ... status = 'active'`: the unauthenticated
public login start writes the provider-config row (status `active`) before
it writes the state row. The oauth_login role therefore holds
INSERT and UPDATE on the upsert columns by design, and the row write is
owner-gated at L2 (the upsert lands on satellite only with the
egress-policy, sealed-secret, and pool-budget sign-offs below). The
fixture proves the upsert shape on the library's own SQL text
(`TestFixture_AuthG7bStateConsumedOnce` asserts both seeded providers read
back `active`).

## SQL (core `internal/storage/postgres/`)

| Statement | Used by |
| --- | --- |
| upsert `identity_provider_configs` (9 INSERT columns, 7 UPDATE columns, `ON CONFLICT (provider_config_id) DO UPDATE ... WHERE tombstoned_at IS NULL`) (`oidc_login_schema.go`, `github_login_schema.go`) | both login starts |
| `INSERT INTO identity_oidc_login_states` (12 columns) / `identity_github_login_states` (11 columns) | login starts |
| `UPDATE ..._login_states SET consumed_at, updated_at WHERE state_hash AND consumed_at IS NULL AND expires_at > now RETURNING ...` | callbacks |
| `selectActiveProviderConfigForLoginQuery` (`identity_provider_config_login_reads.go`): `identity_provider_configs` JOIN `identity_provider_config_revisions` (`active_revision_id`, `provider_config_id, revision_id, sealed_secret, configuration`) | DB-backed provider login start & callback |
| `resolveOIDCGroupRolesQuery`, `resolveOIDCRoleScopeTargetsQuery`, `resolveOIDCRoleRepositoryTargetsQuery`, `resolveIdentityAPITokenPermissionsQuery` (`identity_api_tokens_sql.go`) | callback grant & permission resolution |
| `createBrowserSessionQuery` (`browser_sessions_schema.go`: 26 INSERT, 24 `DO UPDATE`, 25 SELECT, plus `workspaces.policy_revision_hash`) | callback session issuance |
| `selectSignInPolicyQuery` & `recordSSOAdminVerificationQuery` (`identity_sign_in_policy_sql.go`: 10 SELECT, 4 INSERT, 2 UPDATE) | callback session timeout policy & sticky SSO-admin verification |

No statement reads `xmax`. The creates carry no `RETURNING`. Refresh-only
statements (`resolveOIDCActiveRolesQuery` reading
`identity_role_scope_targets.policy_revision_hash`, and
`externalSubjectActiveQuery` reading `identity_external_subjects` and
`identity_users`) do not run on OAuth login routes and are excluded from
the grant set.

## Grants (census-derived, fixture-proven, live 216-column role)

Role `eshu_api_authlib_oauth_login`, column level only, no table-level
privilege, no DELETE, member of no role. 216 column privileges across 23
column GRANT statements: 62 INSERT, 37 UPDATE, 117 SELECT
(`eshu-hq/eshu-api#642`). The single record is `authG7bOAuthLoginGrants`
(`cmd/eshu-api/auth_g7b_fixture_test.go`).

| Table | INSERT | UPDATE | SELECT |
| --- | --- | --- | --- |
| `identity_provider_configs` | `provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, created_at, updated_at` (9) | `tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, updated_at` (7) | `provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, updated_at, tombstoned_at, active_revision_id` (10) |
| `identity_provider_config_revisions` | — | — | `provider_config_id, revision_id, sealed_secret, configuration` (4) |
| `identity_oidc_login_states` | all 12 columns | `consumed_at, updated_at` (2) | all but `created_at` (11) |
| `identity_github_login_states` | all 11 columns | `consumed_at, updated_at` (2) | all but `created_at` (10) |
| `identity_provider_group_role_mappings` | — | — | `provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, policy_revision_hash, effective_at, expires_at, tombstoned_at` (10) |
| `identity_roles` | — | — | `role_id, tenant_id, status, tombstoned_at` (4) |
| `identity_role_grants` | — | — | `tenant_id, role_id, feature, data_class, status, tombstoned_at, effective_at, expires_at` (8) |
| `identity_role_scope_targets` | — | — | `tenant_id, workspace_id, role_id, scope_id, status, effective_at, expires_at, tombstoned_at` (8) |
| `identity_role_repository_targets` | — | — | `tenant_id, workspace_id, role_id, repo_id, scope_id, status, effective_at, expires_at, tombstoned_at` (9) |
| `tenants` | — | — | `tenant_id, status, tombstoned_at` (3) |
| `workspaces` | — | — | `tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash` (5) |
| `browser_sessions` | all 26 columns of `createBrowserSessionQuery` (26) | the 24 `DO UPDATE` columns (24) | those 24 plus `session_hash` (25) |
| `identity_sign_in_policies` | `tenant_id, sso_admin_verified_at, sso_admin_verified_provider_config_id, updated_at` (4) | `sso_admin_verified_at, sso_admin_verified_provider_config_id` (2) | `tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds, absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash, updated_at` (10) |

Nothing on `governance_audit_events` (the audit pool's role appends),
`identity_external_subjects`, `identity_users`, or the local credential,
MFA, bootstrap, or token tables. `TestFixture_AuthG7bNegativeGrants` pins
exactly those 216 privileges, reads every census SELECT column, and gets
`42501` on every ungranted column (`configuration_hash`, `metadata_handle`,
`credential_handle`, `metadata_url_hash`, `entity_id_hash`,
`identity_role_scope_targets.policy_revision_hash`,
`browser_sessions.created_at`, `password_hash`, `secret_credential_handle`,
`sealed_credential`, `token_hash`), any read of `identity_external_subjects`
or `identity_users`, any write outside the census columns (including
`browser_sessions.session_hash`, non-verification `identity_sign_in_policies`
columns, or `identity_provider_config_revisions`), DELETE, TRUNCATE, and
the audit table.

### Deviations from the ruling's literal lists

One grant-set refinement, found by the fixture, not the ruling: the
configs SELECT set covers every column the upsert touches, not just the
arbiter and predicate. PostgreSQL plans the `ON CONFLICT DO UPDATE`
branch whether or not a row conflicts, so the UPDATE targets need SELECT
as well as the arbiter (`provider_config_id`) and the predicate
(`tombstoned_at`) — proved by adding the UPDATE targets one at a time
until the library's own upsert text passed, and pinned by
`TestFixture_AuthG7bSiblingMinusArbiterIsRefused` (a sibling minus the
arbiter column or the predicate column is refused with `42501`).
`created_at` is never read, so it is not granted. `xmax` is not read, so
it is not granted.

In `eshu-hq/eshu-api#642`, the census and fixture were reconciled with
the live 216-column `eshu_api_authlib_oauth_login` role: removing the
refresh-only over-grants (`identity_external_subjects`, `identity_users`,
and `identity_role_scope_targets.policy_revision_hash`) and pinning the
active revision read, callback session-create (`browser_sessions`
26I/24U/25S + `workspaces.policy_revision_hash`), `identity_role_grants`,
and `identity_sign_in_policies` grants.

## Budget lane

G7 has its own lane (ruling section 7, `api/auth_g7_budget.go`, landed
with G7a): a late 2xx or a late 3xx passes verbatim, because a login
redirect carries the session cookies, while the G4 write lane turns a late
3xx into a 503. `TestAuthG7Late3xxPassesWithCookiesIntact`
(`api/auth_g7_budget_test.go`) is green, so the mountable flip is not
budget-blocked. This leaf makes no seam, budget, route, or l2preflight
change: the G7 seam and budget already serve `lib.g7b`, and the
l2preflight oauth egress row already exists.

## Audit rows

The mounted wiring appends through the G4 decorator
(`authG7bAuditStore`, `auth_g4_audit.go`, reused unchanged) around a
`NewGovernanceAuditStore` over the AUDIT pool: callbacks append on every
outcome, starts append none (`TestAuthG7bAuditAppendSurvivesExpiredRequest`
pins the decorator, the shared counter, and the expired-request shape).
Unmounted, nothing appends; the callbacks' 503s are G1-local and carry no
audit row.

## Idempotency and contention

`TestFixture_AuthG7bStateConsumedOnce` (create, first consume returns the
row, second consume zero rows, expired never consumes, group resolution
returns exactly `r-reader`, status multisets) and
`TestFixture_AuthG7bStateContention` (the ruling's 2x32 race across two
same-DB pools: one winner per provider, zero errors, zero `40P01`) run on
the library's own SQL text against the census role. `TestFixture_AuthG7bStoreDown`
pins the fail-closed store (a dead handle errors promptly).

## Telemetry

The wiring info line carries `auth_g7b_mounted` and
`auth_g7b_egress_guard` (`strict` when mounted with the idpegress login
client, or the unmounted reason) and names `auth-G7b` among the mounted
waves when it mounts. Mounted, the `auth_library_oauth_login` pool gauges
and connect-failure rows register beside the other auth library pools
(`TestAuthG7bBootRegistersPoolStats`); unmounted, no pool telemetry
registers. The request log never carries the callback query (`code`,
`state`), the bearer, cookie, CSRF header, or library answer
(`TestAuthG7bRequestLogNeverCarriesQueryOrSecrets`).

## Upstream asks (record only)

Landed: the login-path injectable HTTP client in `core/auth` `Deps`
threaded to the oidclogin connector (discovery, exchange, JWKS remote key
set) and the githublogin connector, nil failing closed, carried by pinned
`go/coreserve v0.6.0` (`AuthWiringDeps.LoginHTTPClient`). eshu#11862
alone was insufficient (testers only). No upstream ask remains open for
this leaf.

## Evidence

- `api/auth_g7b_wave.go`, `api/auth_g7b_wave_test.go`,
  `api/testdata/route_table_auth_g7b.golden`
- `internal/idpegress/idpegress.go` (`NewLoginClient`),
  `internal/idpegress/idpegress_login_test.go`
- `cmd/eshu-api/auth_g7b_boot.go`, `cmd/eshu-api/auth_g7b_boot_test.go`,
  `cmd/eshu-api/auth_g7b_boot_flip_test.go`
- `cmd/eshu-api/auth_g7b_fixture_test.go`,
  `cmd/eshu-api/auth_g7b_fixture_grants_test.go`,
  `cmd/eshu-api/auth_g7b_fixture_state_test.go`,
  `cmd/eshu-api/auth_g7b_fixture_mounted_test.go`
- `.github/workflows/ci.yml` `auth-g7b-fixtures` job (fail on any skip,
  minimum 6 `TestFixture_AuthG7b*` tests listed)
- `internal/l2preflight` egress-policy row: flag on with
  `ESHU_API_AUTH_OAUTH_LOGIN_DSN` set and no selecting egress
  NetworkPolicy is a FAIL

## Upgrade trap

Pin bump and guard wiring landed together in this series and revert
together, never the pin alone: a v0.6.0 pin without the wiring would hand
the login connectors an unguarded (or nil) client, and the wiring without
the pin does not compile (no `LoginHTTPClient` seam). Operationally, with
the flag on and no oauth_login DSN, an image at or past this change
answers the four routes with the G1 local 503 where they terminate on
core today, and a live IdP environment in that state refuses the boot:
the oauth_login role, its secret, and its DSN must be live before such an
image rolls to a flag-on deployment that promises login. The DSN itself
is not set by this leaf (L2, `eshu-hq/eshu-api#611`).

## L2-gated (not PR-blocking, named verbatim)

`#484` egress policy plus deployed mock IdPs; the positive callback leg
with the real sealed secret (callback-positive parity); owner sign-offs
(sealed-secret read and DEK open on satellite, public-route
provider-config write, egress, pool budget fresh census); login CSRF /
no-PKCE / no shared limiter (parity: upstream asks, eshu-api adds
nothing). All of it is `eshu-hq/eshu-api#611`; this leaf changes no DSN,
env, or iac surface.

## Rollback

Unset `ESHU_API_AUTH_COMPUTE` or the oauth_login DSN, or roll back the
image. The four patterns stay in the G7 set either way: flag on without
the mux they answer the G1 local 503, flag off they keep their legacy
terminated lane. Reverting this series reverts the pin bump and the guard
wiring together (above) and restores the fail-closed unmounted boot. No
migration, no role change; login state rows already written expire on
their own TTL.
