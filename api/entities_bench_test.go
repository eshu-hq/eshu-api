// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// Entities local-vs-relay dispatch microbenchmark (epic #69, issues
// #220 GET /api/v0/entities/{entity_id}/context and #408
// POST /api/v0/entities/resolve).
//
// Metric boundary: in-process loopback-HTTP dispatch overhead only
// (flag-OFF serveEntityTerminated relay to an httptest coreserve core
// vs flag-ON serveEntitiesLocal with zero core hops) over in-process
// graphread + database/sql doubles. It does NOT measure real PostgreSQL
// or Neo4j execution; the real scaled dual-store proof lives in
// cmd/eshu-api/entities_perf_live_test.go.

type entitiesBenchCase struct {
	name       string
	method     string
	target     string
	body       string
	wantStatus int
	wantSubstr string
}

var entitiesBenchCases = []entitiesBenchCase{
	{
		name:       "context_neo4j_200",
		method:     http.MethodGet,
		target:     "/api/v0/entities/ent-fn-1/context",
		body:       "",
		wantStatus: http.StatusOK,
		wantSubstr: "handleWire",
	},
	{
		name:       "resolve_repo_scoped_200",
		method:     http.MethodPost,
		target:     entityResolvePath,
		body:       `{"name":"handleWire","entity_type":"Function","repo_id":"repo-1"}`,
		wantStatus: http.StatusOK,
		wantSubstr: "ent-fn-1",
	},
	{
		name:       "resolve_name_first_200",
		method:     http.MethodPost,
		target:     entityResolvePath,
		body:       `{"name":"handleWire"}`,
		wantStatus: http.StatusOK,
		wantSubstr: "ent-fn-1",
	},
}

func newEntitiesBenchLibrary(tb testing.TB) http.Handler {
	tb.Helper()
	q, err := graphread.NewQueryRunner(entitiesFakeDriverFactory{}, graphread.Config{
		URI:            "bolt://127.0.0.1:1",
		Username:       "reader",
		Password:       "pw",
		Database:       "neo4j",
		PoolSize:       4,
		ConcurrencyCap: 4,
	})
	if err != nil {
		tb.Fatalf("NewQueryRunner: %v", err)
	}
	db := sql.OpenDB(entitiesEmptyPGConnector{})
	tb.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     q.ForEntitiesLane(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		Governance:                coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit:           nil,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func newEntitiesBenchPair(tb testing.TB) (offHandler, onHandler http.Handler, coreHits *atomic.Int64) {
	tb.Helper()
	libMux := newEntitiesBenchLibrary(tb)
	var hits atomic.Int64
	coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		libMux.ServeHTTP(w, r)
	}))
	tb.Cleanup(coreSrv.Close)

	offHandler = NewServer(coreSrv.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onHandler = NewServer(coreSrv.URL, skeletonTestKey).
		WithEntitiesCompute(true).
		WithEntitiesLibrary(libMux).
		WithEntitiesGraphReady(true).
		WithEntitiesDBReady(true).
		Handler(DefaultV0Sunset)
	return offHandler, onHandler, &hits
}

func doEntitiesBenchRequest(h http.Handler, tc entitiesBenchCase) *httptest.ResponseRecorder {
	var body io.Reader
	if tc.body != "" {
		body = strings.NewReader(tc.body)
	}
	req := httptest.NewRequest(tc.method, tc.target, body)
	if tc.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestEntitiesBenchDrivesLocalVsRelay proves the benchmark harness's
// flag-ON leg drives serveEntitiesLocal (0 core hits) and its flag-OFF
// leg drives serveEntityTerminated (>0 core hits) with byte-identical
// 200 JSON responses on every benchmarked #220 and #408 case.
func TestEntitiesBenchDrivesLocalVsRelay(t *testing.T) {
	t.Parallel()
	offHandler, onHandler, coreHits := newEntitiesBenchPair(t)

	for _, tc := range entitiesBenchCases {
		hitsBeforeOn := coreHits.Load()
		recOn := doEntitiesBenchRequest(onHandler, tc)
		if recOn.Code != tc.wantStatus {
			t.Fatalf("%s flag-ON status = %d, want %d (body=%s)", tc.name, recOn.Code, tc.wantStatus, recOn.Body.String())
		}
		if got := coreHits.Load() - hitsBeforeOn; got != 0 {
			t.Fatalf("%s flag-ON core hits delta = %d, want 0", tc.name, got)
		}

		hitsBeforeOff := coreHits.Load()
		recOff := doEntitiesBenchRequest(offHandler, tc)
		if recOff.Code != tc.wantStatus {
			t.Fatalf("%s flag-OFF status = %d, want %d (body=%s)", tc.name, recOff.Code, tc.wantStatus, recOff.Body.String())
		}
		if got := coreHits.Load() - hitsBeforeOff; got != 1 {
			t.Fatalf("%s flag-OFF core hits delta = %d, want 1", tc.name, got)
		}

		if recOn.Body.String() != recOff.Body.String() {
			t.Errorf("%s body mismatch:\nON =%s\nOFF=%s", tc.name, recOn.Body.String(), recOff.Body.String())
		}
		if !strings.Contains(recOn.Body.String(), tc.wantSubstr) {
			t.Errorf("%s body missing %q: %s", tc.name, tc.wantSubstr, recOn.Body.String())
		}
	}
}

// BenchmarkEntitiesLocalVsRelay compares BEFORE (flag-OFF HTTP relay
// through serveEntityTerminated) vs AFTER (flag-ON local compute
// through serveEntitiesLocal) on identical #220 context and #408
// resolve request shapes. Measures in-process loopback-HTTP dispatch
// overhead only; real PG + Neo4j scaled timings live in
// cmd/eshu-api/entities_perf_live_test.go.
func BenchmarkEntitiesLocalVsRelay(b *testing.B) {
	offHandler, onHandler, coreHits := newEntitiesBenchPair(b)

	for _, tc := range entitiesBenchCases {
		for _, mode := range []struct {
			name      string
			h         http.Handler
			wantDelta int64
		}{
			{"before_off_relay", offHandler, 1},
			{"after_on_local", onHandler, 0},
		} {
			b.Run(tc.name+"/"+mode.name, func(b *testing.B) {
				hitsBefore := coreHits.Load()
				warm := doEntitiesBenchRequest(mode.h, tc)
				if warm.Code != tc.wantStatus {
					b.Fatalf("%s warmup status = %d, want %d", tc.name, warm.Code, tc.wantStatus)
				}
				if got := coreHits.Load() - hitsBefore; got != mode.wantDelta {
					b.Fatalf("%s warmup core hits delta = %d, want %d", tc.name, got, mode.wantDelta)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					rec := doEntitiesBenchRequest(mode.h, tc)
					if rec.Code != tc.wantStatus {
						b.Fatalf("%s %s: status = %d, want %d", tc.method, tc.target, rec.Code, tc.wantStatus)
					}
				}
			})
		}
	}
}
