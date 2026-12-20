// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package manifestread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest
// (docs/decisions/repository-manifest-census.md): every row renders
// through core's Statement, every table row is a sorted column-level
// SELECT in public, the schema row is USAGE, and the rendered SQL matches
// the exact 4-table, 30-column census.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()

	got := Grants()
	var rendered []string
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
		default:
			t.Errorf("grant %+v: kind %q is outside the manifest census", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_manifest_read"`,
		`GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_manifest_read"`,
		`GRANT SELECT ("generation_id_hash", "scope_id_hash") ON TABLE "public"."generation_retention_events" TO "eshu_api_manifest_read"`,
		`GRANT SELECT ("active_generation_id", "scope_id") ON TABLE "public"."ingestion_scopes" TO "eshu_api_manifest_read"`,
		`GRANT SELECT ("activated_at", "delta_baseline_commit_sha", "delta_union_base_commit_sha", "generation_id", "ingested_at", "is_delta", "observed_at", "scope_id", "source_commit_sha", "status") ON TABLE "public"."scope_generations" TO "eshu_api_manifest_read"`,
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
	t.Parallel()

	got := Grants()
	for i := range got {
		if len(got[i].Columns) > 0 {
			got[i].Columns[0] = "mutated"
		}
		got[i].Table += "-mutated"
	}
	for _, g := range Grants() {
		if slices.Contains(g.Columns, "mutated") || strings.HasSuffix(g.Table, "-mutated") {
			t.Fatalf("Grants shares storage with its caller: %+v", g)
		}
	}
}
