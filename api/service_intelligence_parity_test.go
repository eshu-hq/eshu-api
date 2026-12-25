// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

type serviceIntelParityGraph struct {
	ambiguous bool
}

func (g serviceIntelParityGraph) Run(ctx context.Context, cypher string, params map[string]any) ([]map[string]any, error) {
	if g.ambiguous && strings.Contains(cypher, "MATCH (w:Workload)") {
		if svc, _ := params["service_name"].(string); svc == "ambig" {
			return []map[string]any{
				{"id": "workload:repo-a:ambig", "name": "ambig", "kind": "service", "repo_id": "repo-a", "repo_name": "repo-a", "environment": "prod"},
				{"id": "workload:repo-b:ambig", "name": "ambig", "kind": "service", "repo_id": "repo-b", "repo_name": "repo-b", "environment": "prod"},
			}, nil
		}
	}
	return servicesFakeGraph{}.Run(ctx, cypher, params)
}

func (g serviceIntelParityGraph) RunSingle(ctx context.Context, cypher string, params map[string]any) (map[string]any, error) {
	return servicesFakeGraph{}.RunSingle(ctx, cypher, params)
}

func newServiceIntelParityLibrary(t *testing.T, ambiguous bool) http.Handler {
	t.Helper()
	db := sql.OpenDB(servicesEmptyPGConnector{})
	supplyDB := sql.OpenDB(servicesEmptyPGConnector{})
	t.Cleanup(func() {
		_ = db.Close()
		_ = supplyDB.Close()
	})
	mux := http.NewServeMux()
	if err := localquery.MountServiceIntelligenceReport(mux, localquery.ServiceIntelligenceReportDeps{
		DB:                    db,
		SupplyChainDB:         supplyDB,
		Graph:                 serviceIntelParityGraph{ambiguous: ambiguous},
		GraphBackend:          localquery.GraphBackendNeo4j,
		ReadImpactFromWinners: false,
		Profile:               localquery.QueryProfile("production"),
		Getenv:                func(string) string { return "" },
		Logger:                slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("MountServiceIntelligenceReport: %v", err)
	}
	return mux
}

// TestServiceIntelligenceReportDifferentialParity proves byte-identical parity
// for GET /api/v0/services/{service_name}/intelligence-report against BOTH
// flag-OFF relay to the mounted coreserve handler and direct mux invocation
// across 200 plain/envelope, 404 unknown, 409 ambiguous, /api/v1 alias, and
// trailing-slash 404.
func TestServiceIntelligenceReportDifferentialParity(t *testing.T) {
	t.Parallel()

	library := newServiceIntelParityLibrary(t, true)
	upstream := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Mirror core's auth middleware injecting shared auth before the mounted handler.
		library.ServeHTTP(w, r.WithContext(localquery.ContextWithSharedAuthContext(r.Context())))
	}))
	t.Cleanup(upstream.Close)

	onHandler := newReadyServiceIntelServer(upstream.URL, library).Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
	}{
		{"200 plain", "/api/v0/services/payments/intelligence-report", "", http.StatusOK},
		{"200 envelope", "/api/v0/services/payments/intelligence-report", EnvelopeMIME, http.StatusOK},
		{"v1 alias plain", "/api/v1/services/payments/intelligence-report", "", http.StatusOK},
		{"v1 alias envelope", "/api/v1/services/payments/intelligence-report", EnvelopeMIME, http.StatusOK},
		{"404 unknown", "/api/v0/services/missing/intelligence-report", "", http.StatusNotFound},
		{"404 unknown envelope", "/api/v0/services/missing/intelligence-report", EnvelopeMIME, http.StatusNotFound},
		{"409 ambiguous plain", "/api/v0/services/ambig/intelligence-report", "", http.StatusConflict},
		{"409 ambiguous envelope", "/api/v0/services/ambig/intelligence-report", EnvelopeMIME, http.StatusConflict},
		{"trailing slash 404", "/api/v0/services/payments/intelligence-report/", "", http.StatusNotFound},
	}

	serve := func(h http.Handler, target, accept string, injectSharedAuth bool) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, target)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if injectSharedAuth {
			req = req.WithContext(localquery.ContextWithSharedAuthContext(req.Context()))
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := serve(onHandler, tc.target, tc.accept, false)
			gotOff := serve(offHandler, tc.target, tc.accept, false)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			wantOff := http.StatusServiceUnavailable
			if strings.HasSuffix(tc.target, "/") {
				wantOff = http.StatusNotFound
			}
			if gotOff.Code != wantOff {
				t.Fatalf("unconfigured status = %d %s, want %d", gotOff.Code, gotOff.Body.String(), wantOff)
			}
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serve(library, directTarget, tc.accept, true)
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s",
					gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
		})
	}
}

// TestZeroCore_ServiceIntelligenceReportClaim pins GET /api/v0/services/{service_name}/intelligence-report (#280).
func TestZeroCore_ServiceIntelligenceReportClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/services/{service_name}/intelligence-report", Handler: "Server.serveServiceIntelligenceReportLocal", Credential: "shared-key"},
	})
}
