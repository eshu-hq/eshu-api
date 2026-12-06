// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Ecosystem differential parity, Cypher scanner corpus (all 16 templates),
// error shapes, and budget expiry proofs for GET /api/v0/ecosystem/overview
// (#219) and POST /api/v0/ecosystem/graph-summary (#407).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// ecosystemFake is a graphread.SessionFactory backing the production
// QueryRunner (derived via ForEcosystemLane) in parity, zero-core, and
// Cypher-corpus tests.
type ecosystemFake struct {
	errMatch        string
	errToReturn     error
	blockMatch      string
	forceInvalidUID bool
	forceOverflow   bool

	mu    sync.Mutex
	stmts []string
	calls atomic.Int64
}

func (f *ecosystemFake) NewReadSession(context.Context) graphread.Session {
	return ecosystemFakeSession{f}
}

func (f *ecosystemFake) Close(context.Context) error { return nil }

func (f *ecosystemFake) statements() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...)
}

type ecosystemFakeSession struct{ f *ecosystemFake }

func (s ecosystemFakeSession) Close(context.Context) error { return nil }

func (s ecosystemFakeSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	f := s.f
	f.calls.Add(1)
	f.mu.Lock()
	f.stmts = append(f.stmts, cypher)
	f.mu.Unlock()

	if f.blockMatch != "" && strings.Contains(cypher, f.blockMatch) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if f.errToReturn != nil && (f.errMatch == "" || strings.Contains(cypher, f.errMatch)) {
		return nil, f.errToReturn
	}

	switch {
	case cypher == "MATCH (r:Repository) RETURN count(r) AS c":
		return []map[string]any{{"c": int64(4)}}, nil
	case cypher == "MATCH (w:Workload) RETURN count(w) AS c":
		return []map[string]any{{"c": int64(7)}}, nil
	case cypher == "MATCH (p:Platform) RETURN count(p) AS c":
		return []map[string]any{{"c": int64(2)}}, nil
	case cypher == "MATCH (i:WorkloadInstance) RETURN count(i) AS c":
		return []map[string]any{{"c": int64(11)}}, nil
	case strings.Contains(cypher, "invalid_uid_edges"):
		if f.forceOverflow {
			return []map[string]any{{"raw_edges": int64(50001), "invalid_uid_edges": int64(0)}}, nil
		}
		if f.forceInvalidUID {
			return []map[string]any{{"raw_edges": int64(2), "invalid_uid_edges": int64(1)}}, nil
		}
		rows := []map[string]any{
			{"raw_edges": int64(3), "invalid_uid_edges": int64(0), "function_id": "fn-1", "function_name": "Handle", "file_path": "api/server.go", "function_key": "uid-1", "incoming": int64(2), "outgoing": int64(1), "total_degree": int64(3)},
			{"raw_edges": int64(3), "invalid_uid_edges": int64(0), "function_id": "fn-2", "function_name": "Route", "file_path": "api/router.go", "function_key": "uid-2", "incoming": int64(1), "outgoing": int64(1), "total_degree": int64(2)},
		}
		if limit, ok := params["rank_limit"].(int); ok && limit > 0 && len(rows) > limit {
			rows = rows[:limit]
		}
		return rows, nil
	case strings.Contains(cypher, "source.uid AS source_uid"):
		return []map[string]any{
			{
				"source_uid": "uid-1", "source_id": "fn-1", "source_path": "api/server.go",
				"source_language": "go", "source_name": "Handle", "source_start_line": int64(10), "source_end_line": int64(30),
				"target_uid": "", "target_id": "fn-2", "target_path": "api/router.go",
				"target_language": "go", "target_name": "Route", "target_start_line": int64(5), "target_end_line": int64(20),
			},
		}, nil
	case strings.Contains(cypher, "-[r:CALLS]->"):
		return []map[string]any{{"count": int64(12)}}, nil
	case strings.Contains(cypher, "-[r:IMPORTS]->"):
		return []map[string]any{{"count": int64(8)}}, nil
	case strings.Contains(cypher, "-[r:INHERITS]->"):
		return []map[string]any{{"count": int64(1)}}, nil
	case strings.Contains(cypher, "-[r:OVERRIDES]->"):
		return []map[string]any{{"count": int64(2)}}, nil
	case strings.Contains(cypher, "-[r:REFERENCES]->"):
		return []map[string]any{{"count": int64(19)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT f) AS count"):
		return []map[string]any{{"count": int64(25)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT w) AS count"):
		return []map[string]any{{"count": int64(3)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT p) AS count"):
		return []map[string]any{{"count": int64(1)}}, nil
	case strings.Contains(cypher, "RETURN count(DISTINCT dep) AS count"):
		return []map[string]any{{"count": int64(4)}}, nil
	case strings.Contains(cypher, "RETURN f.language AS language"):
		return []map[string]any{
			{"language": "go", "file_count": int64(20)},
			{"language": "yaml", "file_count": int64(5)},
		}, nil
	default:
		return nil, errors.New("unexpected ecosystem cypher: " + cypher)
	}
}

func ecosystemQueryRunner(t testing.TB, fake *ecosystemFake) *graphread.QueryRunner {
	t.Helper()
	q, err := graphread.NewQueryRunner(fake, graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw",
		Database: "neo4j", PoolSize: 4, ConcurrencyCap: 4,
	})
	if err != nil {
		t.Fatalf("NewQueryRunner: %v", err)
	}
	return q.ForEcosystemLane()
}

func ecosystemSeededMux(t testing.TB, fake *ecosystemFake) http.Handler {
	t.Helper()
	var graph coreserve.GraphQuery
	if fake != nil {
		graph = ecosystemQueryRunner(t, fake)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     graph,
		GraphBackend:              coreserve.GraphBackendNeo4j,
		GraphDriven:               false,
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		ScopedTokenResolver:       nil,
		AuthEnforcementConfigured: true,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func ecosystemServer(t testing.TB, library http.Handler, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithEcosystemCompute(true).
		WithEcosystemLibrary(library).
		WithEcosystemGraphReady(graphReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func serveEcosystem(handler http.Handler, method, target, body, accept string, headers map[string]string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, rdr)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if headers == nil {
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, "parity-correlation")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// TestEcosystemDifferentialParity proves byte-identical parity between
// flag-ON local compute, standalone reference coreserve.NewCoreServeMux,
// and flag-OFF core forward across #219 overview, #407 ecosystem-wide,
// #407 repo-scoped (including truncation), #407 invalid JSON 400,
// Accept envelope, trailing slash 404, and /api/v1 aliases.
func TestEcosystemDifferentialParity(t *testing.T) {
	t.Parallel()

	fake := &ecosystemFake{}
	library := ecosystemSeededMux(t, fake)
	srv, handler, core, onCounter := ecosystemServer(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	var coreOriginHits atomic.Int64
	coreOrigin := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreOriginHits.Add(1)
		library.ServeHTTP(w, r)
	}))
	t.Cleanup(coreOrigin.Close)
	fwd := NewServer(coreOrigin.URL, skeletonTestKey).
		WithEcosystemLibrary(library).
		WithEcosystemGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	cases := []struct {
		name     string
		method   string
		target   string
		body     string
		wantCode int
	}{
		{"overview 200", http.MethodGet, ecosystemOverviewPath, "", http.StatusOK},
		{"overview v1 alias", http.MethodGet, "/api/v1/ecosystem/overview", "", http.StatusOK},
		{"overview trailing slash 404", http.MethodGet, ecosystemOverviewPath + "/", "", http.StatusNotFound},
		{"summary ecosystem-wide", http.MethodPost, ecosystemGraphSummaryPath, `{}`, http.StatusOK},
		{"summary ecosystem-wide v1 alias", http.MethodPost, "/api/v1/ecosystem/graph-summary", `{}`, http.StatusOK},
		{"summary repo-scoped limit 5", http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1","limit":5}`, http.StatusOK},
		{"summary repo-scoped limit 1 truncated", http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1","limit":1}`, http.StatusOK},
		{"summary invalid JSON 400", http.MethodPost, ecosystemGraphSummaryPath, `{bad`, http.StatusBadRequest},
		{"summary trailing slash 404", http.MethodPost, ecosystemGraphSummaryPath + "/", `{}`, http.StatusNotFound},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := tc.name + "/accept=" + accept
			want := serveEcosystem(standalone, tc.method, tc.target, tc.body, accept, nil)
			got := serveEcosystem(handler, tc.method, tc.target, tc.body, accept, nil)
			if got.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d (body=%q)", name, got.Code, tc.wantCode, got.Body.String())
			}
			assertRepositoriesParity(t, name+"/standalone", got, want)

			fwd.WithEcosystemCompute(false)
			before := coreOriginHits.Load()
			off := serveEcosystem(fwdHandler, tc.method, tc.target, tc.body, accept, nil)
			if hits := coreOriginHits.Load(); hits != before+1 {
				t.Errorf("%s: OFF core hits %d -> %d, want +1", name, before, hits)
			}
			fwd.WithEcosystemCompute(true)
			on := serveEcosystem(fwdHandler, tc.method, tc.target, tc.body, accept, nil)
			if hits := coreOriginHits.Load(); hits != before+1 {
				t.Errorf("%s: ON core hits = %d, want unchanged %d", name, hits, before+1)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	if core.hits != 0 {
		t.Errorf("stub core hits = %d, want 0", core.hits)
	}
	onCounter.AssertZero(t, "ecosystem differential parity")
	if fake.calls.Load() == 0 {
		t.Fatal("graph fake saw 0 calls: differential test is vacuous")
	}
}

// TestEcosystemCypherCorpusViaRealHandler drives the real pinned
// InfraHandler across #219 overview, #407 ecosystem-wide, #407
// repo-scoped Neo4j degree ranking, and #407 repo-scoped raw-edge
// fallback (invalid_uid_edges > 0), confirming all 16 distinct
// read-only Cypher statements execute cleanly through ForEcosystemLane
// and pass graphread.WriteFindings with 0 findings.
func TestEcosystemCypherCorpusViaRealHandler(t *testing.T) {
	t.Parallel()

	fake := &ecosystemFake{}
	_, handler, _, counter := ecosystemServer(t, ecosystemSeededMux(t, fake), true)

	rec1 := serveEcosystem(handler, http.MethodGet, ecosystemOverviewPath, "", "", nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("overview = %d %q", rec1.Code, rec1.Body.String())
	}
	var overview map[string]int
	if err := json.Unmarshal(rec1.Body.Bytes(), &overview); err != nil {
		t.Fatalf("unmarshal overview: %v", err)
	}
	if overview["repo_count"] != 4 || overview["workload_count"] != 7 || overview["platform_count"] != 2 || overview["instance_count"] != 11 {
		t.Fatalf("overview = %+v, want 4/7/2/11", overview)
	}

	rec2 := serveEcosystem(handler, http.MethodPost, ecosystemGraphSummaryPath, `{}`, "", nil)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"scope":"ecosystem"`) {
		t.Fatalf("ecosystem summary = %d %q", rec2.Code, rec2.Body.String())
	}

	rec3 := serveEcosystem(handler, http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1","limit":5}`, "", nil)
	if rec3.Code != http.StatusOK || !strings.Contains(rec3.Body.String(), `"scope":"repository"`) || !strings.Contains(rec3.Body.String(), `"Handle"`) {
		t.Fatalf("repo summary = %d %q", rec3.Code, rec3.Body.String())
	}

	// Trigger raw CALLS edge-pass fallback (16th template).
	fakeFallback := &ecosystemFake{forceInvalidUID: true}
	_, fallbackHandler, _, fallbackCounter := ecosystemServer(t, ecosystemSeededMux(t, fakeFallback), true)
	rec4 := serveEcosystem(fallbackHandler, http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1","limit":5}`, "", nil)
	if rec4.Code != http.StatusOK || !strings.Contains(rec4.Body.String(), `"Handle"`) {
		t.Fatalf("fallback repo summary = %d %q", rec4.Code, rec4.Body.String())
	}

	counter.AssertZero(t, "cypher corpus normal")
	fallbackCounter.AssertZero(t, "cypher corpus fallback")

	distinct := map[string]bool{}
	for _, stmt := range append(fake.statements(), fakeFallback.statements()...) {
		distinct[stmt] = true
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("WriteFindings = %v for statement:\n%s", findings, stmt)
		}
	}
	if len(distinct) != 16 {
		t.Fatalf("recorded %d distinct statements, want all 16 ecosystem templates", len(distinct))
	}
}

// TestEcosystemGraphErrorsAndBudgetExpiry pins Neo4j error mapping
// (503 Retry-After, 504 no Neo.* leak, fixed 500 no driver text leak,
// 422 over-broad scan) and request budget expiry (silent 503 Retry-After: 1,
// already-written 200 untouched, blocked statement cancelled at seam budget).
func TestEcosystemGraphErrorsAndBudgetExpiry(t *testing.T) {
	t.Parallel()

	t.Run("unavailable 503 with Retry-After", func(t *testing.T) {
		t.Parallel()
		fake := &ecosystemFake{errToReturn: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}
		_, handler, _, counter := ecosystemServer(t, ecosystemSeededMux(t, fake), true)
		for _, tc := range []struct{ method, target, body string }{
			{http.MethodGet, ecosystemOverviewPath, ""},
			{http.MethodPost, ecosystemGraphSummaryPath, `{}`},
			{http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1"}`},
		} {
			rec := serveEcosystem(handler, tc.method, tc.target, tc.body, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
				t.Errorf("%s %s = %d Retry-After=%q %q, want 503 with Retry-After", tc.method, tc.target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		counter.AssertZero(t, "unavailable 503")
	})

	t.Run("deadline 504 without Neo code and unclassified 500 without driver text", func(t *testing.T) {
		t.Parallel()
		deadlineFake := &ecosystemFake{errToReturn: &graphread.ReadError{
			Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline",
			Code: "Neo.ClientError.Transaction.TransactionTimedOut",
		}}
		_, dlHandler, _, _ := ecosystemServer(t, ecosystemSeededMux(t, deadlineFake), true)
		dlRec := serveEcosystem(dlHandler, http.MethodGet, ecosystemOverviewPath, "", "", nil)
		if dlRec.Code != http.StatusGatewayTimeout || strings.Contains(dlRec.Body.String(), "Neo.") {
			t.Errorf("deadline = %d %q, want 504 without Neo.* leak", dlRec.Code, dlRec.Body.String())
		}

		rawFake := &ecosystemFake{errToReturn: errors.New("bolt://internal-neo:7687 reset")}
		_, rawHandler, _, _ := ecosystemServer(t, ecosystemSeededMux(t, rawFake), true)
		for _, tc := range []struct{ method, target, body, want string }{
			{http.MethodGet, ecosystemOverviewPath, "", "ecosystem overview read failed"},
			{http.MethodPost, ecosystemGraphSummaryPath, `{}`, "graph summary ecosystem read failed"},
			{http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1"}`, "graph summary repository read failed"},
		} {
			rec := serveEcosystem(rawHandler, tc.method, tc.target, tc.body, "", nil)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.want) || strings.Contains(rec.Body.String(), "internal-neo") {
				t.Errorf("%s %s = %d %q, want fixed 500 %q without driver leak", tc.method, tc.target, rec.Code, rec.Body.String(), tc.want)
			}
		}
	})

	t.Run("overflow 422 on repo-scoped graph-summary", func(t *testing.T) {
		t.Parallel()
		fake := &ecosystemFake{forceOverflow: true}
		_, handler, _, counter := ecosystemServer(t, ecosystemSeededMux(t, fake), true)
		rec := serveEcosystem(handler, http.MethodPost, ecosystemGraphSummaryPath, `{"repo_id":"repo-1"}`, "", nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("overflow = %d %q, want 422", rec.Code, rec.Body.String())
		}
		counter.AssertZero(t, "overflow 422")
	})

	t.Run("silent budget expiry answers 503 Retry-After 1 and already-written stays 200", func(t *testing.T) {
		t.Parallel()
		stalled := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})
		srv, handler, core, counter := ecosystemServer(t, stalled, true)
		srv.WithEcosystemRequestBudget(20 * time.Millisecond)
		for _, tc := range []struct{ method, target, body string }{
			{http.MethodGet, ecosystemOverviewPath, ""},
			{http.MethodPost, ecosystemGraphSummaryPath, `{}`},
		} {
			rec := serveEcosystem(handler, tc.method, tc.target, tc.body, "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != ecosystemBudgetRetryAfter || !strings.Contains(rec.Body.String(), ecosystemBudgetMessage) {
				t.Errorf("%s %s = %d Retry-After=%q %q, want 503 Retry-After: 1", tc.method, tc.target, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "silent budget expiry")

		writtenThenWait := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"partial":true}`)
			<-r.Context().Done()
		})
		srv.WithEcosystemLibrary(writtenThenWait)
		rec := serveEcosystem(srv.Handler(DefaultV0Sunset), http.MethodGet, ecosystemOverviewPath, "", "", nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
			t.Errorf("already-written = %d Retry-After=%q, want 200 no Retry-After", rec.Code, rec.Header().Get("Retry-After"))
		}
	})

	t.Run("blocked graph statement stops promptly at seam budget", func(t *testing.T) {
		t.Parallel()
		fake := &ecosystemFake{blockMatch: "Repository"}
		srv, handler, core, counter := ecosystemServer(t, ecosystemSeededMux(t, fake), true)
		srv.WithEcosystemRequestBudget(35 * time.Millisecond)

		start := time.Now()
		rec := serveEcosystem(handler, http.MethodGet, ecosystemOverviewPath, "", "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "ecosystem overview read failed") {
			t.Fatalf("blocked graph budget expiry = %d %q, want fixed 500 under core caller-deadline policy", rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("returned after %v, want prompt cancellation at seam budget", elapsed)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "blocked graph budget expiry")
	})
}
