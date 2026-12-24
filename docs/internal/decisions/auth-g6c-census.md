# Auth G6c census — provider-config reads (3 operations)

**Status** — Living P0 record. This record observes the flag-gated G6c
library lane (`eshu-hq/eshu-api#600`, auth-G6c L1). The code lands dark:
it authorizes no enablement. Live enablement on ops-qa is the separate L2
leaf. Any lane move after this census must diff against this table and
update it in the same change.

**Baseline identity** — branch `drive/600-g6c-l1-provider-read`, rebased
onto the auth-G6a leaf (`eshu-hq/eshu-api#594`, `d14cd6c`), which sits on
the auth-G6b leaf (`eshu-hq/eshu-api#597`) and the behavior-neutral G6/G7
seam leaf (`eshu-hq/eshu-api#593`, tip `5b91db1`), all on `origin/main
51ed0bf` ("Merge pull request #612", the six G6/G7 pool kinds of
`eshu-hq/eshu-api#592`). Pinned library `go/coreserve
v0.3.0`, whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261129140621-f0b5ae9a3661`. Every
`core:` reference below is a path inside that pinned module.

**Ruling** — the G6/G7 arbiter ruling (on top of the G3..G7 wave ruling
and its sealed-column addendum): six privilege classes; G6c is
`provider_read`, role `eshu_api_authlib_provider_read`, SELECT only, the
`sealed_secret` ciphertext column included, which it never opens; one mux
per privilege class with no fork (the chain on the session and audit
pools, the handlers on the provider_read pool); the G4 audit decorator
over the AUDIT pool, unchanged; the G6c reads take the read lane, not the
write lane; the DSN unset answers the G1 local 503 and never the relay;
the 4s budget is not raised; no post-processing of library bytes
(ADR-0002 N1).

## Census scope

| # | Operation | Library handler (core) | Store SQL (core) | Legacy lane (flag off) |
| --- | --- | --- | --- | --- |
| #177 | `GET /api/v0/auth/admin/provider-configs` | `ReadHandler.handleList`, `query/admin/provider/config/reads.go:32` | `selectProviderConfigsQuery`, `storage/postgres/identity_provider_config_reads.go:51` | Leaf B wave gate (`api/leafb_wave.go:84`) |
| #178 | `GET /api/v0/auth/admin/provider-configs/{provider_config_id}` | `ReadHandler.handleGet`, `reads.go:33` | `selectProviderConfigDetailQuery`, `identity_provider_config_reads.go:29` | Leaf B wave gate (`api/leafb_wave.go:85`) |
| #179 | `GET /api/v0/auth/admin/provider-configs/{provider_config_id}/revisions` | `ReadHandler.handleListRevisions`, `reads.go:34` | `selectProviderConfigRevisionsQuery`, `identity_provider_config_reads.go:73` | Leaf B wave gate (`api/leafb_wave.go:86`) |

The handler is built by `BuildAuthWiring` as `AdminProviderConfigReads`
(`core: internal/core/auth/wiring.go:242`) over the wiring database, the
provider_read pool here. The list adapter also synthesizes env-only
entries (`core: internal/core/auth/adapters_provider_reads.go:127-175`):
for every provider in `ESHU_SAML_PROVIDERS_JSON` not already listed it
runs `selectActiveSAMLProviderConfigQuery`
(`core: internal/storage/postgres/identity_saml_sql.go:90`, called at
`identity_saml.go:67`), which joins `tenants`. Env OIDC providers are
synthesized from memory, with no query.

Each pattern also carries its trailing-slash twin, a subtree pattern. The
wave golden `api/testdata/route_table_auth_g6c.golden` pins all nine
probes; the shared `api/testdata/route_table.golden` is byte-identical.
The other eight Leaf B gated reads and every provider-config write stay
on their legacy lanes (`TestAuthG6cFlagOnMountsNoOtherRoute`,
`TestAuthG6G7NoRouteInTwoWaves`). G3 never serves these three: with the
flag on and no G6c mux they answer the G1 local 503
(`TestAuthG3ProviderConfigReadsStayRelayed`, and the provider-config leg
of `TestFixture_AuthG3Differential`).

## The lanes (definitions)

- **Flag OFF (default)** — the legacy lane, unchanged. `authG6Seam`
  (`api/auth_g6_seam.go:101`) hands the Leaf B gated chain back untouched
  (`TestAuthG6cFlagOffKeepsLegacyLanes`).
- **Flag ON, G6c mux wired** — `serveAuthG6Routed`
  (`api/auth_g6_seam.go:119-123`) sends the three reads to the shared read
  lane `serveAuthLibraryLocal` (`api/auth_library_lane.go:25`), not the
  write lane the other G6 classes take: a status-only observer, no
  capture, no re-encoding, no body or query read, under the G2 request
  budget (`TestAuthG6cReadsTakeTheReadLane`,
  `TestAuthG6cFlagOnServesLibraryVerbatim`). Nothing relays to core.
- **Flag ON, no G6c mux** — the provider_read DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503 (`backend_unavailable`,
  `eshu-api: auth compute store is not configured`, no `Retry-After`),
  never the relay (`TestAuthG6cFlagOnUnconfiguredAnswersG1Local503`).

The seam sits at the one registration site, the Leaf B wave-gated loop
(`api/router.go:109`); `api/leafb_wave.go` is a data table pinned by
`TestLeafBWaveFrozen` and is not edited.

## Boot wiring

Flag ON with `ESHU_API_AUTH_PROVIDER_READ_DSN`, `ESHU_API_AUTH_SESSION_DSN`,
`ESHU_API_AUTH_AUDIT_DSN`, and an enforcement source
(`cmd/eshu-api/auth_g6c_boot.go`, `cmd/eshu-api/auth_mux_build.go`):

1. The G2 step's shared chain (cookie resolve and scoped tokens over the
   session pool, the counted appender over the audit pool), reused
   unchanged. The session role is not widened.
2. `GovernanceAudit`: the G4 decorator (`authG4AuditStore`,
   `cmd/eshu-api/auth_g4_audit.go`, unchanged) around a
   `NewGovernanceAuditStore` over the AUDIT pool, as every later wave
   wires it. The three reads never call it.
3. `BuildAuthWiring` over the provider_read pool, then one
   `NewCoreServeMux` with that wiring.
4. `RegisterDBStats` and the connect-failure rows for
   `auth_library_provider_read` (`TestAuthG6cBootRegistersPoolStats`).

Any precondition absent mounts nothing and logs one WARN,
`auth-G6c routes are not mounted: ...`, with `flag` and `absent` (the
provider_read DSN, the G2 DSNs, then `ESHU_API_KEY` when no enforcement
source is set; never a value), naming the three routes from
`api.AuthG6cRoutes` (`TestAuthG6cBootWithoutPoolMountsNothing`,
`TestAuthG6cUnmountedWarnNamesExactlyTheSeamRoutes`). The wiring info
line carries `auth_g6c_mounted`.

## Credential classes (observed)

All answers below are equal on the dest and the owner-backed reference
(`TestFixture_AuthG6cDifferential`: every class on every spelling, equal
status, observable headers, body, and audit rows; the dest core origin
counted zero calls, and the flag-off positive control reached it).

| Credential | list (#177) | detail (#178) | revisions (#179) |
| --- | --- | --- | --- |
| none, expired or revoked or junk cookie, expired scoped token, unknown Bearer | 401, one `read_authorization` denial row | 401, one row | 401, one row |
| shared key (with or without `?tenant_id=`) | 403 `admin tenant scope is required` | 403 | 403 |
| tenant-admin cookie (all-scope session) | 200, own tenant's live configs | 200 own config; 404 `provider config ...` for a tombstoned, unknown, or other tenant's id | 200 own config; 200 `{"revisions":[]}` for another tenant's id |
| non-admin cookie (narrow grant), valid scoped token | 403 `permission_denied` (handler), no row | 403, no row | 403, no row |
| cross-tenant admin cookie, with or without `?tenant_id=` of the other tenant | 200, its own tenant only | as the tenant admin, mirrored | as the tenant admin, mirrored |

- **Twins** — an admin cookie or the shared key gets the library mux
  `404 page not found`; a narrow cookie or a scoped token gets the
  route-policy 403 with one `read_authorization` row.
- **Cross-tenant non-disclosure** — no `t-xtn` identifier reaches a
  `t-active` admin and no `t-active` identifier reaches a `t-xtn` admin on
  any spelling, whatever the query names. The revisions read of another
  tenant's id answers an empty 200, not a 404: library behavior, identical
  on core, and it discloses nothing.
- **Store down** (`TestFixture_AuthG6cStoreDown`) — every dest pool and
  the reference on `127.0.0.1:1`: equal answers, never 200, no core
  fallback. With only the provider_read pool down the chain still
  resolves and the tenant admin gets the library's store-failure 5xx; no
  answer carries the pool address or the role name.

## The sealed column

The list and detail SQL select `identity_provider_config_revisions.sealed_secret`
(the ESK1 envelope text) and `configuration`. The library derives three
values in Go and returns only them: `has_secret`, `secret_fingerprint`
(the first 8 hex of the SHA-256 of the envelope text,
`identity_provider_config_reads.go:303`), and `key_id` (the envelope's
key segment, `identity_provider_config_reads.go:314`, absent for a
non-ESK1 envelope). It never opens the envelope and never returns it; the
revisions SQL selects `(sealed_secret IS NOT NULL)` only.
`TestFixture_AuthG6cSealedSecretNeverInResponse` recomputes the derived
values from the seeded envelopes and proves no response carries any
envelope byte (the ciphertext canary, its nonce, or the `ESK1.` prefix).
`configuration` is non-secret and returned verbatim, as on core.

## Grants (fixture-derived, fixture-proven)

The fixture is the source: `authG6cProviderReadGrants`
(`cmd/eshu-api/auth_g6c_fixture_db_test.go`). The L0a role census must
reproduce it column for column.

| Table | SELECT columns |
| --- | --- |
| `identity_provider_configs` | `provider_config_id, tenant_id, provider_kind, status, active_revision_id, created_at, updated_at, tombstoned_at, display_label, brand_preset` |
| `identity_provider_config_revisions` | `provider_config_id, revision_id, status, sealed_secret, configuration, created_at, activated_at, superseded_at` |
| `tenants` | `tenant_id, status, tombstoned_at` |

No `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, `REFERENCES` or `TRIGGER`
anywhere, nothing on `governance_audit_events`, no role membership.

- `TestAuthG6cRouteSQLMatchesPinnedModule` (no database) re-reads the
  pinned module and requires the four statements the fixture runs to be
  byte-identical to the library constants.
- `TestFixture_AuthG6cNegativeGrants` runs each statement under the role
  and refuses (`42501`) every hash, handle, and dedup column of the
  granted tables (`provider_key_hash`, `issuer_hash`, `metadata_url_hash`,
  `entity_id_hash`, `client_id_hash`, `credential_handle`,
  `duplicate_of_provider_config_id`, `configuration_hash`,
  `metadata_hash`, `metadata_handle`, the tenant display handle and
  policy hashes), `SELECT *` on the three tables, and the audit, session,
  token, local credential, MFA, bootstrap, workspace, user, and group
  mapping tables.
- `TestFixture_AuthG6cCannotWrite` refuses every write on every table of
  the pinned schema and finds no non-SELECT privilege in the catalog.

**Deviation from the ruling's list (recorded):** the ruling lists the two
provider-config tables only. The `tenants` line is added for the env-only
SAML synthesis lookup above. The negative-grants fixture revokes it and
shows the lookup refused, so the two-table list alone is short whenever
`ESHU_SAML_PROVIDERS_JSON` names a provider. The other deviation is
none: the provider-config columns are the ruling's list verbatim.

**Amended at coreserve v0.9.22 (core #12774 provider branding, bounded
pagination).** The list and detail reads now select `c.display_label`
and `c.brand_preset` (core migration 499), so the role gains `SELECT
(display_label, brand_preset)` on `identity_provider_configs`, beyond
the ruling's list. The list read is now `LIMIT $2 OFFSET $3` and the
revisions read `LIMIT $3 OFFSET $4` (bind values in `authG6cRouteSQL`:
limit 100, offset 0). Before the change the G6c lane failed
`TestAuthG6cRouteSQLMatchesPinnedModule` and the list and detail legs
answered 500. **Grant before deploy (ops-qa):** `GRANT SELECT
(display_label, brand_preset) ON identity_provider_configs TO
eshu_api_authlib_provider_read`.

## Audit and telemetry

- **No audit rows** (ruling section 7) — `TestFixture_AuthG6cNoAuditRows`:
  a 200 appends nothing on either side, and the only rows any leg appends
  are the chain's own `read_authorization` denial rows, equal to the
  reference. The audit table holds no row after the run.
- **Logs, spans, metrics** — `TestFixture_AuthG6cRequestLogNeverCarriesBodyQueryOrSecrets`
  boots the real library with an in-memory span exporter and the JSON
  request, boot, and library logs, with canaries in the seeded
  `sealed_secret` and `configuration` columns, the query, the body, and
  the request headers (a custom header, `Referer`, a bearer token, and a
  session cookie). No log line, span, or `/metrics` series carries any of
  them, and each request logs exactly one request line. The api-level
  `TestAuthG6cRequestLogNeverCarriesBodyQueryOrSecrets` proves the lane
  never reads the body or the query.
- Dispatch: `local_ok` for any library answer except a 503, `local_503`
  (or `local_retryable_503` with `Retry-After`) for a library 503, the
  expired budget (`TestAuthG6cBudgetExpiryAnswersLaneRetryable503`), and
  the unconfigured lane; never a core outcome.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_provider_read"}`
  and its nine connect-failure rows, only when G6c is mounted. Flag-off
  `/metrics` is the base golden byte for byte
  (`api/testdata/metrics_flag_off.golden` unchanged). See
  `docs/telemetry.md`.

## Mutation proofs

Each mutation was applied to a scratch copy and run against the pinned
PostgreSQL 18.7 image; each turned fixtures red:

| Mutation | Red fixtures |
| --- | --- |
| drop `sealed_secret` from the revisions grant | `Differential` (list 500 vs 200), `NegativeGrants`, `NoAuditRows`, `SealedSecretNeverInResponse` |
| wire the G6c handlers on the session pool | `Differential`, `NoAuditRows`, `SealedSecretNeverInResponse` |
| wrap the mux so every served read appends one audit row through the wiring store | `Differential`, `NoAuditRows`, `SealedSecretNeverInResponse` |

## Disclosed divergences

- **Request budget** — the G6c reads run under `api.AuthG2RequestBudget`
  (4s) with the read lane's retryable 503, the recorded N1 deviation of
  `docs/internal/decisions/auth-g2-census.md`, unchanged.
- **Telemetry** — OFF `core_ok` vs ON `local_ok`; ON adds no core latency.
- **Pool budget** — the provider_read pool is the #592 budget: 2
  connections per replica at the default.
- **Credential-less traffic writes audit rows** — as on G2: flag on,
  every credential-less or route-policy-denied request appends one row
  through the 2-connection audit pool.
- **Not driven end to end** — the fixture sets no `ESHU_SAML_PROVIDERS_JSON`,
  so the env-only SAML synthesis is proven at the SQL level under the role
  (`NegativeGrants`), not through the library.

## Upstream asks (not eshu-api scope)

- A ciphertext-free provider-config fingerprint read: the admin view needs
  only `has_secret`, `secret_fingerprint`, and `key_id`, yet the library
  selects the whole envelope to derive them. A stored fingerprint and key
  id (or a SQL-side `sha256`) would let this role drop `sealed_secret`.
- A revisions read that answers 404 for another tenant's id, matching the
  detail read.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g6c_wave_test.go`, `api/auth_g6c_lane_test.go` (`TestAuthG6c*`), `TestRouteTableGolden`, `TestAuthWaveRouteTableGoldens/g6c` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g6c_boot_test.go`, `TestAuthG6cRouteSQLMatchesPinnedModule` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g6c_fixture_test.go` (`Differential`, `NoAuditRows`, `SealedSecretNeverInResponse`, `StoreDown`), `auth_g6c_fixture_grants_test.go` (`NegativeGrants`, `CannotWrite`), `auth_g6c_fixture_logs_test.go` (`RequestLogNeverCarriesBodyQueryOrSecrets`) | the `auth-g6c-fixtures` job, the pinned PostgreSQL 18.7 under `-race`, fails on any skip |

The fixture builds on the G2 fixture (the same pinned core migrations,
applied verbatim from the module cache) and adds the provider_read role,
suffixed per run so reruns on one cluster never collide.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no provider_read DSN, an image at or
past this change turns the three reads that relay to core today into
permanent local 503s (and logs the boot WARN). The provider_read role,
secret, and DSN (L0a) must be live on ops-qa before an image at or past
this merge rolls there, and the image bump sets the DSN in the same
change. `cmd/eshu-api-l2-preflight` fails a flag-on render without it.

## L2 checklist (enablement leaf)

- Owner sign-off: the first satellite role that reads `sealed_secret`.
- The provider_read DSN (primary-pinned) and both G2 DSNs set in the same
  change that rolls an image at or past this commit with the flag on.
- The L0a grants applied and diffed against `authG6cProviderReadGrants`,
  the `tenants` line included.
- A fresh primary connection census (ruling section 8).

## Rollback

Unsetting the provider_read DSN does not restore service: with the flag
on, the three reads then answer the local 503. The only rollback to a
working lane is unsetting `ESHU_API_AUTH_COMPUTE`, which also reverts
every other wave. Flag off returns the legacy lanes byte for byte. No data
migration is involved: the lane writes only denial audit rows, as core
does.
