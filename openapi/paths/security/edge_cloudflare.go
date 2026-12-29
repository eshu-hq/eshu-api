// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

// securityEdgeCloudflareRoutes documents GET /api/v0/security/edge/cloudflare
// as served by internal/query/security (listCloudflareEdge). Parameter bounds
// mirror parseCloudflareEdgeParams and the response schema mirrors
// CloudflareEdgeResponse (eshu-hq/eshu-api#929).
const securityEdgeCloudflareRoutes = `
    "/api/v0/security/edge/cloudflare": {
      "get": {
        "tags": ["security"],
        "summary": "List Cloudflare edge posture: DNS record origin bypass, zones, WAF rulesets, and Access apps",
        "description": "Reads materialized Cloudflare CloudResource nodes (cloudflare_dns_record, cloudflare_zone, cloudflare_waf_ruleset, cloudflare_access_app) from the graph with scoped grant isolation. DNS records carry proxied state, origin bypass posture, and the count of downstream toxic hosts reachable through the matched origin. The summary aggregates across all filter-matching DNS records; each section pages independently through section_pagination. Never executes live Cloudflare API calls.",
        "operationId": "listSecurityEdgeCloudflare",
        "x-scoped-token-support": true,
        "parameters": [
          {"name": "account_id", "in": "query", "required": false, "schema": {"type": "string", "minLength": 1, "maxLength": 128}, "description": "Optional Cloudflare account ID filter."},
          {"name": "origin_bypass_state", "in": "query", "required": false, "schema": {"type": "string", "enum": ["bypass_risk", "protected", "unknown"]}, "description": "Optional DNS record origin bypass state filter."},
          {"name": "q", "in": "query", "required": false, "schema": {"type": "string", "minLength": 1, "maxLength": 128}, "description": "Optional case-insensitive substring search across DNS record name, resource_id, or UID."},
          {"name": "proxied", "in": "query", "required": false, "schema": {"type": "boolean"}, "description": "Optional DNS record proxied-state filter."},
          {"name": "origin_bypass_risk", "in": "query", "required": false, "schema": {"type": "boolean"}, "description": "Optional DNS record origin bypass risk filter."},
          {"name": "section", "in": "query", "required": false, "schema": {"type": "string", "enum": ["all", "dns_records", "zones", "waf_rulesets", "access_apps"]}, "description": "Restrict the response to one section. Omitted or all returns every section; naming an inventory section applies limit and offset to that section."},
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "default": 25, "minimum": 1, "maximum": 100}, "description": "Maximum DNS records returned per page (1-100, default 25). An explicit limit also bounds each inventory section, which otherwise defaults to 100."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0, "maximum": 100000}, "description": "Zero-based DNS record offset, or the named section's offset when section names an inventory section."},
          {"name": "zones_offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0, "maximum": 100000}, "description": "Zero-based zones offset when section is omitted or all."},
          {"name": "waf_rulesets_offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0, "maximum": 100000}, "description": "Zero-based WAF rulesets offset when section is omitted or all."},
          {"name": "access_apps_offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0, "maximum": 100000}, "description": "Zero-based Access apps offset when section is omitted or all."}
        ],
        "responses": {
          "200": {
            "description": "Cloudflare edge posture page",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "required": ["dns_records", "zones", "waf_rulesets", "access_apps", "summary", "count", "limit", "offset", "next_offset", "truncated", "pagination", "section_pagination", "filters"],
                  "properties": {
                    "dns_records": {
                      "type": "array",
                      "description": "Cloudflare DNS records ordered by origin bypass risk, proxied state, name, and UID.",
                      "items": {
                        "type": "object",
                        "description": "One Cloudflare DNS record with origin bypass posture.",
                        "required": ["uid", "proxied", "origin_bypass_risk", "downstream_toxic_host_count"],
                        "properties": {
                          "uid": {"type": "string", "description": "Canonical CloudResource UID."},
                          "resource_id": {"type": "string", "description": "Cloudflare DNS record ID."},
                          "name": {"type": "string", "description": "DNS record name."},
                          "account_id": {"type": "string", "description": "Cloudflare account ID."},
                          "state": {"type": "string", "description": "Resource state."},
                          "proxied": {"type": "boolean", "description": "True when Cloudflare proxies traffic for this record."},
                          "origin_bypass_state": {"type": "string", "description": "Origin bypass classification (bypass_risk, protected, or unknown)."},
                          "origin_bypass_risk": {"type": "boolean", "description": "True when the origin is reachable without the Cloudflare edge."},
                          "origin_bypass_reason": {"type": "string", "description": "Reason for the origin bypass classification."},
                          "matched_origin_uid": {"type": "string", "description": "CloudResource UID of the matched origin."},
                          "downstream_toxic_host_count": {"type": "integer", "description": "Distinct downstream hosts with toxic-combination findings exposed through the matched origin."}
                        }
                      }
                    },
                    "zones": {"type": "array", "description": "Cloudflare zones page.", "items": ` + cloudflareEdgeResourceRefSchema + `},
                    "waf_rulesets": {"type": "array", "description": "Cloudflare WAF rulesets page with bounded rule summaries.", "items": ` + cloudflareEdgeResourceRefSchema + `},
                    "access_apps": {"type": "array", "description": "Cloudflare Access applications page.", "items": ` + cloudflareEdgeResourceRefSchema + `},
                    "summary": {
                      "type": "object",
                      "description": "DNS record counts across all filter-matching records; inventory counts are the items returned on this page.",
                      "required": ["total_dns_records", "proxied_records", "origin_bypass_risks", "protected_records", "zones_count", "waf_rulesets_count", "access_apps_count", "downstream_toxic_hosts"],
                      "properties": {
                        "total_dns_records": {"type": "integer", "description": "Filter-matching DNS records."},
                        "proxied_records": {"type": "integer", "description": "Filter-matching proxied DNS records."},
                        "origin_bypass_risks": {"type": "integer", "description": "Filter-matching DNS records with origin bypass risk."},
                        "protected_records": {"type": "integer", "description": "Filter-matching DNS records classified protected."},
                        "zones_count": {"type": "integer", "description": "Zones returned on this page."},
                        "waf_rulesets_count": {"type": "integer", "description": "WAF rulesets returned on this page."},
                        "access_apps_count": {"type": "integer", "description": "Access apps returned on this page."},
                        "downstream_toxic_hosts": {"type": "integer", "description": "Distinct downstream toxic hosts across returned DNS records."}
                      }
                    },
                    "count": {"type": "integer", "description": "Number of items returned for the primary section on this page."},
                    "limit": {"type": "integer", "description": "Applied page size for the primary section."},
                    "offset": {"type": "integer", "description": "Applied offset for the primary section."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset for the primary section when more items exist; null when complete or past the maximum offset."},
                    "truncated": {"type": "boolean", "description": "True when any section has more items beyond this page or the response budget was reached."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata for the primary section."},
                    "section_pagination": {
                      "type": "object",
                      "description": "Independent pagination state keyed by section name (dns_records, zones, waf_rulesets, access_apps) for each section included in the response.",
                      "additionalProperties": {
                        "type": "object",
                        "description": "Pagination state for one section.",
                        "required": ["count", "limit", "offset", "next_offset", "truncated", "pagination"],
                        "properties": {
                          "count": {"type": "integer", "description": "Items returned for the section."},
                          "limit": {"type": "integer", "description": "Applied section page size."},
                          "offset": {"type": "integer", "description": "Applied section offset."},
                          "next_offset": {"type": ["integer", "null"], "description": "Next section offset, or null when complete."},
                          "truncated": {"type": "boolean", "description": "True when the section has more items beyond this page."},
                          "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata for the section."}
                        }
                      }
                    },
                    "filters": {
                      "type": "object",
                      "description": "Echoed validated query filters.",
                      "properties": {
                        "account_id": {"type": "string", "description": "Echoed account ID filter when supplied."},
                        "section": {"type": "string", "description": "Echoed section when supplied."},
                        "proxied": {"type": "boolean", "description": "Echoed proxied filter when supplied."},
                        "origin_bypass_risk": {"type": "boolean", "description": "Echoed origin bypass risk filter when supplied."},
                        "origin_bypass_state": {"type": "string", "description": "Echoed origin bypass state filter when supplied."},
                        "q": {"type": "string", "description": "Echoed search filter when supplied."}
                      }
                    },
                    "scoped": {"type": "boolean", "description": "True when the caller is bound to scoped token grants."}
                  }
                }
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "501": {"$ref": "#/components/responses/NotImplemented"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },`

// cloudflareEdgeResourceRefSchema mirrors CloudflareResourceRef: one
// Cloudflare zone, WAF ruleset, or Access app. WAF ruleset entries also
// carry zone, phase, and bounded rule detail.
const cloudflareEdgeResourceRefSchema = `{
                        "type": "object",
                        "description": "One Cloudflare zone, WAF ruleset, or Access application.",
                        "required": ["uid", "resource_type"],
                        "properties": {
                          "uid": {"type": "string", "description": "Canonical CloudResource UID."},
                          "resource_id": {"type": "string", "description": "Cloudflare resource ID."},
                          "resource_type": {"type": "string", "description": "CloudResource type (cloudflare_zone, cloudflare_waf_ruleset, or cloudflare_access_app)."},
                          "name": {"type": "string", "description": "Resource name."},
                          "account_id": {"type": "string", "description": "Cloudflare account ID."},
                          "state": {"type": "string", "description": "Resource state."},
                          "source_fact_id": {"type": "string", "description": "Active fact that materialized this node."},
                          "zone_id": {"type": "string", "description": "Parent zone ID of a zone-scoped WAF ruleset."},
                          "zone_name": {"type": "string", "description": "Parent zone name of a zone-scoped WAF ruleset."},
                          "zone_uid": {"type": "string", "description": "Parent zone CloudResource UID of a zone-scoped WAF ruleset."},
                          "phase": {"type": "string", "description": "WAF ruleset execution phase."},
                          "kind": {"type": "string", "description": "WAF ruleset kind."},
                          "rule_count": {"type": "integer", "description": "Total rules in the WAF ruleset; absent when the collector did not report it."},
                          "enabled_rule_count": {"type": "integer", "description": "Enabled rules in the WAF ruleset; absent when the collector did not report it."},
                          "action_counts": {"type": "object", "description": "WAF rule counts keyed by action.", "additionalProperties": {"type": "integer"}},
                          "managed_ruleset_refs": {"type": "array", "description": "Managed rulesets executed by this WAF ruleset.", "items": {"type": "string"}},
                          "rule_summaries": {
                            "type": "array",
                            "description": "Bounded per-rule metadata. Raw rule expressions are never served.",
                            "items": {
                              "type": "object",
                              "description": "One WAF rule summary.",
                              "required": ["rule_id", "action", "enabled"],
                              "properties": {
                                "rule_id": {"type": "string", "description": "Cloudflare rule ID."},
                                "ref": {"type": "string", "description": "Rule reference."},
                                "action": {"type": "string", "description": "Rule action."},
                                "enabled": {"type": "boolean", "description": "Whether the rule is enabled."},
                                "description": {"type": "string", "description": "Rule description."},
                                "category": {"type": "string", "description": "Rule category."},
                                "expression_fingerprint": {"type": "string", "description": "Opaque fingerprint of the rule expression."}
                              }
                            }
                          },
                          "rule_summaries_truncated": {"type": "boolean", "description": "True when more rules existed than the bounded projection returned."}
                        }
                      }`
