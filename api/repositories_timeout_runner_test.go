// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Repositories stats and coverage timeout proofs through the real
// graphread.QueryRunner (eshu-hq/eshu-api#713): both handlers set plain
// 2 s context.WithTimeout deadlines on their graph reads. Because
// QueryRunner classifies parent deadlines first (matching core's
// Neo4jReader), a plain caller or handler deadline returns the raw
// context.DeadlineExceeded so stats branches on errors.Is(...,
// context.DeadlineExceeded) with its own 504 messages and coverage
// answers its fixed 500s; only QueryRunner's own statement budget
// surfaces the bridged 504 graph-deadline sentinel.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func serveRepositoriesWithContext(handler http.Handler, ctx context.Context, target string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target).WithContext(ctx)
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func repositoriesMuxWithReadTimeout(t *testing.T, seed *repositoriesPGSeed, fake *repositoriesFakeGraph, readTimeout time.Duration) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        repositoriesFakeDB(t, seed),
		Graph:                     repositoriesTestQueryRunner(t, fake).WithReadTimeout(readTimeout),
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestRepositoriesStatsTimeoutThroughRealQueryRunner proves both graph
// legs of GET /api/v0/repositories/{repo_id}/stats under the handler's
// genuine 2 s plain route deadline through the real QueryRunner.
func TestRepositoriesStatsTimeoutThroughRealQueryRunner(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		target  string
		frag    string
		wantMsg string
	}{
		{
			name:    "selector 2s route timeout",
			target:  "/api/v0/repositories/billing-svc/stats",
			frag:    "$repo_selector",
			wantMsg: "repository selector lookup failed",
		},
		{
			name:    "base row 2s route timeout",
			target:  "/api/v0/repositories/repo-current/stats",
			frag:    "{id: $repo_id}",
			wantMsg: "repository stats query failed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seed := repositoriesContentBSeed()
			fake := repositoriesContentGraph(t)
			fake.fail = map[string]error{tc.frag: errFakeHonorCtx}
			_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake), true)

			rec := serveRepositoriesWithContext(handler, context.Background(), tc.target)
			body := rec.Body.String()
			if rec.Code != http.StatusGatewayTimeout || !strings.Contains(body, tc.wantMsg) {
				t.Fatalf("%s = %d %q, want 504 containing %q", tc.name, rec.Code, body, tc.wantMsg)
			}
			if strings.Contains(body, "graph query exceeded its deadline") {
				t.Errorf("%s misclassified plain 2s handler deadline as bridged graph-read deadline: %q", tc.name, body)
			}
			if core.hits != 0 {
				t.Errorf("%s: core hits = %d, want 0", tc.name, core.hits)
			}
			counter.AssertZero(t, "repositories stats real-runner timeout "+tc.name)
		})
	}

	t.Run("statement budget expires before route deadline", func(t *testing.T) {
		t.Parallel()
		seed := repositoriesContentBSeed()
		fake := repositoriesContentGraph(t)
		fake.fail = map[string]error{"{id: $repo_id}": errFakeHonorCtx}
		mux := repositoriesMuxWithReadTimeout(t, seed, fake, 40*time.Millisecond)
		_, handler, core, counter := repositoriesL1Server(t, mux, true)

		rec := serveRepositoriesWithContext(handler, context.Background(), "/api/v0/repositories/repo-current/stats")
		body := rec.Body.String()
		if rec.Code != http.StatusGatewayTimeout || !strings.Contains(body, "graph query exceeded its deadline") {
			t.Fatalf("stats statement budget timeout = %d %q, want 504 containing bridged graph deadline", rec.Code, body)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "repositories stats statement-budget timeout")
	})
}

// TestRepositoriesCoverageTimeoutThroughRealQueryRunner proves both
// graph legs of GET /api/v0/repositories/{repo_id}/coverage through the
// real QueryRunner: the nil-store fallback's genuine 2 s plain deadline
// and a plain caller deadline on selector resolution both return raw
// context.DeadlineExceeded, so coverage answers its fixed 500s matching
// core rather than a bridged 504.
func TestRepositoriesCoverageTimeoutThroughRealQueryRunner(t *testing.T) {
	t.Parallel()

	t.Run("graph fallback 2s route timeout", func(t *testing.T) {
		t.Parallel()
		fake := repositoriesContentGraph(t)
		fake.fail = map[string]error{"REPO_CONTAINS": errFakeHonorCtx}
		mux := repositoriesNilDBMux(t, fake)

		rec := serveRepositoriesWithContext(mux, context.Background(), "/api/v0/repositories/repo-current/coverage")
		body := rec.Body.String()
		if rec.Code != http.StatusInternalServerError || !strings.Contains(body, "repository coverage query failed") {
			t.Fatalf("coverage fallback 2s timeout = %d %q, want 500 containing %q", rec.Code, body, "repository coverage query failed")
		}
		if strings.Contains(body, "graph query exceeded its deadline") {
			t.Errorf("coverage fallback misclassified plain 2s deadline as bridged graph-read deadline: %q", body)
		}
	})

	t.Run("selector plain caller deadline", func(t *testing.T) {
		t.Parallel()
		seed := repositoriesContentBSeed()
		fake := repositoriesContentGraph(t)
		fake.fail = map[string]error{"$repo_selector": errFakeHonorCtx}
		_, handler, core, counter := repositoriesL1Server(t, repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), fake), true)

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		rec := serveRepositoriesWithContext(handler, ctx, "/api/v0/repositories/billing-svc/coverage")
		body := rec.Body.String()
		if rec.Code != http.StatusInternalServerError || !strings.Contains(body, "repository selector lookup failed") {
			t.Fatalf("coverage selector caller deadline = %d %q, want 500 containing %q", rec.Code, body, "repository selector lookup failed")
		}
		if strings.Contains(body, "graph query exceeded its deadline") {
			t.Errorf("coverage selector misclassified plain caller deadline as bridged graph-read deadline: %q", body)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "repositories coverage selector caller deadline")
	})

	t.Run("statement budget expires during selector lookup", func(t *testing.T) {
		t.Parallel()
		seed := repositoriesContentBSeed()
		fake := repositoriesContentGraph(t)
		fake.fail = map[string]error{"$repo_selector": errFakeHonorCtx}
		mux := repositoriesMuxWithReadTimeout(t, seed, fake, 40*time.Millisecond)
		_, handler, core, counter := repositoriesL1Server(t, mux, true)

		rec := serveRepositoriesWithContext(handler, context.Background(), "/api/v0/repositories/billing-svc/coverage")
		body := rec.Body.String()
		if rec.Code != http.StatusGatewayTimeout || !strings.Contains(body, "graph query exceeded its deadline") {
			t.Fatalf("coverage statement budget timeout = %d %q, want 504 containing bridged graph deadline", rec.Code, body)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "repositories coverage statement-budget timeout")
	})
}
