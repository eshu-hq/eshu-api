// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Code-topic ContentReader proofs that live in package query: they drive
// root's ContentReader SQL builders directly, which codequery cannot name
// without importing the root back (#6060). Split from
// codequery/topic_test.go at the lane-A move; the handler-level topic
// proofs stay there.

func TestContentReaderInvestigateCodeTopicUsesOneScoredQuery(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{
		{
			columns: []string{
				"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
				"entity_type", "language", "start_line", "end_line", "matched_terms", "score",
				"pool_truncated",
			},
			rows: [][]driver.Value{
				{
					"entity", "repo-1", "go/internal/collector/reposync/auth.go", "entity-auth",
					"resolveGitHubAppAuth", "Function", "go", int64(44), int64(88),
					"auth\x1frepo\x1fsync", int64(3), false,
				},
			},
		},
	})
	reader := NewContentReader(db)

	rows, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		RepoID:               "repo-1",
		AllowedRepositoryIDs: []string{"repo-1"},
		Terms:                []string{"repo", "sync", "auth"},
		Limit:                26,
		Offset:               0,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if got, want := len(rows), 1; got != want {
		t.Fatalf("len(rows) = %d, want %d", got, want)
	}
	if got, want := len(recorder.queries), 1; got != want {
		t.Fatalf("queries = %d, want one scored SQL query", got)
	}
	if !strings.Contains(recorder.queries[0], "WITH terms(term) AS") {
		t.Fatalf("query = %q, want scored terms CTE", recorder.queries[0])
	}
	// repo_id ($1), then one bound arg per term ($2-$4, in request order),
	// then limit/offset (#7008: each term is its own placeholder now, shared
	// by entity_probe's LATERAL terms table and file_probe's per-term UNION
	// branches, instead of one delimited-string arg unnested in SQL).
	if got, want := len(recorder.args[0]), 6; got != want {
		t.Fatalf("len(query args) = %d, want %d (repo_id + 3 terms + limit + offset)", got, want)
	}
	if got, want := recorder.args[0][0], "repo-1"; got != want {
		t.Fatalf("repo arg = %#v, want %#v", got, want)
	}
	for i, want := range []string{"repo", "sync", "auth"} {
		if got := recorder.args[0][1+i]; got != want {
			t.Fatalf("term arg[%d] = %#v, want %#v", i, got, want)
		}
	}
	if strings.Contains(recorder.queries[0], "eshu_require_content_substring_indexes_ready()") {
		t.Fatalf("repo-scoped query = %q, must remain available during global index finalization", recorder.queries[0])
	}
	// #7098 generalizes the #7246 hidden-term shape to repo-scoped searches of
	// any term count (measured 10.1 s to 1.3 s scoped to the largest repository
	// on a full-corpus read replica): each trigram-bearing term hides its
	// content bind here too.
	if got := strings.Count(recorder.queries[0], "term_param AS MATERIALIZED"); got != 3 {
		t.Fatalf("three-term repo search term CTEs = %d, want one hidden content bind per term", got)
	}
	if got, want := strings.Count(recorder.queries[0], "f.content ILIKE '%' || $"), 0; got != want {
		t.Fatalf("three-term repo content predicates = %d, want %d direct binds", got, want)
	}
}

// TestContentReaderInvestigateCodeTopicScopedMultiTermHidesContentBinds proves
// the #7098 repo-scope generalization of #7246: every repo-scoped term that
// carries a trigram hides its file-content bind behind a MATERIALIZED
// term_param so the planner BitmapAnds the repository predicate instead of
// heap-filtering corpus-wide trigram matches. Measured on a full-corpus read
// replica for five common terms scoped to the largest repository: 10.1 s and
// 131k buffers with visible binds against 1.3 s and 35k buffers hidden. The
// corpus-wide shape, the driver arg shape, and the scoring/flag contract are
// unchanged: one statement, repo_id plus one arg per term plus limit/offset,
// score DESC ordering, and the same pool-truncation detection.
func TestContentReaderInvestigateCodeTopicScopedMultiTermHidesContentBinds(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{
		{
			columns: []string{
				"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
				"entity_type", "language", "start_line", "end_line", "matched_terms", "score",
				"pool_truncated",
			},
			rows: [][]driver.Value{
				{
					"entity", "repo-1", "go/internal/collector/reposync/auth.go", "entity-auth",
					"resolveGitHubAppAuth", "Function", "go", int64(44), int64(88),
					"auth\x1frepo\x1fsync", int64(3), false,
				},
			},
		},
	})
	reader := NewContentReader(db)

	rows, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		RepoID:               "repo-1",
		AllowedRepositoryIDs: []string{"repo-1"},
		Terms:                []string{"repo", "sync", "auth"},
		Limit:                26,
		Offset:               0,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if got, want := len(rows), 1; got != want {
		t.Fatalf("len(rows) = %d, want %d", got, want)
	}
	if got, want := len(recorder.queries), 1; got != want {
		t.Fatalf("queries = %d, want one scored SQL query", got)
	}
	if got, want := len(recorder.args[0]), 6; got != want {
		t.Fatalf("len(query args) = %d, want %d (repo_id + 3 terms + limit + offset)", got, want)
	}
	if got, want := recorder.args[0][0], "repo-1"; got != want {
		t.Fatalf("repo arg = %#v, want %#v", got, want)
	}
	for i, want := range []string{"repo", "sync", "auth"} {
		if got := recorder.args[0][1+i]; got != want {
			t.Fatalf("term arg[%d] = %#v, want %#v", i, got, want)
		}
	}
	if strings.Contains(recorder.queries[0], "eshu_require_content_substring_indexes_ready()") {
		t.Fatalf("repo-scoped query = %q, must remain available during global index finalization", recorder.queries[0])
	}
	if got := strings.Count(recorder.queries[0], "term_param AS MATERIALIZED"); got != 3 {
		t.Fatalf("three-term repo search term CTEs = %d, want one hidden content bind per term", got)
	}
	if got := strings.Count(recorder.queries[0], "f.content ILIKE '%' || $"); got != 0 {
		t.Fatalf("three-term repo direct content binds = %d, want hidden", got)
	}
	for _, fragment := range []string{
		"ORDER BY score DESC, repo_id, relative_path, entity_name, source_kind",
		"pool_status.capped AS pool_truncated",
		"count(DISTINCT matched_term)::int AS score",
		"string_agg(DISTINCT matched_term, E'\\x1f' ORDER BY matched_term)",
	} {
		if !strings.Contains(recorder.queries[0], fragment) {
			t.Fatalf("query missing parity fragment %q", fragment)
		}
	}
}

// TestContentReaderInvestigateCodeTopicScopedMultiTermKeepsNoTrigramBindVisible
// proves the per-term #7246 guard survives the #7098 generalization: a term
// with no extractable trigram ("db_": "_" breaks the letter run) keeps its
// visible content bind even in a repo-scoped multi-term search, while a
// trigram-bearing sibling hides. Hiding a trigram-less term measured 3.3 to
// 4.6 s visible against 14.9 to 16.7 s hidden on QA, so the guard must stay
// per-term.
func TestContentReaderInvestigateCodeTopicScopedMultiTermKeepsNoTrigramBindVisible(t *testing.T) {
	t.Parallel()

	query := codeTopicSQLFor(t, CodeTopicInvestigationRequest{
		RepoID: "repo-1",
		Terms:  []string{"auth", "db_"},
		Limit:  13,
	})
	if got := strings.Count(query, "term_param AS MATERIALIZED"); got != 1 {
		t.Fatalf("mixed-trigram repo search term CTEs = %d, want 1 (auth hidden, db_ visible)", got)
	}
	if got := strings.Count(query, "f.content ILIKE '%' || $"); got != 1 {
		t.Fatalf("mixed-trigram repo direct content binds = %d, want 1 (db_ visible)", got)
	}
}

// One repository and one term use an unnamed pgx execution while retaining
// the same SQL placeholders and complete evidence row.
func TestContentReaderInvestigateCodeTopicSingleRepoTermUsesCacheDescribe(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{{
		columns: []string{
			"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
			"entity_type", "language", "start_line", "end_line", "matched_terms",
			"score", "pool_truncated",
		},
		rows: [][]driver.Value{{
			"file", "repo-1", "viewer.go", "", "", "", "go",
			int64(1), int64(24), "showimage", int64(1), false,
		}},
	}})
	rows, err := NewContentReader(db).InvestigateCodeTopic(
		context.Background(),
		CodeTopicInvestigationRequest{
			RepoID: "repo-1", Terms: []string{"showimage"}, Limit: 11,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(recorder.queries) != 1 || len(recorder.args) != 1 ||
		len(recorder.args[0]) != 5 {
		t.Fatalf("query and driver args = %#v %#v, want one query and mode plus four binds", recorder.queries, recorder.args)
	}
	if got, want := numericDriverValue(t, recorder.args[0][0]), int64(pgx.QueryExecModeCacheDescribe); got != want {
		t.Fatalf("driver mode = %d, want CacheDescribe (%d)", got, want)
	}
	if got, want := fmt.Sprint(recorder.args[0][1:]), "[repo-1 showimage 11 0]"; got != want {
		t.Fatalf("business args = %s, want %s", got, want)
	}
	if !strings.Contains(recorder.queries[0], "repo_id = $1") ||
		!strings.Contains(recorder.queries[0], "LIMIT $3 OFFSET $4") {
		t.Fatal("SQL placeholders or repo scope changed")
	}
	if got := strings.Count(recorder.queries[0], "term_param AS MATERIALIZED"); got != 1 {
		t.Fatalf("one-term repo search term CTEs = %d, want measured SQL", got)
	}
	if len(rows) != 1 || rows[0].RepoID != "repo-1" ||
		rows[0].RelativePath != "viewer.go" || rows[0].Score != 1 ||
		rows[0].PoolTruncated {
		t.Fatalf("evidence row changed: %+v", rows)
	}
}

func TestContentReaderInvestigateCodeTopicExplicitRepoLanguageKeepsScopedTerm(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{{
		columns: []string{
			"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
			"entity_type", "language", "start_line", "end_line", "matched_terms", "score", "pool_truncated",
		},
	}})
	reader := NewContentReader(db)
	_, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		RepoID:               "repo-1",
		AllowedRepositoryIDs: []string{"repo-1"},
		Language:             "go",
		Terms:                []string{"surface"},
		Limit:                11,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	query := recorder.queries[0]
	for _, fragment := range []string{
		"repo_id = $1", "coalesce(language, '') = $2",
		"f.content ILIKE '%' || $3 || '%'",
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("query missing %q", fragment)
		}
	}
	if strings.Contains(query, "term_param AS MATERIALIZED") {
		t.Fatal("language-filtered repo search must retain upstream file branch")
	}
	if got, want := fmt.Sprint(recorder.args[0]), "[repo-1 go surface 11 0]"; got != want {
		t.Fatalf("query args = %s, want %s", got, want)
	}
}

// TestContentReaderInvestigateCodeTopicBoundsCandidatePoolPerTerm proves
// #7008's fan-out bound: each per-term match probe runs inside a bounded
// `CROSS JOIN LATERAL (... LIMIT n)` scaled by term count, instead of the
// unbounded `JOIN terms ON <or condition>` that let an unscoped topic search
// materialize and sort every match in content_entities/content_files before
// applying the page LIMIT (measured to exceed a 60s statement_timeout at
// corpus scale on a live read replica).
func TestContentReaderInvestigateCodeTopicBoundsCandidatePoolPerTerm(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{
		{
			columns: []string{
				"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
				"entity_type", "language", "start_line", "end_line", "matched_terms", "score",
				"pool_truncated",
			},
			rows: [][]driver.Value{
				{
					"entity", "repo-1", "go/internal/collector/reposync/auth.go", "entity-auth",
					"resolveGitHubAppAuth", "Function", "go", int64(44), int64(88),
					"auth", int64(1), true,
				},
			},
		},
	})
	reader := NewContentReader(db)

	rows, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		Terms:  []string{"repo", "sync", "auth", "github"},
		Limit:  26,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if got, want := len(recorder.queries), 1; got != want {
		t.Fatalf("queries = %d, want one scored SQL query", got)
	}
	query := recorder.queries[0]
	if !strings.Contains(query, "CROSS JOIN LATERAL") {
		t.Fatalf("query = %q, want bounded LATERAL match probe", query)
	}
	// codeTopicCandidatePoolBudget (4000) / 4 terms = 1000, above the floor.
	if !strings.Contains(query, "LIMIT 1000") {
		t.Fatalf("query = %q, want per-term candidate cap 1000 for 4 terms", query)
	}
	if strings.Contains(query, "JOIN terms ON") {
		t.Fatalf("query = %q, want no unbounded JOIN...ON match probe", query)
	}
	// file_probe (content_files has no substring index on relative_path, so it
	// cannot share entity_probe's LATERAL form -- #7008 measured the LATERAL
	// shape forcing every term's content Seq Scan to run serially with no
	// parallel workers) must be a UNION of one independently bounded,
	// top-level per-term SELECT branch, not a per-term LATERAL probe.
	fileProbeStart := strings.Index(query, "file_probe AS (")
	fileMatchesStart := strings.Index(query, "file_matches AS (")
	if fileProbeStart == -1 || fileMatchesStart == -1 || fileMatchesStart < fileProbeStart {
		t.Fatalf("query = %q, want a file_probe CTE before file_matches", query)
	}
	fileProbe := query[fileProbeStart:fileMatchesStart]
	if strings.Contains(fileProbe, "LATERAL") {
		t.Fatalf("file_probe = %q, want no per-term LATERAL form", fileProbe)
	}
	if !strings.Contains(fileProbe, "FROM content_files f") {
		t.Fatalf("file_probe = %q, want a content_files probe", fileProbe)
	}
	// #7033: each of the four term pools materializes its path matches before
	// evaluating a content-only probe for the remaining capacity. The final
	// union has one separator per term plus three between terms.
	if got, want := strings.Count(fileProbe, "UNION ALL"), 7; got != want {
		t.Fatalf("file_probe UNION ALL count = %d, want %d (path/content pools plus term boundaries)", got, want)
	}
	// A materialized path pool establishes the exact capacity before the content
	// branch starts. The content pool's count-gated limit is necessary because
	// UNION ALL plus a later outer LIMIT does not require PostgreSQL to emit the
	// path branch first.
	if got, want := strings.Count(fileProbe, "path_pool AS MATERIALIZED"), 4; got != want {
		t.Fatalf("path pool count = %d, want %d (one materialized path pool per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "LIMIT (SELECT 1000 - count(*) FROM path_pool)"), 4; got != want {
		t.Fatalf("content remaining-capacity limit count = %d, want %d (one per term)", got, want)
	}
	if strings.Contains(fileProbe, ") path_first\n\t\t  LIMIT") {
		t.Fatalf("file_probe = %q, want no unordered outer path_first LIMIT", fileProbe)
	}
	if got, want := strings.Count(fileProbe, "LIMIT 1000"), 4; got != want {
		t.Fatalf("file_probe path LIMIT 1000 count = %d, want %d (one path cap per term)", got, want)
	}
	if got, want := len(rows), 1; got != want {
		t.Fatalf("len(rows) = %d, want %d", got, want)
	}
	if !rows[0].PoolTruncated {
		t.Fatalf("rows[0].PoolTruncated = false, want true when the backend reports a capped pool")
	}
}
