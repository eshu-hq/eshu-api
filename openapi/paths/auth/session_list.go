// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

// SessionList documents the D8 session-list read (Refs
// eshu-hq/eshu#9669): the metadata-only caller-sessions GET (tier-C
// dispatch clone, not termination). Each payload line below is verbatim
// from the pinned core file go/internal/query/openapi/paths/auth/routes.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059,
// byte-identical there and at the D2 wave and D8 stale pins). Same subset treatment
// as the BrowserSessions fragment, gated by scripts/check-parity.sh.
const SessionList = `
    "/api/v0/auth/sessions": {
      "get": {
        "tags": ["auth"],
        "summary": "List the caller's own browser sessions",
        "description": "Returns metadata for the authenticated caller's own active browser sessions: issued/last-seen/expiry timestamps, tenant/workspace, and which row is the current session. Never returns the session hash or secret, and never returns other subjects' sessions.",
        "operationId": "listAuthSessions",
        "x-browser-session-only": true,
        "parameters": [
          {
            "name": "limit",
            "in": "query",
            "description": "Maximum number of sessions to return (default 20, max 100). Invalid or missing values use the default.",
            "schema": {"type": "integer", "minimum": 1, "maximum": 100, "default": 20}
          },
          {
            "name": "offset",
            "in": "query",
            "description": "Number of sessions to skip before the first result (default 0).",
            "schema": {"type": "integer", "minimum": 0, "default": 0}
          }
        ],
        "responses": {
          "200": {
            "description": "The caller's browser sessions.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Caller browser sessions page emitted by the session list handler.",
                  "properties": {
                    "sessions": {
                      "type": "array",
                      "description": "Active session metadata rows (sessionJSON); never carries a session hash or secret.",
                      "items": {
                        "type": "object",
                        "description": "One session row: timestamps, tenant/workspace, current marker, and revocation time.",
                        "properties": {
                          "issued_at": {"type": "string", "format": "date-time", "description": "When the session was issued, per the session list handler."},
                          "last_seen_at": {"type": "string", "format": "date-time", "description": "When the session was last seen, per the session list handler."},
                          "idle_expires_at": {"type": "string", "format": "date-time", "description": "Idle expiry of the session, per the session list handler."},
                          "absolute_expires_at": {"type": "string", "format": "date-time", "description": "Absolute expiry of the session, per the session list handler."},
                          "tenant_id": {"type": "string", "description": "Session tenant id, per the session list handler."},
                          "workspace_id": {"type": "string", "description": "Session workspace id, per the session list handler."},
                          "current": {"type": "boolean", "description": "True for the row of the calling session, per the session list handler."},
                          "revoked_at": {"type": "string", "format": "date-time", "description": "When the session was revoked, per the session list handler; absent when active."}
                        },
                        "required": ["issued_at", "last_seen_at", "idle_expires_at", "absolute_expires_at", "current"]
                      }
                    },
                    "prev": {
                      "type": "string",
                      "description": "Relative URL to the previous page of results. Present only when offset > 0."
                    },
                    "next": {
                      "type": "string",
                      "description": "Relative URL to the next page of results. Present only when more results exist."
                    },
                    "count": {"type": "integer", "description": "Sessions returned on this page."},
                    "limit": {"type": "integer", "description": "Applied page limit (1-100, default 20)."},
                    "offset": {"type": "integer", "description": "Applied zero-based offset."},
                    "truncated": {"type": "boolean", "description": "True when more sessions exist past offset+count."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by the session list handler via pagination.OffsetLowerBound."}
                  }
                }
              }
            }
          },
          "401": {"$ref": "#/components/responses/Unauthorized"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
