# Report bundle capture and validate read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for
`POST /api/v0/report/bundle/capture` (`eshu-hq/eshu-api#438`) and
`POST /api/v0/report/bundle/validate` (`eshu-hq/eshu-api#439`), part of epic
`#69`, taken against `eshu-api` `HEAD` `a95e405`. Both routes reside in frozen
`leafbWave` (`api/leafb_wave.go:76-77`, `Family: "cli_support"`,
`Serve: leafbServeGated`) behind `leafbWaveGate` (`api/leafb_terminate.go:128`),
already wired through `leafbWaveTerminal` -> `waveComputeTerminal`
(`api/wave_compute_terminal.go:98-112`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Storeless (0 PG, 0 Neo4j, 0 `poolbudget`, 0 goroutines)

| Issue | Route | Handler (`pin: internal/cli/support/handler.go`) | Body cap | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#438` | `POST /api/v0/report/bundle/capture` | `(*Handlers).captureBundle` (`:147-177`) | `8 MiB` (`8388608 B`) | Storeless | `WaveLaneReportBundleCapture` / `ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE` |
| `#439` | `POST /api/v0/report/bundle/validate` | `(*Handlers).validateBundle` (`:196-209`) | `1 MiB` (`1048576 B`) | Storeless | `WaveLaneReportBundleValidate` / `ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE` |

Both handlers are pure in-process functions of the caller-supplied request body
(`reportbundle.CheckTargetCredentials`, `reportbundle.Capture`,
`reportbundle.Validate`): zero PostgreSQL access, zero Neo4j access, zero
`poolbudget` allocations, and zero background goroutines.

## 2. Upstream `go/coreserve` prerequisite and binding `arbiter-eshu` rulings

1. **Not mounted by `coreserve.NewCoreServeMux` at `v0.9.0`/`v0.9.1`:** Both
   routes live in `pin: internal/cli/support/handler.go:42-43` (not
   `internal/query/serve_router.go`). Note that `go/coreserve/v0.9.1`
   (`acee2affaf`, `#12191`) already re-pinned parent commit `4670f146b535`
   without these mounts. Local compute requires tagging `go/coreserve`
   **`v0.9.2`** exporting `MountReportBundleCapture` and
   `MountReportBundleValidate` (staged against `4670f146b535`, zero schema
   migration bump) and pinning `v0.9.2` in `eshu-api`'s `go.mod`.
2. **Storeless local handlers:** Once pinned, mount each route onto its
   dedicated `*http.ServeMux` with zero store dependencies (`DB: nil`,
   `Graph: nil`, zero `poolbudget` delta, zero `graphread` consent).
3. **Wave compute lane registration:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (default OFF,
   `WaveComputeRequestBudget = 30 * time.Second`, fail-closed local `503` when
   unwired or unready with no `Retry-After`, and `503` with `Retry-After: 1` on
   local budget expiry). `leafbWaveTerminal` already delegates both routes to
   `waveComputeTerminal`, leaving `leafbWave` and `leafbWaveGate` untouched.

## 3. Wire contract

Both endpoints share strict request decoding via `decodeBody`
(`pin: internal/cli/support/handler.go:53-84`): `http.MaxBytesReader`,
`json.Decoder.DisallowUnknownFields()`, and a trailing-token check requiring
exactly one JSON object.

- **`#438` (`POST /api/v0/report/bundle/capture`):**
  - Body cap: `maxCaptureBodyBytes = 8 MiB` (`8388608 B`, `8 << 20`).
  - Required fields: non-empty `surface`, non-empty `target`, and `envelope`
    with `Data != nil || Error != nil`.
  - Errors (all via `querycontract.WriteErrorEnvelope`, `Accept` envelope-aware):
    - `400 Bad Request`: empty body, malformed JSON, unknown field, trailing
      tokens, or missing `surface`/`target`/`envelope`.
    - `413 Request Entity Too Large`: body exceeds `8388608` bytes.
    - `422 Unprocessable Entity`: `reportbundle.CheckTargetCredentials`
      rejection or any `reportbundle.Capture` refusal.
  - `200 OK` via `querycontract.WriteSuccess` carrying `bundle.Response.Truth`.
- **`#439` (`POST /api/v0/report/bundle/validate`):**
  - Body cap: `maxValidateBodyBytes = 1 MiB` (`1048576 B`, `1 << 20`).
  - Errors (via `querycontract.WriteErrorEnvelope`, `Accept` envelope-aware):
    `400` on decode failure, `413` over `1048576` bytes.
  - **No `422` path:** An invalid bundle returns `200 OK` via `WriteSuccess`
    with `ValidateVerdict{Valid: false, Message: ...}` and `truth: nil` (valid
    bundles return `ValidateVerdict{Valid: true}` with `truth: nil`).
- **Trailing slashes:** Both `/api/v0/report/bundle/capture/` and
  `/api/v0/report/bundle/validate/` return `404` on the mounted mux.

## 4. Auth matrix and rollback

- **Auth (`leafbWaveGate`):** Shared-key Bearer -> local compute (flag ON) or
  core forward (flag OFF); foreign Bearer or session cookie -> explicit relay
  (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE` and/or
  `ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE`; each route returns independently
  to `serveLeafBTerminated` with zero DB or schema impact.
