// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestContentReaderDeadCodeScopeExactnessCleanGoRepo(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{
			columns: []string{"total_code_files", "exact_covered_files", "languages"},
			rows:    [][]driver.Value{{int64(4), int64(4), []byte(`["go"]`)}},
		},
		{
			columns: []string{"exact_sources", "scope_blockers", "frameworks"},
			rows:    [][]driver.Value{{[]byte(`["go_types","scip"]`), []byte(`[]`), []byte(`["gin"]`)}},
		},
		{
			columns: []string{"producer_generation_complete", "pending_reducer_work"},
			rows:    [][]driver.Value{{true, false}},
		},
	})

	reader := NewContentReader(db)
	got, err := reader.DeadCodeScopeExactness(context.Background(), "repository:go-svc", "go")
	if err != nil {
		t.Fatalf("DeadCodeScopeExactness() error = %v, want nil", err)
	}
	if !got.Available || got.TotalCodeFiles != 4 || got.ExactCoveredFiles != 4 {
		t.Fatalf("coverage = %+v, want Available=true 4/4", got)
	}
	if !slices.Equal(got.Languages, []string{"go"}) {
		t.Fatalf("Languages = %v, want [go]", got.Languages)
	}
	if !slices.Equal(got.ExactSources, []string{"go_types", "scip"}) {
		t.Fatalf("ExactSources = %v, want [go_types scip]", got.ExactSources)
	}
	if len(got.ScopeBlockers) != 0 {
		t.Fatalf("ScopeBlockers = %v, want empty", got.ScopeBlockers)
	}
	if !slices.Equal(got.Frameworks, []string{"gin"}) {
		t.Fatalf("Frameworks = %v, want [gin]", got.Frameworks)
	}
	if !got.ProducerGenerationComplete || got.PendingReducerWork {
		t.Fatalf("generation flags = %+v, want complete=true pending=false", got)
	}
	if len(recorder.queries) != 3 {
		t.Fatalf("recorded queries = %d, want 3", len(recorder.queries))
	}
}

func TestContentReaderDeadCodeScopeExactnessZeroFilesShortCircuits(t *testing.T) {
	t.Parallel()

	db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{
			columns: []string{"total_code_files", "exact_covered_files", "languages"},
			rows:    [][]driver.Value{{int64(0), int64(0), []byte(nil)}},
		},
	})

	reader := NewContentReader(db)
	got, err := reader.DeadCodeScopeExactness(context.Background(), "repository:docs-only", "")
	if err != nil {
		t.Fatalf("DeadCodeScopeExactness() error = %v, want nil", err)
	}
	if !got.Available || got.TotalCodeFiles != 0 || got.ExactCoveredFiles != 0 {
		t.Fatalf("got = %+v, want Available=true TotalCodeFiles=0", got)
	}
	if len(recorder.queries) != 1 {
		t.Fatalf("recorded queries = %d, want 1 (short-circuit on 0 code files)", len(recorder.queries))
	}
}

func TestContentReaderDeadCodeScopeExactnessUncoveredBlockersAndPendingWork(t *testing.T) {
	t.Parallel()

	db, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{
			columns: []string{"total_code_files", "exact_covered_files", "languages"},
			rows:    [][]driver.Value{{int64(5), int64(3), []byte(`["go","unknown"]`)}},
		},
		{
			columns: []string{"exact_sources", "scope_blockers", "frameworks"},
			rows:    [][]driver.Value{{[]byte(`["go_types"]`), []byte(`["go_reflection_unresolved"]`), []byte(`["grpc"]`)}},
		},
		{
			columns: []string{"producer_generation_complete", "pending_reducer_work"},
			rows:    [][]driver.Value{{false, true}},
		},
	})

	reader := NewContentReader(db)
	got, err := reader.DeadCodeScopeExactness(context.Background(), "repository:mixed", "")
	if err != nil {
		t.Fatalf("DeadCodeScopeExactness() error = %v, want nil", err)
	}
	if got.TotalCodeFiles != 5 || got.ExactCoveredFiles != 3 {
		t.Fatalf("counts = %d/%d, want 3/5", got.ExactCoveredFiles, got.TotalCodeFiles)
	}
	if !slices.Equal(got.Languages, []string{"go", "unknown"}) {
		t.Fatalf("Languages = %v, want [go unknown]", got.Languages)
	}
	if !slices.Equal(got.ScopeBlockers, []string{"go_reflection_unresolved"}) {
		t.Fatalf("ScopeBlockers = %v, want [go_reflection_unresolved]", got.ScopeBlockers)
	}
	if !slices.Equal(got.Frameworks, []string{"grpc"}) {
		t.Fatalf("Frameworks = %v, want [grpc]", got.Frameworks)
	}
	if got.ProducerGenerationComplete || !got.PendingReducerWork {
		t.Fatalf("generation flags = %+v, want complete=false pending=true", got)
	}
}

func TestContentReaderDeadCodeScopeExactnessFailClosedAndErrors(t *testing.T) {
	t.Parallel()

	var nilReader *ContentReader
	got, err := nilReader.DeadCodeScopeExactness(context.Background(), "repo-1", "go")
	if err != nil || got.Available {
		t.Fatalf("nil reader = (%+v, %v), want unavailable/nil", got, err)
	}
	emptyReader := &ContentReader{}
	got, err = emptyReader.DeadCodeScopeExactness(context.Background(), "", "go")
	if err != nil || got.Available {
		t.Fatalf("empty repo = (%+v, %v), want unavailable/nil", got, err)
	}

	dbNoRows, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{columns: []string{"total_code_files", "exact_covered_files", "languages"}},
	})
	got, err = NewContentReader(dbNoRows).DeadCodeScopeExactness(context.Background(), "repo-1", "go")
	if err != nil || got.Available {
		t.Fatalf("empty rows = (%+v, %v), want Available=false err=nil", got, err)
	}

	sentinel := errors.New("boom")
	dbErr1, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{err: sentinel}})
	if _, err := NewContentReader(dbErr1).DeadCodeScopeExactness(context.Background(), "repo-1", "go"); !errors.Is(err, sentinel) {
		t.Fatalf("query 1 err = %v, want wrapped %v", err, sentinel)
	}

	dbBadLang, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{columns: []string{"total_code_files", "exact_covered_files", "languages"}, rows: [][]driver.Value{{int64(1), int64(1), []byte(`not-json`)}}},
	})
	if _, err := NewContentReader(dbBadLang).DeadCodeScopeExactness(context.Background(), "repo-1", "go"); err == nil {
		t.Fatal("invalid languages JSON must fail")
	}

	dbErr2, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{columns: []string{"total_code_files", "exact_covered_files", "languages"}, rows: [][]driver.Value{{int64(1), int64(1), []byte(`["go"]`)}}},
		{err: sentinel},
	})
	if _, err := NewContentReader(dbErr2).DeadCodeScopeExactness(context.Background(), "repo-1", "go"); !errors.Is(err, sentinel) {
		t.Fatalf("query 2 err = %v, want wrapped %v", err, sentinel)
	}

	dbErr3, _ := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
		{columns: []string{"total_code_files", "exact_covered_files", "languages"}, rows: [][]driver.Value{{int64(1), int64(1), []byte(`["go"]`)}}},
		{columns: []string{"exact_sources", "scope_blockers", "frameworks"}, rows: [][]driver.Value{{[]byte(`["go_types"]`), []byte(`[]`), []byte(`[]`)}}},
		{err: sentinel},
	})
	if _, err := NewContentReader(dbErr3).DeadCodeScopeExactness(context.Background(), "repo-1", "go"); !errors.Is(err, sentinel) {
		t.Fatalf("query 3 err = %v, want wrapped %v", err, sentinel)
	}
}

func TestContentReaderDeadCodeScopeExactnessUsesOnlyGrantedColumns(t *testing.T) {
	t.Parallel()

	granted := make(map[string]map[string]bool)
	for _, g := range CodeContentReadGrants() {
		if g.Table == "" {
			continue
		}
		if granted[g.Table] == nil {
			granted[g.Table] = make(map[string]bool)
		}
		for _, col := range g.Columns {
			granted[g.Table][col] = true
		}
	}

	required := map[string][]string{
		"content_files":             {"repo_id", "relative_path", "language"},
		"content_entities":          {"repo_id", "relative_path", "metadata"},
		"ingestion_scopes":          {"scope_id", "active_generation_id", "scope_kind", "source_key"},
		"scope_generations":         {"generation_id", "is_delta", "status"},
		"fact_work_items":           {"scope_id", "generation_id", "stage", "domain", "status"},
		"shared_projection_intents": {"scope_id", "generation_id", "projection_domain", "completed_at"},
	}
	for table, cols := range required {
		for _, col := range cols {
			if !granted[table][col] {
				t.Fatalf("column %s.%s used by DeadCodeScopeExactness is missing from CodeContentReadGrants()", table, col)
			}
		}
	}

	// Verify file-coverage denominator never drops code files via artifact_type.
	if strings.Contains(deadCodeScopeExactnessFileCoverageQuery, "artifact_type") {
		t.Fatalf("deadCodeScopeExactnessFileCoverageQuery must not filter out code files by artifact_type")
	}

	// Verify none of the three SQL statements references scope_generations.scope_id
	// (which is intentionally absent from CodeContentReadGrants()).
	for i, sqlText := range []string{
		deadCodeScopeExactnessFileCoverageQuery,
		deadCodeScopeExactnessEntityMetadataQuery,
		deadCodeScopeExactnessGenerationQuery,
	} {
		if strings.Contains(sqlText, "generation.scope_id") || strings.Contains(sqlText, "active_gen.scope_id") {
			t.Fatalf("statement %d references ungranted scope_generations.scope_id", i+1)
		}
	}
}
