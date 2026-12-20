# Auth G1 census — public reads (3 operations)

**Status** — Living P0 record, docs-only. This record observes the
flag-gated G1 compute lanes; it changes no behavior and authorizes
no enablement. Any lane move after this census must diff against
this table and update it in the same change.

**Baseline identity** — branch `drive/195-auth-setup-state`,
base `origin/main 202f14a` ("Merge pull request #478"). The
setup-state lane lands here (#195, last of the G1 trio); #191 and
#196 rows below are carried unchanged. The admin census
(`admin-p0-census.md`) explicitly scoped auth out; this file is the
auth-side counterpart for G1 only, not a full 59-leaf census.

## Census scope

G1 covers the 3 public pre-auth reads that share the single G1-G7
compute flag and the auth reader pool:

| # | Operation | Leaf | Row |
| --- | --- | --- | --- |
| #191 | `GET /api/v0/auth/providers` | first | filled below |
| #196 | `GET /api/v0/auth/sign-in-policy` | second | filled below |
| #195 | `GET /api/v0/auth/setup-state` | last (this change) | filled below |

## The two lanes (definitions)

- **Legacy core-fetch** — the untouched pre-leaf path: the route
  handler forwards to core over HTTP and reshapes the response.
  Flag OFF (default) keeps every G1 route here bit for bit.
- **Flag-gated local compute** — `serveProvidersRouted`
  (`api/auth_providers_compute.go:87-93`) switches on
  `ESHU_API_AUTH_COMPUTE` (`AuthComputeEnvVar`,
  `api/auth_providers_compute.go:45`; enabled only by `1`/`true`,
  default OFF; zero-value `Server.authCompute` false,
  `api/server.go:34`; wired once at boot,
  `applyAuthCompute`, `cmd/eshu-api/main.go:158-170`, called
  at `:128`). Flag ON serves the pinned
  coreserve library handler from the PG-backed store after the
  per-tenant SSO gate (`require_sso=true` closes to the local
  503 before the handler mounts); ON with the store absent or
  unreachable fails closed with the permanent
  local 503 and never falls back to the core fetch. Library rule
  (N1 #446 no-fork): pinned `go/coreserve v0.3.0` (bumped from
  v0.2.0 by #562, from v0.1.0 by #508), no replace,
  enforced by `scripts/check-parity.sh:104-112`.

## P0 row: #191 `GET /api/v0/auth/providers`

- **Store class** — PG reader role (`internal/authread`):
  SELECT-only on `identity_provider_configs`, columns
  `provider_config_id` + `provider_kind`, scoped to one
  `tenant_id`; no writes, no DDL, no locks. Pool budget
  `5 x (1 + 1) + 0 + 10 = 20 <= 100`, validated fail-closed by
  `ReaderBudget` (`internal/authread/authread.go:164-173`);
  budgeted separately from the admin lane so anonymous pre-auth
  traffic never borrows admin connections.
- **Auth classes** — public pre-auth: no credential required.
  Route stays outside the auth gate
  (`api/router_auth.go:175`); census claim `Credential: "public"`
  (`api/auth_providers_compute_test.go:163`).
- **Consistency needs** — read-only discovery list; stale-tolerant
  (provider kinds change on operator cadence, not per request).
  Read-replica eligible; a DSN pointed at the primary must be
  re-sized against the primary line instead (explicit re-sizing,
  not silent reuse).
- **Read/mutation semantics** — pure read. Denial non-disclosure:
  every ON-lane failure answers the generic local 503
  (`backend_unavailable`, no `Retry-After`), the same
  `writeError` shape as the legacy path; no tenant/row/secret
  data in errors. The `require_sso=true` close is a denial, not
  a shape: the 503 body never carries `local_login_offered`.
- **Closure golden** — the runtime transitive closure over
  `github.com/eshu-hq/eshu/...` is frozen in
  `scripts/coreserve-v0.3.0-closure.txt` (496 lines: 482 packages
  plus header, regen command in the header; #508 renamed it from
  the v0.1.0 golden and added the five auth packages behind the
  v0.2.0 builders; #562 renamed it for v0.3.0 and added
  `internal/core/admin/mutation`) and gated by
  `scripts/check-parity.sh`: ANY diff (growth or shrinkage)
  fails parity, so the two pinned libraries pull no wider eshu
  tree than recorded.
- **Parity boundary (updated in `#857` via `SignInPolicyReadStore`)** — the
  ON lane hands `authread.Store` as `coreserve.SignInPolicyReadStore`
  wrapped in `failClosedPolicy` (`api/auth_providers_policy.go`) into
  `coreserve.AuthProviderListHandler`: omitted/blank `tenant_id` resolves
  to `ESHU_DEFAULT_TENANT_ID` (default `"default"`), a missing policy
  row reads as `RequireSSO=false` (the core no-row default),
  `require_sso=true` returns HTTP `200` with `local_login_offered: false`
  and the active SSO providers (never `503`), and a policy read error or
  missing policy port still closes to the permanent local `503`
  (fail-closed, stricter than the library's fail-open default). Pinned by
  `TestProvidersCompute_SsoEnabledBoundary`,
  `TestProvidersCompute_RequireSSOListsProvidersNoLocalLogin`, and
  `TestProvidersCompute_PolicyFailureFailsClosed`
  (canonical parity — 200 both lanes, equal `Cache-Control` and
  `Content-Type`, bodies equal after JSON decoding (the
  DifferentialParity standard) — not raw bytes; ON relays the
  pinned library rendering verbatim (sorted map keys,
  HTML-unescaped, trailing newline); OFF synthesizes via
  `json.Marshal` over the legacy struct (field order,
  HTML-escaped, no newline); key order, escaping, trailing
  whitespace are unobservable in JSON and neither lane emits a
  byte-derived validator, so raw-byte equality is not this
  route's contract; do not post-process library bytes to force
  it (N1)). Full-shape parity holds
  for sso-disabled + empty-tenant legs
  (`TestProvidersCompute_DifferentialParity`).
- **Login-runtime kind suppression (amended in `eshu-hq/eshu-api#860`
  item 3)** — the listing never offers a login button whose runtime
  this process does not serve. The flag-ON boot builds an
  `authread.LoginRuntime` from the auth library waves
  (`cmd/eshu-api/auth_providers_runtime_boot.go`): SAML is live only
  with auth-G7a mounted and the SAML environment active
  (`ESHU_AUTH_SAML_ENABLED`, else a non-empty `ESHU_SAML_PROVIDERS_JSON`);
  GitHub is live only with auth-G7b mounted and the GitHub environment
  active (`ESHU_AUTH_GITHUB_ENABLED` decides when set, so `false` wins
  over a config file; else a non-blank `ESHU_AUTH_GITHUB_CONFIG_FILE`).
  `external_oidc` rows are always eligible. The boot attaches
  `authread.Store.WithLoginRuntime(...)` before serving starts. The
  restriction runs in the SQL (`AND provider_kind = ANY($4)`,
  `listActiveProvidersByKindQuery`), so the `LIMIT limit+1 OFFSET offset`
  probe pages over eligible rows only and `count`, `truncated`,
  `next_offset`, and `pagination` stay exact. `provider_kind` is already
  granted and already referenced, so **no new grant** is needed. The
  wiring info line reports the eligible kinds as
  `auth_providers_login_kinds` (for example `external_oidc,external_saml`).
  Pinned by `TestStore_LoginRuntimeFiltersInSQL`,
  `TestListActiveProvidersByKindQuery_OnlyAddsKindPredicate`,
  `TestAuthProviderLoginRuntimeFollowsMountedRuntime`,
  `TestApplyAuthProviderLoginRuntimePagesExactly`,
  `TestApplyAuthProviderLoginRuntimeListsLiveKinds`, and the
  live-PostgreSQL `TestFixture_AuthG2LoginKindsUnderReaderGrants`
  (runs as a role holding only the seven granted columns; skips unless
  `ESHU_API_AUTH_G2_PG_DSN` is set).
  **Core divergence:** core's `coreAuthProviderListStore`
  (`internal/core/auth/adapters_authproviders.go` at coreserve v0.9.22)
  declares the same SAML and GitHub predicate, but core's `wiring.go`
  replaces a nil SAML or GitHub handler with an empty struct before it
  builds the store, so core's runtime flags are always true and its
  filter never fires. The satellite implements the declared predicate,
  not that wiring defect; core still lists those rows. Also out of scope
  here: core adds env-registered SAML, OIDC, and GitHub providers and
  drops DB rows whose ids collide with them, while this store is
  DB-only.
- **Rollback** — exact routing/config inverse: unset the flag and
  the route core-fetches exactly 2 calls (list plus port) with
  legacy bytes (`TestProvidersCompute_FlagOffRollback`). No data
  migration involved.

## P0 row: #196 `GET /api/v0/auth/sign-in-policy`

- **Store class** — PG reader role (`internal/authread`): the
  SAME pool as #191 (no new DSN, no new pool, combined budget
  unchanged: both pre-auth routes share the 5 conns/replica and
  the `ReaderBudget` validation). Single-column minimization:
  `identity_sign_in_policies.require_sso` ONLY — one SELECT-only
  PK point lookup scoped to one `tenant_id` (the shared
  `readRequireSSO` helper over the one `requireSSOQuery`
  constant, so the gate and the public read can never drift to
  different projections). The core 9-column select is rejected:
  no domain, metadata URL, entity ID, secret, or group name ever
  leaves the row. No writes, no DDL, no locks, no tx. A tenant
  with no row reads as `false` (the core no-row default), never
  an error.
- **Auth classes** — public pre-auth: no credential required.
  Route stays outside the auth gate
  (`api/router_auth.go:174`, retargeted same-line to
  `servePublicSignInPolicyRouted`); census claim `Credential:
  "public"`
  (`api/signinpolicy_compute_test.go:157`, mirroring the #191
  claim at `api/auth_providers_compute_test.go:163`).
- **Consistency needs** — read-only policy flag; stale-tolerant
  (the flag flips on operator cadence, not per request).
  Read-replica eligible; a DSN pointed at the primary must be
  re-sized against the primary line instead (explicit re-sizing,
  not silent reuse) — same rule as #191, same pool.
- **Read/mutation semantics** — pure read. True is data, never
  denial: `require_sso=true` is the answer the route exists to
  report, not a gate to close through (the #191 lane closes on
  this same bit; this lane reports it). Denial non-disclosure:
  every ON-lane failure answers the generic local 503
  (`backend_unavailable`, no `Retry-After`), the same
  `writeError` shape as the legacy path; no tenant/row/secret
  data in errors, never a `require_sso` key on a 503, never a
  `Cache-Control` except on the 200.
- **Port settlement (the #191 open question, closed here)** —
  coreserve v0.1.0 does not export the policy value type, so no
  external module can implement SignInPolicyReadStore: the port
  is UNIMPLEMENTABLE at v0.1.0 and the leaf does not attempt it.
  The consumer port is GO-owned synthesis instead
  (`publicSignInPolicyReader`,
  `api/signinpolicy_compute.go`), satisfied by type assertion on
  the already-wired store. Owed upstream at the time (non-blocking
  follow-up, not this leaf): an alias `SignInPolicy =
  query.SignInPolicy` in coreserve `types.go` so a future port
  can name the value type. Delivered by coreserve v0.2.0
  (`types.go:67`, beside `SignInPolicyReadStore` at `:29`,
  consumed by #508); the port stays consumer-owned until a G-wave
  revisits it.
- **Forced N1 deviation (recorded, not hidden)** — dest
  synthesis pre-exists in the legacy lane: the OFF path already
  terminates dest-side and synthesizes the 200 from the fetched
  bit. This leaf changes only the boolean SOURCE, core HTTP to
  local PG; it invents no shape, header, or status.
- **Parity boundary (closed divergences)** — the DifferentialParity
  canonical standard (200 both lanes, equal `Cache-Control` and
  `Content-Type`, bodies equal after JSON decoding) holds for
  `require_sso=true`, `require_sso=false`, the no-row tenant, the
  missing/empty/whitespace tenant, the v1 alias, both Accepts,
  the nil-core 503 pair, and the trailing-slash 401 pair
  (`TestSignInPolicyCompute_DifferentialParity`,
  `TestSignInPolicyCompute_NilCoreParity`,
  `TestSignInPolicyCompute_TrailingSlashParity`). Disclosed
  divergences, all fail-closed ON: a store error answers OFF
  200-false (core fail-open) vs ON 503; a store-absent lane
  answers ON 503 including the empty tenant; a reader-missing
  store answers ON 503 on a tenant leg (reader-missing plus
  empty tenant stays 200-false both lanes — the port assertion
  lives inside the non-empty branch). The interplay proof runs
  BOTH leaves from the same server and store (gated tenant:
  providers 200 with `local_login_offered: false` + sign-in 200-true;
  open tenant: both 200).
- **Closure golden** — unchanged: the runtime transitive closure
  over `github.com/eshu-hq/eshu/...` stayed frozen at 490 lines
  (476 packages plus header) in the v0.1.0 golden (now
  `scripts/coreserve-v0.3.0-closure.txt`, see #508 and #562); the leaf adds no
  import outside the pinned set (`go.mod`/`go.sum` untouched).
- **Rollback** — exact routing/config inverse: unset the flag
  and the route core-fetches exactly 1 call on a tenant leg
  (the legacy single-fetch shape — the providers leaf fetches
  2, this leaf fetches 1) and 0 calls on the empty leg, with
  legacy bytes (`TestSignInPolicyCompute_FlagOffRollback`). No
  data migration involved.

## P0 row: #195 `GET /api/v0/auth/setup-state`

- **Store class** — PG reader role (`internal/authread`): the
  SAME pool as #191/#196 (no new DSN, no new pool, combined budget
  unchanged: all three pre-auth routes share the 5 conns/replica
  and the `ReaderBudget` validation). Seal minimization:
  `identity_bootstrap_credentials` EXISTS-only — one SELECT-only
  PK point query over the fixed `default`/`default` bootstrap slot
  (the core seeding contract
  `pgstorage.BootstrapAdminTenantID/WorkspaceID`, never caller
  input: the route has no tenant param), and NO credential column
  is ever selected: the predicate names `sealed_credential`
  (unconsumed AND non-empty is the seal) but the value never
  leaves the row — no sealed_credential, key_id, or hash is
  projected, and the lane holds no DEK and no keyring. A missing,
  consumed, or cleared row reads as false (no retrievable
  credential), never an error. No writes, no DDL, no locks, no tx.
  The grant block gains the column-level
  `GRANT SELECT (tenant_id, workspace_id, consumed_at,
  sealed_credential) ON identity_bootstrap_credentials`:
  PostgreSQL requires SELECT on every column a query references,
  WHERE included, so the `sealed_credential` non-empty predicate
  needs that column privilege even though the value is never
  projected; the `key_id` and hash columns are never granted. The
  providers and policy grants are likewise column-level
  (`provider_config_id, provider_kind, tenant_id, status,
  tombstoned_at` and `tenant_id, require_sso`).
- **Amended at coreserve v0.9.22 (core #12776 setup seal)** — the
  seal is now `setup_completed_at IS NULL` (core migration 500), the
  same predicate as core `selectSetupNeededQuery`. A deferred step-3
  seal consumes the credential while setup stays open for the
  authenticated step 4, so the earlier `consumed_at IS NULL AND
  sealed_credential <> ''` predicate would report the wizard closed
  while core reports it open. The grant becomes
  `GRANT SELECT (tenant_id, workspace_id, setup_completed_at) ON
  identity_bootstrap_credentials`. The query no longer references
  `consumed_at` or `sealed_credential`; an existing role that holds
  them keeps working and can drop them. The 200 also carries core's
  `claim_mode` (`generated_credential`, `setup_token`, or `sealed`).
- **Amended at coreserve v0.9.24 (migration 533, core #12822/#13048)**
  — no grant delta. Core adds the STORED generated `envelope_present`
  projection so the login consume and operator reopen statements stop
  naming `sealed_credential`. This lane's seal predicate already moved
  to `setup_completed_at IS NULL` at v0.9.22 and references neither
  column, so `eshu_api_auth_read` gains nothing and `envelope_present`
  stays ungranted here; the narrowing lands on the G5a identity_login
  role (see auth-g5a-census.md).
- **Amended at coreserve v0.9.22 (core #12774 provider branding,
  bounded pagination)** — core's pre-auth listing now projects the
  operator-chosen `display_label` and `brand_preset` (core migration
  499) and re-validates them through `internal/authbrand` before they
  reach the login page; a stored value that fails the rules falls back
  to the generic protocol label and icon. It also pages with a
  `LIMIT limit+1 OFFSET offset` probe through the handler's optional
  paged-store port, which serves a lower-bound `pagination` block. The
  lane mirrors both: `internal/authbrand` is a byte-identical copy of
  the core package (pinned in `scripts/check-parity.sh`),
  `listActiveProvidersQuery` selects the two columns with core's
  `LIMIT $2 OFFSET $3`, and `authread.Store` implements
  `ListLoginProvidersPage` with core's clamps (limit 100 by default,
  500 at most; offset 0 to 10000). This supersedes the earlier
  "re-derive the label from `provider_kind`" rule above: an
  authbrand-valid operator label now reaches the pre-auth surface, as
  it does in core. **Grant before deploy:** `GRANT SELECT
  (display_label, brand_preset) ON identity_provider_configs TO
  eshu_api_auth_read`. Without it the listing fails with SQLSTATE
  42501 and the lane answers the local 503.
- **Auth classes** — public pre-auth: no credential required.
  Route stays outside the auth gate
  (`api/router_auth.go:51-52`, retargeted same lines to
  `serveSetupStateRouted`); census claim `Credential: "public"`
  (`api/setupstate_compute_test.go:152-153`, mirroring the #191
  claim at `api/auth_providers_compute_test.go:163`).
- **Consistency needs** — read-only seal signal; exactly +1 PK
  point query per request and NO cache (a sealed seal must not be
  cached — every GET re-reads). Read-replica eligible with a
  disclosed stale window: a replica may report open briefly after
  the seal, but the GET grants nothing, and the POST trio stays
  core write-through re-checking the seal on the primary per
  request, so the window grants no access.
- **Read/mutation semantics** — pure read. True-or-false is data:
  the seal bit answers the route's only question, and the
  bootstrap_mode echo rides the same 200 verbatim as console
  messaging only — it gates nothing dest-side, exactly like the
  core `handleState` the lane replaces. Denial non-disclosure:
  every ON-lane failure answers the generic local 503
  (`backend_unavailable`, no `Retry-After`), the same
  `writeError` shape as the legacy path; no seal material in
  errors, never a `needs_setup`/`bootstrap_mode` key on a 503,
  never a `Location` or `Set-Cookie`, never a 410, never a fetch
  fallback, never a defaulted bool, and no `Cache-Control` on the
  200 or any 503 (the seal is never cached).
- **Bootstrap-mode wiring (the only genuinely new wiring)** —
  the OFF lane copies the mode from the core fetch; the ON lane
  never fetches, so the mode comes from deployment config: the
  binary loads `ESHU_AUTH_BOOTSTRAP_MODE` (the same variable the
  core seeding reads — no new flag, no new name) through
  `BootstrapModeFromEnv` ONLY when the compute flag is ON
  (empty reads as the generated default; `generated`/`sso-only`/
  `disabled` pass through verbatim and case-sensitively; anything
  else refuses the boot). Flag OFF never reads the variable, so
  an invalid value changes nothing while the lane stays dark —
  an env-split divergence by construction: the mode source
  differs per lane by enablement, pinned by
  `TestHandlerSetupStateBootstrapModeIgnoredWhenOff`.
- **Parity boundary (closed divergences)** — the DifferentialParity
  canonical standard (200 both lanes, bodies equal after JSON
  decoding, equal `Cache-Control` and `Content-Type`) holds for
  open true/generated, sealed false/generated, false/sso-only,
  false/disabled, both Accepts flat, the v1 alias, the slash twin,
  the `/setup-state/extra` subtree (both terminate with the seal
  200 from the matched route — never the standing 401 other
  public lanes keep on their twins), and the ignored `?wizard=1`
  query, plus the nil-core 503 pair
  (`TestSetupStateCompute_DifferentialParity`,
  `TestSetupStateCompute_NilCoreParity`,
  `TestSetupStateCompute_TrailingSlashParity`). Disclosed
  divergences, all fail-closed ON: a dest-store outage/absence (or
  a reader-missing store) answers OFF 200-via-core vs ON 503 (core
  `handleState` returns 500 on its own store error and the OFF
  lane maps that to 503, so a core-side store error is not the
  divergence; this is not a fail-open divergence either);
  a dead core answers OFF 503 vs ON 200 (the ON lane never
  fetches); the replica stale window above; the env-split mode
  source above; the pre-existing deep-path dest-200 vs core-404
  (dest matched the twin subtree on both lanes — carried, not
  introduced); telemetry OFF `core_ok` vs ON `local_ok` (no core
  answered the ON lane). The interplay proof runs ALL THREE
  leaves from the same server and the same store (gated tenant:
  providers 200 with `local_login_offered: false` + sign-in 200-true +
  setup-state 200 with its own seal bit; open tenant: all three 200).
- **Closure golden** — unchanged: the runtime transitive closure
  over `github.com/eshu-hq/eshu/...` stayed frozen at 490 lines
  (476 packages plus header) in the v0.1.0 golden (now
  `scripts/coreserve-v0.3.0-closure.txt`, see #508 and #562); the leaf adds no
  import outside the pinned set (`go.mod`/`go.sum` untouched).
- **Rollback** — exact routing/config inverse: unset the flag
  and the route core-fetches exactly 1 call per spelling (exact,
  twin, v1 — the single-fetch shape: the twin and v1 spellings
  each fetch the canonical core path once) with legacy bytes
  (`TestSetupStateCompute_FlagOffRollback`). No data migration
  involved.
