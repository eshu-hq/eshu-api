// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// Repositories L6 story graph fakes plus mux builders (epic
// #69, repositories wave): the new graph arms the story
// serve issues on its read-model-cold paths, the story seed
// builders, and the story fail-order list. Every other story
// graph leg reuses an existing arm: the base row, the
// count/fallback arms, the context infrastructure,
// relationship, consumer, evidence-direction, endpoint, and
// related-source arms all serve the story's identical
// cyphers (the same pin functions issue them).

// repositoriesStoryFailOrder lists the L6 story leg
// fragments for the shared failure-injection order: the
// brand-new story legs only. The warm-only legs reuse the
// L5 fragments (already in the list); the shared legs reuse
// their own. They append after the base list
// (order-preserved), so a narrower leg still cannot shadow
// a shared table name and the degradation matrix keeps its
// per-leg isolation.
var repositoriesStoryFailOrder = []string{
	"target_facts.payload",
	"documentation_source_only_count",
	"documentation_finding",
	"support_source_only_count",
	"WITH correlated AS MATERIALIZED",
	"WITH linked AS MATERIALIZED",
	"work_item.external_link",
	"->>'run_id'",
	"SELECT DISTINCT repo.payload->>'name'",
	"count(DISTINCT entity_key)",
	"ORDER BY relative_path, start_line",
	"AS workload_name",
	"AS platform_type",
}

func init() {
	repositoriesFakeFailOrder = append(repositoriesFakeFailOrder, repositoriesStoryFailOrder...)
}

// queryStoryGraph dispatches the story's graph-fallback
// string-row cyphers to canned rows. It runs ahead of the
// shared and context arms because the platform string-row
// cypher anchors on the same DEFINES/INSTANCE_OF shapes the
// context count arms match. Workload and platform names come
// back in pin (ORDER BY) order; repos absent from the maps
// read no rows, so the pin falls back to the base row,
// exactly as in production. An unmatched story cypher
// reports handled=false so the shared arms keep their
// shape.
func (f *repositoriesFakeGraph) queryStoryGraph(cypher string, params map[string]any) ([]map[string]any, bool) {
	id := stringParam(params, "repo_id")
	switch {
	case strings.Contains(cypher, "AS workload_name"):
		names := append([]string(nil), f.storyWorkloads[id]...)
		sort.Strings(names)
		var out []map[string]any
		for _, name := range names {
			out = append(out, map[string]any{"workload_name": name})
		}
		return out, true
	case strings.Contains(cypher, "AS platform_type"):
		platforms := append([]string(nil), f.storyPlatforms[id]...)
		sort.Strings(platforms)
		var out []map[string]any
		for _, platform := range platforms {
			out = append(out, map[string]any{"platform_type": platform})
		}
		return out, true
	}
	return nil, false
}

// repositoriesStoryGraph builds the shaped graph for the L6
// corpora: the L3 graph plus the coverage counts, the L5
// context count worlds, and the story string-row worlds,
// over repos plus extra graph rows (the cap seeds'
// repo-storyrows, repo-storycap, and artifact-budget repos).
func repositoriesStoryGraph(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) *repositoriesFakeGraph {
	t.Helper()
	fake := repositoriesContentGraph(t, extra...)
	fake.setGraphCoverageFromSeed(seed)
	fake.workloadCounts = map[string]int64{"repo-current": 2, "repo-billing": 1}
	fake.platformCounts = map[string]int64{"repo-current": 1}
	fake.runtimeDecls = map[string][][]any{
		"repo-current": {{"go", int64(2), int64(2), int64(1)}},
	}
	fake.endpointCounts = map[string]int64{"repo-current": 1}
	fake.apiEndpoints = map[string][]map[string]any{
		"repo-current": {{
			"endpoint_id": "ep-1", "path": "/api/things",
			"methods":         []any{"GET"},
			"operation_ids":   []any{"getThing"},
			"source_kinds":    []any{"framework:fastapi"},
			"source_paths":    []any{"api.py"},
			"spec_versions":   []any{"3.1"},
			"api_versions":    []any{"v1"},
			"evidence_source": "graph",
			"workload_id":     "wl-1", "workload_name": "Things",
		}},
	}
	fake.storyWorkloads = map[string][]string{
		"repo-current": {"api", "web"},
		"repo-billing": {"billing"},
	}
	fake.storyPlatforms = map[string][]string{
		"repo-current": {"platform-1", "platform-2"},
		"repo-billing": {"platform-1"},
	}
	return fake
}

// repositoriesStoryMux builds the pinned library mux over
// the L6 story seed and the shaped story graph.
func repositoriesStoryMux(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) http.Handler {
	t.Helper()
	fake := repositoriesStoryGraph(t, seed, extra...)
	return repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
}

// repositoriesStoryGraphRow is one canned graph repository
// row for the story cap seeds, shaped exactly like the L1
// canned rows (the base-row arm serves these keys).
func repositoriesStoryGraphRow(id, name, slug string) map[string]any {
	return map[string]any{
		"id":              id,
		"name":            name,
		"path":            "/srv/" + slug,
		"local_path":      "/srv/" + slug,
		"remote_url":      "https://example.com/" + slug,
		"repo_slug":       slug,
		"has_remote":      true,
		"evidence_source": "projector/canonical",
	}
}

// repositoriesStoryRowsSeed is the 500-row truncation
// world: a read-model-cold repository with 501 workload
// names, so the story string-row read lands past its 500
// bound and caps in Go with the story_rows_truncated
// disclosure. The repository carries one platform, no
// entities, no files, and no read-model rows: every other
// panel stays empty while the string window clips.
func repositoriesStoryRowsSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	seed.files = map[string][][]any{}
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	seed.entityRows = map[string][][]any{}
	return seed
}

// repositoriesStoryRowsGraphRow is the graph row for the
// story-rows cap repo, plus its 501 workload names: 500
// zero-padded names sorting first and one last name, so the
// pin's ORDER BY + limit+1 serves the first 500 and reports
// truncation.
func repositoriesStoryRowsGraph() ([]map[string]any, map[string][]string) {
	row := repositoriesStoryGraphRow("repo-storyrows", "Rows Svc", "acme/rows")
	names := make([]string, 0, 501)
	for i := 0; i < 500; i++ {
		names = append(names, fmt.Sprintf("wl-%03d", i))
	}
	names = append(names, "wl-last")
	return []map[string]any{row}, map[string][]string{"repo-storyrows": names}
}
