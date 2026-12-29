// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// StatusExtraReads documents the phase-2 extra-port Status read
// endpoints the StatusExtraReadAdmission v0 pin covers: the index
// status GETs in both their /api/v0/status/index and legacy
// (/api/v0/index-status) spellings (satellite-design Decision 5(c) on
// eshu-hq/eshu#9669, gap 03 phase 2). The terminated routes still cross
// unpinned legs (Neo4j repository counts, env-derived config); those
// legs ride the terminated forward as core-served bytes with no
// dest-owned port, disclosed per route in
// contracts/d6-status-supplychain.md. The entries reference only the
// shared responses (BadRequest, Forbidden, InternalError,
// GatewayTimeout, ServiceUnavailable) and the ActiveWorkSource,
// CoordinatorSource, and TerraformStateSource schemas, so the lane adds
// no other schemas. Core moved the legacy /api/v0/index-status entry
// into index_legacy.go, so it rides StatusIndexLegacy
// (status_index_legacy.go) and this fragment carries /api/v0/status/index.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/status/routes.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// 9a9849cf815f4f6c98bd7b04bc4daf21ee12ff845fa9def177af05d11a94a071).
// Core ships the lane entries and the relay-only routes in one file, so
// no whole-file byte-identical port can serve this lane only; this
// subset keeps the line-verbatim property instead, gated by
// scripts/check-parity.sh.
const StatusExtraReads = `
    "/api/v0/status/index": {
      "get": {
        "tags": ["status"],
        "summary": "Get index status",
        "description": "Returns the index status summary. Scoped tokens are admitted and receive a scoped shape instead of the deployment-wide report: only version, scoped=true, repository_count (counted over the caller's granted repositories and ingestion scopes inside the graph query, never an unfiltered count), completeness_state=scoped_repository_count_only, and withheld_sections naming status, reasons, queue, queue_blockages, coordinator, scope_activity, aws_materialization, semantic_extraction, terraform_state, repository_count_by_state, repository_retirements, and graph. Those sections are process-global and cannot be attributed to a grant, and a queue_blockages row reports conflict_key as COALESCE(conflict_key, scope_id), a raw scope id, so they are withheld rather than redacted and the status snapshot is not read for a scoped caller. A scoped caller with no granted repository or ingestion scope receives repository_count 0 without a graph query. A failed graph count returns 500, an unavailable graph backend 503, and a graph read deadline 504, never 0. That holds for an unscoped caller too: once the status snapshot read succeeds, a failed graph repository count answers 503 when the graph backend is unavailable, 504 on a graph read deadline, and 500 with a fixed message otherwise, never a silent repository_count 0. Callers holding the shared key receive the full report unchanged. A hosted BrowserSessionRoutePolicy that refuses all-scope callers on grant-bound routes refuses them here with a 403. A 503 with Retry-After means a transient condition that is safe to retry: for an unscoped caller the status snapshot read hit a stale or timed-out PostgreSQL reader or the graph repository count found the graph backend unavailable, and for a scoped caller, whose only read is the granted-repository count in the graph (the status snapshot is not read), the graph backend is unavailable; a 503 without Retry-After means a configuration state: the status reader (unscoped caller) or the graph backend (scoped caller) is not configured on this API instance. A scoped or unscoped caller's graph count that exceeds its read deadline answers 504. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.index_status.",
        "operationId": "getIndexStatus",
        "x-scoped-token-support": true,
        "responses": {
          "200": {
            "description": "Index status",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"},
                    "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"},
                    "terraform_state_source": {"$ref": "#/components/schemas/TerraformStateSource"},
                    "version": {"type": "string", "description": "Server build version, always present on both the full and scoped shapes. Owner: query.StatusHandler.getIndexStatus and getScopedIndexStatus via buildinfo.AppVersion."},
                    "status": {"type": "string", "description": "Aggregate index health state token. Owner: query.StatusHandler.getIndexStatus over status.BuildReport."},
                    "scoped": {"type": "boolean", "description": "true only on the scoped shape; absent for shared-key callers."},
                    "completeness_state": {"type": "string", "enum": ["scoped_repository_count_only"], "description": "Present only on the scoped shape."},
                    "withheld_sections": {"type": "array", "items": {"type": "string"}, "description": "Present only on the scoped shape: the deployment-wide sections not returned."},
                    "reasons": {"type": "array", "description": "Machine-readable reasons behind a non-healthy state; empty when healthy. Owner: query.StatusHandler.getIndexStatus over status.BuildReport.", "items": {"type": "string"}},
                    "repository_count": {"type": "integer", "description": "Repository rows counted in the graph; on the scoped shape counted over the caller's granted repositories only. Owner: query.StatusHandler.getIndexStatus."},
                    "repository_count_by_state": {"type": "object", "description": "Deployment-wide repository count split by graph evidence source (#7766): indexed rows carry evidence_source projector/canonical, every other row reads stub. Withheld from scoped callers. Owner: query.status_index_retirement indexStatusRepositoryCountByState.", "properties": {"indexed": {"type": "integer", "description": "Indexed repository rows. Owner: query.status_index_retirement indexStatusRepositoryCountByState."}, "stub": {"type": "integer", "description": "Stub repository rows. Owner: query.status_index_retirement indexStatusRepositoryCountByState."}}},
                    "repository_retirements": {"type": "object", "description": "Bounded retirement tombstone aggregate (#7766). Counts only, no ids. Withheld from scoped callers. Owner: query.status_index_retirement indexRetirementSummaryToMap.", "properties": {"counts_by_state": {"type": "object", "description": "Tombstone rows by state. Owner: query.status_index_retirement indexRetirementSummaryToMap.", "additionalProperties": {"type": "integer"}}, "oldest_pending_age_seconds": {"type": "number", "description": "Now minus the oldest open pending row requested_at; absent with no pending row."}, "last_completed_at": {"type": "string", "format": "date-time", "description": "Newest complete row retired_at; absent with no completion."}}},
                    "graph": {"type": "object", "description": "Whole-graph totals (#931): every node and every relationship in the graph, no label/type filter. Present only on the unscoped shape when a graph backend is configured; omitted entirely (never zero-filled) without one, and withheld from scoped callers. A failed totals read surfaces like the repository count, never as zeros. Owner: query.status_graph_totals indexStatusGraphTotals.", "properties": {"node_count": {"type": "integer", "description": "Total graph nodes. Owner: query.status_graph_totals indexStatusGraphTotals."}, "relationship_count": {"type": "integer", "description": "Total graph relationships. Owner: query.status_graph_totals indexStatusGraphTotals."}}},
                    "queue": ` + queueSnapshotSchema + `,
                    "queue_blockages": {
                      "type": "array",
                      "description": "Queue blockages with raw conflict keys. Withheld from scoped callers; see withheld_sections.",
                      "items": ` + queueBlockageItemSchema + `
                    },
                    "coordinator": ` + coordinatorSchema + `,
                    "scope_activity": ` + scopeActivitySchema + `,
                    "aws_materialization": ` + awsMaterializationSchema + `,
                    "semantic_extraction": ` + semanticExtractionSchema + `,
                    "terraform_state": ` + terraformStateSchema + `
                  }
                }
              }
            }
          },
          "403": {"$ref": "#/components/responses/Forbidden"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "504": {"$ref": "#/components/responses/GatewayTimeout"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
