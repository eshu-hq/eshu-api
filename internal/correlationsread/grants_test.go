// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package correlationsread

import (
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestGrantsAreLeastPrivilegeAndExact(t *testing.T) {
	t.Parallel()
	got := Grants()
	if len(got) != 6 {
		t.Fatalf("len(Grants()) = %d, want 6 (1 schema + 5 tables)", len(got))
	}
	wantCols := map[string][]string{
		"fact_records":      {"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone", "payload", "scope_id"},
		"ingestion_scopes":  {"active_generation_id", "scope_id"},
		"scope_generations": {"generation_id", "scope_id", "status"},
		// v0.9.14 live resource routes (resources_sql.go): the 20
		// liveObjectColumns plus the environment filter and the
		// node_instance_type summary bucket.
		"kubernetes_live_objects_current": {
			"api_version", "argocd_app", "cluster_id", "desired_replicas", "environment",
			"hostnames", "image_refs", "kind", "labels", "lb_hostnames", "name",
			"namespace", "node_instance_type", "node_name", "object_id", "observed_at",
			"owning_repo_id", "pod_phase", "ready_replicas", "scope_id",
			"service_account", "workload_id",
		},
		"observability_assets_current": {
			"asset_id", "asset_kind", "cluster_name", "datasource_uids", "environment",
			"folder_title", "labels", "metadata_summary", "name", "namespace",
			"observed_at", "provider", "provider_object_uid", "referenced_metrics",
			"sanitized_url", "scope_id", "service_name", "severity", "source_class",
			"source_instance_id", "state", "tags", "title",
		},
	}
	seenSchema := false
	seenTables := map[string]bool{}
	totalCols := 0
	for _, g := range got {
		stmt, err := g.Statement(ReaderRole)
		if err != nil {
			t.Fatalf("Statement(%+v): %v", g, err)
		}
		if !strings.HasPrefix(stmt, "GRANT ") {
			t.Errorf("Statement = %q, want GRANT", stmt)
		}
		switch g.Kind {
		case coreserve.AdminMutationObjectSchema:
			if g.Schema != "public" || g.Privilege != coreserve.AdminMutationPrivilegeUsage {
				t.Errorf("unexpected schema grant: %+v", g)
			}
			seenSchema = true
		case coreserve.AdminMutationObjectTable:
			if g.Schema != "public" || g.Privilege != coreserve.AdminMutationPrivilegeSelect {
				t.Errorf("unexpected table grant: %+v", g)
			}
			want, ok := wantCols[g.Table]
			if !ok {
				t.Errorf("unexpected table %q in Grants", g.Table)
				continue
			}
			if !slices.Equal(g.Columns, want) {
				t.Errorf("table %s columns = %v, want %v", g.Table, g.Columns, want)
			}
			seenTables[g.Table] = true
			totalCols += len(g.Columns)
		default:
			t.Errorf("unexpected grant kind %q: %+v", g.Kind, g)
		}
	}
	if !seenSchema || len(seenTables) != 5 || totalCols != 57 {
		t.Fatalf("seenSchema=%v seenTables=%v totalCols=%d, want true, 5 tables, 57 cols", seenSchema, seenTables, totalCols)
	}
}

func TestGrantsReturnsDeepCopy(t *testing.T) {
	t.Parallel()
	first := Grants()
	first[1].Columns[0] = "mutated"
	first[1].Table = "mutated"
	second := Grants()
	if second[1].Table == "mutated" || second[1].Columns[0] == "mutated" {
		t.Fatal("Grants must return a deep copy")
	}
}
