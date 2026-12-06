# Investigations family read census (epic #69, Wave 2D)

Census and architecture record for the four `investigations` routes
(`eshu-hq/eshu-api#240`, `#241`, `#242`, `#243`; epic `#69`, Wave 2D).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.1`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Route classification and store topology

All four routes are pure reads already mounted by
`coreserve.NewCoreServeMux` at `v0.9.1` (zero upstream release required,
zero writes, zero transactions, zero governance-audit appends). Wave 2D
adds **zero new PostgreSQL reader packages** and **zero `poolbudget`
terms** (`+0` new primary-line pools) by reusing existing least-privilege
reader runtimes and the shared `graphread` runtime:

| Issue | Route | Flag (default OFF) | Wave gate | Handler (`pin:`) | Store reuse | Graph span name | `Getenv` allowlist |
|---|---|---|---|---|---|---|---|
| #240 | `GET /api/v0/investigations/deployable-unit/packet` | `ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE` | `d4ReadGate` | `evidence.Handler.getDeployableUnitPacket` (`query/evidence/deployable_unit_packet.go`) | PG-only: shared `internal/evidenceread` (`evidenceReaderFor(deps)`, `evidence_read`) | none (zero Neo4j) | empty (`""`) |
| #241 | `GET /api/v0/investigations/drift/packet` | `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` | `driftReadGate` | `CloudRuntimeDriftHandler.getDriftPacket` (`query/investigation_packet_api_drift.go`) | PG-only: `internal/findingsread` (`deps.Boot.findingsReader.source`, `findings_read`) | none (zero Neo4j) | empty (`""`) |
| #242 | `GET /api/v0/investigations/services/{service_name}` | `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` | `entityReadGate` | `entity.Handler.InvestigateService` (`query/entity/service_investigation.go`) | Dual-store: `internal/impactread` (`deps.Boot.impactReader.source`, `impact_read`) + shared `deps.Graph` | `"investigations services graph read"` | empty (`""`) |
| #243 | `GET /api/v0/investigations/supply-chain/impact/packet` | `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` | `packetReadGate` | `chain.Handler.getImpactPacket` (`query/supply/chain/investigation_packet_api.go`) | Dual-store: `internal/supplyread` (`deps.Boot.supplyChainReader.source`, `supply_chain_read`) + shared `deps.Graph` | `"investigations supply-chain graph read"` | `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`, `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` |

## Binding boot and readiness architecture

1. **Zero new pools and cumulative primary-line enforcement:**
   - `#240` reuses the per-boot weakly memoized `evidenceReaderFor(deps)`
     (`cmd/eshu-api/evidence_reader_boot.go`, `internal/evidenceread`,
     pre-allocated 25th primary-line slot `EvidenceReadDefaultMaxConns = 2`).
   - `#241` reuses `deps.Boot.findingsReader.source` (`internal/findingsread`,
     constructed lazily in `applyFindingsLanes` with zero DSN reads when
     flags are OFF).
   - `#242` reuses `deps.Boot.impactReader.source` (`internal/impactread`)
     plus the shared `deps.Graph` runtime (`cmd/eshu-api/graph_read_boot.go`).
   - `#243` reuses `deps.Boot.supplyChainReader.source` (`internal/supplyread`)
     plus the shared `deps.Graph` runtime (required for non-canonical
     `repository_id` selector fallback).
   - After every `waveLaneWirer` returns, `wireWaveComputeLane`
     (`cmd/eshu-api/wave_lanes_boot.go`) runs `validateCurrentPrimaryLine()`,
     catching any cumulative primary-line overflow when a Wave lane lazily
     warms an earlier reader runtime. All reused reader runtimes preserve
     `b.waveTelemetry` via `existingWaveTelemetry(rt.b)` so `/metrics`
     appenders and OTEL providers are never duplicated or overwritten.
2. **Fail-closed readiness gates (closing boxed-nil / nil-Inner panics):**
   - Every lane validates `ESHU_QUERY_PROFILE` (unset or `"production"` only;
     any other value refuses boot before opening any pool or graph driver)
     and `deps.APIKey != ""` (empty server `ESHU_API_KEY` reports missing
     enforcement source and leaves the lane unwired without opening stores;
     externally callers receive `401` at the wave gate, while local `503
     backend_unavailable` is defense-in-depth only on direct terminal calls
     bypassing the wave gate).
   - `#240` and `#241` require `dbReady` (`len(missing) == 0 && reader != nil
     && reader.DB != nil`) before calling `coreserve.NewCoreServeMux`. If
     absent or unprobed, the wirer returns `(nil, missing, nil)` so
     `wireWaveComputeLane` leaves the lane unwired and shared-key requests
     fail closed with local `503 backend_unavailable` (`reason="unconfigured"`,
     zero core contact), making the `#240` boxed-nil and `#241` nil-Inner
     degradation paths unreachable.
   - `#242` and `#243` require both `dbReady && graphReady`. Graph
     configuration is validated via `deps.Graph.load()` before opening PG;
     absent graph opt-in returns missing without opening PG; absent PG DSN
     or failed PG probe returns missing without opening Neo4j. When both
     are ready, the graph runner derives
     `opened.QueryRunner().WithCoreCallerDeadline().WithSpanName(...)` on
     the shared slots semaphore (`GraphBackend: coreserve.GraphBackendNeo4j`).
3. **Pinned `coreserve.NewCoreServeMux` posture:**
   - All four lanes set `GraphDriven: false` (avoiding background fulltext
     readiness watchers), `Profile: coreserve.QueryProfile("production")`,
     `ScopedTokenResolver: nil`, `GovernanceAudit: nil`,
     `AuthEnforcementConfigured: deps.APIKey != ""`, and
     `Governance: coreserve.GovernanceStatusConfigFromEnv(getenv, deps.APIKey != "")`.
   - `#240`, `#241`, and `#242` pass an empty `Getenv` allowlist
     (`func(string) string { return "" }`).
   - `#243` passes `supplyChainGateGetenv(getenv)`
     (`cmd/eshu-api/supplychain_boot.go`), forwarding ONLY
     `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` and
     `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` and shielding all other
     process environment variables.

## Auth matrix and `#69` shared-key carve-out

Each route stays behind its untouched frozen wave gate (`d4ReadGate` for
`#240`, `driftReadGate` for `#241`, `entityReadGate` for `#242`,
`packetReadGate` for `#243`).

| Credential class | Flag OFF | Flag ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute (`viaNative`, `outcome="local_ok"`, `core_latency_ms=0`), zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential, junk cookie, or empty server `ESHU_API_KEY` | dest `401`, zero core contact | dest `401`, zero core contact |

**`#69` shared-key identity-lookup and zero-audit carve-out:** all four
local muxes mount with `ScopedTokenResolver: nil` and
`GovernanceAudit: nil`. They perform no PostgreSQL identity-token lookup
and write zero governance-audit rows, excluding three cases from byte
parity with core:

1. Identity store unavailable (`503` + `DecisionUnavailable` audit row on
   core vs local served).
2. Other identity-store resolution error (`401` + denial row on core vs
   local served).
3. Shared key also issued as a scoped token (scoped principal on core vs
   shared principal locally).

## Graph-read consent scope (`#242`, `#243`)

- `#240` and `#241` are PG-only and never touch `ESHU_API_GRAPH_READ_*`.
- Dark merge (flags OFF) of `#242` and `#243` needs no live consent
  because flag OFF reads and opens nothing (`internal/graphread/doc.go`).
- QA flag-ON enablement of `#242` and `#243` requires recorded owner
  sign-off extending the shared `ESHU_API_GRAPH_READ_*` credential to:
  - `#242` (`GET /api/v0/investigations/services/{service_name}`, span
    `"investigations services graph read"`): read-only `MATCH ... RETURN`
    Cypher queries (optional `Repository` selector lookup,
    `Workload`/`WorkloadInstance` resolution with `DEFINES` edges,
    repository dependencies/infrastructure, service API surface and
    deployment evidence, provisioning candidates/consumers,
    cloud-resource dependencies, and ingress posture) behind `graphread`'s
    runtime write-token scanner.
  - `#243` (`GET /api/v0/investigations/supply-chain/impact/packet`, span
    `"investigations supply-chain graph read"`): only the two read-only
    `MATCH (r:Repository) ... RETURN` selector-fallback queries for
    non-canonical `repository_id` values behind `graphread`'s runtime
    write-token scanner.
  - Community Edition caveat: Neo4j Community has no read-only roles, so
    any credential there can write; the runtime write-token scanner and
    `AccessModeRead` sessions reduce accidental writes only.
- Production remains blocked on a separate read-only Neo4j user plus
  recorded production consent.

## Rollback and pre-live enablement checks

Rollback: unset the relevant `ESHU_API_INVESTIGATIONS_*_COMPUTE` flag(s).
Each disabled route immediately returns to its untouched wave forward and
opens no pool or graph driver for that lane at boot.

Before turning any `ESHU_API_INVESTIGATIONS_*_COMPUTE` flag ON in a live
environment:

1. **Reader roles provisioned first:** ensure the backing least-privilege
   role (`eshu_api_evidence_read` for `#240`, `eshu_api_findings_read` for
   `#241`, `eshu_api_impact_read` for `#242`, `eshu_api_supply_chain_read`
   for `#243`) holds its probed grant manifest on the primary before
   setting its DSN.
2. **Graph consent (`#242`, `#243`):** record owner sign-off extending the
   shared `ESHU_API_GRAPH_READ_*` credential to `#242` and `#243`
   (`internal/graphread/doc.go`) before any QA flag-ON enablement;
   production remains blocked on a separate read-only Neo4j user plus
   recorded production consent.
3. **Pre-live environment parity checks:**
   - `ESHU_QUERY_PROFILE`: unset or `"production"` on both `eshu-api` and
     `core-api`.
   - `ESHU_API_V0_SUNSET_DATE`: matching value on `eshu-api` and `core-api`.
   - `ESHU_SCOPED_TOKENS_FILE` / identity token table: confirm the shared
     `ESHU_API_KEY` value/hash is absent from both.
   - `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` and
     `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED`: set identically on
     `eshu-api` and `core-api` before enabling `#243`.
   - Owner acceptance of the `#69` shared-key carve-out and confirmed
     alerting on `DecisionUnavailable` /
     `eshu_dp_auth_identity_store_unavailable_total`.
