// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// AdminRecovery documents the admin recovery mutation endpoints whose
// path keys are unique to the tier C-c2 lane: replay, reopen, refinalize,
// and recover-generations. The relay-only four (backfill, dead-letter,
// reindex, skip) share the core source file but keep their own path keys
// and stay on the generic relay with no admission pin, so this fragment
// ports only the four lane entries — never a key the relay still serves.
// The refinalize and recover-generations entries reference three shared
// schemas (SkippedScopesReport, DeltaActiveScopesReport,
// ReindexRequestsWrittenReport) that no relay-only route references, so
// the lane ports exactly those schemas alongside the entries. Core moved
// replay and reopen into admin_queries.go, so those two ride
// AdminRecoveryQueries (admin_recovery_queries.go) and this fragment
// carries refinalize and recover-generations.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/status/admin.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// 2b9935d0631766c479b05f4a4de936dec508631bcb0e0625a328e40eaf3f23cb).
// Core ships the lane entries and the relay-only routes in one file, so no
// whole-file byte-identical port can serve this lane only; this subset
// keeps the line-verbatim property instead, gated by
// scripts/check-parity.sh.
const AdminRecovery = `
    "/api/v0/admin/refinalize": {
      "post": {
        "tags": ["admin"],
        "summary": "Refinalize scopes",
        "description": "A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the recovery handler or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "description": "Refinalize selectors. Owner: admin.refinalize.",
                "required": ["scope_ids"],
                "properties": {
                  "scope_ids": {"type": "array", "minItems": 1, "items": {"type": "string"}, "description": "Scopes to re-enqueue, per admin.refinalize; must not be empty."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "Refinalize request accepted. Alongside status, enqueued, scope_ids, and the five dedup counters it carries skipped_scopes, the scopes named in the request that were considered but not re-enqueued, by reason, delta_active_scopes, the re-enqueued scopes whose generation is a delta and whose graph stays incomplete until a full generation activates, and reindex_requests_written, the per-repository reindex watermarks written for them in the same transaction.",
            "content": {"application/json": {"schema": {"type": "object", "description": "Refinalize outcome. Owner: admin.refinalize serving recovery.RefinalizeResult.", "required": ["status", "enqueued", "scope_ids", "reducer_work_deleted", "shared_intents_reopened", "readiness_phases_cleared", "generations_retired", "shared_projection_acceptance_cleared", "skipped_scopes", "delta_active_scopes", "reindex_requests_written"], "properties": {"status": {"type": "string", "enum": ["accepted"], "description": "Request disposition. Owner: admin.refinalize."}, "enqueued": {"type": "integer", "description": "Scope generations re-enqueued. Owner: admin.refinalize via Enqueued."}, "scope_ids": {"type": "array", "items": {"type": "string"}, "description": "Scopes re-enqueued. Owner: admin.refinalize via ScopeIDs."}, "reducer_work_deleted": {"type": "integer", "description": "Succeeded reducer work items removed. Owner: admin.refinalize via ReducerWorkDeleted."}, "shared_intents_reopened": {"type": "integer", "description": "Shared projection intents reopened. Owner: admin.refinalize via SharedIntentsReopened."}, "readiness_phases_cleared": {"type": "integer", "description": "Graph projection phase rows removed. Owner: admin.refinalize via ReadinessPhasesCleared."}, "generations_retired": {"type": "integer", "description": "Active relationship generations superseded. Owner: admin.refinalize via GenerationsRetired."}, "shared_projection_acceptance_cleared": {"type": "integer", "description": "Shared projection acceptance rows deleted. Owner: admin.refinalize via SharedProjectionAcceptanceCleared."}, "skipped_scopes": {"$ref": "#/components/schemas/SkippedScopesReport"}, "delta_active_scopes": {"$ref": "#/components/schemas/DeltaActiveScopesReport"}, "reindex_requests_written": {"$ref": "#/components/schemas/ReindexRequestsWrittenReport"}}}}}
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "409": {"description": "Recovery could not acquire the reducer claim fence within its bounded retry window; response contains blocked/claim_fence_busy. Retry after queue contention subsides."},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/recover-generations": {
      "post": {
        "tags": ["admin"],
        "summary": "Recover wedged generations",
        "description": "Operator escape hatch for generations that wedge active without advancing past canonical-nodes-committed, and the disaster-recovery entry point for rebuilding the graph from preserved Postgres facts. Durably re-enqueues projector work through the same Go work queue refinalize uses (re-driving reduce -> readiness -> projection over existing facts, no re-clone) and records the action in the admin_replay_requests ledger. Send either scope_ids or all_scopes, never both. all_scopes re-enqueues every recoverable scope, which is what a graph rebuild after a Postgres restore or a graph-backend swap needs: each active scope through its active generation, and each failed scope with no active generation through its newest failed generation (a named failed scope in scope_ids is recovered the same way). Scopes it cannot re-enqueue are reported in skipped_scopes, by reason, so a partial rebuild is visible. Requires an explicit reason and idempotency_key and an admin (all-scopes) token. Duplicate delivery of the same idempotency_key returns the prior outcome (duplicate=true) instead of re-enqueuing; a key reused across the two modes conflicts. In the same transaction it clears the dedup state for exactly those generations - succeeded reducer work items, completed shared projection intents, graph projection phase rows, active relationship generations, and shared projection acceptance rows - because all five outlive a graph wipe and would otherwise tell the pipeline the work is already done, leaving the rebuild stuck at source-local structure. A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the recovery handler, the admin store, or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["reason", "idempotency_key"],
                "properties": {
                  "scope_ids": {"type": "array", "items": {"type": "string"}, "description": "Scopes whose wedged generations should be re-driven: an active scope through its active generation, a failed scope through its newest failed generation. Required unless all_scopes is true."},
                  "all_scopes": {"type": "boolean", "default": false, "description": "Re-enqueue every recoverable scope (active scopes and failed scopes with a failed generation), for rebuilding the graph from preserved facts when no scope list is available. Cannot be combined with scope_ids."},
                  "reason": {"type": "string", "description": "Why the recovery is safe."},
                  "idempotency_key": {"type": "string", "description": "Makes the recovery safe under retries and concurrent delivery."}
                },
                "oneOf": [
                  {"required": ["scope_ids"], "properties": {"scope_ids": {"minItems": 1}, "all_scopes": {"enum": [false]}}},
                  {"required": ["all_scopes"], "properties": {"all_scopes": {"enum": [true]}, "scope_ids": {"maxItems": 0}}}
                ]
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "A recovery this call performed, or the prior outcome replayed for an idempotency_key that already completed. The two shapes differ: only the first reports the dedup state cleared.",
            "content": {
              "application/json": {
                "schema": {
                  "oneOf": [
                    {
                      "type": "object",
                      "description": "Recovery performed by this call. Alongside status, enqueued, and scope_ids it reports the dedup state cleared so the re-projection rebuilds the whole graph rather than only its source-local layer. After a graph wipe all five counters should be non-zero; five zeros mean the rebuild will restore source-local structure and nothing else.",
                      "required": ["status", "enqueued", "scope_ids", "reducer_work_deleted", "shared_intents_reopened", "readiness_phases_cleared", "generations_retired", "shared_projection_acceptance_cleared", "skipped_scopes", "delta_active_scopes", "reindex_requests_written", "idempotency_key", "duplicate"],
                      "properties": {
                        "status": {"type": "string", "enum": ["recovered"], "description": "Recovery disposition. Owner: admin.recoverGenerations."},
                        "enqueued": {"type": "integer", "description": "Scope generations re-enqueued for projection. Owner: admin.recoverGenerations via Enqueued."},
                        "scope_ids": {"type": "array", "items": {"type": "string"}, "description": "Scopes actually re-enqueued. Owner: admin.recoverGenerations via ScopeIDs."},
                        "reducer_work_deleted": {"type": "integer", "description": "Succeeded reducer work items removed so the re-projection's enqueue is not deduplicated away. Owner: admin.recoverGenerations via ReducerWorkDeleted."},
                        "shared_intents_reopened": {"type": "integer", "description": "Shared projection intents whose completed_at was cleared so the partition workers drain them again. Owner: admin.recoverGenerations via SharedIntentsReopened."},
                        "readiness_phases_cleared": {"type": "integer", "description": "Graph projection phase rows removed, because they outlive a graph wipe and would otherwise assert canonical nodes are committed for an empty graph. Owner: admin.recoverGenerations via ReadinessPhasesCleared."},
                        "generations_retired": {"type": "integer", "description": "Active relationship generations superseded so the re-projection never consumes the prior wave's resolved rows as current truth. Owner: admin.recoverGenerations via GenerationsRetired."},
                        "shared_projection_acceptance_cleared": {"type": "integer", "description": "Shared projection acceptance rows deleted so the repo_dependency lane cannot project edges for a refinalized generation from its pre-wipe watermark; the re-projection's intent commits re-advance acceptance. Owner: admin.recoverGenerations via SharedProjectionAcceptanceCleared."},
                        "skipped_scopes": {"$ref": "#/components/schemas/SkippedScopesReport"},
                        "delta_active_scopes": {"$ref": "#/components/schemas/DeltaActiveScopesReport"},
                        "reindex_requests_written": {"$ref": "#/components/schemas/ReindexRequestsWrittenReport"},
                        "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.recoverGenerations via IdempotencyKey."},
                        "duplicate": {"type": "boolean", "enum": [false], "description": "False: this call performed the recovery. Owner: admin.recoverGenerations."}
                      }
                    },
                    {
                      "type": "object",
                      "description": "Idempotent replay: this key already completed, and nothing was re-enqueued. The five dedup counters, skipped_scopes, delta_active_scopes, and reindex_requests_written are absent because the admin_replay_requests ledger does not persist them, so a retry issued after the original response was lost cannot report what that recovery cleared. Read the counters from the original response, or from the projector queue and shared-intent backlog directly.",
                      "required": ["status", "enqueued", "scope_ids", "idempotency_key", "duplicate"],
                      "properties": {
                        "status": {"type": "string", "enum": ["recovered"], "description": "Recovery disposition. Owner: admin.respondDuplicateRecoverGenerations."},
                        "enqueued": {"type": "integer", "description": "Scope generations the original recovery re-enqueued. Owner: admin.respondDuplicateRecoverGenerations via ReplayedCount."},
                        "scope_ids": {"type": "array", "items": {"type": "string"}, "description": "Scopes the original recovery re-enqueued. Owner: admin.respondDuplicateRecoverGenerations via WorkItemIDs."},
                        "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.respondDuplicateRecoverGenerations via IdempotencyKey."},
                        "duplicate": {"type": "boolean", "enum": [true], "description": "True: the prior outcome was replayed. Owner: admin.respondDuplicateRecoverGenerations."}
                      }
                    }
                  ]
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"description": "Recovery requires an admin (all-scopes) token"},
          "409": {"description": "Idempotency key already in progress or reused with different scope_ids, or recovery could not acquire the reducer claim fence within its bounded retry window. On claim-fence exhaustion, the response contains blocked/claim_fence_busy, the idempotency key remains in_progress, and retry requires a fresh key after contention subsides."},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
