# Collector extraction readiness local compute census (`eshu-hq/eshu-api#206`, `#207`)

P0 storeless census, HTTP wire-contract audit, auth matrix, binding
`arbiter-eshu` rulings, and deployment preconditions for flipping
`GET /api/v0/collector-extraction-readiness` (`#206`,
`g2CollectorExtractionReadinessPath`) and
`GET /api/v0/collector-extraction-readiness/{family}` (`#207`,
`g2CollectorExtractionReadinessFamPath`) to storeless local execution in
`eshu-api` behind `ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE`
(default OFF).

Pins: `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless
noted otherwise.

## 1. Upstream inventory and store usage (P0 storeless)

- **Upstream route handler:** `CollectorExtractionReadinessHandler`
  (`pin: internal/query/collector_extraction_readiness.go:29-38`),
  instantiated in `completeCoreStatusRouter`
  (`pin: internal/query/serve_router.go:440`) as
  `&CollectorExtractionReadinessHandler{Profile: profile}` and mounted by
  `APIRouter.Mount` (`pin: internal/query/handler.go:386-388`) via
  `(*CollectorExtractionReadinessHandler).Mount`
  (`pin: internal/query/collector_extraction_readiness.go:72-75`).
- **Admission pin:** `ExtractionReadinessReadAdmission` `v0`
  (`ExtractionReadinessReadAdmissionContractVersion = "v0"`,
  `pin: internal/query/collector_extraction_readiness_read_admission.go:21,74-77`).
  When `h.Reads` is `nil`, `h.reads()` falls back to
  `extractionReadinessStaticReader{}`
  (`pin: internal/query/collector_extraction_readiness.go:44-49`), which
  delegates solely to `extraction.Catalog()` and
  `extraction.Lookup(family)`
  (`pin: internal/query/collector_extraction_readiness_read_admission.go:88-98`).
- **Static policy catalog:** `catalog`
  (`pin: internal/extraction/catalog.go:76-113`) holds 15 statically
  authored `extraction.Profile` entries evaluated deterministically by
  `extraction.Evaluate` (`pin: internal/extraction/evaluate.go:56-81`)
  and sorted by `extraction.SortReadiness`
  (`pin: internal/extraction/evaluate.go:172-185`).
- **Stores touched (P0 storeless):**
  - PostgreSQL statements: **0** (`DB: nil`).
  - Neo4j / NornicDB Cypher statements: **0** (`Graph: nil`).
  - Filesystem reads: **0**.
  - Environment variable reads inside handler or `extraction`/`scope`: **0**.
  - Network calls / Redis / external RPCs: **0**.
  - `poolbudget` impact: **0** connections (zero entry in
    `cmd/eshu-api/boot_open_order_test.go`).
- **Pinned library compatibility:** Already mounted by
  `coreserve.NewCoreServeMux` (`coreserve@v0.9.0/coreserve.go:30-32` ->
  `pin: internal/query/serve.go:259-272` ->
  `pin: internal/query/serve_router.go:440`). No upstream `eshu` or
  `coreserve` PR is required.

## 2. Binding `arbiter-eshu` rulings

1. **Disjoint files + shared pure helpers:** Place request routing in
   `api/collector_extraction_readiness_compute.go` dispatched from
   `g2WaveTerminal` (`api/wave_compute_terminal.go:30-36`) and boot wiring
   in `cmd/eshu-api/collector_extraction_readiness_boot.go` (reusing
   `g2PureLaneTelemetry`, `g2PureQueryProfileEnv`, `g2PureQueryProfileValid`,
   and `buildG2PureMuxWithInstruments` from `cmd/eshu-api/g2_pure_boot.go:245-283`).
   Keep `api/g2_wave.go` and `api/g2_terminate.go` untouched (`TestG2Term_LaneFileHygiene`).
2. **`HEAD` parity, `{family}` guard, and closed spans/metrics:** Forward
   BOTH `GET` and `HEAD` to the `coreserve` mux (preserving Go 1.22+
   `http.ServeMux` / `core-api` parity rather than copying `#312`'s `HEAD -> 404`
   deviation in `api/g2_compute.go:162`). Reject multi-segment
   `/api/v0/collector-extraction-readiness/{family}/extra` locally with `404`
   without entering the library or core. Emit ONLY the closed constants
   `g2CollectorExtractionReadinessPath` and `g2CollectorExtractionReadinessFamPath`
   into `libraryPanicRoutes` (`api/library_panic.go`) and
   `libraryRouteSpanAttribute` (never raw `r.URL.Path`).

## 3. HTTP contract & differential parity details

- **Exact upstream route patterns (`pin: internal/query/collector_extraction_readiness.go:72-75`):**
  - `GET /api/v0/collector-extraction-readiness` -> `list`
  - `GET /api/v0/collector-extraction-readiness/{family}` -> `getFamily`
- **Query and path parameters:**
  - `limit` (on `#206`): default `100`, valid range `1..500`; invalid returns
    `400 Bad Request` (`"limit must be between 1 and 500"`, `ErrorCodeInvalidArgument`).
  - `{family}` (on `#207`): `strings.TrimSpace(r.PathValue("family"))`.
    Blank after trim (e.g. `%20`) -> `400` (`"family is required"`).
    Untracked or wrong case (`GIT`) -> `404`
    (`"collector family is not tracked by the extraction policy"`, `ErrorCodeNotFound`).
- **Response & error negotiation:**
  - `WriteSuccess` and `WriteContractError` (`pin: internal/query/querycontract/http.go:46-97`)
    both negotiate `Accept: application/eshu.envelope+json` into
    `ResponseEnvelope` (plain JSON otherwise).
- **Trailing slash and subtree probes:**
  - `api/g2_wave.go:121-128` registers both `pattern` and `pattern + "/"`.
  - Multi-segment paths (`/api/v0/collector-extraction-readiness/git/extra`)
    match the `{family}/` subtree pattern and MUST be rejected locally with `404`.
  - Trailing-slash spellings return `404 page not found` matching core.
- **Middleware headers:** `/api/v0/*` carries `Deprecation`/`Sunset`; `/api/v1/*`
  omits them via `v1PrefixAliasMiddleware`; `X-Correlation-ID` is echoed/minted.

## 4. Auth boundary and `coreserve.NewCoreServeMux` safety

- **Frozen G2 wave gate (`api/g2_wave.go:67-68,96-128`, `api/g2_terminate.go:144-190`):**
  - Shared-key `Bearer` -> `g2WaveTerminal` (local compute when flag ON, forward when OFF).
  - Foreign `Bearer` (scoped/OIDC) or session cookie (`eshu_session` / `__Host-eshu_session`) -> `g2RelayExplicit` (`viaRelay`).
  - Keyless, non-`Bearer`, junk cookie, or empty `s.apiKey` -> local `401` with zero core contact.
- **`coreserve.NewCoreServeMux` deps:**
  - `DB: nil`, `Graph: nil`, `Getenv: func(string) string { return "" }`,
    `APIKey: apiKey`, `AuthEnforcementConfigured: true`,
    `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`,
    `GovernanceAudit: nil`, `Profile: coreserve.QueryProfile("production")`,
    `Governance: coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != "")`.
  - Boot rejects any trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"`.

## 5. Failure modes, bounded execution, telemetry, and rollback

- **Flag OFF (default):** Byte-identical forward via `g2TerminatedHandler`; boot reads only the flag.
- **`s.core == nil` or `library == nil`:** Permanent local `503` (`outcomeLocal503`), zero `Retry-After`.
- **Bounded execution & panic containment:** `serveBoundedLibrary` (`30s` default budget, `Retry-After: 1` `503` on expiry, closed `libraryPanicRoutes` and span attr constants).
- **Family label (`api/family.go`):** `"other"`.
- **Rollback:** Unset `ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE`. Zero DB/poolbudget teardown.
