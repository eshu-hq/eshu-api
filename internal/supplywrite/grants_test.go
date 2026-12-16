// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestGrantsRenderLeastPrivilegeRows pins the dest-authored writer
// manifest: every row renders through core's Statement, every table
// row is a column-level SELECT, INSERT, or UPDATE in public, the
// schema row is USAGE, no DELETE or table-level row exists, and the
// full rendered set for the suggested role matches the census
// exactly.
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
			switch g.Privilege {
			case coreserve.AdminMutationPrivilegeSelect,
				coreserve.AdminMutationPrivilegeInsert,
				coreserve.AdminMutationPrivilegeUpdate:
			default:
				t.Errorf("table row = %+v, want a column-level SELECT, INSERT, or UPDATE", g)
			}
			if g.Table == "" || len(g.Columns) == 0 {
				t.Errorf("table row = %+v, want named columns", g)
			}
			if !slices.IsSorted(g.Columns) {
				t.Errorf("table %s: columns %v are not sorted", g.Table, g.Columns)
			}
		default:
			t.Errorf("grant %+v: unknown kind %q", g, g.Kind)
		}
		stmt, err := g.Statement(WriterRole)
		if err != nil {
			t.Fatalf("grant %+v does not render: %v", g, err)
		}
		rendered = append(rendered, stmt)
	}
	want := []string{
		`GRANT INSERT ("active_generation_id", "collector_kind", "ingested_at", "observed_at", "parent_scope_id", "partition_key", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT INSERT ("activated_at", "freshness_hint", "generation_id", "ingested_at", "is_delta", "observed_at", "payload", "scope_id", "source_commit_sha", "status", "superseded_at", "trigger_kind") ON TABLE "public"."scope_generations" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT INSERT ("attempt_count", "claim_until", "created_at", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "last_attempt_at", "lease_owner", "next_attempt_at", "payload", "scope_id", "stage", "status", "updated_at", "visible_at", "work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT INSERT ("collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT INSERT ("fence", "scope_id") ON TABLE "public"."projector_scope_claim_fences" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT SELECT ("active_generation_id", "scope_id", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT SELECT ("collector_kind", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT SELECT ("generation_id", "ingested_at", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT SELECT ("scope_id") ON TABLE "public"."projector_scope_claim_fences" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT SELECT ("work_item_id") ON TABLE "public"."fact_work_items" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT UPDATE ("collector_kind", "fact_kind", "fencing_token", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT UPDATE ("ingested_at", "observed_at", "status") ON TABLE "public"."ingestion_scopes" TO "eshu_api_supply_chain_suppression_write"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_supply_chain_suppression_write"`,
	}
	slices.Sort(rendered)
	slices.Sort(want)
	if !slices.Equal(rendered, want) {
		t.Fatalf("rendered grants differ:\ngot  %s\nwant %s", strings.Join(rendered, "\n"), strings.Join(want, "\n"))
	}
}

// TestGrantsCensusColumnTriples pins the writer manifest's size by
// privilege: the Stage 2B domain_family dual-write (eshu-hq/eshu#11944)
// adds one INSERT triple on fact_records while the DO UPDATE SET list
// is unchanged and the column is neither SET nor compared, so the
// SELECT row stays at 17 (settled live: the lane serves
// create/repeat/mutate with SELECT (domain_family) ungranted — it is
// not censused, so the execution necessity sweep never revokes it).
// The census moves 104 -> 105 triples (62 INSERT, 26 SELECT,
// 17 UPDATE). A drift in any leg means the manifest no longer matches
// the Upsert the pin test re-censused.
func TestGrantsCensusColumnTriples(t *testing.T) {
	byPriv := map[coreserve.AdminMutationPrivilege]int{}
	total := 0
	for _, g := range Grants() {
		byPriv[g.Privilege] += len(g.Columns)
		total += len(g.Columns)
	}
	if total != 105 {
		t.Fatalf("census triples = %d, want 105", total)
	}
	want := map[coreserve.AdminMutationPrivilege]int{
		coreserve.AdminMutationPrivilegeInsert: 62,
		coreserve.AdminMutationPrivilegeSelect: 26,
		coreserve.AdminMutationPrivilegeUpdate: 17,
	}
	for priv, n := range want {
		if byPriv[priv] != n {
			t.Errorf("census %s triples = %d, want %d", priv, byPriv[priv], n)
		}
	}
}

// TestGrantsCarryNoDeleteOrAuditSurface pins the negative census:
// the Upsert transaction deletes nothing and appends no audit, so
// no DELETE row and no governance/audit table may appear.
func TestGrantsCarryNoDeleteOrAuditSurface(t *testing.T) {
	for _, g := range Grants() {
		if g.Privilege == coreserve.AdminMutationPrivilegeDelete {
			t.Errorf("grant %+v: the census carries no DELETE", g)
		}
		if strings.Contains(g.Table, "audit") || strings.Contains(g.Table, "governance") {
			t.Errorf("grant %+v: the census carries no audit table", g)
		}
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

// TestWriterRoleName pins the suggested login role the census names.
func TestWriterRoleName(t *testing.T) {
	if WriterRole != "eshu_api_supply_chain_suppression_write" {
		t.Fatalf("WriterRole = %q", WriterRole)
	}
}
