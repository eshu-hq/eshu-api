// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"sort"
	"testing"
	"time"
)

// Repositories L5 mixed canned world (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L5): the
// L4 content-B world plus the rows the context serve reads.
// The fake content reader answers the context's content legs
// from these maps; the fake graph answers the auxiliary
// panels (relationships, consumers, counts, runtime,
// deployment evidence) with real rows derived from the
// shaped edge world, while the Postgres read-model legs
// (resolved_relationships, deployment-evidence read model,
// scope lookup) stay an honest cold empty world, so the
// handler exercises its graph fallbacks exactly as the pin
// does on a cold read model. The L4 corpora never run over
// this seed, so the extra rows cannot move L4 bytes.

// repositoriesContextSeed is the canned PG world behind the
// shaped graph for the L5 corpora: every L4 row plus the
// file rows the file window and hydration legs read
// (docker-compose, workflow, and Dockerfile candidates),
// the content_entities rows the entry-points and
// infrastructure legs read, and the manifest dependency
// facts the delta-overlay snapshot serves.
func repositoriesContextSeed() *repositoriesPGSeed {
	seed := repositoriesContentBSeed()
	addFile := func(repo, path, sha, content, lang string) {
		seed.files[repo] = append(seed.files[repo], []any{
			repo, path, sha, content, "hash-" + path, int64(10), lang, "",
		})
	}
	// Deployment-artifact candidates: the compose and workflow
	// files carry real bytes (parsed into real deployment
	// artifacts — the service needs a signal-bearing field or
	// the pin's parser drops it), while the Dockerfile stays
	// content-less so the hydration leg issues a genuine
	// GetFileContent read for it (and drops the empty
	// hydration).
	addFile("repo-current", "docker-compose.yml", repositoriesContentCurSHA, "services:\n  web:\n    image: acme/web:latest\n    ports:\n      - \"8080:80\"\n", "yaml")
	addFile("repo-current", ".github/workflows/ci.yml", repositoriesContentCurSHA, "on: [push]\njobs:\n  build:\n    runs-on: ubuntu-latest\n", "yaml")
	addFile("repo-current", "Dockerfile", repositoriesContentCurSHA, "", "dockerfile")

	// Rebuild the coverage aggregates over the extended file
	// set, exactly like the L4 seed builder does.
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	for repo, rows := range seed.files {
		seed.fileCount[repo] = int64(len(rows))
		counts := map[string]int64{}
		for _, row := range rows {
			lang, _ := row[6].(string)
			counts[lang]++
		}
		var buckets [][]any
		for lang, n := range counts {
			buckets = append(buckets, []any{lang, n})
		}
		sort.Slice(buckets, func(i, j int) bool {
			ni := buckets[i][1].(int64)
			nj := buckets[j][1].(int64)
			if ni != nj {
				return ni > nj
			}
			return buckets[i][0].(string) < buckets[j][0].(string)
		})
		seed.fileLanguages[repo] = buckets
	}

	// content_entities rows: entry-point functions plus one
	// row per infrastructure type the panel classifies. Rows
	// are (entity_id, relative_path, entity_type,
	// entity_name, start_line, end_line, language,
	// source_cache, metadata JSON); the fake projects the
	// repo id from the query argument. The rows sit
	// deliberately out of pin order (entry-points pin order
	// is (entity_name, relative_path), so handler sorts
	// first; the type read pins (relative_path, start_line,
	// entity_id), so the yaml sorts first): the served order
	// must come from the fake's pin-order sort, never from
	// the seed arrangement.
	seed.contextEntities = map[string][][]any{
		"repo-current": {
			{"e-main", "cmd/api/main.go", "Function", "main", int64(10), int64(20), "go", "", `{"kind":"func"}`},
			{"e-handler", "cmd/api/server.go", "Function", "handler", int64(5), int64(15), "go", "", `{"kind":"func"}`},
			{"e-tf", "infra/main.tf", "TerraformResource", "aws_instance.web", int64(1), int64(30), "hcl", "", `{"source":"hashicorp/aws"}`},
			{"e-deploy", "deploy/k8s.yaml", "K8sResource", "web", int64(1), int64(40), "yaml", "", `{"kind":"Deployment"}`},
		},
	}

	// Manifest dependency facts: (fact_id, generation_id,
	// fact_kind, stable_key, schema_version, collector_kind,
	// fencing_token, source_confidence, source_system,
	// source_fact_key, source_uri, source_record_id,
	// observed_at, is_tombstone, payload JSON). repo-current
	// carries one runtime fact and one dev fact, so the
	// include_dev_dependencies flag changes the panel;
	// every other repo carries none (empty section, unknown
	// scope). The rows sit deliberately out of pin order
	// (the pin merges in (observed_at, fact_id) order, so
	// lodash serves first): the served order must come from
	// the fake's pin-order sort, never from the seed
	// arrangement.
	obs := seed.built.Add(-30 * time.Minute)
	seed.manifestFacts = map[string][][]any{
		"repo-current": {
			{
				"fact-eslint", "gen-1", "content_entity", "npm:eslint", "v1", "git", int64(7), "high", "git", "key-eslint", "", "", obs.Add(time.Minute), false,
				`{"entity_name":"eslint","relative_path":"package.json","entity_metadata":{"package_manager":"npm","version":"^8.0.0","development_dependency":true}}`,
			},
			{
				"fact-lodash", "gen-1", "content_entity", "npm:lodash", "v1", "git", int64(7), "high", "git", "key-lodash", "", "", obs, false,
				`{"entity_name":"lodash","relative_path":"package.json","entity_metadata":{"package_manager":"npm","version":"^4.17.21"}}`,
			},
		},
	}
	seed.manifestFresh = map[string][3]any{
		"repo-current": {"gen-1", "active", seed.built.Add(-time.Hour)},
	}
	return seed
}

// repositoriesContextGraph builds the shaped graph for the L5
// corpora: the L3 graph plus the coverage counts and the
// context count/runtime worlds, over repos plus extra graph
// rows (the cap seed's repo-huge).
func repositoriesContextGraph(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) *repositoriesFakeGraph {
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
	return fake
}

// repositoriesContextMux builds the pinned library mux over
// the L5 seed and the shaped context graph.
func repositoriesContextMux(t *testing.T, seed *repositoriesPGSeed, extra ...map[string]any) http.Handler {
	t.Helper()
	fake := repositoriesContextGraph(t, seed, extra...)
	return repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake)
}

// repositoriesContextCapSeed is the 5000-file window boundary
// world: one repository with 50001 indexed files (50000 go
// plus one python sorting last), so the context file window
// truncates at exactly 5000 with the truncated reason. The
// repository carries no entities, no manifest facts, and no
// refs: those panels stay empty while the window leg clips.
func repositoriesContextCapSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	rows := make([][]any, 0, treeCapFileCount+1)
	for i := 0; i < treeCapFileCount; i++ {
		rows = append(rows, []any{
			"repo-huge", fmt.Sprintf("pkg/f%05d.go", i),
			repositoriesContentHugeSHA, "", "hash", int64(10), "go", "",
		})
	}
	rows = append(rows, []any{
		"repo-huge", "zzz/last.py",
		repositoriesContentHugeSHA, "", "hash", int64(10), "python", "",
	})
	seed.files = map[string][][]any{"repo-huge": rows}
	seed.fileCount = map[string]int64{"repo-huge": int64(len(rows))}
	seed.fileLanguages = map[string][][]any{
		"repo-huge": {{"go", int64(treeCapFileCount)}, {"python", int64(1)}},
	}
	idx := seed.built.Add(-1 * time.Hour)
	seed.fileIndexedAt = map[string]any{"repo-huge": idx}
	return seed
}
