// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package auth

// AuthProviders documents the pre-auth login-picker discovery route:
// the tenant's derived sign-in posture GET under
// /api/v0/auth/providers (D2 Leaf B Native-now wave). Core ships the
// whole auth surface in one file, so no whole-file byte-identical port
// can serve this route only; this subset keeps the line-verbatim
// property instead, gated by scripts/check-parity.sh.
//
// Provenance: each payload line below is verbatim from the pinned core
// file go/internal/query/openapi/paths/auth/routes.go at the
// coreserve v0.9.22 sync pin
// (see docs/internal/provenance.md). Keep it in lockstep with the handler and
// contracts/leafb-native-now.md.
const AuthProviders = `
    "/api/v0/auth/providers": {
      "get": {
        "tags": ["auth"],
        "summary": "Derive the tenant's pre-auth sign-in posture (issue #5165)",
        "description": "Public pre-auth endpoint scoped to a single tenant. Returns the tenant's derived AuthPosture: the configured OIDC/SAML providers available for interactive browser login, whether the local username/password form is offered, and whether self-service personal API tokens are offered — one discovery call for the console login picker instead of separate provider and sign-in-policy fetches. This is the single reusable posture derivation (query.DeriveAuthPosture) issue #5163 (F-2)'s MCP OAuth-discovery route also consumes to decide enablement. Provider entries expose only the opaque provider_config_id (required by the redirect endpoints), a login-button display label, and an icon hint. The label is the operator-chosen display_label when one is set (validated, at most 64 characters, no angle brackets or control characters) and otherwise a generic protocol label; the icon hint is the operator-chosen brand_preset (github, okta, oidc, or saml) when set and otherwise the protocol class. Neither ever carries an IdP hostname, issuer, domain, or organization name. No secrets or private IdP configuration are ever returned. When tenant_id is absent or empty the server uses its configured default tenant (ESHU_DEFAULT_TENANT_ID, default \"default\") — the endpoint never performs a global cross-tenant scan. An unknown or unconfigured tenant yields the safe zero-configuration default (empty providers array, local login offered, self-service tokens offered). When no providers are configured for the tenant an empty array is returned. The response carries Cache-Control: public, max-age=60 — an admin enabling or disabling a provider is reflected on the tenant's NEXT (uncached) load, no restart required.",
        "operationId": "listAuthProviders",
        "security": [],
        "parameters": [
          {
            "name": "tenant_id",
            "in": "query",
            "required": false,
            "schema": {"type": "string"},
            "description": "Tenant to derive the sign-in posture for. When absent or empty the server's default tenant (ESHU_DEFAULT_TENANT_ID, default \"default\") is used — no global cross-tenant scan is performed. An explicit tenant_id always scopes the response to that tenant."
          },
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "minimum": 1, "maximum": 500, "default": 100}, "description": "Maximum provider entries to return (1-500, default 100)."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "minimum": 0, "maximum": 10000, "default": 0}, "description": "Zero-based provider offset for paging (0-10000, default 0)."}
        ],
        "responses": {
          "200": {
            "description": "The tenant's derived sign-in posture. Empty providers array when no providers are configured for the (explicit or default) tenant.",
            "headers": {
              "Cache-Control": {
                "description": "Always set to 'public, max-age=60'.",
                "schema": {"type": "string"}
              }
            },
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["providers", "local_login_offered", "self_service_tokens_offered"],
                  "properties": {
                    "providers": {
                      "type": "array",
                      "description": "Derived provider entries for the tenant's login picker, per DeriveAuthPosture.",
                      "items": {
                        "type": "object",
                        "description": "One derived provider entry. Owner: DeriveAuthPosture.",
                        "required": ["provider_config_id", "display_label", "provider_kind", "icon_hint"],
                        "properties": {
                          "provider_config_id": {
                            "type": "string",
                            "description": "Opaque operator-assigned provider config identifier. Required by the OIDC and SAML redirect endpoints."
                          },
                          "display_label": {
                            "type": "string",
                            "description": "Label for the login button. The operator-chosen display_label when one is set and valid; otherwise a generic protocol-class label ('Single sign-on (OIDC)', 'Single sign-on (SAML)', or 'GitHub'). Never echoes a domain, org name, or IdP identifier."
                          },
                          "provider_kind": {
                            "type": "string",
                            "enum": ["oidc", "saml", "github"],
                            "description": "Protocol class: oidc, saml, or github. Used by the console to select the correct redirect helper. Unlike oidc/saml (a protocol class only), github additionally identifies the specific connector (issue #5166) since a GitHub provider IS github.com or a GitHub Enterprise Server instance by construction."
                          },
                          "icon_hint": {
                            "type": "string",
                            "enum": ["oidc", "saml", "github", "okta"],
                            "description": "Icon selector for the login button. The operator-chosen brand_preset (github, okta, oidc, or saml) when one is set and fits the provider kind; otherwise the protocol class derived from provider_kind. A closed set of icon keys — never an IdP hostname, issuer, or organization name."
                          }
                        }
                      }
                    },
                    "local_login_offered": {
                      "type": "boolean",
                      "description": "Whether the console should render the local username/password form. A UX hint only: false exactly when the tenant's sign-in policy has require_sso=true. The server's break-glass admin path (POST /api/v0/auth/local/login) always stays reachable regardless of this value."
                    },
                    "self_service_tokens_offered": {
                      "type": "boolean",
                      "description": "Whether an authenticated caller may self-issue a personal API token (issue #5164). Always true today — self-service token creation has no sign-in-policy gate."
                    },
                    "count": {"type": "integer", "description": "Provider entries returned on this page."},
                    "limit": {"type": "integer", "description": "Applied page limit (1-500, default 100)."},
                    "offset": {"type": "integer", "description": "Applied zero-based offset."},
                    "truncated": {"type": "boolean", "description": "True when more provider entries exist past offset+count."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by listAuthProviders via pagination.OffsetLowerBound (or pagination.OffsetExact for unpaged/default posture)."}
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
`
