// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workitemread

import (
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrants_ExactLeastPrivilegeManifest(t *testing.T) {
	t.Parallel()

	grants := Grants()
	if len(grants) != 5 {
		t.Fatalf("len(Grants()) = %d, want 5", len(grants))
	}

	wantSchema := coreserve.AdminMutationGrant{
		Kind:      coreserve.AdminMutationObjectSchema,
		Schema:    "public",
		Privilege: coreserve.AdminMutationPrivilegeUsage,
	}
	if grants[0].Schema != wantSchema.Schema || grants[0].Kind != wantSchema.Kind || grants[0].Privilege != wantSchema.Privilege {
		t.Fatalf("grants[0] = %+v, want %+v", grants[0], wantSchema)
	}

	wantCols := map[string][]string{
		"fact_records": {
			"domain_family",
			"fact_id",
			"fact_kind",
			"generation_id",
			"is_tombstone",
			"observed_at",
			"payload",
			"schema_version",
			"scope_id",
			"source_confidence",
		},
		"ingestion_scopes": {
			"active_generation_id",
			"scope_id",
		},
		"scope_generations": {
			"generation_id",
			"scope_id",
			"status",
		},
		"work_items_current": {
			"components",
			"created_at",
			"epic_key",
			"external_links",
			"fact_id",
			"fix_versions",
			"generation_id",
			"issue_links",
			"issue_type",
			"labels",
			"linked_repository_ids",
			"observed_at",
			"parent_key",
			"priority",
			"project_key",
			"project_name",
			"provider",
			"provider_work_item_id",
			"resolution",
			"resolved_at",
			"scope_id",
			"source_url",
			"sprint_name",
			"sprint_state",
			"status",
			"subtask_keys",
			"summary",
			"updated_at",
			"work_item_key",
		},
	}

	seen := make(map[string]bool)
	for _, g := range grants[1:] {
		if g.Schema != "public" || g.Kind != coreserve.AdminMutationObjectTable {
			t.Fatalf("unexpected non-table grant: %+v", g)
		}
		if g.Privilege != coreserve.AdminMutationPrivilegeSelect {
			t.Fatalf("grant on %s has Privilege=%q, want SELECT only", g.Table, g.Privilege)
		}
		if strings.Contains(g.Table, "eshu_schema_migrations") {
			t.Fatalf("grant touches forbidden table %q", g.Table)
		}
		want, ok := wantCols[g.Table]
		if !ok {
			t.Fatalf("unexpected granted table %q", g.Table)
		}
		if seen[g.Table] {
			t.Fatalf("duplicate table grant %q", g.Table)
		}
		seen[g.Table] = true
		if !slices.Equal(g.Columns, want) {
			t.Fatalf("columns for %s = %v, want %v", g.Table, g.Columns, want)
		}
		if _, err := g.Statement("example_role"); err != nil {
			t.Fatalf("Statement(%s): %v", g.Table, err)
		}
	}
	if len(seen) != len(wantCols) {
		t.Fatalf("covered %d tables, want %d", len(seen), len(wantCols))
	}
}

func TestGrants_ReturnsDeepCopy(t *testing.T) {
	t.Parallel()
	g1 := Grants()
	g1[1].Columns[0] = "tampered"
	g1[0].Privilege = coreserve.AdminMutationPrivilege("ALL")

	g2 := Grants()
	if g2[1].Columns[0] == "tampered" {
		t.Fatal("mutating Grants() output mutated subsequent Grants() call")
	}
	if g2[0].Privilege != coreserve.AdminMutationPrivilegeUsage {
		t.Fatal("mutating Grants() schema privilege mutated subsequent Grants() call")
	}
}
