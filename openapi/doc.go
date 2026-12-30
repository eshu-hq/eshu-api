// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package openapi assembles the dest-served OpenAPI 3.0 document from the
// ported family path fragments under openapi/paths/ and the minimal
// shared components block. The document covers the full CUTOVER route
// surface (every CUTOVER row resolves; the D13 row-7 full-surface lane
// closed the disclosed-absence set to zero). The concatenation order is
// the compatibility surface the destination owns.
//
// Operations whose query parameters are jointly constrained in a way
// OpenAPI 3.0 cannot express carry x-query-parameter-constraints: a
// list of objects each holding a kind and its operands. Kind any_of
// requires at least one of parameters, exactly_one_of requires
// exactly one of parameters, all_or_none requires every parameter in
// parameters or none of them, and requires states that parameter may
// appear only when at least one of requires_any_of also appears. The
// contract test in api/openapi_request_contract_test.go pins each
// declaration against the mounted handler's 400 behavior.
package openapi
