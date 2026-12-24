# internal/telemetry

Slim telemetry facade for `eshu-api`, backed by
`github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract` and
`github.com/eshu-hq/eshu-api/internal/otelsdk` (Refs `eshu-hq/eshu-api#890`).

## Layout

- `reexport.go` — re-exports canonical span names, span attributes, log keys,
  metric dimensions, bootstrap configuration, and structured JSON logging
  constructors from `runtimecontract/telemetrycontract`.
- `constants.go` — closed-vocabulary query, auth, read-cache, NVD baseline,
  config-artifact, and admin-replay constants not yet hoisted to
  `telemetrycontract`.
- `attrs.go` — bounded OpenTelemetry `attribute.KeyValue` constructors.
- `resource_identity.go` — `SafeResourceLogIdentity` / `SafeResourceLogAttrs`
  safe resource identifier hashing and classification for structured logs.
- `providers.go` — `Providers` and `NewProviders` / `NewProvidersFromOTelSDK`
  adapter over `internal/otelsdk` + Prometheus `/metrics` rendering.
- `instruments.go`, `instruments_register.go`, `instruments_methods.go` —
  slim `*Instruments` struct covering only the query, auth, ask, read-store,
  and admin-mutation metrics, with nil-safe recording helpers.
