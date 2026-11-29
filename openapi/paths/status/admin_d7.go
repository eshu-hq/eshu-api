// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// Shared schema constants the four D7 entries splice, copied verbatim
// with their doc comments from core
// go/internal/query/openapi/paths/status/admin_schemas.go (lines 12-16,
// 48-50, 56-59, 61-64, and 66-69) at the pin AdminD7 names. Core
// splices them into the route entries with string concatenation; this
// file keeps that source form so a re-pin stays a line copy.
const (
	// adminWorkItemSchema is one fact_work_items row as projected by
	// admin.workItemsToSlice: nine fixed keys plus the lease, failure,
	// note, prior-failure, and visibility keys the mapper adds
	// conditionally.
	adminWorkItemSchema = `{"type": "object", "description": "One fact work-item row. Owner: admin.workItemsToSlice via admin.WorkItem.", "required": ["work_item_id", "scope_id", "generation_id", "stage", "domain", "status", "attempt_count", "created_at", "updated_at"], "properties": {"work_item_id": {"type": "string", "description": "Work-item id. Owner: admin.workItemsToSlice via WorkItemID."}, "scope_id": {"type": "string", "description": "Ingestion scope id. Owner: admin.workItemsToSlice via ScopeID."}, "generation_id": {"type": "string", "description": "Generation id. Owner: admin.workItemsToSlice via GenerationID."}, "stage": {"type": "string", "description": "Pipeline stage. Owner: admin.workItemsToSlice via Stage."}, "domain": {"type": "string", "description": "Reducer or projection domain. Owner: admin.workItemsToSlice via Domain."}, "status": {"type": "string", "description": "Work-item status. Owner: admin.workItemsToSlice via Status."}, "attempt_count": {"type": "integer", "description": "Claim attempts spent. Owner: admin.workItemsToSlice via AttemptCount."}, "created_at": {"type": "string", "format": "date-time", "description": "Row creation time. Owner: admin.workItemsToSlice via CreatedAt."}, "updated_at": {"type": "string", "format": "date-time", "description": "Last update time. Owner: admin.workItemsToSlice via UpdatedAt."}, "lease_owner": {"type": "string", "description": "Current lease holder; present only on claimed rows. Owner: admin.workItemsToSlice via LeaseOwner."}, "failure_class": {"type": "string", "description": "Machine failure class; present only on failed rows. Owner: admin.workItemsToSlice via FailureClass."}, "failure_message": {"type": "string", "description": "Failure detail; present only on failed rows. Owner: admin.workItemsToSlice via FailureMessage."}, "operator_note": {"type": "string", "description": "Operator note; present only when set. Owner: admin.workItemsToSlice via OperatorNote."}, "prior_failure": {"type": "object", "description": "Failure evidence kept across an overwrite; present only when the row carries failure_details. Owner: admin.workItemsToSlice via PriorFailure.", "properties": {"status": {"type": "string", "description": "Prior status. Owner: admin.PriorFailure Status."}, "failure_class": {"type": "string", "description": "Prior failure class. Owner: admin.PriorFailure FailureClass."}, "failure_message": {"type": "string", "description": "Prior failure message. Owner: admin.PriorFailure FailureMessage."}, "updated_at": {"type": "string", "description": "Prior update time. Owner: admin.PriorFailure UpdatedAt."}}}, "visible_at": {"type": "string", "format": "date-time", "description": "Visibility time; present only when set. Owner: admin.workItemsToSlice via VisibleAt."}}}`

	// adminBackfillRequestSchema is one backfill request row as projected by
	// admin.backfill: two fixed keys plus the request selectors.
	adminBackfillRequestSchema = `{"type": "object", "description": "One backfill request row. Owner: admin.backfill via admin.BackfillRequest.", "required": ["backfill_request_id", "created_at"], "properties": {"backfill_request_id": {"type": "string", "description": "Backfill request id. Owner: admin.backfill via BackfillRequestID."}, "created_at": {"type": "string", "format": "date-time", "description": "Row creation time. Owner: admin.backfill via CreatedAt."}, "scope_id": {"type": "string", "description": "Scope selector; present only when the request named one. Owner: admin.backfill via ScopeID."}, "generation_id": {"type": "string", "description": "Generation selector; present only when the request named one. Owner: admin.backfill via GenerationID."}, "operator_note": {"type": "string", "description": "Operator note; present only when set. Owner: admin.backfill via OperatorNote."}}}`

	// adminIdempotencyKeyParameter is the optional Idempotency-Key header
	// the backfill, dead-letter, skip, and reindex routes accept (#11759),
	// parsed by admin.parseIdempotencyKey.
	adminIdempotencyKeyParameter = `{"name": "Idempotency-Key", "in": "header", "required": false, "description": "Optional client-stable key. Absent, the request runs exactly as without the feature: no ledger row, the same response body. Present, it must be one value of 1 to 255 visible ASCII characters after trimming, or the request answers 400 with nothing changed. The request dedupes on the admin_replay_requests ledger it shares with replay, reopen, and acknowledge: the first request runs and records its outcome; a same-key retry of the same request answers the recorded outcome with duplicate true and runs nothing; a same-key request while the first has not recorded its outcome answers 409; the key reused for a different request answers 409. A failed mutation or a failed outcome record leaves the key in progress with no expiry, so every retry with it answers 409 and the caller needs a new key. Refusals that change nothing (an invalid key, an ambiguous skip selector, an unresolved reindex selector) run before the key is claimed and leave it unused. Owner: admin.parseIdempotencyKey.", "schema": {"type": "string", "minLength": 1, "maxLength": 255, "pattern": "^[!-~]+$"}}`

	// adminKeyedFields are the response properties a request sent with an
	// Idempotency-Key header adds. Owner: admin.withKey for the first
	// answer and the per-operation replay builders for a duplicate.
	adminKeyedFields = `"idempotency_key": {"type": "string", "description": "The Idempotency-Key header value; present only when the request sent one. Owner: admin.withKey and the admin replay builders."}, "duplicate": {"type": "boolean", "description": "Present only when the request sent an Idempotency-Key: false on the request that ran, true on an answer rebuilt from the recorded outcome. Owner: admin.withKey and the admin replay builders."}`

	// adminWorkItemMutationSchema is the dead-letter and skip 200 body: the
	// transitioned rows, or, for a duplicate keyed request, the recorded
	// count and work item ids without rows.
	adminWorkItemMutationSchema = `{"type": "object", "description": "Work-item mutation results. Owner: admin.deadLetter and admin.skip, with admin.workItemReplayBody for a duplicate keyed request.", "required": ["count"], "properties": {"count": {"type": "integer", "description": "Rows transitioned by the request that ran. Owner: admin.deadLetter and admin.skip."}, "items": {"type": "array", "description": "Transitioned work-item rows; absent on a duplicate keyed answer. Owner: admin.deadLetter and admin.skip via workItemsToSlice.", "items": ` + adminWorkItemSchema + `}, "work_item_ids": {"type": "array", "items": {"type": "string"}, "description": "Duplicate keyed answer only: the recorded ids of the rows the first request transitioned. Owner: admin.workItemReplayBody."}, ` + adminKeyedFields + `}, "oneOf": [{"required": ["items"], "description": "The request ran. Owner: admin.deadLetter and admin.skip."}, {"required": ["work_item_ids", "idempotency_key", "duplicate"], "description": "A duplicate keyed request: the recorded outcome. Owner: admin.workItemReplayBody.", "properties": {"duplicate": {"enum": [true], "description": "Always true on this answer. Owner: admin.workItemReplayBody."}}}]}`
)

// AdminD7 documents the admin-four mutation endpoints whose path keys
// are unique to the D7 tier-C clone lane: reindex, dead-letter, skip,
// and backfill. The C-c2 four (replay, reopen, refinalize,
// recover-generations) share the core source files but keep their own
// path keys on the recovery lane, and the query POSTs stay on the D3
// read lane, so this fragment ports only the four lane entries, never
// a key another lane serves. Each entry documents the optional
// Idempotency-Key header, the 409 a key conflict answers, and the
// idempotency_key and duplicate response fields (eshu-hq/eshu#11783).
//
// Provenance: the shared schema constants above come from core
// go/internal/query/openapi/paths/status/admin_schemas.go (sha256
// d8d014e833ef87d81849b2adfe0a72facce26c16f0508c2f44089dc6fadbcc76),
// the reindex entry from core admin.go (lines 43-112; sha256
// 17069f5d54e55b33322d6fea1bb767e8c15cfa0593d8466b2621ab26f8b52d2a) and
// the dead-letter, skip, and backfill entries from core
// admin_queries.go (lines 182-246 and 369-399; sha256
// abc6f3bba763b9b56732f1443d9caf6cdb7685668e70509221bd3e3d7c11c9c0), all
// at commit 1b0fb89a56270036d213f257f5a1e99d0ffed3ab (merge of
// eshu-hq/eshu#11783). scripts/check-parity.sh pins the three core
// files byte-for-byte under contracts/upstream/, and
// TestSpec_D7FragmentMatchesPinnedCore proves AdminD7 equals core's
// evaluated entries byte for byte.
const AdminD7 = `
    "/api/v0/admin/reindex": {
      "post": {
        "tags": ["admin"],
        "summary": "Request a fleet-wide or per-repository reindex",
        "description": "Records a reindex watermark, stamped by Postgres and never moved backward. With scope workspace (the default) it records the fleet watermark, returned as requested_at: on each sync cycle every git ingester shard forces a full re-parse (reconcile reason reindex_requested) of each repository it owns whose newest activated full generation was ingested before requested_at. With scope repository it resolves each repositories selector to exactly one git default-branch repository scope and records a watermark for each, returned per repository; the owning shard forces a full re-parse (reconcile reason repository_reindex_requested) and syncs requested repositories first. A repository-scoped request is all or nothing: any selector that matches no repository, matches several, or is not a git default-branch scope fails the request with 400 naming every such selector, and nothing is recorded. Both share the reconciliation sweep's per-cycle budget (ESHU_REPO_RECONCILE_MAX_PER_CYCLE) and its in-flight and retry-backoff throttle. A request is satisfied repository by repository as those full generations activate; it is never claimed and has no completion status. Webhook-only ingesters reach only the repositories they are triggered for, and filesystem source mode does not read either watermark. Send the request only after every git ingester runs the target binary: the watermark records when a full generation was ingested, not which parser produced it. Unknown body fields are rejected. A 503 with Retry-After means a transient condition that is safe to retry, and nothing was recorded: the repository catalog lookup hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: reindex requests, repository-scoped reindex requests, or the checkpoint source are not configured on this API instance. No 503 body carries backend error text. The lookup runs with no route deadline, so the route never answers 504. A reader-verdict 503 names capability operator.repository_catalog.lookup in its error envelope. An optional Idempotency-Key header dedupes the request and answers a same-key retry with the recorded watermarks and duplicate true, without recording again; a repository-scoped request resolves every selector before it claims the key, so the all-or-nothing 400 leaves the key unused. A keyed request on an instance with no admin store answers 503. Every request that runs writes a reindex_accepted or repository_reindex_accepted audit event after the upsert.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "properties": {
                  "ingester": {"type": "string", "enum": ["repository"], "default": "repository", "description": "Only the git repository ingesters honor reindex requests."},
                  "scope": {"type": "string", "enum": ["workspace", "repository"], "default": "workspace", "description": "workspace reindexes every repository the git ingesters own; repository reindexes only the repositories listed in repositories."},
                  "repositories": {"type": "array", "minItems": 1, "maxItems": 100, "items": {"type": "string", "minLength": 1}, "description": "Repository selectors (repository ID, scope ID, name, slug, or path) for scope repository. Required with scope repository and rejected with scope workspace."},
                  "force": {"type": "boolean", "default": true, "description": "Must be true or omitted: a reindex always forces a full re-parse, and false is rejected with 400."}
                }
              }
            }
          }
        },
        "responses": {
          "202": {
            "description": "Reindex watermark recorded.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Reindex watermark recorded. Owner: admin.reindex and admin.reindexRepositories.",
                  "required": ["status", "ingester", "scope", "force", "detail"],
                  "properties": {
                    "status": {"type": "string", "enum": ["accepted"], "description": "Request disposition. Owner: admin.reindex."},
                    "ingester": {"type": "string", "enum": ["repository"], "description": "Honoring ingester. Owner: admin.decodeReindexRequest via Ingester."},
                    "scope": {"type": "string", "enum": ["workspace", "repository"], "description": "Request scope. Owner: admin.decodeReindexRequest via Scope."},
                    "force": {"type": "boolean", "enum": [true], "description": "A reindex always forces a full re-parse. Owner: admin.reindex via Force."},
                    "requested_at": {"type": "string", "format": "date-time", "description": "scope workspace only: the stored fleet reindex watermark in UTC. A request never lowers it. Owner: admin.reindex via RequestedAt."},
                    "repositories": {
                      "type": "array",
                      "description": "scope repository only: one entry per distinct repository scope, sorted by scope_id. Owner: admin.reindexRepositories.",
                      "items": {
                        "type": "object",
                        "description": "One repository watermark. Owner: admin.reindexRepositories.",
                        "required": ["repository_id", "scope_id", "requested_at"],
                        "properties": {
                          "repository_id": {"type": "string", "description": "Reindexed repository id. Owner: admin.reindexRepositories via repositoryIDByScope."},
                          "scope_id": {"type": "string", "description": "Reindexed scope id. Owner: admin.reindexRepositories via ScopeID."},
                          "requested_at": {"type": "string", "format": "date-time", "description": "The stored per-repository reindex watermark in UTC. A request never lowers it. Owner: admin.reindexRepositories via RequestedAt."}
                        }
                      }
                    },
                    "detail": {"type": "string", "description": "Watermark contract text. Owner: admin.reindexAcceptedDetail and admin.repositoryReindexAcceptedDetail."},
                    ` + adminKeyedFields + `
                  },
                  "oneOf": [
                    {"required": ["requested_at"], "properties": {"scope": {"enum": ["workspace"], "description": "Workspace scope: fleet watermark in requested_at. Owner: admin.reindex."}}},
                    {"required": ["repositories"], "properties": {"scope": {"enum": ["repository"], "description": "Repository scope: per-repository watermarks in repositories. Owner: admin.reindexRepositories."}}}
                  ]
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "409": {"description": "Idempotency-Key conflict: the key was used for a different request, or the first request with it has not recorded its outcome.", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ErrorResponse"}}}},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/dead-letter": {
      "post": {
        "tags": ["admin"],
        "summary": "Dead-letter work items",
        "description": "A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. At least one selector is required: work_item_ids, scope_id, or stage. An optional Idempotency-Key header dedupes the request; a duplicate answers the recorded count and work_item_ids without items. Every request that runs writes a dead_letter_accepted audit event after the update.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "description": "Dead-letter selectors; at least one of work_item_ids, scope_id, or stage is required. Owner: admin.deadLetter.",
                "properties": {
                  "work_item_ids": {"type": "array", "items": {"type": "string"}, "description": "Work items to dead-letter, per admin.deadLetter."},
                  "scope_id": {"type": "string", "description": "Dead-letter every matching work item in this scope, per admin.deadLetter."},
                  "stage": {"type": "string", "description": "Dead-letter every matching work item in this stage, per admin.deadLetter."},
                  "failure_class": {"type": "string", "description": "Dead-letter only work items in this failure class, per admin.deadLetter."},
                  "operator_note": {"type": "string", "description": "Operator note recorded with the transition, per admin.deadLetter."},
                  "limit": {"type": "integer", "description": "Maximum rows to transition; defaults to 100 when absent or non-positive, per admin.deadLetter."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Dead-letter request results", "content": {"application/json": {"schema": ` + adminWorkItemMutationSchema + `}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "409": {"description": "Idempotency-Key conflict: the key was used for a different request, or the first request with it has not recorded its outcome.", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ErrorResponse"}}}},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/skip": {
      "post": {
        "tags": ["admin"],
        "summary": "Skip repository work items",
        "description": "Dead-letters at most 100 pending, retrying, or failed work items for a repository or scope. Claimed, running, succeeded, superseded, and already dead-lettered items are left unchanged. The response count includes only rows transitioned by this call. The repository_id accepts a scope id or a source key; a selector matching more than one scope fails closed with 409, naming the matched scopes. A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. An optional Idempotency-Key header dedupes the request; a keyed skip resolves repository_id first, so an ambiguous selector answers 409 and leaves the key unused, and a duplicate answers the recorded count and work_item_ids without items. Every request that runs writes a skip_accepted audit event after the update.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "description": "Skip selectors. Owner: admin.skip.",
                "required": ["repository_id"],
                "properties": {
                  "repository_id": {"type": "string", "description": "Repository, scope id, or source key whose work items are skipped, per admin.skip; required and must not be empty."},
                  "operator_note": {"type": "string", "description": "Operator note recorded with the transition, per admin.skip."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Skip request results", "content": {"application/json": {"schema": ` + adminWorkItemMutationSchema + `}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "409": {"$ref": "#/components/responses/Conflict"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/backfill": {
      "post": {
        "tags": ["admin"],
        "summary": "Request a backfill",
        "description": "A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. At least one selector is required: scope_id or generation_id. Without an Idempotency-Key header a repeated request records a second backfill request row; with one, a same-key retry answers the first row with duplicate true and records nothing. Every request that runs writes a backfill_accepted audit event after the insert.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "description": "Backfill selectors; at least one of scope_id or generation_id is required. Owner: admin.backfill.",
                "properties": {
                  "scope_id": {"type": "string", "description": "Scope to backfill, per admin.backfill."},
                  "generation_id": {"type": "string", "description": "Generation to backfill, per admin.backfill."},
                  "operator_note": {"type": "string", "description": "Operator note recorded with the request, per admin.backfill."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Backfill request results", "content": {"application/json": {"schema": {"type": "object", "description": "Backfill request record. Owner: admin.backfill.", "required": ["status", "backfill_request"], "properties": {"status": {"type": "string", "enum": ["accepted"], "description": "Request disposition. Owner: admin.backfill."}, "backfill_request": ` + adminBackfillRequestSchema + `, ` + adminKeyedFields + `}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "409": {"description": "Idempotency-Key conflict: the key was used for a different request, or the first request with it has not recorded its outcome.", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ErrorResponse"}}}},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
