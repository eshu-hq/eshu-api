// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestRepositoryLanguageInventoryReadsCoverageSummariesFirst13599 proves
// #13599 Part A: language-inventory reads repository_content_coverage_summaries
// in one statement and unions only unsummarized repositories from content_files
// via the missing_repos anti-join CTE (loose index skip-scan over
// content_files(repo_id) when unscoped, or granted IDs when scoped).
func TestRepositoryLanguageInventoryReadsCoverageSummariesFirst13599(t *testing.T) {
	t.Parallel()

	indexedAt := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)

	t.Run("unscoped uses skip-scan missing_repos anti-join with summary union", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
			columns: []string{"language", "repository_count", "file_count", "last_indexed_at"},
			rows: [][]driver.Value{
				{"go", int64(420), int64(18200), indexedAt},
				{"typescript", int64(135), int64(7140), indexedAt.Add(-time.Minute)},
			},
		}})

		rows, err := NewContentReader(db).RepositoryLanguageInventory(context.Background(), 50, 0, true, nil, nil)
		if err != nil {
			t.Fatalf("RepositoryLanguageInventory() error = %v", err)
		}
		if len(rows) != 2 || rows[0].Language != "go" || rows[0].RepositoryCount != 420 || rows[0].FileCount != 18200 {
			t.Fatalf("rows = %#v, want go(420/18200) and typescript", rows)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		q := recorder.queries[0]
		for _, want := range []string{
			"WITH RECURSIVE distinct_content_repos(repo_id) AS",
			"missing_repos AS MATERIALIZED",
			"WHERE NOT EXISTS",
			"FROM repository_content_coverage_summaries s",
			"jsonb_array_elements(s.languages)",
			"UNION ALL",
			"FROM missing_repos mr",
			"JOIN content_files cf ON cf.repo_id = mr.repo_id",
			"ORDER BY repository_count DESC, file_count DESC, language",
		} {
			if !strings.Contains(q, want) {
				t.Fatalf("query missing %q:\n%s", want, q)
			}
		}
	})

	t.Run("scoped computes missing_repos directly from granted IDs without recursive scan", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
			columns: []string{"language", "repository_count", "file_count", "last_indexed_at"},
			rows:    [][]driver.Value{{"go", int64(1), int64(12), indexedAt}},
		}})

		rows, err := NewContentReader(db).RepositoryLanguageInventory(
			context.Background(), 10, 0, false, []string{"repository:r1"}, []string{"scope:s1"},
		)
		if err != nil {
			t.Fatalf("RepositoryLanguageInventory() error = %v", err)
		}
		if len(rows) != 1 || rows[0].Language != "go" || rows[0].FileCount != 12 {
			t.Fatalf("rows = %#v, want go(1/12)", rows)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		q := recorder.queries[0]
		if strings.Contains(q, "WITH RECURSIVE") {
			t.Fatalf("scoped query should derive missing_repos from granted IDs, not recursive scan:\n%s", q)
		}
		for _, want := range []string{
			"missing_repos AS MATERIALIZED",
			"unnest(coalesce($3::text[], ARRAY[]::text[]))",
			"unnest(coalesce($4::text[], ARRAY[]::text[]))",
			"AND (s.repo_id = ANY($3) OR s.repo_id = ANY($4))",
			"FROM missing_repos mr",
		} {
			if !strings.Contains(q, want) {
				t.Fatalf("scoped query missing %q:\n%s", want, q)
			}
		}
	})
}

// TestRepositoryLanguageInventoryFallsBackOn42P01AndPropagatesOtherErrors13599
// proves fallback to content_files triggers on undefined summary table (42P01),
// while zero-row results from an existing summary table return directly (since
// empty/partial summaries are already unioned in-statement via missing_repos)
// and non-42P01 errors propagate without falling back.
func TestRepositoryLanguageInventoryFallsBackOn42P01AndPropagatesOtherErrors13599(t *testing.T) {
	t.Parallel()

	indexedAt := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)

	t.Run("missing table 42P01 falls back to content_files", func(t *testing.T) {
		t.Parallel()

		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{
				columns:       []string{"language", "repository_count", "file_count", "last_indexed_at"},
				err:           &pgconn.PgError{Code: "42P01", Message: `relation "repository_content_coverage_summaries" does not exist`},
				queryContains: []string{"FROM repository_content_coverage_summaries"},
			},
			{
				columns:       []string{"language", "repository_count", "file_count", "last_indexed_at"},
				rows:          [][]driver.Value{{"go", int64(3), int64(30), indexedAt}},
				queryContains: []string{"FROM content_files"},
			},
		})
		rows, err := NewContentReader(db).RepositoryLanguageInventory(context.Background(), 10, 0, true, nil, nil)
		if err != nil {
			t.Fatalf("RepositoryLanguageInventory() error = %v", err)
		}
		if len(rows) != 1 || rows[0].Language != "go" || rows[0].FileCount != 30 {
			t.Fatalf("rows = %#v, want fallback go(3/30)", rows)
		}
	})

	t.Run("zero matching rows returns empty in one statement without extra fallback", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{
			{
				columns: []string{"language", "repository_count", "file_count", "last_indexed_at"},
				rows:    nil,
			},
		})
		rows, err := NewContentReader(db).RepositoryLanguageInventory(context.Background(), 10, 100, true, nil, nil)
		if err != nil {
			t.Fatalf("RepositoryLanguageInventory() error = %v", err)
		}
		if len(rows) != 0 {
			t.Fatalf("rows = %#v, want empty", rows)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
	})

	t.Run("non-42P01 error propagates without falling back", func(t *testing.T) {
		t.Parallel()

		boom := &pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"}
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{
				columns:       []string{"language", "repository_count", "file_count", "last_indexed_at"},
				err:           boom,
				queryContains: []string{"FROM repository_content_coverage_summaries"},
			},
		})
		_, err := NewContentReader(db).RepositoryLanguageInventory(context.Background(), 10, 0, true, nil, nil)
		if err == nil || !errors.Is(err, boom) {
			t.Fatalf("error = %v, want wrapped timeout error", err)
		}
	})
}

// TestReadRepositoriesByLanguageReadsSummariesAndFallsBack13599 proves
// ReadRepositoriesByLanguage, ListRepositoriesByLanguage, and
// CountRepositoriesByLanguage union unsummarized repositories via missing_repos
// in one query and fall back to content_files directly on 42P01.
func TestReadRepositoriesByLanguageReadsSummariesAndFallsBack13599(t *testing.T) {
	t.Parallel()

	indexedAt := time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	cols := []string{
		"repository_count", "total_file_count", "aggregate_indexed_at",
		"repo_id", "repo_name", "path", "local_path", "remote_url", "repo_slug", "has_remote",
		"language", "file_count", "page_indexed_at",
	}

	t.Run("ReadRepositoriesByLanguage unions missing_repos in one query", func(t *testing.T) {
		t.Parallel()

		db, recorder := openRecordingContentReaderDB(t, []recordingContentReaderQueryResult{{
			columns: cols,
			rows: [][]driver.Value{{
				int64(1), int64(12), indexedAt,
				"repository:web", "web", "/src/web", "/src/web", "https://example.test/web", "acme/web", true,
				"typescript", int64(12), indexedAt,
			}},
		}})
		agg, repos, err := NewContentReader(db).ReadRepositoriesByLanguage(context.Background(), []string{"typescript", "tsx"}, 10, 0, true, nil, nil)
		if err != nil {
			t.Fatalf("ReadRepositoriesByLanguage() error = %v", err)
		}
		if agg.RepositoryCount != 1 || agg.FileCount != 12 || len(repos) != 1 {
			t.Fatalf("agg=%#v repos=%#v", agg, repos)
		}
		if len(recorder.queries) != 1 {
			t.Fatalf("queries = %d, want 1", len(recorder.queries))
		}
		for _, want := range []string{
			"WITH RECURSIVE distinct_content_repos(repo_id) AS",
			"missing_repos AS MATERIALIZED",
			"FROM repository_content_coverage_summaries s",
			"UNION ALL",
			"FROM missing_repos mr",
		} {
			if !strings.Contains(recorder.queries[0], want) {
				t.Fatalf("query missing %q:\n%s", want, recorder.queries[0])
			}
		}
	})

	t.Run("ReadRepositoriesByLanguage 42P01 falls back to content_files", func(t *testing.T) {
		t.Parallel()

		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{
				columns:       cols,
				err:           &pgconn.PgError{Code: "42P01", Message: `relation "repository_content_coverage_summaries" does not exist`},
				queryContains: []string{"FROM repository_content_coverage_summaries"},
			},
			{
				columns: cols,
				rows: [][]driver.Value{{
					int64(1), int64(5), indexedAt,
					"repository:api", "api", "/src/api", "/src/api", "", "acme/api", false,
					"go", int64(5), indexedAt,
				}},
				queryContains: []string{"FROM content_files"},
			},
		})
		agg, repos, err := NewContentReader(db).ReadRepositoriesByLanguage(context.Background(), []string{"go"}, 10, 0, true, nil, nil)
		if err != nil {
			t.Fatalf("ReadRepositoriesByLanguage() error = %v", err)
		}
		if agg.RepositoryCount != 1 || agg.FileCount != 5 || len(repos) != 1 || repos[0].Repository.ID != "repository:api" {
			t.Fatalf("agg=%#v repos=%#v", agg, repos)
		}
	})

	t.Run("CountRepositoriesByLanguage 42P01 falls back to content_files", func(t *testing.T) {
		t.Parallel()

		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{
				columns:       []string{"repository_count", "file_count", "last_indexed_at"},
				err:           &pgconn.PgError{Code: "42P01", Message: `relation "repository_content_coverage_summaries" does not exist`},
				queryContains: []string{"FROM repository_content_coverage_summaries", "missing_repos AS MATERIALIZED"},
			},
			{
				columns:       []string{"repository_count", "file_count", "last_indexed_at"},
				rows:          [][]driver.Value{{int64(4), int64(40), indexedAt}},
				queryContains: []string{"FROM content_files"},
			},
		})
		agg, err := NewContentReader(db).CountRepositoriesByLanguage(context.Background(), []string{"go"}, true, nil, nil)
		if err != nil {
			t.Fatalf("CountRepositoriesByLanguage() error = %v", err)
		}
		if agg.RepositoryCount != 4 || agg.FileCount != 40 {
			t.Fatalf("agg = %#v, want 4/40", agg)
		}
	})

	t.Run("ListRepositoriesByLanguage 42P01 falls back to content_files", func(t *testing.T) {
		t.Parallel()

		listCols := []string{
			"repo_id", "repo_name", "path", "local_path", "remote_url", "repo_slug", "has_remote",
			"language", "file_count", "last_indexed_at",
		}
		db := openContentReaderTestDB(t, []contentReaderQueryResult{
			{
				columns:       listCols,
				err:           &pgconn.PgError{Code: "42P01", Message: `relation "repository_content_coverage_summaries" does not exist`},
				queryContains: []string{"FROM repository_content_coverage_summaries", "missing_repos AS MATERIALIZED"},
			},
			{
				columns: listCols,
				rows: [][]driver.Value{{
					"repository:svc", "svc", "/src/svc", "/src/svc", "", "acme/svc", false,
					"go", int64(9), indexedAt,
				}},
				queryContains: []string{"FROM content_files"},
			},
		})
		repos, err := NewContentReader(db).ListRepositoriesByLanguage(context.Background(), []string{"go"}, 10, 0, true, nil, nil)
		if err != nil {
			t.Fatalf("ListRepositoriesByLanguage() error = %v", err)
		}
		if len(repos) != 1 || repos[0].Repository.ID != "repository:svc" || repos[0].FileCount != 9 {
			t.Fatalf("repos = %#v, want svc(9)", repos)
		}
	})
}

type benchLangReadStore struct {
	db.ReadStore
	rows [][]any
}

func (s *benchLangReadStore) QueryContext(context.Context, string, ...any) (db.Rows, error) {
	return &benchLangRows{rows: s.rows, idx: -1}, nil
}

func (s *benchLangReadStore) QueryRowContext(context.Context, string, ...any) db.Row {
	return nil
}

type benchLangRows struct {
	rows [][]any
	idx  int
}

func (r *benchLangRows) Next() bool {
	r.idx++
	return r.idx < len(r.rows)
}

func (r *benchLangRows) Scan(dest ...any) error {
	row := r.rows[r.idx]
	for i, d := range dest {
		switch dst := d.(type) {
		case *string:
			*dst = row[i].(string)
		case *int64:
			*dst = row[i].(int64)
		case *sql.NullTime:
			*dst = row[i].(sql.NullTime)
		case *sql.NullString:
			*dst = row[i].(sql.NullString)
		case *sql.NullBool:
			*dst = row[i].(sql.NullBool)
		case *sql.NullInt64:
			*dst = row[i].(sql.NullInt64)
		default:
			return fmt.Errorf("unsupported scan dest %T", d)
		}
	}
	return nil
}

func (r *benchLangRows) Close() error { return nil }
func (r *benchLangRows) Err() error   { return nil }

// BenchmarkRepositoryLanguageInventoryFromSummaries13599 is a Go row-scanning
// and slice-assembly microbenchmark over canned summary rows; it measures only
// in-process decoding overhead, not PostgreSQL query execution.
func BenchmarkRepositoryLanguageInventoryFromSummaries13599(b *testing.B) {
	indexedAt := sql.NullTime{Time: time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC), Valid: true}
	sampleRows := make([][]any, 47)
	for i := range sampleRows {
		sampleRows[i] = []any{
			fmt.Sprintf("lang-%02d", i),
			int64(820 - i*10),
			int64((820 - i*10) * 15),
			indexedAt,
		}
	}
	reader := NewContentReaderWithReadStore(&benchLangReadStore{rows: sampleRows})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rows, err := reader.RepositoryLanguageInventory(ctx, 100, 0, true, nil, nil)
		if err != nil || len(rows) != 47 {
			b.Fatalf("RepositoryLanguageInventory() len=%d err=%v", len(rows), err)
		}
	}
}

// BenchmarkReadRepositoriesByLanguageFromSummaries13599 is a Go row-scanning
// and map-assembly microbenchmark over canned summary rows; it measures only
// in-process decoding overhead, not PostgreSQL query execution.
func BenchmarkReadRepositoriesByLanguageFromSummaries13599(b *testing.B) {
	indexedAt := sql.NullTime{Time: time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC), Valid: true}
	sampleRows := make([][]any, 100)
	for i := range sampleRows {
		id := fmt.Sprintf("repository:r_%04d", i)
		name := fmt.Sprintf("repo-%04d", i)
		sampleRows[i] = []any{
			int64(820), int64(50900), indexedAt,
			sql.NullString{String: id, Valid: true},
			sql.NullString{String: name, Valid: true},
			sql.NullString{String: "/src/" + name, Valid: true},
			sql.NullString{String: "/src/" + name, Valid: true},
			sql.NullString{String: "https://example.test/" + name, Valid: true},
			sql.NullString{String: "org/" + name, Valid: true},
			sql.NullBool{Bool: true, Valid: true},
			sql.NullString{String: "go", Valid: true},
			sql.NullInt64{Int64: int64(500 - i), Valid: true},
			indexedAt,
		}
	}
	reader := NewContentReaderWithReadStore(&benchLangReadStore{rows: sampleRows})
	ctx := context.Background()
	langs := []string{"go"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		agg, repos, err := reader.ReadRepositoriesByLanguage(ctx, langs, 100, 0, true, nil, nil)
		if err != nil || agg.RepositoryCount != 820 || len(repos) != 100 {
			b.Fatalf("ReadRepositoriesByLanguage() agg=%#v len=%d err=%v", agg, len(repos), err)
		}
	}
}
