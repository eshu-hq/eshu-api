# Visualizations derive local compute (`eshu-hq/eshu-api#445`)

Boundary and parity contract for serving `POST /api/v0/visualizations/derive`
locally inside `eshu-api` behind `ESHU_API_VISUALIZATIONS_COMPUTE`
(dark/OFF by default).

## Routing and flag behavior

- **Flag OFF (default):** Any value other than `"1"` or `"true"`
  (trimmed, case-insensitive) routes `POST /api/v0/visualizations/derive`
  through `g2TerminatedHandler` byte-for-byte. Boot reads only the two
  storeless G2 flags and constructs no library mux.
- **Flag ON (`1` or `true`):**
  - Boot enforces trimmed `ESHU_QUERY_PROFILE` in `{"", "production"}`;
    any other value refuses boot.
  - Empty `apiKey` logs one `ERROR` naming missing `"enforcement source (shared key)"`
    and leaves `visualizationsLibrary` nil (`503` without `Retry-After`).
  - With non-empty `apiKey`, shares the single boot-built
    `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`,
    `Getenv: func(string) string { return "" }`,
    `Profile: "production"`, `AuthEnforcementConfigured: true`,
    `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
    `GovernanceAudit: nil`, `Instruments: nil`).

## Request confinement and fail-closed guarantees

- **Credential gate (`g2ReadGate`):**
  - Shared-key requests execute locally (`coreHits == 0`, proven statically
    via `TestZeroCore_G2PureLocalHandlers` and dynamically via counting core).
  - Foreign credential classes (`scoped bearer`, `OIDC`, `eshu_session`,
    `__Host-eshu_session`) relay via `g2RelayExplicit` without touching the library.
  - Keyless, non-Bearer, or junk-cookie requests return `401` locally.
- **Path & method confinement:** Strictly `POST` on
  `/api/v0/visualizations/derive` and `/api/v0/visualizations/derive/`
  (`/api/v1/visualizations/derive` arrives via `v1PrefixAliasMiddleware`).
  Subtree probes (`/api/v0/visualizations/derive/extra`) and non-`POST`
  methods return `404` without hitting the library or core; trailing `/`
  reaches `NewCoreServeMux`, which returns `404`.
- **Null origin / null library:** `s.core == nil` or `library == nil` answers
  permanent local `503` (`outcomeLocal503`, empty `Retry-After`).
- **Bounded timeout & panic containment:** `api/library_panic.go` wraps
  every local library invocation in a `30s` context (`Retry-After: 1` `503`
  `local_retryable_503` on deadline expiry before write), an
  `eshu-api.library.local` OTEL span carrying `eshu.library.route`,
  `eshu_api_library_panics_total`, and one `ERROR` log line without panic value text.

## Parity and verification

- Differential tests (`api/g2_compute_parity_test.go`) verify parity
  against `coreserve.NewCoreServeMux` across `service_story`,
  `evidence_citation`, `incident_context`, omitted/`null` `source_response`,
  invalid `view`/body/JSON `400`s (plain JSON `WriteError`, never
  `application/eshu.envelope+json`), `source_truth.profile` preservation
  and `local_lightweight` fallback, both `Accept` MIME types (`application/json`
  and `application/eshu.envelope+json`), trailing-slash `404`, and
  `/api/v0/` Sunset vs `/api/v1/` rewrite.
