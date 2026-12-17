// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloudread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	gs := Grants()
	if len(gs) != 8 {
		t.Fatalf("Grants len = %d, want 8 (1 schema + 7 tables)", len(gs))
	}
	var rendered []string
	totalCols := 0
	for _, g := range gs {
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
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	if totalCols != 58 {
		t.Fatalf("total census columns = %d, want 58", totalCols)
	}
	want := []string{
		`GRANT SELECT ("config_repo_id", "fact_id", "generation_id", "is_tombstone", "leg", "management_origin", "match_key", "observed_at", "scope_id") ON TABLE "public"."cloud_resource_origin_inputs" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("account_id", "alias_target_dns_name", "alias_target_hosted_zone_id", "generation_id", "hosted_zone_id", "hosted_zone_name", "is_fingerprinted", "normalized_record_name", "owning_repo_id", "provider", "record_name", "record_type", "record_uid", "region", "scope_id", "target_cloud_resource_uid", "targets", "ttl", "updated_at", "zone_cloud_resource_uid") ON TABLE "public"."dns_records_current" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("uid", "winning_row") ON TABLE "public"."graph_node_owner" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("backfill_key") ON TABLE "public"."graph_node_owner_backfill_state" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("active_generation_id", "scope_id", "scope_kind", "source_key", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_cloud_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_cloud_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_cloud_read"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants =\n%v\nwant\n%v", rendered, want)
	}
}

func TestGrantsReturnsADeepCopy(t *testing.T) {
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
