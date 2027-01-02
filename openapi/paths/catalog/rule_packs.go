// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

// RulePacks is the OpenAPI path fragment documenting:
//   - GET  /api/v0/rule-packs
//   - GET  /api/v0/rule-packs/{name}
//   - POST /api/v0/rule-packs/diff
//
// openapi.Spec concatenates it into the published document; keep it in
// lockstep with internal/query/rulepack/handler.go and diff_handler.go.
const RulePacks = `
    "/api/v0/rule-packs": {
      "get": {
        "tags": ["status"],
        "summary": "List registered correlation rule packs",
        "description": "Lists registered correlation-pack/v1 rule packs from Postgres rule_pack_registry with optional source, domain, and status filters and deterministic offset pagination. Returns 503 when no Postgres reader is configured.",
        "operationId": "listRulePacks",
        "x-scoped-token-support": true,
        "parameters": [
          {
            "name": "source",
            "in": "query",
            "schema": {"type": "string", "enum": ["embedded", "bundled", "external"]},
            "description": "Optional pack source filter (embedded/bundled or external)."
          },
          {
            "name": "domain",
            "in": "query",
            "schema": {"type": "string"},
            "description": "Optional reducer domain filter."
          },
          {
            "name": "status",
            "in": "query",
            "schema": {"type": "string", "enum": ["active", "retired", "decommissioned"]},
            "description": "Optional lifecycle status filter."
          },
          {
            "name": "limit",
            "in": "query",
            "schema": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100},
            "description": "Maximum number of rule packs to return per page (1-500)."
          },
          {
            "name": "offset",
            "in": "query",
            "schema": {"type": "integer", "minimum": 0, "default": 0},
            "description": "Zero-based offset for deterministic paging."
          }
        ],
        "responses": {
          "200": {
            "description": "Registered rule packs page",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["rule_packs", "count", "total_count", "limit", "offset", "truncated", "pagination"],
                  "properties": {
                    "rule_packs": {
                      "type": "array",
                      "description": "Registered rule-pack rows emitted by rulepack.Handler.list.",
                      "items": {
                        "type": "object",
                        "description": "One rule-pack registry summary row. Owner: rulepack.RulePackSummary.",
                        "required": ["name", "domain", "source", "version", "pack_digest", "evidence_source", "worker_lane", "status"],
                        "properties": {
                          "name": {"type": "string"},
                          "domain": {"type": "string"},
                          "source": {"type": "string"},
                          "version": {"type": "string"},
                          "pack_digest": {"type": "string"},
                          "evidence_source": {"type": "string"},
                          "worker_lane": {"type": "string"},
                          "provenance_prefix": {"type": "string"},
                          "granted_outputs": {"type": "object", "additionalProperties": true},
                          "status": {"type": "string"},
                          "description": {"type": "string"},
                          "registered_at": {"type": ["string", "null"], "format": "date-time"},
                          "updated_at": {"type": ["string", "null"], "format": "date-time"},
                          "retired_at": {"type": ["string", "null"], "format": "date-time"}
                        }
                      }
                    },
                    "count": {"type": "integer"},
                    "total_count": {"type": "integer"},
                    "limit": {"type": "integer"},
                    "offset": {"type": "integer"},
                    "truncated": {"type": "boolean"},
                    "next_offset": {"type": ["integer", "null"]},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata"}
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "501": {"$ref": "#/components/responses/NotImplemented"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
    "/api/v0/rule-packs/{name}": {
      "get": {
        "tags": ["status"],
        "summary": "Describe one registered correlation rule pack",
        "description": "Returns one correlation-pack/v1 rule pack by name from Postgres rule_pack_registry alongside admission_decisions counts for its reducer domain. Returns 404 for unknown pack names and 503 when no Postgres reader is configured.",
        "operationId": "describeRulePack",
        "x-scoped-token-support": true,
        "parameters": [
          {
            "name": "name",
            "in": "path",
            "required": true,
            "schema": {"type": "string"},
            "description": "Registered rule pack name."
          }
        ],
        "responses": {
          "200": {
            "description": "Rule pack detail",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["name", "domain", "source", "version", "pack_digest", "evidence_source", "worker_lane", "status", "decision_counts", "inputs", "rules"],
                  "properties": {
                    "name": {"type": "string"},
                    "domain": {"type": "string"},
                    "source": {"type": "string"},
                    "version": {"type": "string"},
                    "pack_digest": {"type": "string"},
                    "evidence_source": {"type": "string"},
                    "worker_lane": {"type": "string"},
                    "provenance_prefix": {"type": "string"},
                    "granted_outputs": {"type": "object", "additionalProperties": true},
                    "status": {"type": "string"},
                    "description": {"type": "string"},
                    "created_at": {"type": ["string", "null"], "format": "date-time"},
                    "registered_at": {"type": ["string", "null"], "format": "date-time"},
                    "updated_at": {"type": ["string", "null"], "format": "date-time"},
                    "retired_at": {"type": ["string", "null"], "format": "date-time"},
                    "readiness_phase": {"type": "string"},
                    "rule_count": {"type": "integer"},
                    "grants": {"type": "object", "additionalProperties": true},
                    "inputs": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded pack input declarations capped at DetailMaxListItems (500)."},
                    "rules": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded pack rule declarations capped at DetailMaxListItems (500)."},
                    "decision_counts": {"type": "object", "additionalProperties": {"type": "integer"}, "description": "Counts of admission_decisions rows grouped by state for the pack domain."}
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "501": {"$ref": "#/components/responses/NotImplemented"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
    "/api/v0/rule-packs/diff": {
      "post": {
        "tags": ["status"],
        "summary": "Run a read-only shadow-plan diff for a candidate rule pack",
        "description": "Validates candidate (and optional baseline) correlation-pack/v1 YAML, reads active input facts inside a single READ ONLY ISOLATION LEVEL REPEATABLE READ Postgres snapshot constrained by the caller's repository access filter, evaluates both packs via eshu-sdk/rulepack/evaluator, and returns bounded added/removed/changed intent and decision diffs. Performs zero Postgres writes and zero Neo4j writes. Returns 503 when unconfigured.",
        "operationId": "diffRulePack",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["pack_yaml"],
                "properties": {
                  "pack_yaml": {"type": "string", "description": "Candidate correlation-pack/v1 YAML document (max 256 KiB)."},
                  "pack_name": {"type": "string", "description": "Optional expected pack metadata.name cross-checked against pack_yaml."},
                  "pack_digest": {"type": "string", "description": "Optional expected canonical SHA-256 digest cross-checked against pack_yaml."},
                  "baseline_yaml": {"type": "string", "description": "Optional baseline correlation-pack/v1 YAML document to diff against (max 256 KiB)."},
                  "scope_id": {"type": "string", "description": "Optional single ingestion scope_id to evaluate against."},
                  "max_facts": {"type": "integer", "minimum": 1, "maximum": 50000, "default": 10000, "description": "Maximum input facts loaded from the read-only snapshot."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "Read-only shadow-plan rule-pack diff report",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["mode", "read_only", "facts", "facts_truncated", "fact_limit", "candidate", "baseline_source", "summary", "intents", "decisions"],
                  "properties": {
                    "mode": {"type": "string", "enum": ["remote"]},
                    "read_only": {"type": "boolean"},
                    "facts": {"type": "integer"},
                    "facts_truncated": {"type": "boolean"},
                    "fact_limit": {"type": "integer"},
                    "scope_id": {"type": "string"},
                    "candidate": {
                      "type": "object",
                      "required": ["name", "version", "digest", "decisions", "intents"],
                      "properties": {
                        "name": {"type": "string"},
                        "version": {"type": "string"},
                        "digest": {"type": "string"},
                        "decisions": {"type": "integer"},
                        "intents": {"type": "integer"}
                      }
                    },
                    "baseline": {
                      "type": "object",
                      "properties": {
                        "name": {"type": "string"},
                        "version": {"type": "string"},
                        "digest": {"type": "string"},
                        "decisions": {"type": "integer"},
                        "intents": {"type": "integer"}
                      }
                    },
                    "baseline_source": {"type": "string", "enum": ["request_yaml", "none"]},
                    "active_registry_pack": {
                      "type": "object",
                      "properties": {
                        "name": {"type": "string"},
                        "domain": {"type": "string"},
                        "source": {"type": "string"},
                        "version": {"type": "string"},
                        "pack_digest": {"type": "string"},
                        "evidence_source": {"type": "string"},
                        "worker_lane": {"type": "string"},
                        "provenance_prefix": {"type": "string"},
                        "granted_outputs": {"type": "object", "additionalProperties": true},
                        "status": {"type": "string"},
                        "updated_at": {"type": ["string", "null"], "format": "date-time"}
                      }
                    },
                    "summary": {
                      "type": "object",
                      "required": ["added_intents", "removed_intents", "changed_intents", "unchanged_intents", "added_decisions", "removed_decisions", "changed_decisions", "unchanged_decisions"],
                      "properties": {
                        "added_intents": {"type": "integer"},
                        "removed_intents": {"type": "integer"},
                        "changed_intents": {"type": "integer"},
                        "unchanged_intents": {"type": "integer"},
                        "added_decisions": {"type": "integer"},
                        "removed_decisions": {"type": "integer"},
                        "changed_decisions": {"type": "integer"},
                        "unchanged_decisions": {"type": "integer"}
                      }
                    },
                    "intents": {
                      "type": "object",
                      "required": ["added", "removed", "changed", "truncated"],
                      "properties": {
                        "added": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded added intents capped at DiffMaxOutputItems (500)."},
                        "removed": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded removed intents capped at DiffMaxOutputItems (500)."},
                        "changed": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded changed intents capped at DiffMaxOutputItems (500)."},
                        "truncated": {"type": "boolean"}
                      }
                    },
                    "decisions": {
                      "type": "object",
                      "required": ["added", "removed", "changed", "truncated"],
                      "properties": {
                        "added": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded added decisions capped at DiffMaxOutputItems (500)."},
                        "removed": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded removed decisions capped at DiffMaxOutputItems (500)."},
                        "changed": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Bounded changed decisions capped at DiffMaxOutputItems (500)."},
                        "truncated": {"type": "boolean"}
                      }
                    }
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "422": {
            "description": "Pack evaluation exceeded pack input or intent limits",
            "content": {
              "application/json": {
                "schema": {"$ref": "#/components/schemas/ErrorResponse"}
              }
            }
          },
          "501": {"$ref": "#/components/responses/NotImplemented"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
`
