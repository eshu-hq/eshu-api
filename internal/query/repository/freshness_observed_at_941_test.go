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
	"github.com/eshu-hq/eshu-api/internal/query/testutil"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/content"
	"github.com/eshu-hq/eshu-api/internal/query/testutil/graph"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope/selection"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/status"
)

// serveEnvelope941 serves one repository route with the truth envelope and
// returns the decoded truth.freshness block.
func serveEnvelope941(t *testing.T, mux *http.ServeMux, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Accept", "application/eshu.envelope+json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if got, want := w.Code, http.StatusOK; got != want {
		t.Fatalf("%s status = %d, want %d; body = %s", path, got, want, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	truth, ok := body["truth"].(map[string]any)
	if !ok {
		t.Fatalf("%s truth = %T, want envelope map; body = %s", path, body["truth"], w.Body.String())
	}
	fresh, ok := truth["freshness"].(map[string]any)
	if !ok {
		t.Fatalf("%s truth.freshness = %T, want map", path, truth["freshness"])
	}
	return fresh
}

func coverageHandler941(indexedAt, now time.Time, available bool) *Handler {
	coverage := querycontract.RepositoryContentCoverage{Available: available}
	if available {
		coverage.FileCount = 42
		coverage.EntityCount = 7
		coverage.FileIndexedAt = indexedAt.Add(-time.Minute)
		coverage.EntityIndexedAt = indexedAt
		coverage.Languages = []querycontract.RepositoryLanguageCount{{Language: "go", FileCount: 42}}
		coverage.EntityTypes = []querycontract.RepositoryEntityTypeCount{{EntityType: "Function", Count: 7}}
	}
	return &Handler{
		Now: func() time.Time { return now },
		Neo4j: graph.FakeRepoGraphReader{
			RunSingleFn: func(_ context.Context, cypher string, _ map[string]any) (map[string]any, error) {
				if strings.Contains(cypher, "count(DISTINCT e)") {
					return nil, nil
				}
				return testutil.RepositoryStatsGraphRow(), nil
			},
			RunFn: func(_ context.Context, _ string, _ map[string]any) ([]map[string]any, error) {
				return nil, nil
			},
		},
		Content: content.FakePortContentStore{
			Coverage:     coverage,
			Repositories: []querycontract.RepositoryCatalogEntry{testutil.RepositoryStatsCatalogEntry()},
			RepoFiles: []querycontract.FileContent{{
				RepoID:       "repo-1",
				RelativePath: "README.md",
				CommitSHA:    "abc123",
				Content:      "# hello\n",
				ContentHash:  "h1",
				LineCount:    1,
				Language:     "markdown",
				IndexedAt:    indexedAt,
			}},
		},
	}
}

// TestRepositoryStatsAndStoryFreshnessObservedAt proves #941 and #13681:
// stats (get_repo_summary), story, and context envelopes stamp
// truth.freshness.observed_at from the loaded content coverage timestamps and
// stay fresh without inventing missing_collector_completion for quiet Git
// repositories whose last commit/index happened more than 24h ago.
func TestRepositoryStatsAndStoryFreshnessObservedAt(t *testing.T) {
	t.Parallel()
	indexedAt := time.Date(2026, 5, 29, 12, 0, 0, 0, time.UTC)
	routes := []string{
		"/api/v0/repositories/repo-1/stats",
		"/api/v0/repositories/repo-1/story",
		"/api/v0/repositories/repo-1/context",
	}
	for _, path := range routes {
		mux := http.NewServeMux()
		coverageHandler941(indexedAt, indexedAt.Add(2*time.Hour), true).Mount(mux)
		fresh := serveEnvelope941(t, mux, path)
		if fresh["state"] != "fresh" || fresh["observed_at"] != "2026-05-29T12:00:00Z" {
			t.Fatalf("%s recent freshness = %v, want fresh at observed_at", path, fresh)
		}
		if _, ok := fresh["cause"]; ok {
			t.Fatalf("%s recent freshness carries an invented cause: %v", path, fresh)
		}

		// Quiet completed repo whose last commit/index was 23 days ago must
		// report observed_at while remaining fresh with no false
		// missing_collector_completion cause (#13681).
		quietMux := http.NewServeMux()
		coverageHandler941(indexedAt, indexedAt.Add(23*24*time.Hour), true).Mount(quietMux)
		quiet := serveEnvelope941(t, quietMux, path)
		if quiet["state"] != "fresh" || quiet["observed_at"] != "2026-05-29T12:00:00Z" {
			t.Fatalf("%s quiet aged freshness = %v, want fresh at observed_at", path, quiet)
		}
		if _, ok := quiet["cause"]; ok {
			t.Fatalf("%s quiet aged freshness invented cause: %v", path, quiet)
		}
		if _, ok := quiet["next_check"]; ok {
			t.Fatalf("%s quiet aged freshness attached next_check to fresh answer: %v", path, quiet)
		}
	}
}

// TestRepositoryStatsFreshnessOmitsObservedAtWithoutCoverage proves the
// additive contract: without loaded coverage evidence the envelope keeps its
// prior shape (fresh, no observed_at, no cause).
func TestRepositoryStatsFreshnessOmitsObservedAtWithoutCoverage(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 29, 14, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	coverageHandler941(time.Time{}, now, false).Mount(mux)
	fresh := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/stats")
	if fresh["state"] != "fresh" {
		t.Fatalf("freshness = %v, want fresh state preserved", fresh)
	}
	if _, ok := fresh["observed_at"]; ok {
		t.Fatalf("freshness carries observed_at without coverage evidence: %v", fresh)
	}
}

// TestRepositoryFreshnessRouteEnforcesVerdictPolicy proves #941 item 2 and
// #13681 on GET /api/v0/repositories/{repo_id}/freshness: a quiet completed
// repository with verdict="current" stays fresh even when its last commit was
// >24h ago, while unselected, behind, unobserved, retiring, or retired
// repositories never claim truth.freshness.state="fresh".
func TestRepositoryFreshnessRouteEnforcesVerdictPolicy(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	quietCurrent := testutil.FullyBuiltRepositoryFreshnessSnapshot()
	quietCurrent.ObservedAt = now.Add(-23 * 24 * time.Hour)
	quietCurrent.Selection = status.RepositoryFreshnessSelection{
		State:             selection.AggregateSelected,
		LiveSelectorCount: 1,
	}
	hQuiet := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: quietCurrent})
	hQuiet.Now = func() time.Time { return now }
	muxQuiet := http.NewServeMux()
	hQuiet.Mount(muxQuiet)
	gotQuiet := serveEnvelope941(t, muxQuiet, "/api/v0/repositories/repo-1/freshness")
	if gotQuiet["state"] != "fresh" || gotQuiet["observed_at"] != quietCurrent.ObservedAt.Format(time.RFC3339) {
		t.Fatalf("quiet current freshness = %v, want fresh at observed_at", gotQuiet)
	}
	if _, hasCause := gotQuiet["cause"]; hasCause {
		t.Fatalf("quiet current freshness invented cause: %v", gotQuiet)
	}

	unobserved := testutil.FullyBuiltRepositoryFreshnessSnapshot()
	unobserved.ObservedAt = now.Add(-time.Hour)
	unobserved.UnobservedPush = &status.RepositoryFreshnessUnobservedPush{
		TargetSHA: "def456", Ref: "refs/heads/main", ReceivedAt: now.Add(-5 * time.Minute),
	}
	hUnobs := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: unobserved})
	hUnobs.Now = func() time.Time { return now }
	muxUnobs := http.NewServeMux()
	hUnobs.Mount(muxUnobs)
	gotUnobs := serveEnvelope941(t, muxUnobs, "/api/v0/repositories/repo-1/freshness")
	if gotUnobs["state"] != "stale" || gotUnobs["cause"] != "missing_collector_completion" {
		t.Fatalf("unobserved freshness = %v, want stale + missing_collector_completion", gotUnobs)
	}

	unselected := testutil.FullyBuiltRepositoryFreshnessSnapshot()
	unselected.ObservedAt = now.Add(-60 * 24 * time.Hour)
	unselected.Selection = status.RepositoryFreshnessSelection{
		State:  selection.AggregateNotSelected,
		Reason: selection.StateNotListed,
	}
	h := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: unselected})
	h.Now = func() time.Time { return now }
	mux := http.NewServeMux()
	h.Mount(mux)
	got := serveEnvelope941(t, mux, "/api/v0/repositories/repo-1/freshness")
	if got["state"] != "stale" || got["cause"] != "missing_collector_completion" || got["observed_at"] != unselected.ObservedAt.Format(time.RFC3339) {
		t.Fatalf("not_selected freshness = %v, want stale + missing_collector_completion at observed_at", got)
	}

	retiring := testutil.FullyBuiltRepositoryFreshnessSnapshot()
	retiring.ObservedAt = now.Add(-15 * 24 * time.Hour)
	retiring.Retirement = &status.RepositoryFreshnessRetirement{State: "pending", RetirementID: "ret-0"}
	hRetiring := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: retiring})
	hRetiring.Now = func() time.Time { return now }
	muxRetiring := http.NewServeMux()
	hRetiring.Mount(muxRetiring)
	gotRetiring := serveEnvelope941(t, muxRetiring, "/api/v0/repositories/repo-1/freshness")
	if gotRetiring["state"] != "stale" || gotRetiring["cause"] != "retention_expired" {
		t.Fatalf("retiring freshness = %v, want stale + retention_expired", gotRetiring)
	}

	retired := testutil.FullyBuiltRepositoryFreshnessSnapshot()
	retired.ObservedAt = now.Add(-30 * 24 * time.Hour)
	retired.Retirement = &status.RepositoryFreshnessRetirement{State: "complete", RetirementID: "ret-1"}
	h2 := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: retired})
	h2.Now = func() time.Time { return now }
	mux2 := http.NewServeMux()
	h2.Mount(mux2)
	gotRetired := serveEnvelope941(t, mux2, "/api/v0/repositories/repo-1/freshness")
	if gotRetired["state"] != "stale" || gotRetired["cause"] != "retention_expired" {
		t.Fatalf("retired freshness = %v, want stale + retention_expired", gotRetired)
	}

	retiredNoGen := status.RepositoryFreshnessSnapshot{
		RepositoryID: "repo-1",
		Retirement:   &status.RepositoryFreshnessRetirement{State: "complete", RetirementID: "ret-2"},
	}
	h3 := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: retiredNoGen})
	h3.Now = func() time.Time { return now }
	mux3 := http.NewServeMux()
	h3.Mount(mux3)
	gotRetiredNoGen := serveEnvelope941(t, mux3, "/api/v0/repositories/repo-1/freshness")
	if gotRetiredNoGen["state"] != "stale" || gotRetiredNoGen["cause"] != "retention_expired" {
		t.Fatalf("retired no-gen freshness = %v, want stale + retention_expired", gotRetiredNoGen)
	}
	if _, hasObs := gotRetiredNoGen["observed_at"]; hasObs {
		t.Fatalf("retired no-gen freshness fabricated observed_at: %v", gotRetiredNoGen)
	}

	agedUnknown := status.RepositoryFreshnessSnapshot{
		RepositoryID: "repo-1",
		Resolved:     false,
		ObservedAt:   now.Add(-48 * time.Hour),
	}
	h4 := repositoryFreshnessTestHandler(&testutil.FakeRepositoryFreshnessReader{Snapshot: agedUnknown})
	h4.Now = func() time.Time { return now }
	mux4 := http.NewServeMux()
	h4.Mount(mux4)
	gotAgedUnknown := serveEnvelope941(t, mux4, "/api/v0/repositories/repo-1/freshness")
	if gotAgedUnknown["state"] != "stale" || gotAgedUnknown["observed_at"] != agedUnknown.ObservedAt.Format(time.RFC3339) {
		t.Fatalf("aged unknown freshness = %v, want stale at observed_at", gotAgedUnknown)
	}
	if _, hasCause := gotAgedUnknown["cause"]; hasCause {
		t.Fatalf("aged unknown freshness invented cause: %v", gotAgedUnknown)
	}
}
