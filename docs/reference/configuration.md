# Reference: configuring eshu-api

There's not much required to boot standalone: `--addr` (optional) and
your `ESHU_API_KEY`. `--core-base-url` was removed in ADR-0002 Phase P8
zero-relay cleanup (unknown flags fail closed), and the legacy
`ESHU_API_*_COMPUTE` cutover flags were removed (see
[Removed legacy compute cutover flags](#removed-legacy-compute-cutover-flags)). Every local compute lane is wired
unconditionally; store-backed lanes open their pools when their DSN or
graph URI is set and answer local `503 backend_unavailable` when unset.

For a walkthrough, see [Auth setup](../guides/auth-setup.md) and
[Getting started](../getting-started/README.md).

## Core flags and runtime settings

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `--addr` | No | `:8080` | Address and port to listen on |
| `ESHU_API_KEY` (env) | Yes, in practice | empty | Shared Bearer token checked on gated `/api/*` routes |
| `ESHU_API_UNIFIED_AUTH` (env) | No | off | Unified local authentication. `1` or `true` (any case, trimmed) builds one shared process-wide `authLibraryChain` over the cohesive pools (zero extra DB pools), lifts the `ESHU_AUTH_RESOURCE_URI` refusal so OIDC bearers resolve locally, and routes every credential class (shared key, file scoped token, PG identity token, OIDC bearer, browser session cookie, and public/OAuth challenge routes) locally through `query.WrapCoreAuth` (`internal/query`) with `/readyz` checking the auth pools. Requires the cohesive auth pools (`ESHU_API_READ_DSN` and `ESHU_API_AUTH_WRITE_DSN`; audit appends ride the auth writer or the optional `ESHU_API_AUDIT_WRITE_DSN` pool) plus at least one enforcement source (`ESHU_API_KEY`, `ESHU_SCOPED_TOKENS_FILE`, or `ESHU_AUTH_RESOURCE_URI`), failing boot closed otherwise. Zero outbound HTTP core relay exists whether set or unset; unconfigured routes fail closed locally with `503 backend_unavailable` |
| `ESHU_API_DRAIN_READINESS_DELAY` (env) | No | `5s` | Time `/readyz` answers `503 draining` before the listener closes on SIGTERM/SIGINT; ceiling `60s` |
| `ESHU_API_DRAIN_BUDGET` (env) | No | `60s` | Graceful drain window for in-flight requests; floor `57s` (raised to `387s` when `ESHU_API_ADMIN_WRITE_DSN` is set, because every admin mutation lane — the long-running ones included — rides that one pool), ceiling `10m` |
| `ESHU_API_V0_SUNSET_DATE` (env) | No | built-in default | `Sunset` HTTP header value emitted on `/api/v0/*` responses |
| `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` (env) | No | off | Enables the changed-since ledger read leg inside the freshness lane |
| `ESHU_COMPONENT_HOME` (env) | No | empty | Directory for component-extension registry reads |

## Store DSNs and pool ceilings

Each store-backed lane wires when its cohesive pool DSN below (or
`ESHU_API_GRAPH_READ_URI`) is set and that pool's grant probe passes;
unset leaves the lane unconfigured (local `503 backend_unavailable`,
zero pool opened). Every `*_DSN` is a secret and is never echoed in logs
or errors. The four ceilings sum to 22 connections per replica at the
defaults (24 with the optional audit pool) and join the primary-line
budget check (124 connections per replica); an unparseable DSN, an
out-of-range ceiling, a ceiling without its DSN, two pools sharing one
login identity, or a sum that overruns the primary-line budget refuses
boot fast. Provision the logins from
[Postgres roles](postgres-roles.md).

### Graph reader

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `ESHU_GRAPH_BACKEND` (env) | No | `neo4j` | Graph backend selector (canonical backend is `neo4j`) |
| `ESHU_API_GRAPH_READ_URI` (env, secret) | No | empty | Wires the shared Neo4j read-only graph runner (`internal/graphread`) when set; unset leaves graph-only lanes unconfigured (local 503) |
| `ESHU_API_GRAPH_READ_USERNAME` (env) | No | empty | Neo4j username for the shared graph reader |
| `ESHU_API_GRAPH_READ_PASSWORD` (env, secret) | No | empty | Neo4j password for the shared graph reader |
| `ESHU_API_GRAPH_READ_DATABASE` (env) | No | empty | Neo4j database name for the shared graph reader |
| `ESHU_API_GRAPH_READ_MAX_CONNS` (env) | No | `4` | Per-replica Neo4j connection pool ceiling |

### Cohesive PostgreSQL pools

Three pools (plus one optional audit pool) replaced the 56 per-lane
DSNs — see [Removed legacy per-lane Postgres variables](#removed-legacy-per-lane-postgres-variables) and
[Postgres roles](postgres-roles.md) for the grants each login needs.
Every pool is primary-pinned (refuses superuser, standby, and
read-only primaries; forces `search_path=public`) and opens lazily.

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `ESHU_API_READ_DSN` (env, secret) | No | empty | Wires every Postgres read lane (admin queries, delta-union, collector failures, code flow and code content, supply chain, status, impact, repositories, findings, package registry, content, semantic search, work items, service catalog, codeowners, compare, services, replatforming, entity, manifest, correlations, incident, cloud, evidence, infra, CI/CD, freshness, and the auth read legs) over the SELECT-only `eshu_api_read` role when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_READ_MAX_CONNS` (env) | No | `12` | Per-replica read pool ceiling (minimum `4`) |
| `ESHU_API_AUTH_WRITE_DSN` (env, secret) | No | empty | Wires the auth library (G2–G7 sessions, identity, providers, SAML/OAuth login) and the `ESHU_API_UNIFIED_AUTH` chain over the `eshu_api_auth_write` role when set; unset leaves auth routes unconfigured (local 503) |
| `ESHU_API_AUTH_WRITE_MAX_CONNS` (env) | No | `6` | Per-replica auth writer pool ceiling (minimum `2`) |
| `ESHU_API_ADMIN_WRITE_DSN` (env, secret) | No | empty | Wires the 13 admin mutation operations below and `POST /api/v0/supply-chain/impact/suppressions` over the `eshu_api_admin_write` role when set; unset leaves those lanes unconfigured (local 503). Setting it also raises the `ESHU_API_DRAIN_BUDGET` floor to `387s` |
| `ESHU_API_ADMIN_WRITE_MAX_CONNS` (env) | No | `4` | Per-replica admin writer pool ceiling (minimum `2`) |
| `ESHU_API_AUDIT_WRITE_DSN` (env, secret) | No | empty | Optional: moves governance-audit appends from both writers onto the append-only `eshu_api_audit_write` role when set; unset rides audit appends on the writer that produced them |
| `ESHU_API_AUDIT_WRITE_MAX_CONNS` (env) | No | `2` | Per-replica audit writer pool ceiling (minimum `2`) |

Auth serving needs `ESHU_API_READ_DSN` and `ESHU_API_AUTH_WRITE_DSN`
together; use `eshu-api-l2-preflight` to verify a manifest supplies
both (the audit DSN stays optional).

### Admin mutation operations

All 13 operations ride the one `ESHU_API_ADMIN_WRITE_DSN` pool; the
operation wires when that pool is configured and probed ready.

| Operation | Route |
| --- | --- |
| `workflow_retire_unclaimed` | `POST /api/v0/admin/workflow-retire-unclaimed` |
| `collector_failures_acknowledge` | `POST /api/v0/admin/collector-failures/acknowledge` |
| `replay` | `POST /api/v0/admin/replay` |
| `reopen` | `POST /api/v0/admin/reopen` |
| `refinalize` | `POST /api/v0/admin/refinalize` |
| `recover_generations` | `POST /api/v0/admin/recover-generations` |
| `backfill` | `POST /api/v0/admin/backfill` |
| `dead_letter` | `POST /api/v0/admin/dead-letter` |
| `skip` | `POST /api/v0/admin/skip` |
| `reindex` | `POST /api/v0/admin/reindex` |
| `repository_retirements` | `POST /api/v0/admin/repository-retirements` |
| `scope_retirements` | `POST /api/v0/admin/scope-retirements` (`GET /api/v0/admin/scope-retirements/{id}`) |
| `nvd_baseline_trip_close` | `POST /api/v0/admin/nvd-baseline-trip/close` |

## Removed legacy per-lane Postgres variables

The 56 legacy per-lane Postgres DSNs and their 56 `*_MAX_CONNS`
ceilings (112 variables) were removed (see
[ADR-0004](../decisions/0004-consolidate-postgres-pools.md)). At
startup, before opening any database pool or listening,
`pgpools.ValidateRemovedDSNs` checks the environment against the
frozen registry of those 112 names:

- **Unset or whitespace-only:** ignored.
- **Any other non-empty value:** refuses boot before listening with a
  fatal error naming every offending variable and its cohesive
  replacement (never its value), so an upgrade never boots with lanes
  silently unconfigured behind a stale manifest.

Remove all legacy per-lane DSN variables from your deployment
manifests and set the cohesive variables above instead.

## Removed legacy compute cutover flags

All 126 legacy `ESHU_API_*_COMPUTE` cutover flags were removed (see
[ADR-0003](../decisions/0003-compute-flags-removed.md)).
At startup, before opening any database pool or listening,
`api.ValidateRemovedComputeFlags` checks the environment against the frozen
registry of those 126 variable names:

- **Unset or whitespace-only:** ignored.
- **`1` or `true` (trimmed, case-insensitive):** logs a single structured
  `WARN` naming `"removed_flags"` and continues booting for one release
  window, since lanes are now unconditionally on.
- **Any other non-empty value (such as `0` or `false`):** refuses boot
  before listening with a fatal error naming every offending variable so an
  upgrade never silently turns on a lane an operator explicitly pinned off.

Remove all legacy `ESHU_API_*_COMPUTE` variables from your deployment
manifests. `ESHU_API_UNIFIED_AUTH` is **not** a compute cutover flag and
remains supported.

## About the API key

`ESHU_API_KEY` travels by environment only. It is never a CLI flag, so
it stays out of `ps` output, and the server never echoes it in logs,
errors, or probe responses. An empty `ESHU_API_KEY` fails closed: every
gated `/api/*` route answers `401` unless `ESHU_API_UNIFIED_AUTH=1`
resolves another configured credential class.

## Which routes need a token, and which don't

Most `/api/*` routes need a valid Bearer token, and a missing or wrong
token gets a `401`. Twenty `/api/*` routes register outside the auth gate
in `api/router_auth.go` and `api/routes_public.go` because they run before
a caller can have a credential:

- Setup wizard (4): `GET /api/v0/auth/setup-state`,
  `POST /api/v0/auth/setup/claim`, `POST /api/v0/auth/setup/admin`,
  `POST /api/v0/auth/setup/mfa`
- Local session, pre-auth (4): `POST /api/v0/auth/local/login`,
  `POST /api/v0/auth/local/invitations/accept`,
  `POST /api/v0/auth/local/break-glass/session`,
  `POST /api/v0/auth/local/password/rotate`
- OIDC sign-in (2): `GET /api/v0/auth/oidc/login`,
  `GET /api/v0/auth/oidc/callback`
- GitHub sign-in (2): `GET /api/v0/auth/github/login`,
  `GET /api/v0/auth/github/callback`
- SAML sign-in (3):
  `GET /api/v0/auth/saml/providers/{provider_id}/metadata`,
  `GET /api/v0/auth/saml/providers/{provider_id}/login`,
  `POST /api/v0/auth/saml/providers/{provider_id}/acs`
- Docs and login picker (4): `GET /api/v0/docs`, `GET /api/v0/redoc`,
  `GET /api/v0/auth/providers`, `GET /api/v0/auth/sign-in-policy`
- Spec (1): `GET /api/v0/openapi.json` (exact path only — the
  trailing-slash twin sits behind the auth gate)

Public here means "no shared-key check at the outer HTTP gate", not "no
checks at all". Unconfigured lanes fail closed locally with
`503 backend_unavailable`.

Outside `/api/*`, `GET /health`, `GET /healthz` (an exact alias of
`/health`), `GET /readyz`, and `GET /metrics` are
public and answered locally. Point Kubernetes readiness probes at
`/readyz`, never `/health`.

## Server timeouts

| Bound | Value | Why |
| --- | --- | --- |
| `ReadHeaderTimeout` | 5 s | First bound a slow client meets |
| `ReadTimeout` | 10 s | Bounds the full request read, body included |
| `WriteTimeout` | 45 s | Clears the 30 s compute request budget with room for response writes |
| `IdleTimeout` | 60 s | Recycles idle keep-alive connections |

## OpenTelemetry providers

When active lanes wire OTEL providers, their Prometheus exporter appends
to `GET /metrics` and flushes within 2 s on graceful shutdown. A minimal
boot with no store DSNs builds no OTEL provider, keeping zero-traffic
`/metrics` output identical to the baseline golden.
