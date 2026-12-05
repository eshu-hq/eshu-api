# Service report composition census (`eshu-hq/eshu-api#442`)

P0 store census, wire-contract parity audit, and prerequisite gates for
migrating `POST /api/v0/service/report/compose` (`cli_support` family)
to storeless local execution in `eshu-api`.

Status on `go/coreserve v0.8.2`: **Censused; runtime flip deferred behind
`go/coreserve/v0.9.0` tag gate and primary migration-424 DB precondition.**

## 1. Upstream inventory and P0 store census

- **Route & family:** `POST /api/v0/service/report/compose` in
  `api/family.go` (`cli_support` prefix `/service/report/compose`) and
  `api/leafb_wave.go` (`leafbWave`). Currently wave-gated (`leafbServeGated`
  shared-key termination / explicit relay for foreign credentials).
- **Upstream handler:** `Handlers.composeReport` in
  `internal/cli/support/handler.go` (in `github.com/eshu-hq/eshu/go`).
- **Stores touched (P0 storeless):**
  - Postgres statements: **0** (`DB: nil` required).
  - Neo4j / NornicDB Cypher statements: **0** (`Graph: nil` required).
  - Poolbudget connections: **0**.
  - `composeReport` performs pure deterministic synthesis/citation assembly
    over the request JSON payload (`ComposeRequest` in `handler.go:147-152`
    and `openapi/paths/cli/compose.go:22-30`):
    - `dossier` (`map[string]any`, required non-empty — `len(req.Dossier) == 0`
      answers `400` `"dossier is required"`)
    - `truth` (`*querycontract.TruthEnvelope`, optional)
    - `supply_chain` (`map[string]any`, optional; when non-nil, appends
      `serviceintel.FromSupplyChainInventory`)
    - `supply_chain_truth` (`*querycontract.TruthEnvelope`, optional)
    - Decoded with `json.NewDecoder(r.Body)` + `DisallowUnknownFields()`,
      rejecting unknown fields, empty bodies, malformed JSON, and trailing
      JSON tokens.

## 2. Wire contract & envelope parity traps

Unlike `#312` (`GET /api/v0/surface-inventory`) and `#445`
(`POST /api/v0/visualizations/derive`), `#442` does **not** use
`querycontract.WriteError` for error responses:

- **Body size limit:** `decodeBody` (`handler.go:53-84`) wraps `r.Body` with
  `http.MaxBytesReader(w, r.Body, maxComposeBodyBytes)` where
  `maxComposeBodyBytes = 1 << 20` (1 MiB). Bodies exceeding 1 MiB trigger
  `*http.MaxBytesError` during JSON decode and return `413`.
- **Status codes (`200`, `400`, `413`, `500` only):** `decodeBody` and
  `composeReport` (`handler.go:53-92,147-176`; `openapi/paths/cli/compose.go:34-46`)
  return only:
  - `200 OK` via `querycontract.WriteSuccess(w, r, http.StatusOK, report, report.Truth)`
    (honoring `Accept: application/eshu.envelope+json` vs `application/json`).
  - `400 Bad Request` via `querycontract.WriteErrorEnvelope` (empty body,
    malformed JSON, unknown fields via `DisallowUnknownFields()`, trailing
    JSON objects, or missing/empty `dossier`).
  - `413 Request Entity Too Large` via `querycontract.WriteErrorEnvelope`
    (body > 1 MiB).
  - `500 Internal Server Error` on unexpected server error
    (`openapi/paths/cli/compose.go:45`).
  - `composeReport` has **no `422`** path.
  - Consequence for differential parity: when `Accept: application/eshu.envelope+json`
    (`api.EnvelopeMIME`) is sent, `400` and `413` responses from `#442`
    render `ResponseEnvelope{Error: ...}` (`{"error":{"code":...,"message":...}}`)
    via `querycontract.WriteErrorEnvelope`, whereas `#312` and `#445` use
    `querycontract.WriteError` and always render plain `{"error":...,"detail":...}`
    ignoring `Accept` (both use `Content-Type: application/json; charset=utf-8`).

## 3. Blocking prerequisite gates (`go/coreserve v0.8.2`)

1. **`go/coreserve/v0.9.0` tag gate (API surface missing in `v0.8.2`):**
   - On upstream `core-api`, `POST /api/v0/service/report/compose` is
     mounted via `ExtraMounts -> mountCoreCLISupport` rather than
     `BuildCoreRouter`.
   - At the current `eshu-api` pin (`go/coreserve v0.8.2`), `coreserve.NewCoreServeMux`
     explicitly excludes `internal/cli/support`, `APIRouter`, and
     `ExtraMounts` (`coreserve@v0.8.2/doc.go`).
   - Implementing `#442` cleanly without re-implementing upstream logic
     requires bumping `go/coreserve` to `v0.9.0` (an upstream tag that
     mounts `internal/cli/support` storelessly inside `coreserve`), plus
     updating `scripts/coreserve-v0.8.2-closure.txt` and
     `scripts/check-parity.sh` parity pins.
2. **Migration-424 DB precondition (deployment ordering gate):**
   - `go/coreserve v0.8.2` embeds upstream schema migrations up through
     migration `423` (`446` files).
   - Moving the pinned `eshu` parent to `go/coreserve/v0.9.0` brings in
     migrations `424+`, which advances the embedded schema baseline
     against which `coreserve.ProbeAdminMutationSchema` and reader/writer
     probes compare live PostgreSQL ledgers.
   - **Operational rule:** Target PostgreSQL primaries MUST apply
     migration `424+` before any `eshu-api` build pinned on
     `go/coreserve/v0.9.0` rolls out — even for storeless `#442` flags —
     so enabled admin mutation and reader boot probes do not fail schema
     compatibility checks.

## 4. Planned design for follow-up PR (`go/coreserve v0.9.0+`)

Once `go/coreserve/v0.9.0` and migration `424+` are cleared:

- Gate behind default-OFF `ESHU_API_SERVICE_REPORT_COMPUTE` (read once at
  boot; zero `poolbudget` entry).
- Route via minimal `leafb` terminal selector into a dedicated storeless
  handler: keep `leafb_wave.go` and `leafb_terminate.go` free of
  `coreserve`/`sync`/`json`/store/parse imports (enforced via
  `scripts/check-parity.sh` and lane file-hygiene checks mirroring
  `TestG2Term_LaneFileHygiene`), and prove zero reachable core-sink call
  paths from the local handler closure via `AssertNoCorePath`
  (`api/zerocore_census_test.go`, mirroring `TestZeroCore_G2PureLocalHandlers`).
- Execute through the shared `serveBoundedLibrary` containment runner
  (`30s` bounded context, `Retry-After: 1` local `503` `local_retryable_503`,
  `eshu-api.library.local` OTEL span, `eshu_api_library_panics_total{route="/api/v0/service/report/compose"}`
  closed vocabulary extension).
- Verify differential parity across `200`, `400` (`WriteErrorEnvelope`,
  including `DisallowUnknownFields()` and empty `dossier`), `413`
  (`> 1 MiB` `WriteErrorEnvelope`), and `Accept` header variants.
