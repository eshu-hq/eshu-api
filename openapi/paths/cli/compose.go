// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cli

// Compose is the OpenAPI path fragment documenting the
// POST /api/v0/service/report/compose route. openapi.Spec concatenates it
// into the published document; keep it in lockstep with the handler and
// docs/public/reference/http-api/cli-support-endpoints.md.
const Compose = `
    "/api/v0/service/report/compose": {
      "post": {
        "tags": ["cli"],
        "summary": "Compose a service intelligence report from captured inputs",
        "description": "Composes a service intelligence report from a captured service-story dossier, its truth envelope, and an optional captured supply-chain inventory with the same composer the offline command runs. The dossier is the GET /services/{name}/story data payload; a live story response pasted whole (the {data, truth} envelope) or a GET workload/service context payload (top-level id/name/kind/repo_id) is also accepted and unwrapped. All inputs are supplied; the server reads no backend. Oversize bodies are refused with 413.",
        "operationId": "composeServiceReport",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "required": ["dossier"],
                "properties": {
                  "dossier": {
                    "type": "object",
                    "additionalProperties": true,
                    "description": "Service-story dossier payload as returned in the data of GET /services/{name}/story. The composer reads service_identity (service_id, service_name, kind, repo_id, repo_name, limitations), entrypoints, network_paths, api_surface (endpoint_count or endpoints), deployment_lanes, instances, result_limits.truncated, and (when the request omits truth) answer_packet.truth (strictly decoded; malformed values fail closed with 400 invalid_argument); other dossier fields are ignored. A whole live {data, truth} story envelope is unwrapped to its data (and its truth used when the request omits truth), and a workload/service context payload with top-level id, name, kind, repo_id, and repo_name is read as the identity.",
                    "properties": {
                      "service_identity": {
                        "type": "object",
                        "additionalProperties": true,
                        "description": "Resolved service identity from the story dossier; service_id keys the evidence handle behind every story-sourced section.",
                        "properties": {
                          "service_id": {"type": "string", "description": "Canonical workload/service id (story data service_identity.service_id, the workload node id)."},
                          "service_name": {"type": "string", "description": "Canonical service name the report is about."},
                          "kind": {"type": "string", "description": "Workload kind of the service, when the dossier carries one."},
                          "repo_id": {"type": "string", "description": "Repository id defining the service."},
                          "repo_name": {"type": "string", "description": "Repository name defining the service."},
                          "limitations": {"type": "array", "items": {"type": "string"}, "description": "Identity-level limitations copied onto the identity section unchanged."}
                        }
                      },
                      "service_name": {"type": "string", "description": "Canonical service name on the story payload, read when service_identity is absent."},
                      "entrypoints": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Observed entrypoint rows; only the count feeds the code-to-runtime section."},
                      "network_paths": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Evidence-backed network path rows; only the count feeds the code-to-runtime section."},
                      "api_surface": {"type": "object", "additionalProperties": true, "description": "Story API surface block; endpoint_count (or the endpoints row count) feeds the code-to-runtime section."},
                      "deployment_lanes": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Deployment lane rows; only the count feeds the deployment section."},
                      "instances": {"type": "array", "items": {"type": "object", "additionalProperties": true}, "description": "Workload instance rows from a context payload; only the count feeds the deployment section when deployment_lanes is absent."},
                      "result_limits": {"type": "object", "additionalProperties": true, "description": "Story result-limit block; its truncated flag marks every story-sourced section truncated."},
                      "answer_packet": {"type": "object", "additionalProperties": true, "description": "Default live /story answer packet; when top-level truth is omitted, answer_packet.truth is strictly decoded as the story truth envelope (malformed values fail closed with 400 invalid_argument)."}
                    }
                  },
                  "truth": {"type": "object", "description": "Truth envelope of the captured story response, carried verbatim onto each story-sourced section. When omitted, the truth inside a pasted {data, truth} dossier envelope or a default live /story answer_packet.truth is used; with neither, every section composes unsupported instead of fabricating confidence."},
                  "supply_chain": {"type": "object"},
                  "supply_chain_truth": {"type": "object"}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "Composed service intelligence report envelope",
            "content": {
              "application/json": {"schema": {"type": "object"}}
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "413": {
            "description": "Request body exceeds the 8 MiB compose cap (error envelope)"
          },
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
`
