# Ask read census (epic #69, P0)

P0 record for `POST /api/v0/ask` (eshu-hq/eshu-api#338, part of epic #69),
taken against `eshu-api` `origin/main` `abdb2687`. At that pin the route
still forwards to the core origin: `api/leafb_wave.go:79` lists it in
`leafbWave` (`Family: "ask"`, `Serve: leafbServeGated`), registered inside
`leafbWaveGate` (`api/leafb_terminate.go:128-152`) by `api/router.go:104-112`,
where every shared-key call ends in `serveLeafBTerminated` ->
`forwardToCore(viaNative)`. This record changes no code and claims no
compute ownership (ADR-0002 section 1).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.8.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261204204624-96d23482bb2d`.
Upstream paths below (`pin:`) are under `internal/` (or `cmd/` where
prefixed) of that module. Anything marked UNVERIFIED was not proven from
code or a live run.

## Classification

Orchestrated read-only agent endpoint with **zero direct PostgreSQL or
Neo4j store handles**. Zero direct PG queries, zero direct Neo4j queries,
and zero `poolbudget` impact.

| Issue | Route | Capability / Permission | Handler (`pin:`) | Runtime I/O | Direct PG / Graph handles |
|---|---|---|---|---|---|
| #338 | `POST /api/v0/ask` | `ask_search.ask` (`PermissionFeatureAskSearch`, `query/ask/handler.go:203-210`) | `(*ask.Handler).handleAsk` / `handleAskSSE` (`query/ask/handler.go:202-260`, `query/ask/sse.go:74`) | In-process `http.Handler` MCP read-only tool dispatch (`engine.NewMCPRunner`) + outbound operator-configured LLM HTTP calls (`ask/provider`) | 0 PG / 0 Graph |

How live core wires Ask (`pin: cmd/core-api/main.go:288-335`):

- `askwiring.BuildAskHandler(getenv, inner, apiKey, logger)` builds an
  `ask.Handler` backed by `engine.Engine` (when `ESHU_ASK_ENABLED=true`
  and an `agent_reasoning` provider profile + adapter succeed) or a
  default-off `ask.Handler{Asker: nil}` (which answers `503` with
  `{"state":"unavailable","reason":"ask is not enabled; ..."}`,
  `pin: query/ask/handler.go:219-225`).
- `askwiring.BuildNarrationPosture(getenv, askResult.AdapterReady())`
  builds the governed default-closed narration posture closure, injected
  into the engine via `askResult.SetPosture(posture)`.
- `inner` is a deferred `http.Handler` resolved to the fully mounted mux
  after `NewCoreServeMux` returns (`cmd/core-api/main.go:289,334`). Every
  read-only MCP tool call (`toolsetExcludingAsk`, excluding `"ask"` to
  prevent recursion, `pin: askwiring/askwiring.go:320-330`) dispatches
  through `inner` with the caller's forwarded credentials
  (`ContextWithCallerRequestCredentials`, `askwiring.go:343,358`).

Module and package footprint:

- **Zero new third-party modules** relative to `coreserve@v0.8.2`
  (everything under `internal/ask*` and `internal/askwiring` uses Go stdlib
  plus already-linked dependencies).
- Pulls `+48` internal packages from `github.com/eshu-hq/eshu/go`;
  `internal/ask/sandbox` is excluded (not imported by `askwiring`).

## Gap at `coreserve@v0.8.2`

`coreserve.NewCoreServeMux` (`pin: query/serve.go:259-272`) does NOT mount
`POST /api/v0/ask`:

- Only `NewCoreTestMux` (`pin: query/serve.go:274-289`) mounts a stub
  `(&AskHandler{}).Mount(mux)` at line 287 because the real engine lives
  outside package `query` (`internal/askwiring` -> `internal/ask/engine` ->
  `internal/mcp` -> `internal/query`, which would cycle if `query` imported
  `askwiring`).
- Live `cmd/core-api/main.go:288-335` mounts Ask via `ExtraMounts`
  (`mountCoreAsk(askResult.Handler)`).
- `go/coreserve@v0.8.2` exports no constructor for `askwiring`. Therefore,
  an upstream `coreserve` export is required before `eshu-api` can wire
  live Ask locally.

## Binding arbiter ruling (Shape A)

### Upstream (`github.com/eshu-hq/eshu/go/coreserve`)

Add `go/coreserve/ask.go` exporting ONE narrow builder (no `HTTPClient`
injection knob, no `MountAsk` twin):

- **`BuildAsk(deps AskDeps) AskResult`:**
  - Builds the Ask handler via `askwiring.BuildAskHandler` and the
    narration posture via `askwiring.BuildNarrationPosture(deps.Getenv, res.AdapterReady())`.
  - Calls `res.SetPosture(posture)` internally before returning so callers
    cannot forget to wire governed narration posture.
  - `AskResult` exposes:
    - `Handler http.Handler` (mounted `ask.Handler`, default-off `503` when
      Ask is disabled or provider adapter construction fails)
    - `AdapterReady() bool`
    - `NarrationPosture() func() AnswerNarrationStatus` (also consumable
      later by `#282` `GET /api/v0/status/answer-narration`)
  - No `HTTPClient` field on `AskDeps` and no separate `MountAsk` helper.

### Destination (`eshu-hq/eshu-api`)

- **Flag:** `ESHU_API_ASK_COMPUTE` (default OFF), gated behind a
  `leafbWaveTerminal` case for `POST /api/v0/ask` and the untouched
  `leafbWaveGate` (`api/leafb_terminate.go:128-152`).
- **Default-off parity when `ESHU_API_ASK_COMPUTE=1`:** Attach the
  built `AskHandler` (even when `ESHU_ASK_ENABLED` is unset/false on
  ops-qa) whenever `ESHU_API_ASK_COMPUTE=1` so `POST /api/v0/ask` returns
  core's exact `503` JSON (`{"state":"unavailable","reason":"ask is not enabled; ..."}`)
  byte-identically on ops-qa rather than a dest-synthesized `503`.
- **Deferred `InProcessHandler` -> `Server.Handler`:** Wire `AskDeps.InProcessHandler`
  to a deferred holder set to `Server.Handler` once constructed so Ask's
  in-process MCP tool calls route through `eshu-api`'s own full mux (hitting
  local compute for already-migrated routes and relaying unmigrated routes
  transparently without bypassing auth or middleware).
- **Write deadline via `http.ResponseController.SetWriteDeadline` (BOTH
  SSE and sync Ask):**
  - `cmd/eshu-api/main.go:140,153` sets global
    `serverWriteTimeout = 45 * time.Second` on the `http.Server`. That
    global `45 s` timeout stays unchanged for every other route (and keeps
    `minDrainBudget` in `cmd/eshu-api/drain_config.go:54` intact).
  - Multi-iteration LLM reasoning + tool-call turns can exceed `45 s` in
    BOTH SSE (`Accept: text/event-stream`) AND synchronous JSON Ask modes.
  - Inside the Ask local terminal, use
    `http.NewResponseController(w).SetWriteDeadline(...)` to clear/extend
    the per-request write deadline while the Ask engine runs, and apply a
    bounded 45 s socket `Write`/`Flush` deadline on response writes so a
    stalled client socket cannot hang a goroutine indefinitely.
- **`Flush()` + `Unwrap()` on response-writer wrappers:**
  - `api/instrument.go:78-97`: `statusWriter` already implements `Flush()`
    but currently lacks `Unwrap() http.ResponseWriter`. Add `Unwrap()` to
    `statusWriter` so `http.NewResponseController(w)` can traverse through
    the `instrumented` middleware to the underlying `net/http` writer.
  - Dedicated `askStatusWriter` in the Ask compute seam MUST implement
    BOTH `Flush()` (required by `handleAskSSE` at `pin: query/ask/sse.go:106`,
    which otherwise answers `500` `errSSEFlushUnsupported`) AND `Unwrap()`
    (required by `http.ResponseController.SetWriteDeadline`).
- **Allowlisted + collision-guarded `askGateGetenv`:**
  Never pass the unfiltered process environment into `coreserve.BuildAsk`.
  `askGateGetenv` permits ONLY:
  1. The **5 static Ask keys**:
     - `ESHU_ASK_ENABLED` (`pin: askwiring/askwiring.go:27`)
     - `ESHU_ASK_NARRATION_ENABLED` (`pin: askwiring/askwiring.go:34`)
     - `ESHU_ASK_MAX_ITERATIONS` (`pin: askwiring/askwiring.go:43`)
     - `ESHU_ASK_MAX_TOOL_CALLS_PER_TURN` (`pin: askwiring/askwiring.go:48`)
     - `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` (`pin: askwiring/askwiring.go:276`)
  2. **Plus 1 collision-guarded credential `Handle`:** the exact
     `profile.CredentialSource.Handle` env var name parsed from the
     selected `agent_reasoning` profile when
     `Kind == environment_variable` (`pin: ask/provider/credential.go:20-31`).
     The collision guard rejects any `Handle` that collides with `eshu-api`
     or core runtime secrets/flags/DSNs (e.g., `ESHU_*` prefix, `DATABASE_URL`,
     `PG*`, etc.) so a misconfigured or untrusted profile JSON cannot
     exfiltrate another lane's secret into an outbound provider header.

## Request shapes, SSE, and auth matrix

Request body (`pin: query/ask/handler.go:127-130,227-242`):

- JSON `{"question": "...", "format": "..."}`. Missing/empty `question` or
  malformed JSON answers `400` (`{"error":"bad_request","detail":"..."}`).
- `Accept: text/event-stream` dispatches to `handleAskSSE`
  (`pin: query/ask/sse.go:74`), streaming validated narration `token`,
  `tool_call_started`, and `trace_entry` events (falling back to
  `handleAskSSESync` on `ask.ErrNoStreaming`).

Auth gate: untouched `leafbWaveGate` (`api/leafb_terminate.go:128-152`).

| Credential class | `ESHU_API_ASK_COMPUTE` OFF | `ESHU_API_ASK_COMPUTE` ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact (for Ask itself; inner unmigrated tool routes still relay via `Server.Handler`) |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential, CSRF-only, or junk cookie | dest `401`, zero core contact | dest `401`, zero core contact |
| Server with empty `apiKey` | dest `401`, zero core contact | dest `401`, zero core contact |

Core-side scoped-token posture: `POST /api/v0/ask` is classified
`scopedRouteTransitive` (`pin: query/auth_scoped_routes_completeness.go:233`,
`query/auth/scoped_routes.go:98`): tenant scoping is enforced transitively
when inner MCP tool calls re-authenticate the caller's credentials. On
`eshu-api`, foreign credential classes continue to relay explicitly through
`leafbWaveGate`; the zero-core claim is `RouteClaim{Credential: "shared-key"}`
only.

## Consistency, time bounds, and pool cost

- **Consistency:** Inherited from each inner MCP read-only tool call
  dispatched through `Server.Handler`. Ask itself holds no store handles
  and writes nothing.
- **Time bounds:**
  - Global `http.Server.WriteTimeout` remains `45 s`.
  - Ask local terminal manages the per-request write deadline via
    `ResponseController.SetWriteDeadline` for both sync and SSE, bounding
    actual socket `Write`/`Flush` operations at `45 s`.
  - Engine iteration and tool-call ceilings are bounded by
    `MaxAskIterationsCeiling = 32` and `MaxAskToolCallsPerTurnCeiling = 16`
    (`pin: askwiring/askwiring.go:54,58`).
- **Pool cost:** `0` direct PG connections, `0` direct Neo4j connections,
  `0` `poolbudget` terms (`PrimaryDefaultDemand()` unchanged). Inner tool
  calls reuse the existing per-lane pools and `graphread` slots.

## Error shapes

| Status | When | Body |
|---|---|---|
| `400` | Invalid JSON or blank `question` (when enabled) | `{"error": "bad_request", "detail": "..."}` (`query/ask/handler.go:229-241`) |
| `401` | Gate (`leafbWaveGate`) | Dest-written `WriteUnauthorized`, handler never reached |
| `403` | Missing `ask_search.ask` feature or data class | `querycontract.WritePermissionDenied` (`query/ask/handler.go:203-210`) |
| `404` | Trailing slash `/api/v0/ask/` | Plain text `404 page not found` |
| `500` | SSE request where response writer lacks `http.Flusher` (prevented by `askStatusWriter.Flush()` + `statusWriter.Flush()`) | `errSSEFlushUnsupported` via `tracing.WriteServerFailure` (`query/ask/sse.go:26,106`) |
| `503` | Default-off (`Asker == nil`) or engine failure | `{"state":"unavailable","reason":"..."}` (`query/ask/handler.go:219-225,251-255`) — never leaks provider error bodies or credentials |
| `503` | Seam: `s.core == nil` or nil Ask handler | Dest-written local `503` (`writeError`, no `Retry-After`) |

## Differential request set

Compare flag-ON local compute against flag-OFF forward to core at the same
pin:

| Case | Request | Expected |
|---|---|---|
| Default-off parity (`ESHU_ASK_ENABLED` unset) | `POST /api/v0/ask` `{"question":"what services exist?"}` | Byte-identical `503` `{"state":"unavailable","reason":"ask is not enabled; ..."}` |
| Enabled sync Ask (stub LLM HTTP server) | `POST /api/v0/ask` `{"question":"..."}` | `200`, `answer_prose`, `query_trace` showing in-process `Server.Handler` dispatch |
| Enabled SSE Ask (`Accept: text/event-stream`) | `POST /api/v0/ask` with `Accept: text/event-stream` | `200` `text/event-stream`, flushed `token`/`tool_call_started`/`trace_entry` events (proves `Flush()` + `Unwrap()` through `instrumented`) |
| Long turn past `45 s` `serverWriteTimeout` (unit with shortened server `WriteTimeout`) | Both sync JSON and SSE Ask taking `> WriteTimeout` | `200` (not truncated/reset), proving `ResponseController.SetWriteDeadline` works on both paths |
| Invalid inputs (`400`, when enabled) | Malformed JSON; `{"question":"   "}` | `400` `bad_request` |
| Trailing slash | `POST /api/v0/ask/` | `404` plain text |
| `askGateGetenv` collision guard | Profile with `Handle: "ESHU_API_KEY"` or `Handle: "ESHU_API_FINDINGS_READ_DSN"` | Rejected (returns empty string); adapter fails closed to default-off `503` |
| Auth matrix | Shared key (local); non-key Bearer & session cookie (relay); unauth / junk cookie (dest `401`, zero core) | Per auth matrix |

## Leaves and rollback

| Leaf | Content | Depends on | Status |
|---|---|---|---|
| L0 | This census (`docs/decisions/ask-census.md`) | None | Landed |
| L1 (upstream `eshu-hq/eshu`) | `go/coreserve/ask.go` (`BuildAsk(AskDeps) AskResult` with `Handler`, `AdapterReady()`, `NarrationPosture()`, internal `SetPosture`), tag `coreserve` `v0.9.0` | L0 | Landed (`coreserve v0.9.0`, pinned in `eshu-api` at `fbaf68b6`) |
| L2 (`eshu-hq/eshu-api`) | Pin `coreserve` `v0.9.0`, `Unwrap()` on `statusWriter`, `askStatusWriter` (`Flush()` + `Unwrap()`), `ResponseController.SetWriteDeadline` for sync + SSE, `askGateGetenv` (5 static + 1 guarded `Handle`), `ESHU_API_ASK_COMPUTE` on `leafbWaveTerminal`, deferred `InProcessHandler` -> `Server.Handler`, differential + SSE + deadline + collision-guard proofs | L1 | Implemented (`api/ask_compute.go`, `api/instrument.go`, `cmd/eshu-api/ask_boot.go`) |

Rollback: unset `ESHU_API_ASK_COMPUTE`. The route returns to
`serveLeafBTerminated` with no data migration or pool teardown.

## Live-enablement blockers

Dark merge is unblocked now that L1 (`coreserve v0.9.0`) and L2 are in
place: flag OFF builds no Ask engine and opens no connections.

1. ~~**Upstream `coreserve` export (L1):**~~ Resolved — `coreserve.BuildAsk` landed in `github.com/eshu-hq/eshu/go/coreserve v0.9.0`.
2. **Outbound LLM egress & provider config (when `ESHU_ASK_ENABLED=true`):**
   If ops-qa or ops-prod enables live Ask narration on `eshu-api`,
   network egress to the configured provider endpoint and the guarded
   credential env var must be present on `eshu-api` pods. (When
   `ESHU_ASK_ENABLED` is off on ops-qa, `ESHU_API_ASK_COMPUTE=1` still
   serves byte-identical default-off `503` locally with zero egress.)
3. **Flag-ON live proof:** Verify zero core-origin calls on shared-key
   `POST /api/v0/ask` (for the Ask route itself; inner tool routes
   migrated to local compute also make zero core calls) and preserved
   relay on foreign credentials (ADR-0002 section 1).

## Not verified

- Latency and memory profile of live multi-turn LLM + MCP sessions inside
  `eshu-api` pods.
- Interaction between `ESHU_API_ASK_COMPUTE=1` and any ingress/ALB idle
  timeout for long-running SSE streams in ops-qa / ops-prod.
- Core-side transitive auth verdicts for relayed scoped/OIDC/session
  callers.
