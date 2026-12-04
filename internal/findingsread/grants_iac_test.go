// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package findingsread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// iacWant is the census rendering of the IaC family without the dead
// route (docs/decisions/iac-census.md "grants_iac.go union" minus the
// dead-only content_files, iac_reachability_rows, and the
// ingestion_scopes payload and scope_kind catalog columns): USAGE on
// public plus the column-level SELECT rows the resources, unmanaged,
// management-status, explain, and import-plan statements read.
var iacWant = []string{
	`GRANT SELECT ("active_generation_id", "scope_id") ON TABLE "public"."ingestion_scopes" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("data_type", "entity_id", "entity_name", "generation_id", "label", "provider", "relative_path", "repo_id", "resource_type") ON TABLE "public"."infra_resource_entities" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system") ON TABLE "public"."fact_records" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("generation_id", "ingested_at", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("marker_name") ON TABLE "public"."infra_resource_entity_backfill_markers" TO "eshu_api_findings_read"`,
	`GRANT SELECT ("repo_id") ON TABLE "public"."infra_resource_entity_dirty_repos" TO "eshu_api_findings_read"`,
	`GRANT USAGE ON SCHEMA "public" TO "eshu_api_findings_read"`,
}

// TestIaCGrantsRenderTheCensus pins the IaC family manifest: every row
// renders through core's Statement, every table row is a sorted
// column-level SELECT in public, the dead-only tables are absent, and
// the rendered set is the census exactly.
func TestIaCGrantsRenderTheCensus(t *testing.T) {
	grants := IaCGrants()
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
			switch g.Table {
			case "content_files", "iac_reachability_rows":
				t.Errorf("table %s is dead-only: it joins the census with the dead leaf, not this one", g.Table)
			case "ingestion_scopes":
				for _, c := range []string{"payload", "scope_kind"} {
					if slices.Contains(g.Columns, c) {
						t.Errorf("ingestion_scopes.%s is dead-only (repository catalog)", c)
					}
				}
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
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
