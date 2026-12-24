# Auth G7a census — SAML metadata, login, and ACS (3 operations)

**Status** — Living P0 record. This record observes the flag-gated G7a
library lane (`eshu-hq/eshu-api#606`, auth-G7a L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/606-g7a-l1-saml-login`, on top of
the behavior-neutral G6/G7 seams (`api/auth_g6_seam.go`,
`api/auth_g7_seam.go`), the six G6/G7 pool kinds of
`eshu-hq/eshu-api#592`, and the merged G6a, G6b and G6c L1 leaves
(rebased onto `origin/main` after `#616`). Pinned
library `go/coreserve v0.3.0`, whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path under `internal/` inside that pinned
module.

**Ruling** — the auth-G6/G7 arbiter ruling (on top of the G3, G4 and G5
rulings): G7a is the three SAML routes on their own `saml_login` pool and
role; one mux per privilege class with no fork (the chain on the session
and audit pools, the handlers on the saml_login pool); the G4 audit
decorator over the AUDIT pool, unchanged; a NEW G7 lane
(`api/auth_g7_budget.go`, owned here, shared by G7b) where a late `2xx`
OR `3xx` passes verbatim; metadata keeps the G2 read lane; the 4s budget
not raised; the DSN unset answers the G1 local 503 and never the relay;
no serialization in eshu-api. SAML login and ACS make no outbound call:
env providers carry their metadata in the environment, and DB providers
need inline `metadata_xml` (core `samlauth/db_provider_config.go:84-116`).

## Census scope

| Issue | Route | Library handler (core `query/saml_handler.go`) | Lane |
| --- | --- | --- | --- |
| #193 | `GET /api/v0/auth/saml/providers/{provider_id}/metadata` | `handleMetadata` `:142-164` (mounted `:137`) | G2 read lane (`serveAuthLibraryLocal`) |
| #192 | `GET /api/v0/auth/saml/providers/{provider_id}/login` | `handleLogin` `:166-209` (mounted `:138`) | G7 writer (`serveAuthG7Login`) |
| #365 | `POST /api/v0/auth/saml/providers/{provider_id}/acs` | `handleACS` `:211-339`, `createSession` `:359-430` (mounted `:139`) | G7 writer |

The issue titles were checked with `gh api repos/eshu-hq/eshu-api/issues/<n>
--jq .title`. The SAML registration loop (`api/router_auth.go`, the
`d9SAMLRoutes` loop) registers the three exact paths only; the slash
spellings stay on the generic relay. `api/testdata/route_table_auth_g7a.golden`
pins the resolution; `route_table.golden` and `metrics_flag_off.golden`
are byte-identical.

## The lanes

`serveAuthG7Lane` (`api/auth_g7_seam.go`, the one place the G7 routes
reach their library) sends `GET` on the metadata path to the G2 read lane
(`authG7ReadRoute` matches by method and the `d9SAMLMetadata` path around
its provider segment) and every other G7 request to the G7 writer
(`api/auth_g7_budget.go`). The writer is a copy of the G4 write writer
(`api/auth_g4_budget.go`, untouched) with the late-pass rule widened to
`2xx` or `3xx`; the G2 writer (`api/auth_g2_budget.go`) is untouched too.

| Answer | Before the 4s budget | First written after it |
| --- | --- | --- |
| metadata | verbatim | retryable `503` (`Retry-After: 1`), as every read |
| login, ACS `2xx` or `3xx` | verbatim | verbatim, `failure=late_commit` |
| login, ACS anything else, or no answer | verbatim | outcome-unknown `503`, no `Retry-After`, `failure=outcome_unknown` |

A canceled caller is not an expiry. The labels are the G4 write lane's
closed set. Tests: `TestAuthG7Late3xxPassesWithCookiesIntact`,
`TestAuthG7LateErrorIsOutcomeUnknown503`,
`TestAuthG7MetadataKeepsTheRetryable503`,
`TestAuthG7ExpiryBeforeAnyWriteStillAnswers`,
`TestAuthG7ClientCancelIsNotBudgetExpiry`,
`TestAuthG7InTimeAnswerUntouched`, `TestAuthG7ReadRouteClassification`.
G7b adds its four routes to the seam and rides the same writer; it needs
no new lane.

## Boot wiring

`cmd/eshu-api/auth_g7a_boot.go` builds the mux with `buildAuthLibraryMux`
over the saml_login pool when the pool, the G2 chain and an enforcement
source exist; otherwise one WARN, `auth-G7a routes are not mounted`,
names the absent variables (never values) and the routes (from
`api.AuthG7aRoutes`). The wiring's `GovernanceAudit` is the G4 decorator
over a store on the AUDIT pool, sharing the chain's counter. The pool
registers under `auth_library_saml_login`.

### SAML environment

SAML is env-gated inside every wiring: `ESHU_SAML_PROVIDERS_JSON` must be
non-empty with at least one provider, even for DB-backed providers (core
`core/auth/adapters_saml.go:71-73` builds no handler when it is unset,
`:113-115` refuses an empty list). Unset, the mounted routes answer the
library's own `503`; the wiring line carries `auth_g7a_saml_env`.

The flag-on boot's first wiring is a database-less probe
(`cmd/eshu-api/auth_library_boot.go`), and a SAML handler needs a
database (`adapters_saml.go:74-76`), so before this leaf any SAML
environment refused the boot. With the saml_login pool configured the
probe no longer sees `ESHU_SAML_PROVIDERS_JSON`
(`authLibraryProbeGetenv`, `auth_g7a_boot.go`); the wave wirings, which
all have a database, parse it, so a malformed value refuses the whole
boot at the G2 wiring and takes down every wave's mux. Without the
saml_login pool the probe itself still refuses a set value (`postgres
is required when SAML providers are configured`): that refusal happens
before any wave builds. With the saml_login pool configured but G7a
otherwise unmounted (a G2 DSN or the enforcement source absent, so the
chain is nil), a set value fails the boot at `buildAuthG7a` instead of
WARNing unmounted: the error names the flag, the SAML variable, and
every absent variable (never a value), and no library holder comes
back. `TestAuthG7aBootSAMLEnvGates` pins all six states — the probe
refusal, the mount, the G2-wiring refusal on malformed input, and the
three unmounted-with-env refusals. The satellite must
carry the same SAML environment as core, or the providers and the
"managed by environment" answers diverge; the preflight keeps
presence-only for the DSN and documents the environment check
(`docs/internal/auth-g2-l2-preflight.md`).

## SSRF

The #603 SSRF blockers do not generalize to G7a. The only fetch of a
`metadata_url` in the SAML surface is the G6d probe path (core
`samlauth.TestConnection` → `httpFetchMetadata`), which this leaf never
mounts. The login path resolves providers synchronously with no fetch
step: env providers carry inline XML from the named variable, and DB
providers must carry inline `metadata_xml` in the active revision — a
`metadata_url`-only revision fails closed at
`ResolveSealedProviderConfig` before the sealed secret opens (pinned by
`TestFixture_AuthG7aMetadataURLNoEgress`, which points such a provider
at a counting local HTTP server and requires zero hits). The login 302
is a client redirect to the IdP, parity with core. By the same
reasoning the #603 blockers do apply to G7b (OIDC discovery/JWKS and
GitHub token calls fetch at login/callback) — flagged to the G7b
owner.

## SQL (pinned core, verbatim in the fixture where a grant rule hangs on it)

- Login start: `CreateSAMLRequest`, `createSAMLAuthnRequestQuery`
  (core `storage/postgres/saml_sso.go:273-296`): `INSERT INTO
  identity_saml_authn_requests` (9 columns, status `'pending'`) `ON
  CONFLICT (provider_config_id, request_id_hash) DO NOTHING`. The request
  ID and RelayState are stored as sha256 hashes; `return_to` passes
  `authsafe.ReturnPath` (`saml_handler.go:196`).
- ACS consume: `consumeSAMLAuthnRequestQuery` (`saml_sso.go:302-317`): a
  CTE `UPDATE ... SET status = 'consumed', consumed_at, updated_at WHERE
  provider_config_id AND request_id_hash AND relay_state_hash AND status =
  'pending' AND consumed_at IS NULL AND expires_at > now RETURNING
  return_to_path`. This is the one-shot arbiter.
- ACS replay key: `reserveSAMLReplayKeyQuery` (`saml_sso.go:319-334`):
  `INSERT INTO identity_saml_replay_keys` (5 columns) `ON CONFLICT
  (provider_config_id, replay_hash) DO NOTHING`.
- Provider activity: `selectActiveSAMLProviderConfigQuery`
  (`identity_saml_sql.go:90-102`), joined to `tenants`, for env and DB
  providers alike.
- DB provider material: `selectActiveSAMLProviderConfigForLoginQuery`
  (`identity_saml_login_reads.go:29-45`), the active revision's
  `sealed_secret` and `configuration`, opened by the DEK in
  `samlauth.ResolveSealedProviderConfig` (core
  `core/auth/adapters_login_resolvers.go:34-49`).
- Subject: `resolveSAMLExternalSubjectQuery` (`identity_saml_sql.go:14-67`)
  over `identity_external_subjects`, `identity_provider_configs`,
  `identity_users`, `identity_tenant_memberships`,
  `identity_membership_roles`, `tenants`, `workspaces`; on a miss
  `selectKnownSAMLExternalSubjectQuery` (`:69-88`). A non-admin subject
  then runs `resolveLocalIdentityRolesQuery` (`identity_local_sql.go:294-320`,
  adds `identity_roles`) and `resolveIdentityAPITokenPermissionsQuery`
  (`identity_api_tokens_sql.go:124-142`, adds `identity_role_grants`).
- Session: the wiring's browser-session adapter `CreateBrowserSession`
  (core `core/auth/adapters_session.go:135-169`) runs
  `createBrowserSessionQuery` (`storage/postgres/browser_sessions_schema.go:70-158`,
  an `INSERT ... SELECT` from `workspaces` joined to `tenants` with `ON
  CONFLICT (session_hash) DO UPDATE`), the tenant timeouts through
  `GetSignInPolicy` (`adapters_session.go:31`).
- Not reached: the `sso_admin_verified` upsert
  (`adapters_session.go:171-186`) returns early unless the record carries
  an `ExternalProviderConfigID`, and the SAML `createSession` sets none
  (`saml_handler.go:380-400`).

## Grants (census-derived, fixture-proven)

Role `eshu_api_authlib_saml_login`, column level only, no table-level
privilege, no DELETE: 40 INSERT, 27 UPDATE and 104 SELECT column
privileges (171), in 19 GRANT statements. The fixture constant
`authG7aSAMLLoginGrants` (`cmd/eshu-api/auth_g7a_fixture_db_test.go`) is
the single executable copy; PostgreSQL 18.7 (the pinned digest) is the
truth.

| Table | INSERT | UPDATE | SELECT |
| --- | --- | --- | --- |
| `identity_saml_authn_requests` | `provider_config_id, request_id_hash, relay_state_hash, return_to_path, status, issued_at, expires_at, created_at, updated_at` | `status, consumed_at, updated_at` | `provider_config_id, request_id_hash, relay_state_hash, status, consumed_at, expires_at, return_to_path` |
| `identity_saml_replay_keys` | `provider_config_id, replay_hash, status, observed_at, expires_at` | none | `provider_config_id, replay_hash` |
| `browser_sessions` (the #348 set) | the 26 columns of `createBrowserSessionQuery` | the 24 `DO UPDATE` columns | those 24 plus `session_hash` |
| `identity_provider_configs` | none | none | `provider_config_id, tenant_id, provider_kind, status, tombstoned_at, active_revision_id` |
| `identity_provider_config_revisions` | none | none | `provider_config_id, revision_id, sealed_secret, configuration` |
| `identity_external_subjects` | none | none | `external_identity_id, user_id, provider_config_id, external_subject_id_hash, group_claims_hash, status, disabled_at, tombstoned_at` |
| `identity_users` | none | none | `user_id, subject_id_hash, status, disabled_at, tombstoned_at` |
| `identity_tenant_memberships` | none | none | `tenant_id, workspace_id, user_id, policy_revision_hash, status, disabled_at, tombstoned_at, effective_at, expires_at` |
| `identity_membership_roles` | none | none | `tenant_id, workspace_id, user_id, role_id, status, tombstoned_at, effective_at, expires_at` |
| `identity_roles` | none | none | `tenant_id, role_id, status, tombstoned_at` |
| `identity_role_grants` | none | none | `tenant_id, role_id, feature, data_class, status, tombstoned_at, effective_at, expires_at` |
| `tenants` | none | none | `tenant_id, status, tombstoned_at` |
| `workspaces` | none | none | `tenant_id, workspace_id, status, tombstoned_at, policy_revision_hash` |
| `identity_sign_in_policies` | none | none | the G4 ten columns |

Proved by `TestFixture_AuthG7aNegativeGrants`: every census column held
and live, nothing extra, no table-level privilege, no role membership,
and `42501` on every read of `password_hash`, `secret_credential_handle`,
`sealed_credential` or `token_hash`, on anything touching
`governance_audit_events`, on DELETE or TRUNCATE (the SAML ledgers
included), and on any write to the identity, provider, tenant, workspace
or sign-in-policy tables. Two sibling roles prove load-bearing SELECTs on
the library's own statements: without `SELECT (return_to_path)` the
consume statement is refused (its `RETURNING`), and without `SELECT
(replay_hash)` the replay reservation is refused (its `ON CONFLICT`
arbiter). Foreign keys to `identity_provider_configs` need no grant (the
referential check runs as the table owner).

### Deviations from the ruling's literal lists

- **Added:** `identity_roles` SELECT and `identity_role_grants` SELECT.
  The ruling named the subject-resolution joins only; a non-admin subject
  also runs the role and grant queries above. The fixture's reader leg
  (`reader_201`, a permission-catalog session) needs both.
- **Dropped:** the `identity_sign_in_policies` INSERT/UPDATE of
  `sso_admin_verified_at, sso_admin_verified_provider_config_id,
  updated_at`. The upsert is unreachable from the SAML ACS (see SQL). The
  SELECT of the ten policy columns stays (session timeouts).
  `TestFixture_AuthG7aNegativeGrants` pins the write refused. If a later
  library makes the SAML ACS record the verification, the grant returns
  with that bump.
- Named by column, per the SQL, where the ruling said "columns per
  identity_saml_sql.go": the table above.

Fixture shape deviations (recorded, not grant changes):

- The success legs run on an env provider (`ESHU_SAML_PROVIDERS_JSON`
  with the test IdP's metadata in a variable), which is what core can
  serve with inline metadata and no outbound call. The DB-provider login
  path runs on the unknown-provider legs (the revision join,
  found=false) and on the metadata_url-only no-egress leg
  (`TestFixture_AuthG7aMetadataURLNoEgress`: rejection at
  `ResolveSealedProviderConfig`, zero fetches). A DB-backed positive
  login with real sealed SP material end to end is an L2 gate, not this
  leaf.
- The contention burst of distinct completed logins uses the admin
  subject; the non-admin burst is the finding below.

### Shared files outside the owned list

- `cmd/eshu-api/auth_library_boot.go`: one line (the probe wiring's
  `Getenv` goes through `authLibraryProbeGetenv`) and its doc comment.
  Without it no SAML environment could reach the G7a mux, so the leaf
  could not serve SAML at all. The logic lives in `auth_g7a_boot.go`.
- `api/auth_g7_seam.go`: the body of `serveAuthG7Lane`, as the prep leaf
  intended. `api/auth_g6g7_neutral_test.go`: the G7 sites' lane assertion
  repointed to the G7 writer (metadata to the read lane).
- `go.mod`: `github.com/beevik/etree` and
  `github.com/russellhaering/goxmldsig` move from indirect to direct
  requirements at the same versions (the test IdP signs with them, as
  core's own tests do); `go.sum` is unchanged and no module is added.
- Append-only: `internal/l2preflight/*`,
  `cmd/eshu-api-l2-preflight/main_test.go`, `.github/workflows/ci.yml` and
  the lane tests, `CONTRIBUTING.md`, `docs/contributing/README.md`,
  `docs/internal/auth-g2-l2-preflight.md`, `docs/telemetry.md` and
  `docs/reference/configuration.md`, each placed after the merged G6c
  entry. The G6d and G7b leaves append to the same lists; the later to
  merge rebases.

## Audit rows

The ACS appends one `identity_authentication` row through the wiring's
`GovernanceAudit` on every outcome past the form check: allowed
(`sso_login_authenticated`) or denied with the library's reason
(`provider_not_found`, `malformed_response`, `request_not_found`,
`assertion_invalid`, `assertion_expired`, `claims_invalid`,
`replay_detected`, `no_grants`), or unavailable on a store error
(`saml_handler.go:231-337`). A form without both fields answers `400`
before the first append (`:215-225`), so it writes none. Metadata and
login append nothing. The differential compares the appended rows on
both sides.

## Idempotency and contention

eshu-api adds no mutex, singleflight, advisory lock, queue, dedup cache,
pool of 1, or retry; the saml_login pool runs at its default of 2. The
library's arbiter is the one-shot conditional UPDATE of the consume
statement. `TestFixture_AuthG7aContention` (two dest replicas, separate
pools, one database; the reference on its own database, PostgreSQL 18.7):

| Scenario (2 x 32) | Observed (dest and reference, equal multisets) |
| --- | --- |
| the same ACS post 64 times | 303x1 401x63, one session, one replay key |
| 64 login starts | 302x64, 64 distinct pending AuthnRequests |
| 64 distinct admin logins completed at once | 201x64, 64 sessions |

No 5xx, no `40P01`, `pg_stat_database.deadlocks` 0, no request reaches
core. `TestFixture_AuthG7aStartOnOneReplicaCallbackOnTheOther` completes
logins started on one replica on the other, both ways;
`TestFixture_AuthG7aReplayRejected` refuses the second post of the same
assertion with `request_not_found` on both sides and on a second replica.
The replay-key branch is defence in depth: the fingerprint includes the
request ID hash, and a request is consumed before the key is reserved, so
no client can reach `replay_detected` while consumption is one-shot.

**FINDING (library behaviour, not fixed; upstream ask
eshu-hq/eshu#11863).** A non-admin ACS
holds two saml_login connections at once: `resolveActiveSAMLExternalSubject`
keeps its rows open while it runs the role and grant queries (core
`storage/postgres/identity_saml.go:205-262`). So N concurrent non-admin
ACS posts on an N-connection pool wait on each other until the 4s budget,
and each answers the outcome-unknown `503` (the library logs `saml
session role resolution failed; login denied ... context deadline
exceeded`). The first contention run showed it: 64 distinct reader logins
answered 503x64 on the dest in 4.36s while the reference (an unbounded
owner pool) answered 201x64. `TestFixture_AuthG7aReaderACSNeedsTwoConnections`
pins the mechanism deterministically: with the dest pool capped at one
open connection (test-only) the admin ACS answers 303 and the reader ACS
stalls to the budget. Admin sessions hold one connection. The fix is
upstream (close the rows before the nested queries); eshu-api adds no
limiter. Before L2 the owner must decide the pool size against the
expected concurrent non-admin SAML logins, or wait for the library fix.

## Telemetry

- Dispatch outcomes are the G4 write set (`local_ok`, `local_503`,
  `local_unknown_outcome_503`) for login and ACS, the G2 read set for
  metadata; never a core outcome. No metric family is added.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_saml_login"}`
  and its nine connect-failure rows.
- Boot: `auth_g7a_mounted` and `auth_g7a_saml_env` on the library wiring
  line; the unmounted WARN.
- No body, query, `SAMLResponse`, `RelayState`, `Referer`, `Location`,
  `Set-Cookie`, bearer, cookie or CSRF value reaches the request log line
  (method and closed labels only), spans or metrics:
  `TestAuthG7aRequestLogNeverCarriesBodyQueryOrSecrets` (canary lane test)
  and `TestFixture_AuthG7aRealLibraryLogsCarryNoSecrets` (the real library
  with a recording tracer, the request log, the library logs and `GET
  /metrics` on 200, 404, 302, 303, 201, 401, 400 and 500 legs, with every
  minted cookie, CSRF token, AuthnRequest, RelayState, SAMLResponse and
  redirect target added as a canary).
- Flag-off `/metrics` is the base golden byte for byte.

## Upstream asks (record only)

Close the subject rows before the nested role and grant queries (the
two-connection finding, eshu-hq/eshu#11863); a browser-bound state for the SAML flow (the
AuthnRequest is bound to the RelayState in the URL and the database row,
not to the browser that started it: login CSRF); a limiter inside the
mux and shared across replicas for the public ACS; DB-only SAML
activation without `ESHU_SAML_PROVIDERS_JSON`; a detached audit context
in the library.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g7a_wave_test.go`, `api/auth_g7_budget_test.go`, `api/auth_g7a_lane_test.go`, `TestAuthWaveRouteTableGoldens/g7a`, the G6/G7 prep tests | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g7a_boot_test.go` | every `lanes / test` and `race` run |
| `TestFixture_AuthG7a{Differential,StoreDown,NegativeGrants,ReadYourWrites,StartOnOneReplicaCallbackOnTheOther,ReplayRejected,Contention,ReaderACSNeedsTwoConnections,RealLibraryLogsCarryNoSecrets,MetadataURLNoEgress}` | the `auth-g7a-fixtures` job, PostgreSQL 18.7 (pinned digest) under `-race`, fails on any skip |

The test IdP (`cmd/eshu-api/auth_g7a_idp_test.go`) signs assertions in
the test process the way core's own verifier tests do (enveloped
RSA-SHA256, exclusive C14N); the differential covers metadata on every
credential class, the login redirect, the 303 and 201 ACS successes, and
the unknown-subject, unsigned, foreign-signer, wrong-audience, expired,
unknown-RelayState, malformed and empty-form denials.

Mutations (scratch copies, each run against the fixture, not committed):
the wiring's audit store built over the saml_login pool (audit rows
differ), the wiring DB swapped to the session pool (500 where the
reference answers 200), and `SELECT (return_to_path)` dropped from the
role (the AuthnRequest stays pending where the reference consumes it):
each turns `TestFixture_AuthG7aDifferential` red.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no saml_login DSN, an image at or
past this change turns the three routes that terminate on core today
into permanent local 503s: no one can sign in with SAML. The saml_login
role, secret, and DSN (L0a) must be live on ops-qa before such an image
rolls there, and the image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without
`ESHU_API_AUTH_SAML_LOGIN_DSN` (presence only; the boot's pool pin
enforces `target_session_attrs=read-write`). Neither ops-qa deployment
sets a SAML variable today, so on core these routes answer the library's
503 already.

## Rollback

Unset `ESHU_API_AUTH_COMPUTE`, or roll back the image. Unsetting only the
saml_login DSN with the flag on does not roll back: the three routes then
answer the local 503, and a set SAML environment then refuses the boot.
