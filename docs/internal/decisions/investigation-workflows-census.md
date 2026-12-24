# Investigation workflows read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for
`GET /api/v0/investigation-workflows` (`eshu-hq/eshu-api#239`) and
`POST /api/v0/investigation-workflows/resolve` (`eshu-hq/eshu-api#430`), part
of epic `#69`, taken against `eshu-api` `HEAD` `a95e405`. Both routes reside in
frozen `d4Wave` (`api/d4_wave.go:119,143`, `Family: "investigation_workflows"`,
`Serve: d4ServeGated`) behind `d4ReadGate` (`api/d4_terminate.go:114`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that `eshu/go` module unless noted
otherwise.

## 1. Classification — Storeless (0 PG, 0 Neo4j, 0 `poolbudget`, 0 goroutines)

| Issue | Route | Capability | Handler (`pin: internal/query/investigation_workflow_handler.go`) | Store class | Lane & env flag |
|---|---|---|---|---|---|
| `#239` | `GET /api/v0/investigation-workflows` | `query.investigation_workflows` | `(*InvestigationWorkflowHandler).list` (`:60-101`) | Storeless | `WaveLaneInvestigationWorkflows` / `ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE` |
| `#430` | `POST /api/v0/investigation-workflows/resolve` | `query.investigation_workflows` | `(*InvestigationWorkflowHandler).resolve` (`:117-145`) | Storeless | `WaveLaneInvestigationWorkflowsResolve` / `ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE` |

Both routes are already mounted by `coreserve.NewCoreServeMux`
(`pin: internal/query/serve_router.go:443` via
`InvestigationWorkflowHandler.Mount` at
`pin: internal/query/investigation_workflow_handler.go:25-28`). The handler
serves only the deterministic in-binary workflow catalog and resolver, with
zero PostgreSQL queries, zero Neo4j queries, zero `poolbudget` allocations, and
zero background goroutines.

## 2. Binding `arbiter-eshu` rulings

1. **Storeless mux:** `CoreServeDeps{DB: nil, Graph: nil, ScopedTokenResolver: nil, GovernanceAudit: nil, Getenv: func(string) string { return "" }, Profile: "production"}`
   (with `ESHU_QUERY_PROFILE` boot validation). Zero reader package, zero
   `poolbudget` delta, zero `graphread` consent required.
2. **Wave compute lane registration:** Register both lanes in
   `api/wave_compute_lanes.go` and `api/wave_compute_table.go` (each default
   OFF, `WaveComputeRequestBudget = 30 * time.Second`, fail-closed local `503`
   when unwired or unready with no `Retry-After`, and `503` with
   `Retry-After: 1` on local budget expiry).
3. **D4 routing seam (`api/d4_family_terminal.go:22`):** Add
   `"investigation_workflows"` to the `waveComputeTerminal` case in
   `d4FamilyTerminal` (`case "infra", "evidence", "investigation_workflows":`),
   leaving `d4Wave` and `d4ReadGate` untouched.

## 3. Wire contract traps

The two routes in this family use **asymmetric error formatting** that parity
tests MUST pin rather than normalize:

- **`#239` (`GET /api/v0/investigation-workflows`):**
  - Query params: `limit` `[1, 200]` default `20`, `offset >= 0`, `view` in
    `"" | "compact" | "full"` (default compact summary).
  - `200 OK` via `WriteSuccess` (`schema_version: "investigation-workflows.v1"`,
    `workflows`, `versions`, `count`, `total`, `limit`, `offset`, `truncated`,
    `next_offset`).
  - **Trap:** Invalid `limit`, `offset`, or `view` returns `400 Bad Request`
    via `querycontract.WriteError` — plain JSON (`{"error": ...}`), **ignoring
    the `Accept` envelope header**.
- **`#430` (`POST /api/v0/investigation-workflows/resolve`):**
  - **Trap:** Decodes JSON via `ReadJSON` (no request body byte cap, no
    `DisallowUnknownFields`, no trailing-token check).
  - `200 OK` via `WriteSuccess` (`schema_version: "investigation-workflows.v1"`,
    `resolved`).
  - `400 Bad Request` (malformed JSON, blank `workflow_id`, or
    `workflow.Resolve` validation failure) and `404 Not Found` (unknown
    `workflow_id`) go through `h.writeError` (`:151-164`), which **does honor
    `Accept` envelope** with capability `"query.investigation_workflows"` and
    falls back to plain `WriteError` otherwise.
- **Trailing slashes:** Both `/api/v0/investigation-workflows/` and
  `/api/v0/investigation-workflows/resolve/` return `404` on the `coreserve`
  mux, matching core.

## 4. Auth matrix and rollback

- **Auth (`d4ReadGate`):** Shared-key Bearer -> local compute (flag ON) or core
  forward (flag OFF); foreign Bearer or session cookie -> explicit relay
  (`viaRelay`); keyless, junk cookie, or empty `apiKey` -> local `401`.
- **Rollback:** Unset `ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE` and/or
  `ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE`; each route returns
  independently to `serveD4Terminated` with zero DB or schema impact.
