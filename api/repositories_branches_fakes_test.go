// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"strings"
	"time"
)

// Repositories L2 branches test fakes (epic #69, repositories
// wave): the hermetic Postgres legs the pinned coreserve
// branches handler issues, dispatched from the shared L1 fake
// driver (api/repositories_pg_fakes_test.go) through
// queryBranches. An unmatched branches query fails closed
// with an error naming its fragment, never an empty success,
// so a missing dispatch shows up as a handler 500 on both
// parity legs instead of a silent pass. The graph legs the
// branches serve issues — the selector match (Run and
// RunSingle over $repo_selector) and the repository base row
// (RunSingle over {id: $repo_id}) — already dispatch in the
// L1 graph fake (api/repositories_pg_graph_test.go); the L2
// dispatch test pins that every issued statement on both
// stores resolves to a canned shape.

// queryBranches dispatches one pin SQL string from the L2
// branches legs to its canned rows. It reports handled=false
// for every non-branches query so the L1 switch keeps its
// shape. Fragments are chosen mutually exclusive with the L1
// arms (verified by the still-green L1 suites).
func (s *repositoriesPGSeed) queryBranches(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	strs := repositoriesFakeArgStrings(args)
	first := ""
	if len(strs) > 0 {
		first = strs[0]
	}
	switch {
	case strings.Contains(query, "FROM repository_refs"):
		cols := []string{"name", "ref_kind", "head_sha", "is_default", "observed_at", "indexed_at"}
		var out [][]driver.Value
		for _, ref := range s.refs[first] {
			vals := make([]driver.Value, len(ref))
			for i, v := range ref {
				vals[i] = v
			}
			out = append(out, vals)
		}
		return cols, out, true, nil
	case strings.Contains(query, "ORDER BY relative_path"):
		cols := []string{"repo_id", "relative_path", "commit_sha", "content", "content_hash", "line_count", "language", "artifact_type"}
		rows := s.files[first]
		if limit := branchesLimitArg(args); limit >= 0 && len(rows) > limit {
			rows = rows[:limit]
		}
		return cols, toDriverRows(rows), true, nil
	case strings.Contains(query, "FROM repository_content_coverage_summaries"):
		cols := []string{"file_count", "entity_count", "file_indexed_at", "entity_indexed_at", "languages", "entity_types"}
		return cols, nil, true, nil
	case strings.Contains(query, "max(indexed_at) AS indexed_at"):
		cols := []string{"language", "file_count", "indexed_at"}
		idxAt := s.fileIndexedAt[first]
		langs := s.fileLanguages[first]
		if len(langs) == 0 && s.fileCount[first] > 0 {
			return cols, [][]driver.Value{{"unknown", s.fileCount[first], idxAt}}, true, nil
		}
		out := make([][]driver.Value, 0, len(langs))
		for _, row := range langs {
			out = append(out, []driver.Value{row[0], row[1], idxAt})
		}
		return cols, out, true, nil
	case strings.Contains(query, "SELECT count(*) FROM content_files"):
		return []string{"count"}, [][]driver.Value{{s.fileCount[first]}}, true, nil
	case strings.Contains(query, "FROM content_entities"):
		cols := []string{"entity_type", "entity_count", "indexed_at"}
		return cols, toDriverRows(s.entityRows[first]), true, nil
	case strings.Contains(query, "max(indexed_at)"):
		return []string{"indexed_at"}, [][]driver.Value{{s.fileIndexedAt[first]}}, true, nil
	case strings.Contains(query, "as file_count"):
		cols := []string{"language", "file_count"}
		return cols, toDriverRows(s.fileLanguages[first]), true, nil
	}
	return nil, nil, false, nil
}

// branchesLimitArg reads the ListRepoFiles row limit: the
// second positional argument, widened to int64 by the fake
// driver's CheckNamedValue.
func branchesLimitArg(args []driver.NamedValue) int {
	if len(args) < 2 {
		return -1
	}
	switch v := args[1].Value.(type) {
	case int64:
		return int(v)
	case int:
		return v
	default:
		return -1
	}
}

// repositoriesBranchesSeed is the canned PG world behind the
// shaped graph for the L2 branches corpus: the L1 world plus
// the refs, files, and coverage rows the branches serve
// reads. repo-current carries branches and tags (default
// branch main, tag rows after every branch row in the (kind,
// name) page order); repo-billing a small mixed set;
// repo-unknown no refs but an indexed file (commit-fallback
// row); repo-notselected neither refs nor files (empty
// 200); repo-retired files with an empty commit SHA (still
// empty: no invented rows).
func repositoriesBranchesSeed() *repositoriesPGSeed {
	seed := repositoriesL1Seed()
	obs := seed.built.Add(-2 * time.Hour)
	idx := seed.built.Add(-1 * time.Hour)
	ref := func(name, kind, sha string, def bool, observed, indexed any) [6]any {
		return [6]any{name, kind, sha, def, observed, indexed}
	}
	seed.refs = map[string][][6]any{
		"repo-current": {
			ref("feature/a", "branch", "bbb111", false, obs, idx),
			ref("feature/b", "branch", "ccc222", false, obs, idx),
			ref("main", "branch", "aaa000", true, obs, idx),
			ref("release/1", "branch", "ddd333", false, obs, idx),
			ref("v1.0", "tag", "eee444", false, obs, time.Time{}),
			ref("v2.0", "tag", "fff555", false, obs, time.Time{}),
		},
		"repo-billing": {
			ref("main", "branch", "111aaa", true, obs, idx),
			ref("v0.9", "tag", "222bbb", false, obs, time.Time{}),
		},
		"repo-retiring": {
			ref("main", "branch", "999zzz", true, obs, idx),
		},
	}
	seed.files = map[string][][]any{
		"repo-unknown": {
			{"repo-unknown", "README.md", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", "", "hash1", int64(10), "markdown", ""},
		},
		"repo-retired": {
			{"repo-retired", "README.md", "", "", "hash0", int64(0), "", ""},
		},
	}
	seed.fileCount = map[string]int64{"repo-unknown": 3}
	seed.fileIndexedAt = map[string]any{"repo-unknown": idx}
	seed.fileLanguages = map[string][][]any{
		"repo-unknown": {{"go", int64(3)}},
	}
	seed.entityRows = map[string][][]any{}
	return seed
}
