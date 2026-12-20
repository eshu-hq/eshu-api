// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeownersread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the 3-table / 18-column
// least-privilege manifest: USAGE on public plus column-level SELECT
// on fact_records (10), ingestion_scopes (5), and scope_generations (3),
// with zero SQL functions.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 4 {
		t.Fatalf("Grants len = %d, want 4 (1 schema + 3 tables)", len(got))
	}
	var rendered []string
	totalCols := 0
	for _, g := range got {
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
			t.Errorf("grant %+v: unexpected kind %q (0 SQL functions allowed)", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	if totalCols != 18 {
		t.Errorf("total column grants = %d, want 18", totalCols)
	}
	want := []string{
		`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system", "source_uri") ON TABLE "public"."fact_records" TO "eshu_api_codeowners_read"`,
		`GRANT SELECT ("active_generation_id", "collector_kind", "payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_codeowners_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_codeowners_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_codeowners_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

// TestGrantsReturnsADeepCopy pins that mutating a returned manifest
// cannot widen the census the probe and fixtures read.
func TestGrantsReturnsADeepCopy(t *testing.T) {
	t.Parallel()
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
