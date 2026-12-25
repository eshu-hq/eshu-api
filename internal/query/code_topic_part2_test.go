// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"
)

// TestContentReaderInvestigateCodeTopicFileProbePrioritizesPaths proves #7033's
// path-first file candidate partition. It must retain the complete ILIKE match
// set when a term is uncapped, while a capped term may select a different
// bounded candidate pool. The path and content probes deliberately use the
// same term placeholder so wildcard and backslash semantics remain Postgres
// ILIKE semantics rather than a lossy normalized-string approximation.
func TestContentReaderInvestigateCodeTopicFileProbePrioritizesPaths(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{{
		columns: []string{
			"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
			"entity_type", "language", "start_line", "end_line", "matched_terms", "score",
			"pool_truncated",
		},
		rows: [][]driver.Value{{
			"file", "repo-1", "internal/a_c.go", "", "", "", "go", int64(1), int64(1),
			"a_c", int64(1), true,
		}},
	}})
	reader := NewContentReader(db)

	terms := []string{"path-only", "content-only", "both", "a_c", "a%c", `back\slash`}
	rows, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		AllowedRepositoryIDs: []string{"repo-1"},
		Language:             "go",
		Terms:                terms,
		Limit:                26,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if got, want := len(rows), 1; got != want {
		t.Fatalf("len(rows) = %d, want %d", got, want)
	}
	if !rows[0].PoolTruncated {
		t.Fatal("PoolTruncated = false, want capped file-pool marker preserved")
	}

	query := recorder.queries[0]
	fileProbeStart := strings.Index(query, "file_probe AS (")
	fileMatchesStart := strings.Index(query, "file_matches AS (")
	if fileProbeStart == -1 || fileMatchesStart == -1 || fileMatchesStart < fileProbeStart {
		t.Fatalf("query = %q, want a file_probe CTE before file_matches", query)
	}
	fileProbe := query[fileProbeStart:fileMatchesStart]
	if got, want := strings.Count(fileProbe, "f.relative_path ILIKE"), len(terms); got != want {
		t.Fatalf("path predicate count = %d, want %d (one path probe per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "f.content ILIKE"), len(terms); got != want {
		t.Fatalf("content predicate count = %d, want %d (one content-only probe per term)", got, want)
	}
	if got := strings.Count(fileProbe, "term_param AS MATERIALIZED"); got != 0 {
		t.Fatalf("grant-list search term CTEs = %d, want none", got)
	}
	if got, want := strings.Count(fileProbe, "f.content ILIKE '%' || $"), len(terms); got != want {
		t.Fatalf("grant-list direct content-term predicates = %d, want %d", got, want)
	}
	if got, want := strings.Count(fileProbe, "f.relative_path NOT ILIKE"), len(terms); got != want {
		t.Fatalf("path exclusion count = %d, want %d (content probe must exclude path hits)", got, want)
	}

	// Six terms make the fixed 4,000-row pool budget a 666-row per-term cap.
	// A materialized path pool makes the remaining content capacity explicit.
	// When the path pool fills, PostgreSQL can satisfy the zero-row content
	// limit without scanning that branch; when it does not, the two pools retain
	// the full path-or-content match set without duplicate path/content hits.
	if got, want := strings.Count(fileProbe, "path_pool AS MATERIALIZED"), len(terms); got != want {
		t.Fatalf("path pool count = %d, want %d (one materialized path pool per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "content_pool AS ("), len(terms); got != want {
		t.Fatalf("content pool count = %d, want %d (one count-gated content pool per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "LIMIT (SELECT 666 - count(*) FROM path_pool)"), len(terms); got != want {
		t.Fatalf("remaining-capacity limit count = %d, want %d (one per term)", got, want)
	}
	if strings.Contains(fileProbe, ") path_first\n\t\t  LIMIT") {
		t.Fatalf("file_probe = %q, want no unordered outer path_first LIMIT", fileProbe)
	}
	if got, want := strings.Count(fileProbe, "LIMIT 666"), len(terms); got != want {
		t.Fatalf("file_probe path LIMIT count = %d, want %d (one path cap per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "repo_id = ANY($1)"), len(terms)*2; got != want {
		t.Fatalf("repo filter count = %d, want %d (both file subprobes per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "coalesce(language, '') = $2"), len(terms)*2; got != want {
		t.Fatalf("language filter count = %d, want %d (both file subprobes per term)", got, want)
	}
	if got, want := strings.Count(fileProbe, "eshu_require_content_substring_indexes_ready()"), len(terms)*2; got != want {
		t.Fatalf("readiness gate count = %d, want %d (both file subprobes per term)", got, want)
	}

	// Terms start at $3 after repo and language. Each one is the matched-term
	// value in both subprobes plus path, content, and path-exclusion predicates:
	// five uses of the exact bound value. In particular, underscores, percent signs, and
	// backslashes stay ILIKE input rather than being escaped or rewritten.
	for i, want := range terms {
		argIndex := i + 3
		if got := recorder.args[0][argIndex-1]; got != want {
			t.Fatalf("term arg $%d = %#v, want %#v", argIndex, got, want)
		}
		placeholder := fmt.Sprintf("$%d", argIndex)
		if got, wantUses := strings.Count(fileProbe, placeholder), 5; got != wantUses {
			t.Fatalf("term placeholder %s uses = %d, want %d (matched values plus path/content/exclusion)", placeholder, got, wantUses)
		}
	}
}

func TestInvestigateCodeTopicUnscopedRequiresSubstringIndexesReady(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
		columns: []string{
			"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
			"entity_type", "language", "start_line", "end_line", "matched_terms", "score",
		},
	}})
	reader := NewContentReader(db)

	_, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		RepoID: " \t",
		Terms:  []string{"auth"},
		Limit:  26,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if got, want := fmt.Sprint(recorder.args[0]), "[auth 26 0]"; got != want {
		t.Fatalf("unscoped driver args = %s, want %s", got, want)
	}
	if !strings.Contains(recorder.queries[0], "eshu_require_content_substring_indexes_ready()") {
		t.Fatalf("query = %q, want durable unscoped substring-index readiness gate", recorder.queries[0])
	}
	if strings.Contains(recorder.queries[0], "term_param AS MATERIALIZED") {
		t.Fatal("unscoped query must retain its original file content predicate")
	}
	if !strings.Contains(recorder.queries[0], "f.content ILIKE '%' || $1 || '%'") {
		t.Fatal("unscoped query must use the original bound content term")
	}
}

func TestInvestigateCodeTopicGrantedOneTermKeepsGrantAndDriverArgs(t *testing.T) {
	t.Parallel()
	db, recorder := openRecordingContentSearchDB(t, []contentSearchQueryResult{{
		columns: []string{
			"source_kind", "repo_id", "relative_path", "entity_id", "entity_name",
			"entity_type", "language", "start_line", "end_line", "matched_terms",
			"score", "pool_truncated",
		},
	}})
	_, err := NewContentReader(db).InvestigateCodeTopic(
		context.Background(),
		CodeTopicInvestigationRequest{
			AllowedRepositoryIDs: []string{"repo-1"},
			Terms:                []string{"showimage"}, Limit: 11,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(recorder.args) != 1 || len(recorder.args[0]) != 4 ||
		fmt.Sprint(recorder.args[0][1:]) != "[showimage 11 0]" ||
		!strings.Contains(recorder.queries[0], "repo_id = ANY($1)") {
		t.Fatalf("grant or driver args changed: %#v %#v", recorder.queries, recorder.args)
	}
}

// TestContentReaderInvestigateCodeTopicEmptyTermsReturnsNothing proves the
// empty-Terms guard: no candidate cap, filter, or query can be built without
// at least one term, so InvestigateCodeTopic must return before issuing any
// SQL rather than run a term-less probe.
func TestContentReaderInvestigateCodeTopicEmptyTermsReturnsNothing(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentSearchDB(t, nil)
	reader := NewContentReader(db)

	rows, err := reader.InvestigateCodeTopic(context.Background(), CodeTopicInvestigationRequest{
		RepoID: "repo-1",
		Terms:  nil,
		Limit:  26,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("InvestigateCodeTopic() error = %v, want nil", err)
	}
	if rows != nil {
		t.Fatalf("rows = %#v, want nil for empty Terms", rows)
	}
	if got, want := len(recorder.queries), 0; got != want {
		t.Fatalf("queries = %d, want %d (no SQL issued for empty Terms)", got, want)
	}
}
