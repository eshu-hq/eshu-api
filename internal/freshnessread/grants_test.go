// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package freshnessread

import (
	"slices"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsRenderLeastPrivilegeRows(t *testing.T) {
	gs := Grants()
	if len(gs) != 12 {
		t.Fatalf("Grants len = %d, want 12 (1 schema + 11 tables)", len(gs))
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
	if totalCols != 75 {
		t.Fatalf("total census columns = %d, want 75 (47 core + 28 ledger)", totalCols)
	}
	want := []string{
		`GRANT SELECT ("fact_category", "fact_kind", "scope_id", "stable_fact_key") ON TABLE "public"."changed_since_key_state" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("classification", "current_fact_kind", "current_state", "current_tombstoned", "fact_category", "generation_id", "prior_fact_kind", "prior_generation_id", "prior_state", "scope_id", "stable_fact_key") ON TABLE "public"."changed_since_link_deltas" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("content_entities_keys", "delta_rows", "digest_version", "facts_keys", "files_keys", "generation_id", "link_kind", "prior_generation_id", "scope_id") ON TABLE "public"."changed_since_links" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("digest_version", "scope_id", "state_activation_seq", "state_generation_id") ON TABLE "public"."changed_since_scope_cursor" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("failure_class", "failure_details", "failure_message", "generation_id", "scope_id", "status", "updated_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("generation_id_hash", "generation_observed_at", "scope_id_hash") ON TABLE "public"."generation_retention_events" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("active_generation_id", "collector_kind", "observed_at", "scope_id", "scope_kind", "source_key", "source_system") ON TABLE "public"."ingestion_scopes" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("activated_at", "freshness_hint", "generation_id", "ingested_at", "is_delta", "observed_at", "scope_id", "status", "superseded_at", "trigger_kind") ON TABLE "public"."scope_generations" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("evidence_family", "generation_id", "is_tombstone", "payload_hash", "service_evidence_key") ON TABLE "public"."service_evidence_snapshots" TO "eshu_api_freshness_read"`,
		`GRANT SELECT ("activated_at", "generation_id", "observed_at", "scope_id", "service_id", "status") ON TABLE "public"."service_materialization_generations" TO "eshu_api_freshness_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_freshness_read"`,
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
