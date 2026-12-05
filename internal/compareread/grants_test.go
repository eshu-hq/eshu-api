// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package compareread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the 1-table / 8-column
// least-privilege manifest: USAGE on public plus column-level SELECT
// on public.content_files (explicitly omitting content_lower), with
// zero SQL functions.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 2 {
		t.Fatalf("Grants len = %d, want 2 (1 schema + 1 table)", len(got))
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
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table != "content_files" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want column-level SELECT on content_files", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
			if slices.Contains(g.Columns, "content_lower") {
				t.Errorf("table %s: content_lower must be omitted from least-privilege grants", g.Table)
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
	if totalCols != 8 {
		t.Errorf("total column grants = %d, want 8", totalCols)
	}
	want := []string{
		`GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_compare_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_compare_read"`,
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
