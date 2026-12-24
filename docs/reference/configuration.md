# Reference: configuring eshu-api

There's not much required to boot standalone: `--addr` (optional) and
your `ESHU_API_KEY`. `--core-base-url` was removed in ADR-0002 Phase P8
zero-relay cleanup (unknown flags fail closed), and the legacy
`ESHU_API_*_COMPUTE` cutover flags were removed in `#888` (see
[Removed in `#888`](#removed-in-888)). Every local compute lane is wired
unconditionally; store-backed lanes open their pools when their DSN or
graph URI is set and answer local `503 backend_unavailable` when unset.

For a walkthrough, see [Auth setup](../guides/auth-setup.md) and
[Getting started](../getting-started/README.md).

## Core flags and runtime settings

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `--addr` | No | `:8080` | Address and port to listen on |
| `ESHU_API_KEY` (env) | Yes, in practice | empty | Shared Bearer token checked on gated `/api/*` routes |
| `ESHU_API_UNIFIED_AUTH` (env) | No | off | Unified local authentication (`eshu-hq/eshu-api#482`, `#704`, epic `#69`). `1` or `true` (any case, trimmed) builds one shared process-wide `authLibraryChain` over the `auth_session` and `auth_audit` pools (zero extra DB pools), lifts the `ESHU_AUTH_RESOURCE_URI` refusal so OIDC bearers resolve locally, and routes every credential class (shared key, file scoped token, PG identity token, OIDC bearer, browser session cookie, and public/OAuth challenge routes) locally through `coreserve.WrapCoreAuth` with `/readyz` checking the auth pools. Requires both `ESHU_API_AUTH_SESSION_DSN` and `ESHU_API_AUTH_AUDIT_DSN` plus at least one enforcement source (`ESHU_API_KEY`, `ESHU_SCOPED_TOKENS_FILE`, or `ESHU_AUTH_RESOURCE_URI`), failing boot closed otherwise. Zero outbound HTTP core relay exists whether set or unset; unconfigured routes fail closed locally with `503 backend_unavailable` |
| `ESHU_API_DRAIN_READINESS_DELAY` (env) | No | `5s` | Time `/readyz` answers `503 draining` before the listener closes on SIGTERM/SIGINT; ceiling `60s` |
| `ESHU_API_DRAIN_BUDGET` (env) | No | `60s` | Graceful drain window for in-flight requests; floor `57s` (raised to `375s` when any long-write admin mutation DSN is set), ceiling `10m` |
| `ESHU_API_V0_SUNSET_DATE` (env) | No | built-in default | `Sunset` HTTP header value emitted on `/api/v0/*` responses |
| `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` (env) | No | off | Enables the changed-since ledger read leg inside the freshness lane |
| `ESHU_COMPONENT_HOME` (env) | No | empty | Directory for component-extension registry reads |

## Store DSNs and pool ceilings

Each store-backed lane wires when its DSN (or `ESHU_API_GRAPH_READ_URI`)
is set; unset leaves the lane unconfigured (local `503 backend_unavailable`,
zero pool opened). Every `*_DSN` is a secret and is never echoed in logs or
errors. Every `*_MAX_CONNS` ceiling joins the primary-line budget check
(124 connections per replica); an unparseable DSN, an out-of-range ceiling,
or a ceiling that overruns the primary-line budget refuses boot fast.

### Graph reader

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `ESHU_GRAPH_BACKEND` (env) | No | `neo4j` | Graph backend selector (canonical backend is `neo4j`) |
| `ESHU_API_GRAPH_READ_URI` (env, secret) | No | empty | Wires the shared Neo4j read-only graph runner (`internal/graphread`) when set; unset leaves graph-only lanes unconfigured (local 503) |
| `ESHU_API_GRAPH_READ_USERNAME` (env) | No | empty | Neo4j username for the shared graph reader |
| `ESHU_API_GRAPH_READ_PASSWORD` (env, secret) | No | empty | Neo4j password for the shared graph reader |
| `ESHU_API_GRAPH_READ_DATABASE` (env) | No | empty | Neo4j database name for the shared graph reader |
| `ESHU_API_GRAPH_READ_MAX_CONNS` (env) | No | `4` | Per-replica Neo4j connection pool ceiling |

### Domain PostgreSQL reader and writer lanes

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `ESHU_API_ADMIN_READ_DSN` (env, secret) | No | empty | Wires the seven admin query lanes (work-items, dead-letters, decisions, input-invalid-facts, poisoned-links, replay-events, reindex-progress) when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_ADMIN_READ_MAX_CONNS` (env) | No | `5` | Per-replica admin reader pool ceiling |
| `ESHU_API_DELTA_UNION_READ_DSN` (env, secret) | No | empty | Wires the delta-union completeness lane (`GET /api/v0/admin/delta-union/completeness`) when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_DELTA_UNION_READ_MAX_CONNS` (env) | No | `3` | Per-replica delta-union reader pool ceiling |
| `ESHU_API_COLLECTOR_FAILURE_READ_DSN` (env, secret) | No | empty | Wires the collector-failures and acknowledgements query lanes when set; unset leaves both lanes unconfigured (local 503) |
| `ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS` (env) | No | `2` | Per-replica collector-failure reader pool ceiling |
| `ESHU_API_CODE_FLOW_READ_DSN` (env, secret) | No | empty | Wires the four code-flow lanes (`cfg-summary`, `pdg-summary`, `reaching-def`, `taint-path`) when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CODE_FLOW_READ_MAX_CONNS` (env) | No | `2` | Per-replica code-flow reader pool ceiling |
| `ESHU_API_CODE_CONTENT_READ_DSN` (env, secret) | No | empty | Wires the shared code-content reader used by the code graph, dead-code, divergence, relationship, scan, investigation, secrets, language-query, and search lanes when set; unset leaves content-backed code lanes unconfigured (local 503) |
| `ESHU_API_CODE_CONTENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica code-content reader pool ceiling |
| `ESHU_API_SUPPLY_CHAIN_READ_DSN` (env, secret) | No | empty | Wires the supply-chain, DevSecOps security posture, SBOM/alert read-model, supply-chain impact packet, and service intelligence report lanes when set; unset leaves store-backed routes unconfigured (local 503) |
| `ESHU_API_SUPPLY_CHAIN_READ_MAX_CONNS` (env) | No | `2` | Per-replica supply-chain reader pool ceiling |
| `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN` (env, secret) | No | empty | Wires `POST /api/v0/supply-chain/impact/suppressions` when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_MAX_CONNS` (env) | No | `2` | Per-replica suppression writer pool ceiling |
| `ESHU_API_STATUS_READ_DSN` (env, secret) | No | empty | Wires the status snapshot, governance, hosted-readiness, and operations lanes when set; unset leaves store-backed status routes unconfigured (local 503) |
| `ESHU_API_STATUS_READ_MAX_CONNS` (env) | No | `2` | Per-replica status reader pool ceiling |
| `ESHU_API_IMPACT_READ_DSN` (env, secret) | No | empty | Wires the DB-backed impact and Wave 2 security triage lanes when set; unset leaves DB-backed impact routes unconfigured (local 503) |
| `ESHU_API_IMPACT_READ_MAX_CONNS` (env) | No | `2` | Per-replica impact reader pool ceiling |
| `ESHU_API_REPOSITORIES_READ_DSN` (env, secret) | No | empty | Wires the repositories and catalog lanes when set; unset leaves DB-backed repository routes unconfigured (local 503) |
| `ESHU_API_REPOSITORIES_READ_MAX_CONNS` (env) | No | `2` | Per-replica repositories reader pool ceiling |
| `ESHU_API_FINDINGS_READ_DSN` (env, secret) | No | empty | Wires the documentation, secrets-iam, IaC, Terraform drift, AWS runtime drift, Vault inventory, and documentation search lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_FINDINGS_READ_MAX_CONNS` (env) | No | `2` | Per-replica findings reader pool ceiling |
| `ESHU_API_PACKAGE_REGISTRY_READ_DSN` (env, secret) | No | empty | Wires the package-registry lanes when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_PACKAGE_REGISTRY_READ_MAX_CONNS` (env) | No | `2` | Per-replica package-registry reader pool ceiling |
| `ESHU_API_CONTENT_READ_DSN` (env, secret) | No | empty | Wires the content point-read and content-search lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CONTENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica content reader pool ceiling |
| `ESHU_API_SEARCH_READ_DSN` (env, secret) | No | empty | Wires the semantic-search lane (`POST /api/v0/search/semantic`) when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_SEARCH_READ_MAX_CONNS` (env) | No | `2` | Per-replica semantic-search reader pool ceiling |
| `ESHU_API_WORK_ITEMS_READ_DSN` (env, secret) | No | empty | Wires the work-items evidence, list, and detail lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_WORK_ITEMS_READ_MAX_CONNS` (env) | No | `2` | Per-replica work-items reader pool ceiling |
| `ESHU_API_SERVICE_CATALOG_READ_DSN` (env, secret) | No | empty | Wires the service-catalog correlations lane when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS` (env) | No | `2` | Per-replica service-catalog reader pool ceiling |
| `ESHU_API_CODEOWNERS_READ_DSN` (env, secret) | No | empty | Wires the codeowners ownership and batch ownership-resolve lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CODEOWNERS_READ_MAX_CONNS` (env) | No | `2` | Per-replica codeowners reader pool ceiling |
| `ESHU_API_COMPARE_READ_DSN` (env, secret) | No | empty | Wires the environment-compare lane (`POST /api/v0/compare/environments`) when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_COMPARE_READ_MAX_CONNS` (env) | No | `2` | Per-replica compare reader pool ceiling |
| `ESHU_API_SERVICES_READ_DSN` (env, secret) | No | empty | Wires the services context/story/api-surface/downstream-consumers lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_SERVICES_READ_MAX_CONNS` (env) | No | `2` | Per-replica services reader pool ceiling |
| `ESHU_API_REPLATFORMING_READ_DSN` (env, secret) | No | empty | Wires the replatforming selectors, rollups, plans, and ownership-packets lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_REPLATFORMING_READ_MAX_CONNS` (env) | No | `2` | Per-replica replatforming reader pool ceiling |
| `ESHU_API_ENTITY_READ_DSN` (env, secret) | No | empty | Wires the entity resolve/context lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_ENTITY_READ_MAX_CONNS` (env) | No | `2` | Per-replica entity reader pool ceiling |
| `ESHU_API_MANIFEST_READ_DSN` (env, secret) | No | empty | Wires the repository manifest-dependencies lane when set; unset leaves the lane unconfigured (local 503) |
| `ESHU_API_MANIFEST_READ_MAX_CONNS` (env) | No | `2` | Per-replica manifest reader pool ceiling |
| `ESHU_API_CORRELATIONS_READ_DSN` (env, secret) | No | empty | Wires the Kubernetes, observability, and runtime-declarations correlation lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CORRELATIONS_READ_MAX_CONNS` (env) | No | `2` | Per-replica correlations reader pool ceiling |
| `ESHU_API_INCIDENT_READ_DSN` (env, secret) | No | empty | Wires the incident context and PagerDuty fleet lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_INCIDENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica incident reader pool ceiling |
| `ESHU_API_CLOUD_READ_DSN` (env, secret) | No | empty | Wires the cloud resources, inventory, SSM host inventory, DNS records, resource-types, and runtime-drift lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CLOUD_READ_MAX_CONNS` (env) | No | `2` | Per-replica cloud reader pool ceiling |
| `ESHU_API_EVIDENCE_READ_DSN` (env, secret) | No | empty | Wires the evidence bundle, citations, relationships, admission-decisions, and deployable-unit packet lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_EVIDENCE_READ_MAX_CONNS` (env) | No | `2` | Per-replica evidence reader pool ceiling |
| `ESHU_API_INFRA_READ_DSN` (env, secret) | No | empty | Wires the infra resources, relationships, and relationships catalog/edges lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_INFRA_READ_MAX_CONNS` (env) | No | `2` | Per-replica infra reader pool ceiling |
| `ESHU_API_CICD_READ_DSN` (env, secret) | No | empty | Wires the CI/CD run-correlations, runs, and deployments lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_CICD_READ_MAX_CONNS` (env) | No | `2` | Per-replica CI/CD reader pool ceiling |
| `ESHU_API_FRESHNESS_READ_DSN` (env, secret) | No | empty | Wires the freshness changed-since and generations lanes when set; unset leaves those lanes unconfigured (local 503) |
| `ESHU_API_FRESHNESS_READ_MAX_CONNS` (env) | No | `2` | Per-replica freshness reader pool ceiling |

### Admin mutation writer and audit pools

Each of the 13 admin mutation operations wires when its dedicated writer
DSN and the shared `ESHU_API_ADMIN_WRITE_AUDIT_DSN` are set on distinct
non-superuser primary logins; unset leaves the operation unconfigured
(local `503 backend_unavailable`, zero pool opened).

| Operation | Route | Writer DSN (`*_MAX_CONNS` default `2`) |
| --- | --- | --- |
| `workflow_retire_unclaimed` | `POST /api/v0/admin/workflow-retire-unclaimed` | `ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN` |
| `collector_failures_acknowledge` | `POST /api/v0/admin/collector-failures/acknowledge` | `ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN` |
| `replay` | `POST /api/v0/admin/replay` | `ESHU_API_ADMIN_WRITE_REPLAY_DSN` |
| `reopen` | `POST /api/v0/admin/reopen` | `ESHU_API_ADMIN_WRITE_REOPEN_DSN` |
| `refinalize` | `POST /api/v0/admin/refinalize` | `ESHU_API_ADMIN_WRITE_REFINALIZE_DSN` |
| `recover_generations` | `POST /api/v0/admin/recover-generations` | `ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN` |
| `backfill` | `POST /api/v0/admin/backfill` | `ESHU_API_ADMIN_WRITE_BACKFILL_DSN` |
| `dead_letter` | `POST /api/v0/admin/dead-letter` | `ESHU_API_ADMIN_WRITE_DEAD_LETTER_DSN` |
| `skip` | `POST /api/v0/admin/skip` | `ESHU_API_ADMIN_WRITE_SKIP_DSN` |
| `reindex` | `POST /api/v0/admin/reindex` | `ESHU_API_ADMIN_WRITE_REINDEX_DSN` |
| `repository_retirements` | `POST /api/v0/admin/repository-retirements` | `ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN` |
| `scope_retirements` | `POST /api/v0/admin/scope-retirements` (`GET /api/v0/admin/scope-retirements/{id}`) | `ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_DSN` |
| `nvd_baseline_trip_close` | `POST /api/v0/admin/nvd-baseline-trip/close` | `ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_DSN` |

Shared audit pool for all admin mutation operations:
`ESHU_API_ADMIN_WRITE_AUDIT_DSN` (secret) and
`ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS` (default `2`).

### Auth library pools (G2–G7)

Auth library routes wire per pool when their DSN is set; unset leaves the
corresponding auth generation unconfigured (local `503 backend_unavailable`).
Use `eshu-api-l2-preflight` to verify that a manifest setting any auth pool
DSN supplies all required auth pools.

| Setting | Default | What it does |
| --- | --- | --- |
| `ESHU_API_AUTH_SESSION_DSN` / `ESHU_API_AUTH_SESSION_MAX_CONNS` | empty / `4` | Session read pool (`eshu_api_authlib_session`), required for G2 and `ESHU_API_UNIFIED_AUTH=1` |
| `ESHU_API_AUTH_AUDIT_DSN` / `ESHU_API_AUTH_AUDIT_MAX_CONNS` | empty / `2` | Governance-audit pool (`eshu_api_authlib_audit`), required for G2–G7 and `ESHU_API_UNIFIED_AUTH=1` |
| `ESHU_API_AUTH_ADMIN_READ_DSN` / `ESHU_API_AUTH_ADMIN_READ_MAX_CONNS` | empty / `2` | Admin read pool (`eshu_api_authlib_admin_read`, G3) |
| `ESHU_API_AUTH_SESSION_WRITE_DSN` / `ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS` | empty / `2` | Session write pool (`eshu_api_authlib_session_write`, G4) |
| `ESHU_API_AUTH_IDENTITY_LOGIN_DSN` / `ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS` | empty / `2` | Identity login pool (`eshu_api_authlib_identity_login`, G5a) |
| `ESHU_API_AUTH_IDENTITY_WRITE_DSN` / `ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS` | empty / `2` | Identity write pool (`eshu_api_authlib_identity_write`, G5b) |
| `ESHU_API_AUTH_ADMIN_WRITE_DSN` / `ESHU_API_AUTH_ADMIN_WRITE_MAX_CONNS` | empty / `2` | Admin write pool (`eshu_api_authlib_admin_write`, G6a) |
| `ESHU_API_AUTH_PROVIDER_WRITE_DSN` / `ESHU_API_AUTH_PROVIDER_WRITE_MAX_CONNS` | empty / `2` | Provider write pool (`eshu_api_authlib_provider_write`, G6b) |
| `ESHU_API_AUTH_PROVIDER_READ_DSN` / `ESHU_API_AUTH_PROVIDER_READ_MAX_CONNS` | empty / `2` | Provider read pool (`eshu_api_authlib_provider_read`, G6c) |
| `ESHU_API_AUTH_PROVIDER_PROBE_DSN` / `ESHU_API_AUTH_PROVIDER_PROBE_MAX_CONNS` | empty / `2` | Provider probe pool (`eshu_api_authlib_provider_probe`, G6d) |
| `ESHU_API_AUTH_SAML_LOGIN_DSN` / `ESHU_API_AUTH_SAML_LOGIN_MAX_CONNS` | empty / `2` | SAML login pool (`eshu_api_authlib_saml_login`, G7a) |
| `ESHU_API_AUTH_OAUTH_LOGIN_DSN` / `ESHU_API_AUTH_OAUTH_LOGIN_MAX_CONNS` | empty / `2` | OIDC/GitHub login pool (`eshu_api_authlib_oauth_login`, G7b) |

## Removed in `#888`

All 126 legacy `ESHU_API_*_COMPUTE` cutover flags were removed in
`eshu-hq/eshu-api#888` (see [ADR-0003](../decisions/0003-compute-flags-removed.md)).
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

Outside `/api/*`, `GET /health`, `GET /readyz`, and `GET /metrics` are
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
