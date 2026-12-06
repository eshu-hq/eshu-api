// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const (
	relCatalogPath   = "/api/v0/relationships/catalog"
	relCatalogV1Path = "/api/v1/relationships/catalog"
	relEdgesPath     = "/api/v0/relationships/edges"
	relEdgesV1Path   = "/api/v1/relationships/edges"
)

// relGraphFake backs real graphread.QueryRunner instances for hermetic
// parity, error-class, and scanner-corpus proofs over #433 and #434.
type relGraphFake struct {
	mu     sync.Mutex
	stmts  []string
	runErr error
	block  bool
}

func (f *relGraphFake) NewReadSession(context.Context) graphread.Session {
	return &relFakeSession{f: f}
}

func (f *relGraphFake) Close(context.Context) error { return nil }

func (f *relGraphFake) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...)
}

type relFakeSession struct{ f *relGraphFake }

func (s *relFakeSession) Close(context.Context) error { return nil }

func (s *relFakeSession) Run(ctx context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	err := s.f.runErr
	block := s.f.block
	s.f.mu.Unlock()

	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(cypher, "RETURN count(r) AS count"):
		switch {
		case strings.Contains(cypher, "[r:CALLS]"):
			return []map[string]any{{"count": int64(12)}}, nil
		case strings.Contains(cypher, "[r:DEPENDS_ON]"):
			return []map[string]any{{"count": int64(5)}}, nil
		case strings.Contains(cypher, "[r:USES_MODULE]"):
			return []map[string]any{{"count": int64(3)}}, nil
		default:
			return []map[string]any{{"count": int64(1)}}, nil
		}
	case strings.Contains(cypher, "MATCH (s:Repository)-[r:") && strings.Contains(cypher, "RETURN type(r) AS verb"):
		return []map[string]any{
			{"verb": "DEPENDS_ON", "source_tool": "terraform", "count": int64(4)},
			{"verb": "USES_MODULE", "source_tool": "terraform", "count": int64(3)},
		}, nil
	case strings.Contains(cypher, "MATCH (s:WorkloadInstance)-[r:") && strings.Contains(cypher, "RETURN type(r) AS verb"):
		return []map[string]any{
			{"verb": "RUNS_ON", "source_tool": "kubernetes", "count": int64(1)},
		}, nil
	case strings.Contains(cypher, "[r:CALLS]"):
		return []map[string]any{{
			"source_id": "fn:alpha", "source_name": "alpha",
			"target_id": "fn:beta", "target_name": "beta",
			"evidence": "direct call", "source_tool": "",
		}}, nil
	case strings.Contains(cypher, "[r:DEPENDS_ON]"):
		rows := []map[string]any{{
			"source_id": "wl:orders-api", "source_name": "orders-api",
			"target_id": "wl:orders-db", "target_name": "orders-db",
			"evidence": "tf module dependency", "source_tool": "terraform",
		}}
		if lim, ok := params["limit"].(int); ok && lim > 0 && len(rows) > lim {
			rows = rows[:lim]
		}
		return rows, nil
	default:
		return nil, nil
	}
}

func newRelMux(t testing.TB, fake graphread.SessionFactory) http.Handler {
	t.Helper()
	env := map[string]string{
		graphread.EnvURI:      "bolt://127.0.0.1:7687",
		graphread.EnvUsername: "neo4j",
		graphread.EnvPassword: "testpass",
		graphread.EnvDatabase: "neo4j",
	}
	cfg, ok, err := graphread.LoadConfig(func(k string) string { return env[k] }, "neo4j")
	if err != nil || !ok {
		t.Fatalf("graphread.LoadConfig = (%v, %v)", ok, err)
	}
	runner, err := graphread.NewQueryRunner(fake, cfg)
	if err != nil {
		t.Fatalf("graphread.NewQueryRunner: %v", err)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     runner.WithCoreCallerDeadline(),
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

func newRelServer(coreURL string, on, ready bool, mux http.Handler) *Server {
	srv := NewServer(coreURL, skeletonTestKey)
	for _, lane := range []WaveComputeLane{WaveLaneRelationshipsCatalog, WaveLaneRelationshipsEdges} {
		srv.WithWaveCompute(lane, on).
			WithWaveComputeHandler(lane, mux).
			WithWaveComputeReady(lane, ready)
	}
	return srv
}

func relReq(target, body, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

// TestZeroCore_RelationshipsClaim is the AST/route zero-core claim for #433 and #434:
// Server.serveWaveComputeLocalAs reaches zero core-origin HTTP sinks.
func TestZeroCore_RelationshipsClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/relationships/catalog", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "POST /api/v0/relationships/edges", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestRelationshipsDifferentialParityAndCorpus(t *testing.T) {
	t.Parallel()

	localFake := &relGraphFake{}
	localMux := newRelMux(t, localFake)
	directMux := newRelMux(t, &relGraphFake{})
	relayCore := httptest.NewServer(newRelMux(t, &relGraphFake{}))
	defer relayCore.Close()

	// Prove GraphDriven=false: zero background SHOW INDEXES queries fired at mux init.
	time.Sleep(25 * time.Millisecond)
	if stmts := localFake.snapshot(); len(stmts) != 0 {
		t.Fatalf("unexpected background queries at mux init (want 0 for GraphDriven=false): %v", stmts)
	}

	localSrv := newRelServer(relayCore.URL, true, true, localMux)
	localCounter := InstallCoreCallCounter(localSrv)
	localHandler := localSrv.Handler(DefaultV0Sunset)
	offFake := &relGraphFake{}
	offHandler := newRelServer(relayCore.URL, false, true, newRelMux(t, offFake)).Handler(DefaultV0Sunset)

	cases := []struct {
		name, target, body string
		wantCode           int
		wantSub            string
	}{
		{"catalog empty body", relCatalogPath, "", http.StatusOK, `"verb_count":21`},
		{"catalog empty json", relCatalogPath, `{}`, http.StatusOK, `"total_edges":38`},
		{"catalog v1 alias", relCatalogV1Path, `{}`, http.StatusOK, `"layer_count":6`},
		{"catalog trailing slash 404", relCatalogPath + "/", `{}`, http.StatusNotFound, ""},
		{"edges CALLS", relEdgesPath, `{"verb":"CALLS"}`, http.StatusOK, `"fn:alpha"`},
		{"edges DEPENDS_ON filtered", relEdgesPath, `{"verb":"DEPENDS_ON","source_tool":"terraform","limit":10}`, http.StatusOK, `"wl:orders-api"`},
		{"edges CALLS source_tool short-circuit", relEdgesPath, `{"verb":"CALLS","source_tool":"terraform"}`, http.StatusOK, `"edges":[]`},
		{"edges v1 alias", relEdgesV1Path, `{"verb":"DEPENDS_ON"}`, http.StatusOK, `"wl:orders-api"`},
		{"edges trailing slash 404", relEdgesPath + "/", `{"verb":"DEPENDS_ON"}`, http.StatusNotFound, ""},
		{"edges 400 invalid json", relEdgesPath, `{`, http.StatusBadRequest, ""},
		{"edges 400 missing verb", relEdgesPath, `{}`, http.StatusBadRequest, "verb is required"},
		{"edges 400 unknown verb", relEdgesPath, `{"verb":"NOT_A_VERB"}`, http.StatusBadRequest, "unknown relationship verb"},
		{"edges 400 unknown source_tool", relEdgesPath, `{"verb":"DEPENDS_ON","source_tool":"bogus_tool"}`, http.StatusBadRequest, "unknown source_tool"},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			gotLocal, wantDirect, wantRelay := httptest.NewRecorder(), httptest.NewRecorder(), httptest.NewRecorder()
			localHandler.ServeHTTP(gotLocal, relReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			directMux.ServeHTTP(wantDirect, relReq(strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1), tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, relReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s (%q): status = %d, want %d; body=%s", tc.name, accept, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.wantSub != "" && !strings.Contains(gotLocal.Body.String(), tc.wantSub) {
				t.Errorf("%s (%q): body missing %q: %s", tc.name, accept, tc.wantSub, gotLocal.Body.String())
			}
			if tc.wantCode == http.StatusBadRequest && strings.Contains(gotLocal.Body.String(), `"truth"`) {
				t.Errorf("%s (%q): 400 must be plain JSON (no envelope): %s", tc.name, accept, gotLocal.Body.String())
			}
			if gotLocal.Code != wantDirect.Code || gotLocal.Body.String() != wantDirect.Body.String() {
				t.Errorf("%s (%q): local vs direct mismatch:\n local (%d): %s\ndirect (%d): %s",
					tc.name, accept, gotLocal.Code, gotLocal.Body.String(), wantDirect.Code, wantDirect.Body.String())
			}
			if gotLocal.Code != wantRelay.Code || gotLocal.Body.String() != wantRelay.Body.String() {
				t.Errorf("%s (%q): local vs flag-OFF relay mismatch:\n local (%d): %s\n relay (%d): %s",
					tc.name, accept, gotLocal.Code, gotLocal.Body.String(), wantRelay.Code, wantRelay.Body.String())
			}
			if gotLocal.Header().Get("Content-Type") != wantDirect.Header().Get("Content-Type") {
				t.Errorf("%s (%q): Content-Type = %q, want %q",
					tc.name, accept, gotLocal.Header().Get("Content-Type"), wantDirect.Header().Get("Content-Type"))
			}
		}
	}

	localCounter.AssertZero(t, "relationships differential parity")
	if stmts := offFake.snapshot(); len(stmts) != 0 {
		t.Fatalf("flag OFF executed %d local graph statements, want 0", len(stmts))
	}

	stmts := localFake.snapshot()
	var countReads, repoBreakdowns, wlBreakdowns, callsReads, depsReads int
	for _, stmt := range stmts {
		if strings.Contains(strings.ToUpper(stmt), "SHOW INDEXES") {
			t.Fatalf("unexpected SHOW INDEXES query (GraphDriven must be false): %s", stmt)
		}
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("recorded Cypher flagged by write-token scanner %v:\n%s", findings, stmt)
		}
		switch {
		case strings.Contains(stmt, "RETURN count(r) AS count"):
			countReads++
		case strings.Contains(stmt, "MATCH (s:Repository)-[r:") && strings.Contains(stmt, "RETURN type(r) AS verb"):
			repoBreakdowns++
		case strings.Contains(stmt, "MATCH (s:WorkloadInstance)-[r:") && strings.Contains(stmt, "RETURN type(r) AS verb"):
			wlBreakdowns++
		case strings.Contains(stmt, "[r:CALLS]"):
			callsReads++
		case strings.Contains(stmt, "[r:DEPENDS_ON]") && strings.Contains(stmt, "LIMIT $limit"):
			depsReads++
		}
	}
	if countReads < 21 || repoBreakdowns == 0 || wlBreakdowns == 0 || callsReads == 0 || depsReads == 0 {
		t.Fatalf("incomplete Cypher corpus: counts=%d repoB=%d wlB=%d calls=%d deps=%d",
			countReads, repoBreakdowns, wlBreakdowns, callsReads, depsReads)
	}
}

func TestRelationshipsErrorClassesBudgetAndReadiness(t *testing.T) {
	t.Parallel()

	canary := errors.New("bolt://secret-host:7687 password=hunter2 exploded")
	for _, route := range []struct {
		name, path, body, err500Sub string
		lane                        WaveComputeLane
	}{
		{"catalog", relCatalogPath, `{}`, "relationships catalog read failed", WaveLaneRelationshipsCatalog},
		{"edges", relEdgesPath, `{"verb":"DEPENDS_ON"}`, "relationship edges read failed", WaveLaneRelationshipsEdges},
	} {
		t.Run(route.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name       string
				err        error
				wantCode   int
				wantSub    string
				retryAfter string
			}{
				{"503 unavailable", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}, http.StatusServiceUnavailable, "graph temporarily unavailable", "2"},
				{"504 deadline", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}, http.StatusGatewayTimeout, "graph query exceeded its deadline", ""},
				{"500 secret scrubbed", canary, http.StatusInternalServerError, route.err500Sub, ""},
			} {
				for _, accept := range []string{"", EnvelopeMIME} {
					srv := newRelServer("http://core.invalid", true, true, newRelMux(t, &relGraphFake{runErr: tc.err}))
					counter := InstallCoreCallCounter(srv)
					rec := httptest.NewRecorder()
					srv.Handler(DefaultV0Sunset).ServeHTTP(rec, relReq(route.path, route.body, "Bearer "+skeletonTestKey, accept))
					if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantSub) {
						t.Fatalf("%s (%q) = %d %q, want %d containing %q", tc.name, accept, rec.Code, rec.Body.String(), tc.wantCode, tc.wantSub)
					}
					if got := rec.Header().Get("Retry-After"); got != tc.retryAfter {
						t.Errorf("%s (%q) Retry-After = %q, want %q", tc.name, accept, got, tc.retryAfter)
					}
					if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "secret-host") {
						t.Errorf("%s leaked secret: %q", tc.name, rec.Body.String())
					}
					counter.AssertZero(t, route.name+"/"+tc.name)
				}
			}

			// !graphReady fails closed 503 with zero core calls and zero graph queries.
			unreadyFake := &relGraphFake{}
			unreadySrv := newRelServer("http://core.invalid", true, false, newRelMux(t, unreadyFake))
			unreadyCounter := InstallCoreCallCounter(unreadySrv)
			unreadyRec := httptest.NewRecorder()
			unreadySrv.Handler(DefaultV0Sunset).ServeHTTP(unreadyRec, relReq(route.path, route.body, "Bearer "+skeletonTestKey, ""))
			if unreadyRec.Code != http.StatusServiceUnavailable || unreadyRec.Header().Get("Retry-After") != "" {
				t.Fatalf("unready = %d retry=%q, want local 503 without Retry-After", unreadyRec.Code, unreadyRec.Header().Get("Retry-After"))
			}
			if len(unreadyFake.snapshot()) != 0 {
				t.Fatalf("unready executed %d graph queries, want 0", len(unreadyFake.snapshot()))
			}
			unreadyCounter.AssertZero(t, route.name+"/unready")

			// Local WaveComputeRequestBudget expiry fallback on waveComputeTerminal
			// returns 503 backend_unavailable + Retry-After: 1 with
			// outcome="local_retryable_503". Production-mux expiry through
			// relationshipsBudgetWriter over a blocking graphread runner is
			// proven in cmd/eshu-api.TestRelationshipsProductionBudgetExpiryAndNonBudgetErrors.
			slowTel := NewTelemetry(nil)
			slowSrv := newRelServer("http://core.invalid", true, true, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			})).WithTelemetry(slowTel).WithWaveComputeRequestBudget(route.lane, 15*time.Millisecond)
			slowCounter := InstallCoreCallCounter(slowSrv)
			slowRec := httptest.NewRecorder()
			slowSrv.Handler(DefaultV0Sunset).ServeHTTP(slowRec, relReq(route.path, route.body, "Bearer "+skeletonTestKey, ""))
			if slowRec.Code != http.StatusServiceUnavailable || slowRec.Header().Get("Retry-After") != waveComputeBudgetRetryAfter || !strings.Contains(slowRec.Body.String(), backendUnavailableCode) {
				t.Fatalf("budget expiry = %d retry=%q %q, want 503 Retry-After=%q backend_unavailable",
					slowRec.Code, slowRec.Header().Get("Retry-After"), slowRec.Body.String(), waveComputeBudgetRetryAfter)
			}
			if got := slowTel.snapshot().dispatches["infra"][viaNative][outcomeLocalRetryable]; got != 1 {
				t.Errorf("budget expiry local_retryable_503 = %d, want 1", got)
			}
			slowCounter.AssertZero(t, route.name+"/budget")
		})
	}
}

// TestRelationshipsZeroCoreTripwireAndAuth is the 4-layer zero-core proof
// (CoreCallCounter == 0, http.DefaultTransport tripwire == 0, screaming core,
// and Neo4j store spans) plus auth matrix and flag-OFF positive control.
// Not parallel: swaps http.DefaultTransport.
func TestRelationshipsZeroCoreTripwireAndAuth(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	screamCore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected core-origin hit while flag ON: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer screamCore.Close()

	fake := &relGraphFake{}
	srv := newRelServer(screamCore.URL, true, true, newRelMux(t, fake))
	counter := InstallCoreCallCounter(srv)
	spanRec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(spanRec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, counter, spanRec, []ProofCase{
		{
			Name:         "catalog local read",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relCatalogPath, Body: `{}`, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 23, Max: 23}},
		},
		{
			Name:         "edges local read",
			Kind:         ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: relEdgesPath, Body: `{"verb":"DEPENDS_ON","source_tool":"terraform"}`, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}},
		},
		{
			Name: "auth denial silence",
			Kind: ProofRead,
			Requests: []ProofRequest{
				{Method: http.MethodPost, Path: relCatalogPath, Body: `{}`, Credential: "missing"},
				{Method: http.MethodPost, Path: relEdgesPath, Body: `{"verb":"DEPENDS_ON"}`, Credential: "missing"},
			},
			WantStatuses: []int{http.StatusUnauthorized, http.StatusUnauthorized},
		},
	})
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}

	// Junk cookie and empty APIKey reject with 401 and zero core hits.
	for _, tc := range []struct{ path, body string }{
		{relCatalogPath, `{}`},
		{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
	} {
		junk := relReq(tc.path, tc.body, "", "")
		junk.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, junk)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("junk cookie %s = %d, want 401", tc.path, rec.Code)
		}
		emptySrv := NewServer(screamCore.URL, "").
			WithWaveCompute(WaveLaneRelationshipsCatalog, true).
			WithWaveCompute(WaveLaneRelationshipsEdges, true)
		emptyRec := httptest.NewRecorder()
		emptySrv.Handler(DefaultV0Sunset).ServeHTTP(emptyRec, relReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
		if emptyRec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey %s = %d, want 401", tc.path, emptyRec.Code)
		}
	}
	counter.AssertZero(t, "auth 401 matrix")

	// Restore transport and verify foreign bearer + session cookie relay and flag-OFF forward.
	http.DefaultTransport = original
	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	relaySrv := newRelServer(relayCore.URL, true, true, newRelMux(t, &relGraphFake{}))
	relayH := relaySrv.Handler(DefaultV0Sunset)
	for _, tc := range []struct{ path, body string }{
		{relCatalogPath, `{}`},
		{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
	} {
		for _, req := range []*http.Request{
			relReq(tc.path, tc.body, "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				r := relReq(tc.path, tc.body, "", "")
				r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			relayH.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("explicit relay %s = %d %q, want 200 relay", tc.path, rec.Code, rec.Body.String())
			}
		}
	}
	if got := coreHits.Load(); got != 4 {
		t.Fatalf("explicit relay core hits = %d, want 4", got)
	}

	offH := NewServer(relayCore.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	for _, tc := range []struct{ path, body string }{
		{relCatalogPath, `{}`},
		{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
	} {
		rec := httptest.NewRecorder()
		offH.ServeHTTP(rec, relReq(tc.path, tc.body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("flag OFF %s = %d %q, want 200 core forward", tc.path, rec.Code, rec.Body.String())
		}
	}
	if got := coreHits.Load(); got != 6 {
		t.Fatalf("flag OFF total core hits = %d, want 6", got)
	}
}
