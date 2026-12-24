// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"errors"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// AllowedStatement is the single Cypher statement the runner accepts: the
// pinned apilib constant, compared byte for byte. There is no parsing, no
// normalization, and no second spelling.
const AllowedStatement = apilibadmin.DeltaUnionGraphFilesCypher

// AllowedParamKey is the single parameter the allowlisted statement binds.
const AllowedParamKey = "repo_id"

var (
	// ErrStatementNotAllowed reports a statement other than AllowedStatement.
	ErrStatementNotAllowed = errors.New("graphread: statement is not the allowlisted delta-union statement")
	// ErrParamsNotAllowed reports parameters other than exactly one
	// AllowedParamKey with a non-empty string value. An empty id can only
	// mean the caller broke its port contract, so it fails loudly; a
	// whitespace-only id is data and is bound as given, as core does.
	ErrParamsNotAllowed = errors.New("graphread: parameters are not the allowlisted delta-union parameters")
)

// checkRequest enforces the exact-statement allowlist. It runs before any
// session is opened, so a refused request never reaches the driver.
func checkRequest(cypher string, params map[string]any) error {
	if cypher != AllowedStatement {
		return ErrStatementNotAllowed
	}
	if len(params) != 1 {
		return ErrParamsNotAllowed
	}
	value, ok := params[AllowedParamKey].(string)
	if !ok || value == "" {
		return ErrParamsNotAllowed
	}
	return nil
}
