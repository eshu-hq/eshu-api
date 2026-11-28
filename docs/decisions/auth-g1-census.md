# Auth G1 census — public reads (3 operations)

**Status** — Living P0 record, docs-only. This record observes the
flag-gated G1 compute lanes; it changes no behavior and authorizes
no enablement. Any lane move after this census must diff against
this table and update it in the same change.

**Baseline identity** — branch `drive/196-auth-signin-policy`,
base `origin/main 83dc83e` ("Merge pull request #474"). The
sign-in-policy lane lands here (#196); #195 fills its row in its
own leaf. The admin census (`admin-p0-census.md`) explicitly scoped
auth out; this file is the auth-side counterpart for G1 only, not a
full 59-leaf census.

## Census scope

G1 covers the 3 public pre-auth reads that share the single G1-G7
compute flag and the auth reader pool:

| # | Operation | Leaf | Row |
| --- | --- | --- | --- |
| #191 | `GET /api/v0/auth/providers` | first | filled below |
| #196 | `GET /api/v0/auth/sign-in-policy` | second (this change) | filled below |
| #195 | `GET /api/v0/auth/setup-state` | last | pending |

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
  `cmd/eshu-api/main.go:131`). Flag ON serves the pinned
  coreserve library handler from the PG-backed store after the
  per-tenant SSO gate (`require_sso=true` closes to the local
  503 before the handler mounts); ON with the store absent or
  unreachable fails closed with the permanent
  local 503 and never falls back to the core fetch. Library rule
  (N1 #446 no-fork): pinned `go/coreserve v0.1.0`, no replace,
  enforced by `scripts/check-parity.sh:3276-3296`.

## P0 row: #191 `GET /api/v0/auth/providers`

- **Store class** — PG reader role (`internal/authread`):
  SELECT-only on `identity_provider_configs`, columns
  `provider_config_id` + `provider_kind`, scoped to one
  `tenant_id`; no writes, no DDL, no locks. Pool budget
  `5 x (1 + 1) + 0 + 10 = 20 <= 100`, validated fail-closed by
  `ReaderBudget` (`internal/authread/authread.go:131-139`);
  budgeted separately from the admin lane so anonymous pre-auth
  traffic never borrows admin connections.
- **Auth classes** — public pre-auth: no credential required.
  Route stays outside the auth gate
  (`api/router.go:431`); census claim `Credential: "public"`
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
  `scripts/coreserve-v0.1.0-closure.txt` (490 lines: 476 packages
  plus header, regen command in the header) and gated by
  `scripts/check-parity.sh`: ANY diff (growth or shrinkage)
  fails parity, so the two pinned libraries pull no wider eshu
  tree than recorded.
- **Parity boundary (closed by the per-tenant SSO gate)** — the
  ON lane consults `require_sso` through the consumer-side gate
  (`ssoGateReader`, `api/auth_providers_compute.go`) before
  mounting the library handler: empty `tenant_id` skips the
  check (core parity — the library zero default), a missing
  policy row reads as `false` (the core no-row default), `true`
  closes to the permanent local 503 with zero core contact, and
  a gate query error closes the same way (fail-closed,
  explicitly stricter than the core fail-open default). The
  library policy port stays nil but is unreachable for gated
  tenants, so the old nil-default divergence is gone. Pinned by
  the flipped `TestProvidersCompute_SsoEnabledBoundary`
  (OFF `require_sso=true` 200/`false`; ON same tenant 503;
  ON `require_sso=false` + ON no-tenant 200 matching OFF on
  canonical parity — 200 both lanes, equal `Cache-Control` and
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
  (`api/router.go:430`, retargeted same-line to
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
  the already-wired store. Owed upstream (non-blocking
  follow-up, not this leaf): an alias `SignInPolicy =
  query.SignInPolicy` in coreserve `types.go` so a future port
  can name the value type.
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
  providers 503 + sign-in 200-true; open tenant: both 200).
- **Closure golden** — unchanged: the runtime transitive closure
  over `github.com/eshu-hq/eshu/...` stays frozen at 490 lines
  (476 packages plus header)
  in `scripts/coreserve-v0.1.0-closure.txt`; the leaf adds no
  import outside the pinned set (`go.mod`/`go.sum` untouched).
- **Rollback** — exact routing/config inverse: unset the flag
  and the route core-fetches exactly 1 call on a tenant leg
  (the legacy single-fetch shape — the providers leaf fetches
  2, this leaf fetches 1) and 0 calls on the empty leg, with
  legacy bytes (`TestSignInPolicyCompute_FlagOffRollback`). No
  data migration involved.

## P0 row: #195 (pending)

TBD in its leaf: store cell (expected: same reader role and
pool), auth class (public pre-auth like #191/#196, to be verified
against the router), consistency, and parity legs. No numbers are
invented here; silence means unrecorded.
