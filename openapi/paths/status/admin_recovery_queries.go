// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// AdminRecoveryQueries documents the replay and reopen entries of the
// tier C-c2 admin recovery lane (see AdminRecovery). Core moved both
// entries from admin.go into admin_queries.go, so they ride their own
// fragment to keep the line-verbatim gate on one core file each.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/status/admin_queries.go at commit
// 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// 85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7), gated by
// scripts/check-parity.sh.
const AdminRecoveryQueries = `
    "/api/v0/admin/replay": {
      "post": {
        "tags": ["admin"],
        "summary": "Replay failed work items",
        "description": "Safely replays terminal work items. Requires an explicit reason and idempotency_key, an admin (all-scopes) token, and refuses unsafe failure classes (input_invalid, unsafe_payload, and the manual-review dead-letter triage classes projection_bug and resource_exhausted) unless force is set, whether they arrive as the failure_class selector or as explicit work_item_ids. A 200 with replayed_count 0 means nothing matched. Duplicate delivery of the same idempotency_key returns the prior outcome instead of replaying again. A replayed projector row gets the retry allowance of a new row (#11182): the replay keeps attempt_count (the claim fence, never lowered), sets replay_attempt_baseline to it, and resets admission_wait_attempts to 0, so the row gets 3 projection claims, counted as attempt_count - admission_wait_attempts - replay_attempt_baseline (2 retries; the third failure dead-letters it again), and 48 admission waits (47 retries; the 48th wait dead-letters it again); each returned item carries replay_attempt_baseline. A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["reason", "idempotency_key"],
                "properties": {
                  "work_item_ids": {"type": "array", "items": {"type": "string"}},
                  "scope_id": {"type": "string"},
                  "stage": {"type": "string"},
                  "failure_class": {"type": "string"},
                  "operator_note": {"type": "string"},
                  "reason": {"type": "string", "description": "Why the replay is safe."},
                  "idempotency_key": {"type": "string", "description": "Makes the replay safe under retries and concurrent delivery."},
                  "force": {"type": "boolean", "description": "Replay unsafe failure classes after addressing the cause."},
                  "limit": {"type": "integer"}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Replay request results (duplicate=true when an idempotent prior outcome is returned)", "content": {"application/json": {"schema": {"description": "Replay outcome: performed by this call, or the prior outcome replayed. Owner: admin.replay and admin.respondDuplicateReplay.", "oneOf": [{"type": "object", "description": "Replay performed by this call. Owner: admin.replay.", "required": ["status", "replayed_count", "work_item_ids", "replayed", "idempotency_key", "duplicate"], "properties": {"status": {"type": "string", "enum": ["replayed"], "description": "Replay disposition. Owner: admin.replay."}, "replayed_count": {"type": "integer", "description": "Work items replayed. Owner: admin.replay."}, "work_item_ids": {"type": "array", "items": {"type": "string"}, "description": "Replayed work-item ids. Owner: admin.replay via workItemIDList."}, "replayed": {"type": "array", "description": "Replayed work-item rows. Owner: admin.replay via workItemsToSlice.", "items": ` + adminWorkItemSchema + `}, "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.replay via IdempotencyKey."}, "duplicate": {"type": "boolean", "enum": [false], "description": "False: this call performed the replay. Owner: admin.replay."}}}, {"type": "object", "description": "Idempotent replay: this key already completed. Owner: admin.respondDuplicateReplay.", "required": ["status", "replayed_count", "work_item_ids", "idempotency_key", "duplicate"], "properties": {"status": {"type": "string", "enum": ["replayed"], "description": "Replay disposition. Owner: admin.respondDuplicateReplay."}, "replayed_count": {"type": "integer", "description": "Work items the original replay moved. Owner: admin.respondDuplicateReplay via ReplayedCount."}, "work_item_ids": {"type": "array", "items": {"type": "string"}, "description": "Work-item ids the original replay moved. Owner: admin.respondDuplicateReplay via WorkItemIDs."}, "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.respondDuplicateReplay via IdempotencyKey."}, "duplicate": {"type": "boolean", "enum": [true], "description": "True: the prior outcome was replayed. Owner: admin.respondDuplicateReplay."}}}]}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"description": "Replay requires an admin (all-scopes) token"},
          "409": {"description": "Idempotency key already in progress or reused with different parameters"},
          "422": {
            "description": "Refused without force: the failure_class selector, or at least one explicit work_item_ids row, is in an unsafe or manual-review failure class. Also refused, even with force: at least one explicit work_item_ids row is a projector row whose scope generation is superseded (failure_class projector_replay_generation_superseded, #7130). A request naming such ids is refused whole, nothing is replayed, the idempotency_key is not consumed, and refused_work_items lists only the offending ids.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Replay refusal. Owner: admin.replay, admin.refuseUnsafeExplicitReplay, and admin.refuseSupersededExplicitReplay.",
                  "required": ["status", "reason", "detail"],
                  "properties": {
                    "status": {"type": "string", "enum": ["refused"], "description": "Refusal disposition. Owner: admin.replay."},
                    "reason": {"type": "string", "description": "Machine-readable refusal reason. Owner: admin.replay and admin.refuseUnsafeExplicitReplay."},
                    "detail": {"type": "string", "description": "Operator guidance for the refusal. Owner: admin.replay and admin.refuseUnsafeExplicitReplay."},
                    "failure_class": {"type": "string", "description": "Present when the failure_class selector itself was refused. Owner: admin.replay."},
                    "refused_work_items": {
                      "type": "array",
                      "description": "Present when explicit work_item_ids were refused; sorted by work_item_id. Owner: admin.refuseUnsafeExplicitReplay and admin.refuseSupersededExplicitReplay.",
                      "items": {
                        "type": "object",
                        "description": "One refused work item. Owner: admin.refuseUnsafeExplicitReplay and admin.refuseSupersededExplicitReplay.",
                        "required": ["work_item_id", "failure_class", "reason"],
                        "properties": {
                          "work_item_id": {"type": "string", "description": "Refused work-item id. Owner: admin.refuseUnsafeExplicitReplay."},
                          "failure_class": {"type": "string", "description": "Refused failure class; the superseded-generation class on superseded rows. Owner: admin.refuseUnsafeExplicitReplay and admin.refuseSupersededExplicitReplay."},
                          "generation_id": {"type": "string", "description": "Present for a superseded-generation refusal: the superseded generation the row belongs to. Owner: admin.refuseSupersededExplicitReplay."},
                          "reason": {"type": "string", "description": "Operator guidance for the class. Owner: admin.refuseUnsafeExplicitReplay and admin.refuseSupersededExplicitReplay."}
                        }
                      }
                    }
                  }
                }
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/reopen": {
      "post": {
        "tags": ["admin"],
        "summary": "Reopen completed work items",
        "description": "Reopens completed reducer or shared-projection work for one domain and scope, the admin surface for the #7285 hand-SQL repair. Requires an explicit domain, scope_id, reason and idempotency_key, and an admin (all-scopes) token. Only repo_dependency (one completed intent row per acceptance unit, at the accepted source run), workload_materialization and submodule_pin (succeeded reducer rows) reopen; every other domain is refused. The store resolves the scope's active generation at run time and locks with SKIP LOCKED under a lock_timeout. A 200 with reopened_total_count 0 means nothing matched. Duplicate delivery of the same idempotency_key returns the prior outcome (duplicate=true, totals without the reducer/intent split) instead of reopening again. A scope_id matching more than one scope fails closed with 409, naming the matched scopes. A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["domain", "scope_id", "reason", "idempotency_key"],
                "properties": {
                  "domain": {"type": "string", "enum": ["repo_dependency", "workload_materialization", "submodule_pin"], "description": "Which completed work to reopen."},
                  "scope_id": {"type": "string", "description": "Ingestion scope id or source key."},
                  "reason": {"type": "string", "description": "Why the reopen is safe."},
                  "idempotency_key": {"type": "string", "description": "Makes the reopen safe under retries and concurrent delivery."},
                  "limit": {"type": "integer", "description": "Maximum rows to reopen. Defaults to 1000; larger values are clamped to 1000."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Reopen request results (duplicate=true when an idempotent prior outcome is returned)", "content": {"application/json": {"schema": {"description": "Reopen outcome: performed by this call with the reducer/intent split, or the prior totals replayed. Owner: admin.reopen and admin.respondDuplicateReopen.", "oneOf": [{"type": "object", "description": "Reopen performed by this call. Owner: admin.reopen.", "required": ["status", "domain", "scope_id", "generation_id", "reopened_reducer_count", "reopened_reducer_ids", "reopened_intent_count", "reopened_intent_ids", "reopened_units", "reopened_total_count", "idempotency_key", "duplicate"], "properties": {"status": {"type": "string", "enum": ["reopened"], "description": "Reopen disposition. Owner: admin.reopen."}, "domain": {"type": "string", "enum": ["repo_dependency", "workload_materialization", "submodule_pin"], "description": "Reopened domain. Owner: admin.reopen via Domain."}, "scope_id": {"type": "string", "description": "Reopened scope id. Owner: admin.reopen via ScopeID."}, "generation_id": {"type": "string", "description": "Active generation work was reopened for. Owner: admin.reopen via GenerationID."}, "reopened_reducer_count": {"type": "integer", "description": "Reducer rows reopened. Owner: admin.reopen."}, "reopened_reducer_ids": {"type": "array", "items": {"type": "string"}, "description": "Reopened reducer work-item ids. Owner: admin.reopen via orEmptyStrings."}, "reopened_intent_count": {"type": "integer", "description": "Shared-projection intents reopened. Owner: admin.reopen."}, "reopened_intent_ids": {"type": "array", "items": {"type": "string"}, "description": "Reopened intent ids. Owner: admin.reopen via orEmptyStrings."}, "reopened_units": {"type": "array", "description": "Reopened acceptance units. Owner: admin.reopen via reopenedUnitsToSlice.", "items": ` + adminReopenedUnitSchema + `}, "reopened_total_count": {"type": "integer", "description": "Total rows reopened. Owner: admin.reopen."}, "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.reopen via IdempotencyKey."}, "duplicate": {"type": "boolean", "enum": [false], "description": "False: this call performed the reopen. Owner: admin.reopen."}}}, {"type": "object", "description": "Idempotent replay: totals without the reducer/intent split. Owner: admin.respondDuplicateReopen.", "required": ["status", "reopened_total_count", "reopened_ids", "idempotency_key", "duplicate"], "properties": {"status": {"type": "string", "enum": ["reopened"], "description": "Reopen disposition. Owner: admin.respondDuplicateReopen."}, "reopened_total_count": {"type": "integer", "description": "Total rows the original reopen moved. Owner: admin.respondDuplicateReopen via ReplayedCount."}, "reopened_ids": {"type": "array", "items": {"type": "string"}, "description": "Combined reopened ids. Owner: admin.respondDuplicateReopen via orEmptyStrings."}, "idempotency_key": {"type": "string", "description": "Echo of the request key. Owner: admin.respondDuplicateReopen via IdempotencyKey."}, "duplicate": {"type": "boolean", "enum": [true], "description": "True: the prior outcome was replayed. Owner: admin.respondDuplicateReopen."}}}]}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "409": {"$ref": "#/components/responses/Conflict"},
          "422": {
            "description": "Refused before the idempotency claim, so the key is not consumed: the domain is not one of the three reopenable domains, or the scope has no active generation to reopen work for. Nothing is reopened either way. On a resolve race after the claim the same refused body is returned and the key stays in progress.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Reopen refusal. Owner: admin.reopen.",
                  "required": ["status", "reason", "detail"],
                  "properties": {
                    "status": {"type": "string", "enum": ["refused"], "description": "Refusal disposition. Owner: admin.reopen."},
                    "domain": {"type": "string", "description": "Present when the domain itself was refused. Owner: admin.reopen."},
                    "reason": {"type": "string", "description": "Machine-readable refusal reason. Owner: admin.reopen."},
                    "detail": {"type": "string", "description": "Operator guidance for the refusal. Owner: admin.reopen."}
                  }
                }
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
