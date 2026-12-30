// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cli

// Score is the OpenAPI path fragment documenting the
// POST /api/v0/answer-quality/score route. openapi.Spec concatenates it
// into the published document; keep it in lockstep with the handler and
// docs/public/reference/http-api/cli-support-endpoints.md.
//
// The nested schemas are closed (additionalProperties: false) mirroring
// internal/answerquality Evidence, PromptResult, SurfaceResult,
// NarrationComparison, and NarrationBaseline plus the answernarration
// Input validator_input (including querycontract TruthEnvelope,
// TruthFreshness, FreshnessNextCheck, TruthOmission, and
// evidence.EvidenceCitationHandle), because the handler strict-decodes
// with DisallowUnknownFields and refuses unknown fields at any level
// with 400. Only packet.result, recommended_next_calls[], and
// truth.freshness.next_check.params stay free-form. Only "version" is
// required: the handler accepts an omitted "prompts", scores it as an
// empty run, and answers 200.
const Score = `
    "/api/v0/answer-quality/score": {
      "post": {
        "tags": ["cli"],
        "summary": "Score captured answer evidence",
        "description": "Scores redacted answer-quality evidence against the dogfood criteria with the same scorer the offline command runs. The evidence is supplied in full; the server reads no backend. Unknown fields at any level are refused with 400. Oversize bodies are refused with 413.",
        "operationId": "scoreAnswerQuality",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "additionalProperties": false,
                "required": ["version"],
                "properties": {
                  "version": {"type": "string", "enum": ["answer-quality-scorecard/v1"]},
                  "run_id": {"type": "string"},
                  "eshu_commit": {"type": "string"},
                  "prompts": {"type": "array", "items": {
                    "type": "object",
                    "additionalProperties": false,
                    "properties": {
                      "id": {"type": "string"},
                      "family": {"type": "string"},
                      "prompt": {"type": "string"},
                      "expected_truth_class": {"type": "string"},
                      "required_surfaces": {"type": "array", "items": {"type": "string"}},
                      "required_next_calls": {"type": "array", "items": {"type": "string"}},
                      "acceptable_limitations": {"type": "array", "items": {"type": "string"}},
                      "results": {"type": "array", "items": {
                        "type": "object",
                        "additionalProperties": false,
                        "properties": {
                          "surface": {"type": "string"},
                          "useful": {"type": "boolean"},
                          "supported": {"type": "boolean"},
                          "answer_summary": {"type": "string"},
                          "truth_class": {"type": "string"},
                          "freshness": {"type": "string"},
                          "partial": {"type": "boolean"},
                          "truncated": {"type": "boolean"},
                          "citation_handles": {"type": "array", "items": {"type": "string"}},
                          "limitations": {"type": "array", "items": {"type": "string"}},
                          "next_calls": {"type": "array", "items": {"type": "string"}},
                          "too_generic": {"type": "boolean"},
                          "stale_without_cause": {"type": "boolean"},
                          "over_confident": {"type": "boolean"},
                          "too_verbose": {"type": "boolean"},
                          "missing_follow_up": {"type": "boolean"},
                          "narration": {
                            "type": "object",
                            "additionalProperties": false,
                            "properties": {
                              "status": {"type": "string"},
                              "fallback_ref": {"type": "string"},
                              "fallback": {
                                "type": "object",
                                "additionalProperties": false,
                                "properties": {
                                  "supported": {"type": "boolean"},
                                  "truth_class": {"type": "string"},
                                  "freshness": {"type": "string"},
                                  "partial": {"type": "boolean"},
                                  "truncated": {"type": "boolean"},
                                  "citation_handles": {"type": "array", "items": {"type": "string"}},
                                  "limitations": {"type": "array", "items": {"type": "string"}},
                                  "next_calls": {"type": "array", "items": {"type": "string"}}
                                }
                              },
                              "validator_input": {
                                "type": "object",
                                "additionalProperties": false,
                                "properties": {
                                  "packet": {
                                    "type": "object",
                                    "additionalProperties": false,
                                    "properties": {
                                      "prompt_family": {"type": "string"},
                                      "question": {"type": "string"},
                                      "primary_tool": {"type": "string"},
                                      "primary_route": {"type": "string"},
                                      "truth_class": {"type": "string"},
                                      "summary": {"type": "string"},
                                      "supported": {"type": "boolean"},
                                      "partial": {"type": "boolean"},
                                      "result_ref": {"type": "string"},
                                      "result": {},
                                      "truth": {
                                        "type": "object",
                                        "additionalProperties": false,
                                        "properties": {
                                          "level": {"type": "string"},
                                          "capability": {"type": "string"},
                                          "profile": {"type": "string"},
                                          "basis": {"type": "string"},
                                          "backend": {"type": "string"},
                                          "freshness": {
                                            "type": "object",
                                            "additionalProperties": false,
                                            "properties": {
                                              "state": {"type": "string"},
                                              "observed_at": {"type": "string"},
                                              "detail": {"type": "string"},
                                              "cause": {"type": "string"},
                                              "next_check": {
                                                "type": "object",
                                                "additionalProperties": false,
                                                "properties": {
                                                  "tool": {"type": "string"},
                                                  "route": {"type": "string"},
                                                  "reason": {"type": "string"},
                                                  "params": {"type": "object", "additionalProperties": {"type": "string"}}
                                                }
                                              }
                                            }
                                          },
                                          "reason": {"type": "string"},
                                          "truncated": {"type": "boolean"},
                                          "omissions": {"type": "array", "items": {
                                            "type": "object",
                                            "additionalProperties": false,
                                            "properties": {
                                              "section": {"type": "string"},
                                              "detail": {"type": "string"},
                                              "total": {"type": "integer"}
                                            }
                                          }}
                                        }
                                      },
                                      "limitations": {"type": "array", "items": {"type": "string"}},
                                      "truncated": {"type": "boolean"},
                                      "missing_evidence": {"type": "array", "items": {
                                        "type": "object",
                                        "additionalProperties": false,
                                        "properties": {
                                          "kind": {"type": "string"},
                                          "repo_id": {"type": "string"},
                                          "relative_path": {"type": "string"},
                                          "entity_id": {"type": "string"},
                                          "evidence_family": {"type": "string"},
                                          "reason": {"type": "string"},
                                          "start_line": {"type": "integer"},
                                          "end_line": {"type": "integer"},
                                          "confidence": {"type": "number"}
                                        }
                                      }},
                                      "evidence_handles": {"type": "array", "items": {
                                        "type": "object",
                                        "additionalProperties": false,
                                        "properties": {
                                          "kind": {"type": "string"},
                                          "repo_id": {"type": "string"},
                                          "relative_path": {"type": "string"},
                                          "entity_id": {"type": "string"},
                                          "evidence_family": {"type": "string"},
                                          "reason": {"type": "string"},
                                          "start_line": {"type": "integer"},
                                          "end_line": {"type": "integer"},
                                          "confidence": {"type": "number"}
                                        }
                                      }},
                                      "citation_ref": {"type": "string"},
                                      "recommended_next_calls": {"type": "array", "items": {"type": "object"}},
                                      "unsupported_reasons": {"type": "array", "items": {"type": "string"}}
                                    }
                                  },
                                  "response": {
                                    "type": "object",
                                    "additionalProperties": false,
                                    "properties": {
                                      "truth_class": {"type": "string"},
                                      "supported": {"type": "boolean"},
                                      "partial": {"type": "boolean"},
                                      "sentences": {"type": "array", "items": {
                                        "type": "object",
                                        "additionalProperties": false,
                                        "properties": {
                                          "text": {"type": "string"},
                                          "kind": {"type": "string"},
                                          "provenance": {"type": "array", "items": {
                                            "type": "object",
                                            "additionalProperties": false,
                                            "properties": {
                                              "kind": {"type": "string"},
                                              "id": {"type": "string"}
                                            }
                                          }}
                                        }
                                      }}
                                    }
                                  },
                                  "citation_ids": {"type": "array", "items": {"type": "string"}},
                                  "max_sentences": {"type": "integer"},
                                  "max_sentence_bytes": {"type": "integer"},
                                  "max_refs_per_sentence": {"type": "integer"}
                                }
                              }
                            }
                          }
                        }
                      }}
                    }
                  }}
                }
              }
            }
          }
        },
        "responses": {
          "200": {
            "description": "Scorecard verdict envelope",
            "content": {
              "application/json": {"schema": {"type": "object"}}
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "413": {
            "description": "Request body exceeds the 1 MiB score cap (error envelope)"
          },
          "500": {"$ref": "#/components/responses/InternalError"}
        }
      }
    },
`
