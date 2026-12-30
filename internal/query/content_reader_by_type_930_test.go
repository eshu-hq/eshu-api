// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"database/sql/driver"
	"reflect"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestRepositoryEntityTypePresenceReadsCoverageSummariesFirst930 pins
// eshu-hq/eshu-api#930: RepositoryEntityTypePresence must read the precomputed
// repository_content_coverage_summaries rollup first and skip content_entities
// completely when every requested repository has a summary row (even when a
// covered repository has zero matching infrastructure entity types).
func TestRepositoryEntityTypePresenceReadsCoverageSummariesFirst930(t *testing.T) {
	t.Parallel()

	repoIDs := []string{"repo-1", "repo-2", "repo-3"}
	entityTypes := []string{"K8sResource", "TerraformResource"}
	wantIDs, err := array.Of(repoIDs).Value()
	if err != nil {
		t.Fatalf("array.Of(repoIDs).Value() error = %v", err)
	}
	db := openContentReaderTestDB(t, []contentReaderQueryResult{{
		columns: []string{"repo_id", "entity_types"},
		rows: [][]driver.Value{
			{"repo-1", []byte(`[{"entity_type":"TerraformResource","count":3},{"entity_type":"K8sResource","count":1},{"entity_type":"Function","count":50}]`)},
			{"repo-2", []byte(`[{"entity_type":"Function","count":20},{"entity_type":"K8sResource","count":0}]`)},
			{"repo-3", []byte(`[]`)},
		},
		queryContains: []string{"repository_content_coverage_summaries"},
		queryContainsInOrder: []string{
			"SELECT repo_id, entity_types",
			"FROM repository_content_coverage_summaries",
			"WHERE repo_id = ANY($1::text[])",
		},
		wantArgs: []driver.Value{wantIDs},
	}})

	got, err := NewContentReader(db).RepositoryEntityTypePresence(context.Background(), repoIDs, entityTypes)
	if err != nil {
		t.Fatalf("RepositoryEntityTypePresence() error = %v, want nil", err)
	}
	want := map[string][]string{
		"repo-1": {"K8sResource", "TerraformResource"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RepositoryEntityTypePresence() = %#v, want %#v", got, want)
	}
}

// TestRepositoryEntityTypePresenceFallsBackOnlyForMissingSummaries930 proves
// that repositories absent from repository_content_coverage_summaries still
// fall back to content_entities without re-scanning covered repositories.
func TestRepositoryEntityTypePresenceFallsBackOnlyForMissingSummaries930(t *testing.T) {
	t.Parallel()

	repoIDs := []string{"repo-covered", "repo-missing"}
	entityTypes := []string{"K8sResource", "TerraformResource"}
	wantAllIDs, err := array.Of(repoIDs).Value()
	if err != nil {
		t.Fatalf("array.Of(repoIDs).Value() error = %v", err)
	}
	wantMissingIDs, err := array.Of([]string{"repo-missing"}).Value()
	if err != nil {
		t.Fatalf("array.Of(missing).Value() error = %v", err)
	}
	wantTypes, err := array.Of(entityTypes).Value()
	if err != nil {
		t.Fatalf("array.Of(entityTypes).Value() error = %v", err)
	}
	db := openContentReaderTestDB(t, []contentReaderQueryResult{
		{
			columns: []string{"repo_id", "entity_types"},
			rows: [][]driver.Value{
				{"repo-covered", []byte(`[{"entity_type":"K8sResource","count":2}]`)},
			},
			queryContains: []string{"repository_content_coverage_summaries"},
			queryContainsInOrder: []string{
				"FROM repository_content_coverage_summaries",
				"WHERE repo_id = ANY($1::text[])",
			},
			wantArgs: []driver.Value{wantAllIDs},
		},
		{
			columns: []string{"repo_id", "entity_type"},
			rows: [][]driver.Value{
				{"repo-missing", "TerraformResource"},
			},
			queryContainsInOrder: []string{
				"FROM content_entities",
				"WHERE repo_id = ANY($1::text[]) AND entity_type = ANY($2::text[])",
				"GROUP BY repo_id, entity_type",
			},
			wantArgs: []driver.Value{pgx.QueryExecModeCacheDescribe, wantMissingIDs, wantTypes},
		},
	})

	got, err := NewContentReader(db).RepositoryEntityTypePresence(context.Background(), repoIDs, entityTypes)
	if err != nil {
		t.Fatalf("RepositoryEntityTypePresence() error = %v, want nil", err)
	}
	want := map[string][]string{
		"repo-covered": {"K8sResource"},
		"repo-missing": {"TerraformResource"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RepositoryEntityTypePresence() = %#v, want %#v", got, want)
	}
}

// TestRepositoryEntityTypePresenceFallsBackOnUndefinedSummaryTable930 proves
// that an older schema without repository_content_coverage_summaries (42P01)
// falls back cleanly to content_entities.
func TestRepositoryEntityTypePresenceFallsBackOnUndefinedSummaryTable930(t *testing.T) {
	t.Parallel()

	repoIDs := []string{"repo-1"}
	entityTypes := []string{"K8sResource"}
	wantIDs, err := array.Of(repoIDs).Value()
	if err != nil {
		t.Fatalf("array.Of(repoIDs).Value() error = %v", err)
	}
	wantTypes, err := array.Of(entityTypes).Value()
	if err != nil {
		t.Fatalf("array.Of(entityTypes).Value() error = %v", err)
	}
	db := openContentReaderTestDB(t, []contentReaderQueryResult{
		{
			columns:       []string{"repo_id", "entity_types"},
			err:           &pgconn.PgError{Code: "42P01", Message: `relation "repository_content_coverage_summaries" does not exist`},
			queryContains: []string{"repository_content_coverage_summaries"},
			queryContainsInOrder: []string{
				"FROM repository_content_coverage_summaries",
			},
			wantArgs: []driver.Value{wantIDs},
		},
		{
			columns: []string{"repo_id", "entity_type"},
			rows: [][]driver.Value{
				{"repo-1", "K8sResource"},
			},
			queryContainsInOrder: []string{
				"FROM content_entities",
			},
			wantArgs: []driver.Value{pgx.QueryExecModeCacheDescribe, wantIDs, wantTypes},
		},
	})

	got, err := NewContentReader(db).RepositoryEntityTypePresence(context.Background(), repoIDs, entityTypes)
	if err != nil {
		t.Fatalf("RepositoryEntityTypePresence() error = %v, want nil", err)
	}
	want := map[string][]string{"repo-1": {"K8sResource"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RepositoryEntityTypePresence() = %#v, want %#v", got, want)
	}
}
