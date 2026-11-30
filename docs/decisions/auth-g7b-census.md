# Auth G7b census — OIDC and GitHub login (4 routes)

**Status** — Living P0 record. This record observes the flag-gated G7b
library lane (`eshu-hq/eshu-api#609`, auth-G7b L1). The code lands dark and
unmounted: it authorizes no enablement and builds no mux. Live enablement
on ops-qa is the separate L2 leaf. Any lane move after this census must
diff against this table and update it in the same change.

**Baseline identity** — branch `drive/609-g7b-l1-oauth-login`, on top of
the behavior-neutral G6/G7 seams (`api/auth_g7_seam.go`,
`api/auth_g6_seam.go`) and the six G6/G7 pool kinds of
`eshu-hq/eshu-api#592`. Pinned library `go/coreserve v0.3.0`, whose
`go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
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
- **Flag ON, G7b mux wired (mountable form, blocked)** — the G7 seam
  sends the four patterns to the oauth_login library mux
  (`buildAuthG7b`, `cmd/eshu-api/auth_g7b_boot.go`) through the G7 lane.
  Nothing relays to core. This form does not land in this leaf.
- **Flag ON, no G7b mux (this leaf)** — the oauth_login DSN, a G2 DSN, an
  enforcement source, or the guarded login egress client absent: the G1
  local 503, never the relay
  (`TestAuthG7bFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G7b routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG7bBootMountsNothingWithoutFullPreconditions`).

## Boot wiring

Flag ON with `ESHU_API_AUTH_OAUTH_LOGIN_DSN`, the two G2 DSNs, an
enforcement source, and no live IdP variable: the shared chain unchanged;
nothing mounts; one WARN. Flag ON with any IdP liveness variable
(`ESHU_AUTH_OIDC_ENABLED`, `ESHU_AUTH_OIDC_CONFIG_FILE`,
`ESHU_AUTH_GITHUB_ENABLED`, `ESHU_AUTH_GITHUB_CONFIG_FILE` — the exact
core `internal/core/auth/env.go` names at the pin) refuses the boot: an
`*_ENABLED` family is refused by core's own nil-DB probe build (names the
flag and the login family), and the G7b gate refuses the rest (names the
flag, the `guarded-login-egress-client` requirement, and the live
variables), never a DSN or secret value
(`TestAuthG7bBootFailsFastWhenIdPConfiguredLive`,
`TestAuthG7bGateRefusesLiveIdP`,
`TestAuthG7bGateRefusesLiveIdPWithoutPools` — the live check runs before
the pools/chain early return, so missing pools cannot bypass it).
`TestAuthG7bBootIdPDisabledValuesAreNotLive`
pins the liveness boundary (explicit false-y values and blank paths are
not live).

## SSRF: probe versus login, and why eshu#11862 is insufficient

G6d's test-connection (#345) is an authenticated tenant-admin probe of one
stored URL. G7b's login start and callback are unauthenticated: anyone can
trigger pod egress to the stored OIDC issuer and GitHub endpoints
repeatedly (oracle plus amplification), so the guard bar is higher, not
lower, than #603's. Upstream `eshu#11862` threads an injectable HTTP
client through the three testers only (`oidclogin.TestConnection`,
`samlauth` metadata fetch, `githublogin` probeAPIRoot) plus write-time URL
validation; the login connectors are out of scope, so the G7b login fetch
stays unguarded even after #11862 lands. The mountable G7b flip needs a
new upstream issue (login-path injectable HTTP client threaded to the
oidclogin connector — `oidc.ClientContext` for discovery, exchange, and
JWKS — and the githublogin connector, nil = login unavailable, never
`DefaultClient`) plus a coreserve release carrying it, plus this repo's
`internal/idpegress` guarded dialer reused from #603 (https-only,
resolve-all, non-global dial, ServerName=hostname, Proxy=nil, redirect cap
5 re-validated), with the pin bump and the guard wiring in the same PR
series. Until then the boot gate above keeps the lane unmounted, and
`TestAuthG7bNoEgressWhileUnmounted` (counting OIDC issuer and GitHub API
root, all four routes, zero hits) trips a seam-layer change that makes
the api-terminated routes fetch. It builds the Server directly without
the boot, so it cannot see a boot edit or a pin bump: the guard against
those is the `lib.g7b != nil` assertions in the boot tests, which fail
on any edit that mounts a fetch-capable mux.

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

## SQL (core `internal/storage/postgres/oidc_login_schema.go`, `github_login_schema.go`)

| Statement | Used by |
| --- | --- |
| upsert `identity_provider_configs` (9 INSERT columns, 7 UPDATE columns, `ON CONFLICT (provider_config_id) DO UPDATE ... WHERE tombstoned_at IS NULL`) | both login starts |
| `INSERT INTO identity_oidc_login_states` (12 columns) / `identity_github_login_states` (11 columns) | login starts |
| `UPDATE ..._login_states SET consumed_at, updated_at WHERE state_hash AND consumed_at IS NULL AND expires_at > now RETURNING ...` | callbacks |
| `resolveOIDCGroupRolesQuery` (mappings JOIN roles, tenants, workspaces) | grant resolution |
| `resolveOIDCActiveRolesQuery`, `resolveOIDCRoleScopeTargetsQuery`, `resolveOIDCRoleRepositoryTargetsQuery`, `externalSubjectActiveQuery` | grant resolution, subject link |

No statement reads `xmax`. The creates carry no `RETURNING`.

## Grants (census-derived, fixture-proven)

Role `eshu_api_authlib_oauth_login`, column level only, no table-level
privilege, no DELETE, member of no role. 122 column privileges: 32 INSERT,
11 UPDATE, 79 SELECT. The single record is `authG7bOAuthLoginGrants`
(`cmd/eshu-api/auth_g7b_fixture_test.go`).

| Table | INSERT | UPDATE | SELECT |
| --- | --- | --- | --- |
| `identity_provider_configs` | `provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, created_at, updated_at` | `tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, updated_at` | `provider_config_id, tenant_id, provider_kind, provider_key_hash, status, issuer_hash, client_id_hash, updated_at, tombstoned_at` |
| `identity_oidc_login_states` | all 12 columns | `consumed_at, updated_at` | all but `created_at` (11) |
| `identity_github_login_states` | all 11 columns | `consumed_at, updated_at` | all but `created_at` (10) |
| `identity_provider_group_role_mappings` | — | — | `provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, policy_revision_hash, effective_at, expires_at, tombstoned_at` |
| `identity_roles` | — | — | `role_id, tenant_id, status, tombstoned_at` |
| `identity_role_scope_targets` | — | — | `tenant_id, workspace_id, role_id, scope_id, policy_revision_hash, status, effective_at, expires_at, tombstoned_at` |
| `identity_role_repository_targets` | — | — | `tenant_id, workspace_id, role_id, repo_id, scope_id, status, effective_at, expires_at, tombstoned_at` |
| `tenants` | — | — | `tenant_id, status, tombstoned_at` |
| `workspaces` | — | — | `tenant_id, workspace_id, status, tombstoned_at` |
| `identity_external_subjects` | — | — | `provider_config_id, external_subject_id_hash, status, disabled_at, tombstoned_at, user_id` |
| `identity_users` | — | — | `user_id, status, disabled_at, tombstoned_at` |

Nothing on `governance_audit_events` (the audit pool's role appends),
`identity_provider_config_revisions` (the callback's sealed-secret open
rides the mountable wiring's DEK read, not a role SELECT),
`browser_sessions`, the local credential, MFA, bootstrap, or token
tables. `TestFixture_AuthG7bNegativeGrants` pins exactly those 122
privileges, reads every census SELECT column, and gets `42501` on every
read of `sealed_secret`, `configuration`, handles, `password_hash`,
`secret_credential_handle`, `sealed_credential`, `token_hash`, any write
outside the census columns, DELETE, TRUNCATE, and the other tables.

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

The provider-config revision reads (`sealed_secret`, `configuration`,
`active_revision_id`) and the callback session create are derived for the
mountable form and named here, not granted: no egress-free leg exercises
them, so the fixture cannot prove them and the census does not claim
them. Granting them is L2-gated on the seam.

## Budget-lane dependency

G7 needs its own lane (ruling section 7, `api/auth_g7_budget.go`, owned by
G7a): a late 2xx or a late 3xx must pass verbatim, because a login
redirect carries the session cookies, while the G4 write lane turns a late
3xx into a 503. Until G7a lands, `serveAuthG7Lane` delegates to the write
lane and no route is in a G7 set, so the lane is unreachable in
production. The G7b leaf does not create or edit the budget lane
(G7a-owned, `drive/606*` untouched). `TestAuthG7Late3xxPassesWithCookiesIntact`
is PR-blocking for the mountable form and is listed here as blocked on
G7a; the unmounted form merges without it only because the lane is
unreachable (`lib.g7b == nil`). The coordinator sequences G7a (with the
budget lane) before any mountable G7b flip.

## Audit rows

The mountable form appends through the G4 decorator
(`authG7bAuditStore`, `auth_g4_audit.go`, reused unchanged) around a
`NewGovernanceAuditStore` over the AUDIT pool: callbacks append on every
outcome, starts append none. Unmounted, nothing appends; the callbacks'
503s are G1-local and carry no audit row. The append-survives-expired
shape is proved for the mountable wiring only after G7a/G7b mount.

## Idempotency and contention

`TestFixture_AuthG7bStateConsumedOnce` (create, first consume returns the
row, second consume zero rows, expired never consumes, group resolution
returns exactly `r-reader`, status multisets) and
`TestFixture_AuthG7bStateContention` (the ruling's 2x32 race across two
same-DB pools: one winner per provider, zero errors, zero `40P01`) run on
the library's own SQL text against the census role. `TestFixture_AuthG7bStoreDown`
pins the fail-closed store (a dead handle errors promptly).

## Telemetry

The wiring info line carries `auth_g7b_mounted` (false until the
mountable form lands) and names `auth-G7b` among the mounted waves only
when it mounts. No pool telemetry registers while unmounted: the
`auth_library_oauth_login` connect-failure rows appear with the mountable
form. The request log never carries the callback query (`code`, `state`),
the bearer, cookie, CSRF header, or library answer
(`TestAuthG7bRequestLogNeverCarriesQueryOrSecrets`).

## Upstream asks (record only)

New upstream issue (coordinator files, modeled on eshu#11862): a
login-path injectable HTTP client in `core/auth` `Deps` threaded to the
oidclogin connector (discovery, exchange, JWKS remote key set) and the
githublogin connector, with nil failing closed; plus core tests covering
nil refusal and hit counts. A coreserve release carrying it. eshu#11862
alone is insufficient (testers only).

## Evidence

- `api/auth_g7b_wave.go`, `api/auth_g7b_wave_test.go`,
  `api/testdata/route_table_auth_g7b.golden`
- `cmd/eshu-api/auth_g7b_boot.go`, `cmd/eshu-api/auth_g7b_boot_test.go`
- `cmd/eshu-api/auth_g7b_fixture_test.go`,
  `cmd/eshu-api/auth_g7b_fixture_grants_test.go`,
  `cmd/eshu-api/auth_g7b_fixture_state_test.go`
- `.github/workflows/ci.yml` `auth-g7b-fixtures` job (fail on any skip,
  minimum 5 `TestFixture_AuthG7b*` tests listed)
- `internal/l2preflight` egress-policy row: flag on with
  `ESHU_API_AUTH_OAUTH_LOGIN_DSN` set and no selecting egress
  NetworkPolicy is a FAIL

## Upgrade trap

A coreserve pin bump that adds the login-path injectable client does not
by itself mount G7b: `buildAuthG7b` still returns nil until the guard
precondition is wired in the same PR series (a fetch-capable mount fails
the `lib.g7b != nil` boot assertions; the no-egress tripwire guards only
the api seam layer). Pin bump and guard wiring land together and revert
together, never the pin alone.

## L2-gated (not PR-blocking, named verbatim)

The mountable mux and its build (`buildAuthLibraryMux` over the
oauth_login pool, G4-decorated audit-pool store); the real-library egress
differential against mock OIDC/GitHub IdPs; `#484` egress policy plus
deployed mock IdPs; the positive login/callback leg with the real sealed
secret; owner sign-offs (sealed-secret read and DEK open on satellite,
public-route provider-config write, egress, pool budget fresh census);
login CSRF / no-PKCE / no shared limiter (parity: upstream asks, eshu-api
adds nothing); the revision-read and session-create grant extensions
above; `TestAuthG7Late3xxPassesWithCookiesIntact` (blocked on G7a).

## Rollback

Revert the leaf: the four patterns leave the G7 set, the seam returns the
legacy terminated lane, the boot stops logging. No migration, no role,
no state.
