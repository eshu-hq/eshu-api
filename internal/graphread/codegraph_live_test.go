// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/internal/query/codequery/codegraph"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

type fixedCodeGraphFreshness struct {
	ts time.Time
}

func (f fixedCodeGraphFreshness) RepositoryFilesLastIndexedAt(context.Context, string) (time.Time, error) {
	return f.ts, nil
}

// TestLiveCodeGraphCypherProof runs all six Cypher statements emitted by
// internal/query/codequery/codegraph (changed-file symbols, Neo4j 5.23+ scoped
// CALL (target) upstream callers, affected workload services, repo-map summary,
// repo-map symbols with scoped CALL (e) degree subqueries, and repo-map
// imports) through the production write-token scanner and AccessModeRead
// graphread.QueryRunner against Community Neo4j.
func TestLiveCodeGraphCypherProof(t *testing.T) {
	uri := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if uri == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: codegraph live Cypher proof needs a local neo4j container")
	}
	user, pass, database := liveCredentials()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw driver: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		_ = raw.Close(closeCtx)
	})

	cfg, enabled, err := LoadConfig(envMap(map[string]string{
		EnvURI: uri, EnvUsername: user, EnvPassword: pass, EnvDatabase: database,
	}), "neo4j")
	if err != nil || !enabled {
		t.Fatalf("LoadConfig: (%v, %v)", enabled, err)
	}
	src, err := OpenSource(cfg)
	if err != nil {
		t.Fatalf("OpenSource: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		_ = src.Close(closeCtx)
	})

	suffix := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UTC().UnixNano())
	repoA := "repository:live-cg-a-" + suffix
	repoB := "repository:live-cg-b-" + suffix
	uidCore := "live-cg-core-" + suffix
	uidCaller := "live-cg-caller-" + suffix
	uidTest := "live-cg-test-" + suffix
	svcName := "live-cg-svc-" + suffix

	liveExec(ctx, t, raw, database, `
CREATE (ra:Repository {id: $repoA})
CREATE (rb:Repository {id: $repoB})
CREATE (fa:File {relative_path: 'pkg/core/core.go', language: 'go'})
CREATE (ft:File {relative_path: 'pkg/core/core_test.go', language: 'go'})
CREATE (fb:File {relative_path: 'pkg/api/handler.go', language: 'go'})
CREATE (mod:Module {name: 'pkg/core'})
CREATE (fnCore:Function {
  uid: $uidCore, name: 'Compute', qualified_name: 'pkg/core.Compute',
  language: 'go', start_line: 10, end_line: 30, repo_id: $repoA,
  module_path: 'pkg/core', extractor: 'go_ast', exported: true, is_test: false
})
CREATE (fnTest:Function {
  uid: $uidTest, name: 'TestCompute', qualified_name: 'pkg/core.TestCompute',
  language: 'go', start_line: 1, end_line: 15, repo_id: $repoA,
  module_path: 'pkg/core', extractor: 'go_ast', exported: true, is_test: true
})
CREATE (fnCaller:Function {
  uid: $uidCaller, name: 'Handle', qualified_name: 'pkg/api.Handle',
  language: 'go', start_line: 5, end_line: 25, repo_id: $repoB,
  module_path: 'pkg/api', extractor: 'go_ast', exported: true, is_test: false
})
CREATE (wl:Workload {name: $svcName})
CREATE (ra)-[:REPO_CONTAINS]->(fa)
CREATE (ra)-[:REPO_CONTAINS]->(ft)
CREATE (rb)-[:REPO_CONTAINS]->(fb)
CREATE (fa)-[:CONTAINS]->(fnCore)
CREATE (ft)-[:CONTAINS]->(fnTest)
CREATE (fb)-[:CONTAINS]->(fnCaller)
CREATE (fnCaller)-[:CALLS {resolution_method: 'scip', line_number: 12}]->(fnCore)
CREATE (fnTest)-[:CALLS {resolution_method: 'same_file', line_number: 6}]->(fnCore)
CREATE (fb)-[:IMPORTS]->(mod)
CREATE (rb)-[:DEFINES]->(wl)`, map[string]any{
		"repoA":     repoA,
		"repoB":     repoB,
		"uidCore":   uidCore,
		"uidCaller": uidCaller,
		"uidTest":   uidTest,
		"svcName":   svcName,
	})
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanCancel()
		liveExec(cleanCtx, t, raw, database, `
MATCH (r:Repository) WHERE r.id IN [$repoA, $repoB]
OPTIONAL MATCH (r)-[:REPO_CONTAINS]->(f:File)
OPTIONAL MATCH (f)-[:CONTAINS]->(e)
OPTIONAL MATCH (f)-[:IMPORTS]->(m:Module)
OPTIONAL MATCH (r)-[:DEFINES]->(w:Workload)
DETACH DELETE e, f, m, w, r`, map[string]any{"repoA": repoA, "repoB": repoB})
	})

	deps := codegraph.Dependencies{
		Graph:     src.QueryRunner(),
		Freshness: fixedCodeGraphFreshness{ts: time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC)},
		Profile:   querycontract.ProfileProduction,
		Access:    querycontract.RepositoryAccessFilter{AllowedRepositoryIDs: []string{repoA, repoB}},
	}

	t.Run("detect_changes executes all Cypher queries under AccessModeRead", func(t *testing.T) {
		res, err := codegraph.DetectChanges(ctx, deps, sdkcg.DetectChangesRequest{
			RepoID:   repoA,
			MaxDepth: 3,
			ChangedFiles: []sdkcg.ChangedFile{
				{Path: "pkg/core/core.go", Status: sdkcg.FileStatusModified, Ranges: []sdkcg.LineRange{{Start: 12, End: 20}}},
			},
		})
		if err != nil {
			t.Fatalf("DetectChanges() error = %v", err)
		}
		if res.Data.Summary.ChangedSymbolsCount != 1 || res.Data.Summary.TotalCallersCount != 1 {
			t.Fatalf("summary = %+v, want 1 changed symbol and 1 non-test caller", res.Data.Summary)
		}
		if len(res.Data.AffectedServices) != 1 || res.Data.AffectedServices[0] != svcName {
			t.Fatalf("affected_services = %v, want [%s]", res.Data.AffectedServices, svcName)
		}
		if len(res.Data.AffectedTests) != 1 || res.Data.AffectedTests[0].Path != "pkg/core/core_test.go" {
			t.Fatalf("affected_tests = %+v, want [pkg/core/core_test.go]", res.Data.AffectedTests)
		}
		if res.Truth.Level != querycontract.TruthLevelExact || res.Truth.Freshness.State != querycontract.FreshnessFresh {
			t.Fatalf("truth = %+v, want exact/fresh", res.Truth)
		}
	})

	t.Run("get_repo_map executes summary, scoped degree, and import Cypher queries under AccessModeRead", func(t *testing.T) {
		res, err := codegraph.RepoMap(ctx, deps, sdkcg.RepoMapRequest{
			RepoID:      repoA,
			MaxHubs:     10,
			MaxClusters: 10,
			MaxBytes:    6000,
		})
		if err != nil {
			t.Fatalf("RepoMap() error = %v", err)
		}
		if res.Data.FileCount != 2 || res.Data.NodeCount != 2 {
			t.Fatalf("counts = files:%d nodes:%d, want 2/2", res.Data.FileCount, res.Data.NodeCount)
		}
		if len(res.Data.Hubs) != 2 || res.Data.Hubs[0].UID != uidCore || res.Data.Hubs[0].InDegree != 1 {
			t.Fatalf("hubs = %+v, want Compute (in_degree=1 within repoA) first", res.Data.Hubs)
		}
		if res.Data.ByteSize <= 0 || res.Data.ByteSize > 6000 {
			t.Fatalf("byte_size = %d, want in (0, 6000]", res.Data.ByteSize)
		}
	})
}
