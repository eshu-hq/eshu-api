// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package security holds the OpenAPI 3.0 path fragments for
// GET /api/v0/security/toxic-combinations (#12306/#12396),
// GET /api/v0/security/findings (#12405/#12406),
// GET /api/v0/security/findings/summary and
// GET /api/v0/security/cve/{cve_id}/correlation (#12417), and
// GET /api/v0/security/posture and
// GET /api/v0/security/remediation/top-actions (#12418), verbatim from
// go/internal/query/openapi/paths/security/ at 5bbb7e7a89bd, plus the Wave 3
// (#12458/#12514) compute posture, remediation progress, and Trusted Advisor
// fragments verbatim from 764a2ee1976d (exported via Wave3Routes), plus the
// Wave 2 security-group posture and per-resource remediation fragments
// verbatim from 527a1f832f68 (exported via Wave2PostureRoutes), plus the
// Wave 2 security triage fragments (findings, findings_summary,
// findings_coverage, and cloudtrail_activity) verbatim from 41a6b4128aeb
// (coverage and CloudTrail exported via Wave2TriageRoutes), plus the
// security-group rules fragment (sg_rules.go, GET
// /api/v0/cloud/security-groups/rules, eshu#13061) verbatim from
// 2d6bff996b37, exported as SGRulesRoutes by the dest-authored
// sg_rules_fold.go so toxic_combinations.go keeps its byte pin.
//
// The sibling security path consts are folded into Routes by a source-level
// `+` in toxic_combinations.go rather than joined again in openapi/spec.go;
// do not export or concatenate them separately.
//
// It MUST NOT import the parent openapi package (openapi/spec.go imports this
// leaf).
package security
