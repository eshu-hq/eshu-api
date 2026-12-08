# Services Wave 1 & #280 local compute (dark)

Contract and proof summary for the Wave 1 `services` entity-wave routes
(`eshu-hq/eshu-api#277`, `#278`, `#279`, `#281`; epic `#69`) and `#280`
(`GET /api/v0/services/{service_name}/intelligence-report`, routed via
`leafbWaveTerminal` behind `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`).
Design and census record: `docs/decisions/services-census.md`.

Status: merged dark (`ESHU_API_SERVICES_COMPUTE` and
`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` default OFF); live
enablement gated on the blockers below.

## Scope

Wave 1 flag-gated (`ESHU_API_SERVICES_COMPUTE=1|true`, case-insensitive, trimmed):

- `GET /api/v0/services/{service_name}/api-surface/endpoints` (`#277`)
- `GET /api/v0/services/{service_name}/context` (`#278`)
- `GET /api/v0/services/{service_name}/downstream-consumers` (`#279`)
- `GET /api/v0/services/{service_name}/story` (`#281`)
- Plus their `/api/v1/services/{service_name}/*` aliases and trailing-slash
  `404` spellings.

Wave 5 (`leafbWave`) independent flag (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE=1|true`,
case-insensitive, trimmed):

- `GET /api/v0/services/{service_name}/intelligence-report` (`#280`, mounted
  through `coreserve.MountServiceIntelligenceReport` on `go/coreserve v0.9.4`,
  with `/api/v1/services/{service_name}/intelligence-report` alias and
  trailing-slash/subtree `404` confinement).

Frozen sibling separation:

- Turning `ESHU_API_SERVICES_COMPUTE` on leaves `#280` on its own
  flag (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`): with that flag
  off `#280` answers `serveLeafBTerminated`'s local 503 — post-P8
  nothing forwards to core
  (and vice versa). `#280` is hooked through `leafbWaveTerminal` in
  `api/wave_compute_terminal.go`, leaving `api/leafb_wave.go` and
  `api/leafb_terminate.go` byte-identical (`TestLeafBWaveFrozen`,
  `TestServiceReport_LeafBLaneFileHygiene`). Note (#775 errata): earlier
  notes misattributed `#280` to `entityWaveTerminal`/`serveEntityTerminated`
  and `coreserve v0.9.1`.
- The other five `entityWave` routes remain untouched on
  `serveEntityTerminated`; `entityWave` (`api/entity_wave.go`) is
  byte-identical (`TestEntityWaveFrozen`).

## Behavioral contract

1. **Flag OFF (default):** Wave 1 (`ESHU_API_SERVICES_COMPUTE` OFF) is
   byte-identical to `serveEntityTerminated`; `#280`
   (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` OFF) is byte-identical
   to `serveLeafBTerminated`. Neither `internal/servicesread`,
   `internal/supplyread`, nor `internal/graphread` opens for these two
   lanes when both flags are OFF, and `#280` flag OFF reads ONLY
   `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`.
2. **Flag ON — Auth matrix (via untouched `entityReadGate` / `leafbWaveGate`):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     with zero core-origin HTTP calls.
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at
     `entityReadGate` / `leafbWaveGate` with zero core contact (post-P8
     there is no relay leg), never touching the local services mux.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     dest `401` with zero core contact.
3. **Strict multi-store readiness gate (zero silent fallback):**
   - Wave 1 requires ALL of `library != nil`,
     `graphReady == true`, and `dbReady == true`
     (`api/services_compute.go:175`).
   - `#280` requires **all three** stores: `library != nil`,
     `servicesDBReady == true`, `supplyChainDBReady == true`,
     and `graphReady == true`
     (`api/service_intelligence_compute.go:187`).
     `buildServiceIntelligenceReportMux` refuses
     to mount unless both PG pools and Neo4j are non-nil (never passing
     `SupplyChainDB: nil` onto `services_read`), and reads
     `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` explicitly into
     `ReadImpactFromWinners`.
   - If any readiness predicate is false (including unset
     `ESHU_API_SERVICES_READ_DSN`, unset `ESHU_API_SUPPLY_CHAIN_READ_DSN`,
     non-compatible boot probe, or missing Neo4j config), shared-key callers
     receive permanent dest local `503` (no `Retry-After`, zero core
     contact — never falls back to relay).
4. **Request budget and deadline handling:**
   - Every local services request runs under `ServicesRequestBudget`
     (`#280` under `ServiceIntelligenceReportRequestBudget`; both `30s`,
     matching `dispatchTimeout` and `< serverWriteTimeout`).
   - If the budget expires before the library writes headers, dest
     answers retryable `503` with `Retry-After: 1`
     (`outcome="local_retryable_503"`).
   - If the library already wrote a status/body, dest passes it through
     unchanged without adding `Retry-After`.
5. **Boot and pool-budget contract:**
   - Joins `internal/poolbudget/primary.go` as the **23rd and final**
     primary-line consumer (`ServicesReadConns = 2`,
     `PrimaryDefaultDemand() = 73 <= 124`, `51` spare; `898/1000` on
     1+1 replicas; `73 <= 82` / `971/1000` on 2+1 replicas).
   - `#280` opens `b.servicesReader` (`136` cols including `fact_records.stable_fact_key`)
     and `b.supplyChainReader` in `applyWave5Lanes` (`cmd/eshu-api/service_intelligence_boot.go`)
     and validates the full `postServicesPrimaryLineTerms` sum so
     `services_read + supply_read > 124` refuses boot even when
     `ESHU_API_SUPPLY_CHAIN_COMPUTE` is OFF.
   - Non-blank `ESHU_QUERY_PROFILE` other than `production`, unparseable
     `ESHU_API_SERVICES_READ_DSN` / `ESHU_API_SUPPLY_CHAIN_READ_DSN`, invalid
     `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`, `MAX_CONNS` without DSN or
     out of range, or primary-line budget exhaustion refuses boot cleanly
     without echoing secrets.
   - `services_read_pool` and `supply_chain_read_pool` register their drain
     closers and reuse existing lane/post-services/wave5 OTEL providers
     via `existingPostServicesTelemetry` (serialized with `sync.Mutex`).
6. **`#69` shared-key identity-lookup / zero-audit carve-out:**
   - Local mux mounts `ScopedTokenResolver: nil` and `GovernanceAudit: nil`.
   - Excludes three edge cases from byte parity with core: identity store
     unavailable (`503` + `DecisionUnavailable`), other identity-store
     error (`401` + denial row), and shared key also issued as a scoped
     token.
7. **Rollback:** unset `ESHU_API_SERVICES_COMPUTE` (and `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`). No data migrates.

## Proof coverage

| Guarantee | Test |
|---|---|
| `entityWave` & `leafbWave` frozen + lane file hygiene | `api.TestEntityWaveFrozen`, `api.TestLeafBWaveFrozen`, `api.TestW5LaneFileHygiene`, `api.TestServiceReport_LeafBLaneFileHygiene` |
| AST & runtime zero-core boundary + flag-OFF control | `api.TestZeroCore_ServicesClaim`, `api.TestZeroCore_ServiceIntelligenceReportClaim`, `api.TestServicesOnUsesNoCoreAndFlagOffForwards` (pre-P8 name), `api.TestServiceIntelligenceReportOnUsesNoCoreAndFlagOffForwards` (pre-P8 name) |
| Auth matrix, readiness fail-closed (incl. 3-store `#280`), 30 s budget 503 + `Retry-After: 1`, sibling isolation | `api/services_zero_test.go`, `api/service_intelligence_compute_test.go` |
| Differential parity across `#277,#278,#279,#281` and `#280` (200, 400, 404, 409, `/api/v1/`, trailing slash, plain + envelope) | `api.TestServicesDifferentialParity`, `api.TestServiceIntelligenceReportDifferentialParity` |
| Upstream SHA-256 source/pin lock + grant/probe unit tests (`136` cols) | `internal/servicesread/grants_pin_test.go`, `grants_test.go`, `probe_test.go`, `config_test.go`, `pool_test.go` |
| Live PG 18 role probe, superuser refusal, `stable_fact_key` necessity & 135-col rollback checks | `internal/servicesread.TestServicesReaderLive` (`live-postgres` CI) |
| Boot wiring, 23-term / post-services poolbudget overflow, lazy telemetry sharing & concurrency `-race`, refusals | `cmd/eshu-api/services_boot_test.go`, `service_intelligence_boot_test.go`, `boot_lane_refusal_boot_test.go`, `boot_open_order_test.go` |
| Live dual-store PG 18 + Neo4j combined parity (incl. `#280` `incidents_support` + `supply_chain` under `winners=false/true`, 404, 409, zero core calls, flag-OFF control) | `cmd/eshu-api.TestServicesCombinedLive`, `cmd/eshu-api.TestServiceIntelligenceReportCombinedLive` (`live-impact` CI) |

## Live enablement blockers

Before turning `ESHU_API_SERVICES_COMPUTE` or `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` on in any live environment:

1. Provision `eshu_api_services_read` with `internal/servicesread.Grants()`
   (`136` columns, including `fact_records.stable_fact_key` for `#280`)
   and function `EXECUTE` grants on the primary before setting
   `ESHU_API_SERVICES_READ_DSN`. For `#280`
   (`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`), also provision
   `eshu_api_supply_chain_read` with `internal/supplyread.Grants()`
   (`USAGE` on `public` and `eshu_security`), set
   `ESHU_API_SUPPLY_CHAIN_READ_DSN`, and mirror core's
   `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` setting before enabling the flag.
2. Record owner sign-off extending the shared `ESHU_API_GRAPH_READ_*`
   credential to `#277, #278, #279, #281` and `#280`
   (`internal/graphread/doc.go`); re-census ops-prod and provision a
   dedicated Community user before any ops-prod enablement.
3. Complete the `#69` shared-key carve-out checks (owner acceptance,
   shared key hash absent from identity token table and
   `ESHU_SCOPED_TOKENS_FILE`, alerting confirmed on `DecisionUnavailable`
   / `eshu_dp_auth_identity_store_unavailable_total`, matching
   `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE`).
4. Capture a flag-ON live proof confirming zero core-origin calls plus
   `eshu-api` PostgreSQL `"services read"` spans, Neo4j graph store spans,
   and (for `#280`) `supply_chain_read` `eshu_api_db_pool_*` gauges /
   `eshu_dp_supply_chain_impact_read_duration_seconds` observations.

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. HEAD is the exception: it carries neither `Transfer-Encoding` nor a body — `Content-Length` the buffered write produced at or below 2048 bytes, and neither `Content-Length` nor `Transfer-Encoding` above 2048 bytes (net/http never chunks a HEAD response). The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
