# Auth G5b census — operator and first-run routes (11 operations)

**Status** — Living P0 record. This record observes the flag-gated G5b
library lane (`eshu-hq/eshu-api#582`, auth-G5b L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/582-g5b-l1-identity-write-mux`, base
`origin/main 238233c` ("Merge pull request #586", the `identity_login` and
`identity_write` pool kinds of `eshu-hq/eshu-api#579`, on top of the
behavior-neutral G5 seam of `eshu-hq/eshu-api#580`). Pinned library
`go/coreserve v0.3.0`, whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the auth-G5 arbiter ruling (on top of the G3..G7 wave ruling
and the G4 ruling): two pools split by SQL privilege, G5a (five login
routes, `identity_login`) and G5b (these routes, `identity_write`: ten at
the wave's cut, eleven since coreserve v0.9.22 added setup step 4);
#356 moves to G5b; one mux per privilege class with no fork (the chain on
the session and audit pools, the handlers on the identity_write pool);
the G4 audit decorator over the AUDIT pool, unchanged; the G4 write lane
(`serveAuthLibraryWrite`), unchanged, with the 4s budget not raised; the
DSN unset answers the G1 local 503 and never the relay; no rate limiter
and no serialization in eshu-api.

## Census scope

| # | Operation | Library handler (core) | Store (core) | Loop (`api/router_auth.go`) |
| --- | --- | --- | --- | --- |
| #352 | `POST /api/v0/auth/local/bootstrap` | `internal/query/local/handler.go:51,65` `handleBootstrap` (shared operator) | `internal/storage/postgres/identity_local.go:23` | d8 gated |
| #353 | `POST /api/v0/auth/local/break-glass` | `handler.go:59`, `helpers.go:23` `handleEnableBreakGlass` (shared operator) | `identity_local_lifecycle.go:154` | d8 gated |
| #355 | `POST /api/v0/auth/local/invitations` | `handler.go:53,187` `handleCreateInvitation` (all-scope) | `identity_local.go:64` | d8 gated (slash twin is a `d8SlashSkip` entry) |
| #356 | `POST /api/v0/auth/local/invitations/accept` | `handler.go:54,252` `handleAcceptInvitation` (public) | `identity_local.go:97` | d8 public, exact path only |
| #364 | `POST /api/v0/auth/local/users/{user_id}/password` | `handler.go:55,287` `handleResetPassword` (all-scope) | `identity_local_lifecycle.go:14` | d8 gated |
| #363 | `POST /api/v0/auth/local/users/{user_id}/mfa-reset` | `handler.go:57,388` `handleResetMFA` (all-scope) | `identity_local_lifecycle.go:64` | d8 gated |
| #362 | `POST /api/v0/auth/local/users/{user_id}/disable` | `handler.go:58,422` `handleDisableUser` (all-scope) | `identity_local_lifecycle.go:113` | d8 gated |
| #367 | `POST /api/v0/auth/setup/claim` | `internal/query/setup_handler.go:72,92` `handleClaim` (public) | `internal/core/auth/adapters_setup.go:74-105` | setup |
| #366 | `POST /api/v0/auth/setup/admin` | `setup_handler.go:73,119` `handleCreateAdmin` (public) | `adapters_setup.go`, `identity_setup_completion.go` | setup |
| #368 | `POST /api/v0/auth/setup/mfa` | `setup_handler.go:74`, `setup_mfa_handler.go:48` `handleCompleteMFA` (public) | `identity_setup_completion.go:47` | setup |

The wave golden `api/testdata/route_table_auth_g5b.golden` pins 30
probes; the shared `api/testdata/route_table.golden` is byte-identical.
The seam's own list is `api.AuthG5bRoutes()`; the boot WARN names the
routes from it. No pattern is in two waves (`TestAuthG5NoRouteInTwoWaves`).

## The lanes

- **Flag OFF (default)** — every spelling keeps its legacy lane byte for
  byte (`TestAuthG5bFlagOffKeepsLegacyLanes`).
- **Flag ON, G5b mux wired** — the G5 seam (`api/auth_g5_seam.go`) sends
  the eleven patterns to the identity_write library mux (`buildAuthG5b`,
  `cmd/eshu-api/auth_g5b_boot.go`) through `serveAuthLibraryWrite`
  (`api/auth_g4_budget.go`, unchanged). The lane never reads the request
  body; the library's bytes are served verbatim (N1,
  `TestAuthG5bFlagOnServesLibraryVerbatim`). Nothing relays to core.
- **Flag ON, no G5b mux** — the identity_write DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503, never the relay
  (`TestAuthG5bFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G5b routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG5bBootWithoutPoolMountsNothing`).

## The write budget

All eleven are writes on the G4 write lane: a library `2xx` first written
after the 4s deadline passes verbatim (`failure=late_commit`); anything
else late is the outcome-unknown `503` with no `Retry-After`. A late 201
invitation with its code and a late setup/mfa 200 with its recovery codes
and session pass intact (`TestAuthG5bLate2xxPassesWithSecretsIntact`).
Recorded hazards after expiry (ruling section 8): setup can seal with
codes never shown.

**Measured bcrypt cost against the budget.** Every route that hashes a
password (bootstrap, accept, admin reset, setup/admin) runs bcrypt at the
library's cost 10 before taking any lock. `TestFixture_AuthG5bContention`
on 4 CPUs (taskset), PostgreSQL 18.7:

| Leg (2 replicas, 64 requests) | Without `-race` | Under `-race` |
| --- | --- | --- |
| bootstrap | 943ms, 201x1 400x63 (reference equal) | 10.12s, 503x64 (reference 201x1 400x63) |
| accept | 898ms, 201x1 400x63 | 10.08s, 503x64 |
| admin reset x reset | 943ms, 204x64 | 10.09s, 503x64 |
| setup/admin x setup/admin | 924ms, 200x64 | 7.43s, 503x64 |

The race detector slows bcrypt about 11x, so under `-race` every request
of a 64-way bcrypt burst passes the 4s budget. The budget is not raised
and no assertion is weakened: under `-race` (`g5bRaceBuild`) those four
legs run 2 x 4; without `-race` they run the ruling's 2 x 32. The
non-bcrypt legs run 2 x 32 in both builds. Operational note for L2: 64
concurrent password routes take about 0.9s of wall time on 4 CPUs
(~55ms CPU each), so on a 1-CPU pod about 70 concurrent hashing requests
reach the 4s budget.

## Boot wiring

Flag ON with `ESHU_API_AUTH_IDENTITY_WRITE_DSN`, the two G2 DSNs, and an
enforcement source (`buildAuthG5b`, after the G2 step builds the chain):

1. The shared auth chain from the G2 step, unchanged: cookie resolve, the
   CSRF check and scoped tokens over the session pool.
2. `NewGovernanceAuditStore` over the **audit** pool, wrapped in the G4
   decorator `authG4AuditStore` (`cmd/eshu-api/auth_g4_audit.go`,
   unchanged): `Append` on `context.WithoutCancel` bounded by 500ms,
   counted on `eshu_api_auth_audit_events_total`
   (`TestAuthG5bAuditAppendSurvivesExpiredRequest`).
3. `BuildAuthWiring` over the identity_write pool with that decorator as
   `GovernanceAudit` (`buildAuthLibraryMux`, `authMuxClass{wave:
   "auth-G5b"}`). The wiring reads `ESHU_AUTH_SECRET_ENC_KEY` the way
   every wave does; the setup steps open the sealed envelope with it.
4. `RegisterDBStats` and the connect-failure rows for
   `auth_library_identity_write`.

Mutation proofs (scratch copies, not committed): with the wiring's audit
store built over the identity_write pool instead of the audit pool, or
with the wiring DB swapped to the session pool, the differential and the
setup wizard fixture fail on the real roles (see Evidence).

## Audit rows

Per ruling section 7, through the wiring's `GovernanceAudit` with the raw
request context and the error dropped: #352, #353, #367, #366, #368 on
every outcome; #364, #363, #362 on success and catalog denial only; #355
on denial only (`local_invitation_denied_by_policy` among them); #356
never. The differential compares the appended rows on both sides.

## Idempotency and contention

eshu-api adds no mutex, singleflight, advisory lock, queue, dedup cache,
pool of 1, or retry; the identity_write pool runs at its default of 2.
`TestFixture_AuthG5bContention` (two dest replicas, separate pools, one
database; the reference on its own database):

| Scenario | Observed (dest and reference) |
| --- | --- |
| bootstrap | one 201, the rest 400, one user |
| accept one invitation | one 201, the rest 400, one user |
| invitation create, break-glass enable | 64 x 201, 64 rows each (no dedup is the contract) |
| mfa-reset one user | 64 x 204, one active factor |
| disable one user | 64 x 204 |
| admin reset x reset, setup/admin x setup/admin | all 204 / all 200; multisets equal; at least one active credential |
| setup/mfa | one 200; the losers 401, 409 or 410 (timing split, not compared) |

No answer is a 5xx and the dest records no deadlock.

## Grants (census-derived, fixture-proven)

The single source is the deploy repo census script
`auth_g5b_identity_write_census.py` (`eshu-hq/eshu-api#578`, G5 L0a). The
fixture ports it column for column as `authG5bIdentityWriteGrants`
(`cmd/eshu-api/auth_g5b_fixture_grants_census_test.go`): 332 column
privileges in 40 GRANT statements (140 INSERT, 84 UPDATE, 108 SELECT)
and one table-level `DELETE` on `identity_local_auth_attempts`. A
one-off diff of the Go constant against the script's JSON output matched
exactly.

| Privilege | Tables (columns: see the constant) |
| --- | --- |
| INSERT | `browser_sessions` (26), `identity_break_glass_windows` (14), `identity_invitations` (16), `identity_local_credentials` (11), `identity_membership_roles` (12), `identity_mfa_factors` (10), `identity_mfa_recovery_codes` (7), `identity_roles` (9), `identity_tenant_memberships` (12), `identity_users` (8), `tenants` (7), `workspaces` (8) |
| UPDATE | the 24 session upsert SET columns; `identity_bootstrap_credentials (sealed_credential, consumed_at)`; the break-glass, invitation, role, membership and membership-role upsert SET lists; `status, revoked_at` on credentials, factors and recovery codes; `identity_users (status, disabled_at, updated_at)`; the tenant and workspace upsert SET lists |
| SELECT | `browser_sessions` (25), `identity_bootstrap_credentials (tenant_id, workspace_id, subject_id_hash, consumed_at, sealed_credential, key_id)`, `identity_sign_in_policies` (the G4 ten), `identity_local_credentials`, `identity_mfa_factors`, `identity_mfa_recovery_codes` (`user_id, status, revoked_at` only), `identity_local_auth_attempts (user_id)`, and the conflict-target and EXCLUDED columns below |
| DELETE (table) | `identity_local_auth_attempts` only (`clearLocalIdentityFailedAttemptsQuery`, `identity_local_sql.go:284`) |

**Amended at coreserve v0.9.24 (migration 533, core #12822/#13048) — no
grant delta.** Migration 533 adds the STORED generated `envelope_present`
column and moves only the consume and reopen predicates onto it. Neither
statement runs on this role: consume runs on the G5a identity_login pool
(first-login rotation), and reopen is the env-gated operator CLI, which
eshu-api never exposes (`TestAuthG5bNeverExposesReopenSetup`). The setup
lane still unseals the first-run envelope through
`selectBootstrapCredentialQuery` (`SELECT sealed_credential, key_id ...
AND sealed_credential <> ''`, unchanged upstream), so identity_write
keeps `SELECT (sealed_credential, key_id)` and gains nothing:
`envelope_present` is not granted here. The G5a census records the login
role's swap and its 42501 negative control.

The statements, all `core: internal/storage/postgres/`:
`identity_local_sql.go` `localIdentityBootstrapLockQuery` :6,
`countExistingLocalIdentityUsersQuery` :10, `insertLocalIdentityUserQuery`
:19, `insertLocalIdentityCredentialQuery` :33,
`insertLocalIdentityMFAFactorQuery` :49,
`insertLocalIdentityRecoveryCodeQuery` :64, `upsertLocalIdentityRoleQuery`
:76, `insertLocalIdentityMembershipQuery` :96,
`insertLocalIdentityMembershipRoleQuery` :121,
`createLocalIdentityInvitationQuery` :145,
`selectLocalIdentityInvitationForAcceptQuery` :177,
`markLocalIdentityInvitationAcceptedQuery` :189,
`clearLocalIdentityFailedAttemptsQuery` :284,
`revokeLocalIdentityCredentialsQuery` :333,
`revokeLocalIdentityRecoveryCodesQuery` :342,
`revokeLocalIdentityMFAFactorsQuery` :351, `disableLocalIdentityUserQuery`
:360, `revokeLocalIdentityBrowserSessionsQuery` :369,
`enableLocalIdentityBreakGlassQuery` :381;
`identity_local_mfa_reset_lock.go:25` (advisory lock, no grant);
`identity_sign_in_policy_sql.go` `selectSignInPolicyQuery` :8,
`selectSignInPolicyRequireMFAQuery` :89;
`identity_bootstrap_credential_sql.go` `bootstrapCredentialLockQuery` :18,
`selectBootstrapCredentialQuery` :43, `consumeBootstrapCredentialQuery`
:55, `selectBootstrapCredentialSubjectQuery` :68,
`selectBootstrapCredentialConsumedStateQuery` :82,
`selectBootstrapCredentialOwnerUserIDQuery` :94;
`tenant/workspace_grants_schema.go` `UpsertTenantRecordQuery` :98,
`UpsertWorkspaceRecordQuery` :118; `browser_sessions_schema.go`
`createBrowserSessionQuery` :70.

`TestFixture_AuthG5bNegativeGrants` proves the set exact: exactly 332
column privileges (`pg_attribute.attacl`), exactly one table-level
privilege (`identity_local_auth_attempts:DELETE`), every census SELECT
readable, that DELETE allowed, and `42501` for: SELECT of
`password_hash`, `password_parameters_hash`, `secret_credential_handle`,
`public_key_hash`, `recovery_code_hash`; anything on
`identity_token_metadata`, the provider-config tables and
`governance_audit_events`; any write on `identity_role_grants` and
`identity_sign_in_policies`; DELETE or TRUNCATE anywhere else; columns
outside the census. The role is a member of no role.
`TestFixture_AuthG5bIdentityWriteCannotReadPasswordHash` runs a real
reset through the dest, then shows the owner sees the bcrypt hash and the
role is refused every read of it.

### Deviations from the ruling's literal lists

PostgreSQL checks SELECT on every target column an `ON CONFLICT DO
UPDATE` reads, `EXCLUDED` references included. The census therefore
grants SELECT beyond ruling section 2; the fixture denies each upsert
without them, and the deploy repo census records the same list
(`RULING_DEVIATIONS`):

- `tenants`: `status, display_handle_hash, policy_revision_hash,
  updated_at, tombstoned_at` (`workspace_grants_schema.go:109-113`).
- `workspaces`: adds `display_handle_hash, updated_at` (`:130-134`).
- `identity_roles`: adds `policy_revision_hash, updated_at`
  (`identity_local_sql.go:91-92`).
- `identity_tenant_memberships`: adds `membership_source,
  policy_revision_hash, effective_at, updated_at` (`:113-118`).
- `identity_membership_roles`: adds `assignment_source,
  policy_revision_hash, effective_at, updated_at` (`:137-142`).
- `identity_invitations`: adds `invitee_handle_hash,
  inviter_subject_id_hash, updated_at` (`:165-174`).
- `identity_break_glass_windows`: adds `break_glass_code_hash, status,
  reason_code, policy_revision_hash, enabled_at, expires_at, updated_at`
  (`:399-407`). The role can read the unsalted break-glass code hash,
  never the code.

The fixture found no further missing or extra column, so the census
stands.

**Sign-in policy fail-open.** The invitation-create gate fails OPEN on a
policy read error (`core: internal/query/local/sign_in_policy_gate.go:93`,
"failing open"), so a missing `identity_sign_in_policies` SELECT would
silently allow local user creation a tenant forbids. The fixture seeds
`t-g5b-policy` (local user creation forbidden, MFA required) and the
differential pins create 403, accept without MFA 400, accept with codes
201 on both sides; with the policy grant dropped the differential fails
(Evidence).

### Shared test files outside the owned list

`cmd/eshu-api/auth_g2_boot_test.go` (`warnLines` skips the G5b WARN, as
the G4 L1 did for its own) and `cmd/eshu-api/auth_g5_boot_test.go`
(`TestAuthG5BootStubsMountNothing`) are edited here. The G5a L1 edits the
same lines. The stub test now bans only a mounted G5 wave, so it holds
whichever wave lands first; the second wave to merge resolves the
`warnLines` hunk and may delete the stub test once both stubs are gone.

### Amended at coreserve v0.9.22 (core #12776 setup seal, #12774 catalog)

The pin adds one route and widens the role. Each new privilege was
probed on PostgreSQL 18 with core migrations through 500b: the pinned
statement runs as `EXPLAIN EXECUTE` under the role (PostgreSQL checks
privileges at executor start), fails 42501 without the grant, and passes
with it.

- **New route: `POST /api/v0/auth/setup/complete`** (wizard step 4). It
  registers in the authenticated setup loop behind `requireAuthGate`
  with its slash twin, rides the G5 seam, and core's `SetupHandler`
  requires an all-scope caller (403 otherwise). It runs
  `completeSetupSealBySlotQuery` under `pg_advisory_xact_lock(3456)`.
  The differential now sends setup/mfa with `defer_seal` (core
  `consumeSetupBootstrapCredentialDeferredQuery`) and then setup/complete,
  so both new seal statements run on both sides;
  `TestFixture_AuthG5bSetupWizardEndToEnd` keeps the undeferred seal
  (`completeSetupSealQuery`).
- **Setup seal** (core migration 500): `SELECT (setup_completed_at)` and
  `UPDATE (setup_completed_at)` on `identity_bootstrap_credentials`, for
  `selectSetupNeededQuery`, `selectSetupClaimOpenQuery`, the lock-held
  state reads, the three seal statements, and the first-login consume.
- **Setup step 2 owner rename** (`UpdateSetupAdmin`): `UPDATE
  (subject_id_hash, username_hash)` on `identity_bootstrap_credentials`
  (`updateBootstrapCredentialSubjectQuery`) and `UPDATE (subject_id_hash,
  profile_handle_hash)` on `identity_users`
  (`renameLocalIdentityUserQuery`). The collision check
  (`selectLocalIdentitySubjectCollisionQuery`) reads columns already
  granted.
- **Bootstrap authorization catalog**: local bootstrap now seeds the
  built-in catalog (`seedBuiltInAuthorizationGrantQuery`, `INSERT ... ON
  CONFLICT (tenant_id, role_id, grant_id) DO NOTHING`), so the role
  gains `INSERT` on all 16 columns of `identity_role_grants` and `SELECT
  (tenant_id, role_id, grant_id)` for the arbiter. It still cannot
  UPDATE or DELETE a role grant or read any other `identity_role_grants`
  column; the earlier "no write on `identity_role_grants`" negative is
  replaced by those narrower ones. This lets the operator lane mint
  role-grant rows, which is a privilege widening and needs an arbiter
  ruling before ops-qa applies it.
- **Closed wizard answers**: the seal is `setup_completed_at`, not
  `consumed_at`. An envelope consumed by a `defer_seal` MFA step but not
  yet sealed answers `409` on claim, admin and mfa; a sealed envelope
  (the first-login consume now also writes `setup_completed_at`) and no
  envelope answer `410`. `TestFixture_AuthG5bSetupSealedAnswers410`
  drives all three states for every credential class on both sides; its
  old "consumed envelope" state set only `consumed_at`, which at v0.9.22
  is the deferred state, so it now seals explicitly.
- Not granted: `selectBootstrapCredentialUsernameHashQuery` and
  `reopenSetupQuery` are CLI-only (`eshu admin` reset and reopen-setup).
  The UPDATE grants above happen to cover `reopenSetupQuery` too.

Totals: 357 column privileges (156 INSERT, 89 UPDATE, 112 SELECT) on 42
column GRANT statements, plus the table-level `DELETE` on
`identity_local_auth_attempts`.

**Grant before deploy (ops-qa):**

```sql
GRANT SELECT (setup_completed_at) ON identity_bootstrap_credentials TO eshu_api_authlib_identity_write;
GRANT UPDATE (setup_completed_at, subject_id_hash, username_hash) ON identity_bootstrap_credentials TO eshu_api_authlib_identity_write;
GRANT UPDATE (subject_id_hash, profile_handle_hash) ON identity_users TO eshu_api_authlib_identity_write;
GRANT INSERT (tenant_id, role_id, grant_id, action, feature, data_class, scope_class, scope_id_hash,
  repository_id_hash, status, policy_revision_hash, effective_at, expires_at, tombstoned_at, created_at, updated_at)
  ON identity_role_grants TO eshu_api_authlib_identity_write;
GRANT SELECT (tenant_id, role_id, grant_id) ON identity_role_grants TO eshu_api_authlib_identity_write;
```

The deploy repo census script `auth_g5b_identity_write_census.py` must
gain the same privileges.

## Telemetry

- Dispatch outcomes are the G4 write set (`local_ok`, `local_503`,
  `local_unknown_outcome_503`); never a core outcome.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_identity_write"}`
  and its nine connect-failure rows (`TestAuthG5bBootRegistersPoolStats`).
- Boot: `auth_g5b_mounted` on the library wiring line; the unmounted WARN.
- The lane never reads the body; no body, query, password, code,
  `Set-Cookie` or CSRF value reaches the request log line, spans or
  metrics: `TestAuthG5bRequestLogNeverCarriesBodyOrSecrets` (canary lane
  test) and `TestFixture_AuthG5bRealLibraryLogsCarryNoSecrets` (the real
  library, request log and library logs in one sink).
- Flag-off `/metrics` is the base golden byte for byte.

## Upstream asks (record only; ruling section 11)

First-admin seed; a shared limiter for the local credential routes;
bcrypt on an unknown login id; atomic lockout; hash-after-proof on accept
and rotate; a unique active credential per user (the two-active-
credentials race above); audit rows for #356 and for #355 success; a
detached audit context in the library. The core all-scopes switch quirk
is G4's record.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g5b_wave_test.go`, `api/auth_g5b_lane_test.go`, `TestAuthWaveRouteTableGoldens/g5b` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g5b_boot_test.go` | every `lanes / test` and `race` run |
| `TestFixture_AuthG5b{Differential,StoreDown,NegativeGrants,IdentityWriteCannotReadPasswordHash,Contention,ReadYourWrites,SetupWizardEndToEnd,SetupSealedAnswers410,RealLibraryLogsCarryNoSecrets}` | the `auth-g5b-fixtures` job, PostgreSQL 18.7 (pinned digest) under `-race`, fails on any skip |

Mutations (scratch copies, each run against the fixture): wiring audit
store over identity_write, wiring DB on the session pool, and the
`identity_sign_in_policies` SELECT dropped from the role: each turns
`TestFixture_AuthG5bDifferential` red.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no identity_write DSN, an image at or
past this change turns the eleven routes that relay to core today into
permanent local 503s. The identity_write role, secret, and DSN (L0a) must
be live on ops-qa before such an image rolls there, and the image bump
sets the DSN in the same change. `cmd/eshu-api-l2-preflight` fails a
flag-on render without `ESHU_API_AUTH_IDENTITY_WRITE_DSN` (presence only;
the boot's pool pin enforces `target_session_attrs=read-write`).

## Rollback

Unset `ESHU_API_AUTH_COMPUTE`, or roll back the image. Unsetting only the
identity_write DSN with the flag on does not roll back: the eleven routes
then answer the local 503.
