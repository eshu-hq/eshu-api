# Evidence Wave 2B local compute (dark)

Contract and proof summary for the four Wave 2B `evidence` D4-wave routes
(`eshu-hq/eshu-api#221`, `#222`, `#223`, `#409`; epic `#69`). Design and
census record: `docs/internal/decisions/evidence-census.md`.

Status: merged dark (all four `ESHU_API_EVIDENCE_*_COMPUTE` flags default
OFF); live enablement gated on the blockers below.

## Scope

Flag-gated independently (`1` or `true`, case-insensitive, trimmed):

- `GET /api/v0/evidence/admission-decisions` (`#221`,
  `ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE`) — PostgreSQL only via
  `evidenceReaderFor(deps)` (`internal/evidenceread`).
- `GET /api/v0/evidence/bundle` (`#222`,
  `ESHU_API_EVIDENCE_BUNDLE_COMPUTE`) — PostgreSQL + Neo4j via
  `b.statusReader.source()` + `b.statusGraph.source()`.
- `GET /api/v0/evidence/relationships/{resolved_id}` (`#223`,
  `ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE`) — PostgreSQL only via
  `evidenceReaderFor(deps)` (`internal/evidenceread`).
- `POST /api/v0/evidence/citations` (`#409`,
  `ESHU_API_EVIDENCE_CITATIONS_COMPUTE`) — PostgreSQL only via
  `evidenceReaderFor(deps)` (`internal/evidenceread`).
- Plus their `/api/v1/...` aliases, trailing-slash `404` spellings, and
  `HEAD` on the three GET routes (`#221`, `#222`, `#223`).

Frozen wave tables (`api/d4_family_terminal.go`, `api/wave_compute_table.go`)
and non-target sibling routes remain untouched.

## Behavioral contract

1. **Flag OFF (default):** the shared-key leg runs `serveD4Terminated`,
   which since ADR-0002 Phase P8 (`#818`) fails closed with the locally
   written 503 (the `d4ReadGate` keeps its ingress separation, but there
   is no core forward). Zero reader pools or graph runners open, and none of
   `ESHU_API_EVIDENCE_READ_*`, `ESHU_API_STATUS_READ_*`,
   `ESHU_API_GRAPH_READ_*`, `ESHU_QUERY_PROFILE`, or
   `ESHU_STATUS_SUMMARY_*` are read.
2. **Flag ON — Auth matrix (via untouched `d4ReadGate`):**
   - Shared-key Bearer: served locally by pinned `coreserve.NewCoreServeMux`
     with zero core-origin HTTP calls (`via="native"`, `outcome="local_ok"`,
     `core_latency_ms=0`).
   - Non-key Bearer (scoped token, OIDC) and browser session cookies
     (`eshu_session`, `__Host-eshu_session`): local `401` at `d4ReadGate`
     with zero core contact (post-P8 there is no relay leg), never
     touching local evidence muxes.
   - Missing credential, junk cookie, or empty server `ESHU_API_KEY`:
     dest `401` externally at `d4ReadGate` with zero core contact (an empty
     server `ESHU_API_KEY` also leaves the lane unwired, with local
     `503 backend_unavailable` applying only to direct terminal calls).
3. **Fail-closed readiness gates (never fall back to core relay):**
   - `#221`, `#223`, `#409` require `dbReady` (`reader != nil && reader.DB != nil`
     with a compatible `evidenceread.Probe`). Unset
     `ESHU_API_EVIDENCE_READ_DSN` or a non-compatible probe keeps the lane
     unwired and answers shared-key callers with permanent local
     `503 backend_unavailable` (`details.reason="unconfigured"`, no
     `Retry-After`, zero core contact) — never constructing a mux with
     `DB == nil` (preventing `#221` boxed-nil panic and `#223`/`#409` `501`).
     An empty server `ESHU_API_KEY` likewise leaves the lane unwired without
     opening pools (`401` externally at `d4ReadGate`; local
     `503 backend_unavailable` applies only to direct terminal calls).
   - `#222` requires BOTH `statusStoreReady && statusGraphReady`. If either
     `statusReader` or `statusGraph` is missing or fails its boot probe,
     `#222` stays unwired and answers shared-key callers with permanent local
     `503 backend_unavailable` (`details.reason="unconfigured"`, no
     `Retry-After`, zero core contact) — never degrading silently to
     `repository_count = 0`. An empty server `ESHU_API_KEY` likewise leaves
     `#222` unwired (`401` externally at `d4ReadGate`; local
     `503 backend_unavailable` applies only to direct terminal calls).
4. **Request budget and deadline handling:**
   - Every local evidence call runs under `WaveComputeRequestBudget` (`30s`).
   - Budget expiry before headers are written answers retryable `503` with
     `Retry-After: 1` (`details.reason="timeout"`, `outcome="local_retryable_503"`).
   - Responses already written pass through unchanged with no `Retry-After`.
5. **Boot, mux sharing, and pool-budget contract:**
   - `#221`, `#223`, and `#409` share ONE `internal/evidenceread` pool
     (`evidence_read`, 25th primary-line consumer, default `2` conns;
     26-consumer `PrimaryDefaultDemand() = 79 <= 124`, `45` spare on 1+1
     replicas) and ONE weak-memoized PG-only `coreserve` mux per `*boot`.
   - `#222` reuses `b.statusReader` (`status_read`) and `b.statusGraph`
     (`status_graph_read`) with zero extra `poolbudget` terms, preserves
     `b.waveTelemetry` on lazy warm, and passes `validateCurrentPrimaryLine()`
     after the wirer returns.
   - Non-blank `ESHU_QUERY_PROFILE` other than `production`, unparseable DSN
     or out-of-range max-conns, invalid `ESHU_API_GRAPH_READ_*`, invalid
     `ESHU_STATUS_SUMMARY_STALE_AFTER` (when `#222` is ON), or cumulative
     primary-line budget overflow refuses boot cleanly without echoing secrets.
6. **`#69` shared-key identity-lookup / zero-audit carve-out:**
   - Both muxes set `ScopedTokenResolver: nil` and `GovernanceAudit: nil`,
     excluding identity store unavailable (`503` + `DecisionUnavailable`),
     other identity-store error (`401` + denial row), and shared key also
     issued as a scoped token from byte parity with core.
7. **Rollback:** unset the relevant `ESHU_API_EVIDENCE_*_COMPUTE` flag(s).

## Proof coverage

| Guarantee | Test |
|---|---|
| Static AST & runtime zero-core (`http.DefaultTransport` tripwire, `CoreCallCounter`), `via="native"`, `outcome="local_ok"`, `core_latency_ms=0`, flag-OFF rollback | `api/evidence_zero_test.go` (`TestZeroCore_EvidenceClaim`, `TestEvidenceZeroCoreDefaultTransportAndRollback`) |
| Auth matrix (`401` keyless/junk plus foreign bearer & session cookie 401 with zero core contact, no relay post-P8), fail-closed unready `503`, `30s` budget expiry `503` + `Retry-After: 1` | `api/evidence_zero_test.go` (`TestEvidenceAuthMatrixAndFailClosed`, `TestEvidenceBudgetExpiryAnswersRetryable503`) |
| Differential parity across `#221`, `#222`, `#223`, `#409` (200/400/404, plain + envelope, `/api/v1/`, trailing-slash `404`, `HEAD`, `repository_count=7`) + micro-benchmarks | `api/evidence_parity_test.go` (`TestEvidenceDifferentialParity`, `BenchmarkEvidence*`) |
| Boot wirer registration, flag-OFF zero reads/opens, shared `evidenceread` pool & mux, `#222` dual-store fail-closed gate, `statusGateGetenv` & invalid stale-after refusal, lazy `statusReader` telemetry reuse & primary-line overflow refusal | `cmd/eshu-api/evidence_boot_test.go`, `cmd/eshu-api/evidence_reader_boot_test.go` |
| Shared 7-table / 68-column `evidenceread` grants, 24-file SHA-256 pin at `coreserve v0.9.2`, PG 18 OID probe | `internal/evidenceread/*_test.go` |

## Live enablement blockers

Before turning any `ESHU_API_EVIDENCE_*_COMPUTE` flag ON in a live environment:

1. Provision `eshu_api_evidence_read` with `internal/evidenceread.Grants()`
   before setting `ESHU_API_EVIDENCE_READ_DSN` (`#221`, `#223`, `#409`).
2. For `#222`, ensure `eshu_api_status_read` (`ESHU_API_STATUS_READ_DSN`) and
   `ESHU_API_GRAPH_READ_*` are provisioned; QA-only `graphread` consent scope
   applies (production is not granted and requires a separate owner consent and
   dedicated Community Edition user if applicable).
3. Complete pre-live env parity checks: `ESHU_QUERY_PROFILE` (unset or
   `production`), `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE` +
   identity token table (shared-key hash absent),
   `ESHU_STATUS_SUMMARY_READ_ENABLED` and `ESHU_STATUS_SUMMARY_STALE_AFTER`
   (`#222`), plus `#69` carve-out owner acceptance and operator alerting on
   `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`.
4. Capture a flag-ON live proof confirming zero core-origin HTTP calls plus
   `eshu-api` PostgreSQL (`"evidence read"` / `"status read"`) and (`#222`)
   graph store spans.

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
