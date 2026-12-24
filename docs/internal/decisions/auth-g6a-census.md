# Auth G6a census — admin identity and sign-in-policy writes (6 operations)

**Status** — Living P0 record. This record observes the flag-gated G6a
library lane (`eshu-hq/eshu-api#594`, auth-G6a L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/594-g6a-l1-admin-write`, on the
auth-G6b L1 tip `4a33d3a` (`drive/597-g6b-l1-provider-write`, PR #614),
itself on `origin/main 2566dff` ("Merge pull request #613", the
behavior-neutral G6 and G7 seams of `eshu-hq/eshu-api#593`, over the six
G6/G7 pool kinds of `eshu-hq/eshu-api#592`).
Pinned library `go/coreserve v0.3.0`, whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path under `internal/` inside that pinned
module (`go list -m -f '{{.Dir}}' github.com/eshu-hq/eshu/go`).

**Ruling** — the auth-G6/G7 arbiter ruling (six privilege classes, 22
routes; on top of the G3, G4 and G5 rulings): G6a is the `admin_write`
class, one mux over its own pool with no fork (the chain on the session
and audit pools, the handlers on the admin_write pool); the G4 audit
decorator over the AUDIT pool, unchanged; the G4 write lane
(`serveAuthLibraryWrite`), unchanged, with the 4s budget not raised; the
DSN unset answers the G1 local 503 and never the relay; no limiter and no
serialization in eshu-api. #167 joins G6a: it is served by the same
handler and registered by the same loop as the four identity writes.

## Census scope

| # | Operation | Library handler (core) | Store (core `storage/postgres/`) | eshu-api site |
| --- | --- | --- | --- | --- |
| #357 | `POST /api/v0/auth/local/invitations/{invite_id}/revoke` | `query/admin/identity/mutations.go:37,109` `handleRevokeInvitation` | `identity_admin_mutations.go:119` `RevokeAdminInvitation` | admin-identity loop, `api/router_auth.go:37-39` |
| #346 | `POST /api/v0/auth/admin/role-assignments` | `mutations.go:38,161` `handleGrantRoleAssignment` | `identity_admin_mutations.go:200` | admin-identity loop |
| #347 | `POST /api/v0/auth/admin/role-assignments/revoke` | `mutations.go:39,228` `handleRevokeRoleAssignment` | `identity_admin_mutations.go:272` | admin-identity loop |
| #339 | `POST /api/v0/auth/admin/idp-group-mappings` | `mutations.go:40,285` `handleCreateIdPGroupMapping` | `identity_admin_mutations.go:313` | admin-identity loop |
| #167 | `DELETE /api/v0/auth/admin/idp-group-mappings/{mapping_ref}` | `mutations.go:41,364` `handleDeleteIdPGroupMapping` | `identity_admin_mutations.go:380` | admin-identity loop |
| #316 | `PATCH /api/v0/auth/admin/sign-in-policy` | `query/sign_in_policy_mutations.go:44,158` `handleUpdate` | `identity_sign_in_policy.go:87` `UpsertSignInPolicy` | sign-in-policy single, `api/native_singles.go:37` |

Both sites register the slash twin on the same seamed handler, so every
twin rides the seam. The wave golden `api/testdata/route_table_auth_g6a.golden`
pins 18 probes; the shared `api/testdata/route_table.golden` and
`api/testdata/metrics_flag_off.golden` are byte-identical. The seam's own
list is `api.AuthG6aRoutes()`; the boot WARN names the routes from it. No
pattern is in two waves (`TestAuthG6G7NoRouteInTwoWaves`).

## The lanes

- **Flag OFF (default)** — every spelling keeps its legacy lane byte for
  byte (`TestAuthG6aFlagOffKeepsLegacyLanes`).
- **Flag ON, G6a mux wired** — the G6 seam (`api/auth_g6_seam.go`) sends
  the six patterns to the admin_write library mux (`buildAuthG6a`,
  `cmd/eshu-api/auth_g6a_boot.go`) through `serveAuthLibraryWrite`
  (`api/auth_g4_budget.go`, unchanged). The lane never reads the request
  body; the library's bytes are served verbatim
  (`TestAuthG6aFlagOnServesLibraryVerbatim`). Nothing relays to core.
  Only the six patterns reach the mux (`TestAuthG6aFlagOnMountsNoOtherRoute`).
- **Flag ON, no G6a mux** — the admin_write DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503, never the relay
  (`TestAuthG6aFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G6a routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG6aBootWithoutPoolMountsNothing`,
  `TestAuthG6aUnmountedWarnNamesExactlyTheSeamRoutes`).

## The write budget

All six are writes on the G4 write lane: a library `2xx` first written
after the 4s deadline passes verbatim (`failure=late_commit`); anything
else late is the outcome-unknown `503` with no `Retry-After`
(`TestAuthG6aLate2xxPassesIntact`). No G6a route hashes a password, so no
leg is CPU-bound; only the contention leg that races the G5b invitation
accept (bcrypt cost 10) is sized by the race build (below).

## Boot wiring

Flag ON with `ESHU_API_AUTH_ADMIN_WRITE_DSN`, the two G2 DSNs, and an
enforcement source (`buildAuthG6a`, after the G2 step builds the chain):

1. The shared auth chain from the G2 step, unchanged: cookie resolve, the
   CSRF check and scoped tokens over the session pool.
2. `NewGovernanceAuditStore` over the **audit** pool, wrapped in the G4
   decorator `authG4AuditStore` (`cmd/eshu-api/auth_g4_audit.go`,
   unchanged), counted on `eshu_api_auth_audit_events_total`
   (`TestAuthG6aAuditAppendSurvivesExpiredRequest`).
3. `BuildAuthWiring` over the admin_write pool with that decorator as
   `GovernanceAudit` (`buildAuthLibraryMux`, `authMuxClass{wave:
   "auth-G6a"}`; core `core/auth/wiring.go:120-247`, no new wiring field).
4. `RegisterDBStats` and the nine connect-failure rows for
   `auth_library_admin_write` (`TestAuthG6aBootRegistersPoolStats`).

Read-your-writes (a grant or a `require_sso` revoke committed on
admin_write, judged on the next request over the session pool) holds
because every auth library pool is primary-pinned
(`TestFixture_AuthG6aReadYourWrites`,
`TestFixture_AuthG6aRequireSSORevokesLocalSessions`).

## Audit rows

Through the wiring's `GovernanceAudit` with the raw request context:
every G6a handler audits every outcome it reaches, allowed or denied
(core `mutations.go:420`, `sign_in_policy_mutations.go:238`; event type
`EventTypeRoleGrantChange` for the invitation revoke and the role grant and
revoke, `EventTypeIDPConfigChange` for the mapping create and delete and
the sign-in policy `PATCH`). A request the chain denies
never reaches the handler. The differential compares the appended rows
on both sides after every request.

## Exact SQL (core `storage/postgres/`)

- #357: `identity_admin_mutations_sql.go:19` `SELECT status, revoked_at,
  accepted_at, expires_at FROM identity_invitations WHERE invite_id, tenant_id,
  workspace_id, tombstoned_at IS NULL FOR UPDATE`, then `:37` `UPDATE
  identity_invitations SET status='revoked', revoked_at, updated_at` guarded
  on `status='active'`, `revoked_at`, `accepted_at`, `tombstoned_at` and
  `expires_at`, in one transaction.
- #346: `:55` role exists (`identity_roles` tenant_id, role_id, status,
  tombstoned_at), `:69` active membership (`identity_tenant_memberships`
  tenant_id, workspace_id, user_id, status, tombstoned_at, disabled_at),
  then `:100` `INSERT INTO identity_membership_roles (12 columns) ... ON
  CONFLICT (tenant_id, workspace_id, user_id, role_id) DO UPDATE SET status,
  assignment_source, policy_revision_hash, effective_at, expires_at,
  tombstoned_at, updated_at RETURNING status, (xmax = 0) AS inserted`.
- #347: `:129` `UPDATE identity_membership_roles SET status='revoked',
  tombstoned_at, updated_at WHERE` the key and `status='active' AND
  tombstoned_at IS NULL`.
- #339: `:84` provider exists (`identity_provider_configs`
  provider_config_id, tenant_id, status, tombstoned_at), `:55` role exists,
  then `:149` `INSERT INTO identity_provider_group_role_mappings (13 columns)
  ... ON CONFLICT (provider_config_id, external_group_hash, tenant_id,
  workspace_id, role_id) DO UPDATE ... RETURNING encode(sha256(...)) AS
  mapping_ref, status, (xmax = 0) AS inserted`.
- #167: `:185` `UPDATE identity_provider_group_role_mappings SET
  status='revoked', tombstoned_at, updated_at WHERE tenant_id, workspace_id,
  status='active', tombstoned_at IS NULL AND encode(sha256(convert_to(
  provider_config_id || ':' || tenant_id || ':' || workspace_id || ':' ||
  role_id || ':' || external_group_hash, 'UTF8')), 'hex') = $4 RETURNING
  provider_config_id`.
- #316 (`identity_sign_in_policy.go:87`, one transaction):
  `identity_sign_in_policy_sql.go:21` `INSERT (tenant_id) ON CONFLICT
  (tenant_id) DO NOTHING`; `:31` `SELECT` the nine policy columns `FOR
  UPDATE`; the merged idle/absolute pair is validated under the lock; `:65`
  `count(*) FROM identity_provider_configs WHERE tenant_id, status='active',
  tombstoned_at IS NULL` for the `require_sso` guardrail; `:43` the eight
  column upsert `ON CONFLICT (tenant_id) DO UPDATE`; and on a `require_sso`
  true write `browser_sessions_schema.go:360` `UPDATE browser_sessions SET
  revoked_at, updated_at WHERE tenant_id, subject_class='local_user',
  revoked_at IS NULL`.

Lock order: the invitation row alone (#357); the policy row, then the
tenant's session rows (#316). The upserts and tombstones lock one row by
key. No transaction takes two locks in the other order, so no cycle.

## Grants (census-derived, fixture-proven)

This census is the single source; the L0a role is derived from it. The
fixture carries it column for column as `authG6aAdminWriteGrants`
(`cmd/eshu-api/auth_g6a_fixture_grants_census_test.go`): 117 column
privileges in 16 statements (33 INSERT, 26 UPDATE, 58 SELECT), no
table-level privilege, no `DELETE`, no role membership.

| Table | INSERT | UPDATE | SELECT |
| --- | --- | --- | --- |
| `identity_invitations` | — | status, revoked_at, updated_at | invite_id, tenant_id, workspace_id, status, revoked_at, accepted_at, expires_at, tombstoned_at |
| `identity_roles` | — | — | tenant_id, role_id, status, tombstoned_at |
| `identity_tenant_memberships` | — | — | tenant_id, workspace_id, user_id, status, tombstoned_at, disabled_at |
| `identity_membership_roles` | the 12 columns of `:101-113` | status, assignment_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, updated_at | tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, assignment_source, policy_revision_hash, effective_at, updated_at, **xmax** |
| `identity_provider_group_role_mappings` | the 13 columns of `:150-163` | status, mapping_source, policy_revision_hash, effective_at, expires_at, tombstoned_at, updated_at | provider_config_id, external_group_hash, tenant_id, workspace_id, role_id, status, tombstoned_at, mapping_source, policy_revision_hash, effective_at, updated_at, **xmax** |
| `identity_provider_configs` | — | — | provider_config_id, tenant_id, status, tombstoned_at |
| `identity_sign_in_policies` | tenant_id, require_sso, allow_local_user_creation, require_mfa_for_all_users, idle_timeout_seconds, absolute_timeout_seconds, policy_revision_hash, updated_at | the seven SET columns of `:50-56` | the G4 ten (tenant_id, the six policy settings, sso_admin_verified_at, sso_admin_verified_provider_config_id, policy_revision_hash, updated_at) |
| `browser_sessions` | — | revoked_at, updated_at | tenant_id, subject_class, revoked_at |

Findings proven on PostgreSQL 18.7 by the fixtures:

- **`RETURNING (xmax = 0)` needs `GRANT SELECT (xmax)`** under column-only
  grants. A role holding the census minus the two xmax grants runs the
  library's own grant and mapping upserts and is refused with `42501`, and
  a dest booted on it answers the grant with the library's `500` where the
  census dest answers `200` (`TestFixture_AuthG6aXmaxColumnGrant`).
- **`ON CONFLICT` needs SELECT on every arbiter column.** Dropping
  `external_group_hash` from the mappings SELECT grant turns the mapping
  create into a `500` (mutation D below). The G6a targets are full primary
  keys, so no partial-index predicate column is involved here.
- **Least privilege.** The role holds exactly the 117 census privileges,
  every one live, and is refused (`42501`) on every read of
  `password_hash`, `secret_credential_handle`, `recovery_code_hash`,
  `sealed_credential`, `token_hash`, `sealed_secret`, `configuration`,
  `credential_handle`, `session_hash`, `csrf_token_hash`,
  `invite_code_hash`, `subject_id_hash`; anything on
  `governance_audit_events`; the `sso_admin_verified_*` writes; and
  `DELETE` and `TRUNCATE` on every table (`TestFixture_AuthG6aNegativeGrants`).

### Deviations from the ruling's literal lists

- None in the grant lists: the fixture census equals ruling section 2 for
  `eshu_api_authlib_admin_write` column for column.
- Contention (ruling section 6): the status multisets are compared with
  the reference on seven of nine legs. Revoke against accept and the two
  partial policy `PATCH`es pick their winner by timing, so those two
  assert the invariant on both sides instead (exactly one winner; never
  absolute < idle). A mapping delete that finds no active mapping answers
  `200` with `deleted=false`, so create against delete is 64 x 200.
- The revoke-against-accept leg mounts the G5b mux beside G6a on the dest
  (an identity_write role with the G5b census grants on the same
  database). The accept bcrypts before it locks the invitation row, so in
  every measured run the revoke won; the assertion is the ruling's
  "exactly one winner", not which one.
- Race sizing: on 4 CPUs under `-race`, 2 x 16 accepts took ~5.1s and 39
  and 44 of the 64 answers were the outcome-unknown `503` (the reference
  has no budget). Under `-race` that leg runs 4 accepts per replica
  (`g6aAcceptPerReplica`, reusing `g5bRaceBuild`): 1.31-1.34s over three
  runs on 4 CPUs, every assertion unchanged. No new race-tag file.

### Shared test files outside the owned list

None. G6a reuses the G2..G5b fixture helpers read-only.

## Idempotency and contention

eshu-api adds no mutex, singleflight, advisory lock, queue, dedup cache,
pool of 1, or retry; the admin_write pool runs at its default of 2.
`TestFixture_AuthG6aContention` (two dest replicas, separate pools, one
database; the reference on its own database):

| Scenario (2 x 32) | Observed (dest and reference) |
| --- | --- |
| grant one assignment | 64 x 200, one `changed=true`, one active row |
| revoke it | 64 x 200, one `changed=true`, the row revoked |
| grant x revoke | 64 x 200, one row, active or revoked |
| mapping create | 64 x 200, one `created=true`, one active row |
| mapping delete | 64 x 200, one `deleted=true` |
| mapping create x delete | 64 x 200, one row |
| invitation revoke | 64 x 200, one `revoked=true` |
| invitation revoke x G5b accept | exactly one winner (measured: the revoke; 200x56 400x8 under `-race`) |
| policy idle 7200 x absolute 5400 | 200 or 400 only; the stored row never has absolute < idle |

No answer is a 5xx and the dest records no deadlock.

## Telemetry

- Dispatch outcomes are the G4 write set (`local_ok`, `local_503`,
  `local_unknown_outcome_503`); never a core outcome.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_admin_write"}`
  and its nine connect-failure rows.
- Boot: `auth_g6a_mounted` on the library wiring line; the unmounted WARN.
- A `require_sso` `PATCH` moves core's
  `eshu_dp_auth_sign_in_policy_guardrail_total`, as on core-api.
- The lane never reads the body; no body, query, shared key, cookie or
  CSRF value reaches the request log line, the library's spans or
  `/metrics`: `TestAuthG6aRequestLogNeverCarriesBodyQueryOrSecrets` (lane)
  and `TestFixture_AuthG6aRealLibraryTelemetryCarriesNoSecrets` (the real
  library, one JSON log sink and an in-memory span exporter on the boot's
  own providers). Logging `RawQuery` on the request line turns the latter
  red.
- Flag-off `/metrics` is the base golden byte for byte.

## Upstream asks (record only; ruling section 10)

None new from G6a. The browser session revoke on `require_sso` scans one
tenant's session rows without a dedicated index (core documents it as an
admin-rate action); worth an index if tenants grow large.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g6a_wave_test.go`, `api/auth_g6a_lane_test.go`, `TestAuthWaveRouteTableGoldens/g6a` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g6a_boot_test.go` | every `lanes / test` and `race` run |
| `TestFixture_AuthG6a{Differential,StoreDown,NegativeGrants,XmaxColumnGrant,ReadYourWrites,RequireSSORevokesLocalSessions,Contention,RealLibraryTelemetryCarriesNoSecrets}` | the `auth-g6a-fixtures` job, PostgreSQL 18.7 (pinned digest) under `-race`, fails on any skip |

Mutations (scratch copies, each run against the PostgreSQL 18.7 fixture):

| Mutation | Red fixtures |
| --- | --- |
| A: the wiring's audit store over the admin_write pool | `Differential` (audit rows differ) |
| B: the wiring DB on the session pool | `Differential` (500 where the reference answers), `XmaxColumnGrant` |
| C: `SELECT (xmax)` dropped from `identity_membership_roles` | `NegativeGrants`, `XmaxColumnGrant`, `Differential` (grant 500) |
| D: `external_group_hash` dropped from the mappings SELECT | `NegativeGrants`, `XmaxColumnGrant`, `Differential` (mapping create 500) |

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no admin_write DSN, an image at or
past this change turns the six routes that relay to core today into
permanent local 503s. The admin_write role, secret, and DSN (L0a) must be
live on ops-qa before such an image rolls there, and the image bump sets
the DSN in the same change. `cmd/eshu-api-l2-preflight` fails a flag-on
render without `ESHU_API_AUTH_ADMIN_WRITE_DSN` (presence only; the boot's
pool pin enforces `target_session_attrs=read-write`).

## Rollback

Unset `ESHU_API_AUTH_COMPUTE`, or roll back the image. Unsetting only the
admin_write DSN with the flag on does not roll back: the six routes then
answer the local 503.
