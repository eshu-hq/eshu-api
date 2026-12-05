# Surface Inventory local compute (`eshu-hq/eshu-api#312`)

Boundary and parity contract for serving `GET /api/v0/surface-inventory`
locally inside `eshu-api` behind `ESHU_API_SURFACE_INVENTORY_COMPUTE`
(dark/OFF by default).

## Routing and flag behavior

- **Flag OFF (default):** Any value other than `"1"` or `"true"`
  (trimmed, case-insensitive) routes `GET /api/v0/surface-inventory` through
  the existing `g2TerminatedHandler` byte-for-byte. Boot reads only the
  two storeless G2 flags and constructs no library mux.
- **Flag ON (`1` or `true`):**
  - Boot enforces trimmed `ESHU_QUERY_PROFILE` in `{"", "production"}`;
    any other value refuses boot.
  - Empty `apiKey` logs one `ERROR` naming missing `"enforcement source (shared key)"`
    and leaves `surfaceInventoryLibrary` nil (`503` without `Retry-After`).
  - With non-empty `apiKey`, boot constructs one shared
    `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`,
    `Getenv: func(string) string { return "" }`,
    `Profile: "production"`, `AuthEnforcementConfigured: true`,
    `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
    `GovernanceAudit: nil`, `Instruments: nil`).

## Request confinement and fail-closed guarantees

- **Credential gate (`g2ReadGate`):**
  - Shared-key requests execute locally (`coreHits == 0`, verified statically
    via `TestZeroCore_G2PureLocalHandlers` and dynamically via counting core).
  - Scoped bearers, OIDC JWTs, `eshu_session`, and `__Host-eshu_session`
    relay via `g2RelayExplicit` without touching the local library.
  - Keyless requests, non-Bearer headers, and junk cookies return `401`
    locally (`coreHits == 0`, `libraryHits == 0`).
- **Path & method confinement:** Strictly `GET` on `/api/v0/surface-inventory`
  and `/api/v0/surface-inventory/` (`/api/v1/surface-inventory` arrives via
  `v1PrefixAliasMiddleware`). Subtree probes (`/api/v0/surface-inventory/extra`)
  and other methods return `404` without invoking the library or core;
  trailing `/` is forwarded to `NewCoreServeMux`, which returns `404`.
- **Null origin / null library:** `s.core == nil` or `library == nil` answers
  permanent local `503` (`outcomeLocal503`, empty `Retry-After`).
- **Bounded timeout & panic containment:** `api/library_panic.go` wraps
  every local library invocation in a `30s` context (`Retry-After: 1` `503`
  `local_retryable_503` if expired before write), an `eshu-api.library.local`
  OTEL span carrying `eshu.library.route`, `eshu_api_library_panics_total`,
  and one structured `ERROR` log without panic text.

## Parity and verification

- Differential tests (`api/g2_compute_parity_test.go`) verify parity
  against `coreserve.NewCoreServeMux` across defaults, `limit`/`offset`,
  invalid `limit`/`offset` (`400` plain JSON `WriteError`), `category` /
  `readiness` filters, `offset >= total`, both `Accept` MIME types
  (`application/json` and `application/eshu.envelope+json`), `truth.profile == "production"`,
  trailing-slash `404`, and `/api/v0/` Sunset vs `/api/v1/` rewrite.
