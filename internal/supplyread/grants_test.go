// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplyread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored manifest:
// every row renders through core's Statement, every table row is a
// column-level SELECT in public, the schema row is USAGE, and the full
// rendered set for the suggested role matches the census exactly.
func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	grants := Grants()
	if len(grants) == 0 {
		t.Fatal("Grants must not be empty")
	}
	var rendered []string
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
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_key", "cve_id", "cvss_score", "ecosystems", "ghsa_id", "kev", "package_ids", "published_at", "severity_label", "sources") ON TABLE "public"."advisory_catalog_rollup" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("advisory_key", "token_lower") ON TABLE "public"."advisory_catalog_rollup_packages" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("backfill_complete", "contract_version", "singleton") ON TABLE "public"."advisory_catalog_rollup_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_kind", "deactivated_at", "enabled") ON TABLE "public"."collector_instances" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_id", "canonical_writes", "cause", "collector_kind", "digest", "evidence_fact_ids", "fencing_token", "generation_id", "identity_id", "identity_strength", "image_ref", "ingested_at", "missing_evidence", "observed_at", "outcome", "published_claim_epoch", "reason", "repository_id", "scope_id", "service_ids", "set_id", "source_confidence", "source_fact_key", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "source_system", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_current_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("activation_epoch", "active_generation_id", "active_set_id", "cause", "collector_kind", "fencing_token", "ingested_at", "observed_at", "published_claim_epoch", "scope_id", "source_confidence", "source_fact_key", "source_system") ON TABLE "public"."container_image_identity_scope_state" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("base_image_for_repository_ids", "build_provenance_repository_ids", "canonical_writes", "digest", "evidence_fact_ids", "identity_strength", "image_ref", "missing_evidence", "outcome", "reason", "repository_id", "service_ids", "set_id", "source_layers", "source_repository_ids", "source_revision", "source_revision_provenance", "support_id", "workload_ids") ON TABLE "public"."container_image_identity_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("collector_kind", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_system") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("fact_id", "generation_id", "payload", "repository_id", "scope_id") ON TABLE "public"."supply_chain_impact_finding_supports" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("completed_at", "contract_version", "marker_name") ON TABLE "public"."supply_chain_impact_finding_supports_backfill" TO "eshu_api_supply_chain_read"`,
		`GRANT SELECT ("scope_id") ON TABLE "public"."supply_chain_impact_finding_supports_dirty" TO "eshu_api_supply_chain_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants differ:\ngot  %s\nwant %s", strings.Join(rendered, "\n"), strings.Join(want, "\n"))
	}
}

// TestGrantsReturnsACopy pins that a caller cannot mutate the manifest.
func TestGrantsReturnsACopy(t *testing.T) {
	first := Grants()
	first[0].Table = "mutated"
	for _, g := range Grants() {
		if g.Table == "mutated" {
			t.Fatal("Grants must return a copy")
		}
	}
}

// TestReaderRoleName pins the suggested login role the census names.
func TestReaderRoleName(t *testing.T) {
	if ReaderRole != "eshu_api_supply_chain_read" {
		t.Fatalf("ReaderRole = %q", ReaderRole)
	}
}
