// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package packageregistryread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest:
// every row renders through core's Statement, every table row is a
// column-level SELECT in public, the schema row is USAGE, and the full
// rendered set for the suggested role matches the census exactly.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	grants := Grants()
	if len(grants) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
	for _, g := range grants {
		if g.Schema != "public" {
			t.Errorf("grant %+v: schema = %q, want public", g, g.Schema)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Privilege != coreserve.AdminMutationPrivilegeUsage || g.Table != "" || len(g.Columns) != 0 {
				t.Errorf("schema row = %+v, want bare USAGE", g)
			}
		case coreserve.AdminMutationObjectTable:
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want a column-level SELECT", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT SELECT ("collector_kind", "deactivated_at", "enabled") ON TABLE "public"."collector_instances" TO "eshu_api_package_registry_read"`,
		`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "schema_version", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_package_registry_read"`,
		`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_package_registry_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_package_registry_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_package_registry_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

// TestGrantsReturnsADeepCopy pins that mutating a returned manifest
// cannot widen the census the probe and fixture read.
func TestGrantsReturnsADeepCopy(t *testing.T) {
	got := Grants()
	for i := range got {
		if len(got[i].Columns) > 0 {
			got[i].Columns[0] = "mutated"
		}
	}
	for _, g := range Grants() {
		if slices.Contains(g.Columns, "mutated") {
			t.Fatalf("Grants shares column storage with its caller: %v", g.Columns)
		}
	}
}
