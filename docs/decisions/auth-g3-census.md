# Auth G3 census — admin reads (9 operations)

**Status** — Living P0 record. This record observes the flag-gated G3
library lane (`eshu-hq/eshu-api#557`, auth-G3 L1). Live on ops-qa since
roll 1 and LIVE-PROVEN 2026-12-01 under the #558 proof-only close (full
9-route parity matrix, zero-core with positive control, grants
exact-set). Proof record: #558 issuecomment-7311331177 (315/316 legs; the one FAIL is a harness predicate counting the native series, refuted by no via=relay series and core_latency 0; satellite sha256:498a15d9 at pin 2172137; owner-ratified 2026-12-01 after WS0 adversarial recount). Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/557-g3-l1-admin-read-mux`, base
`origin/main 8cf1b81` ("Merge pull request #559", the `admin_read` pool
of `eshu-hq/eshu-api#556`). Pinned library `go/coreserve v0.3.0` (bumped from v0.2.0 by
`eshu-hq/eshu-api#562` while this leaf was in review), whose `go.mod` pins
the core module `github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`.
Every `core:` reference below is a path inside that pinned module. The
reads' SQL was re-diffed across the bump (core `78c0eae629d2` to
`f0b5ae9a3661`): `identity_admin_reads.go`, `identity_admin_reads_providers.go`,
`identity_sign_in_policy.go`, `governance/audit/{store,helpers,reader}.go`,
`identity_provider_config_reads.go` and `internal/query/admin/identity/reads.go`
are byte-identical, and `internal/core/auth/wiring.go` changed only in a
comment about the DEK keyring fallback, so the iac census
(`scripts/auth_g3_admin_read_census.py`) is unchanged.

**Ruling** — the auth-waves arbiter ruling (G3..G7) and its sealed-column
addendum: one mux per privilege class with no fork (the chain on the
session and audit pools, the handlers on the class pool); G3 serves nine
reads, not twelve; the three provider-config reads select `sealed_secret`,
moved to G6c (docs/decisions/auth-g6c-census.md): flag off they relay as
before, flag on they take the G6c lane (the G1 local 503 while it is
unmounted) and never reach G3; the admin_read DSN unset answers the G1
local 503, never the relay; no post-processing of library bytes
(ADR-0002 N1).

## Census scope

| # | Operation | Library handler | Legacy lane (flag off) |
| --- | --- | --- | --- |
| #172 | `GET /api/v0/auth/admin/api-tokens` | `AdminIdentityReads` | D3 wave gate (`api/d3_wave.go`) |
| #173 | `GET /api/v0/auth/admin/audit/events` | `AdminIdentityReads.Audit` | D3 wave gate |
| #174 | `GET /api/v0/auth/admin/audit/summary` | `AdminIdentityReads.Audit` | D3 wave gate |
| #175 | `GET /api/v0/auth/admin/idp-group-mappings` | `AdminIdentityReads` | D3 wave gate |
| #176 | `GET /api/v0/auth/admin/idp-providers` | `AdminIdentityReads` | D3 wave gate |
| #180 | `GET /api/v0/auth/admin/role-assignments` | `AdminIdentityReads` | D3 wave gate |
| #181 | `GET /api/v0/auth/admin/roles` | `AdminIdentityReads` | D3 wave gate |
| #182 | `GET /api/v0/auth/admin/sign-in-policy` | `SignInPolicyReads` | admin sign-in-policy family gate (`api/signinpolicy_admin_terminate.go`) |
| #187 | `GET /api/v0/auth/local/invitations` | `AdminIdentityReads` | D3 wave gate |

The library mounts the eight identity reads in
`core: internal/query/admin/identity/reads.go:61-68`. Each pattern also
carries its trailing-slash twin, a subtree pattern. The wave golden
`api/testdata/route_table_auth_g3.golden` pins all 27 probes; the shared
`api/testdata/route_table.golden` is byte-identical.

**Moved to G6 (G6c, `docs/decisions/auth-g6c-census.md`):** #177
`GET /api/v0/auth/admin/provider-configs`, #178
`.../provider-configs/{provider_config_id}`, #179
`.../provider-configs/{provider_config_id}/revisions`. Their SQL reads
`identity_provider_config_revisions.sealed_secret`, which the admin_read
role never holds. Their LeafB rows (`api/leafb_wave.go:84-86`) are
untouched, and G3 never serves them: flag off they relay as before, and
since `eshu-hq/eshu-api#600` flag on they take the G6c lane, answering
the G1 local 503 while it is unmounted
(`TestAuthG3ProviderConfigReadsStayRelayed`, and the provider-config leg
of `TestFixture_AuthG3Differential`).

## The lanes (definitions)

- **Flag OFF (default)** — the legacy lane, unchanged. `authG3Seam`
  (`api/auth_g3_wave.go:94`) hands the gated chain back untouched for
  every route but the nine.
- **Flag ON, G3 mux wired** — `serveAuthG3Routed`
  (`api/auth_g3_wave.go:107`) skips the legacy gate, and the admin_read
  library mux (`cmd/eshu-api/auth_g3_boot.go:52`) judges every credential
  class and answers through the shared lane `serveAuthLibraryLocal`
  (`api/auth_library_lane.go:23`): a status-only observer, no capture, no
  re-encoding, no header rewrite, under the G2 request budget. Nothing
  relays to core.
- **Flag ON, no G3 mux** — the admin_read DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503 (`backend_unavailable`,
  `eshu-api: auth compute store is not configured`, no `Retry-After`).
  Never the relay. A nil-database library is never served.

The seam sits at the two registration sites, not in the frozen tables:
`api/router.go:136` (the d3 loop) and
`api/signinpolicy_admin_terminate.go:58` (the admin sign-in-policy
registrar). `api/d3_wave.go` and `api/leafb_wave.go` are data tables
pinned by `TestD3WaveFrozen` and `TestLeafBWaveFrozen`; they are not
edited.

## Boot wiring

Flag ON with `ESHU_API_AUTH_ADMIN_READ_DSN`, `ESHU_API_AUTH_SESSION_DSN`,
`ESHU_API_AUTH_AUDIT_DSN`, and an enforcement source
(`cmd/eshu-api/auth_g3_boot.go`, `cmd/eshu-api/auth_mux_build.go`):

1. The G2 step builds the shared auth chain once
   (`buildAuthLibraryChain`): `BuildScopedTokenAuth` and
   `NewBrowserSessionResolver` over the session pool, and the counted
   governance audit appender over the audit pool. G3 reuses it, so both
   muxes judge credentials the same way. The session role is not widened.
2. `NewGovernanceAuditStore` over the **admin_read** pool.
3. `BuildAuthWiring` over the admin_read pool with that store as
   `GovernanceAudit` (`buildAuthLibraryMux`).
4. One `NewCoreServeMux` with DB, Graph, and Getenv nil, the shared key,
   the shared chain, the counted appender, `GovernanceStatusConfigFromEnv`,
   and the G3 wiring.
5. `RegisterDBStats` and the connect-failure rows for
   `auth_library_admin_read`, beside the two G2 pools
   (`registerAuthPoolTelemetry`; one connect observer covers all three).

Any precondition absent mounts nothing and logs one WARN,
`auth-G3 routes are not mounted: ...`, with `flag` and `absent` (the
admin_read DSN, the G2 DSNs, then `ESHU_API_KEY` when no enforcement
source is set; never a value). No error or log carries a DSN, user,
password, or host (`TestAuthG3BootWithoutAdminReadPoolMountsNothing`).

### The audit summary pool trap

The shared-operator summary (#174) does not read the admin read store:
`SummarizeAuditEvents` prefers the wiring's `GovernanceAudit` summary
reader (`core: internal/core/auth/adapters_identity_admin.go:237-244`,
wired at `core: internal/core/auth/wiring.go:152-156`), which runs
`governanceAuditSummarySQL`
(`core: internal/storage/postgres/governance/audit/store.go:96`). G2's
wiring passes the audit-pool store, whose role holds only `INSERT` and
`SELECT (event_id)`: on that pool the shared-key summary answers 500
(`permission denied for table governance_audit_events`). G3 therefore
passes a store over the admin_read pool. The tenant-admin summary uses
`SummaryForTenant` on the wiring database, the admin_read pool too.
`TestFixture_AuthG3AuditSummaryUnderRealRoles` proves both legs 200 equal
to the reference, and builds the G2-shaped mux as a control that is
refused.

## Credential classes (all nine rows)

All nine routes are `scopedRouteIdentityBound`
(`core: internal/query/auth_scoped_routes_completeness.go:93-106`). The
fixture observed these answers on both the dest and the owner-backed
reference (`TestFixture_AuthG3Differential`, every class on every
spelling, equal status, headers, body, and audit rows):

| Credential | identity reads (#172 #175 #176 #180 #181 #187), sign-in-policy (#182) | audit events (#173), summary (#174) |
| --- | --- | --- |
| none, expired cookie, junk cookie, expired scoped token, unknown Bearer | 401 | 401 |
| shared key (with or without `?tenant_id=`) | 403 `admin tenant scope is required` | 200 (global view) |
| tenant-admin cookie (all-scope session) | 200, own tenant only | 200, own tenant only |
| non-admin cookie (narrow grant, catalog enforced) | 403 `permission_denied` | 403 `permission_denied` |
| valid scoped token (personal, no admin feature) | 403 `permission_denied` | 403 `permission_denied` |
| cross-tenant admin cookie, with or without `?tenant_id=` of the other tenant | 200, its own tenant only | 200, its own tenant only |

- **401** — `{"correlation_id","error_code":"unauthenticated",...}` with
  `WWW-Authenticate: Bearer` (or the envelope form with
  `Accept: application/eshu.envelope+json`); it appends one
  `read_authorization|anonymous|admin|denied|authentication_required` row
  through the audit pool.
- **Twins** — an admin cookie or the shared key gets the library mux
  `404 page not found`; a narrow cookie or scoped token gets the
  route-policy 403.
- **Cross-tenant** — `TestFixture_AuthG3CrossTenantNonDisclosure`: a
  tenant admin never sees another tenant's row on any of the nine reads,
  and naming the other tenant in the query changes nothing.
- **Store down** (every dest pool and the reference on `127.0.0.1:1`,
  `TestFixture_AuthG3StoreDown`) — equal answers on both sides, never 200
  for a credential, no core fallback. With only the admin_read pool down,
  the chain still resolves and the tenant-admin cookie gets the library's
  own store-failure 5xx; the logged error names the pool and a closed
  reason (`authwrite: admin_read pool connect failed (reason=refused)`),
  never a host or role.

## Grants (census-derived, fixture-proven)

The single source is the iac census
`scripts/auth_g3_admin_read_census.py` (`eshu-hq/eshu-api#555`, L0a): the
columns every statement the pinned library runs for the nine reads
references. The fixture ports it column for column as
`authG3AdminReadGrants` (`cmd/eshu-api/auth_g3_fixture_db_test.go`):

| Table | SELECT columns |
| --- | --- |
| `identity_invitations` | `invite_id, role_id, status, expires_at, accepted_at, revoked_at, created_at, updated_at, tenant_id, workspace_id, tombstoned_at` |
| `identity_membership_roles` | `user_id, role_id, assignment_source, status, effective_at, expires_at, tenant_id, workspace_id, tombstoned_at` |
| `identity_roles` | `role_id, status, built_in, tenant_id, tombstoned_at` |
| `identity_role_grants` | `role_id, grant_id, action, feature, data_class, scope_class, status, tenant_id, tombstoned_at` |
| `identity_provider_configs` | `provider_config_id, provider_kind, status, tenant_id, tombstoned_at` |
| `identity_provider_group_role_mappings` | `provider_config_id, tenant_id, workspace_id, role_id, external_group_hash, status, effective_at, expires_at, tombstoned_at` |
| `identity_token_metadata` | `token_id, token_class, user_id, service_principal_id, status, display_label, issued_at, expires_at, revoked_at, tenant_id, workspace_id` |
| `identity_sign_in_policies` | `require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds, absolute_timeout_seconds, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash, updated_at, tenant_id` |
| `governance_audit_events` | `event_type, actor_class, actor_id_hash, service_principal_id, scope_class, scope_id_hash, decision, reason_code, correlation_id, policy_revision_hash, occurred_at, tenant_id, workspace_id, event_id` |

`external_group_hash` is an IdP group identifier hash, not a credential:
the read folds it into the opaque `mapping_ref` and never returns it. The
differential runs the dest on this role and requires answers identical to
the owner-backed reference, so the set is sufficient.
`TestFixture_AuthG3NegativeGrants` proves it is not wider: every census
column is readable, and the role is refused (`42501`) every census
`SECRET_COLUMNS` entry (`sealed_secret`, `credential_handle`,
`provider_key_hash`, `token_hash`, the invitation hashes, the local and
MFA credential columns, the bootstrap `sealed_credential` and `key_id`,
the browser-session hashes), a non-census column of a census table, a
non-census table, every write (`INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`),
and it is a member of no role. The audit role stays `INSERT` plus
`SELECT (event_id)`; the session role stays the G2 set.

## Telemetry

- Dispatch: `local_ok` for any library answer except a 503, `local_503`
  (or `local_retryable_503` with `Retry-After`) for a library 503 and the
  unconfigured lane, never a core outcome
  (`TestAuthG3FlagOnFilesLocalOutcomes`). Families are the existing ones
  for these paths.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_admin_read"}`
  and its nine `eshu_api_db_pool_connect_failures_total` rows
  (`TestAuthG3BootRegistersPoolStats`,
  `TestAuthG3ConnectFailuresCountAdminRead`). Denial audit rows count on
  the shared `eshu_api_auth_audit_events_total`. See `docs/telemetry.md`.
- Flag-off `/metrics` is the base golden byte for byte
  (`api/testdata/metrics_flag_off.golden` unchanged).

## Disclosed divergences

- **Request budget** — the G3 lane runs under the same
  `api.AuthG2RequestBudget` (4s) and the same post-expiry 503 as G2
  (`TestAuthG3BudgetExpiryAnswersLaneRetryable503`); the recorded N1
  deviation of `docs/decisions/auth-g2-census.md` applies unchanged.
- **Telemetry** — OFF `core_ok` vs ON `local_ok`; ON adds no core latency.
- **Pool budget** — the admin_read pool is the #556 budget: 2 connections
  per replica at the default, 8 auth library connections per replica in
  all (session 4, audit 2, admin read 2) within the 33-per-replica share.
- **Credential-less traffic writes audit rows** — as on G2: flag on,
  every credential-less or denied request on these routes appends one
  audit row through the 2-connection audit pool.
- **OIDC bearer** — dark, as on G2 (the boot refuses
  `ESHU_AUTH_RESOURCE_URI` with both G2 DSNs set).

## Closure golden

Unchanged by this leaf: `scripts/coreserve-v0.3.0-closure.txt` (496 lines) and
`scripts/check-parity.sh` pass. No new import; `go.mod` and `go.sum` are
untouched.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g3_wave_test.go` (`TestAuthG3*`), `TestRouteTableGolden`, `TestAuthWaveRouteTableGoldens/g3` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g3_boot_test.go` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g3_fixture_test.go` (`TestFixture_AuthG3Differential`, `StoreDown`), `auth_g3_fixture_grants_test.go` (`NegativeGrants`, `CrossTenantNonDisclosure`, `AuditSummaryUnderRealRoles`) | the `auth-g3-fixtures` job, the pinned PostgreSQL 18.7 under `-race`, fails on any skip |

The fixture builds on the G2 fixture (the same pinned core migrations,
applied verbatim from the module cache) and adds the admin_read role.
The role name is the census name with a per-run suffix, as the G2 roles
are suffixed, so reruns on one cluster never collide.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no admin_read DSN, an image at or past
this change turns the nine routes that relay to core today into permanent
local 503s (and logs the boot WARN). The admin_read role, secret, and DSN
(L0a) must be live on ops-qa before an image at or past this merge rolls
there, and the image bump sets the DSN in the same iac change. Extend
`cmd/eshu-api-l2-preflight` for the wave.

## L2 checklist (enablement leaf)

- The admin_read DSN and both G2 DSNs set in the same change that rolls
  an image at or past this commit with the flag on (Upgrade trap).
- The iac census grants applied and diffed against `authG3AdminReadGrants`.
- **Audit summary gate:** the shared-operator summary aggregates the
  whole `governance_audit_events` table. Before enabling #174, record
  `SELECT reltuples::bigint FROM pg_class WHERE oid =
  'public.governance_audit_events'::regclass;` and require at most
  500,000 estimated rows (the L0a runbook measured about 1.4 s at
  1,018,000 rows, against the 5s role timeout and the 4s request budget).
  Above that, do not enable the summary until core bounds the query.
- Capacity: denial audit rows on nine more routes through the same
  2-connection audit pool; watch
  `eshu_api_auth_audit_events_total{result="error"}`.

## Rollback

Unsetting the admin_read DSN does not restore service: with the flag on,
the nine routes then answer the local 503. The only rollback to a working
lane is unsetting `ESHU_API_AUTH_COMPUTE`, which also reverts G1 and G2.
Flag off returns the legacy lanes byte for byte. No data migration is
involved: the lane writes only denial audit rows, as core does.
