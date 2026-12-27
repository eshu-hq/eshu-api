// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package code

// CodeGraph holds the OpenAPI path fragments for the hosted code-graph
// change-impact and architectural repository map endpoints:
// POST /api/v0/code/detect-changes and POST /api/v0/code/repo-map.
const CodeGraph = `    "/api/v0/code/detect-changes": {
      "post": {
        "tags": ["code"],
        "summary": "Detect code change blast radius over authoritative graph",
        "description": "Attributes caller-supplied changed_files paths and 1-based line ranges to enclosing graph symbols, computes bounded upstream production callers (1 <= max_depth <= 6), affected test symbols, cross-repository callers, affected services, and deterministic risk level using canonical wirecontract/codegraph types. Hosted mode has no local git worktree: changed_files drives attribution, and local-git-only inputs (commit_range, include_untracked, or base_ref/staged without changed_files) are rejected with 400 Bad Request. Enforces repository and tenant scope authorization fail-closed.",
        "operationId": "detectCodeChanges",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["repo_id"],
                "properties": {
                  "repo_id": {"type": "string", "description": "Repository selector (canonical ID, name, slug, or path)."},
                  "base_ref": {"type": "string", "description": "Optional base git ref echoed in the response when changed_files is supplied; rejected with 400 if changed_files is empty in hosted mode."},
                  "commit_range": {"type": "string", "description": "Local-git-only commit range identifier; rejected with 400 in hosted mode (supply changed_files instead)."},
                  "staged": {"type": "boolean", "default": false, "description": "Whether the diff represents staged changes (echoed when changed_files is supplied); rejected with 400 if changed_files is empty in hosted mode."},
                  "include_untracked": {"type": "boolean", "default": false, "description": "Local-git-only untracked file flag; rejected with 400 in hosted mode (supply changed_files instead)."},
                  "max_depth": {"type": "integer", "default": 3, "minimum": 1, "maximum": 6, "description": "Maximum upstream CALLS traversal depth."},
                  "max_callers_per_symbol": {"type": "integer", "default": 15, "minimum": 1, "maximum": 50, "description": "Maximum production callers returned per changed symbol."},
                  "limit": {"type": "integer", "default": 50, "minimum": 1, "maximum": 200, "description": "Maximum changed symbol impact entries returned per page."},
                  "offset": {"type": "integer", "default": 0, "minimum": 0, "maximum": 10000, "description": "Zero-based pagination offset."},
                  "fields": {"type": "array", "maxItems": 64, "items": {"type": "string", "minLength": 1}, "description": "Optional sparse fieldset projection."},
                  "changed_files": {
                    "type": "array",
                    "description": "Changed file paths, statuses, and 1-based inclusive line ranges.",
                    "items": {
                      "type": "object",
                      "additionalProperties": false,
                      "required": ["path", "status", "ranges"],
                      "properties": {
                        "path": {"type": "string", "minLength": 1},
                        "status": {"type": "string", "enum": ["added", "modified", "deleted", "renamed", "untracked"]},
                        "ranges": {
                          "type": "array",
                          "items": {
                            "type": "object",
                            "additionalProperties": false,
                            "required": ["start", "end"],
                            "properties": {
                              "start": {"type": "integer", "minimum": 1},
                              "end": {"type": "integer", "minimum": 1}
                            }
                          }
                        }
                      }
                    }
                  }
                }
              }
            }
          }
        },
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "501": {"description": "Unsupported in local_lightweight query profile"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "504": {"$ref": "#/components/responses/GatewayTimeout"},
          "200": {
            "description": "Canonical wirecontract/codegraph DetectChangesData payload (wrapped in ResponseEnvelope when envelope MIME is negotiated).",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "store": {"type": "string", "enum": ["neo4j"]},
                    "file_list_truth": {"type": "string", "enum": ["exact"]},
                    "base_ref": {"type": "string"},
                    "staged": {"type": "boolean"},
                    "risk": {"type": "string", "enum": ["low", "medium", "high"]},
                    "risk_reasons": {"type": "array", "items": {"type": "string"}},
                    "summary": {
                      "type": "object",
                      "properties": {
                        "changed_files_count": {"type": "integer", "minimum": 0},
                        "changed_symbols_count": {"type": "integer", "minimum": 0},
                        "direct_callers_count": {"type": "integer", "minimum": 0},
                        "total_callers_count": {"type": "integer", "minimum": 0},
                        "affected_tests_count": {"type": "integer", "minimum": 0},
                        "exported_touched": {"type": "integer", "minimum": 0},
                        "cross_module_callers": {"type": "integer", "minimum": 0}
                      }
                    },
                    "changed_files": {"type": "array", "items": {"type": "object"}},
                    "changed_symbols": {"type": "array", "items": {"type": "object"}},
                    "affected_tests": {"type": "array", "items": {"type": "object"}},
                    "affected_services": {"type": "array", "items": {"type": "string"}},
                    "cross_repo_callers": {"type": "array", "items": {"type": "object"}},
                    "count": {"type": "integer", "minimum": 0},
                    "total": {"type": "integer", "minimum": 0},
                    "limit": {"type": "integer", "minimum": 1},
                    "offset": {"type": "integer", "minimum": 0},
                    "truncated": {"type": "boolean"},
                    "next_offset": {"type": "integer", "nullable": true, "minimum": 1},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Optional OpenAPI pagination reference; wirecontract/codegraph DetectChangesData carries top-level count, total, limit, offset, truncated, and next_offset."}
                  }
                }
              }
            }
          }
        }
      }
    },
    "/api/v0/code/repo-map": {
      "post": {
        "tags": ["code"],
        "summary": "Build architectural repository map over authoritative graph",
        "description": "Ranks top hub symbols by incoming fan-in and groups symbols and import edges into cohesive module clusters while strictly enforcing the <= max_bytes (<= 6000 byte) marshaled ResponseEnvelope ceiling using canonical wirecontract/codegraph types.",
        "operationId": "getCodeRepoMap",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["repo_id"],
                "properties": {
                  "repo_id": {"type": "string", "description": "Repository selector (canonical ID, name, slug, or path)."},
                  "max_hubs": {"type": "integer", "default": 20, "minimum": 1, "maximum": 100, "description": "Maximum ranked hub symbols to include before byte-budget trimming."},
                  "max_clusters": {"type": "integer", "default": 15, "minimum": 1, "maximum": 100, "description": "Maximum cohesive module clusters to include before byte-budget trimming."},
                  "max_bytes": {"type": "integer", "default": 6000, "minimum": 512, "maximum": 6000, "description": "Hard upper bound on marshaled ResponseEnvelope byte size."},
                  "fields": {"type": "array", "maxItems": 64, "items": {"type": "string", "minLength": 1}, "description": "Optional sparse fieldset projection."}
                }
              }
            }
          }
        },
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "501": {"description": "Unsupported in local_lightweight query profile"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "504": {"$ref": "#/components/responses/GatewayTimeout"},
          "200": {
            "description": "Canonical wirecontract/codegraph RepoMapData payload bounded to <= max_bytes (<= 6000).",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "store": {"type": "string", "enum": ["neo4j"]},
                    "worktree_root": {"type": "string"},
                    "file_count": {"type": "integer", "minimum": 0},
                    "node_count": {"type": "integer", "minimum": 0},
                    "edge_count": {"type": "integer", "minimum": 0},
                    "languages": {"type": "array", "items": {"type": "string"}},
                    "hubs": {"type": "array", "items": {"type": "object"}},
                    "clusters": {"type": "array", "items": {"type": "object"}},
                    "byte_size": {"type": "integer", "minimum": 1, "maximum": 6000},
                    "estimated_tokens": {"type": "integer", "minimum": 0},
                    "token_estimate_method": {"type": "string", "enum": ["bytes_div_4"]}
                  }
                }
              }
            }
          }
        }
      }
    },`
