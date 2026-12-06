// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package entityread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the 4-table / 22-column /
// 2-function least-privilege manifest: USAGE on public, exact column
// sets excluding content_files.content and content_files.content_lower,
// and EXECUTE on the two substring-index readiness functions.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 7 {
		t.Fatalf("Grants len = %d, want 7 (1 schema + 4 tables + 2 functions)", len(got))
	}

	wantTables := map[string][]string{
		"content_entities":              {"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
		"content_files":                 {"artifact_type", "commit_sha", "content_hash", "language", "line_count", "relative_path", "repo_id"},
		"content_substring_index_state": {"singleton", "state"},
		"ingestion_scopes":              {"payload", "scope_id", "scope_kind"},
	}
	wantFns := map[string]bool{
		"eshu_content_substring_indexes_valid":         false,
		"eshu_require_content_substring_indexes_ready": false,
	}

	seenSchema := 0
	totalCols := 0
	for _, g := range got {
		if g.Schema != "public" {
			t.Errorf("grant %+v: schema = %q, want public", g, g.Schema)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			seenSchema++
			if g.Privilege != coreserve.AdminMutationPrivilegeUsage || g.Table != "" || len(g.Columns) != 0 {
				t.Errorf("schema row = %+v, want bare USAGE", g)
			}
		case coreserve.AdminMutationObjectTable:
			if g.Privilege != coreserve.AdminMutationPrivilegeSelect || g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want column-level SELECT", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
			wantCols, ok := wantTables[g.Table]
			if !ok {
				t.Errorf("unexpected table %q", g.Table)
				continue
			}
			delete(wantTables, g.Table)
			if !slices.Equal(g.Columns, wantCols) {
				t.Errorf("table %s columns = %v, want %v", g.Table, g.Columns, wantCols)
			}
			if g.Table == "content_files" {
				if slices.Contains(g.Columns, "content") || slices.Contains(g.Columns, "content_lower") {
					t.Errorf("content_files: content and content_lower must be omitted")
				}
			}
			totalCols += len(g.Columns)
		case coreserve.AdminMutationObjectFunction:
			if g.Privilege != coreserve.AdminMutationPrivilegeExecute || len(g.Columns) != 0 {
				t.Errorf("function row = %+v, want zero-arg EXECUTE", g)
			}
			seen, ok := wantFns[g.Table]
			if !ok || seen {
				t.Errorf("unexpected or duplicate function %q", g.Table)
			}
			wantFns[g.Table] = true
		default:
			t.Errorf("unexpected grant kind %+v", g)
		}
		if _, err := g.Statement(ReaderRole); err != nil {
			t.Errorf("render %+v: %v", g, err)
		}
	}
	if seenSchema != 1 {
		t.Errorf("seen schema rows = %d, want 1", seenSchema)
	}
	if len(wantTables) != 0 {
		t.Errorf("unseen tables: %v", wantTables)
	}
	for fn, seen := range wantFns {
		if !seen {
			t.Errorf("missing function %q", fn)
		}
	}
	if totalCols != 22 {
		t.Errorf("total column count = %d, want 22", totalCols)
	}

	got[1].Columns[0] = "mutated"
	if Grants()[1].Columns[0] == "mutated" {
		t.Fatal("Grants did not return a deep copy")
	}
}
