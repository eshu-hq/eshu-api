// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"strings"
	"testing"
)

// TestBuildDocumentationSourceOnlySQLNarrowsFleetScopeKinds930 pins
// eshu-hq/eshu-api#930: fleet-wide documentation source-only counts (no
// explicit ScopeID) must narrow ingestion_scopes to documentation-producing
// scope kinds ('documentation_source', 'repository') so PostgreSQL does not
// probe 11k+ unrelated vulnerability_intelligence active scopes on every
// service story or documentation coverage read.
func TestBuildDocumentationSourceOnlySQLNarrowsFleetScopeKinds930(t *testing.T) {
	t.Parallel()

	fleetSQL, fleetArgs := buildDocumentationSourceOnlySQL(documentationFindingFilter{
		SourceID: "source:docs",
	})
	if !strings.Contains(fleetSQL, "scope.scope_kind IN ('documentation_source', 'documentation', 'repository')") {
		t.Fatalf("fleet documentation_source_only SQL missing scope_kind narrowing:\n%s", fleetSQL)
	}
	if !strings.Contains(fleetSQL, "fact.domain_family = 'documentation'") {
		t.Fatalf("fleet documentation_source_only SQL lost domain_family pruning:\n%s", fleetSQL)
	}
	if len(fleetArgs) != 1 || fleetArgs[0] != "source:docs" {
		t.Fatalf("fleet args = %#v, want [source:docs]", fleetArgs)
	}

	scopedSQL, scopedArgs := buildDocumentationSourceOnlySQL(documentationFindingFilter{
		ScopeID: "scope:doc:1",
	})
	if strings.Contains(scopedSQL, "scope.scope_kind IN") {
		t.Fatalf("explicit ScopeID documentation_source_only SQL should anchor directly on fact.scope_id without extra scope_kind restriction:\n%s", scopedSQL)
	}
	if len(scopedArgs) != 1 || scopedArgs[0] != "scope:doc:1" {
		t.Fatalf("scoped args = %#v, want [scope:doc:1]", scopedArgs)
	}
}
