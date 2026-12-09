// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package security holds the OpenAPI 3.0 path fragments for
// GET /api/v0/security/toxic-combinations (#12306/#12396) and
// GET /api/v0/security/findings (#12405/#12406), verbatim from
// go/internal/query/openapi/paths/security/{toxic_combinations,findings}.go at
// 9759df51a618.
//
// securityFindingsRoutes is folded into Routes by a source-level `+` in
// toxic_combinations.go rather than joined again in openapi/spec.go; do not
// export or concatenate it separately.
//
// It MUST NOT import the parent openapi package (openapi/spec.go imports this
// leaf).
package security
