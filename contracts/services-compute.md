# Services Wave 1 local compute (dark)

Contract and proof summary for the Wave 1 `services` entity-wave routes
(`eshu-hq/eshu-api#277`, `#278`, `#279`, `#281`; epic `#69`). Design and
census record: `docs/decisions/services-census.md`.

Status: merged dark (`ESHU_API_SERVICES_COMPUTE` default OFF); live
enablement gated on the blockers below.

## Scope

Flag-gated (`ESHU_API_SERVICES_COMPUTE=1|true`, case-insensitive, trimmed):

- `GET /api/v0/services/{service_name}/api-surface/endpoints` (`#277`)
- `GET /api/v0/services/{service_name}/context` (`#278`)
- `GET /api/v0/services/{service_name}/downstream-consumers` (`#279`)
- `GET /api/v0/services/{service_name}/story` (`#281`)
- Plus their `/api/v1/services/{service_name}/*` aliases and trailing-slash
  `404` spellings.

Explicitly out of Wave 1 scope:

- `GET /api/v0/services/{service_name}/intelligence-report` (`#280`)
  is a Leaf B route (`api/leafb_wave.go:80`, `leafbServeGated`) and
  remains on core relay (`leafbWaveTerminal` -> `serveLeafBTerminated`)
  until `go/coreserve v0.9.1` exposes `MountServiceIntelligenceReport`.
- The other five `entityWave` routes remain untouched on
  `serveEntityTerminated`; `entityWave` (`api/entity_wave.go`) is
  byte-identical (`TestEntityWaveFrozen`).

## Behavioral contract

1. **Flag OFF (default):** byte-identical to `serveEntityTerminated`.
   Neither `internal/servicesread` nor `internal/graphread` opens for
   this lane, and `ESHU_API_SERVICES_READ_*` env vars are unread.
2. **Flag ON — Auth matrix (via untouched `entityReadGate`):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     with zero core-origin HTTP calls.
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): explicitly relayed to core
     (`viaRelay`), never touching the local services mux.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     dest `401` with zero core contact.
3. **Strict dual-store readiness gate:**
   - Local compute requires ALL of `s.core != nil`, `library != nil`,
     `graphReady == true`, and `dbReady == true`.
   - If any readiness predicate is false (including unset
     `ESHU_API_SERVICES_READ_DSN`, non-compatible boot probe, or missing
     Neo4j config), shared-key callers receive permanent dest local `503`
     (no `Retry-After`, zero core contact — never falls back to relay).
4. **Request budget and deadline handling:**
   - Every local services request runs under `ServicesRequestBudget`
     (`30s`, matching `dispatchTimeout` and `< serverWriteTimeout`).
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
   - Non-blank `ESHU_QUERY_PROFILE` other than `production`, unparseable
     `ESHU_API_SERVICES_READ_DSN`, `ESHU_API_SERVICES_READ_MAX_CONNS`
     without DSN or out of range, or primary-line budget exhaustion
     refuses boot cleanly without echoing secrets.
   - `services_read_pool` registers its drain closer and reuses existing
     lane OTEL providers before building its own.
6. **`#69` shared-key identity-lookup / zero-audit carve-out:**
   - Local mux mounts `ScopedTokenResolver: nil` and `GovernanceAudit: nil`.
   - Excludes three edge cases from byte parity with core: identity store
     unavailable (`503` + `DecisionUnavailable`), other identity-store
     error (`401` + denial row), and shared key also issued as a scoped
     token.
7. **Rollback:** unset `ESHU_API_SERVICES_COMPUTE`. No data migrates.

## Proof coverage

| Guarantee | Test |
|---|---|
| `entityWave` frozen & W5 lane file hygiene | `api.TestEntityWaveFrozen`, `api.TestW5LaneFileHygiene` |
| AST & runtime zero-core boundary + flag-OFF control | `api.TestZeroCore_ServicesClaim`, `api.TestServicesOnUsesNoCoreAndFlagOffForwards` |
| Auth matrix, readiness fail-closed, 30 s budget 503 + `Retry-After: 1`, `#280` & sibling isolation | `api/services_zero_test.go` |
| Differential parity across `#277,#278,#279,#281` (200, 400, 404, `/api/v1/`, trailing slash, plain + envelope) | `api.TestServicesDifferentialParity` |
| Upstream SHA-256 source/pin lock + grant/probe unit tests | `internal/servicesread/grants_pin_test.go`, `grants_test.go`, `probe_test.go`, `config_test.go`, `pool_test.go` |
| Live PG 18 role probe, superuser refusal, column & view & function checks (standby/read-only refusal hermetic via `adminwrite.OpenPinnedWith` & `pool_test.go`) | `internal/servicesread.TestServicesReaderLive` (`live-postgres` CI) |
| Boot wiring, 23-term poolbudget boundary, refusals, telemetry reuse, closer | `cmd/eshu-api/services_boot_test.go`, `boot_lane_refusal_boot_test.go`, `boot_open_order_test.go` |
| Live dual-store PG 18 + Neo4j combined parity, per-column & SECURITY INVOKER necessity, zero core calls, flag-OFF control | `cmd/eshu-api.TestServicesCombinedLive` (`live-impact` CI) |

## Live enablement blockers

Before turning `ESHU_API_SERVICES_COMPUTE` on in any live environment:

1. Provision `eshu_api_services_read` with `internal/servicesread.Grants()`
   and function `EXECUTE` grants on the primary before setting
   `ESHU_API_SERVICES_READ_DSN`.
2. Record owner sign-off extending the shared `ESHU_API_GRAPH_READ_*`
   credential to `#277, #278, #279, #281` (`internal/graphread/doc.go`);
   re-census ops-prod and provision a dedicated Community user before any
   ops-prod enablement.
3. Complete the `#69` shared-key carve-out checks (owner acceptance,
   shared key hash absent from identity token table and
   `ESHU_SCOPED_TOKENS_FILE`, alerting confirmed on `DecisionUnavailable`
   / `eshu_dp_auth_identity_store_unavailable_total`, matching
   `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE`).
4. Capture a flag-ON live proof confirming zero core-origin calls plus
   both `eshu-api` PostgreSQL (`"services read"`) and graph store spans.
