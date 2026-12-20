// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// ecosystemBenchFake is a fake graphread.SessionFactory returning
// production-shaped rows for before/after (flag-OFF HTTP relay vs
// flag-ON local compute) microbenchmarks; it measures loopback-HTTP
// dispatch overhead, not graph execution (the live Neo4j scaled proof
// lives in cmd/eshu-api/ecosystem_perf_live_test.go).
type ecosystemBenchFake struct {
	overflow bool
	topRows  []map[string]any
}

func newEcosystemBenchFake(rankCount int, overflow bool) *ecosystemBenchFake {
	rows := make([]map[string]any, 0, rankCount)
	for i := 0; i < rankCount; i++ {
		rows = append(rows, map[string]any{
			"raw_edges":         int64(48000),
			"invalid_uid_edges": int64(0),
			"function_id":       fmt.Sprintf("fn-%04d", i),
			"function_name":     fmt.Sprintf("Handler_%04d", i),
			"file_path":         fmt.Sprintf("pkg/svc/handler_%04d.go", i),
			"function_key":      fmt.Sprintf("uid-%04d", i),
			"incoming":          int64(rankCount - i),
			"outgoing":          int64(i + 1),
			"total_degree":      int64(rankCount + 1),
		})
	}
	return &ecosystemBenchFake{overflow: overflow, topRows: rows}
}

func (f *ecosystemBenchFake) NewReadSession(context.Context) graphread.Session {
	return ecosystemBenchSession{f}
}

func (f *ecosystemBenchFake) Close(context.Context) error { return nil }

type ecosystemBenchSession struct{ f *ecosystemBenchFake }

func (s ecosystemBenchSession) Close(context.Context) error { return nil }

func (s ecosystemBenchSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	switch {
	case cypher == "MATCH (r:Repository) RETURN count(r) AS c":
		return []map[string]any{{"c": int64(320)}}, nil
	case cypher == "MATCH (w:Workload) RETURN count(w) AS c":
		return []map[string]any{{"c": int64(180)}}, nil
	case cypher == "MATCH (p:Platform) RETURN count(p) AS c":
		return []map[string]any{{"c": int64(12)}}, nil
	case cypher == "MATCH (i:WorkloadInstance) RETURN count(i) AS c":
		return []map[string]any{{"c": int64(940)}}, nil
	case strings.Contains(cypher, "invalid_uid_edges"):
		if s.f.overflow {
			return []map[string]any{{"raw_edges": int64(50001), "invalid_uid_edges": int64(0)}}, nil
		}
		rows := s.f.topRows
		if limit, ok := params["rank_limit"].(int); ok && limit > 0 && len(rows) > limit {
			rows = rows[:limit]
		}
		return rows, nil
	case strings.Contains(cypher, "-[r:CALLS]->"):
		return []map[string]any{{"count": int64(48000)}}, nil
	case strings.Contains(cypher, "-[r:IMPORTS]->"):
		return []map[string]any{{"count": int64(19400)}}, nil
	case strings.Contains(cypher, "-[r:INHERITS]->"):
		return []map[string]any{{"count": int64(420)}}, nil
	case strings.Contains(cypher, "-[r:OVERRIDES]->"):
		return []map[string]any{{"count": int64(810)}}, nil
	case strings.Contains(cypher, "-[r:REFERENCES]->"):
		return []map[string]any{{"count": int64(64200)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT f) AS count"):
		return []map[string]any{{"count": int64(6740)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT w) AS count"):
		return []map[string]any{{"count": int64(180)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT p) AS count"):
		return []map[string]any{{"count": int64(12)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT dep) AS count"):
		return []map[string]any{{"count": int64(240)}}, nil
	case strings.Contains(cypher, "RETURN f.language AS language"):
		return []map[string]any{
			{"language": "go", "file_count": int64(4200)},
			{"language": "typescript", "file_count": int64(1900)},
			{"language": "python", "file_count": int64(640)},
		}, nil
	default:
		return nil, fmt.Errorf("unexpected benchmark Cypher: %s", cypher)
	}
}

func benchmarkEcosystemMux(b *testing.B, fake *ecosystemBenchFake) http.Handler {
	b.Helper()
	runner, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI:            "bolt://127.0.0.1:1",
		Username:       "reader",
		Password:       "pw",
		Database:       "neo4j",
		PoolSize:       4,
		ConcurrencyCap: 4,
	})
	if err != nil {
		b.Fatalf("NewQueryRunner: %v", err)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		Graph:                     runner.ForEcosystemLane(),
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		Getenv:                    func(string) string { return "" },
	})
	if err != nil {
		b.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// BenchmarkEcosystemLocalVsRelay measures the flag-OFF unconfigured
// path (post-P8: no relay remains, OFF terminates locally with 503)
// vs flag-ON local compute with zero core hops across
// #219 overview, #407 ecosystem graph-summary, #407 high-fanout repo
// graph-summary, and #407 50,001-edge 422 overflow rejection.
func BenchmarkEcosystemLocalVsRelay(b *testing.B) {
	cases := []struct {
		name       string
		method     string
		target     string
		body       string
		overflow   bool
		wantStatus int
	}{
		{"overview_200", http.MethodGet, ecosystemOverviewPath, "", false, http.StatusOK},
		{"graph_summary_ecosystem_200", http.MethodPost, ecosystemGraphSummaryPath, `{}`, false, http.StatusOK},
		{"graph_summary_repo_hot_200", http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-hot","limit":100}`, false, http.StatusOK},
		{"graph_summary_repo_50001_cap_422", http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-huge"}`, true, http.StatusUnprocessableEntity},
	}

	for _, tc := range cases {
		fake := newEcosystemBenchFake(100, tc.overflow)
		libMux := benchmarkEcosystemMux(b, fake)
		coreSrv := httptest.NewServer(libMux)
		b.Cleanup(coreSrv.Close)

		offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)
		onHandler := NewServer(skeletonTestKey).
			WithEcosystemCompute(true).
			WithEcosystemLibrary(libMux).
			WithEcosystemGraphReady(true).
			Handler(DefaultV0Sunset)

		for _, mode := range []struct {
			name       string
			h          http.Handler
			wantStatus int
		}{
			{"off", offHandler, http.StatusServiceUnavailable},
			{"local", onHandler, tc.wantStatus},
		} {
			b.Run(tc.name+"/"+mode.name, func(b *testing.B) {
				mkReq := func() *http.Request {
					var req *http.Request
					if tc.body != "" {
						req = httptest.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
						req.Header.Set("Content-Type", "application/json")
					} else {
						req = httptest.NewRequest(tc.method, tc.target, nil)
					}
					req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
					return req
				}
				warm := httptest.NewRecorder()
				mode.h.ServeHTTP(warm, mkReq())
				if warm.Code != mode.wantStatus {
					b.Fatalf("warmup %s %s %s: status = %d, want %d", mode.name, tc.method, tc.target, warm.Code, mode.wantStatus)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					rec := httptest.NewRecorder()
					mode.h.ServeHTTP(rec, mkReq())
					if rec.Code != mode.wantStatus {
						b.Fatalf("%s %s: status = %d, want %d", tc.method, tc.target, rec.Code, mode.wantStatus)
					}
				}
			})
		}
	}
}
