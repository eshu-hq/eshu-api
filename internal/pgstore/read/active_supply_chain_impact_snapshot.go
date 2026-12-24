// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgread

import (
	"fmt"
	"strings"
)

// protectedImpactStaticFactSQL places the derived-scope exclusion in each
// fact_records branch before its LIMIT. A changed query shape fails closed.
func (s FactStore) protectedImpactStaticFactSQL(statement string) (string, error) {
	if !s.impactStaticSnapshot {
		return statement, nil
	}
	const source = "WHERE fact."
	branches := strings.Count(statement, "FROM fact_records AS fact")
	if branches == 0 || strings.Count(statement, source) != branches {
		return "", fmt.Errorf("protected impact static fact query shape is unsupported")
	}
	return strings.ReplaceAll(statement, source,
		"WHERE fact.scope_id NOT LIKE 'image://derived/%'\n  AND fact."), nil
}
