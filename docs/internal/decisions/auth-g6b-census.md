# Auth G6b census — provider-config writes (4 operations)

**Status** — Living P0 record. This record observes the flag-gated G6b
library lane (`eshu-hq/eshu-api#597`, auth-G6b L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/597-g6b-l1-provider-write`, on top
of the behavior-neutral G6/G7 seams (`api/auth_g6_seam.go`,
`api/auth_g7_seam.go`) and the six G6/G7 pool kinds of
`eshu-hq/eshu-api#592`. Pinned library `go/coreserve v0.3.0`, whose
`go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the auth-G6/G7 arbiter ruling (on top of the G3, G4 and G5
rulings): six privilege classes; G6b is the four provider-config writes on
their own `provider_write` pool and role, which seals with the DEK but
never SELECTs `sealed_secret`; one mux per privilege class with no fork
(the chain on the session and audit pools, the handlers on the
provider_write pool); the G4 audit decorator over the AUDIT pool,
unchanged; the G4 write lane (`serveAuthLibraryWrite`), unchanged, with
the 4s budget not raised; the DSN unset answers the G1 local 503 and
never the relay; no serialization in eshu-api. Enable (#343) and
test-connection (#345) share the loop but are G6d (they open the sealed
secret and call the IdP); the three GET reads are G6c.

## Census scope

| # | Operation | Library handler (core) | Store (core) |
| --- | --- | --- | --- |
| #340 | `POST /api/v0/auth/admin/provider-configs` | `internal/query/admin/provider/config/mutations.go:90,158` `handleCreate` (capability `identity_admin.provider_config_create`) | `internal/storage/postgres/identity_provider_config_writes.go:43` `CreateProviderConfig` |
| #341 | `POST .../provider-configs/{provider_config_id}` | `mutations.go:91,224` `handleUpdate` | `identity_provider_config_writes.go:149` `UpdateProviderConfig` |
| #344 | `POST .../provider-configs/{provider_config_id}/revert` | `mutations.go:92,286` `handleRevert` | `identity_provider_config_writes.go:280` `RevertProviderConfig` |
| #342 | `POST .../provider-configs/{provider_config_id}/disable` | `mutations.go:94,339` `handleDisable` | `identity_provider_config_status_writes.go:108` `DisableProviderConfig` |

The store is reached through `internal/core/auth/adapters_provider_mutations.go:86,113,138,178`,
which refuses an environment-managed id first (`:79-80`, process-local,
`ErrAdminProviderConfigManagedByEnvironment`, 400). Create and update seal
the client secret or SP signing material with the DEK before SQL
(`identity_provider_config_writes_helpers.go:14-36`, AAD
`eshu:provider-secret:v1|<provider_config_id>|<revision_id>`).

The wave golden `api/testdata/route_table_auth_g6b.golden` pins 12
probes (the four routes, each slash twin, and the unmatched `probe`
spellings); the shared `api/testdata/route_table.golden` is
byte-identical. The seam's own list is `api.AuthG6bRoutes()`; the boot
WARN names the routes from it. No pattern is in two waves
(`TestAuthG6G7NoRouteInTwoWaves`).

## The lanes

- **Flag OFF (default)** — every spelling keeps its legacy lane byte for
  byte (`TestAuthG6bFlagOffKeepsLegacyLanes`).
- **Flag ON, G6b mux wired** — the G6 seam sends the four patterns to the
  provider_write library mux (`buildAuthG6b`,
  `cmd/eshu-api/auth_g6b_boot.go`) through `serveAuthLibraryWrite`
  (`api/auth_g4_budget.go`, unchanged). The lane never reads the request
  body, which carries `client_secret` or `sp_private_key`; the library's
  bytes are served verbatim (`TestAuthG6bFlagOnServesLibraryVerbatim`).
  Nothing relays to core.
- **Flag ON, no G6b mux** — the provider_write DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503, never the relay
  (`TestAuthG6bFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G6b routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG6bBootWithoutPoolMountsNothing`).

All four are writes: a library `2xx` first written after the 4s deadline
passes verbatim (`failure=late_commit`, `TestAuthG6bLate2xxPassesIntact`);
anything else late is the outcome-unknown `503` with no `Retry-After`.

## Boot wiring

Flag ON with `ESHU_API_AUTH_PROVIDER_WRITE_DSN`, the two G2 DSNs, and an
enforcement source (`buildAuthG6b`, after the G2 step builds the chain):
the shared chain unchanged; `NewGovernanceAuditStore` over the **audit**
pool in the G4 decorator (`TestAuthG6bAuditAppendSurvivesExpiredRequest`);
`BuildAuthWiring` over the provider_write pool (`authMuxClass{wave:
"auth-G6b"}`), reading `ESHU_AUTH_SECRET_ENC_KEY` like every wave;
`RegisterDBStats` and the connect-failure rows for
`auth_library_provider_write` (`TestAuthG6bBootRegistersPoolStats`).

## SQL (core `internal/storage/postgres/identity_provider_config_writes_sql.go`)

| Statement | Lines | Used by |
| --- | --- | --- |
| `INSERT INTO identity_provider_configs (15 columns) ... ON CONFLICT (tenant_id, provider_kind, provider_key_hash) WHERE tombstoned_at IS NULL DO NOTHING RETURNING provider_config_id` | `:17-39` | create |
| `INSERT INTO identity_provider_config_revisions (12 columns, sealed_secret and configuration included)` | `:43-58` | create, update |
| `UPDATE identity_provider_configs SET active_revision_id, status = 'draft', updated_at WHERE provider_config_id, tenant_id RETURNING status` | `:82-89` | create, update, revert |
| `SELECT provider_config_id, provider_kind, status, active_revision_id ... WHERE provider_config_id, tenant_id, tombstoned_at IS NULL FOR UPDATE` | `:96-101` | update, revert, disable |
| `UPDATE identity_provider_config_revisions SET status = 'superseded', superseded_at WHERE provider_config_id, revision_id, status = 'active'` | `:107-112` | update, revert |
| `UPDATE identity_provider_config_revisions SET status = 'active', activated_at, superseded_at = NULL WHERE provider_config_id, revision_id` | `:118-124` | revert |
| `SELECT 1 FROM identity_provider_config_revisions WHERE provider_config_id, revision_id` | `:128-133` | revert |
| `UPDATE identity_provider_configs SET status, updated_at WHERE provider_config_id, tenant_id, tombstoned_at IS NULL RETURNING status` | `:137-143` | disable |

No statement selects `sealed_secret` or `configuration`, and none reads
`xmax`.

## Grants (census-derived, fixture-proven)

Role `eshu_api_authlib_provider_write`, column level only, no table-level
privilege, no DELETE, member of no role. 49 column privileges: 29 INSERT,
8 UPDATE, 12 SELECT (43 before coreserve v0.9.22). The single record is
`authG6bProviderWriteGrants` (`cmd/eshu-api/auth_g6b_fixture_db_test.go`).

| Table | INSERT | UPDATE | SELECT |
| --- | --- | --- | --- |
| `identity_provider_configs` | the 17 columns of `insertProviderConfigQuery` (the 15 earlier ones plus `display_label, brand_preset`) | `active_revision_id, status, updated_at, display_label, brand_preset` | `provider_config_id, tenant_id, provider_kind, provider_key_hash, status, active_revision_id, tombstoned_at, display_label, brand_preset` |
| `identity_provider_config_revisions` | the 12 columns of `:45-56` (incl. `sealed_secret`, `configuration`) | `status, activated_at, superseded_at` | `provider_config_id, revision_id, status` |

Nothing on `governance_audit_events` (the audit pool's role appends),
`browser_sessions`, the identity, credential, MFA, token or bootstrap
tables. `TestFixture_AuthG6bNegativeGrants` pins exactly those 49
privileges, reads every census SELECT column, and gets `42501` on every
read of `sealed_secret`, `configuration`, `configuration_hash`,
`metadata_handle`, `credential_handle`, `issuer_hash`, `SELECT *`, any
write outside the census columns, DELETE, TRUNCATE, and the other tables.
`TestFixture_AuthG6bCannotSelectSealedSecret` runs a real create through
the dest, shows the owner sees an `ESK1.` envelope free of the plaintext
and a configuration free of the secret, and the role is refused every
read of either, `RETURNING sealed_secret` included.

### Amended at coreserve v0.9.22 (core #12774 provider branding)

Core migration 499 adds `identity_provider_configs.display_label` and
`brand_preset`. The create INSERT now names both, the row lock
(`selectProviderConfigForUpdateQuery`) selects both, and an update that
carries branding runs `setProviderConfigBrandingQuery`, whose `CASE ...
ELSE display_label` / `ELSE brand_preset` arms read the stored values.
So the role needs INSERT, UPDATE, and SELECT on both columns. Each was
probed on PostgreSQL 18 against the pinned SQL (`EXPLAIN EXECUTE` under
the role; 42501 without the grant). Before the change the G6b lane
failed every create with SQLSTATE 42703 on the old fixture schema, then
42501 on the new one. The create's `ON CONFLICT` now names no arbiter
(`ON CONFLICT DO NOTHING`), so `SELECT (provider_key_hash)` is no longer
read by any G6b statement. It stays granted so an already-provisioned
role is not narrowed by this pin; the census may drop it later.

**Grant before deploy (ops-qa):**

```sql
GRANT INSERT (display_label, brand_preset), UPDATE (display_label, brand_preset),
  SELECT (display_label, brand_preset) ON identity_provider_configs TO eshu_api_authlib_provider_write;
```

### Deviations from the ruling's literal lists

None in the grant set: the fixture found no missing or extra column.
Before coreserve v0.9.22 the ruling's partial-index rule held on the
library's own statement: a sibling role holding the census minus `SELECT
(provider_key_hash)` (an arbiter column) or minus `SELECT (tombstoned_at)`
(the index predicate column) was refused the verbatim create statement
with `42501`. At v0.9.22 the create names no arbiter, so the same
sibling roles are allowed it; `TestFixture_AuthG6bNegativeGrants` now
pins that, and `TestAuthG6bInsertConfigMatchesPinnedModule` keeps the
statement byte-identical to the pinned module. `xmax` is not read, so it
is not granted.

Fixture shape deviations (recorded, not grant changes):

- The contention creates send distinct client-supplied ids with one
  identity key, so the existing-id 500 below never mixes into the burst;
  the minted-id create is covered by `TestFixture_AuthG6bReadYourWrites`.
  A disable x disable leg is added to the ruling's three.
- No `-race` sizing split (the G5 `race_on`/`race_off` files): G6b does
  no bcrypt. Under `-race` each 64-request leg finishes in about 120ms
  on the dest and 200-260ms on the reference.
- The DEK round trip opens the dest-sealed secret through the reference
  mux's own test-connection (#345) against a local discovery-only OIDC
  issuer in the test process, never an external host. The dest never
  serves #345 (G6d).

### Shared files outside the owned list

None. The G6b leaf edits no shared seam, server, router, boot, budget or
G2-G5 file; it appends to `internal/l2preflight`,
`cmd/eshu-api-l2-preflight/main_test.go`, `.github/workflows/ci.yml` and
the lane tests, `CONTRIBUTING.md`, `docs/contributing/README.md`,
`docs/internal/auth-g2-l2-preflight.md`, `docs/telemetry.md` and
`docs/reference/configuration.md`. The G6a and G6c leaves append to the
same lists; the second to merge rebases.

## Audit rows

Every G6b route appends one `idp_config_change` row on every outcome
through the wiring's `GovernanceAudit` (allowed on success, denied with a
reason code on every refusal, `mutations.go:158-222` and siblings). The
differential compares the appended rows on both sides.

## Idempotency and contention

eshu-api adds no mutex, singleflight, advisory lock, queue, dedup cache,
pool of 1, or retry; the provider_write pool runs at its default of 2.
The library's arbiters are the partial unique index
`identity_provider_configs_tenant_kind_key_idx`
(`identity_subjects.go:53-55`) and the config row lock (`:96-101`); lock
order is always config row, then revisions. `TestFixture_AuthG6bContention`
(two dest replicas, separate pools, one database; the reference on its
own database, PostgreSQL 18.7):

| Scenario (2 x 32) | Observed (dest and reference, equal multisets) |
| --- | --- |
| create, one identity key | 200x1 409x63, one config row, one revision |
| revert to one superseded revision | 200x64, exactly one `changed=true`, the target the one active revision |
| update x update | 200x64, one active revision, status draft, 66 revisions (2 seeded + 64) |
| disable | 200x64, status draft |

No 5xx, no `40P01`, `pg_stat_database.deadlocks` 0, no request reaches
core.

**FINDING (fixed upstream at coreserve v0.9.22).** A client-supplied
`provider_config_id` that already exists under another identity key used
to hit the primary key, not the partial-index arbiter, and the library
answered `500` (`failed to write provider config`). Core #12774 made the
create `ON CONFLICT DO NOTHING` with no inference target, so any unique
violation takes the duplicate-key path and both sides answer `409`. The
differential asserts the dest equals the reference on that request
(`existing_id_other_key_409` in `g6bEdgeCases`).

## Telemetry

- Dispatch outcomes are the G4 write set (`local_ok`, `local_503`,
  `local_unknown_outcome_503`); never a core outcome.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_provider_write"}`
  and its nine connect-failure rows.
- Boot: `auth_g6b_mounted` on the library wiring line; the unmounted WARN.
- No body, query, `client_secret`, `sp_private_key`, bearer, cookie or
  CSRF value reaches the request log line, spans or metrics:
  `TestAuthG6bRequestLogNeverCarriesBodyQueryOrSecrets` (canary lane
  test) and `TestFixture_AuthG6bRealLibraryLogsCarryNoSecrets` (the real
  library with a recording tracer, the request log, the library logs and
  `GET /metrics` on success, 400, 401, 409 and 500 legs; since v0.9.22
the 500 leg is forced by an owner-installed trigger that raises on one
fixed `provider_config_id`, because the existing-id create now answers
409). The library's
  store-failure line (`admin provider config write failed`) logs through
  the process default `slog` logger, not the eshu-api JSON logger, with
  the driver error text (no secret; the fixture routes the default into
  its sink to check it).
- Flag-off `/metrics` is the base golden byte for byte.

## Upstream asks (record only)

Write-time URL validation and an SSRF-safe client (G6d); a detached audit context in
the library; the store-failure line on an injected logger rather than the
`slog` default.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g6b_wave_test.go`, `api/auth_g6b_lane_test.go`, `TestAuthWaveRouteTableGoldens/g6b` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g6b_boot_test.go` | every `lanes / test` and `race` run |
| `TestFixture_AuthG6b{Differential,StoreDown,NegativeGrants,CannotSelectSealedSecret,Contention,ReadYourWrites,SealedSecretRoundTrip,RealLibraryLogsCarryNoSecrets}` | the `auth-g6b-fixtures` job, PostgreSQL 18.7 (pinned digest) under `-race`, fails on any skip |

Mutations (scratch copies, each run against the fixture, not committed):
the wiring's audit store built over the provider_write pool (audit rows
differ), the wiring DB swapped to the session pool (500 where the
reference answers 200), and `SELECT (provider_key_hash)` dropped from the
role (500 where the reference answers 200): each turns
`TestFixture_AuthG6bDifferential` red.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no provider_write DSN, an image at or
past this change turns the four routes that relay to core today into
permanent local 503s: an admin can no longer create, update, revert or
disable an IdP configuration. The provider_write role, secret, and DSN
(L0a) must be live on ops-qa before such an image rolls there, and the
image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without
`ESHU_API_AUTH_PROVIDER_WRITE_DSN` (presence only; the boot's pool pin
enforces `target_session_attrs=read-write`).

## Rollback

Unset `ESHU_API_AUTH_COMPUTE`, or roll back the image. Unsetting only the
provider_write DSN with the flag on does not roll back: the four routes
then answer the local 503.
