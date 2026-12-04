// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// IaC scanner corpus (census docs/decisions/iac-census.md "Cypher
// (resources only)"): drive GET /api/v0/iac/resources through the
// pinned library for each closed kind, over the read model ready and
// not ready, and assert every statement the real handler rendered scans
// zero-finding under the production write-token scanner. The three label
// renderings (TerraformResource, TerraformModule, TerraformDataSource)
// must all be recorded, so a kind that stops rendering fails here. No
// Cypher is hand-copied: statements enter only by being recorded.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestIaCResourcesCypherJoinsTheScannerCorpus records and scans every
// resources rendering.
func TestIaCResourcesCypherJoinsTheScannerCorpus(t *testing.T) {
	t.Parallel()

	labels := map[string]bool{}
	recorded := 0
	for _, ready := range []bool{true, false} {
		fake := iacSeed()
		fake.ready = ready
		graph := &iacGraphFake{}
		_, handler, _, _ := iacServer(t, iacSeededMux(t, fake, graph), true, true)
		for _, query := range []string{
			"?limit=10", "?kind=module&limit=10", "?kind=data-source&limit=10",
			"?q=bucket&type=aws_s3_bucket&provider=aws&repository=repo-1&limit=1",
			"?after_name=a&after_id=b&include_facets=true&limit=200",
		} {
			in := iacRequest{"resources" + query, http.MethodGet, iacResourcesPath + query, ""}
			if rec := serveIaC(handler, in, "", nil); rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %q, want 200", in.name, rec.Code, rec.Body.String())
			}
		}
		for _, stmt := range graph.statements() {
			recorded++
			if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
				t.Errorf("statement scans %v:\n%s", findings, stmt)
			}
			if !strings.HasPrefix(stmt, "MATCH (n:") {
				t.Errorf("statement is not a bounded MATCH read:\n%s", stmt)
			}
			for _, label := range []string{"TerraformResource", "TerraformModule", "TerraformDataSource"} {
				if strings.HasPrefix(stmt, "MATCH (n:"+label+")") {
					labels[label] = true
				}
			}
		}
	}
	if recorded < 10 {
		t.Fatalf("recorded %d statements, want at least one per probe (10)", recorded)
	}
	for _, label := range []string{"TerraformResource", "TerraformModule", "TerraformDataSource"} {
		if !labels[label] {
			t.Errorf("no %s rendering recorded: the corpus misses a kind", label)
		}
	}
}
