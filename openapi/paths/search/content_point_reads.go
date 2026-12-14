// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package search

// ContentPointReads is the OpenAPI path fragment documenting the
// Wave-2 Content point-read routes: `/api/v0/content/files/read`,
// `/api/v0/content/files/lines`, and `/api/v0/content/entities/read`
// (Refs eshu-hq/eshu#9669, D13 tracker eshu-hq/eshu#10491). openapi.Spec
// concatenates it into the published document; keep it in lockstep with
// the handlers and contracts/content-point-reads-wave.md.
//
// The three entries are a line-verbatim subset of the pinned core file
// go/internal/query/openapi/paths/search/content.go at the
// coreserve v0.9.22 sync pin
// (see scripts/check-parity.sh): that file carries the lane entries
// mid-list with separator commas — not a paths-closing entry shaped
// like the Compare fragment — so the subset concatenates without
// re-shaping and no disclosed absence is recorded. The core file's
// search entries now terminate natively in the W4 search wave
// (contentSearchWave), so the mid-list subset keeps the
// line-verbatim property while both fragments port disjoint lane
// entries.
const ContentPointReads = `
    "/api/v0/content/files/read": {
      "post": {
        "tags": ["content"],
        "summary": "Read file content",
        "description": "Reads bounded file content from the content store. Large files are windowed at max_bytes (default 65,536 bytes, max 1,048,576 bytes) on UTF-8 rune boundaries; pass next_byte_offset as byte_offset while truncated is true.",
        "operationId": "readFile",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["repo_id", "relative_path"],
                "properties": {
                  "repo_id": {"type": "string"},
                  "relative_path": {"type": "string"},
                  "byte_offset": {"type": "integer", "minimum": 0, "default": 0, "description": "Zero-based byte offset for resuming a truncated file read."},
                  "max_bytes": {"type": "integer", "minimum": 1, "maximum": 1048576, "default": 65536, "description": "Maximum bytes to return per request (default 65536, max 1048576)."}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "File content",
            "content": {
              "application/json": {
                "schema": {
                  "allOf": [
                    {"$ref": "#/components/schemas/FileContent"},
                    {
                      "type": "object",
                      "properties": {
                        "total_bytes": {"type": "integer", "description": "Total file content byte length when windowed or truncated."},
                        "byte_offset": {"type": "integer", "description": "Byte offset of this window when windowed or truncated."},
                        "max_bytes": {"type": "integer", "description": "Applied max_bytes window ceiling when windowed or truncated."},
                        "truncated": {"type": "boolean", "description": "True when more bytes remain past this window."},
                        "next_byte_offset": {"type": "integer", "description": "Next byte_offset to request when truncated is true."},
                        "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Byte-window pagination metadata present when windowed or truncated."}
                      }
                    }
                  ]
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
    "/api/v0/content/files/lines": {
      "post": {
        "tags": ["content"],
        "summary": "Read file lines",
        "description": "Reads a bounded line range from a file (at most 500 lines per request). Requests spanning more than 500 lines or open-ended ranges are clamped with truncated=true and next_start_line when additional lines exist.",
        "operationId": "readFileLines",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["repo_id", "relative_path", "start_line", "end_line"],
                "properties": {
                  "repo_id": {"type": "string"},
                  "relative_path": {"type": "string"},
                  "start_line": {"type": "integer"},
                  "end_line": {"type": "integer"}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "File lines",
            "content": {
              "application/json": {
                "schema": {
                  "allOf": [
                    {"$ref": "#/components/schemas/FileContent"},
                    {
                      "type": "object",
                      "properties": {
                        "truncated": {"type": "boolean", "description": "True when the requested line span exceeded 500 lines and more lines remain."},
                        "next_start_line": {"type": "integer", "description": "1-based start_line to pass on the follow-up request when truncated is true."}
                      }
                    }
                  ]
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
    "/api/v0/content/entities/read": {
      "post": {
        "tags": ["content"],
        "summary": "Read entity content",
        "description": "Reads entity source code from the content store. Oversized source_cache values are capped at 65,536 bytes on a UTF-8 boundary with source_truncated=true.",
        "operationId": "readEntity",
        "x-scoped-token-support": true,
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["entity_id"],
                "properties": {
                  "entity_id": {"type": "string"}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "Entity content",
            "content": {
              "application/json": {
                "schema": {"$ref": "#/components/schemas/EntityContent"}
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
`
