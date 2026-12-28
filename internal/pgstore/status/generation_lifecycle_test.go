// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgstatus

import (
	"strings"
	"testing"
)

// TestListGenerationLifecycleSQLMapsCompletedToStoredCompletedStates proves
// #13451: scope_generations stores completed runs as 'active' (current) or
// 'superseded' (historical), so filtering by status='completed' must match
// generation.status IN ('active', 'superseded') in addition to literal
// 'completed' without renumbering the $1..$11 grant/pagination parameters.
func TestListGenerationLifecycleSQLMapsCompletedToStoredCompletedStates(t *testing.T) {
	t.Parallel()

	for name, sqlText := range map[string]string{
		"base":   listGenerationLifecycleQuery,
		"offset": listGenerationLifecycleOffsetQuery,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(sqlText, "$6 = 'completed'") {
				t.Fatalf("%s SQL missing status='completed' alias predicate:\n%s", name, sqlText)
			}
			if !strings.Contains(sqlText, "generation.status IN ('active', 'superseded')") {
				t.Fatalf("%s SQL missing ('active', 'superseded') match for completed:\n%s", name, sqlText)
			}
			// Grant parameter bindings must remain unchanged at $8, $9, $10.
			for _, want := range []string{
				"$8::boolean = false",
				"scope.source_key = ANY($9)",
				"generation.scope_id = ANY($10)",
			} {
				if !strings.Contains(sqlText, want) {
					t.Fatalf("%s SQL missing grant predicate %q", name, want)
				}
			}
		})
	}
}
