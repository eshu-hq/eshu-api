# Contract: Terraform Config-vs-State Drift Local Compute (`#444`)

- **Issue**: `eshu-hq/eshu-api#444`
- **Census**: [`docs/internal/decisions/terraform-drift-census.md`](../docs/internal/decisions/terraform-drift-census.md)
- **Endpoint**: `POST /api/v0/terraform/config-state-drift/findings` (and `/api/v1/terraform/config-state-drift/findings` via `v1PrefixAliasMiddleware`)
- **Feature flag**: `ESHU_API_TERRAFORM_DRIFT_COMPUTE` (boolean `"1"` / `"true"` case-insensitive trimmed; default OFF)

## Routing & Switching

1. The route keeps its `w8aWave` mount (`api/w8a_wave.go`) and untouched `w8aReadGate` (`api/w8a_terminate.go`), terminating at `w8aWaveTerminal` -> `findingsTerminal` -> `terraformDriftTerminal`.
2. **Flag OFF (default)**: `serveTerraformDriftFindingsRouted` calls `serveW8aTerminated`, which fails closed with the locally written 503 (post-P8 there is no W8a core forward).
3. **Flag ON**: `serveTerraformDriftFindingsRouted` calls `serveTerraformDriftFindingsLocal` -> `serveFindingsLocalAs(w, r, true, true, false)` (`allScopes=true, needsDB=true, needsGraph=false`).
   - `serveTerraformDriftFindingsLocal` is a separate closure from `serveW8aTerminated` and has zero static call path to `forwardToCore`, `dispatch`, `http.DefaultClient`, or `net.Dial` (`TestZeroCore_TerraformDriftClaim`).

## Fail-Closed Guarantees

- **Unconfigured findings lane (even with flag ON)**: `findingsLibrary == nil` or `!findingsDBReady` answers local `503` without `Retry-After` (`api/findings_lanes.go:233`; this lane runs with `needsDB=true, needsGraph=false`), matching sibling local-compute lanes.
- **`findingsLibrary == nil` or `!findingsDBReady`**: answers local `503` without `Retry-After` (`"eshu-api: findings compute is not configured"`) and NEVER enters `coreserve.NewCoreServeMux` (preventing nil-DB queryer panics on both exact and `/` trailing slash paths).
- **Zero Graph / Neo4j dependency**: `findingsNeedsGraph` (`cmd/eshu-api/findings_boot.go`) excludes `TerraformDrift`. Booting with `ESHU_API_TERRAFORM_DRIFT_COMPUTE=1` alone does not read or dial Neo4j, logs `"graph_ready":false`, and serves `200` with `findingsGraphReady == false`.
- **Budget expiry**: `FindingsRequestBudget` (30 s) wraps every library call; if the library stalls without writing when the context expires, `serveFindingsLocalAs` answers `503` with `Retry-After: 1` (`outcomeLocalRetryable`). A cancelled PostgreSQL query written by the library answers `500` without `Retry-After`.

## Shared Store & Privilege Budget

- **Pool**: rides `internal/findingsread` (`ESHU_API_FINDINGS_READ_DSN`, `+0` connections).
- **Grants**: reads 8 columns of `public.fact_records` and 2 columns of `public.ingestion_scopes` (all strict subsets of `iacGrants` and `findingsread.Grants()`, `+0` grants, `+0` roles).

## Credential Preservation & Parity

- Missing credentials or junk cookies -> local `401` (`0` core hits, `0` store spans).
- Foreign `Bearer` (scoped token / OIDC) and session cookies (`eshu_session`, `__Host-eshu_session`) -> local `401` at `w8aReadGate` with zero core contact whether the flag is OFF or ON (post-P8 there is no relay leg; `0` library invocations).
- Shared-key responses on the flag-ON leg match `coreserve.NewCoreServeMux` identically across `"application/json; charset=utf-8"` and `"application/eshu.envelope+json"` (`Accept`), including `400` validation errors, `404` on `/findings/` trailing slashes, and filtered/paginated results (the flag-OFF leg is the local 503, not a forward).

## Wire framing (`eshu-hq/eshu-api#716`, post-P8)

Since ADR-0002 Phase P8 (`#818`) there is no relay leg on these routes:
flag off fails closed with the locally written `503
backend_unavailable` and flag on serves the locally written answer — both
flag legs are local writes with no flush (OFF via `writeError` through
`writeJSON`, ON via the local library lane). The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's correlation ID — `X-Correlation-ID` or `X-Request-ID`, whitespace-trimmed (`api/auth.go` `CorrelationID`) — so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only. The
shared fallback leg is pinned over real HTTP/1.1 by
`TestDispatchFallbackFramingIsContentLength` (ordinary 503 with `Content-Length`, no transfer coding) and `TestDispatchFallbackFramingFollowsSizeRule` (2048 B carries `Content-Length`, larger bodies chunk); this lane's parity tests compare
status, headers and body through a recorder, which is framing-neutral by
design.
