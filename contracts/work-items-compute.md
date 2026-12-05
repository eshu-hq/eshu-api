# Work-item evidence compute contract (`GET /api/v0/work-items/evidence`, `#313`)

- **Flag:** `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (default OFF).
- **Reader pool:** `ESHU_API_WORK_ITEMS_READ_DSN`, `ESHU_API_WORK_ITEMS_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`, `PoolName = "work_items_read"`, role `eshu_api_work_items_read`).
- **Flag OFF invariant:** Reader config and DSN are not read; no pool opens; requests forward byte-for-byte to core through `w8bNarrowReadGate`.
- **Flag ON invariants (zero-core guarantee for valid shared-key callers):**
  1. `ESHU_QUERY_PROFILE` must be blank or `"production"`, otherwise boot fails closed.
  2. `s.core == nil` answers permanent local `503` (no `Retry-After`) without entering the library.
  3. Unset DSN, failed boot connect/probe, or nil handler leaves `DBReady = false` and answers permanent local `503` (no `Retry-After`) without calling `coreserve.NewCoreServeMux` or core.
  4. Exact path/method confinement: `GET /api/v0/work-items/evidence` and trailing slash `/` reach the library (`/` yields `404`); subtree `/extra` and non-`GET` methods answer local `404` without hitting library or core.
  5. Request timeout budget: `30s` (`WorkItemEvidenceRequestBudget`), answering `503` with `Retry-After: 1` and `details.reason = "timeout"`.
  6. Foreign credential classes (scoped/OIDC bearers, session cookies) continue relaying explicitly to core; keyless and junk-cookie callers take local `401` with zero core calls.
  7. Parity across `application/json` and `application/eshu.envelope+json` matches `coreserve.NewCoreServeMux`.
- **Live proof (`live-postgres-w8bnarrow-pg`):** `internal/workitemread.TestWorkItemReadGrantsLive` + `cmd/eshu-api.TestWorkItemEvidenceLive` verify least-privilege grants, zero write privileges (`42501`), superuser/read-only refusals, all-14 per-column necessity (`Probe` + `500`), telemetry spans/gauges, and differential parity.
