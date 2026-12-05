// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsCoverExact10TablesAndLeastPrivilege(t *testing.T) {
	grants := Grants()
	if len(grants) != 11 {
		t.Fatalf("len(Grants()) = %d; want 11 (1 schema USAGE + 10 tables)", len(grants))
	}
	if grants[0].Kind != coreserve.AdminMutationObjectSchema ||
		grants[0].Schema != "public" ||
		grants[0].Privilege != coreserve.AdminMutationPrivilegeUsage {
		t.Fatalf("grants[0] = %#v; want USAGE ON SCHEMA public", grants[0])
	}

	wantCols := map[string][]string{
		"eshu_search_index_documents":           {"document", "document_id", "document_length", "generation_id", "repo_id", "scope_id", "source_kind"},
		"eshu_search_index_terms":               {"document_id", "generation_id", "scope_id", "term", "term_frequency", "term_key"},
		"eshu_search_index_stats":               {"average_document_length", "document_count", "generation_id", "scope_id"},
		"ingestion_scopes":                      {"active_generation_id", "observed_at", "payload", "scope_id", "scope_kind"},
		"eshu_search_document_projection_state": {"document_count", "generation_id", "projection_revision", "scope_id", "state"},
		"eshu_search_vector_scope_state":        {"build_fence", "embedding_model_id", "generation_id", "projection_revision", "provider_profile_id", "scope_id", "source_class", "state", "vector_index_version"},
		"search_vector_build_materialization":   {"embedding_model_id", "materialized_at", "provider_profile_id", "source_class", "vector_index_version"},
		"fact_records":                          {"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system"},
		"eshu_search_vector_metadata":           {"build_state", "created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "failure_class", "generation_id", "last_success_at", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version"},
		"eshu_search_vector_values":             {"created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "generation_id", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version", "vector_values"},
	}

	seen := map[string]bool{}
	for _, g := range grants[1:] {
		if g.Kind != coreserve.AdminMutationObjectTable {
			t.Fatalf("unexpected grant kind %q on %+v", g.Kind, g)
		}
		if g.Schema != "public" {
			t.Fatalf("unexpected schema %q on %s", g.Schema, g.Table)
		}
		if g.Privilege != coreserve.AdminMutationPrivilegeSelect {
			t.Fatalf("unexpected privilege %q on %s; must be SELECT", g.Privilege, g.Table)
		}
		if g.Table == "eshu_schema_migrations" {
			t.Fatalf("searchread.Grants must not reference eshu_schema_migrations")
		}
		if seen[g.Table] {
			t.Fatalf("duplicate table grant for %s", g.Table)
		}
		seen[g.Table] = true

		want, ok := wantCols[g.Table]
		if !ok {
			t.Fatalf("unexpected table %s in Grants()", g.Table)
		}
		if !slices.IsSorted(g.Columns) {
			t.Fatalf("columns for %s not sorted: %v", g.Table, g.Columns)
		}
		if !slices.Equal(g.Columns, want) {
			t.Fatalf("%s columns = %v; want %v", g.Table, g.Columns, want)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("Statement(%s): %v", g.Table, err)
		}
		if !strings.HasPrefix(stmt, "GRANT SELECT (") {
			t.Fatalf("expected column-level SELECT grant SQL, got %q", stmt)
		}
	}
	if len(seen) != len(wantCols) {
		t.Fatalf("saw %d tables; want %d", len(seen), len(wantCols))
	}
}

func TestGrantsReturnsDeepCopy(t *testing.T) {
	first := Grants()
	first[1].Columns[0] = "tampered"
	first[1].Table = "tampered"

	second := Grants()
	if second[1].Table == "tampered" || second[1].Columns[0] == "tampered" {
		t.Fatalf("Grants() did not return a defensive deep copy")
	}
}
