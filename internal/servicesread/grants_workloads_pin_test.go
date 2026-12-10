// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	pinnedWorkloadsParentVersion    = "v0.0.0-20261210074907-f53e709c884c"
	pinnedWorkloadsCoreserveVersion = "v0.9.17"
)

// pinnedWorkloadsSources pins, by sha256, the 10 upstream workload handler,
// helper, and additional SQL-bearing service/content sources censused in
// docs/decisions/workloads-census.md at github.com/eshu-hq/eshu/go
// v0.0.0-20261210074907-f53e709c884c (coreserve v0.9.17), complementing the
// 40 SQL-bearing enrichment/content/storage files pinned by grants_pin_test.go.
var pinnedWorkloadsSources = map[string]string{
	"internal/query/entity/workload_handlers.go":          "d56dac1d93f8c810898b2fd971f23d8983387acc7eeb289c7e67bbb9e3848157",
	"internal/query/entity/workload_lookup.go":            "85cc52ba1b9daa2cd45a1ca03e66be103a0289e403446a7766a5634f4e4561bf",
	"internal/query/entity/workload_runtime_topology.go":  "f68f2a854ae90262fd3bb83725af115ca5a763d2a616fd5d5d35829174a51c00",
	"internal/query/entity/workload_platform.go":          "60a0f56a7c667ab65cc8ce016c1ea35eb1b97802982528568c4a9329492ea351",
	"internal/query/entity/workload_platform_topology.go": "2c00e2069833e0821bdac81a7e94ffc1bac4fa9a7eac1dba28d90bb8ee53e660",
	"internal/query/entity/helpers.go":                    "d2774aa2e2b4c4077b49156c8152edd0b0d673ae1d4166f8a7d648040a06fce6",
	"internal/query/service/api_surface_list.go":          "933ad8920d81ea0a32dfad8b0c7795f5aaba74604253aba7e8ead522af6b694a",
	"internal/query/service/ingress_posture.go":           "27c347338697a6be029ae5c5337e5b166b92d75ca008fb92deadf16f4381e4bc",
	"internal/query/service/query_evidence.go":            "87e0ec064ec285182f4520d01a4bdeaed749d0661357cd867e0d3a1244511f89",
	"internal/query/content_reader_coverage.go":           "7713d841a34c2bbf52d0efb6c7319fc33c5b503f0de340b1e3d261675bff7fe3",
}

// workloadsCensusColumns lists the exact 8 PostgreSQL tables and 45 columns
// reachable by #314 and #315 per docs/decisions/workloads-census.md.
var workloadsCensusColumns = map[string][]string{
	"content_entities": {
		"end_line", "entity_id", "entity_name", "entity_type", "language",
		"metadata", "relative_path", "repo_id", "source_cache", "start_line",
	},
	"resolved_relationships": {
		"confidence", "details", "evidence_count", "generation_id", "rationale",
		"relationship_type", "resolution_source", "resolved_id", "source_entity_id",
		"source_repo_id", "target_entity_id", "target_repo_id",
	},
	"relationship_generations": {"generation_id", "scope", "status"},
	"ingestion_scopes":         {"payload", "scope_id", "scope_kind", "source_key"},
	"fact_records":             {"fact_kind", "payload"},
	"content_files": {
		"artifact_type", "commit_sha", "content", "content_hash",
		"language", "line_count", "relative_path", "repo_id",
	},
	"content_file_references":       {"reference_kind", "reference_value", "relative_path", "repo_id"},
	"content_substring_index_state": {"singleton", "state"},
}

var workloadsCensusFunctions = []string{
	"eshu_content_substring_indexes_valid()",
	"eshu_require_content_substring_indexes_ready()",
}

func TestWorkloadsPinnedCensusSource(t *testing.T) {
	t.Parallel()
	if len(pinnedWorkloadsSources) != 10 {
		t.Fatalf("pinnedWorkloadsSources has %d files, want 10", len(pinnedWorkloadsSources))
	}
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	if version != pinnedWorkloadsParentVersion {
		t.Fatalf("parent module = %s, pinned %s: re-census workloads and re-pin", version, pinnedWorkloadsParentVersion)
	}
	out, err = exec.Command("go", "list", "-m", "-f", "{{.Version}}", "github.com/eshu-hq/eshu/go/coreserve").Output()
	if err != nil {
		t.Fatalf("locate linked coreserve module: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != pinnedWorkloadsCoreserveVersion {
		t.Fatalf("coreserve = %s, pinned %s: re-census workloads and re-pin", got, pinnedWorkloadsCoreserveVersion)
	}
	for rel, want := range pinnedWorkloadsSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s at %s = %s, pinned %s: re-census workloads against updated source", rel, version, got, want)
		}
	}
}

func TestWorkloadsGrantsStrictSubset(t *testing.T) {
	t.Parallel()
	if len(workloadsCensusColumns) != 8 {
		t.Fatalf("workloadsCensusColumns has %d tables, want 8", len(workloadsCensusColumns))
	}
	totalWorkloadCols := 0
	for _, cols := range workloadsCensusColumns {
		totalWorkloadCols += len(cols)
	}
	if totalWorkloadCols != 45 {
		t.Fatalf("totalWorkloadCols = %d, want 45", totalWorkloadCols)
	}

	granted := make(map[string]map[string]bool)
	for _, g := range Grants() {
		if g.Kind != coreserve.AdminMutationObjectTable {
			continue
		}
		cols := make(map[string]bool, len(g.Columns))
		for _, c := range g.Columns {
			cols[c] = true
		}
		granted[g.Table] = cols
	}

	for table, cols := range workloadsCensusColumns {
		gotCols, ok := granted[table]
		if !ok {
			t.Fatalf("workload table %q missing from Grants() (must remain +0 delta)", table)
		}
		for _, col := range cols {
			if !gotCols[col] {
				t.Errorf("workload column %s.%s missing from Grants()", table, col)
			}
		}
	}
	if granted["content_files"]["content_lower"] {
		t.Error("content_files.content_lower must stay excluded from Grants()")
	}
	for _, fn := range workloadsCensusFunctions {
		if !slices.Contains(censusFunctions, fn) {
			t.Errorf("workload function %q missing from censusFunctions", fn)
		}
	}
}
