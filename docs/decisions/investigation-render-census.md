# Investigation packet render census (epic #69, issue #431, P0)

P0 census and dark-compute record for `POST /api/v0/investigation/packet/render`
(`eshu-hq/eshu-api#431`, Wave 2G) behind
`ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE` (default OFF).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go/apilib` `v0.5.0`, upstream module
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below are relative to that module's `internal/`.

| Issue | Operation | Family | Env Flag (default OFF) |
|---|---|---|---|
| `#431` | `POST /api/v0/investigation/packet/render` | `cli_support` | `ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE` |

## Classification and vehicle

- **Classification**: Pure stateless function of the request body (P0 read-class
  `POST`, not a P6 mutation). HTTP `POST` carries the client-supplied
  `InvestigationEvidencePacket` JSON object and optional `format` selector.
- **Zero backend footprint**:
  - `0` PostgreSQL queries, `0` PostgreSQL pools, `0` `poolbudget` terms.
  - `0` Neo4j/NornicDB queries, `0` graph drivers.
  - `0` outbound HTTP egress (verified with `InstallCoreCallCounter` and a
    failing `http.DefaultTransport` tripwire).
  - `0` writes, `0` audit appends, `0` environment variables read by the
    renderer handler.
- **Vehicle**: `coreserve.MountInvestigationPacketRender(mux *http.ServeMux) error`
  at pinned `v0.9.0` (`coreserve/packet_render.go:24-26`, delegating to
  `cli/support/packet/render/handler.go:33-39`), mounted via the Wave 2 lane
  registry (`registerWaveLaneWirer(api.WaveLaneInvestigationPacketRender,
  wireInvestigationPacketRenderLane)` in
  `cmd/eshu-api/investigation_render_boot.go`) behind the existing Leaf B wave
  seam (`api/leafb_wave.go:75`, `api/wave_compute_lanes.go:127-133`,
  `api/wave_compute_terminal.go:57-63`).
- **Route isolation**: `MountInvestigationPacketRender` registers ONLY
  `POST /api/v0/investigation/packet/render` on a dedicated `*http.ServeMux`,
  leaving every other CLI-support and query route unmounted.
- **Telemetry**: Acquires or reuses the boot's shared OTEL providers via
  `deps.waveTelemetry()` (zero additional pools; registers at most the single
  shared `otel_providers` closer when this lane is the first active lane to
  build OTEL providers).

## Request validation and wire shapes

Implemented in `cli/support/packet/render/handler.go:18-122`:

- **Body size limit**: `http.MaxBytesReader` caps request bodies at `1 MiB`
  (`1 << 20` bytes). Oversize bodies fail closed with `413 Request Entity Too
  Large` (`invalid_argument`, `request body exceeds 1048576 bytes`).
- **Strict JSON decoding**: Single JSON object decoded with
  `DisallowUnknownFields()` and a trailing-token check (`dec.Decode(&struct{}{})
  == io.EOF`). Empty body, malformed JSON, unknown fields, and trailing JSON
  values return `400 Bad Request`.
- **Required identity**: `packet.packet_id` must be non-empty; empty returns
  `400 Bad Request` (`packet.packet_id is required`).
- **Formats and `Content-Type`**:

| `format` | Status | `Content-Type` | Body |
|---|---|---|---|
| `""` (omitted) or `"json"` | `200` | `application/json; charset=utf-8` | Raw rendered JSON bytes |
| `"md"` (canonical) or `"markdown"` (alias) | `200` | `text/markdown; charset=utf-8` | Raw rendered Markdown bytes |
| `"html"` | `200` | `text/html; charset=utf-8` | Raw rendered HTML bytes |
| Any other value (e.g. `"yaml"`) | `400` | Error JSON (`querycontract.WriteErrorEnvelope`) | `invalid_argument` error (`supported formats are json, md, html`) |

  Format parsing is trimmed and case-insensitive (`ParseInvestigationPacketFormat`, e.g. `" MD "` and `" JSON "` return `200`).

- **Content negotiation**:
  - `200 OK` ALWAYS returns raw rendered bytes with the format's `Content-Type`
    even when `Accept: application/eshu.envelope+json` is sent (matching core).
  - `400` and `413` use `querycontract.WriteErrorEnvelope`, matching core in
    both plain JSON and `Accept: application/eshu.envelope+json`.
- **Path aliases and trailing slash**:
  - `/api/v1/investigation/packet/render` rewrites to
    `/api/v0/investigation/packet/render` in `api.Server.Handler`
    (`v1PrefixAliasMiddleware`) without `Deprecation` headers, and
    `investigationPacketRenderHandler` mirrors that rewrite for direct lane
    calls.
  - Trailing-slash `/api/v0/investigation/packet/render/` (and `/api/v1/.../`)
    passes through the Leaf B slash twin and answers `404 page not found`
    (`text/plain; charset=utf-8`) from the dedicated `*http.ServeMux`, matching
    core byte for byte.

## Auth classes and flag semantics

The lane rides behind the untouched `leafbWaveGate` (`api/leafb_terminate.go:128-152`):

| Caller credential | Flag OFF (`unset`/`0`/`false`) | Flag ON (`1`/`true`, `apiKey != ""`) | Flag ON (`apiKey == ""` or unready) |
|---|---|---|---|
| Shared key (`AllScopes`) | Leaf B core forward (`viaNative`) | Local `MountInvestigationPacketRender` mux (`0` core calls) | Gate `401` when `apiKey == ""`; defense-in-depth local `503` (`reason: unconfigured`, `0` core calls) when unwired/unready |
| Foreign bearer (scoped token, OIDC) | Explicit core relay (`viaRelay`) | Explicit core relay (`viaRelay`, preserved) | Gate `401` if `apiKey == ""`, else explicit core relay (`viaRelay`) |
| Session cookie (`eshu_session`, `__Host-eshu_session`) | Explicit core relay (`viaRelay`) | Explicit core relay (`viaRelay`, preserved) | Gate `401` if `apiKey == ""`, else explicit core relay (`viaRelay`) |
| Keyless, CSRF-only, or junk cookie | Dest `401` (`0` core calls) | Dest `401` (`0` core calls, `0` egress) | Dest `401` (`0` core calls) |
| Local authorizer deny (`allScopes == false`) | Dest `403` | Dest `403` (`0` core calls, `0` handler calls) | Dest `403` (`0` core calls) |

- **Flag OFF (default)**: `applyWaveComputeLanes` reads only the seven wave
  flags, never invokes `wireInvestigationPacketRenderLane`, constructs neither
  a mux nor OTEL providers, and leaves `POST /api/v0/investigation/packet/render`
  on the untouched Leaf B core forward.
- **Flag ON with empty `APIKey`**: `wireInvestigationPacketRenderLane` checks
  `deps.APIKey == ""` before mounting or calling `deps.waveTelemetry()`, logs
  an `ERROR` naming missing `enforcement source (shared key)`, and leaves the
  lane unwired (`handler = nil, ready = false`) so external requests reject
  with `401` at `leafbWaveGate` and direct terminal invocations fail closed
  with local `503 unconfigured`.
- **Time bound**: Bounded end-to-end by `api.WaveComputeRequestBudget` (30 s).

### Shared-key identity lookup & zero-audit carve-out (#69)

Because `coreserve.MountInvestigationPacketRender` mounts a bare handler with no auth guard or governance-audit sink and `leafbWaveGate` only constant-time-compares the shared key, the local lane performs no PostgreSQL identity-token lookup and writes zero governance-audit rows. By contrast, `eshu-core`'s `authMiddleware` (`internal/query/auth.go`) runs `ResolveScopedToken` before comparing the shared key. Accordingly, parity for shared-key callers excludes three cases:

1. **Identity store unavailable**: `eshu-core` answers `503` and records a `DecisionUnavailable` governance-audit row; the local lane continues serving `200` (or the handler's normal validation status) with zero audit rows.
2. **Other identity-store resolution error**: `eshu-core` answers `401` and records a denial audit row; the local lane continues serving locally with zero audit rows.
3. **Shared key also issued as a scoped token**: `eshu-core` resolves and serves the request as that scoped principal; the local lane treats it as the shared-key principal.

**Pre-live enablement checks** (required before flipping `ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE` on in any live environment):
- Confirm owner acceptance of the `#69` shared-key identity-lookup / zero-audit carve-out for this route.
- Verify the active shared key hash is absent from the PostgreSQL identity token table and the shared key value is absent from `ESHU_SCOPED_TOKENS_FILE`.
- Confirm operator alerting is active on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total` on `eshu-core`.
- Verify `ESHU_API_V0_SUNSET_DATE` matches `eshu-core` where sunset headers are compared.

## Verification evidence

- **Boot and wave-lane tests (`cmd/eshu-api/investigation_render_boot_test.go`, `cmd/eshu-api/wave_lanes_boot_test.go`)**:
  - `go test -race -count=1 ./cmd/eshu-api -run 'TestInvestigationPacketRender|TestWaveLane|TestWaveCompute|TestHandlerWaveCompute'`: PASS.
  - Statement coverage on `cmd/eshu-api/investigation_render_boot.go`: `100.0%`
    across all 4 functions (`init`, `wireInvestigationPacketRenderLane`,
    `wireInvestigationPacketRenderLaneWith`, `investigationPacketRenderHandler`).
- **Differential parity and zero-egress tests (`api/investigation_render_parity_test.go`)**:
  - `go test -race -count=1 ./api -run 'TestInvestigationPacketRender|TestWaveCompute'`: PASS.
  - Byte-identical parity (status, headers, body) against both standalone
    `coreserve.MountInvestigationPacketRender` and flag-OFF core forward across
    19 request shapes x 2 `Accept` modes (`""` and `application/eshu.envelope+json`,
    38 requests total): default JSON, explicit JSON, canonical `"md"`, `" MD "`,
    `"markdown"` alias, HTML, `/api/v1/` aliases, trailing-slash `404`, `400`
    validation failures (empty body, malformed JSON, unknown field, trailing
    JSON, missing `packet_id`, invalid format), and `413` > 1 MiB body.
  - Zero-egress proof: `InstallCoreCallCounter` and `http.DefaultTransport`
    tripwire both remain at `0`.
- **Latency benchmark (`go test -run '^$' -bench '^BenchmarkInvestigationPacketRenderLocal$' -benchmem -count=1 ./api`, `linux/arm64`)**:

| Case | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| `local_json` | `14,419` | `14,696` | `75` |
| `local_markdown` | `10,006` | `12,555` | `81` |
| `local_html` | `10,544` | `14,053` | `87` |
| `relay_json` | `54,223` | `57,384` | `177` |

Local JSON rendering is ~3.76x faster and allocates ~74% fewer bytes per request
than loopback core relay.

## Exact flag-OFF rollback

1. Unset `ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE` (or set it to `0` /
   `false`) in the deployment environment and roll the `eshu-api` pods.
2. With the flag OFF (default), `applyWaveComputeLanes` never invokes
   `wireInvestigationPacketRenderLane`, allocates zero handlers or telemetry
   for this lane, and routes every `POST /api/v0/investigation/packet/render`
   request byte-for-byte through the existing Leaf B core forward.
3. No schema changes, data migrations, pool budget edits, or sibling route
   changes are involved.
