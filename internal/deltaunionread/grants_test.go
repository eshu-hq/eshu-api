// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deltaunionread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestReadGrantsPinsTheRoleManifest pins the three D11 rows: schema USAGE
// plus column SELECT on the two delta-union tables, SELECT-only, columns
// sorted, and a deep copy.
func TestReadGrantsPinsTheRoleManifest(t *testing.T) {
	t.Parallel()

	grants := ReadGrants()
	if len(grants) != 3 {
		t.Fatalf("ReadGrants() has %d rows, want 3", len(grants))
	}
	schema := grants[0]
	if schema.Kind != coreserve.AdminMutationObjectSchema || schema.Schema != "public" ||
		schema.Privilege != coreserve.AdminMutationPrivilegeUsage ||
		schema.Table != "" || len(schema.Columns) != 0 {
		t.Fatalf("schema row = %+v, want USAGE ON SCHEMA public", schema)
	}
	scope := grants[1]
	wantScope := []string{
		"activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha",
		"generation_id", "ingested_at", "is_delta", "scope_id", "source_commit_sha", "status",
	}
	if scope.Kind != coreserve.AdminMutationObjectTable || scope.Schema != "public" ||
		scope.Table != "scope_generations" || scope.Privilege != coreserve.AdminMutationPrivilegeSelect ||
		!slices.Equal(scope.Columns, wantScope) {
		t.Fatalf("scope_generations row = %+v, want SELECT on %v", scope, wantScope)
	}
	facts := grants[2]
	wantFacts := []string{"fact_kind", "generation_id", "is_tombstone", "payload", "scope_id", "stable_fact_key"}
	if facts.Kind != coreserve.AdminMutationObjectTable || facts.Schema != "public" ||
		facts.Table != "fact_records" || facts.Privilege != coreserve.AdminMutationPrivilegeSelect ||
		!slices.Equal(facts.Columns, wantFacts) {
		t.Fatalf("fact_records row = %+v, want SELECT on %v", facts, wantFacts)
	}
	for _, g := range grants {
		if g.Privilege != coreserve.AdminMutationPrivilegeUsage && g.Privilege != coreserve.AdminMutationPrivilegeSelect {
			t.Fatalf("row %+v carries %q, want USAGE or SELECT only", g, g.Privilege)
		}
		if !slices.IsSorted(g.Columns) {
			t.Fatalf("row on %s columns %v are not sorted", g.Table, g.Columns)
		}
	}
}

// TestReadGrantsReturnsACopy proves the manifest cannot be mutated through
// the accessor: mutating one result leaves the next intact.
func TestReadGrantsReturnsACopy(t *testing.T) {
	t.Parallel()

	first := ReadGrants()
	first[1].Columns[0] = "mutated"
	first[2].Table = "mutated"
	again := ReadGrants()
	if again[1].Columns[0] == "mutated" || again[2].Table == "mutated" {
		t.Fatalf("second ReadGrants() = %+v, want the mutation to stay local", again)
	}
}

// TestReadGrantsRenderForTheRole pins the GRANT text: every row renders
// through Statement for the delta role, and no row grants the probe
// tables (no AdminMutationSchemaProbeGrants row here).
func TestReadGrantsRenderForTheRole(t *testing.T) {
	t.Parallel()

	role := "eshu_api_delta_union_read"
	var rendered []string
	for _, g := range ReadGrants() {
		stmt, err := g.Statement(role)
		if err != nil {
			t.Fatalf("Statement: %v", err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_delta_union_read"`,
		`GRANT SELECT ("activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha", "generation_id", "ingested_at", "is_delta", "scope_id", "source_commit_sha", "status") ON TABLE "public"."scope_generations" TO "eshu_api_delta_union_read"`,
		`GRANT SELECT ("fact_kind", "generation_id", "is_tombstone", "payload", "scope_id", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_delta_union_read"`,
	}
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered = %v, want %v", rendered, want)
	}
	for _, stmt := range rendered {
		if strings.Contains(stmt, "eshu_schema_migrations") {
			t.Fatalf("manifest %q carries a probe row, want delta grants only", stmt)
		}
	}
}
