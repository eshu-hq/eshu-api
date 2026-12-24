# Answer quality score read census (epic #69, P0)

P0 record and binding `arbiter-eshu` Fork 3 rulings for
`POST /api/v0/answer-quality/score` (`eshu-hq/eshu-api#337`), part of epic
`#69`. The route resides in frozen `leafbWave` (`api/leafb_wave.go:74`,
`Family: "cli_support"`, `Serve: leafbServeGated`) behind `leafbWaveGate`
(`api/leafb_terminate.go:128`), wired through `leafbWaveTerminal` ->
`waveComputeTerminal` (`api/wave_compute_terminal.go:112-125`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.4` (tag
`67bcc9ce7397`), `github.com/eshu-hq/eshu/go`
`v0.0.0-20261206140145-31b6dc7a9fb7` (456 migrations). Upstream paths below
(`pin:`) are under that `eshu/go` module unless noted otherwise.

## 1. Classification — Storeless (0 PG, 0 Neo4j, 0 `poolbudget`, 0 goroutines)

| Issue | Route | Handler (`pin: internal/cli/support/handler.go`) | Body cap | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#337` | `POST /api/v0/answer-quality/score` | `(*Handlers).scoreEvidence` (`:213-264`) | `1 MiB` (`1048576 B`) | Storeless | `WaveLaneAnswerQualityScore` / `ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE` |

The handler is a pure in-process function of the caller-supplied request body
(`answerquality.ParseEvidence`, `answerquality.Score`): zero PostgreSQL access,
zero Neo4j access, zero `poolbudget` allocations, zero HTTP egress, and zero
background goroutines.

## 2. Upstream `go/coreserve` pin and binding `arbiter-eshu` rulings

1. **`go/coreserve` `v0.9.4` (`67bcc9ce7397`, parent `31b6dc7a9fb7`):**
   Exports `coreserve.MountAnswerQualityScore(mux *http.ServeMux) error`
   (`coreserve/answer_quality.go`), registering ONLY
   `POST /api/v0/answer-quality/score` onto a dedicated `*http.ServeMux` while
   leaving sibling CLI-support routes and query routes unmounted. Transitive
   closure delta vs `v0.9.3`: `+0` packages (`542` package lines in
   `scripts/coreserve-v0.9.4-closure.txt`); upstream diff
   `17d640193f8d..31b6dc7a9fb7` introduces zero SQL table or column grant
   deltas across all internal reader packages.
2. **Storeless local boot (`cmd/eshu-api/answer_quality_score_boot.go`):**
   Follows the `cmd/eshu-api/report_bundle_boot.go` pattern:
   - Flag OFF (default): never called by `applyWaveComputeLanes`; reads nothing
     else, mounts no mux, allocates no OTEL providers, and leaves
     `serveLeafBTerminated` byte-identical.
   - Flag ON: refuses boot when trimmed `ESHU_QUERY_PROFILE` is neither `""`
     nor `"production"` before inspecting `APIKey`, mounting, or building
     telemetry; fails closed unwired when `deps.APIKey == ""` (`401` at
     `leafbWaveGate` externally, local `503 unconfigured` defense-in-depth on
     direct terminal calls); mounts `coreserve.MountAnswerQualityScore(mux)`;
     reuses or initializes shared OTEL providers via `deps.waveTelemetry()`
     only after mount succeeds; preserves `/api/v1/` `Path` and `RawPath`
     rewriting via `reportBundleV1AliasHandler` (and `v1PrefixAliasMiddleware`
     on the full HTTP chain).
3. **Wave compute lane, 30 s budget, and panic containment:**
   Registered in `api/wave_compute_lanes.go` (`WaveLaneAnswerQualityScore` /
   `AnswerQualityScoreComputeEnvVar`) and `api/wave_compute_table.go`
   (`containPanic: true`). Local calls execute under
   `WaveComputeRequestBudget = 30 * time.Second` (`503` + `Retry-After: 1` with
   `details.reason="timeout"` on expiry) and `api/library_panic.go`
   `callLibraryWithPanicContainment` (`eshu-api.library.local` span carrying
   closed-table `eshu.library.route="/api/v0/answer-quality/score"`,
   `eshu_api_library_panics_total{route="/api/v0/answer-quality/score"}`
   counter, fixed `500` on pre-write panic without echoing the panic value,
   `http.ErrAbortHandler` on post-write panic or direct abort).

## 3. Wire contract

- **Method & path:** `POST /api/v0/answer-quality/score` (plus
  `/api/v1/answer-quality/score` alias without `Deprecation` header; trailing
  slash `/api/v0/answer-quality/score/` and `/api/v1/answer-quality/score/`
  answer `404` matching core).
- **Body cap:** `maxScoreBodyBytes = 1 MiB` (`1048576 B`, `1 << 20`). Requests
  of exactly `1048576` bytes are accepted; `1048577+` bytes answer
  `413 Request Entity Too Large` via `querycontract.WriteErrorEnvelope`.
- **Strict JSON decode & validation:** `json.Decoder.DisallowUnknownFields()`,
  trailing-token check (`"request body must hold one JSON object"`), empty body
  refusal, and `answerquality.ParseEvidence` validation all return
  `400 Bad Request` (`ErrorCodeInvalidArgument`).
- **Success:** `200 OK` via `querycontract.WriteSuccess` with
  `answerquality.Score(evidence)` and `truth: nil`, negotiating plain JSON
  (`Accept: ""` or `application/json`) and `application/eshu.envelope+json`
  identically to core.

## 4. Auth matrix and rollback

- **Auth (`leafbWaveGate`):** Shared-key Bearer -> local compute (flag ON,
  `via="native"`, `outcome="local_ok"`, zero core-origin HTTP calls) or core
  forward (flag OFF); foreign Bearer or valid `eshu_session` /
  `__Host-eshu_session` cookie -> explicit relay (`via="relay"`); keyless, junk
  cookie, empty session cookie, CSRF-only cookie, or empty `ESHU_API_KEY` ->
  local `401` with zero core contact.
- **Rollback:** Unset `ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE`; the route
  returns cleanly to `serveLeafBTerminated` with zero DB, graph, or schema
  impact.

## 5. Paired local-vs-relay benchmark evidence (`-count=5`)

Command (linux/arm64, 16 vCPU, full production `Server.Handler` chain over real
`coreserve.MountAnswerQualityScore`, metric boundary excludes network transit
outside loopback):

```text
go test -bench='BenchmarkAnswerQualityScore' -benchmem -count=5 -run='^$' ./api
```

| Leg | 5-run `ns/op` median | 5-run `B/op` median | 5-run `allocs/op` median |
|---|---|---|---|
| `BenchmarkAnswerQualityScoreLocalRead-16` (flag ON, 0 HTTP hops) | `28541 ns/op` (`28.54 µs/op`) | `22605 B/op` | `180 allocs/op` |
| `BenchmarkAnswerQualityScoreRelayRead-16` (flag OFF, 1 loopback hop) | `74554 ns/op` (`74.55 µs/op`) | `66291 B/op` | `282 allocs/op` |
| **Local / Relay ratio** | **0.38x** (`2.61x` faster, `-61.7%`) | **0.34x** (`-65.9%`) | **0.64x** (`-36.2%`) |
