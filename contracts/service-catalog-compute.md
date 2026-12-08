# Service-catalog correlations compute contract (`GET /api/v0/service-catalog/correlations`, `#276`)

- **Flag:** `ESHU_API_SERVICE_CATALOG_COMPUTE` (default OFF).
- **Reader pool:** `ESHU_API_SERVICE_CATALOG_READ_DSN`, `ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`, `PoolName = "service_catalog_read"`, role `eshu_api_service_catalog_read`).
- **Flag OFF invariant:** Reader config and DSN are not read; no pool opens; requests fail closed with the locally written 503 through `w8bNarrowReadGate` (post-P8 there is no forward transport).
- **Flag ON invariants (zero-core guarantee for valid shared-key callers):**
  1. `ESHU_QUERY_PROFILE` must be blank or `"production"`, otherwise boot fails closed.
  2. `s.core == nil` answers permanent local `503` (no `Retry-After`) without entering the library.
  3. Unset DSN, incompatible/failed boot probe, or nil handler leaves `DBReady = false` and answers permanent local `503` (no `Retry-After`) without invoking `coreserve.NewCoreServeMux` (`deps.DB == nil` never runs).
  4. `servicecatalogread.Probe` explicitly enforces `fact_records.source_uri` (preventing silent `local_descriptors.state = "unavailable"` degradation) and `ingestion_scopes.{payload,scope_kind}` (supporting non-canonical `repository_id` slug resolution and `404`/`409` selector behavior).
  5. Method & subpath confinement: exact `GET`/`HEAD /api/v0/service-catalog/correlations` execute in the pinned `coreserve` mux for shared-key callers (matching Go's `GET` pattern parity with core); trailing-slash `GET`/`HEAD /api/v0/service-catalog/correlations/` reach the pinned `coreserve` mux and answer `404` matching core's exact-path mount; for shared-key callers, `GET`/`HEAD` subpaths beyond `/` (e.g. `/extra`) answer `404` locally with zero library and zero core contact; foreign credentials (scoped/OIDC bearer, browser session cookies) answer the local `401` at `w8bNarrowReadGate` (including on `GET`/`HEAD` subpaths beyond `/`) with zero local library contact and zero core contact (post-P8 there is no relay leg); non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) do not match the `GET` pattern on `w8bNarrowWave` and fall through to the catch-all `/api/` dispatch, which answers the locally written 503 with zero core contact (post-P8 there is no generic core relay; never invoking the local library).
  6. Request timeout budget: `30s` (`ServiceCatalogRequestBudget`). Retryable `503` with `Retry-After: 1` and `details.reason = "timeout"` applies only when the `30s` request budget expires with nothing written by the library; any status written by the pinned library on context deadline (for example `500`) passes through unchanged with no `Retry-After`.
  7. Foreign credential classes answer the local `401` at the gate with zero core contact (post-P8 there is no relay leg); keyless and junk-cookie callers take local `401` with zero core calls.
  8. Parity across `application/json` and `application/eshu.envelope+json` matches `coreserve.NewCoreServeMux`, excluding the #69 shared-key identity-lookup carve-out below.
  9. Empty `ESHU_API_KEY` logs a boot error and opens no pool or mux even if `ESHU_SCOPED_TOKENS_FILE` is set; `w8bNarrowReadGate` rejects all callers with local `401`.
- **Shared-key identity lookup & zero-audit carve-out (#69):**
  - The mux uses `supplyChainChain` (`DB: nil`) and `GovernanceAudit: nil`, so shared-key requests perform no PostgreSQL identity-token lookup and append no governance-audit rows.
  - Parity excludes three cases: (1) identity store unavailable (`503` + `DecisionUnavailable` row on core vs local answer with zero audit rows); (2) other identity-store error (`401` + denial row on core vs local answer); (3) shared key also issued as a scoped token (scoped principal on core vs shared principal locally).
  - Pre-live-enablement checks before enabling `ESHU_API_SERVICE_CATALOG_COMPUTE`: record on `#69`/`#276` owner acceptance of the carve-out, a read-only check confirming the shared-key hash is absent from the identity token table and `ESHU_SCOPED_TOKENS_FILE`, operator alerting status on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`, and matching `ESHU_QUERY_PROFILE` (`production`/unset) + `ESHU_API_V0_SUNSET_DATE`. See `docs/decisions/service-catalog-census.md` and `cmd/eshu-api/w8bnarrow_pg_carveout_test.go`.
- **Live proof (`live-postgres-w8bnarrow-pg`):** `internal/servicecatalogread.TestServiceCatalogReadGrantsLive` + `cmd/eshu-api.TestServiceCatalogCorrelationsLive` verify least-privilege grants, zero write privileges (`42501`), superuser/read-only refusals, all-14 per-column necessity (including `fact_records.source_uri` `Probe` failure + silent degradation), non-canonical selector resolution, telemetry spans/gauges, and differential parity.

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
