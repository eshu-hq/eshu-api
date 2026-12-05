// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsAreLeastPrivilegeAndExact(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 4 {
		t.Fatalf("len(Grants()) = %d, want 4 (1 schema + 3 tables)", len(got))
	}
	wantCols := map[string][]string{
		"fact_records":      {"fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
		"ingestion_scopes":  {"active_generation_id", "scope_id"},
		"scope_generations": {"generation_id", "scope_id", "status"},
	}
	seenSchema := false
	seenTables := map[string]bool{}
	totalCols := 0
	for _, g := range got {
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("Statement(%+v): %v", g, err)
		}
		if !strings.HasPrefix(stmt, "GRANT ") {
			t.Errorf("Statement = %q, want GRANT", stmt)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Schema != "public" || g.Privilege != coreserve.AdminMutationPrivilegeUsage {
				t.Errorf("unexpected schema grant: %+v", g)
			}
			seenSchema = true
		case coreserve.AdminMutationObjectTable:
			if g.Schema != "public" || g.Privilege != coreserve.AdminMutationPrivilegeSelect {
				t.Errorf("unexpected table grant: %+v", g)
			}
			want, ok := wantCols[g.Table]
			if !ok {
				t.Errorf("unexpected table %q in Grants", g.Table)
				continue
			}
			if !slices.Equal(g.Columns, want) {
				t.Errorf("table %s columns = %v, want %v", g.Table, g.Columns, want)
			}
			seenTables[g.Table] = true
			totalCols += len(g.Columns)
		default:
			t.Errorf("unexpected grant kind %q: %+v", g.Kind, g)
		}
	}
	if !seenSchema || len(seenTables) != 3 || totalCols != 11 {
		t.Fatalf("seenSchema=%v seenTables=%v totalCols=%d, want true, 3 tables, 11 cols", seenSchema, seenTables, totalCols)
	}
}

func TestGrantsReturnsDeepCopy(t *testing.T) {
	t.Parallel()
	first := Grants()
	first[1].Columns[0] = "mutated"
	first[1].Table = "mutated"
	second := Grants()
	if second[1].Table == "mutated" || second[1].Columns[0] == "mutated" {
		t.Fatal("Grants must return a deep copy")
	}
}
