// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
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

const runtimeDeclarationsPath = "/api/v0/runtime-declarations/query"

// runtimeDeclGraphFake backs real graphread.QueryRunner instances for hermetic
// parity and failure proofs, dispatching on the Cypher shapes the pinned
// handler emits and recording every statement for scanner corpus verification.
type runtimeDeclGraphFake struct {
	mu          sync.Mutex
	pageRows    []map[string]any
	exclRows    []map[string]any
	nameRows    []map[string]any
	pageErr     error
	exclErr     error
	nameErr     error
	onNameRun   func()
	stmts       []string
	runs        int
	pageHandler func(params map[string]any) []map[string]any
}

func (f *runtimeDeclGraphFake) NewReadSession(context.Context) graphread.Session {
	return &runtimeDeclFakeSession{f: f}
}
func (f *runtimeDeclGraphFake) Close(context.Context) error { return nil }

func (f *runtimeDeclGraphFake) snapshot() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...), f.runs
}

type runtimeDeclFakeSession struct{ f *runtimeDeclGraphFake }

func (s *runtimeDeclFakeSession) Close(context.Context) error { return nil }

func (s *runtimeDeclFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.runs++
	s.f.stmts = append(s.f.stmts, cypher)
	pageRows, exclRows, nameRows := s.f.pageRows, s.f.exclRows, s.f.nameRows
	pageErr, exclErr, nameErr := s.f.pageErr, s.f.exclErr, s.f.nameErr
	onNameRun, pageHandler := s.f.onNameRun, s.f.pageHandler
	s.f.mu.Unlock()

	switch {
	case strings.Contains(cypher, "MATCH (r:Repository)"):
		if onNameRun != nil {
			onNameRun()
		}
		return nameRows, nameErr
	case strings.Contains(cypher, "AS excluded_count"):
		return exclRows, exclErr
	default:
		if pageErr != nil {
			return nil, pageErr
		}
		if pageHandler != nil {
			return pageHandler(params), nil
		}
		return pageRows, nil
	}
}

func runtimeDeclSeededFake() *runtimeDeclGraphFake {
	allRows := []map[string]any{
		{
			"repo_id": "repo-1", "relative_path": ".nvmrc", "scope_dir": ".",
			"line_number": int64(1), "order_index": int64(0),
			"runtime": "node", "source_kind": "nvmrc", "tool_name": nil,
			"raw_spec": "18.19.1", "spec_kind": "exact",
			"version_major": int64(18), "version_minor": int64(19), "version_patch": int64(1), "distribution": nil,
		},
		{
			"repo_id": "repo-2", "relative_path": ".python-version", "scope_dir": ".",
			"line_number": int64(1), "order_index": int64(0),
			"runtime": "python", "source_kind": "python_version", "tool_name": "pyenv",
			"raw_spec": "3.11.6", "spec_kind": "exact",
			"version_major": int64(3), "version_minor": int64(11), "version_patch": int64(6), "distribution": "cpython",
		},
	}
	return &runtimeDeclGraphFake{
		pageRows: allRows,
		exclRows: []map[string]any{
			{"spec_kind": "partial", "excluded_count": int64(1)},
			{"spec_kind": "range", "excluded_count": int64(2)},
		},
		nameRows: []map[string]any{
			{"repo_id": "repo-1", "repo_name": "alpha-service"},
			{"repo_id": "repo-2", "repo_name": "beta-worker"},
		},
		pageHandler: func(params map[string]any) []map[string]any {
			cursorRepo, _ := params["cursor_repo_id"].(string)
			limit, _ := params["limit"].(int)
			var out []map[string]any
			for _, r := range allRows {
				if cursorRepo != "" && r["repo_id"].(string) <= cursorRepo {
					continue
				}
				out = append(out, r)
				if limit > 0 && len(out) >= limit {
					break
				}
			}
			return out
		},
	}
}

func runtimeDeclMux(t testing.TB, fake graphread.SessionFactory) http.Handler {
	t.Helper()
	env := map[string]string{
		graphread.EnvURI: "bolt://127.0.0.1:7687", graphread.EnvUsername: "neo4j",
		graphread.EnvPassword: "testpass", graphread.EnvDatabase: "neo4j",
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
		DB: nil, Graph: runner.ForRuntimeDeclarationsLane(),
		Getenv: func(string) string { return "" }, APIKey: skeletonTestKey,
		AuthEnforcementConfigured: true, Profile: coreserve.QueryProfile("production"),
		GraphBackend: coreserve.GraphBackendNeo4j,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func runtimeDeclReq(target, body, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

func TestRuntimeDeclarationsDifferentialParityAndScannerCorpus(t *testing.T) {
	t.Parallel()

	localFake := runtimeDeclSeededFake()
	localMux := runtimeDeclMux(t, localFake)
	directMux := runtimeDeclMux(t, runtimeDeclSeededFake())
	relayCore := httptest.NewServer(runtimeDeclMux(t, runtimeDeclSeededFake()))
	defer relayCore.Close()

	localSrv := NewServer(skeletonTestKey).
		WithRuntimeDeclarationsCompute(true).
		WithRuntimeDeclarationsHandler(localMux).
		WithRuntimeDeclarationsReady(true)
	localHandler := localSrv.Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).WithRuntimeDeclarationsCompute(false).Handler(DefaultV0Sunset)

	page1Rec := httptest.NewRecorder()
	directMux.ServeHTTP(page1Rec, runtimeDeclReq(runtimeDeclarationsPath, `{"limit":1}`, "Bearer "+skeletonTestKey, ""))
	var page1 struct {
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(page1Rec.Body.Bytes(), &page1); err != nil || page1.NextCursor == "" {
		t.Fatalf("page1 cursor decode = (%q, %v), body=%s", page1.NextCursor, err, page1Rec.Body.String())
	}

	cases := []struct {
		name, target, body string
		code               int
	}{
		{"all declarations", runtimeDeclarationsPath, `{}`, http.StatusOK},
		{"filter runtime source_kind repo_ids", runtimeDeclarationsPath, `{"runtime":"node","source_kind":"nvmrc","repo_ids":["repo-1"]}`, http.StatusOK},
		{"version_below 2-part", runtimeDeclarationsPath, `{"runtime":"node","version_below":"20.10"}`, http.StatusOK},
		{"version_below 3-part", runtimeDeclarationsPath, `{"runtime":"node","version_below":"20.10.1"}`, http.StatusOK},
		{"major_below", runtimeDeclarationsPath, `{"runtime":"node","major_below":20}`, http.StatusOK},
		{"cursor page 2", runtimeDeclarationsPath, `{"limit":1,"cursor":"` + page1.NextCursor + `"}`, http.StatusOK},
		{"trailing slash twin", runtimeDeclarationsPath + "/", `{"runtime":"node"}`, http.StatusNotFound},
		{"v1 alias", "/api/v1/runtime-declarations/query", `{"runtime":"node"}`, http.StatusOK},
		{"400 empty body", runtimeDeclarationsPath, ``, http.StatusBadRequest},
		{"400 malformed json", runtimeDeclarationsPath, `{`, http.StatusBadRequest},
		{"400 unknown field", runtimeDeclarationsPath, `{"majorbelow":20}`, http.StatusBadRequest},
		{"400 major without runtime", runtimeDeclarationsPath, `{"major_below":20}`, http.StatusBadRequest},
		{"400 both bounds", runtimeDeclarationsPath, `{"runtime":"node","major_below":20,"version_below":"20.1"}`, http.StatusBadRequest},
		{"400 invalid limit", runtimeDeclarationsPath, `{"limit":201}`, http.StatusBadRequest},
		{"400 bad cursor", runtimeDeclarationsPath, `{"cursor":"not-a-cursor"}`, http.StatusBadRequest},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			gotLocal, wantDirect, wantRelay := httptest.NewRecorder(), httptest.NewRecorder(), httptest.NewRecorder()
			localHandler.ServeHTTP(gotLocal, runtimeDeclReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			directMux.ServeHTTP(wantDirect, runtimeDeclReq(strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1), tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, runtimeDeclReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.code {
				t.Errorf("%s (%q): status = %d, want %d; body=%s", tc.name, accept, gotLocal.Code, tc.code, gotLocal.Body.String())
			}
			if gotLocal.Code != wantDirect.Code || gotLocal.Body.String() != wantDirect.Body.String() {
				t.Errorf("%s (%q): local vs direct mismatch:\n local (%d): %s\ndirect (%d): %s", tc.name, accept, gotLocal.Code, gotLocal.Body.String(), wantDirect.Code, wantDirect.Body.String())
			}
			if wantRelay.Code != http.StatusServiceUnavailable || !strings.Contains(wantRelay.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("%s (%q): off status = %d %s, want local 503 unconfigured", tc.name, accept, wantRelay.Code, wantRelay.Body.String())
			}
			if gotLocal.Header().Get("Content-Type") != wantDirect.Header().Get("Content-Type") {
				t.Errorf("%s (%q): Content-Type = %q, want %q", tc.name, accept, gotLocal.Header().Get("Content-Type"), wantDirect.Header().Get("Content-Type"))
			}
		}
	}

	stmts, _ := localFake.snapshot()
	if len(stmts) < 10 {
		t.Fatalf("recorded %d statements, want >= 10 across corpus", len(stmts))
	}
	var sawPage, sawExcluded, sawNames bool
	for _, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("recorded Cypher flagged by scanner %v:\n%s", findings, stmt)
		}
		sawPage = sawPage || (strings.Contains(stmt, "MATCH (d:RuntimeDeclaration)") && strings.Contains(stmt, "ORDER BY"))
		sawExcluded = sawExcluded || strings.Contains(stmt, "AS excluded_count")
		sawNames = sawNames || strings.Contains(stmt, "MATCH (r:Repository)")
	}
	if !sawPage || !sawExcluded || !sawNames {
		t.Fatalf("corpus coverage page=%v excluded=%v names=%v, want all true", sawPage, sawExcluded, sawNames)
	}
}

func TestRuntimeDeclarationsErrorClassesDegradationAndAuth(t *testing.T) {
	t.Parallel()

	canary := errors.New("bolt://secret-host:7687 password=hunter2 exploded")
	t.Run("503 504 500 and readNames degradation", func(t *testing.T) {
		t.Parallel()
		for name, tc := range map[string]struct {
			fake       *runtimeDeclGraphFake
			body       string
			wantCode   int
			wantSub    string
			retryAfter bool
			wantRuns   int
		}{
			"empty result set": {&runtimeDeclGraphFake{}, `{"runtime":"node"}`, http.StatusOK, `"declarations":[]`, false, 1},
			"503 unavailable retried once": {
				&runtimeDeclGraphFake{pageErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}},
				`{"runtime":"node"}`, http.StatusServiceUnavailable, "graph temporarily unavailable", true, 2,
			},
			"504 deadline": {
				&runtimeDeclGraphFake{pageErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}},
				`{"runtime":"node"}`, http.StatusGatewayTimeout, "graph query exceeded its deadline", false, 1,
			},
			"500 unclassified page": {
				&runtimeDeclGraphFake{pageErr: canary},
				`{"runtime":"node"}`, http.StatusInternalServerError, "runtime declaration graph read failed", false, 1,
			},
			"500 unclassified excluded": {
				&runtimeDeclGraphFake{pageRows: runtimeDeclSeededFake().pageRows[:1], exclErr: canary},
				`{"runtime":"node","major_below":20}`, http.StatusInternalServerError, "runtime declaration comparison exclusion read failed", false, 2,
			},
			"readNames non-cancel degrades to 200": {
				&runtimeDeclGraphFake{pageRows: runtimeDeclSeededFake().pageRows[:1], nameErr: canary},
				`{"runtime":"node"}`, http.StatusOK, "runtime_declaration_repository_names_unavailable", false, 2,
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				srv := NewServer(skeletonTestKey).
					WithRuntimeDeclarationsCompute(true).
					WithRuntimeDeclarationsHandler(runtimeDeclMux(t, tc.fake)).
					WithRuntimeDeclarationsReady(true)
				rec := httptest.NewRecorder()
				srv.Handler(DefaultV0Sunset).ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, tc.body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantSub) {
					t.Fatalf("status=%d body=%q, want %d containing %q", rec.Code, rec.Body.String(), tc.wantCode, tc.wantSub)
				}
				if strings.Contains(rec.Body.String(), "hunter2") || strings.Contains(rec.Body.String(), "secret-host") {
					t.Errorf("body leaked driver secret: %q", rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After") != ""; got != tc.retryAfter {
					t.Errorf("Retry-After present = %v, want %v", got, tc.retryAfter)
				}
				if _, runs := tc.fake.snapshot(); runs != tc.wantRuns {
					t.Errorf("graph runs = %d, want %d", runs, tc.wantRuns)
				}
			})
		}
	})

	t.Run("readNames client cancel does not degrade to 200", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		fake := runtimeDeclSeededFake()
		fake.onNameRun = cancel
		fake.nameErr = context.Canceled
		srv := NewServer(skeletonTestKey).
			WithRuntimeDeclarationsCompute(true).
			WithRuntimeDeclarationsHandler(runtimeDeclMux(t, fake)).
			WithRuntimeDeclarationsReady(true)
		rec := httptest.NewRecorder()
		srv.Handler(DefaultV0Sunset).ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, `{"runtime":"node"}`, "Bearer "+skeletonTestKey, "").WithContext(ctx))
		if rec.Code == http.StatusOK {
			t.Fatalf("canceled readNames degraded to 200: %s", rec.Body.String())
		}
	})

	t.Run("401 keyless 403 deny 503 unready and foreign credential relay", func(t *testing.T) {
		t.Parallel()
		_, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
		fake := runtimeDeclSeededFake()
		srv := NewServer(skeletonTestKey).
			WithRuntimeDeclarationsCompute(true).
			WithRuntimeDeclarationsHandler(runtimeDeclMux(t, fake)).
			WithRuntimeDeclarationsReady(true)
		h := srv.Handler(DefaultV0Sunset)

		junkReq := runtimeDeclReq(runtimeDeclarationsPath, `{}`, "", "")
		junkReq.Header.Set("Cookie", "junk=1")
		for _, req := range []*http.Request{runtimeDeclReq(runtimeDeclarationsPath, `{}`, "", ""), junkReq} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("keyless/junk status = %d, want 401", rec.Code)
			}
		}
		if _, runs := fake.snapshot(); runs != 0 || coreHits.Load() != 0 {
			t.Fatalf("401 touched backends: graphRuns=%d coreHits=%d", runs, coreHits.Load())
		}

		denyRec := httptest.NewRecorder()
		idx := mustWaveComputeLaneIndex(WaveLaneRuntimeDeclarations)
		srv.serveWaveComputeLocalAs(denyRec, runtimeDeclReq(runtimeDeclarationsPath, `{}`, "Bearer "+skeletonTestKey, ""), false, idx, authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden {
			t.Fatalf("deny status = %d, want 403", denyRec.Code)
		}

		srv.WithRuntimeDeclarationsReady(false)
		unreadyRec := httptest.NewRecorder()
		h.ServeHTTP(unreadyRec, runtimeDeclReq(runtimeDeclarationsPath, `{}`, "Bearer "+skeletonTestKey, ""))
		if unreadyRec.Code != http.StatusServiceUnavailable || coreHits.Load() != 0 {
			t.Fatalf("unready = %d coreHits=%d, want 503 and 0 core", unreadyRec.Code, coreHits.Load())
		}

		foreignRec := httptest.NewRecorder()
		h.ServeHTTP(foreignRec, runtimeDeclReq(runtimeDeclarationsPath, `{}`, "Bearer foreign-scoped-token", ""))
		if foreignRec.Code != http.StatusUnauthorized || coreHits.Load() != 0 {
			t.Fatalf("foreign bearer = %d coreHits=%d, want fail-closed 401 with 0 core hits", foreignRec.Code, coreHits.Load())
		}
	})
}

// TestRuntimeDeclarationsZeroCoreAndDefaultTransportTripwire proves the
// flag-ON path makes zero outbound HTTP calls on srv's core client and
// http.DefaultTransport, and records the expected Neo4j store spans.
// Not parallel: it swaps http.DefaultTransport.
func TestRuntimeDeclarationsZeroCoreAndDefaultTransportTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	srv := NewServer(skeletonTestKey).
		WithRuntimeDeclarationsCompute(true).
		WithRuntimeDeclarationsHandler(runtimeDeclMux(t, runtimeDeclSeededFake())).
		WithRuntimeDeclarationsReady(true)
	spanRec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(spanRec, srv.Handler(DefaultV0Sunset))

	RunProof(t, handler, spanRec, []ProofCase{
		{
			Name: "runtime declarations local comparison read", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: runtimeDeclarationsPath, Body: `{"runtime":"node","version_below":"20.10"}`, Credential: "valid"}},
			WantStatuses: []int{http.StatusOK},
			WantSpans:    []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 3, Max: 3}},
		},
		{
			Name: "runtime declarations 401 silence", Kind: ProofRead,
			Requests:     []ProofRequest{{Method: http.MethodPost, Path: runtimeDeclarationsPath, Body: `{}`, Credential: "missing"}},
			WantStatuses: []int{http.StatusUnauthorized},
		},
	})
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
	for _, sp := range spanRec.Snapshot() {
		if sp.Name != graphread.RuntimeDeclarationsSpanName {
			t.Errorf("span = %+v, want Name=%s", sp, graphread.RuntimeDeclarationsSpanName)
		}
	}
}

// BenchmarkRuntimeDeclarationsLocalVsRelay compares local flag-ON compute
// against the flag-OFF unconfigured path over the identical coreserve
// mux (post-P8: no relay remains, the OFF leg terminates locally with
// 503 and zero core hits).
func BenchmarkRuntimeDeclarationsLocalVsRelay(b *testing.B) {
	body := `{"runtime":"node","version_below":"20.10"}`
	localMux := runtimeDeclMux(b, runtimeDeclSeededFake())

	localHandler := NewServer(skeletonTestKey).
		WithRuntimeDeclarationsCompute(true).
		WithRuntimeDeclarationsHandler(localMux).
		WithRuntimeDeclarationsReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).
		WithRuntimeDeclarationsCompute(false).
		Handler(DefaultV0Sunset)

	b.Run("local", func(b *testing.B) {
		rec := httptest.NewRecorder()
		localHandler.ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			b.Fatalf("warmup local = %d, want 200", rec.Code)
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			localHandler.ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, body, "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusOK {
				b.Fatalf("local status = %d, want 200", rec.Code)
			}
		}
	})
	b.Run("off", func(b *testing.B) {
		rec := httptest.NewRecorder()
		offHandler.ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, body, "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusServiceUnavailable {
			b.Fatalf("warmup off = %d, want 503", rec.Code)
		}
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			rec := httptest.NewRecorder()
			offHandler.ServeHTTP(rec, runtimeDeclReq(runtimeDeclarationsPath, body, "Bearer "+skeletonTestKey, ""))
		}
	})
}
