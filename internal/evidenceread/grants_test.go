// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package evidenceread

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
	if totalCols != 68 {
		t.Fatalf("total census columns = %d, want 68", totalCols)
	}
	want := []string{
		`GRANT SELECT ("created_at", "decision_id", "detail", "evidence_id", "evidence_kind", "source_handle") ON TABLE "public"."admission_decision_evidence" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("anchor_id", "anchor_kind", "candidate_id", "candidate_kind", "canonical_write", "confidence_basis", "confidence_bucket", "confidence_score", "decided_at", "decision_id", "domain", "domain_state", "freshness_cause", "freshness_observed_at", "freshness_state", "generation_id", "payload_version", "recommended_action", "redaction_reason", "redaction_state", "scope_id", "source_handles", "state", "updated_at") ON TABLE "public"."admission_decisions" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line") ON TABLE "public"."content_entities" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("payload", "scope_id", "scope_kind", "source_key") ON TABLE "public"."ingestion_scopes" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("generation_id", "run_id", "scope", "status") ON TABLE "public"."relationship_generations" TO "eshu_api_evidence_read"`,
		`GRANT SELECT ("confidence", "details", "evidence_count", "generation_id", "rationale", "relationship_type", "resolution_source", "resolved_id", "source_entity_id", "source_repo_id", "target_entity_id", "target_repo_id") ON TABLE "public"."resolved_relationships" TO "eshu_api_evidence_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_evidence_read"`,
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
