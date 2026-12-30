// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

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
// Provenance: the shared schema constants come from admin_schemas.go
// in this package, a byte-for-byte copy of core
// go/internal/query/openapi/paths/status/admin_schemas.go (sha256
// 0352880ef6f949d7a2769d5e2b996114d150392da6fe6b3dc336ddcc550d622b);
// the reindex entry is copied from core admin.go (sha256
// 2b9935d0631766c479b05f4a4de936dec508631bcb0e0625a328e40eaf3f23cb) and
// the dead-letter, skip, and backfill entries from core
// admin_queries.go (sha256
// 85df5465a998b7053b42c778273a1f650f8d866746591a2e493817670bb7d0f7),
// all at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (the
// coreserve v0.9.22 sync). The reindex entry deliberately diverges
// from that pin for eshu-hq/eshu#13594: scope is required with no
// workspace default, matching decodeReindexRequest. The older claim
// of a TestSpec_D7FragmentMatchesPinnedCore byte-proof named a test
// that never existed in this repo; the served assembly is pinned by
// the spec_d7 tests and spec_snapshot.json instead.
const AdminD7 = `
    "/api/v0/admin/reindex": {
      "post": {
        "tags": ["admin"],
        "summary": "Request a fleet-wide or per-repository reindex",
        "description": "Records a reindex watermark, stamped by Postgres and never moved backward. Scope is required (an empty request does not default to a fleet reindex). With scope workspace it records the fleet watermark, returned as requested_at: on each sync cycle every git ingester shard forces a full re-parse (reconcile reason reindex_requested) of each repository it owns whose newest activated full generation was ingested before requested_at. With scope repository it resolves each repositories selector to exactly one git default-branch repository scope and records a watermark for each, returned per repository; the owning shard forces a full re-parse (reconcile reason repository_reindex_requested) and syncs requested repositories first. A repository-scoped request is all or nothing: any selector that matches no repository, matches several, or is not a git default-branch scope fails the request with 400 naming every such selector, and nothing is recorded. Both share the reconciliation sweep's per-cycle budget (ESHU_REPO_RECONCILE_MAX_PER_CYCLE) and its in-flight and retry-backoff throttle. A request is satisfied repository by repository as those full generations activate; it is never claimed and has no completion status. Webhook-only ingesters reach only the repositories they are triggered for, and filesystem source mode does not read either watermark. Send the request only after every git ingester runs the target binary: the watermark records when a full generation was ingested, not which parser produced it. Unknown body fields are rejected. A 503 with Retry-After means a transient condition that is safe to retry, and nothing was recorded: the repository catalog lookup hit a stale or timed-out PostgreSQL reader, or the request checkpoint step failed; a 503 without Retry-After means a configuration state: reindex requests, repository-scoped reindex requests, or the checkpoint source are not configured on this API instance. No 503 body carries backend error text. The lookup runs with no route deadline, so the route never answers 504. A reader-verdict 503 names capability operator.repository_catalog.lookup in its error envelope. An optional Idempotency-Key header dedupes the request and answers a same-key retry with the recorded watermarks and duplicate true, without recording again; a repository-scoped request resolves every selector before it claims the key, so the all-or-nothing 400 leaves the key unused. A keyed request on an instance with no admin store answers 503. Every request that runs writes a reindex_accepted or repository_reindex_accepted audit event after the upsert.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["scope"],
                "properties": {
                  "ingester": {"type": "string", "enum": ["repository"], "default": "repository", "description": "Only the git repository ingesters honor reindex requests."},
                  "scope": {"type": "string", "enum": ["workspace", "repository"], "description": "Required. workspace reindexes every repository the git ingesters own; repository reindexes only the repositories listed in repositories."},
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
        "description": "A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. At least one selector is required: work_item_ids, scope_id, or stage. An optional Idempotency-Key header dedupes the request; a duplicate answers the recorded count and work_item_ids without items. Every request that runs writes a dead_letter_accepted audit event after the update. Unknown body fields are rejected.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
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
        "description": "Dead-letters at most 100 pending, retrying, or failed work items for a repository or scope. Claimed, running, succeeded, superseded, and already dead-lettered items are left unchanged. The response count includes only rows transitioned by this call. The repository_id accepts a scope id or a source key; a selector matching more than one scope fails closed with 409, naming the matched scopes. A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. An optional Idempotency-Key header dedupes the request; a keyed skip resolves repository_id first, so an ambiguous selector answers 409 and leaves the key unused, and a duplicate answers the recorded count and work_item_ids without items. Every request that runs writes a skip_accepted audit event after the update. Unknown body fields are rejected.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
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
        "description": "A 503 with Retry-After means the request checkpoint step failed, a transient condition that is safe to retry; a 503 without Retry-After means a configuration state: the admin store or the checkpoint source is not configured on this API instance. No 503 body carries backend error text. At least one selector is required: scope_id or generation_id. An unknown scope_id or generation_id answers 404 with a backfill_refused_unknown_scope or backfill_refused_unknown_generation audit event. Without an Idempotency-Key header a repeated request records a second backfill request row; with one, the ledger claim and insert run atomically in one transaction so a 404 or insert failure rolls the claim back and leaves the key unused, while a same-key retry after success answers the first row with duplicate true and records nothing. Every request that runs writes a backfill_accepted audit event after the insert. Unknown body fields are rejected.",
        "parameters": [` + adminIdempotencyKeyParameter + `],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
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
          "404": {"$ref": "#/components/responses/NotFound"},
          "409": {"description": "Idempotency-Key conflict: the key was used for a different request, or the first request with it has not recorded its outcome.", "content": {"application/json": {"schema": {"$ref": "#/components/schemas/ErrorResponse"}}}},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
