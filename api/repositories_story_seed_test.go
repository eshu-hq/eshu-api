// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"sort"
	"time"
)

// Repositories L6 story canned world (epic #69, repositories
// wave, census docs/decisions/repositories-census.md L6): the
// L5 context seed plus the rows the story serve reads. The
// story dispatches live in
// api/repositories_story_fakes_test.go through queryStory,
// ahead of the L1–L5 arms; the story graph arms live in
// api/repositories_story_graph_test.go through
// queryStoryGraph, ahead of the context arms.
//
// Read-model posture is warm on the canonical worlds:
// repo-current and repo-billing carry a scope row, workload
// names, a platform count, active-generation resolved rows,
// deployment-evidence read-model rows, run-correlation facts,
// documentation findings, and target-support links — so the
// summary, deployment-evidence, CI/CD, documentation, and
// support fast paths serve live. The empty worlds
// (repo-notselected, repo-retired, repo-unknown) and the
// cold worlds stay read-model-cold, so the graph fallbacks
// exercise the same code production runs with no rows. The
// L4/L5 corpora never run over this seed, so the extra rows
// cannot move L4/L5 bytes.

// repositoriesStoryWorld is the warm PG world behind the
// story serve: every map is keyed the way the pin's readers
// key it (repo id, scope id, generation id). Repos absent
// from a map read as the cold world (no rows), exactly like
// the pin's unavailable read model.
type repositoriesStoryWorld struct {
	// scopes resolves a warm repo id to its scope id for the
	// read-model summary scope lookup.
	scopes map[string]string
	// workloads lists the workload names per scope id.
	workloads map[string][]string
	// platformCounts carries the platform materialization
	// count per scope id.
	platformCounts map[string]int64
	// generations carries the (scope, status) per
	// relationship generation id.
	generations map[string][2]string
	// deps lists canned resolved_relationships rows per
	// source repo id in table column order (resolved_id,
	// generation_id, source_repo_id, target_repo_id,
	// source_entity_id, target_entity_id,
	// relationship_type, confidence, evidence_count,
	// rationale, resolution_source, details JSON).
	deps map[string][][]any
	// evidence lists canned deployment-evidence read-model
	// rows per repo id in scan order (direction,
	// resolved_id, generation_id, source id/name/remote/
	// scope, target id/name/remote/scope,
	// relationship_type, confidence, details JSON with an
	// evidence_preview array).
	evidence map[string][][]any
	// runCorrelations lists canned CI/CD run-correlation
	// rows per repo id (fact_id, payload JSON).
	runCorrelations map[string][][]any
	// docFindings lists canned documentation finding
	// payloads per repo id (one payload JSON column).
	docFindings map[string][][]any
	// docFacts lists canned documentation target-fact
	// payloads per repo id (one payload JSON column).
	docFacts map[string][][]any
	// supportLinks lists canned target-support
	// external_link rows per repo id (one payload JSON
	// column with the fact envelope nested inside).
	supportLinks map[string][][]any
	// incidentRoutes lists canned incident-routing rows
	// per repo id (one payload JSON column); empty on the
	// canonical world.
	incidentRoutes map[string][][]any
	// jiraLinks lists canned jira-link rows per repo id
	// (one payload JSON column); empty on the canonical
	// world.
	jiraLinks map[string][][]any
}

// storyPayload wraps a fact payload the way the pin's
// jsonb_build_object row reads project it: the fact envelope
// columns with the caller payload nested under "payload".
// The fake serves this nesting so the pin's Go scan and
// re-checks run exactly as in production.
func storyPayload(factID, kind, scope, generation, observedAt, payload string) string {
	return fmt.Sprintf(
		`{"fact_id":%q,"fact_kind":%q,"scope_id":%q,"generation_id":%q,"source_system":"test","source_record_id":%q,"observed_at":%q,"payload":%s}`,
		factID, kind, scope, generation, factID, observedAt, payload,
	)
}

// repositoriesStorySeed is the canned PG world behind the
// shaped graph for the L6 corpora: the L5 seed plus story
// narrative files and the warm read-model world. The added
// files carry real bytes (package.json for the framework
// signals, README for the narrative hydration), and the
// aggregates are rebuilt over the extended file set exactly
// like the L5 seed builder does.
func repositoriesStorySeed() *repositoriesPGSeed {
	seed := repositoriesContextSeed()
	// Strip the five 1 MiB L4 /content cap-truncation blobs inherited
	// from repositoriesContentBSeed: /story does not test 1 MiB file
	// truncation, and BuildRepositoryControllerArtifacts runs
	// parser.ExtractGroovyPipelineMetadata over every listed file's
	// content, turning each /story serve into ~5s of regex work under
	// -race. Keeping the rows with short bytes preserves file counts,
	// language buckets, and every PG/graph statement total.
	for i, row := range seed.files["repo-current"] {
		if content, ok := row[3].(string); ok && len(content) > 4096 {
			cloned := append([]any(nil), row...)
			cloned[3] = "l4-cap-fixture"
			seed.files["repo-current"][i] = cloned
		}
	}
	addFile := func(repo, path, sha, content, lang string) {
		seed.files[repo] = append(seed.files[repo], []any{
			repo, path, sha, content, "hash-" + path, int64(10), lang, "",
		})
	}
	addFile("repo-current", "package.json", repositoriesContentCurSHA,
		`{"name":"current","dependencies":{"express":"^4.18.0"}}`, "json")
	addFile("repo-current", "ARCHITECTURE.md", repositoriesContentCurSHA,
		"# Architecture\n\nCurrent Svc overview.\n", "markdown")

	// Rebuild the file aggregates over the extended file
	// set, exactly like the L5 seed builder does.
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

	obs := seed.built.Add(-30 * time.Minute).UTC().Format(time.RFC3339Nano)
	genAt := seed.built.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	_ = genAt
	seed.story = &repositoriesStoryWorld{
		scopes: map[string]string{
			"repo-current": "scope-1",
			"repo-billing": "scope-3",
		},
		workloads: map[string][]string{
			"scope-1": {"api", "web"},
			"scope-3": {"billing"},
		},
		platformCounts: map[string]int64{
			"scope-1": 2,
			"scope-3": 1,
		},
		generations: map[string][2]string{
			"gen-rel-1": {"scope-1", "active"},
			"gen-rel-3": {"scope-3", "active"},
		},
		deps: map[string][][]any{
			"repo-current": {{
				"rel-dep-1", "gen-rel-1", "repo-current", "repo-billing",
				"", "", "DEPENDS_ON", 0.9, int64(2),
				"edge", "graph", `{"evidence_preview":[]}`,
			}},
			"repo-billing": {{
				"rel-dep-2", "gen-rel-3", "repo-billing", "repo-retired",
				"", "", "DEPENDS_ON", 0.8, int64(1),
				"edge", "graph", `{"evidence_preview":[]}`,
			}},
		},
		evidence: map[string][][]any{
			"repo-current": {{
				"outgoing", "rel-ev-1", "gen-rel-1",
				"repo-current", "payments", "https://example.com/acme/current", "scope-1",
				"repo-billing", "billing-svc", "https://example.com/acme/billing", "scope-3",
				"DEPLOYS_FROM", 0.95,
				`{"evidence_preview":[{"kind":"config_artifact","confidence":0.95,"details":{"path":"docker-compose.yml","matched_value":"acme/web:latest","name":"web"}}]}`,
			}},
		},
		runCorrelations: map[string][][]any{
			"repo-current": {{
				"fact-runcorr-1",
				`{"provider":"github","run_id":"123","repository_id":"repo-current","commit_sha":"` + repositoriesContentCurSHA + `","environment":"production","outcome":"success"}`,
			}},
		},
		docFindings: map[string][][]any{
			"repo-current": {{
				`{"finding_id":"doc-1","title":"Runbook exists","repository_id":"repo-current","candidate_refs":[{"kind":"repository","id":"repo-current"}],"permissions":{"viewer_can_read_source":true,"source_acl_evaluated":true},"observed_at":` + fmt.Sprintf("%q", obs) + `,"generation_id":"gen-1","scope_id":"scope-1"}`,
			}},
		},
		docFacts: map[string][][]any{
			"repo-current": {{
				storyPayload("fact-docrel-1", "documentation_finding", "scope-1", "gen-1", obs,
					`{"repository_id":"repo-current","target_repository_id":"repo-current"}`),
			}},
		},
		supportLinks: map[string][][]any{
			"repo-current": {{
				storyPayload("fact-sup-1", "work_item.external_link", "scope-1", "gen-1", obs,
					`{"linked_repository_id":"repo-current","url":"https://example.com/runbook","title":"Runbook"}`),
			}},
		},
		incidentRoutes: map[string][][]any{},
		jiraLinks:      map[string][][]any{},
	}
	return seed
}
