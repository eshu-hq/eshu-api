# Auth G5a census — self-service credentials (5 operations)

**Status** — Living P0 record. This record observes the flag-gated G5a
library lane (`eshu-hq/eshu-api#581`, auth-G5a L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/581-g5a-l1-identity-login-mux`, on
the G5 L0b branch (`eshu-hq/eshu-api#579`: the `identity_login` and
`identity_write` pool kinds) and the merged G5 L1-prep seam ("Merge pull
request #587", `bbb5e86`: `authG5Seam` at the three registration sites,
empty route sets). Pinned library `go/coreserve v0.3.0`, whose `go.mod`
pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the auth-G5 arbiter ruling (on top of the G3, G4 and G3..G7
wave rulings): G5 splits by SQL privilege into G5a (these five routes on
a new `identity_login` pool and role) and G5b (ten routes on
`identity_write`); one mux per privilege class with no fork (the chain on
the session and audit pools, the handlers on the identity_login pool);
the wiring's governance audit store is the G4 decorated AUDIT-pool store,
reused unchanged; the write lane (`serveAuthLibraryWrite`,
`api/auth_g4_budget.go`) reused unchanged; the DSN unset answers the G1
local 503 and never the relay; no post-processing of library bytes
(ADR-0002 N1); and no eshu-api rate limiter, mutex, singleflight, dedup
cache, retry, or pool of 1.

## Census scope

| # | Operation | Library handler (core) | Store (core) | Legacy lane (flag off) |
| --- | --- | --- | --- | --- |
| #358 | `POST /api/v0/auth/local/login` | `internal/query/local/handler.go:52,118` `handleLogin` | `internal/storage/postgres/identity_local.go:153` `AuthenticateLocalIdentity` | D8 public write-through (`d8PublicRoutes`) |
| #361 | `POST /api/v0/auth/local/password/rotate` | `handler.go:56,335` `handleRotatePassword` | `identity_local_rotate.go:40` `RotateLocalIdentityPassword` | D8 public write-through |
| #354 | `POST /api/v0/auth/local/break-glass/session` | `handler.go:60`, `helpers.go:65` `handleBreakGlassSession` | `identity_local.go:328` `ResolveLocalIdentityBreakGlass` | D8 public write-through |
| #359 | `POST /api/v0/auth/local/mfa/totp/begin` | `totp.go:66,70` `handleBeginTOTPEnrollment` | `identity_local_totp.go:83` `BeginLocalIdentityTOTPEnrollment` | D8 gate (`d8GatedRoutes`) |
| #360 | `POST /api/v0/auth/local/mfa/totp/confirm` | `totp.go:67,137` `handleConfirmTOTPEnrollment` | `identity_local_totp.go:123` `ConfirmLocalIdentityTOTPEnrollment` | D8 gate |

Login, rotate, and break-glass session are public in the library (core
`internal/query/auth.go:30-39`) and d8 public routes here: the seam
switches their exact paths only, and their slash spellings stay on the
generic relay. TOTP begin and confirm are d8 gated routes: the seam
switches them and their trailing-slash twins (neither is a
`d8SlashSkip` entry). The wave table is `api/auth_g5a_wave.go`
(`authG5aRoutes`), pinned by `TestAuthG5aRouteTableIsTheFiveRoutes` and
`api/testdata/route_table_auth_g5a.golden`; `route_table.golden` and
`metrics_flag_off.golden` are unchanged.

## The lanes (definitions)

- **Flag off:** the seam returns the d8 handler unchanged; every spelling
  answers byte for byte as before (`TestAuthG5aFlagOffKeepsLegacyLanes`).
- **Flag on, G5a mounted:** `serveAuthLibraryWrite` over the G5a mux: no
  relay, no capture, no header rewrite, no read of `r.Body`
  (`TestAuthG5aFlagOnServesLibraryVerbatim`,
  `TestAuthG5aRequestLogNeverCarriesBodyOrSecrets`). Only the five
  patterns reach the G5a library (`TestAuthG5aFlagOnMountsNoOtherRoute`).
- **Flag on, unmounted:** the G1 local 503
  (`auth compute store is not configured`), never the relay
  (`TestAuthG5aFlagOnUnconfiguredAnswersG1Local503`).
- **Write budget:** the G4 rule, unchanged. A library 2xx first written
  after the 4s budget passes verbatim (a login's `Set-Cookie` and CSRF
  token, a TOTP begin's 201 secret, a confirm's 204), filing `local_ok`
  with `failure=late_commit`; any other late answer is the
  outcome-unknown 503 with no `Retry-After`
  (`TestAuthG5aLate2xxPassesWithSecretsIntact`).

## Boot wiring

`cmd/eshu-api/auth_g5a_boot.go` `buildAuthG5a`: with the identity_login
pool configured and the G2 chain built (both G2 pools and an
enforcement source), it builds `buildAuthLibraryMux` with
`authMuxClass{wave: "auth-G5a", db: identity_login pool, audit: the G4
decorated audit-pool store}` and registers the pool's gauges and
connect-failure rows as `auth_library_identity_login`. The chain (cookie
resolve, CSRF, scoped tokens) stays on the session pool. Otherwise it
builds nothing and logs one WARN, `auth-G5a routes are not mounted`,
naming the absent variables (never values) and the five routes
(`TestAuthG5aBootWithoutPoolMountsNothing`,
`TestAuthG5aUnmountedWarnNamesExactlyTheSeamRoutes`). The info line
carries `auth_g5a_mounted`.

### The audit pool and the expired request

All five routes append through the wiring's GovernanceAudit with the raw
request context, error dropped (core `internal/query/local/helpers.go`
`auditLocalIdentity`), on every outcome: every anonymous failed login
writes one row through the two-connection audit pool. The G5a class uses
`authG4AuditStore` unchanged: each append runs on
`context.WithoutCancel` bounded by 500ms and counts on the shared
`eshu_api_auth_audit_events_total` series, so a dropped row shows as
`result="error"` (`TestAuthG5aAuditAppendSurvivesExpiredRequest`). With
the identity_login pool stalled, a login's `local_login_error` row still
lands after the lane deadline; the same mux over the raw audit store
loses it (`TestFixture_AuthG5aAuditSurvivesExpiredRequest`).

## The SQL (pinned, census statements)

| Route | Statement (core `internal/storage/postgres/`) |
| --- | --- |
| login | `identity_local_sql.go:203` `selectLocalIdentityCredentialQuery`; `identity_sign_in_policy_sql.go:89` `selectSignInPolicyRequireMFAQuery` and `:8` `selectSignInPolicyQuery`; `identity_local_totp_sql.go:63` `selectLocalIdentityActiveTOTPSecretQuery` and `:75` `touchLocalIdentityTOTPLastUsedQuery`; `identity_local_sql.go:322` `consumeLocalIdentityRecoveryCodeQuery`, `:266` `upsertLocalIdentityFailedAttemptQuery`, `:284` `clearLocalIdentityFailedAttemptsQuery` (the one `DELETE`); `identity_bootstrap_credential_sql.go:55` `consumeBootstrapCredentialQuery`; `identity_local_sql.go:294` `resolveLocalIdentityRolesQuery`; `identity_api_tokens_sql.go:124` `resolveIdentityAPITokenPermissionsQuery`; `browser_sessions_schema.go:70` `createBrowserSessionQuery` (the G4 upsert) |
| rotate | `identity_local_sql.go:262` `selectLocalIdentityCredentialForUpdateQuery` (`FOR UPDATE OF c`), `:333` `revokeLocalIdentityCredentialsQuery`, `:33` `insertLocalIdentityCredentialQuery`, then the login tail |
| break-glass session | `identity_local_sql.go:410` `consumeLocalIdentityBreakGlassQuery`, then the session upsert |
| TOTP begin | `identity_local_totp_sql.go:90` `selectLocalIdentityUserIDBySubjectHashQuery`, `:12` `insertLocalIdentityTOTPFactorQuery` |
| TOTP confirm | `:90`, `:30` `selectLocalIdentityPendingTOTPSecretQuery`, `:45` `activateLocalIdentityTOTPFactorQuery` |

## Grants (census-derived, fixture-proven)

The single source is the deploy repo census script
`auth_g5a_identity_login_census.py` (G5 L0a, `eshu-hq/eshu-api#578`),
ported column for column into `authG5aIdentityLoginGrants`
(`cmd/eshu-api/auth_g5a_fixture_db_test.go`). Role
`eshu_api_authlib_identity_login`:

| Table | SELECT | INSERT | UPDATE |
| --- | --- | --- | --- |
| `identity_users` | user_id, subject_id_hash, status, disabled_at, tombstoned_at | | |
| `identity_local_credentials` | user_id, password_hash, status, revoked_at, rotated_at, must_change_password | the 11 columns of `insertLocalIdentityCredentialQuery` | status, revoked_at |
| `identity_tenant_memberships` | user_id, tenant_id, workspace_id, policy_revision_hash, status, disabled_at, tombstoned_at, effective_at, expires_at | | |
| `identity_membership_roles` | tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, effective_at, expires_at | | |
| `identity_roles` | tenant_id, role_id, status, tombstoned_at | | |
| `identity_role_grants` | tenant_id, role_id, status, tombstoned_at, effective_at, expires_at, feature, data_class | | |
| `identity_local_auth_attempts` | user_id, failed_attempts, locked_until, last_failed_at, updated_at | the same 5 | failed_attempts, locked_until, last_failed_at, updated_at |
| `identity_mfa_factors` | factor_id, user_id, factor_kind, status, revoked_at, created_at, secret_credential_handle | the 10 columns of `insertLocalIdentityTOTPFactorQuery` | status, verified_at, last_used_at |
| `identity_mfa_recovery_codes` | user_id, recovery_code_hash, status, used_at, revoked_at | | status, used_at |
| `identity_bootstrap_credentials` | tenant_id, workspace_id, subject_id_hash, consumed_at, envelope_present, setup_completed_at | | sealed_credential, consumed_at, setup_completed_at |
| `identity_break_glass_windows` | break_glass_code_hash, expires_at, enabled_at, status, disabled_at, used_at, tenant_id, workspace_id, subject_id_hash, policy_revision_hash | | used_at, updated_at |
| `browser_sessions` | session_hash plus the 24 upsert SET columns | all 26 | the 24 SET columns |
| `workspaces` | tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash | | |
| `tenants` | tenant_id, status, tombstoned_at | | |
| `identity_sign_in_policies` | the 10 G4 columns | | |

208 column privileges (116 SELECT, 52 INSERT, 40 UPDATE) on 26 column
GRANT lines, plus one table-level grant: `DELETE` on
`identity_local_auth_attempts` (a successful login clears the lockout
row; PostgreSQL has no column-level DELETE). The ruling's rule change
makes this the one table-level DELETE in the auth roles.

`TestFixture_AuthG5aNegativeGrants` proves the role holds exactly these
208 column privileges and only that one table-level privilege, every
census SELECT column is readable, and these are refused with 42501:
SELECT on `key_id` and `username_hash`, any bootstrap write beyond the
consume columns, and SELECT on `password_parameters_hash`; any write on
`identity_users`, `identity_roles`, `identity_tenant_memberships`,
`identity_membership_roles`, `identity_invitations`, the role grants, the
sign-in policy, tenants and workspaces; anything on
`identity_token_metadata`, the provider-config tables, and
`governance_audit_events`; every other DELETE and TRUNCATE; and the
columns the census leaves out. The role is a member of no role.

**Fixture against the census:** the differential and every other
fixture pass on exactly the census grants, so the fixture found no
missing or extra grant; the deploy census needs no change. Mutation
proof: dropping the table-level DELETE fails the differential on the
first successful login (`clearLocalIdentityFailedAttemptsQuery` runs on
every success). The census script's own `RULING_DEVIATIONS` (SELECT on
`last_failed_at` and `updated_at` of `identity_local_auth_attempts`, read
from `EXCLUDED` by the failed-attempt upsert) is reproduced here.

## Credential classes and answers (observed)

The differential (`TestFixture_AuthG5aDifferential`) runs every case on
the dest and on the owner-backed reference mux, each on its own
identically seeded database, and requires the same status, observable
headers, normalized body, audit rows, and table state after every step.
Observed dest statuses, equal to the reference at every step:

| Case | Status |
| --- | --- |
| login: malformed JSON / empty / unknown user | 400 / 401 / 401 |
| login: success, wrong password, success after one failure | 200, 401, 200 |
| login: locked user / disabled user / must change password | 423 / 403 / 202 |
| login: admin without MFA / with a recovery code / the spent code / a wrong TOTP code | 202 / 200 / 401 / 401 |
| login: the bootstrap subject | 200 (envelope blanked) |
| rotate: malformed / empty current / wrong current / success | 400 / 401 / 401 / 200 |
| rotate: old password again; login old / new password | 401; 401 / 200 |
| rotate: must change / admin without MFA / admin with a recovery code | 200 / 202 / 200 |
| break-glass: malformed / unknown / expired window / success / spent | 400 / 401 / 401 / 200 / 401 |
| public routes, every credential class, an unknown login or code | 401 (36 of 36: the public routes ignore the credential) |
| TOTP begin: none, shared key, expired, revoked, scoped expired, junk bearer | 401 |
| TOTP begin: session cookie without or with a wrong CSRF | 403 |
| TOTP begin: admin, non-admin, cross-tenant admin cookie, scoped token | 201 (each scoped to its own subject) |
| TOTP begin: malformed / empty body | 400 / 201 |
| TOTP confirm: unknown factor with any authenticated class / success | 400 / 204 |
| TOTP slash twins | the library mux's own 401, 403 or 404, equal to the reference |

## Contention (2 replicas x 32, same target)

`TestFixture_AuthG5aContention`, at the production identity_login default
of 2 connections per replica, against the reference on its own database:

- break-glass session, one code: one 200, 63 x 401; TOTP confirm, one
  factor and code: one 204, 63 x 400; TOTP begin: 64 x 201 and 64
  pending factors. Status multisets equal the reference.
- login, one recovery code: exactly one 200, the rest 401 or 423, one
  used code.
- rotate, one user: exactly one 200 and one active credential, the rest
  401 or 423.
- no 5xx, no deadlock (`pg_stat_database.deadlocks` 0), no core call.

**FINDING (lockout, upstream).** The ruling expected "failed_attempts =
64 exactly, ends locked". The library computes `locked_until` from the
failure count it READ before bcrypt, and the upsert sets `locked_until`
to that value (NULL when the read count was under the threshold). So:
when every read precedes the first write (the reference's unbounded
owner pool, or slow bcrypt) all 64 failures count and none sets the lock,
and the burst ends unlocked; with the 2-connection pool some reads see
later counts, the counter ends lower (59 to 61 observed) and the account
locked; and a later stale failure can write NULL over a lock another
request set (observed on the reference: 6 x 423 and still unlocked). The
fixture asserts what holds on both sides: only 401 and 423, every 401
counted, at least the threshold counted, and the next sequential failure
locks the account. The fix is upstream (an atomic lockout).

**FINDING (budget under -race).** The ruling holds the 4s budget enough
at bcrypt cost 10. Measured: one cost-10 compare is 55ms plain and 601ms
under the race detector on the 16-core dev host. A 64-way rotate burst
(two bcrypts per request, the losers' compare inside the row-locked
transaction on a 2-connection pool) meets the budget plain and misses it
under -race, where 60 of 64 dest answers were the outcome-unknown 503.
The contention fixture therefore runs without -race in its own CI step
(it fails fast if built with -race); every other G5a fixture runs under
-race. The same arithmetic on a one-CPU pod puts a same-user rotate burst
of roughly 36 concurrent requests near the 4s budget: record for the L2
capacity check, no change here (the ruling forbids raising the budget).

`TestFixture_AuthG5aLockoutAcrossReplicas`: five wrong passwords spread
over two replicas answer 401 x 4 then 423, the right password then 423 on
either replica, equal to the reference: the lockout lives in Postgres.

## Secrets

- bcrypt at the library's default cost 10 (the fixture seeds its
  credentials at cost 10 too); no pepper. Recovery and break-glass codes
  and login ids are unsalted sha256.
- TOTP secrets are sealed with `ESHU_AUTH_SECRET_ENC_KEY` (AAD user and
  factor). `TestFixture_AuthG5aTOTPBeginConfirmSameDEK`: a factor sealed
  by the dest confirms on the reference and back on one DEK, the stored
  handle never carries the secret, a TOTP login on either side opens the
  other's seal, and a dest on a different DEK cannot confirm (400, the
  factor stays pending).
- `TestFixture_AuthG5aLoginConsumesBootstrapEnvelope`: another subject's
  login and the bootstrap subject's failed login leave the envelope
  sealed; the first successful login blanks it and stamps `consumed_at`;
  a second login keeps the first stamp; equal to the reference.
- No fixture logs a body or a header value; diff output is redacted to
  lengths, offsets, and digests.

## Telemetry

- Dispatch: `local_ok`, `local_503`, `local_retryable_503`,
  `local_unknown_outcome_503`; never a core outcome
  (`TestAuthG5aFlagOnFilesLocalOutcomes`). The log line carries
  `failure=late_commit` or `failure=outcome_unknown` after the budget.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_identity_login"}`
  and its connect-failure rows (`TestAuthG5aBootRegistersPoolStats`). The
  credential audit rows count on the shared
  `eshu_api_auth_audit_events_total` (still two rows).
- The request log line, the dispatch series, and the pool series never
  carry a body, query, password, TOTP or recovery code, break-glass code,
  `Set-Cookie`, or CSRF value
  (`TestAuthG5aRequestLogNeverCarriesBodyOrSecrets`, canary strings in
  every field, within and after the budget).
- Flag-off `/metrics` is the base golden byte for byte.

## Disclosed divergences

- **Write budget** — the post-expiry answers are eshu-api's own (core has
  no budget), as on G4.
- **No throttle** — the only limit on guesses is the library's per-user
  lockout, which a burst gets around (above). Exposure is not new (the
  satellite already forwards these public routes to core); what moves is
  the bcrypt CPU onto the eshu-api pod.
- **Pool budget** — identity_login takes 2 connections per replica at the
  default (ruling section 9).
- **Primary pin** — presence only in `cmd/eshu-api-l2-preflight`; the pin
  is enforced at boot by `authwrite.Open` through
  `adminwrite.OpenPinned`.
- **Shared test edits** — the G5a WARN joins the boot-test WARN filter
  (`warnLines`, `cmd/eshu-api/auth_g2_boot_test.go`) and the L1-prep stub
  test (`cmd/eshu-api/auth_g5_boot_test.go`) now pins only the G5b stub
  silent.

## Closure golden

Unchanged: `scripts/coreserve-v0.3.0-closure.txt` and
`scripts/check-parity.sh` pass. No new import outside the standard
library in tests; `go.mod` and `go.sum` are untouched.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g5a_wave_test.go`, `api/auth_g5a_lane_test.go`, `TestAuthG5NoRouteInTwoWaves`, `TestRouteTableGolden`, `TestAuthWaveRouteTableGoldens/g5a` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g5a_boot_test.go`, `auth_g5a_audit_test.go` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g5a_fixture_test.go` (`Differential`, `StoreDown`), `auth_g5a_fixture_grants_test.go` (`NegativeGrants`), `auth_g5a_fixture_lifecycle_test.go` (`ReadYourWrites`, `TOTPBeginConfirmSameDEK`, `LoginConsumesBootstrapEnvelope`), `auth_g5a_fixture_stall_test.go` (`AuditSurvivesExpiredRequest`), `auth_g5a_contention_test.go` (`LockoutAcrossReplicas`) | the `auth-g5a-fixtures` job, the pinned PostgreSQL 18.7 under `-race`, fails on any skip |
| `auth_g5a_contention_test.go` (`Contention`) | the same job, its own plain step |

### Amended at coreserve v0.9.22 (core #12776 setup seal)

The first-login consume statement (core `consumeBootstrapCredentialQuery`)
now also seals the wizard and refuses an already-blanked envelope:

```sql
UPDATE identity_bootstrap_credentials
SET sealed_credential = '',
    consumed_at = $4,
    setup_completed_at = COALESCE(setup_completed_at, $4)
WHERE tenant_id = $1
  AND workspace_id = $2
  AND subject_id_hash = $3
  AND consumed_at IS NULL
  AND sealed_credential <> ''
```

PostgreSQL checks SELECT on every column an UPDATE reads, in the WHERE
clause and in SET expressions, so the role now needs `UPDATE
(setup_completed_at)`, `SELECT (setup_completed_at)` for the `COALESCE`,
and `SELECT (sealed_credential)` for the `<> ''` predicate. Each is
required on its own: on PostgreSQL 18 with core migrations through 500b,
revoking any one of the three fails the statement with 42501, and every
local login (bootstrap subject or not) runs it. Before the grants, the
G5a lane failed `TestFixture_AuthG5aReadYourWrites`,
`TestFixture_AuthG5aTOTPBeginConfirmSameDEK`, and
`TestFixture_AuthG5aLoginConsumesBootstrapEnvelope` with dest 401 against
a reference 200.

**Narrowed boundary.** The earlier rule "the login blanks the envelope but
never reads it" no longer holds: the identity_login role can now read the
sealed bootstrap ciphertext, and the login lane also holds the DEK for
TOTP. `key_id` stays ungranted. The grant is forced by the upstream
predicate, not chosen here; a core change that tests the blanked state
without naming `sealed_credential` (tracked in `eshu-hq/eshu#12822`, using
a stored generated `envelope_present` column) will allow revoking
`SELECT (sealed_credential)` again in a follow-up sync. Accepted with
conditions by arbiter review.

**Grant before deploy (ops-qa):**

```sql
GRANT UPDATE (setup_completed_at) ON identity_bootstrap_credentials TO eshu_api_authlib_identity_login;
GRANT SELECT (sealed_credential, setup_completed_at) ON identity_bootstrap_credentials TO eshu_api_authlib_identity_login;
```

The deploy repo census script `auth_g5a_identity_login_census.py` must
gain the same three privileges.

### Amended at coreserve v0.9.24 (migration 533, core #12822/#13048)

The core change the v0.9.22 amendment waited for has landed: migration
533 adds `envelope_present`, a STORED generated projection of
`sealed_credential <> ''`, and `consumeBootstrapCredentialQuery` now
predicates on `envelope_present = TRUE` instead of naming the ciphertext
column. The identity_login role therefore swaps `SELECT
(sealed_credential)` for `SELECT (envelope_present)` — the column count
is unchanged (208 privileges on 26 GRANT lines) — and the earlier rule
holds again: the login blanks the envelope but never reads it. `UPDATE
(sealed_credential, consumed_at, setup_completed_at)` stays, because the
consume statement still writes `sealed_credential = ''`. The narrowing
is proven two ways: the G5a negative-grants fixture now includes
`SELECT sealed_credential FROM identity_bootstrap_credentials` in its
42501 denied list, and every census SELECT column (envelope_present
included) is verified held and readable.

**Grant before deploy (ops-qa):**

```sql
GRANT SELECT (envelope_present) ON identity_bootstrap_credentials TO eshu_api_authlib_identity_login;
REVOKE SELECT (sealed_credential) ON identity_bootstrap_credentials FROM eshu_api_authlib_identity_login;
```

The deploy repo census script `auth_g5a_identity_login_census.py` must
make the same swap. Ordering matters: grant `envelope_present` before
rolling the v0.9.24 binary (an ungranted predicate column fails every
login with 42501); revoking `sealed_credential` can lag the rollout
safely, since the new binary never reads it.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no identity_login DSN, an image at or
past this change turns the five routes that relay to core today into
permanent local 503s (and logs the boot WARN). On ops-qa, where the flag
is on, that breaks local login for everyone. The identity_login role,
secret, and DSN (L0a) must be live on ops-qa before an image at or past
this merge rolls there, and the image bump sets the DSN in the same iac
change. `cmd/eshu-api-l2-preflight` fails a flag-on render without
`ESHU_API_AUTH_IDENTITY_LOGIN_DSN`. Roll G5b first (operator traffic
only), then G5a (ruling section 10).

## L2 checklist (enablement leaf)

- `ESHU_API_AUTH_IDENTITY_LOGIN_DSN` set, primary-pinned
  (`target_session_attrs=read-write`), in the same change that rolls an
  image at or past this commit with the flag on.
- The deploy census grants applied and diffed against
  `authG5aIdentityLoginGrants`; owner sign-off on the CREATE ROLE (the
  first role that reads password hashes and TOTP secrets), the
  table-level DELETE exception, and serving public credential routes from
  the satellite with no per-IP limit.
- Capacity: login p99 with pod CPU throttling at 10 logins/s; the audit
  pool under failed-login load (`eshu_api_auth_audit_events_total{result="error"}`);
  `eshu_api_dispatch_total{outcome="local_unknown_outcome_503"}` on the
  five routes.

## Rollback

Unset `ESHU_API_AUTH_COMPUTE` (every auth wave returns to the d8 lane and
the core write-through), or roll back the image. Unsetting only the
identity_login DSN with the flag on does not roll back: the five routes
then answer the local 503.
