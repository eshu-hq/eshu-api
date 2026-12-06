// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/servicesread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	workloadsTestID     = "workload:repo-pay:payments"
	workloadsTestHandle = "workload:payments"
)

type workloadsFakeWorld struct {
	mu    sync.Mutex
	stmts []string
}

func (w *workloadsFakeWorld) NewReadSession(context.Context) graphread.Session {
	return &workloadsFakeSession{w: w}
}
func (*workloadsFakeWorld) Close(context.Context) error { return nil }

func (w *workloadsFakeWorld) snapshotStmts() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.stmts...)
}

type workloadsFakeSession struct{ w *workloadsFakeWorld }

func (*workloadsFakeSession) Close(context.Context) error { return nil }
func (s *workloadsFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.w.mu.Lock()
	s.w.stmts = append(s.w.stmts, cypher)
	s.w.mu.Unlock()

	wid, _ := params["workload_id"].(string)
	repoID, _ := params["repo_id"].(string)
	switch {
	case strings.Contains(cypher, "collect(DISTINCT dr.id) as defining"):
		if wid == "payments" {
			return []map[string]any{{
				"id": workloadsTestID, "name": "payments", "kind": "service",
				"repo_id": "repo-pay", "defining": []any{"repo-pay"},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"):
		if wid == workloadsTestID {
			return []map[string]any{{"repo_id": "repo-pay", "repo_name": "payments-repo"}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "RUNS_ON"):
		if wid == workloadsTestID && repoID == "repo-pay" {
			return []map[string]any{{
				"instance_id": "inst-1", "platform_id": "plat-1",
				"platform_name": "eks-prod", "platform_kind": "kubernetes",
				"platform_edges": []any{map[string]any{"confidence": float64(0.95), "reason": "cluster"}},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "INSTANCE_OF"):
		if wid == workloadsTestID {
			return []map[string]any{{
				"repo_id": "repo-pay", "repo_name": "payments-repo",
				"workload_id": workloadsTestID, "workload_name": "payments",
				"instance_id": "inst-1", "environment": "prod",
				"materialization_confidence": float64(0.95),
				"materialization_provenance": []any{"kubernetes"},
				"defines_edge":               map[string]any{"confidence": float64(0.95), "reason": "manifest"},
				"instance_edge":              map[string]any{"confidence": float64(0.95), "reason": "deployment"},
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "MATCH (w:Workload)"):
		if wid == workloadsTestID {
			return []map[string]any{{
				"id": workloadsTestID, "name": "payments", "kind": "service", "repo_id": "repo-pay",
			}}, nil
		}
		return nil, nil
	case strings.Contains(cypher, "EXPOSES_ENDPOINT") && repoID == "repo-pay":
		if strings.Contains(cypher, "count(endpoint)") {
			return []map[string]any{{"endpoint_count": int64(1)}}, nil
		}
		return []map[string]any{{
			"endpoint_id": "ep-1", "path": "/v1/charges", "methods": []any{"post"},
			"operation_ids": []any{"createCharge"}, "source_kinds": []any{"openapi"},
			"source_paths": []any{"openapi.yaml"}, "spec_versions": []any{"3.0.3"},
			"api_versions": []any{"v1"}, "evidence_source": "openapi",
			"workload_id": workloadsTestID, "workload_name": "payments",
		}}, nil
	case strings.Contains(cypher, "MATCH (r:Repository)") && strings.Contains(cypher, "r.id IN $repo_ids"):
		return []map[string]any{{"repo_id": "repo-pay", "repo_name": "payments-repo"}}, nil
	default:
		return nil, nil
	}
}

func (*workloadsFakeWorld) Connect(context.Context) (driver.Conn, error) {
	return workloadsPGConn{}, nil
}
func (w *workloadsFakeWorld) Driver() driver.Driver { return workloadsPGDriver{w: w} }

type workloadsPGDriver struct{ w *workloadsFakeWorld }

func (workloadsPGDriver) Open(string) (driver.Conn, error) { return workloadsPGConn{}, nil }

type workloadsPGConn struct{}

func (workloadsPGConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("no prepare") }
func (workloadsPGConn) Close() error                        { return nil }
func (workloadsPGConn) Begin() (driver.Tx, error)           { return workloadsPGTx{}, nil }
func (workloadsPGConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return workloadsPGTx{}, nil
}
func (workloadsPGConn) CheckNamedValue(*driver.NamedValue) error { return nil }
func (workloadsPGConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return &workloadsPGRows{isBool: strings.Contains(query, "SELECT EXISTS")}, nil
}

type workloadsPGTx struct{}

func (workloadsPGTx) Commit() error   { return nil }
func (workloadsPGTx) Rollback() error { return nil }

type workloadsPGRows struct{ isBool, done bool }

func (r workloadsPGRows) Columns() []string {
	if r.isBool {
		return []string{"exists"}
	}
	return []string{"col"}
}
func (workloadsPGRows) Close() error { return nil }
func (r *workloadsPGRows) Next(dest []driver.Value) error {
	if !r.isBool || r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = false
	return nil
}

func newWorkloadsMux(t testing.TB, world *workloadsFakeWorld) http.Handler {
	t.Helper()
	cfg := graphread.Config{
		URI: "bolt://127.0.0.1:1", Username: "reader", Password: "pw", Database: "neo4j",
		PoolSize: 2, ConcurrencyCap: 2,
	}
	gSrc, err := graphread.NewSource(world, cfg)
	if err != nil {
		t.Fatalf("graphread.NewSource: %v", err)
	}
	t.Cleanup(func() { _ = gSrc.Close(context.Background()) })

	db := sql.OpenDB(codeflowread.WrapConnectorWithName(world, servicesread.ReadSpanName))
	t.Cleanup(func() { _ = db.Close() })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     gSrc.QueryRunner().WithCoreCallerDeadline(),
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
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// TestZeroCore_WorkloadsClaims is the AST zero-core claim for #314 and #315.
func TestZeroCore_WorkloadsClaims(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/workloads/{workload_id}/context", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/workloads/{workload_id}/story", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestWorkloadsDifferentialParity(t *testing.T) {
	t.Parallel()
	world := &workloadsFakeWorld{}
	library := newWorkloadsMux(t, world)
	direct := newWorkloadsMux(t, &workloadsFakeWorld{})
	upstream := newLingerServer(t, newWorkloadsMux(t, &workloadsFakeWorld{}))
	t.Cleanup(upstream.Close)

	onSrv := NewServer(upstream.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, library).
		WithWaveComputeReady(WaveLaneWorkloadsContext, true).
		WithWaveCompute(WaveLaneWorkloadsStory, true).
		WithWaveComputeHandler(WaveLaneWorkloadsStory, library).
		WithWaveComputeReady(WaveLaneWorkloadsStory, true)
	counter := InstallCoreCallCounter(onSrv)
	onHandler := onSrv.Handler(DefaultV0Sunset)
	offHandler := NewServer(upstream.URL, skeletonTestKey).Handler(DefaultV0Sunset)

	cases := []struct {
		name       string
		target     string
		accept     string
		wantStatus int
		wantSubstr string
	}{
		{"context 200 plain", "/api/v0/workloads/" + workloadsTestID + "/context", "", http.StatusOK, `"eks-prod"`},
		{"context 200 envelope", "/api/v0/workloads/" + workloadsTestID + "/context", EnvelopeMIME, http.StatusOK, `"eks-prod"`},
		{"context full plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=full", "", http.StatusOK, `"evidence_detail":"full"`},
		{"context full envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=full", EnvelopeMIME, http.StatusOK, `"evidence_detail":"full"`},
		{"context handles plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=handles", "", http.StatusOK, `"evidence_detail_drilldown"`},
		{"context handles envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=handles", EnvelopeMIME, http.StatusOK, `"omissions"`},
		{"context handle lookup", "/api/v0/workloads/" + workloadsTestHandle + "/context", "", http.StatusOK, workloadsTestID},
		{"context 400 invalid evidence_detail plain", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=bogus", "", http.StatusBadRequest, `invalid context evidence_detail`},
		{"context 400 invalid evidence_detail envelope", "/api/v0/workloads/" + workloadsTestID + "/context?evidence_detail=bogus", EnvelopeMIME, http.StatusBadRequest, `"invalid_argument"`},
		{"context 404 unknown", "/api/v0/workloads/no-such-workload/context", "", http.StatusNotFound, ""},
		{"context v1 alias", "/api/v1/workloads/" + workloadsTestID + "/context", EnvelopeMIME, http.StatusOK, `"eks-prod"`},
		{"context trailing slash 404", "/api/v0/workloads/" + workloadsTestID + "/context/", "", http.StatusNotFound, ""},
		{"story 200 plain", "/api/v0/workloads/" + workloadsTestID + "/story", "", http.StatusOK, `eks-prod`},
		{"story 200 envelope", "/api/v0/workloads/" + workloadsTestID + "/story", EnvelopeMIME, http.StatusOK, `eks-prod`},
		{"story handle echoes resolved id", "/api/v0/workloads/" + workloadsTestHandle + "/story", "", http.StatusOK, `"workload_id":"` + workloadsTestID + `"`},
		{"story 404 unknown", "/api/v0/workloads/no-such-workload/story", "", http.StatusNotFound, ""},
		{"story v1 alias", "/api/v1/workloads/" + workloadsTestID + "/story", EnvelopeMIME, http.StatusOK, `"workload_id":"` + workloadsTestID + `"`},
		{"story trailing slash 404", "/api/v0/workloads/" + workloadsTestID + "/story/", "", http.StatusNotFound, ""},
	}

	send := func(h http.Handler, target, accept string) *httptest.ResponseRecorder {
		req := authedRequest(http.MethodGet, target)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOn := send(onHandler, tc.target, tc.accept)
			gotOff := send(offHandler, tc.target, tc.accept)
			directTarget := strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := send(direct, directTarget, tc.accept)
			if gotOn.Code != tc.wantStatus {
				t.Fatalf("ON status = %d, want %d; body=%s", gotOn.Code, tc.wantStatus, gotOn.Body.String())
			}
			if gotOn.Code != gotOff.Code || gotOn.Body.String() != gotOff.Body.String() {
				t.Fatalf("ON vs OFF mismatch:\nON (%d):  %s\nOFF (%d): %s", gotOn.Code, gotOn.Body.String(), gotOff.Code, gotOff.Body.String())
			}
			if gotOn.Code != gotDirect.Code || gotOn.Body.String() != gotDirect.Body.String() {
				t.Fatalf("ON vs direct mismatch:\nON (%d):     %s\ndirect (%d): %s", gotOn.Code, gotOn.Body.String(), gotDirect.Code, gotDirect.Body.String())
			}
			if tc.wantSubstr != "" && !strings.Contains(gotOn.Body.String(), tc.wantSubstr) {
				t.Errorf("body missing %q: %s", tc.wantSubstr, gotOn.Body.String())
			}
			if strings.HasPrefix(tc.target, "/api/v1/") && gotOn.Header().Get("Deprecation") != "" {
				t.Errorf("v1 response carried Deprecation=%q", gotOn.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotOn.Header().Get("Deprecation") == "" {
				t.Errorf("v0 response missing Deprecation header")
			}
		})
	}
	counter.AssertZero(t, "workloads differential parity")
}

func TestWorkloadsCypherCorpusAndSpans(t *testing.T) {
	t.Parallel()
	world := &workloadsFakeWorld{}
	library := newWorkloadsMux(t, world)
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	h := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, library).
		WithWaveComputeReady(WaveLaneWorkloadsContext, true).
		WithWaveCompute(WaveLaneWorkloadsStory, true).
		WithWaveComputeHandler(WaveLaneWorkloadsStory, library).
		WithWaveComputeReady(WaveLaneWorkloadsStory, true).
		Handler(DefaultV0Sunset)

	for _, target := range []string{
		"/api/v0/workloads/" + workloadsTestID + "/context",
		"/api/v0/workloads/" + workloadsTestHandle + "/context?evidence_detail=handles",
		"/api/v0/workloads/" + workloadsTestHandle + "/story",
	} {
		rec := &storespans.RecordingStoreSpans{}
		req := authedRequest(http.MethodGet, target)
		req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), rec))
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s = %d %s, want 200", target, res.Code, res.Body.String())
		}
		var sawPG, sawNeo bool
		for _, sp := range rec.Snapshot() {
			if sp.System == storespans.StoreSystemPostgreSQL && sp.Name == servicesread.ReadSpanName && sp.Operation == storespans.StoreOpRead {
				sawPG = true
			}
			if sp.System == storespans.StoreSystemNeo4j && sp.Name == graphread.ImpactSpanName && sp.Operation == storespans.StoreOpRead {
				sawNeo = true
			}
		}
		if !sawPG || !sawNeo {
			t.Errorf("%s store spans sawPG=%v sawNeo=%v, spans=%+v", target, sawPG, sawNeo, rec.Snapshot())
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	stmts := world.snapshotStmts()
	if len(stmts) == 0 {
		t.Fatal("expected captured Cypher statements, got 0")
	}
	var sawLookupID, sawLookupHandle, sawDefines, sawInstanceOf, sawRunsOn bool
	for i, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("stmt[%d] failed write-token scan: findings=%v\n%s", i, findings, stmt)
		}
		switch {
		case strings.Contains(stmt, "collect(DISTINCT dr.id) as defining"):
			sawLookupHandle = true
		case strings.Contains(stmt, "MATCH (w:Workload) WHERE w.id"):
			sawLookupID = true
		case strings.Contains(stmt, "MATCH (w:Workload {id: $workload_id})<-[:DEFINES]-(r:Repository)"):
			sawDefines = true
		case strings.Contains(stmt, "INSTANCE_OF"):
			sawInstanceOf = true
		case strings.Contains(stmt, "RUNS_ON"):
			sawRunsOn = true
		}
	}
	if !sawLookupID || !sawLookupHandle || !sawDefines || !sawInstanceOf || !sawRunsOn {
		t.Fatalf("corpus missing expected query shapes: id=%v handle=%v defines=%v instanceOf=%v runsOn=%v",
			sawLookupID, sawLookupHandle, sawDefines, sawInstanceOf, sawRunsOn)
	}
}

// TestWorkloadsZeroCoreTripwireAndAuthMatrix swaps http.DefaultTransport, so it is non-parallel.
func TestWorkloadsZeroCoreTripwireAndAuthMatrix(t *testing.T) {
	library := newWorkloadsMux(t, &workloadsFakeWorld{})
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	srv := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, library).
		WithWaveComputeReady(WaveLaneWorkloadsContext, true).
		WithWaveCompute(WaveLaneWorkloadsStory, true).
		WithWaveComputeHandler(WaveLaneWorkloadsStory, library).
		WithWaveComputeReady(WaveLaneWorkloadsStory, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	paths := []string{
		"/api/v0/workloads/" + workloadsTestID + "/context",
		"/api/v0/workloads/" + workloadsTestID + "/story",
	}
	for _, p := range paths {
		for _, target := range []string{p, p + "/", strings.Replace(p, "/api/v0/", "/api/v1/", 1)} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
			want := http.StatusOK
			if strings.HasSuffix(target, "/") {
				want = http.StatusNotFound
			}
			if rec.Code != want {
				t.Errorf("%s = %d, want %d", target, rec.Code, want)
			}
		}
		for _, bad := range []*http.Request{
			httptest.NewRequest(http.MethodGet, p, nil),
			func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, p, nil)
				r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bad)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("unauth %s = %d, want 401", p, rec.Code)
			}
		}
	}
	counter.AssertZero(t, "workloads ON + 401")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("DefaultTransport calls = %d, want 0", got)
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	// Unready 503, 403 deny, and budget timeout 503 keep zero core hits.
	for _, lane := range []WaveComputeLane{WaveLaneWorkloadsContext, WaveLaneWorkloadsStory} {
		idx := mustWaveComputeLaneIndex(lane)
		denyRec := httptest.NewRecorder()
		srv.serveWaveComputeLocalAs(denyRec, authedRequest(http.MethodGet, paths[0]), false, idx, authorizeEntitySharedKey, entityFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden {
			t.Errorf("%s deny = %d, want 403", lane, denyRec.Code)
		}
		srv.WithWaveComputeReady(lane, false)
	}
	for _, p := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, p))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("unready %s = %d Retry-After=%q, want 503 empty Retry-After", p, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	counter.AssertZero(t, "workloads unready + deny")

	// Budget expiry 503 with Retry-After: 1.
	timeoutSrv := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeRequestBudget(WaveLaneWorkloadsContext, 10*time.Millisecond).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
	tRec := httptest.NewRecorder()
	timeoutSrv.Handler(DefaultV0Sunset).ServeHTTP(tRec, authedRequest(http.MethodGet, paths[0]))
	if tRec.Code != http.StatusServiceUnavailable || tRec.Header().Get("Retry-After") != waveComputeBudgetRetryAfter {
		t.Errorf("budget timeout = %d Retry-After=%q, want 503 Retry-After=1", tRec.Code, tRec.Header().Get("Retry-After"))
	}

	// Foreign bearer, session cookie, and untouched sibling relay explicitly to core.
	http.DefaultTransport = original
	for _, p := range paths {
		for _, r := range []*http.Request{
			waveReq(http.MethodGet, p, "", "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, p, nil)
				req.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
				return req
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			var body map[string]any
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["relayed"] != true {
				t.Errorf("foreign relay %s = %d %s, want 200 relay", p, rec.Code, rec.Body.String())
			}
		}
	}
	sibRec := httptest.NewRecorder()
	h.ServeHTTP(sibRec, authedRequest(http.MethodGet, "/api/v0/entities/ent-1/context"))
	if sibRec.Code != http.StatusOK || !strings.Contains(sibRec.Body.String(), `"relayed":true`) {
		t.Errorf("sibling = %d %s, want core relay", sibRec.Code, sibRec.Body.String())
	}

	// Positive control: flag OFF forwards shared-key calls to core.
	srv.WithWaveCompute(WaveLaneWorkloadsContext, false).WithWaveCompute(WaveLaneWorkloadsStory, false)
	beforeCounter := counter.Calls()
	for _, p := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, p))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Errorf("OFF %s = %d %s, want core forward", p, rec.Code, rec.Body.String())
		}
	}
	if counter.Calls() != beforeCounter+2 {
		t.Errorf("flag OFF counter delta = %d, want 2", counter.Calls()-beforeCounter)
	}
}
