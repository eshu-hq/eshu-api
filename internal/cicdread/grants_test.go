// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicdread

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
		t.Fatalf("total census columns = %d, want 68 (26 run-correlation/coverage + 23 cicd_runs_current + 19 cicd_deployments_current)", totalCols)
	}
	want := []string{
		`GRANT SELECT ("collector_kind", "deactivated_at", "enabled") ON TABLE "public"."collector_instances" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("artifact_type", "commit_sha", "content", "content_hash", "language", "line_count", "relative_path", "repo_id") ON TABLE "public"."content_files" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id") ON TABLE "public"."fact_records" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("active_generation_id", "payload", "scope_id", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("generation_id", "scope_id", "status") ON TABLE "public"."scope_generations" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("actor", "branch", "commit_sha", "environment", "event", "fact_id", "observed_at", "provider", "provider_repository_id", "provider_updated_at", "repository_id", "result", "run_attempt", "run_id", "run_number", "scope_id", "started_at", "status", "triggering_actor", "url", "workflow_id", "workflow_name", "workflow_path") ON TABLE "public"."cicd_runs_current" TO "eshu_api_cicd_read"`,
		`GRANT SELECT ("branch", "commit_sha", "deployment_id", "environment", "environment_url", "fact_id", "log_url", "observed_at", "original_environment", "production_environment", "provider", "provider_created_at", "provider_updated_at", "repository_id", "scope_id", "status", "status_id", "task", "transient_environment") ON TABLE "public"."cicd_deployments_current" TO "eshu_api_cicd_read"`,
		`GRANT USAGE ON SCHEMA "public" TO "eshu_api_cicd_read"`,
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
