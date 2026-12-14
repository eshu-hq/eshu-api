// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// AdminReads documents the operator admin read endpoints whose path
// keys are unique to the D3 lane: the six query POSTs (work-items,
// decisions, dead-letters, input-invalid-facts, changed-since
// poisoned-links, replay-events). The relay-only mutations and the 3
// Gap 02 Admin GETs (delta-union completeness, reindex progress,
// tuning-report) share the core source file but keep their own path
// keys — the GETs are pinned and served by the trio lane
// (delta_union_completeness.go, reindex_progress.go,
// admin_tuning_report.go) — so this fragment ports only the six lane
// entries, never a key another lane serves. The entries reference
// only the shared responses (BadRequest, Forbidden, InternalError,
// ServiceUnavailable), so the lane adds no schemas.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/status/admin_queries.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// 85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7,
// the recovery-lane pin — admin.go is byte-identical there and at the
// D2 wave pin). Core ships the lane entries and the relay-only routes
// in one file, so no whole-file byte-identical port can serve this
// lane only; this subset keeps the line-verbatim property instead,
// gated by scripts/check-parity.sh.
const AdminReads = `
    "/api/v0/admin/work-items/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query fact work items",
        "description": "A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. The read runs with no route deadline, so it never answers 504. A reader-verdict 503 names capability operator.work_items.list in its error envelope. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "description": "Work-item list filters; every filter is optional. Owner: admin.listWorkItems.",
                "properties": {
                  "statuses": {"type": "array", "items": {"type": "string"}, "description": "Return only work items in these statuses, per admin.listWorkItems."},
                  "scope_id": {"type": "string", "description": "Return only work items for this scope, per admin.listWorkItems."},
                  "stage": {"type": "string", "description": "Return only work items in this stage, per admin.listWorkItems."},
                  "failure_class": {"type": "string", "description": "Return only work items in this failure class, per admin.listWorkItems."},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100, "description": "Maximum rows to return (1-500); defaults to 100 when absent, rejects negative or >500 with HTTP 400, per admin.listWorkItems."},
                  "offset": {"type": "integer", "minimum": 0, "default": 0, "description": "Zero-based row offset for paging; rejects negative values with HTTP 400, per admin.listWorkItems."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Admin work-item query results. Each item carries replay_attempt_baseline: the attempt_count a projector row had at its last operator replay, or 0 when it was never replayed (#11182).", "content": {"application/json": {"schema": {"type": "object", "description": "Admin work-item query results. Owner: admin.listWorkItems.", "required": ["count", "limit", "offset", "truncated", "items", "pagination"], "properties": {"count": {"type": "integer", "description": "Rows returned. Owner: admin.listWorkItems."}, "limit": {"type": "integer", "description": "Applied page limit (1-500). Owner: admin.listWorkItems."}, "offset": {"type": "integer", "description": "Applied zero-based row offset. Owner: admin.listWorkItems."}, "truncated": {"type": "boolean", "description": "True when more rows matched than limit. Owner: admin.listWorkItems."}, "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: admin.listWorkItems."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by admin.listWorkItems."}, "items": {"type": "array", "description": "Work-item rows. Owner: admin.listWorkItems via workItemsToSlice.", "items": ` + adminWorkItemSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/decisions/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query projection decisions",
        "description": "A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. The read runs with no route deadline, so it never answers 504. A reader-verdict 503 names capability operator.decisions.list, or operator.decision_evidence.list for the include_evidence read in its error envelope. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "description": "Decision list selectors. Owner: admin.listDecisions.",
                "required": ["repository_id", "source_run_id"],
                "properties": {
                  "repository_id": {"type": "string", "description": "Repository to list decisions for, per admin.listDecisions; required."},
                  "source_run_id": {"type": "string", "description": "Source run to list decisions for, per admin.listDecisions; required."},
                  "decision_type": {"type": "string", "description": "Return only decisions of this type, per admin.listDecisions."},
                  "include_evidence": {"type": "boolean", "description": "Include per-decision evidence rows, per admin.listDecisions."},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100, "description": "Maximum rows to return (1-500); defaults to 100 when absent, rejects negative or >500 with HTTP 400, per admin.listDecisions."},
                  "offset": {"type": "integer", "minimum": 0, "default": 0, "description": "Zero-based row offset for paging; rejects negative values with HTTP 400, per admin.listDecisions."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Projection decision query results", "content": {"application/json": {"schema": {"type": "object", "description": "Projection decision query results. Owner: admin.listDecisions.", "required": ["count", "limit", "offset", "truncated", "decisions", "pagination"], "properties": {"count": {"type": "integer", "description": "Decisions returned. Owner: admin.listDecisions."}, "limit": {"type": "integer", "description": "Applied page limit (1-500). Owner: admin.listDecisions."}, "offset": {"type": "integer", "description": "Applied zero-based row offset. Owner: admin.listDecisions."}, "truncated": {"type": "boolean", "description": "True when more decisions matched than limit. Owner: admin.listDecisions."}, "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: admin.listDecisions."}, "evidence_truncated": {"type": "boolean", "description": "Present when include_evidence is true; true when any returned decision exceeded the 50-row per-decision evidence cap. Owner: admin.listDecisions."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by admin.listDecisions."}, "decisions": {"type": "array", "description": "Decision rows, with bounded evidence (max 50 per decision) only when include_evidence is set. Owner: admin.listDecisions.", "items": ` + adminDecisionSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/dead-letters/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query dead-letter work items",
        "description": "Returns a bounded deterministic page of durable fact_work_items dead letters. Requires limit and timeout_ms, supports failure_class, domain, scope_id, collector_kind, and updated_at window filters, and returns truncated=true when more rows matched than the requested limit. Scoped tokens are restricted to their granted component scopes. A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. A reader-verdict 503 names capability operator.dead_letters.list in its error envelope. Unknown body fields are rejected.",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["limit", "timeout_ms"],
                "properties": {
                  "failure_class": {"type": "string"},
                  "domain": {"type": "string"},
                  "scope_id": {"type": "string"},
                  "collector_kind": {"type": "string"},
                  "updated_after": {"type": "string", "format": "date-time"},
                  "updated_before": {"type": "string", "format": "date-time"},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500},
                  "offset": {"type": "integer", "minimum": 0, "default": 0},
                  "timeout_ms": {"type": "integer", "minimum": 1, "maximum": 30000}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Bounded dead-letter page with schema_version, limit, offset, count, truncated, next_offset, pagination, and items", "content": {"application/json": {"schema": {"type": "object", "description": "Bounded dead-letter page. Owner: admin.writeDeadLetterList.", "required": ["schema_version", "limit", "offset", "count", "truncated", "items", "pagination"], "properties": {"schema_version": {"type": "string", "description": "Page schema version. Owner: admin.deadLetterListSchemaVersion."}, "limit": {"type": "integer", "description": "Requested page limit. Owner: admin.listDeadLetters."}, "offset": {"type": "integer", "description": "Applied zero-based row offset. Owner: admin.listDeadLetters."}, "count": {"type": "integer", "description": "Rows on this page. Owner: admin.writeDeadLetterList."}, "truncated": {"type": "boolean", "description": "True when more rows matched than the limit. Owner: admin.listDeadLetters."}, "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: admin.writeDeadLetterList."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by admin.writeDeadLetterList."}, "items": {"type": "array", "description": "Dead-letter rows. Owner: admin.deadLetterItemsToSlice.", "items": ` + adminDeadLetterItemSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "504": {"description": "Dead-letter query exceeded its timeout_ms budget while the read ran (fixed message dead-letter query timed out). If the budget expires during reader setup instead, the status depends on the reader topology: a single PostgreSQL reader answers the retryable 503 reader verdict; with reader fleet members, a budget that expires while the reader waits for a member slot or between member attempts answers this 504, and one that expires inside a member attempt answers the retryable 503. Keep timeout_ms well above reader setup latency."},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/input-invalid-facts/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query durable input_invalid quarantine facts",
        "description": "Returns a bounded deterministic page of durable reducer_input_invalid_facts rows (issue #4630): facts the reducer quarantined during typed-payload decode because a required field was missing or null. Requires scope_id, generation_id, limit, and timeout_ms, supports optional domain and fact_kind filters, and returns truncated=true when more rows matched than the requested limit. Scoped tokens are restricted to their granted component scopes. A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. A reader-verdict 503 names capability operator.reducer_input_invalid_facts.list in its error envelope. Unknown body fields are rejected.",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["scope_id", "generation_id", "limit", "timeout_ms"],
                "properties": {
                  "scope_id": {"type": "string"},
                  "generation_id": {"type": "string"},
                  "domain": {"type": "string"},
                  "fact_kind": {"type": "string"},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500},
                  "offset": {"type": "integer", "minimum": 0, "default": 0},
                  "timeout_ms": {"type": "integer", "minimum": 1, "maximum": 30000}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Bounded input_invalid quarantine page with schema_version, limit, offset, count, truncated, next_offset, pagination, and items", "content": {"application/json": {"schema": {"type": "object", "description": "Bounded input_invalid quarantine page. Owner: admin.writeInputInvalidFactList.", "required": ["schema_version", "limit", "offset", "count", "truncated", "items", "pagination"], "properties": {"schema_version": {"type": "string", "description": "Page schema version. Owner: admin.inputInvalidFactListSchemaVersion."}, "limit": {"type": "integer", "description": "Requested page limit. Owner: admin.listInputInvalidFacts."}, "offset": {"type": "integer", "description": "Applied zero-based row offset. Owner: admin.listInputInvalidFacts."}, "count": {"type": "integer", "description": "Rows on this page. Owner: admin.writeInputInvalidFactList."}, "truncated": {"type": "boolean", "description": "True when more rows matched than the limit. Owner: admin.listInputInvalidFacts."}, "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: admin.writeInputInvalidFactList."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by admin.writeInputInvalidFactList."}, "items": {"type": "array", "description": "Quarantined fact rows. Owner: admin.nonNilInputInvalidFacts.", "items": ` + adminInputInvalidFactSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "504": {"description": "Input-invalid-facts query exceeded its timeout_ms budget while the read ran (fixed message input-invalid-facts query timed out). If the budget expires during reader setup instead, the status depends on the reader topology: a single PostgreSQL reader answers the retryable 503 reader verdict; with reader fleet members, a budget that expires while the reader waits for a member slot or between member attempts answers this 504, and one that expires inside a member attempt answers the retryable 503. Keep timeout_ms well above reader setup latency."},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/changed-since/poisoned-links/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query poisoned and retrying changed-since links",
        "description": "Returns a bounded deterministic page of durable changed_since_scope_cursor rows that are poisoned (the link hit its counting-failure limit, #7127 ruling 8.10) or retrying (a counted failure is pending on the scope's head activation). The changed-since link writer (go/internal/storage/postgres/freshness/links) is a runner over its own ledger, not a fact_work_items queue domain, so this state never appears in the dead-letter or reducer_input_invalid_facts surfaces (#7290). Requires limit and timeout_ms; supports optional status (poisoned|retrying), scope_id, and a forward keyset cursor (the last scope_id of a prior page). Returns truncated=true and next_cursor when more rows matched than the requested limit. Scoped tokens are restricted to their granted component scopes. A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. A reader-verdict 503 names capability operator.changed_since_poisoned_links.list in its error envelope. Unknown body fields are rejected.",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["limit", "timeout_ms"],
                "properties": {
                  "status": {"type": "string", "enum": ["poisoned", "retrying"]},
                  "scope_id": {"type": "string"},
                  "cursor": {"type": "string", "description": "The last scope_id of a prior page's items; returns rows with a greater scope_id."},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500},
                  "timeout_ms": {"type": "integer", "minimum": 1, "maximum": 30000}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Bounded changed-since poisoned/retrying link page with schema_version, limit, count, truncated, next_cursor, pagination, and items", "content": {"application/json": {"schema": {"type": "object", "description": "Bounded poisoned/retrying link page. Owner: admin.writeChangedSincePoisonedLinkList.", "required": ["schema_version", "limit", "count", "truncated", "items", "pagination"], "properties": {"schema_version": {"type": "string", "description": "Page schema version. Owner: admin.changedSincePoisonedLinkSchemaVersion."}, "limit": {"type": "integer", "description": "Requested page limit. Owner: admin.listChangedSincePoisonedLinks."}, "count": {"type": "integer", "description": "Rows on this page. Owner: admin.writeChangedSincePoisonedLinkList."}, "truncated": {"type": "boolean", "description": "True when more rows matched than the limit. Owner: admin.listChangedSincePoisonedLinks."}, "next_cursor": {"type": "string", "description": "Forward keyset cursor: the last scope_id of this page; present only on a truncated page. Owner: admin.writeChangedSincePoisonedLinkList."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical cursor pagination metadata emitted by admin.writeChangedSincePoisonedLinkList."}, "items": {"type": "array", "description": "Poisoned or retrying link rows. Owner: admin.nonNilChangedSincePoisonedLinks.", "items": ` + adminPoisonedLinkSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "504": {"description": "Changed-since poisoned-links query exceeded its timeout_ms budget while the read ran (fixed message changed-since poisoned-links query timed out). If the budget expires during reader setup instead, the status depends on the reader topology: a single PostgreSQL reader answers the retryable 503 reader verdict; with reader fleet members, a budget that expires while the reader waits for a member slot or between member attempts answers this 504, and one that expires inside a member attempt answers the retryable 503. Keep timeout_ms well above reader setup latency."},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/admin/replay-events/query": {
      "post": {
        "tags": ["admin"],
        "summary": "Query replay events",
        "description": "A 503 with Retry-After means a transient condition that is safe to retry: the read hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. The read runs with no route deadline, so it never answers 504. A reader-verdict 503 names capability operator.replay_events.list in its error envelope. Unknown body fields are rejected.",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "description": "Replay-event list filters; every filter is optional. Owner: admin.listReplayEvents.",
                "properties": {
                  "scope_id": {"type": "string", "description": "Return only events for this scope, per admin.listReplayEvents."},
                  "work_item_id": {"type": "string", "description": "Return only events for this work item, per admin.listReplayEvents."},
                  "failure_class": {"type": "string", "description": "Return only events in this failure class, per admin.listReplayEvents."},
                  "limit": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100, "description": "Maximum rows to return (1-500); defaults to 100 when absent, rejects negative or >500 with HTTP 400, per admin.listReplayEvents."},
                  "offset": {"type": "integer", "minimum": 0, "default": 0, "description": "Zero-based row offset for paging; rejects negative values with HTTP 400, per admin.listReplayEvents."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {"description": "Replay-event query results. Each event carries replay_attempt_baseline (the baseline the replay set on a projector row) and prior_admission_wait_attempts (the admission waits the row had spent before the replay reset them); both are null for reducer rows and for events written before migration 334 (#11182).", "content": {"application/json": {"schema": {"type": "object", "description": "Replay-event query results. Owner: admin.listReplayEvents.", "required": ["count", "limit", "offset", "truncated", "events", "pagination"], "properties": {"count": {"type": "integer", "description": "Events returned. Owner: admin.listReplayEvents."}, "limit": {"type": "integer", "description": "Applied page limit (1-500). Owner: admin.listReplayEvents."}, "offset": {"type": "integer", "description": "Applied zero-based row offset. Owner: admin.listReplayEvents."}, "truncated": {"type": "boolean", "description": "True when more replay events matched than limit. Owner: admin.listReplayEvents."}, "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: admin.listReplayEvents."}, "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by admin.listReplayEvents."}, "events": {"type": "array", "description": "Replay-event audit rows. Owner: admin.listReplayEvents.", "items": ` + adminReplayEventSchema + `}}}}}},
          "400": {"$ref": "#/components/responses/BadRequest"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
