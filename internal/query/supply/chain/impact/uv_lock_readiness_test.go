// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"
	"testing"
)

// readinessGapConfigKinds are the config_kind values the
// package_dependency_gap_active CTE turns into dependency_source unsupported
// targets. TestUVLockReadinessGapKindsMatchTheSQL pins them to the SQL text.
var readinessGapConfigKinds = []string{
	"vcs_dependency", "path_dependency", "url_dependency", "editable_dependency", "unsupported_dependency",
}

// TestUVLockReadinessGapKindsMatchTheSQL keeps readinessGapConfigKinds in step
// with the production CTE.
func TestUVLockReadinessGapKindsMatchTheSQL(t *testing.T) {
	t.Parallel()

	sql := listSupplyChainImpactReadinessQueryUnsupportedAndSource
	start := strings.Index(sql, "'entity_metadata'->>'config_kind' IN (")
	if start < 0 {
		t.Fatal("package_dependency_gap_active config_kind IN list not found")
	}
	list := sql[start : start+strings.Index(sql[start:], ")")]
	for _, kind := range readinessGapConfigKinds {
		if !strings.Contains(list, "'"+kind+"'") {
			t.Fatalf("config_kind %q is not in the readiness gap list %s", kind, list)
		}
	}
	if got := strings.Count(list, "_dependency'"); got != len(readinessGapConfigKinds) {
		t.Fatalf("readiness gap list has %d kinds, test models %d: %s", got, len(readinessGapConfigKinds), list)
	}
}
