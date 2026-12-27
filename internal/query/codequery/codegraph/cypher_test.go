// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestBuildChangedFileSymbolsCypherParameterizedAndScoped(t *testing.T) {
	t.Parallel()

	unscopedCypher, unscopedParams := BuildChangedFileSymbolsCypher(
		"repository:r1",
		[]string{"pkg/a.go", "pkg/b.go"},
		querycontract.RepositoryAccessFilter{AllScopes: true},
	)
	if !strings.Contains(unscopedCypher, "MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[:CONTAINS]->(e:") {
		t.Fatalf("cypher missing Repository->File->Symbol anchor:\n%s", unscopedCypher)
	}
	if !strings.Contains(unscopedCypher, "f.relative_path IN $changed_paths") {
		t.Fatalf("cypher missing parameterized changed_paths predicate:\n%s", unscopedCypher)
	}
	if !strings.Contains(unscopedCypher, "LIMIT $symbol_scan_limit") {
		t.Fatalf("cypher missing bounded LIMIT:\n%s", unscopedCypher)
	}
	if strings.Contains(unscopedCypher, "repository:r1") || strings.Contains(unscopedCypher, "pkg/a.go") {
		t.Fatalf("cypher interpolated user input instead of parameters:\n%s", unscopedCypher)
	}
	if got := unscopedParams["repo_id"]; got != "repository:r1" {
		t.Fatalf("params[repo_id] = %v, want repository:r1", got)
	}

	scopedAccess := querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:r1"}}
	scopedCypher, scopedParams := BuildChangedFileSymbolsCypher("repository:r1", []string{"pkg/a.go"}, scopedAccess)
	if !strings.Contains(scopedCypher, "$allowed_repository_ids") {
		t.Fatalf("scoped cypher missing grant predicate:\n%s", scopedCypher)
	}
	if _, ok := scopedParams["allowed_repository_ids"]; !ok {
		t.Fatalf("scoped params missing allowed_repository_ids: %v", scopedParams)
	}
}

func TestBuildUpstreamCallersCypherClampsDepthAndBindsGrant(t *testing.T) {
	t.Parallel()

	access := querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:r1", "repository:r2"}}
	cypher, params := BuildUpstreamCallersCypher([]string{"sym-1"}, 99, 15, access)
	if !strings.Contains(cypher, "[rels:CALLS*1..6]") {
		t.Fatalf("cypher did not clamp max_depth to 6:\n%s", cypher)
	}
	if !strings.Contains(cypher, "all(node IN nodes(path) WHERE") {
		t.Fatalf("scoped upstream callers cypher missing path-wide grant predicate:\n%s", cypher)
	}
	if !strings.Contains(cypher, "CALL (target) {") {
		t.Fatalf("cypher missing scoped CALL (target) subquery:\n%s", cypher)
	}
	if !strings.Contains(cypher, "LIMIT $per_target_limit") {
		t.Fatalf("cypher missing bounded per_target_limit:\n%s", cypher)
	}
	if _, ok := params["per_target_limit"]; !ok {
		t.Fatalf("params missing per_target_limit: %v", params)
	}
	if _, ok := params["allowed_repository_ids"]; !ok {
		t.Fatalf("scoped params missing allowed_repository_ids: %v", params)
	}

	minDepthCypher, _ := BuildUpstreamCallersCypher([]string{"sym-1"}, 0, 15, querycontract.RepositoryAccessFilter{AllScopes: true})
	if !strings.Contains(minDepthCypher, "[rels:CALLS*1..1]") {
		t.Fatalf("cypher did not clamp depth <= 0 to 1:\n%s", minDepthCypher)
	}
}

func TestBuildAffectedServicesAndRepoMapCypherBounded(t *testing.T) {
	t.Parallel()

	access := querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{"repository:r1"}}
	svcCypher, svcParams := BuildAffectedServicesCypher([]string{"repository:r1"}, access)
	if !strings.Contains(svcCypher, "MATCH (r:Repository)-[:DEFINES]->(w:Workload)") || !strings.Contains(svcCypher, "$allowed_repository_ids") {
		t.Fatalf("affected services cypher missing anchor or grant:\n%s", svcCypher)
	}
	if _, ok := svcParams["service_limit"]; !ok {
		t.Fatalf("service_limit missing from params: %v", svcParams)
	}

	sumCypher, _ := BuildRepoMapSummaryCypher("repository:r1", access)
	if !strings.Contains(sumCypher, "MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)") || !strings.Contains(sumCypher, "$allowed_repository_ids") {
		t.Fatalf("repo map summary cypher invalid:\n%s", sumCypher)
	}

	symCypher, symParams := BuildRepoMapSymbolsCypher("repository:r1", access)
	if !strings.Contains(symCypher, "LIMIT $symbol_scan_limit") || !strings.Contains(symCypher, "$allowed_repository_ids") {
		t.Fatalf("repo map symbols cypher invalid:\n%s", symCypher)
	}
	if _, ok := symParams["symbol_scan_limit"]; !ok {
		t.Fatalf("symbol_scan_limit missing from params")
	}

	impCypher, impParams := BuildRepoMapImportsCypher("repository:r1", access)
	if !strings.Contains(impCypher, "-[rel:IMPORTS]->") || !strings.Contains(impCypher, "LIMIT $import_scan_limit") {
		t.Fatalf("repo map imports cypher invalid:\n%s", impCypher)
	}
	if _, ok := impParams["import_scan_limit"]; !ok {
		t.Fatalf("import_scan_limit missing from params")
	}
}
