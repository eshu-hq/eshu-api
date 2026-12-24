# Auth G6d census — provider-config enable and test-connection (2 operations)

**Status** — Living P0 record. This record observes the flag-gated G6d
library lane (`eshu-hq/eshu-api#603`, auth-G6d L1). The code lands dark:
it authorizes no enablement. The live L2 roll is gated on
`eshu-hq/eshu-api#484` (see [Egress and SSRF](#egress-and-ssrf)). Any lane
move after this census must diff against this table and update it in the
same change.

**Baseline identity** — branch `drive/603-g6d-l1-provider-probe`, on top
of the behavior-neutral G6/G7 seams (`api/auth_g6_seam.go`,
`api/auth_g7_seam.go`), the six G6/G7 pool kinds of `eshu-hq/eshu-api#592`,
and the merged G6a (`#594`), G6b (`#597`) and G6c (`#600`) L1 leaves
(rebased onto `origin/main` 4e3aea1). Pinned library
`go/coreserve v0.6.2` (re-pinned from v0.6.0 by `eshu-hq/eshu-api#611`),
whose `go.mod` pins the core module
`github.com/eshu-hq/eshu/go v0.0.0-20261202023614-8b87ff529ab3`. Every
`core:` reference below is a path under `internal/` inside that pinned
module. v0.5.0 carried the #603 arbiter ruling's upstream prerequisite
(1a): the injectable `Deps.ProbeHTTPClient` threaded through all three
testers, with write-time URL validation in
`query/admin/provider/config/build.go`. (v0.4.1, not v0.4.0: the v0.4.0
tag's sumdb record was poisoned by an earlier same-named tag, so per Go
convention the release shipped under a new version at identical content;
the v0.4.1 zip was byte-verified against the merge commit before sumdb
recorded it.)

**Ruling** — the auth-G6/G7 arbiter ruling (on top of the G3, G4 and G5
rulings): six privilege classes; G6d is enable (#343) and test-connection
(#345) on their own `provider_probe` pool and role, which reads
`sealed_secret`, opens it with the DEK, and calls the IdP; one mux per
privilege class with no fork (the chain on the session and audit pools,
the handlers on the provider_probe pool); the G4 audit decorator over the
AUDIT pool, unchanged; the G4 write lane (`serveAuthLibraryWrite`),
unchanged, with the 4s budget not raised; the DSN unset answers the G1
local 503 and never the relay; no limiter, cache, retry or serialization
in eshu-api (ruling N1, "Will not"). For G6d only, the #603 arbiter ruling
supersedes N1's "no URL filtering in eshu-api": G6d gets a fail-closed
two-layer SSRF guard (an upstream injectable probe client plus an
eshu-api guarded DialContext), with the #484 egress policy a live-roll
blocker enforced by l2preflight (see [Egress and SSRF]). Create, update,
revert and disable share the provider-config loop but are G6b; the three
GET reads are G6c.

## Census scope

| # | Operation | Library handler (core) | Store and probe (core) |
| --- | --- | --- | --- |
| #343 | `POST /api/v0/auth/admin/provider-configs/{provider_config_id}/enable` | `query/admin/provider/config/mutations.go:93,335` `handleEnable` into `handleStatusChange` `:358-418` (capability `identity_admin.provider_config_enable`): the connection test re-run synchronously `:383-394`, the login-readiness read `:428-440`, then `EnableProviderConfig` with the tested revision `:401` | `storage/postgres/identity_provider_config_status_writes.go:30-104` `EnableProviderConfig` (row lock, tested-revision compare, status flip) |
| #345 | `POST .../provider-configs/{provider_config_id}/test-connection` | `mutations.go:95,442-480` `handleTestConnection` (capability `identity_admin.provider_config_test_connection`); a tester error is `tracing.WriteServerFailure` 500 `:465` | `core/auth/adapters_provider_mutations.go:255-302` `TestProviderConnection` |

`TestProviderConnection` reads the active revision's ciphertext and
configuration (`GetProviderConfigConnectionTestMaterial`), then hands it
to the protocol tester, each of which calls the IdP first and opens the
envelope second (AAD `eshu:provider-secret:v1|<provider_config_id>|<revision_id>`):

- OIDC: `oidclogin/provider_connection_test_probe.go`, discovery through
  `oidc.NewProvider(ctx, issuer)` on the wiring's injected probe client
  via `oidc.ClientContext` (a nil probe fails the tester closed), open
  after discovery.
- SAML: `samlauth/provider_connection_test_probe.go`, a `metadata_url`
  GET through the same injected probe client when no inline
  `metadata_xml` (a 5 MiB body cap), open after the fetch. Inline
  `metadata_xml` stays offline-capable with a nil probe.
- GitHub: `githublogin/provider_connection_test_probe.go`, a GET of the
  API root through the same injected probe client, open after the GET.

Every outbound request carries the request context, so the lane's 4s
deadline cancels it. IdP bytes cross exactly three surfaces, stated once
here: (a) the HTTP answers carry fixed library `detail` strings only
(per the probes' fixed Details), never IdP bytes; (b) internal errors DO
carry IdP bytes — go-oidc discovery errors quote the response body, and
SAML metadata fetches accept up to 5 MiB — but the three testers discard
them, returning a fixed Detail with a nil error; (c) the only
error-to-telemetry path is `handleTestConnection`/`handleStatusChange`
marking adapter, store, or keyring errors on the request span via
`tracing.WriteServerFailure`, and
`TestFixture_AuthG6dRealLibraryLogsCarryNoSecrets` proves the canary
absent from logs, spans, and metrics on every enumerated leg.

The wave golden `api/testdata/route_table_auth_g6d.golden` pins 6 probes
(the two routes, each slash twin, and the unmatched `probe` spellings);
the shared `api/testdata/route_table.golden` is byte-identical. The
seam's own list is `api.AuthG6dRoutes()`; the boot WARN names the routes
from it. No pattern is in two waves (`TestAuthG6G7NoRouteInTwoWaves`).

## The lanes

- **Flag OFF (default)** — every spelling keeps its legacy lane byte for
  byte (`TestAuthG6dFlagOffKeepsLegacyLanes`).
- **Flag ON, G6d mux wired** — the G6 seam sends the two patterns to the
  provider_probe library mux (`buildAuthG6d`,
  `cmd/eshu-api/auth_g6d_boot.go`) through `serveAuthLibraryWrite`
  (`api/auth_g4_budget.go`, unchanged). The lane never reads the request
  body; the library's bytes are served verbatim
  (`TestAuthG6dFlagOnServesLibraryVerbatim`). Nothing relays to core.
- **Flag ON, no G6d mux** — the provider_probe DSN, a G2 DSN, or an
  enforcement source absent: the G1 local 503, never the relay
  (`TestAuthG6dFlagOnUnconfiguredAnswersG1Local503`), and one boot WARN
  `auth-G6d routes are not mounted: ...` with `flag` and `absent`
  (variable names only; `TestAuthG6dBootWithoutPoolMountsNothing`).

Both routes take the write lane. Enable is a committed status write, so
**enable serves a late answer by the write lane rule**: a library `2xx`
first written after the 4s deadline passes verbatim
(`failure=late_commit`, `TestAuthG6dLate2xxPassesIntact`); anything else
late is the outcome-unknown `503` with no `Retry-After`. Test-connection
writes no row but appends an audit row and calls the IdP, and rides the
same lane.

## Boot wiring

Flag ON with `ESHU_API_AUTH_PROVIDER_PROBE_DSN`, the two G2 DSNs, and an
enforcement source (`buildAuthG6d`, after the G2 step builds the chain):
the shared chain unchanged; `NewGovernanceAuditStore` over the **audit**
pool in the G4 decorator (`TestAuthG6dAuditAppendSurvivesExpiredRequest`);
`BuildAuthWiring` over the provider_probe pool (`authMuxClass{wave:
"auth-G6d"}`), reading `ESHU_AUTH_SECRET_ENC_KEY` through `in.getenv` like
every wave (core `core/auth/wiring.go` builds the tester over the wiring
DB, keyring, and the injected `ProbeHTTPClient`); the G6d probe client is
the strict `internal/idpegress` guarded client, and the mux does not mount
without it (`TestAuthG6dBootRefusesWithoutGuard`); `RegisterDBStats` and
the connect-failure rows for `auth_library_provider_probe`
(`TestAuthG6dBootRegistersPoolStats`).

## SQL

| Statement | Core file:line | Used by |
| --- | --- | --- |
| `SELECT c.provider_kind, r.revision_id, r.sealed_secret, r.configuration FROM identity_provider_configs c JOIN identity_provider_config_revisions r ON r.provider_config_id = c.provider_config_id AND r.revision_id = c.active_revision_id WHERE c.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL` | `storage/postgres/identity_provider_config_reads.go:92-102` | both (the probe material) |
| `SELECT c.provider_config_id, c.tenant_id, c.provider_kind, c.status, c.active_revision_id, c.created_at, c.updated_at, r.sealed_secret, r.configuration FROM identity_provider_configs c LEFT JOIN identity_provider_config_revisions r ON ... WHERE c.provider_config_id = $1 AND c.tenant_id = $2 AND c.tombstoned_at IS NULL` | `identity_provider_config_reads.go:29-44` | enable (login readiness; fails open on error) |
| `SELECT provider_config_id, provider_kind, status, active_revision_id FROM identity_provider_configs WHERE provider_config_id = $1 AND tenant_id = $2 AND tombstoned_at IS NULL FOR UPDATE` | `identity_provider_config_writes_sql.go:96-101` | enable |
| `UPDATE identity_provider_configs SET status = $3, updated_at = $4 WHERE provider_config_id = $1 AND tenant_id = $2 AND tombstoned_at IS NULL RETURNING status` | `identity_provider_config_writes_sql.go:137-143` | enable |

No statement inserts, touches a revision row, reads `xmax`, or reads
`tenants` (the env-only SAML synthesis that made G6c grant
`tenants` runs only on the list read, which G6d never serves).
`TestFixture_AuthG6dNegativeGrants` runs all four statements verbatim
under the role.

## Grants (census-derived, fixture-proven)

Role `eshu_api_authlib_provider_probe`, column level only, no table-level
privilege, no INSERT, no DELETE, member of no role. 16 column privileges:
14 SELECT, 2 UPDATE (14 before coreserve v0.9.22). The single record is `authG6dProviderProbeGrants`
(`cmd/eshu-api/auth_g6d_fixture_db_test.go`).

| Table | SELECT | UPDATE |
| --- | --- | --- |
| `identity_provider_configs` | `provider_config_id, tenant_id, provider_kind, status, active_revision_id, created_at, updated_at, tombstoned_at, display_label, brand_preset` | `status, updated_at` (the status flip; also what the `FOR UPDATE` lock needs) |
| `identity_provider_config_revisions` | `provider_config_id, revision_id, sealed_secret, configuration` | none |

Nothing on `governance_audit_events` (the audit pool's role appends),
`browser_sessions`, `tenants`, the identity, credential, MFA, token or
bootstrap tables. `TestFixture_AuthG6dNegativeGrants` pins exactly those
16 privileges, reads every census SELECT column (`sealed_secret`
included), runs the four library statements, and gets `42501` on every
read of the hash, handle and dedup columns, the four trimmed revision
columns (`status`, `created_at`, `activated_at`, `superseded_at`),
`SELECT *`, any INSERT, any UPDATE of a revision or of a config column
outside `status, updated_at`, DELETE, TRUNCATE, and the other tables.
Sibling roles prove the load-bearing grants: without
`SELECT (sealed_secret)` the material read is refused, without
`SELECT (configuration)` the material read is refused, and without
`UPDATE (status)` the status flip is refused.

### Amended at coreserve v0.9.22 (core #12774 provider branding)

The enable login-readiness detail read (`selectProviderConfigDetailQuery`)
and the enable row lock (`selectProviderConfigForUpdateQuery`) now also
select `display_label` and `brand_preset` (core migration 499), so the
role gains `SELECT (display_label, brand_preset)` on
`identity_provider_configs`; probed on PostgreSQL 18 against the pinned
SQL (42501 without it). Before the change the G6d lane failed every seed
create. **Grant before deploy (ops-qa):** `GRANT SELECT (display_label,
brand_preset) ON identity_provider_configs TO
eshu_api_authlib_provider_probe`.

### Deviations from the ruling's literal lists

One deliberate trim from the ruling's literal `provider_read` SELECT set
(provider_probe only): the role drops the four revision columns no G6d
statement reads — `status`, `created_at`, `activated_at`,
`superseded_at` on `identity_provider_config_revisions` — under least
privilege, and the fixture proves each trimmed column refused with
`42501`. G6c's `provider_read` and the L0a census are untouched by this
trim; the ruling's literal list still describes them. Otherwise the grant
set is the ruling's `provider_read` SELECT set plus
`UPDATE (status, updated_at)` on `identity_provider_configs`, and the
PostgreSQL 18.7 fixture found no missing column.

Fixture shape deviations (recorded, not grant changes):

- Seeding: the G6d configs are created through the library's own create
  route on an owner-backed reference mux, so each `sealed_secret` is a
  real envelope under the fixture DEK and the AAD of its minted revision.
- Contention, enable vs update: the split between enable `200` and `409`
  depends on the interleaving, so the leg holds both sides to the same
  invariants (every update `200` with a new revision, every enable `200`
  or `409`, one active revision at the end, no `5xx`) instead of equal
  status multisets. The deterministic stale case is its own fixture
  (`TestFixture_AuthG6dEnableRejectsStaleRevision`). The updates run on a
  dest that mounts G6b beside G6d, as one image does.
- No `-race` sizing split: G6d does no bcrypt.

### Shared files outside the owned list

One shared file is edited, as the ruling authorizes: `auth_mux_build.go`
gains the `authMuxClass.probeClient` field, which `buildAuthLibraryMux`
hands to `coreserve.AuthWiringDeps.ProbeHTTPClient`. Every other wave
leaves it nil, so no other wave's wiring changes behavior (a nil probe
only disables the provider-config connection tester, which no other wave
serves). None of the shared seam, server, router, boot, budget, or G2-G6c
files is otherwise edited. The leaf does not add a `flagDSNs` presence row: the merged
eshu-hq/eshu-api#619 egress gate already fails a flag-on render that
sets `ESHU_API_AUTH_PROVIDER_PROBE_DSN` without a selecting egress
`NetworkPolicy`, which is exactly this leaf's machine-checkable
requirement, so this leaf reuses it instead of duplicating it and
leaves provider_probe in the names-test pending set. The leaf pins the
compliant shape (probe DSN plus a selecting deny policy) in
`cmd/eshu-api-l2-preflight/main_test.go`, `.github/workflows/ci.yml` and
the lane tests (`ci_classifier_inputs_test.go` slice index
`goSourceLanes[11:]`), `CONTRIBUTING.md` (the eleven PostgreSQL lanes),
`docs/contributing/README.md`, `docs/internal/auth-g2-l2-preflight.md`,
`docs/telemetry.md` and `docs/reference/configuration.md`. G6c merged
first and this leaf rebased onto it, keeping both rows in every list
(provider_probe after provider_read); the G7a leaf appends to the same
lists, and the later PR rebases. The fixtures
reuse the G6b helpers (`g6bDo`, `g6bState`, `diffG6b`,
`authG6bProviderWriteGrants`) read-only.

## Egress and SSRF

**FINDING (decided end state: two layers, neither alone passes).** Both
routes make outbound HTTPS from inside the library to a URL an admin
stored: the OIDC `issuer`, the SAML `metadata_url`, the GitHub
`base_url` or `api_base_url`. Write-time validation (core
`query/admin/provider/config/build.go`, pinned v0.6.2) refuses
non-https URLs, URLs without a host, and URLs with userinfo or a
fragment at create and update time, so only https URLs with hosts reach
the probe.

The #603 arbiter ruling answers the remainder with a fail-closed
two-layer SSRF guard, superseding ruling N1 for G6d only, and neither
layer alone passes. Layer one is a guarded probe client, and it is
BUILT: the upstream `Deps.ProbeHTTPClient` seam (eshu-hq/eshu#11862,
pinned `go/coreserve v0.6.2`) threaded through all three testers, fed by
the strict `internal/idpegress` guarded client this leaf builds at boot
(https only; every A/AAAA record validated against the deny CIDRs
`127.0.0.0/8`, `::1/128`, RFC 1918, `169.254.0.0/16`,
`100.64.0.0/10`, `0.0.0.0/8`, multicast, unspecified, `fe80::/10`,
`fc00::/7`, reserved `240.0.0.0/4`, with `!IsGlobalUnicast` as the
backstop; the dial goes to the validated IP with TLS ServerName on the
original hostname; no proxy; 5 redirects max with per-hop
re-validation). The G6d mux does not mount without the client
(`TestAuthG6dBootRefusesWithoutGuard`), and a guard denial surfaces as
the testers' fixed probe-failure Detail, never IdP or target bytes
(`TestFixture_AuthG6dSSRFGuardDeniesPrivateIdP`). Layer two is enforced
egress, and it is PROVIDED: the merged eshu-hq/eshu-api#619 egress gate
fails any flag-on render that sets `ESHU_API_AUTH_PROVIDER_PROBE_DSN`
without a selecting egress `NetworkPolicy`, so this leaf reuses it
instead of duplicating it (see [Shared files outside the owned list]).

Limiter, cache, retry, and serialization stay out of the lane (ruling
N1, "Will not" — none of them addresses SSRF). The lane's 4s deadline
bounds every outbound call. The fixtures run every probe against an
`httptest` mock IdP inside the test process (an OIDC discovery issuer, a
SAML metadata document signed by a fixture certificate, a GitHub API
root) or the closed port `127.0.0.1:1`, never an external host.

**L2 gate.** The live roll still waits on `eshu-hq/eshu-api#484`: an
egress policy that selects the satellite pod, denies link-local and
cluster-internal ranges, and allows only DNS, Postgres and the named IdP
endpoints, plus deployed mock OIDC, SAML and GitHub IdPs for the L2
proof. Until then the provider_probe DSN must not be set on any
deployment.

## Audit rows

Every G6d route appends one `idp_config_change` row on every outcome
through the wiring's `GovernanceAudit` (test-connection: allowed on a
passing probe, denied on a failing one or an error; enable: allowed on
the status change, denied with a reason code on every refusal,
`mutations.go:358-418,442-480`). The differential compares the appended
rows on both sides, and the audit counter counts them.

## Idempotency and contention

eshu-api adds no mutex, singleflight, advisory lock, queue, dedup cache,
pool of 1, or retry; the provider_probe pool runs at its default of 2.
The library's arbiter is the config row lock (`writes_sql.go:96-101`)
with the tested-revision compare inside it
(`status_writes.go:58-67`); the IdP call runs before the transaction, so
no lock is held across egress. `TestFixture_AuthG6dContention` (two dest
replicas, separate pools, one database, each mounting G6b beside G6d; the
reference on its own database, PostgreSQL 18.7, under `-race`):

| Scenario (2 x 32) | Observed (dest; reference) |
| --- | --- |
| test-connection x test-connection | 200x64 passing probes, no row changed; same |
| enable x enable | 200x64, every answer an active result, config active on one active revision; same |
| enable vs update (32 + 32) | 200x38 409x26 (one run; the split varies); 200x32 409x32. Every update 200, every enable 200 or 409, one active revision |

No 5xx, no `40P01`, `pg_stat_database.deadlocks` 0, no request reaches
core. Each leg took about 115-170ms on the dest and 170-260ms on the reference.

`TestFixture_AuthG6dEnableRejectsStaleRevision` makes the stale case
deterministic: the mock IdP parks enable's discovery request after the
material read, an update commits a new revision, and the released enable
answers `409` on both sides; the next enable activates the new revision.

## Telemetry

- Dispatch outcomes are the G4 write set (`local_ok`, `local_503`,
  `local_unknown_outcome_503`); never a core outcome.
- New tail series: `eshu_api_db_pool_*{pool="auth_library_provider_probe"}`
  and its nine connect-failure rows.
- Boot: `auth_g6d_mounted` and `auth_g6d_egress_guard` (`strict`, or the
  unmounted reason) on the library wiring line; the unmounted WARN (which
  names the guard when the client is what is missing). No new metric
  series: guard denials are visible as the existing denied audit rows.
- No body, query, decrypted provider secret, IdP response, bearer, cookie
  or CSRF value reaches the request log line, spans or metrics:
  `TestAuthG6dRequestLogNeverCarriesBodyQueryOrSecrets` (canary lane
  test) and `TestFixture_AuthG6dRealLibraryLogsCarryNoSecrets` (the real
  library with a recording tracer, the request log, the library logs and
  `GET /metrics`; mock IdP answers carry a canary, including the 404
  bodies go-oidc quotes in its error; passing and failing probes for
  every kind, enable 200 and 400, the chain's 401, and a test-connection
  500 run inside a recorded request span whose failure cause the library
  marks). The IdP calls create no span of their own.
- Flag-off `/metrics` is the base golden byte for byte.

## Upstream asks (record only)

- eshu-hq/eshu#11862: LANDED, carried by pinned `go/coreserve v0.6.2` — the
  injectable probe HTTP client (`Deps.ProbeHTTPClient`) threaded to OIDC
  discovery, the SAML metadata fetch, and the GitHub API-root probe with
  a nil client failing closed, plus write-time URL validation in
  `query/admin/provider/config/build.go` (https only, host required, no
  userinfo, no fragment). The eshu-api half (the strict `idpegress`
  client and the mount refusal) lands in this leaf.
- A bounded connector and JWKS cache (eshu#11802); a detached audit
  context in the library.

## Evidence

| Test | Where it runs |
| --- | --- |
| `api/auth_g6d_wave_test.go`, `api/auth_g6d_lane_test.go`, `TestAuthWaveRouteTableGoldens/g6d` | every `lanes / test` and `race` run |
| `cmd/eshu-api/auth_g6d_boot_test.go` | every `lanes / test` and `race` run |
| `internal/idpegress` (`TestProbeClient*`: scheme, every deny CIDR, mixed DNS, redirect cap and redirect-to-private, pinned-IP dial with SNI on the hostname, public-TLS pass) | every `lanes / test` and `race` run |
| `TestFixture_AuthG6d{Differential,StoreDown,NegativeGrants,EnableRejectsStaleRevision,Contention,ReadYourWrites,ProbeUsesTheSealedSecret,RealLibraryLogsCarryNoSecrets,SSRFGuardDeniesPrivateIdP}` | the `auth-g6d-fixtures` job, PostgreSQL 18.7 (pinned digest) under `-race`, fails on any skip |

Mutations (scratch copies, each run against the fixture, not committed):
the wiring's audit store built over the provider_probe pool (audit rows
differ), the wiring DB swapped to the session pool (answers differ), and
`SELECT (sealed_secret)` dropped from the role (the probe fails where the
reference passes): each turns `TestFixture_AuthG6dDifferential` red, and
the third also `TestFixture_AuthG6dProbeUsesTheSealedSecret`.

## Upgrade trap

With `ESHU_API_AUTH_COMPUTE` on and no provider_probe DSN, an image at or
past this change turns the two routes that relay to core today into
permanent local 503s: an admin can no longer test or enable an IdP
configuration. The provider_probe role, secret, and DSN (L0a) and the
`#484` egress policy must be live on ops-qa before such an image rolls
there, and the image bump sets the DSN in the same change (the 1a+1b
guard is in the image from this leaf, so no separate guard rollout is
needed — only the `#484` policy stays outstanding).
`cmd/eshu-api-l2-preflight` (via the merged eshu-hq/eshu-api#619 egress
gate, pinned by this leaf's passing render) fails a flag-on render that
sets `ESHU_API_AUTH_PROVIDER_PROBE_DSN` without a selecting egress
`NetworkPolicy`; the boot's pool pin enforces
`target_session_attrs=read-write`. An unset DSN stays a dark 503 by
design and is allowed to roll.

## Rollback

Unset `ESHU_API_AUTH_COMPUTE`, or roll back the image. Unsetting only the
provider_probe DSN with the flag on does not roll back: the two routes
then answer the local 503. The pin bump and the guard wiring revert
together, never the pin alone: a v0.5.0 pin without the wiring would
hand the testers an unguarded client, and the wiring without the pin
does not compile (no `ProbeHTTPClient` seam). The grant trim reverses by
re-GRANTing the 4 trimmed revision columns (safe: no G6d statement reads
them); if the L0a role is not created anywhere yet, trim before creation.
Removing the `NetworkPolicy` post-roll is caught by preflight on the next
render, not at runtime.
