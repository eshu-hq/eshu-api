// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package infraread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	gs := Grants()
	if len(gs) != 4 {
		t.Fatalf("Grants len = %d, want 4 (1 schema + 3 tables)", len(gs))
	}
	var rendered []string
	totalCols := 0
	for _, g := range gs {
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
			totalCols += len(g.Columns)
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	if totalCols != 11 {
		t.Fatalf("total census columns = %d, want 11", totalCols)
	}
	want := []string{
		`GRANT SELECT ("data_type", "environment", "kind", "label", "provider", "resource_category", "resource_service", "resource_type", "service_kind") ON TABLE "public"."infra_resource_entities" TO "eshu_api_infra_read"`,
		`GRANT SELECT ("marker_name") ON TABLE "public"."infra_resource_entity_backfill_markers" TO "eshu_api_infra_read"`,
		`GRANT SELECT ("repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_infra_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_infra_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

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
