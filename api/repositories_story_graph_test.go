// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"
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
	"DISTINCT w.name AS workload_name",
	"DISTINCT p.type AS platform_type",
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
	case strings.Contains(cypher, "DISTINCT w.name AS workload_name"):
		names := append([]string(nil), f.storyWorkloads[id]...)
		sort.Strings(names)
		var out []map[string]any
		for _, name := range names {
			out = append(out, map[string]any{"workload_name": name})
		}
		return out, true
	case strings.Contains(cypher, "DISTINCT p.type AS platform_type"):
		platforms := append([]string(nil), f.storyPlatforms[id]...)
		sort.Strings(platforms)
		var out []map[string]any
		for _, platform := range platforms {
			out = append(out, map[string]any{"platform_type": platform})
		}
		return out, true
	case strings.Contains(cypher, "AS cloud_uid") || strings.Contains(cypher, "AS state_uid") || strings.Contains(cypher, "AS dns_uid"):
		// #12222/#12368 deployed-infrastructure story summary Cypher legs.
		return nil, true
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
	// Read-model-cold world: the story world is attached but
	// empty, so the warm-only legs fall through to the cold
	// arms while the brand-new legs claim their empty rows.
	seed.story = &repositoriesStoryWorld{}
	return seed
}

// repositoriesStoryCapSeed is the entity/file sentinel
// world: one repository with exactly 5000 files and 5000
// entities (complete, no truncation disclosed) and one with
// 5001 of each (both sentinel rows land past the bound and
// clip with the semantic and file-window reasons). Both
// carry coverage aggregates so only the sentinel windows
// clip, and both stay read-model-cold so the graph string
// rows serve the summary.
func repositoriesStoryCapSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	if seed.files == nil {
		seed.files = map[string][][]any{}
	}
	if seed.fileCount == nil {
		seed.fileCount = map[string]int64{}
	}
	if seed.fileLanguages == nil {
		seed.fileLanguages = map[string][][]any{}
	}
	if seed.fileIndexedAt == nil {
		seed.fileIndexedAt = map[string]any{}
	}
	if seed.entityRows == nil {
		seed.entityRows = map[string][][]any{}
	}
	idx := seed.built.Add(-1 * time.Hour)
	mkFiles := func(repo string, n int) {
		rows := make([][]any, 0, n)
		for i := 0; i < n; i++ {
			rows = append(rows, []any{
				repo, fmt.Sprintf("pkg/f%05d.go", i),
				repositoriesContentCurSHA, "", "hash", int64(10), "go", "",
			})
		}
		seed.files[repo] = rows
		seed.fileCount[repo] = int64(n)
		seed.fileLanguages[repo] = [][]any{{"go", int64(n)}}
		seed.fileIndexedAt[repo] = idx
		ents := make([][]any, 0, n)
		for i := 0; i < n; i++ {
			ents = append(ents, []any{
				fmt.Sprintf("e-%05d", i), fmt.Sprintf("pkg/f%05d.go", i),
				"Function", fmt.Sprintf("fn%05d", i),
				int64(10), int64(20), "go", "", `{"kind":"func"}`,
			})
		}
		if seed.contextEntities == nil {
			seed.contextEntities = map[string][][]any{}
		}
		seed.contextEntities[repo] = ents
		seed.entityRows[repo] = [][]any{{"function", int64(n), idx}}
	}
	mkFiles("repo-capfull", 5000)
	mkFiles("repo-capover", 5001)
	// Read-model-cold worlds (see repositoriesStoryRowsSeed).
	seed.story = &repositoriesStoryWorld{}
	return seed
}

// repositoriesStoryBudgetSeed is the candidate-budget bite
// world: an anchor plus two related repositories whose
// compose files exceed the 12,000-candidate hydration
// budget, so the load discloses the budget-reached reason,
// and the second related repository's list lands past the
// 5,000-file window, so its candidates past the window stay
// unknown. All three carry coverage aggregates and stay
// read-model-cold.
func repositoriesStoryBudgetSeed(anchorFiles, rel1Files, rel2Files int) *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	seed.files = map[string][][]any{}
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	seed.entityRows = map[string][][]any{}
	if seed.fileIndexedAt == nil {
		seed.fileIndexedAt = map[string]any{}
	}
	idx := seed.built.Add(-1 * time.Hour)
	compose := func(repo string, n int) {
		rows := make([][]any, 0, n)
		for i := 0; i < n; i++ {
			rows = append(rows, []any{
				// Content-less candidates: the store holds no
				// content, so every candidate needs hydration
				// and the request blows past the 12,000
				// budget. Real content would skip hydration
				// entirely and never bite.
				repo, fmt.Sprintf("deploy/svc-%05d/docker-compose.yml", i),
				repositoriesContentCurSHA, "", "hash", int64(10), "yaml", "",
			})
		}
		seed.files[repo] = rows
		seed.fileCount[repo] = int64(n)
		seed.fileLanguages[repo] = [][]any{{"yaml", int64(n)}}
		seed.fileIndexedAt[repo] = idx
	}
	compose("repo-budget", anchorFiles)
	compose("repo-budget-rel1", rel1Files)
	compose("repo-budget-rel2", rel2Files)
	// Read-model-cold worlds (see repositoriesStoryRowsSeed).
	seed.story = &repositoriesStoryWorld{}
	return seed
}

// repositoriesStoryBudgetGraph wires graph rows, one
// workload each, and the anchor→related edges for the
// budget world.
func repositoriesStoryBudgetGraph() ([]map[string]any, [][2]string) {
	rows := []map[string]any{
		repositoriesStoryGraphRow("repo-budget", "Budget Svc", "acme/budget"),
		repositoriesStoryGraphRow("repo-budget-rel1", "Budget Rel1", "acme/budget-rel1"),
		repositoriesStoryGraphRow("repo-budget-rel2", "Budget Rel2", "acme/budget-rel2"),
	}
	return rows, [][2]string{
		{"repo-budget", "repo-budget-rel1"},
		{"repo-budget", "repo-budget-rel2"},
	}
}

// repositoriesStoryCapGraph wires graph rows and one
// workload/platform name each for the entity/file cap
// repos.
func repositoriesStoryCapGraph() ([]map[string]any, map[string][]string, map[string][]string) {
	rows := []map[string]any{
		repositoriesStoryGraphRow("repo-capfull", "Capfull Svc", "acme/capfull"),
		repositoriesStoryGraphRow("repo-capover", "Capover Svc", "acme/capover"),
	}
	workloads := map[string][]string{
		"repo-capfull": {"capfull"},
		"repo-capover": {"capover"},
	}
	platforms := map[string][]string{
		"repo-capfull": {"p1"},
		"repo-capover": {"p1"},
	}
	return rows, workloads, platforms
}

// repositoriesStoryInfraSeed is the infrastructure
// truncation world: a read-model-cold repository with 5,001
// infrastructure-typed entities, so the infrastructure
// type read lands past its 5,000 bound and clips with the
// infrastructure_truncated disclosure (the semantic window
// clips too, with its own reason).
func repositoriesStoryInfraSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	seed.files = map[string][][]any{}
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	seed.entityRows = map[string][][]any{}
	if seed.fileIndexedAt == nil {
		seed.fileIndexedAt = map[string]any{}
	}
	if seed.contextEntities == nil {
		seed.contextEntities = map[string][][]any{}
	}
	idx := seed.built.Add(-1 * time.Hour)
	const repo = "repo-infraover"
	for i := 0; i < 10; i++ {
		seed.files[repo] = append(seed.files[repo], []any{
			repo, fmt.Sprintf("infra/r%02d.tf", i),
			repositoriesContentCurSHA, "", "hash", int64(10), "terraform", "",
		})
	}
	seed.fileCount[repo] = 10
	seed.fileLanguages[repo] = [][]any{{"terraform", int64(10)}}
	seed.fileIndexedAt[repo] = idx
	ents := make([][]any, 0, 5001)
	for i := 0; i < 5001; i++ {
		ents = append(ents, []any{
			fmt.Sprintf("e-infra-%05d", i), fmt.Sprintf("infra/r%05d.tf", i),
			"TerraformResource", fmt.Sprintf("aws_instance.w%d", i),
			int64(1), int64(30), "hcl", "", `{"source":"hashicorp/aws"}`,
		})
	}
	seed.contextEntities[repo] = ents
	seed.entityRows[repo] = [][]any{{"TerraformResource", int64(5001), idx}}
	// Read-model-cold world (see repositoriesStoryRowsSeed).
	seed.story = &repositoriesStoryWorld{}
	return seed
}

// repositoriesStoryInfraGraph wires the graph row and one
// workload/platform name each for the infra truncation
// repo.
func repositoriesStoryInfraGraph() ([]map[string]any, map[string][]string, map[string][]string) {
	rows := []map[string]any{
		repositoriesStoryGraphRow("repo-infraover", "Infraover Svc", "acme/infraover"),
	}
	return rows, map[string][]string{"repo-infraover": {"infra"}},
		map[string][]string{"repo-infraover": {"p1"}}
}

// repositoriesStoryMixedInfraSeed is the mixed-type
// truncation world: a read-model-cold repository with 3,000
// Function entities (non-infrastructure) plus 3,000
// TerraformResource entities (infrastructure). Live SQL
// (ListRepoEntitiesByTypes over the infrastructure type set,
// 5,000 bound) sees 3,000 rows and discloses nothing, while
// the untyped semantic window (ListRepoEntities, 5,000+1
// sentinel) sees all 6,000 and clips. A fake that ignores
// the $2 type set serves 6,000 rows to the type-filtered
// read and discloses infrastructure_truncated exactly like
// live SQL never would — the P1 the mixed corpus pins.
func repositoriesStoryMixedInfraSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	seed.files = map[string][][]any{}
	seed.fileCount = map[string]int64{}
	seed.fileLanguages = map[string][][]any{}
	seed.entityRows = map[string][][]any{}
	if seed.fileIndexedAt == nil {
		seed.fileIndexedAt = map[string]any{}
	}
	if seed.contextEntities == nil {
		seed.contextEntities = map[string][][]any{}
	}
	idx := seed.built.Add(-1 * time.Hour)
	const repo = "repo-inframixed"
	for i := 0; i < 10; i++ {
		seed.files[repo] = append(seed.files[repo], []any{
			repo, fmt.Sprintf("infra/r%02d.tf", i),
			repositoriesContentCurSHA, "", "hash", int64(10), "terraform", "",
		})
	}
	seed.fileCount[repo] = 10
	seed.fileLanguages[repo] = [][]any{{"terraform", int64(10)}}
	seed.fileIndexedAt[repo] = idx
	ents := make([][]any, 0, 6000)
	for i := 0; i < 3000; i++ {
		ents = append(ents, []any{
			fmt.Sprintf("e-func-%05d", i), fmt.Sprintf("src/f%05d.go", i),
			"Function", fmt.Sprintf("fn%05d", i),
			int64(10), int64(20), "go", "", `{"kind":"func"}`,
		})
	}
	for i := 0; i < 3000; i++ {
		ents = append(ents, []any{
			fmt.Sprintf("e-infra-%05d", i), fmt.Sprintf("infra/r%05d.tf", i),
			"TerraformResource", fmt.Sprintf("aws_instance.w%d", i),
			int64(1), int64(30), "hcl", "", `{"source":"hashicorp/aws"}`,
		})
	}
	seed.contextEntities[repo] = ents
	seed.entityRows[repo] = [][]any{
		{"Function", int64(3000), idx},
		{"TerraformResource", int64(3000), idx},
	}
	// Read-model-cold world (see repositoriesStoryRowsSeed).
	seed.story = &repositoriesStoryWorld{}
	return seed
}

// repositoriesStoryMixedInfraGraph wires the graph row and
// one workload/platform name each for the mixed-type infra
// repo.
func repositoriesStoryMixedInfraGraph() ([]map[string]any, map[string][]string, map[string][]string) {
	rows := []map[string]any{
		repositoriesStoryGraphRow("repo-inframixed", "Inframixed Svc", "acme/inframixed"),
	}
	return rows, map[string][]string{"repo-inframixed": {"infra"}},
		map[string][]string{"repo-inframixed": {"p1"}}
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
