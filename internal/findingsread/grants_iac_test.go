// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// iacWant is the census rendering of the IaC family including
// POST /api/v0/iac/dead (#410, docs/decisions/iac-census.md): USAGE on
// public plus the column-level SELECT rows across 8 tables (43 columns)
// read by resources, unmanaged, management-status, explain,
// import-plan, and dead (iac_reachability_rows, bounded content_files
// {content, relative_path, repo_id} via ListRepoFilePaths/GetFileBodies,
// and ingestion_scopes {payload, scope_kind} for repository catalog).
var iacWant = []string{
	`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("artifact_name", "artifact_path", "confidence", "evidence", "family", "finding", "generation_id", "limitations", "observed_at", "reachability", "repo_id", "scope_id", "updated_at") ON TABLE "public"."iac_reachability_rows" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("content", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("data_type", "entity_id", "entity_name", "generation_id", "label", "provider", "relative_path", "repo_id", "resource_type") ON TABLE "public"."infra_resource_entities" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "ingested_at", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("details", "generation_id", "relationship_type", "resolved_id", "source_repo_id", "target_repo_id") ON TABLE "public"."resolved_relationships" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("marker_name") ON TABLE "public"."infra_resource_entity_backfill_markers" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "line_number", "module_name", "normalized_source", "raw_version", "relative_path", "repo_id", "scope_id", "source", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_module_declarations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("constraints", "generation_id", "hash_count", "line_number", "provider_alias", "provider_name", "provider_source", "raw_version", "relative_path", "repo_id", "scope_id", "source_kind", "spec_kind", "updated_at", "version_major", "version_minor", "version_patch") ON TABLE "public"."terraform_provider_declarations" TO "eshu_api_findings_read"`,
	`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
}

// TestIaCGrantsRenderTheCensus pins the IaC family manifest: every row
// renders through core's Statement, every table row is a sorted
// column-level SELECT in public, the six ungranted content_files columns
// are never granted, and the rendered set is the census exactly (43
// columns across 8 tables).
func TestIaCGrantsRenderTheCensus(t *testing.T) {
	grants := IaCGrants()
	tableCount, colCount := 0, 0
	forbiddenContentCols := []string{
		"artifact_type",
		"commit_sha",
		"content_hash",
		"content_lower",
		"language",
		"line_count",
	}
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
			tableCount++
			colCount += len(g.Columns)
			if g.Table == "content_files" {
				for _, col := range forbiddenContentCols {
					if slices.Contains(g.Columns, col) {
						t.Errorf("content_files.%s must NEVER be granted by IaCGrants (#410 reads only content, relative_path, repo_id)", col)
					}
				}
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
	}
	if tableCount != 12 || colCount != 84 {
		t.Errorf("IaCGrants counts = %d tables / %d columns, want 12 / 84", tableCount, colCount)
	}
	for _, g := range Grants() {
		if g.Kind == coreserve.AdminMutationObjectTable && g.Table == "content_files" {
			for _, col := range forbiddenContentCols {
				if slices.Contains(g.Columns, col) {
					t.Errorf("content_files.%s must NEVER be granted by Grants() union", col)
				}
			}
		}
	}
	want := slices.Clone(iacWant)
	slices.Sort(want)
	if got := renderAll(t, grants); !slices.Equal(got, want) {
		t.Fatalf("IaC grants =\n%v\nwant\n%v", got, want)
	}
}

// TestIaCManifestIsListed pins that the IaC manifest joins the union
// through familyManifests, so the probe and the live fixture judge it.
func TestIaCManifestIsListed(t *testing.T) {
	var names []string
	for _, f := range familyManifests() {
		names = append(names, f.name)
	}
	if !slices.Contains(names, "iac") {
		t.Fatalf("familyManifests = %v, want an iac entry", names)
	}
}
