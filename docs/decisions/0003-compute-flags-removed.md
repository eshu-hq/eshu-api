# ADR-0003: Remove Legacy `ESHU_API_*_COMPUTE` Cutover Flags

- **Status:** Accepted (`eshu-hq/eshu-api#888`, epic `eshu-hq/eshu#13254`)
- **Date:** 2026-12-24

## Context

During the incremental extraction of `eshu-api` from the core process, each
local compute lane shipped behind an opt-in boolean environment variable
(`ESHU_API_*_COMPUTE`, 126 distinct production variables in total). After
ADR-0002 Phase P8 removed outbound core HTTP relay completely, keeping a
compute flag off no longer forwarded to core — it simply returned a local
`503 backend_unavailable`. Carrying 126 dark-launch flags alongside DSN
configuration duplicated operator state, complicated boot and routing tables,
and left dead fallback paths throughout `api/` and `cmd/eshu-api/`.

## Decision

1. **All 126 `ESHU_API_*_COMPUTE` cutover flags are removed.** Every local
   compute lane is wired unconditionally; `ESHU_API_UNIFIED_AUTH` is
   retained because it selects the authentication architecture (local
   multi-class credential resolution vs shared-key-only outer gate), not a
   cutover lane.
2. **DSN / primary-input presence gates pool construction.** Each
   store-backed lane checks whether its primary input (DSN or
   `ESHU_API_GRAPH_READ_URI`) is non-empty before running `LoadConfig`,
   opening pools, or enforcing lane-specific profile/embedder validation.
   - Absent DSN/URI → no pool opens, boot succeeds, routes answer local
     `503 backend_unavailable` (`details.reason=unconfigured`). A minimal
     standalone boot with only `ESHU_API_KEY` stays valid.
   - Present DSN/URI → full `LoadConfig`, schema/grant probes, and
     lane-specific validation run; invalid config refuses boot fast without
     echoing secrets.
   - Storeless lanes (`capabilities`, `surface-inventory`, `visualizations`,
     `service-report`, `answer-quality-score`, `investigation-packet-render`,
     `report-bundle`, `collector-extraction-readiness`, `fact-schema-versions`)
     wire unconditionally when enforcement is configured.
3. **Startup validation for removed flags (`api/removed_flags.go`).**
   `api.ValidateRemovedComputeFlags` runs in `cmd/eshu-api/main.go:runWith`
   after flag parsing and `loadDrainConfig`, before any pool opens, against
   the frozen sorted registry of all 126 retired names (`RemovedComputeEnvVars`,
   excluding the never-shipped phantom `ESHU_API_CONTENT_COMPUTE`):
   - **Unset or whitespace-only:** ignored.
   - **`1` or `true` (trimmed, case-insensitive — the old ON values):**
     behavior is unchanged because lanes are always on; boot logs a single
     structured `WARN` listing `"removed_flags"` and proceeds for one
     release window.
   - **Any other non-empty value (e.g., `0`, `false` — explicit rollback
     pins):** boot is refused before listening, naming every offending
     variable so an upgrade never silently turns on a lane an operator
     explicitly pinned off.
4. **Route registration is grouped by domain.** Per-wave and versioned
   (`coreserve_v09*.go`) route registration files are consolidated into
   domain-grouped `api/routes_*.go` files with identical `ServeMux`
   resolution proven by the unregenerated route-table goldens.
   `auth_g*_wave.go` files stay intact as pool-generation boundaries (G2–G7).

## Consequences

- Existing deployments that set `ESHU_API_*_COMPUTE=1` continue booting with
  a single structured warning until operators scrub the retired variables.
- Deployments that pinned a lane off with `=0`/`=false` fail fast at boot
  with a clear message instead of silently enabling the lane.
- Deployments with no DSNs configured still boot cleanly with `/health`
  and `/readyz` returning `200` and store-backed `/api/v0/*` routes
  answering local `503 backend_unavailable`.
- `internal/readclient` (dead since P8) is deleted; `internal/l2preflight`
  triggers auth DSN completeness checks whenever any of the 11 auth DSNs is
  present rather than keying off `ESHU_API_AUTH_COMPUTE`.
