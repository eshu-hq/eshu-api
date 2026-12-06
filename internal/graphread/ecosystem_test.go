// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestQueryRunner_ForEcosystemLane pins the ecosystem lane derivation
// (#219 GET /api/v0/ecosystem/overview, #407 POST
// /api/v0/ecosystem/graph-summary): fixed span name, raw caller-deadline
// policy, nil receiver handling, non-mutation of the base runner, and
// slot-semaphore sharing with the source's other runners.
func TestQueryRunner_ForEcosystemLane(t *testing.T) {
	t.Parallel()

	if EcosystemSpanName != "graphread.ecosystem_query" {
		t.Fatalf("EcosystemSpanName = %q", EcosystemSpanName)
	}
	var nilRunner *QueryRunner
	if got := nilRunner.ForEcosystemLane(); got != nil {
		t.Fatalf("nil ForEcosystemLane = %v, want nil", got)
	}

	fake := &fakeFactory{rows: []map[string]any{{"c": int64(3)}}}
	base := newTestQueryRunner(t, fake)
	eco := base.ForEcosystemLane()
	if eco == base {
		t.Fatal("ForEcosystemLane must return a derived copy, not mutate base")
	}
	if !eco.callerDeadlineRaw || base.callerDeadlineRaw {
		t.Fatalf("callerDeadlineRaw = (eco %v, base %v), want (true, false)", eco.callerDeadlineRaw, base.callerDeadlineRaw)
	}

	ctx, rec := withRecorder(context.Background())
	if _, err := eco.Run(ctx, "MATCH (r:Repository) RETURN count(r) AS c", nil); err != nil {
		t.Fatalf("eco Run: %v", err)
	}
	if _, err := base.Run(ctx, "MATCH (r:Repository) RETURN count(r) AS c", nil); err != nil {
		t.Fatalf("base Run: %v", err)
	}
	spans := rec.Snapshot()
	if len(spans) != 2 {
		t.Fatalf("spans = %v, want two", spans)
	}
	if spans[0].Name != EcosystemSpanName || spans[0].System != "neo4j" || spans[0].Operation != "read" {
		t.Errorf("eco span = %+v, want neo4j read %q", spans[0], EcosystemSpanName)
	}
	if spans[1].Name != ImpactSpanName {
		t.Errorf("base span = %+v, want %q unchanged", spans[1], ImpactSpanName)
	}

	// Caller-deadline policy: expired plain caller deadline returns raw
	// context.DeadlineExceeded (not bridged CoreGraphError).
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := eco.Run(expiredCtx, "MATCH (r:Repository) RETURN count(r) AS c", nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired caller err = %v, want context.DeadlineExceeded", err)
	}
	var coreErr *CoreGraphError
	if errors.As(err, &coreErr) {
		t.Fatalf("expired caller err = %T (%v), want raw caller deadline, not CoreGraphError", err, err)
	}

	// Shared slots semaphore: when impact holds the only slot, eco waits
	// and serves once the slot is released.
	blockFake := &fakeFactory{block: make(chan struct{}), entered: make(chan struct{}, 2)}
	src, err := NewSource(blockFake, smallConfig(t))
	if err != nil {
		t.Fatalf("NewSource: %v", err)
	}
	impact := src.QueryRunner()
	ecoShared := impact.ForEcosystemLane()
	done := holdSlot(t, blockFake, impact)
	waited := make(chan error, 1)
	go func() {
		_, runErr := ecoShared.Run(context.Background(), "MATCH (r:Repository) RETURN count(r) AS c", nil)
		waited <- runErr
	}()
	time.Sleep(40 * time.Millisecond)
	select {
	case runErr := <-waited:
		t.Fatalf("ecosystem call returned %v while impact held the shared slot, want waiting", runErr)
	default:
	}
	close(blockFake.block)
	if runErr := <-done; runErr != nil {
		t.Fatalf("impact run: %v", runErr)
	}
	if runErr := <-waited; runErr != nil {
		t.Fatalf("ecosystem run after release: %v", runErr)
	}
}

// TestWriteFindings_EcosystemTemplatesAndCallBindingGuard pins that all
// 16 read-only ecosystem Cypher templates pass WriteFindings with zero
// findings while adversarial CALL procedure shapes remain refused.
func TestWriteFindings_EcosystemTemplatesAndCallBindingGuard(t *testing.T) {
	t.Parallel()

	templates := []struct {
		name   string
		cypher string
	}{
		// 1-4: GET /api/v0/ecosystem/overview (and ecosystem-wide graph-summary)
		{"overview repo_count", "MATCH (r:Repository) RETURN count(r) AS c"},
		{"overview workload_count", "MATCH (w:Workload) RETURN count(w) AS c"},
		{"overview platform_count", "MATCH (p:Platform) RETURN count(p) AS c"},
		{"overview instance_count", "MATCH (i:WorkloadInstance) RETURN count(i) AS c"},
		// 5-9: POST /api/v0/ecosystem/graph-summary key_relationships
		{"summary rel CALLS", "MATCH (repo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(:File)-[:CONTAINS]->(src)-[r:CALLS]->()\nRETURN count(r) AS count"},
		{"summary rel IMPORTS", "MATCH (repo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)-[r:IMPORTS]->()\nRETURN count(r) AS count"},
		{"summary rel INHERITS", "MATCH (repo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(:File)-[:CONTAINS]->(src)-[r:INHERITS]->()\nRETURN count(r) AS count"},
		{"summary rel OVERRIDES", "MATCH (repo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(:File)-[:CONTAINS]->(src)-[r:OVERRIDES]->()\nRETURN count(r) AS count"},
		{"summary rel REFERENCES", "MATCH (repo:Repository {id: $repo_id})-[:REPO_CONTAINS]->(:File)-[:CONTAINS]->(src)-[r:REFERENCES]->()\nRETURN count(r) AS count"},
		// 10-13: POST /api/v0/ecosystem/graph-summary repo ecosystem_map
		{"summary repo file_count", "MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)\nRETURN count(DISTINCT f) AS count"},
		{"summary repo workload_count", "MATCH (r:Repository {id: $repo_id})-[:DEFINES]->(w:Workload)\nRETURN count(DISTINCT w) AS count"},
		{"summary repo platform_count", "MATCH (r:Repository {id: $repo_id})-[:DEFINES]->(w:Workload)\nMATCH (w)<-[:INSTANCE_OF]-(i:WorkloadInstance)\nMATCH (i)-[:RUNS_ON]->(p:Platform)\nRETURN count(DISTINCT p) AS count"},
		{"summary repo dependency_count", "MATCH (r:Repository {id: $repo_id})-[rel:DEPENDS_ON|USES_MODULE|DEPLOYS_FROM|DISCOVERS_CONFIG_IN|PROVISIONS_DEPENDENCY_FOR|READS_CONFIG_FROM|RUNS_ON|CORRELATES_DEPLOYABLE_UNIT]->(dep:Repository)\nRETURN count(DISTINCT dep) AS count"},
		// 14: POST /api/v0/ecosystem/graph-summary repo languages
		{"summary repo languages", "MATCH (r:Repository {id: $repo_id})-[:REPO_CONTAINS]->(f:File)\nWHERE f.language IS NOT NULL\nRETURN f.language AS language, count(DISTINCT f) AS file_count\nORDER BY file_count DESC"},
		// 15: POST /api/v0/ecosystem/graph-summary Neo4j degree ranking
		{"summary neo4j degree", `MATCH (source:Function {repo_id: $repo_id})-[call:CALLS]->(target:Function {repo_id: $repo_id})
WITH source, target LIMIT $edge_scan_limit
WITH count(*) AS raw_edges,
     sum(CASE WHEN source.uid IS NULL OR source.uid = '' OR target.uid IS NULL OR target.uid = '' THEN 1 ELSE 0 END) AS invalid_uid_edges,
     collect(DISTINCT [source,target]) AS pairs
UNWIND CASE WHEN size(pairs) = 0 THEN [[null,null]] ELSE pairs END AS pair
WITH raw_edges, invalid_uid_edges, pair[0] AS source, pair[1] AS target
UNWIND CASE WHEN source IS NULL THEN [{n:null,incoming:0,outgoing:0}]
            ELSE [{n:source,incoming:0,outgoing:1},{n:target,incoming:1,outgoing:0}] END AS e
WITH raw_edges, invalid_uid_edges, e.n AS n,
     sum(e.incoming) AS incoming, sum(e.outgoing) AS outgoing
WITH raw_edges, invalid_uid_edges, n, incoming, outgoing,
     incoming+outgoing AS total_degree
RETURN raw_edges, invalid_uid_edges,
       coalesce(n.id,n.uid) AS function_id,
       coalesce(n.name,'') AS function_name,
       coalesce(n.relative_path,'') AS file_path,
       n.uid AS function_key, incoming, outgoing, total_degree
ORDER BY total_degree DESC, incoming DESC, outgoing DESC,
         file_path, coalesce(n.start_line,0), function_name, function_id, function_key
LIMIT $rank_limit`},
		// 16: POST /api/v0/ecosystem/graph-summary raw CALLS edge pass fallback
		{"summary raw calls fallback", `MATCH (source:Function {repo_id: $repo_id})-[call:CALLS]->(target:Function {repo_id: $repo_id})
RETURN source.uid AS source_uid,
       coalesce(source.id, source.uid) AS source_id,
       source.relative_path AS source_path,
       source.language AS source_language,
       source.name AS source_name,
       source.start_line AS source_start_line,
       source.end_line AS source_end_line,
       target.uid AS target_uid,
       coalesce(target.id, target.uid) AS target_id,
       target.relative_path AS target_path,
       target.language AS target_language,
       target.name AS target_name,
       target.start_line AS target_start_line,
       target.end_line AS target_end_line
LIMIT $edge_scan_limit`},
	}

	if len(templates) != 16 {
		t.Fatalf("template count = %d, want 16", len(templates))
	}
	for _, tc := range templates {
		if findings := WriteFindings(tc.cypher); len(findings) != 0 {
			t.Errorf("%s: WriteFindings = %v, want none", tc.name, findings)
		}
	}

	// Whitespace-padded relationship binding still passes.
	if findings := WriteFindings("MATCH (a)-[ call : CALLS ]->(b) RETURN a"); len(findings) != 0 {
		t.Errorf("whitespace-padded [ call : CALLS ] = %v, want none", findings)
	}

	// Adversarial CALL and bare-CR comment shapes must stay refused.
	for name, stmt := range map[string]string{
		"rel binding followed by proc call": "MATCH (a)-[call:CALLS]->(b) CALL db.labels() RETURN a",
		"bracketed proc call without colon": "[CALL db.labels()]",
		"dotted call before colon":          "[call.x:1]",
		"leading call with colon":           "CALL :proc()",
		"trailing call at end":              "MATCH (a) CALL",
		"map key call without bracket":      "RETURN {call: 1}",
		"bare CR comment then CREATE":       "MATCH (n) // c\rCREATE (m)",
		"bare CR comment then CALL":         "MATCH (n) // c\rCALL db.labels()",
	} {
		if findings := WriteFindings(stmt); len(findings) == 0 {
			t.Errorf("%s (%q): WriteFindings = nil, want refusal", name, stmt)
		}
	}
}
