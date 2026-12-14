// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

// AuthProfile documents the D8 profile read (Refs eshu-hq/eshu#9669):
// the caller-identity profile GET (tier-C dispatch clone, not
// termination). Each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/auth/routes.go
// at commit 40e6120c7afbf76ba10e0c8c2e46d8c106f8a2eb (sha256
// cd2ec7bd93d807a9b1f7b431af1a60f2afe7d76cbf31d53fccc4e2b94aaa5059,
// byte-identical there and at the D2 wave and D8 stale pins). Same subset treatment
// as the BrowserSessions fragment, gated by scripts/check-parity.sh.
const AuthProfile = `
    "/api/v0/auth/profile": {
      "get": {
        "tags": ["auth"],
        "summary": "Read the caller's identity profile",
        "description": "Returns the authenticated caller's own profile: identity provider config id (absent for local identity), active tenant/workspace, role ids, permitted permission features, MFA status, and memberships. Cookie- or bearer-authenticated; never returns secrets, credential handles, or other subjects' data.",
        "operationId": "getAuthProfile",
        "x-scoped-token-support": true,
        "responses": {
          "200": {
            "description": "Caller profile.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Caller identity profile aggregated by handleProfile; never exposes session hashes, token hashes, or credential handles.",
                  "properties": {
                    "external_provider_config_id": {"type": "string", "description": "Identity provider config id from the caller's auth context, per handleProfile; absent for local identity."},
                    "active_tenant_id": {"type": "string", "description": "Active tenant id from the caller's auth context, per handleProfile."},
                    "active_workspace_id": {"type": "string", "description": "Active workspace id from the caller's auth context, per handleProfile."},
                    "role_ids": {"type": "array", "description": "Role ids from the caller's auth context, per handleProfile.", "items": {"type": "string"}},
                    "allowed_permission_features": {"type": "array", "description": "Permitted permission features from the caller's auth context, per handleProfile.", "items": {"type": "string"}},
                    "permission_catalog_enforced": {"type": "boolean", "description": "Whether the permission catalog is enforced for the caller, per handleProfile."},
                    "mfa": {
                      "type": "object",
                      "description": "Safe MFA status fields looked up by handleProfile; never a credential handle or hash.",
                      "properties": {
                        "has_active_mfa": {"type": "boolean", "description": "Whether the caller has an active MFA factor, per handleProfile."},
                        "factor_kind": {"type": "string", "description": "Active MFA factor kind, per handleProfile; empty when none."}
                      },
                      "required": ["has_active_mfa"]
                    },
                    "memberships": {
                      "type": "array",
                      "description": "Active tenant/workspace membership only; no full per-subject membership query exists, per handleProfile.",
                      "items": {
                        "type": "object",
                        "description": "The caller's active tenant/workspace membership.",
                        "properties": {
                          "tenant_id": {"type": "string", "description": "Active tenant id, per handleProfile."},
                          "workspace_id": {"type": "string", "description": "Active workspace id, per handleProfile."}
                        },
                        "required": ["tenant_id", "workspace_id"]
                      }
                    }
                  },
                  "required": ["permission_catalog_enforced", "mfa", "memberships"]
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
