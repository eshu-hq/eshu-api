// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

// AdminInvitations documents the tenant-scoped admin invitations
// list GET plus the D8 LocalIdentity create POST sharing its path key
// (Refs eshu-hq/eshu#9669). D8 merges the POST here: the served
// document carries both landed methods for the key, and the key stays
// unique to this fragment. The entries reference only the shared
// responses (BadRequest, Forbidden, InternalError, ServiceUnavailable)
// plus the LocalIdentityInvitationRequest schema the D8 lane ports, so
// no other schema moves with them.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/auth/routes.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059,
// byte-identical there and at the D2 wave and D8 stale pins). Core ships both entries
// in one path entry, so no whole-file byte-identical port can serve
// this lane only; this subset keeps the line-verbatim property
// instead, gated by scripts/check-parity.sh.
const AdminInvitations = `
    "/api/v0/auth/local/invitations": {
      "post": {
        "tags": ["auth"],
        "summary": "Create a local identity invitation",
        "description": "Creates a hash-only invitation for assignment-required signup. This route requires all-scopes admin authentication; broad open self-signup is intentionally not supported.",
        "operationId": "createLocalIdentityInvitation",
        "requestBody": {
          "required": true,
          "content": {"application/json": {"schema": {"$ref": "#/components/schemas/LocalIdentityInvitationRequest"}}}
        },
        "responses": {
          "201": {
            "description": "Invitation created. The invite_code is returned once and only the hash is persisted.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Created invitation. Owner: local.handleCreateInvitation.",
                  "required": ["invite_id", "invite_code", "expires_at"],
                  "properties": {
                    "invite_id": {"type": "string", "description": "Invitation id. Owner: local.handleCreateInvitation via record.InviteID."},
                    "invite_code": {"type": "string", "description": "Plaintext invite code, returned once only. Owner: local.handleCreateInvitation."},
                    "expires_at": {"type": "string", "format": "date-time", "description": "When the invitation expires. Owner: local.handleCreateInvitation via record.ExpiresAt."}
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      },
      "get": {
        "tags": ["auth"],
        "summary": "List the tenant's invitations",
        "description": "All-scopes admin route that lists invitations within the caller's own tenant/workspace: invite id, role id, status, and lifecycle timestamps. Never returns the invite code, invitee handle, or inviter identity (all stored only as hashes).",
        "operationId": "listAdminInvitations",
        "x-scoped-token-support": true,
        "parameters": [
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100}},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "minimum": 0, "default": 0}}
        ],
        "responses": {
          "200": {
            "description": "The tenant's invitations.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Tenant invitations page emitted by handleListInvitations.",
                  "properties": {
                    "invitations": {
                      "type": "array",
                      "description": "Invitation rows projected by handleListInvitations; never carries the invite code or identity hashes.",
                      "items": {
                        "type": "object",
                        "description": "One invitation row: id, role, status, and lifecycle timestamps.",
                        "properties": {
                          "invite_id": {"type": "string", "description": "Invitation id projected by handleListInvitations."},
                          "role_id": {"type": "string", "description": "Invited role id projected by handleListInvitations."},
                          "status": {"type": "string", "description": "Invitation status projected by handleListInvitations."},
                          "expires_at": {"type": "string", "format": "date-time", "description": "When the invitation expires, per handleListInvitations."},
                          "accepted_at": {"type": "string", "format": "date-time", "description": "When the invitation was accepted, per handleListInvitations; absent when never accepted."},
                          "revoked_at": {"type": "string", "format": "date-time", "description": "When the invitation was revoked, per handleListInvitations; absent when never revoked."},
                          "created_at": {"type": "string", "format": "date-time", "description": "When the invitation was created, per handleListInvitations."},
                          "updated_at": {"type": "string", "format": "date-time", "description": "When the invitation was updated, per handleListInvitations."},
                          "tenant_id": {"type": "string", "description": "Tenant id projected by handleListInvitations."},
                          "workspace_id": {"type": "string", "description": "Workspace id projected by handleListInvitations."}
                        },
                        "required": ["invite_id", "role_id", "status", "expires_at", "created_at", "updated_at", "tenant_id", "workspace_id"]
                      }
                    },
                    "count": {"type": "integer", "description": "Invitations returned on this page."},
                    "limit": {"type": "integer", "description": "Applied page limit (1-500, default 100)."},
                    "offset": {"type": "integer", "description": "Applied zero-based offset."},
                    "truncated": {"type": "boolean", "description": "True when more invitations exist past offset+count, per handleListInvitations."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by handleListInvitations."}
                  },
                  "required": ["invitations", "count", "limit", "offset", "truncated", "pagination"]
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
