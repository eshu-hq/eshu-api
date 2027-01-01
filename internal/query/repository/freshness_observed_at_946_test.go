// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	repoquery "github.com/eshu-hq/eshu-api/internal/query/querycontract/repository"
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
)

type branchesFreshnessStore946 struct {
	content.FakePortContentStore
	refs []repoquery.RepositoryRef
}

func (s branchesFreshnessStore946) ListRepositoryRefs(context.Context, string) ([]repoquery.RepositoryRef, error) {
	return s.refs, nil
}

// TestRepositoryBranchesFreshnessObservedAt946 proves #946 item 1 and item 3 on
// GET /api/v0/repositories/{repo_id}/branches: source-backed refs and the
// coverage fallback both stamp truth.freshness.observed_at without fabricating
// missing_collector_completion on quiet aged Git repositories.
func TestRepositoryBranchesFreshnessObservedAt946(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	observedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	indexedAt := time.Date(2026, 5, 29, 12, 5, 0, 0, time.UTC)
	quietNow := observedAt.Add(30 * 24 * time.Hour)

	baseGraph := graph.FakeRepoGraphReader{
		RunSingleFn: func(_ context.Context, _ string, _ map[string]any) (map[string]any, error) {
			return testutil.RepositoryStatsGraphRow(), nil
		},
	}

	t.Run("source-backed refs prefer newest observed_at", func(t *testing.T) {
		t.Parallel()
		store := branchesFreshnessStore946{
			FakePortContentStore: content.FakePortContentStore{
				Repositories: []querycontract.RepositoryCatalogEntry{testutil.RepositoryStatsCatalogEntry()},
			},
			refs: []repoquery.RepositoryRef{
				{Name: "main", Kind: "branch", HeadSHA: "aaa", Default: true, ObservedAt: observedAt, IndexedAt: indexedAt},
				{Name: "v1.0.0", Kind: "tag", HeadSHA: "bbb", ObservedAt: older, IndexedAt: older},
			},
		}
		mux := http.NewServeMux()
		(&Handler{Now: func() time.Time { return quietNow }, Neo4j: baseGraph, Content: store}).Mount(mux)
		fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/branches")
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:00:00Z" {
			t.Fatalf("branches refs freshness = %v, want fresh at newest ref observed_at", fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("branches refs invented cause: %v", fresh)
		}
		if _, ok := fresh["next_check"]; ok {
			t.Fatalf("branches refs attached next_check to fresh answer: %v", fresh)
		}
	})

	t.Run("source-backed refs fall back to indexed_at when observed_at is zero", func(t *testing.T) {
		t.Parallel()
		store := branchesFreshnessStore946{
			FakePortContentStore: content.FakePortContentStore{
				Repositories: []querycontract.RepositoryCatalogEntry{testutil.RepositoryStatsCatalogEntry()},
			},
			refs: []repoquery.RepositoryRef{
				{Name: "main", Kind: "branch", HeadSHA: "aaa", Default: true, IndexedAt: indexedAt},
			},
		}
		mux := http.NewServeMux()
		(&Handler{Now: func() time.Time { return quietNow }, Neo4j: baseGraph, Content: store}).Mount(mux)
		fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/branches")
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:05:00Z" {
			t.Fatalf("branches indexed_at fallback freshness = %v, want fresh at ref indexed_at", fresh)
		}
	})

	t.Run("commit fallback stamps coverage indexed_at", func(t *testing.T) {
		t.Parallel()
		mux := http.NewServeMux()
		coverageHandler941(indexedAt, quietNow, true).Mount(mux)
		fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/branches")
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:05:00Z" {
			t.Fatalf("branches fallback freshness = %v, want fresh at coverage indexed_at", fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("branches fallback invented cause: %v", fresh)
		}
		if _, ok := fresh["next_check"]; ok {
			t.Fatalf("branches fallback attached next_check to fresh answer: %v", fresh)
		}
	})
}

// TestRepositoryCoverageFreshnessObservedAt946 proves #946 item 1 and item 3 on
// GET /api/v0/repositories/{repo_id}/coverage: envelope callers receive
// truth.freshness.observed_at stamped from coverage indexed_at without false
// staleness on quiet aged Git repositories, while plain JSON callers keep the
// unchanged raw coverage body.
func TestRepositoryCoverageFreshnessObservedAt946(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	quietNow := indexedAt.Add(30 * 24 * time.Hour)

	mux := http.NewServeMux()
	coverageHandler941(indexedAt, quietNow, true).Mount(mux)

	fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/coverage")
	if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:00:00Z" {
		t.Fatalf("coverage quiet aged freshness = %v, want fresh at coverage indexed_at", fresh)
	}
	if _, ok := fresh["cause"]; ok {
		t.Fatalf("coverage invented cause: %v", fresh)
	}
	if _, ok := fresh["next_check"]; ok {
		t.Fatalf("coverage attached next_check to fresh answer: %v", fresh)
	}

	// Plain JSON request without envelope Accept keeps raw payload shape.
	req := httptest.NewRequest(http.MethodGet, "/api/v0/repositories/repo-1/coverage", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("plain coverage status = %d; body = %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode plain coverage: %v", err)
	}
	if raw["repo_id"] != "repo-1" || raw["completeness_state"] != "content_only" {
		t.Fatalf("plain coverage body = %v, want raw coverage payload", raw)
	}
	if _, hasTruth := raw["truth"]; hasTruth {
		t.Fatalf("plain coverage unexpectedly wrapped in envelope: %v", raw)
	}

	// Without content coverage, envelope omits observed_at and keeps fresh.
	noCovMux := http.NewServeMux()
	hNoCov := coverageHandler941(time.Time{}, quietNow, false)
	hNoCov.Neo4j = graph.FakeRepoGraphReader{
		RunSingleFn: func(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
			if strings.Contains(cypher, "count(DISTINCT e)") {
				return map[string]any{"file_count": int64(3), "entity_count": int64(9)}, nil
			}
			return testutil.RepositoryStatsGraphRow(), nil
		},
	}
	hNoCov.Mount(noCovMux)
	noCovFresh := serveEnvelope941(t, noCovMux, "/api/v0/repositories/repo-1/coverage")
	if noCovFresh["state"] != "fresh" {
		t.Fatalf("no-coverage freshness = %v, want fresh", noCovFresh)
	}
	if _, ok := noCovFresh["observed_at"]; ok {
		t.Fatalf("no-coverage freshness fabricated observed_at: %v", noCovFresh)
	}
}
