// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// AnswerNarration is the OpenAPI path fragment documenting the
// `/api/v0/status/answer-narration` route. openapi.Spec concatenates it into
// the published document; keep it in lockstep with the handlers and
// docs/public/reference/http-api.md.
//
// Satellite-side description note (#282): the pinned core fragment claimed
// this route has no configuration 503; this satellite overrides that single
// description line to document the ESHU_API_STATUS_COMPUTE local lane and its
// no-Retry-After configuration 503 (see check_row7_answer_narration_description_at
// in scripts/check-parity.sh). Every other payload line matches the pinned
// core fragment byte for byte.
const AnswerNarration = `
    "/api/v0/status/answer-narration": {
      "get": {
        "tags": ["status"],
        "summary": "Get answer narration status",
        "description": "Returns optional governed answer narration posture. The default is unavailable with deterministic answer packets still available as the canonical fallback; the response never includes prompts, provider responses, credentials, private paths, or source identifiers. When ESHU_API_STATUS_COMPUTE is enabled, shared-key callers are served in-process from the locally built NarrationPosture without touching PostgreSQL or Neo4j. A 503 with Retry-After means a transient condition that is safe to retry: on the forward path, the status snapshot read hit a stale or timed-out PostgreSQL reader, or on the flag-on local lane, the request outran its bounded budget; a 503 without Retry-After means a configuration state: the core origin or local status compute lane is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 names capability answer_narration.status in its error envelope.",
        "operationId": "getAnswerNarrationStatus",
        "x-scoped-token-support": true,
        "responses": {
          "403": {"$ref": "#/components/responses/Forbidden"},
          "200": {
            "description": "Answer narration status",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "state": {"type": "string", "enum": ["unavailable", "disabled", "available", "provider_unavailable"]},
                    "reason": {"type": "string"},
                    "provider_configured": {"type": "boolean"},
                    "provider_traffic_enabled": {"type": "boolean"},
                    "policy_allowed": {"type": "boolean"},
                    "budget_available": {"type": "boolean"},
                    "publish_safety_enabled": {"type": "boolean"},
                    "deterministic_fallback_available": {"type": "boolean"},
                    "canonical_truth_affected": {"type": "boolean"},
                    "retention_posture": {"type": "string", "enum": ["metadata_only"]},
                    "policy_hash": {"type": "string"},
                    "supported_states": {"type": "array", "items": {"type": "string"}},
                    "supported_reasons": {"type": "array", "items": {"type": "string"}},
                    "validator_reason_codes": {"type": "array", "items": {"type": "string"}},
                    "detail": {"type": "string"},
                    "updated_at": {"type": "string", "format": "date-time"}
                  }
                }
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
