// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the 24-relation / 259-column
// least-privilege manifest: USAGE on public plus column-level SELECT on
// each censused table and the SECURITY INVOKER view, including
// fact_records.stable_fact_key and omitting
// content_files.content_lower and fact_records.schema_version.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 26 {
		t.Fatalf("Grants len = %d, want 26 (1 schema + 25 relations)", len(got))
	}
	seenTables := map[string]bool{}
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
				t.Errorf("table row = %+v, want column-level SELECT", g)
			}
			if seenTables[g.Table] {
				t.Errorf("duplicate table row %q", g.Table)
			}
			seenTables[g.Table] = true
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
			if g.Table == "content_files" && slices.Contains(g.Columns, "content_lower") {
				t.Errorf("content_files: content_lower must be omitted from least-privilege grants")
			}
			if g.Table == "fact_records" {
				if slices.Contains(g.Columns, "schema_version") {
					t.Errorf("fact_records: schema_version must be omitted from least-privilege grants")
				}
				if !slices.Contains(g.Columns, "stable_fact_key") {
					t.Errorf("fact_records: stable_fact_key must be included for #280 incident evidence loading")
				}
			}
			totalCols += len(g.Columns)
		default:
			t.Errorf("grant %+v: unexpected kind %q", g, g.Kind)
		}
		if _, err := g.Statement(ReaderRole); err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
	}
	// 156 through v0.9.18 plus the 64 columns across incidents_current (22),
	// observability_assets_current (23), and pagerduty_entities_current (19)
	// read by v0.9.18 service-story enrichment (#12237), plus the 34 columns
	// across sbom_components_current (10), security_scanning_alerts_current
	// (8), supply_chain_impact_finding_supports (12),
	// scanner_image_result_fact_classifications (3), and
	// scanner_image_result_fact_associations (1) read by the service-story
	// supply-chain posture enrichment (#12259), plus the 4 columns across
	// supply_chain_impact_finding_supports_backfill (3) and
	// supply_chain_impact_finding_supports_dirty (1) read by its CVE impact
	// readiness predicate (SupplyChainImpactSupportsReady), plus the 10
	// columns coreserve v0.9.24 adds to the same posture legs:
	// known_exploited on supply_chain_impact_finding_supports (migration
	// 537, eshu#13063), provider on security_scanning_alerts_current, and
	// security_scanning_alert_coverage_current (8) for the bounded-coverage
	// posture read (migration 534, eshu#13052).
	if totalCols != 269 {
		t.Errorf("total column grants = %d, want 269", totalCols)
	}
	wantTables := []string{
		"container_image_identity_current_supports",
		"container_image_identity_scope_state",
		"container_image_identity_supports",
		"content_entities",
		"content_file_references",
		"content_files",
		"content_substring_index_state",
		"fact_records",
		"incidents_current",
		"ingestion_scopes",
		"kubernetes_live_objects_current",
		"observability_assets_current",
		"pagerduty_entities_current",
		"relationship_generations",
		"resolved_relationships",
		"sbom_components_current",
		"scanner_image_result_fact_associations",
		"scanner_image_result_fact_classifications",
		"scope_generations",
		"security_scanning_alert_coverage_current",
		"security_scanning_alerts_current",
		"supply_chain_impact_finding_supports",
		"supply_chain_impact_finding_supports_backfill",
		"supply_chain_impact_finding_supports_dirty",
		"workflow_work_items",
	}
	if len(seenTables) != len(wantTables) {
		t.Fatalf("granted relations = %d, want %d", len(seenTables), len(wantTables))
	}
	for _, tbl := range wantTables {
		if !seenTables[tbl] {
			t.Errorf("missing expected relation %q in Grants()", tbl)
		}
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
