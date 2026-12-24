# Capabilities read census (epic #69, P0)

P0 record for `GET /api/v0/capabilities` (eshu-hq/eshu-api#197, part of
epic #69), taken against `eshu-api` `origin/main` `abdb2687`. At that pin
the route still forwards to the core origin: `api/leafb_wave.go:73` lists
it in `leafbWave` (`Family: "capabilities"`, `Serve: leafbServeGated`),
registered inside `leafbWaveGate` (`api/leafb_terminate.go:128-152`) by
`api/router.go:104-112`, where every shared-key call ends in
`serveLeafBTerminated` -> `forwardToCore(viaNative)`. This record changes
no code and claims no compute ownership (ADR-0002 section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise. Anything marked UNVERIFIED was not proven from code or a
live run.

## Classification

Pure in-memory static read. No PostgreSQL query, no Neo4j/NornicDB query,
no write, no audit append, no work-item claim, and zero `poolbudget`
impact.

| Issue | Route | Capability | Handler (`pin:`) | Data source (`pin:`) | PG / Graph statements |
|---|---|---|---|---|---|
| #197 | `GET /api/v0/capabilities` | `capability_catalog` (`CatalogKey`) | `query/capability/handler.go:105` (`(*Handler).list`) | Embedded `capabilitycatalog/data/catalog.generated.json` (`capabilitycatalog/load.go:18`, cached via `sync.Once` at `query/capability/handler.go:81-86`) | 0 PG / 0 Graph |

Router wiring: `completeCoreStatusRouter` (`pin: query/serve_router.go:448`)
instantiates `router.Capabilities = &capability.Handler{Profile: profile}`.
`(*Handler).Mount` (`pin: query/capability/handler.go:94-96`) registers
`"GET /api/v0/capabilities"`.

The embedded catalog artifact is static, bounded, and supported in every
profile (`production`, `local_authoritative`, `local_lightweight`). It
always reports `truth.basis = "runtime_state"`, `truth.freshness.state = "fresh"`,
and explanation `"embedded, generated capability catalog; no live backend read"`
(`pin: query/capability/handler.go:156-158`).

## Parameters and wire shapes

Query parameters parsed by `(*Handler).list` (`pin: query/capability/handler.go:112-135`):

| Parameter | Domain / default | Invalid input behavior |
|---|---|---|
| `limit` | `1..500`, default `12` (`DefaultLimit = 12`, `capabilitiesMaxLimit = 500`, `query/capability/handler.go:16-19`, `ParseBoundedLimit` at `:112`) | `400 Bad Request` |
| `offset` | `>= 0`, default `0` (`ParseOffset` at `:116`) | `400 Bad Request` |
| `view` | `compact` (default) or `full` (`ParseCatalogView` at `:120`) | `400 Bad Request` |
| `include_authorization` | `""`, `"false"` (default), `"true"` (`parseIncludeAuthorization` at `:174-184`) | `400 Bad Request` (`include_authorization must be true or false`) |
| `maturity` | Optional exact match against `string(entry.Maturity)` (`:129,194`) | Unrecognized values yield an empty page (`200`), not `400` |
| `owner` | Optional exact match against `entry.OwnerPackage` (`:130,197`) | Unrecognized values yield an empty page (`200`), not `400` |

Wire response shapes:

- **Default (`view=compact`, `include_authorization=false`):** `capabilities`
  contains `CompactEntry` items (omitting `profiles` and `proof_signals`);
  `authorization` is `emptyAuthorizationCatalog()` with non-nil zero-length
  slices (`:229-259`).
- **Full (`view=full`):** `capabilities` serializes `capabilitycatalog.Entry`
  directly (`:140-142`).
- **Authorization (`include_authorization=true`):** `authorization` carries
  the full embedded `catalog.Authorization` (`:151-154`).
- **Content negotiation:** `querycontract.WriteSuccess` (`:160-169`) serves
  both the plain JSON body (`version`, `authorization`, `capabilities`,
  `total`, `limit`, `offset`, `truncated`, `next_offset`) and the
  `Accept: application/eshu.envelope+json` `{data, truth, error}` envelope.

## Auth matrix

The route sits behind the untouched `leafbWaveGate`
(`api/leafb_terminate.go:128-152`) and the `authG6Seam` pass-through
(`api/router.go:109`).

| Credential class | Flag OFF (`ESHU_API_CAPABILITIES_COMPUTE` unset/false) | Flag ON (`ESHU_API_CAPABILITIES_COMPUTE=1`/`true`) |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential, CSRF-only cookie, or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture (preserved on the relay lane):

- `GET /api/v0/capabilities` is classified `scopedRouteTenantDataFree` in
  `pin: query/auth_scoped_routes_completeness.go:109`.
- `scopedCapabilityCatalogRoute` (`pin: query/auth/scoped_routes_capabilities.go:21-22`)
  and `ScopedRouteNeedsNoCallerGrant` (`pin: query/auth/browser_session_route_policy.go:242-256`)
  admit every valid credential class without requiring a caller grant or
  permission feature (used by `eshu-mcp` to probe forwarded credentials).
- The zero-core claim for this lane is `RouteClaim{Credential: "shared-key"}`
  only. Non-key Bearers and browser session cookies continue to relay
  explicitly through `leafbWaveGate`.

## Vehicle and seam

- **Vehicle:** `coreserve.NewCoreServeMux` at pinned `v0.8.2`, built with
  `DB: nil`, `Graph: nil`, `Getenv: nil` (filtered empty getter),
  `Profile: coreserve.QueryProfile("production")`, `APIKey: apiKey`,
  `AuthEnforcementConfigured: true` (when an API key or scoped-token chain
  is configured), `GovernanceAudit: nil`. No upstream PR is required.
- **Seam:** Introduce `leafbWaveTerminal(entry leafbRoute) http.HandlerFunc`
  in `api/` (parallel to `d3WaveTerminal` / `w8aWaveTerminal`), replacing
  the hardcoded `s.serveLeafBTerminated` in `api/router.go:109`. Only
  `case "/api/v0/capabilities":` switches on `ESHU_API_CAPABILITIES_COMPUTE`;
  all other `leafbWave` gated rows continue to return `serveLeafBTerminated`.
- **Flag:** `ESHU_API_CAPABILITIES_COMPUTE`, default OFF. OFF executes
  `serveLeafBTerminated` byte-identically with no library mux constructed.
- **Readiness gate:** Flag ON requires only a non-nil library handler (no
  DB or graph readiness flag). If the library handler is nil (e.g., missing
  enforcement source), the seam answers the local not-configured `503`
  without forwarding to core.
- **Trailing slash:** `api/router.go:110-111` registers both
  `GET /api/v0/capabilities` and `GET /api/v0/capabilities/`. The pinned
  library mux mounts only the exact path (`query/capability/handler.go:95`),
  so the trailing-slash spelling answers plain-text `404 page not found`
  from the library, matching core byte for byte.

## Parity axes

Two parity axes exist because the handler serves compile-time embedded data
and profile metadata rather than live stores:

1. **`Profile` (`truth.profile`):** `CoreServeDeps.Profile` must be set
   explicitly to `coreserve.QueryProfile("production")` to match core's
   deployed profile. Leaving it empty still normalizes to `production`
   (`query/capability/handler.go:73-78`), but pinning it explicitly prevents
   silent drift.
2. **Embedded catalog pin vs live core commit:** The response body comes
   from `internal/capabilitycatalog/data/catalog.generated.json` embedded in
   the pinned `github.com/eshu-hq/eshu/go` module
   (`v0.0.0-20261204204624-96d23482bb2d`). If live core runs a newer commit
   that modified `catalog.generated.json`, byte parity against live core
   requires bumping the `coreserve` / parent pin in `go.mod`. Against a core
   origin at the same parent commit, responses are byte-identical.

## Environment keys

- **New dest key:** `ESHU_API_CAPABILITIES_COMPUTE` (default OFF).
- **Handler environment reads:** Zero. `capability.Handler` reads no
  environment variables during construction or request handling.
- **`CoreServeDeps.Getenv`:** Pass `nil` or an empty allowlist getter.
  `NewCoreServeMux` builds cleanly with every router-construction env key
  empty (`DB: nil`, `Graph: nil`).

## Consistency, time bounds, and pool cost

- **Consistency:** Static embedded JSON loaded once per process via
  `sync.Once`. Zero backend I/O, zero transaction state, zero staleness
  relative to the pinned module version.
- **Time bounds:** Sub-millisecond in-memory filter and slice paging. Bound
  the local call with the standard 30 s request budget to stay uniform with
  sibling compute seams (`api/repositories_compute.go:76`).
- **Pool cost:** `0` PostgreSQL connections, `0` Neo4j connections, `0`
  `poolbudget` terms. `PrimaryDefaultDemand()` stays `55` of `124`.

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Invalid `limit` (`<=0`, `>500`, non-int), `offset` (`<0`, non-int), `view` (not `compact`/`full`), or `include_authorization` (not `""`/`true`/`false`) | `{"error": "Bad Request", "detail": "..."}` (or `{data:null, truth:null, error:{...}}` under `Accept: application/eshu.envelope+json`) |
| `401` | Gate (`leafbWaveGate`: missing credential, junk/CSRF cookie, empty `apiKey`) | Dest-written `WriteUnauthorized` (`error_code`, `message`, `correlation_id`), library never reached |
| `404` | Trailing slash `/api/v0/capabilities/` or unmatched child path | Plain text `404 page not found` from library mux |
| `500` | Embedded catalog load failure (unreachable for valid embedded artifact) | Fixed `catalogUnavailableMessage` via `tracing.WriteServerFailure` |
| `503` | Flag ON with unconfigured library handler or `s.core == nil` | Dest-written local `503` (`writeError`, no `Retry-After`) |

## Differential request set

Compare flag-ON local compute against both the standalone `coreserve` mux
and flag-OFF forward to a core origin at the same pin (status, headers, and
body byte-equal across both plain JSON and
`Accept: application/eshu.envelope+json`):

| Case | Request | Expected |
|---|---|---|
| Default compact | `GET /api/v0/capabilities` | `200`, `limit=12`, `offset=0`, empty non-null `authorization` slices |
| Full view + authz | `GET /api/v0/capabilities?view=full&include_authorization=true&limit=500` | `200`, full `Entry` items + populated `authorization` |
| Filtering + paging | `GET /api/v0/capabilities?maturity=ga&owner=query&limit=5&offset=2` | `200`, filtered slice with deterministic `total`/`truncated`/`next_offset` |
| Past-end offset | `GET /api/v0/capabilities?offset=99999` | `200`, empty `capabilities: []`, `truncated: false` |
| Invalid params (`400`) | `limit=0`; `limit=501`; `offset=-1`; `view=bogus`; `include_authorization=yes` | `400` |
| Trailing slash | `GET /api/v0/capabilities/` | `404` plain text |
| Auth matrix | Shared key (local, zero core); non-key Bearer (relay); `eshu_session` / `__Host-eshu_session` (relay); no auth / junk cookie (dest `401`, zero core) | Per auth matrix |
| Flag OFF | `ESHU_API_CAPABILITIES_COMPUTE=false` with shared key | Byte-identical forward (`viaNative`) |

## Leaves and rollback

| Leaf | Content | Depends on |
|---|---|---|
| L0 | This census (`docs/internal/decisions/capabilities-census.md`) | None |
| L1 | `leafbWaveTerminal` seam, `ESHU_API_CAPABILITIES_COMPUTE`, boot wiring (`DB: nil, Graph: nil`), zero-core `RouteClaim`, differential & auth-matrix suites | L0 |

Rollback: unset `ESHU_API_CAPABILITIES_COMPUTE`. The route returns to its
existing `serveLeafBTerminated` forward with no data migration or pool
teardown.

## Live-enablement blockers

Dark merge is unblocked: flag OFF constructs no library mux and opens no
connections.

1. **Pin alignment:** Before turning `ESHU_API_CAPABILITIES_COMPUTE=1` on
   in ops-qa or ops-prod, confirm the live core deployment's
   `catalog.generated.json` matches the pinned `github.com/eshu-hq/eshu/go`
   module version (`v0.0.0-20261204204624-96d23482bb2d`) if strict live
   catalog parity is expected.
2. **Flag-ON live proof:** Verify zero core-origin calls on shared-key
   `GET /api/v0/capabilities` and preserved relay on non-key Bearer and
   session cookies (ADR-0002 section 1).

## Not verified

- Live byte parity against ops-qa core-api (depends on core commit vs pin
  version at enablement time).
- Core-side verdict behavior for relayed OIDC/scoped/session callers on
  live ops-qa.
