// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

func ecosystemEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	vars[api.EcosystemComputeEnvVar] = "true"
	delete(vars, api.DeltaUnionComputeEnvVar)
	return vars
}

func TestEcosystemRequestBudgetUnderServerWriteTimeout(t *testing.T) {
	t.Parallel()
	if api.EcosystemRequestBudget >= serverWriteTimeout {
		t.Fatalf("api.EcosystemRequestBudget = %v >= serverWriteTimeout %v", api.EcosystemRequestBudget, serverWriteTimeout)
	}
}

// TestApplyEcosystemComputeOffReadsOnlyFlag pins the dark default: OFF
// reads ESHU_API_ECOSYSTEM_COMPUTE and nothing else, opening no graph.
func TestApplyEcosystemComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	vars := ecosystemEnv(nil)
	vars[api.EcosystemComputeEnvVar] = ""
	env := &recordingEnv{vars: vars}
	graph := newGraphReadRuntime(&boot{}, env.get)
	srv := api.NewServer("key")
	if err := applyEcosystemCompute(srv, env.get, "key", graph, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF: err = %v", err)
	}
	for key := range env.keys() {
		if key != api.EcosystemComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("OFF asked the graph runtime; want no load and no open")
	}
}

// TestApplyEcosystemComputeProfileValidation pins ESHU_QUERY_PROFILE
// refusal when trimmed value is neither "" nor "production".
func TestApplyEcosystemComputeProfileValidation(t *testing.T) {
	t.Parallel()

	for _, bad := range []string{"local_lightweight", "staging", "dev"} {
		srv := api.NewServer("key")
		get := bootEnv(ecosystemEnv(map[string]string{g2PureQueryProfileEnv: bad}))
		graph := newGraphReadRuntime(&boot{}, get)
		err := applyEcosystemCompute(srv, get, "key", graph, nil)
		if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Errorf("profile=%q err = %v, want refusal naming %s", bad, err, g2PureQueryProfileEnv)
		}
		if graph.loadBuilt || graph.source != nil {
			t.Errorf("profile=%q touched graph runtime before failing", bad)
		}
	}

	// Trimmed "production" succeeds.
	b := &boot{}
	get := bootEnv(ecosystemEnv(map[string]string{g2PureQueryProfileEnv: " production "}))
	graph, _ := findingsFakeGraphRuntime(b, get, &fakeGraphFactory{})
	srv := api.NewServer("key")
	if err := applyEcosystemCompute(srv, get, "key", graph, nil); err != nil {
		t.Fatalf("trimmed production profile err = %v, want nil", err)
	}
}

// TestApplyEcosystemComputeNoAPIKeyStaysUnmounted pins that ON with an
// empty shared key logs an error, opens no graph, and stays unconfigured.
func TestApplyEcosystemComputeNoAPIKeyStaysUnmounted(t *testing.T) {
	t.Parallel()

	get := bootEnv(ecosystemEnv(nil))
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("")
	if err := applyEcosystemCompute(srv, get, "", graph, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want boot with lane unmounted", err)
	}
	if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), "enforcement source") {
		t.Errorf("logs = %s, want error naming enforcement source", logs.String())
	}
	if graph.loadBuilt || graph.source != nil {
		t.Error("no-apiKey boot must not touch graph")
	}
}

// TestApplyEcosystemComputeRefusesInvalidGraphAndOpenError pins that
// invalid graph config or an open failure refuses boot under this flag
// without leaking passwords.
func TestApplyEcosystemComputeRefusesInvalidGraphAndOpenError(t *testing.T) {
	t.Parallel()

	get := bootEnv(ecosystemEnv(map[string]string{graphread.EnvDatabase: "system"}))
	graph := newGraphReadRuntime(&boot{}, get)
	srv := api.NewServer("key")
	err := applyEcosystemCompute(srv, get, "key", graph, nil)
	if err == nil || !strings.Contains(err.Error(), api.EcosystemComputeEnvVar) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("invalid config err = %v, want refusal under %s without leaking password", err, api.EcosystemComputeEnvVar)
	}

	boom := errors.New("dial boom")
	openGet := bootEnv(ecosystemEnv(nil))
	openGraph := newGraphReadRuntime(&boot{}, openGet)
	openGraph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, boom }
	err = applyEcosystemCompute(srv, openGet, "key", openGraph, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.EcosystemComputeEnvVar) {
		t.Fatalf("open error = %v, want wrapped boom under %s", err, api.EcosystemComputeEnvVar)
	}
}

// TestApplyEcosystemComputeGraphAbsentBootsDegraded503 pins that ON
// with no graph opt-in boots degraded (graph_ready=false, library=false)
// and serves both #219 and #407 with local 503 (never panics, never
// forwards to core).
func TestApplyEcosystemComputeGraphAbsentBootsDegraded503(t *testing.T) {
	t.Parallel()

	_, coreHits := countingCore(t)
	get := bootEnv(map[string]string{api.EcosystemComputeEnvVar: "1"})
	graph := newGraphReadRuntime(&boot{}, get)
	var logs bytes.Buffer
	srv := api.NewServer("key")
	if err := applyEcosystemCompute(srv, get, "key", graph, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("err = %v, want degraded boot", err)
	}
	if !strings.Contains(logs.String(), graphread.EnvURI) || !strings.Contains(logs.String(), `"graph_ready":false`) || !strings.Contains(logs.String(), `"library":false`) {
		t.Errorf("logs = %s, want missing graph piece, graph_ready=false, library=false", logs.String())
	}
	if graph.source != nil {
		t.Error("graph opened despite absent graph opt-in")
	}

	handler := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v0/ecosystem/overview", ""},
		{http.MethodGet, "/api/v0/ecosystem/dependency-graph", ""},
		{http.MethodPost, "/api/v0/ecosystem/graph-summary", `{}`},
		{http.MethodPost, "/api/v0/ecosystem/graph-summary", `{"repo_id":"repo-1"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("degraded %s %s = %d Retry-After=%q %q, want local 503 no Retry-After", tc.method, tc.path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
	}
	if got := coreHits.Load(); got != 0 {
		t.Errorf("core hits = %d, want 0", got)
	}
}

// TestApplyEcosystemComputeWiresGraphReadyZeroPGAndSharesRuntime pins
// that ON opens only the shared graph source (zero PG pools, single
// graph_read closer) and shares an already-opened graphReadRuntime.
func TestApplyEcosystemComputeWiresGraphReadyZeroPGAndSharesRuntime(t *testing.T) {
	t.Parallel()

	b := &boot{}
	vars := ecosystemEnv(map[string]string{api.GraphEntitiesComputeEnvVar: "true"})
	get := bootEnv(vars)
	graph := newGraphReadRuntime(b, get)
	chains := &supplyChainChainSource{}
	srv := api.NewServer("key")
	var logs bytes.Buffer

	if err := applyGraphEntitiesCompute(srv, get, "key", graph, chains, discardLog()); err != nil {
		t.Fatalf("applyGraphEntitiesCompute: %v", err)
	}
	firstSource := graph.source
	if firstSource == nil {
		t.Fatal("graph-entities did not open shared graph source")
	}
	t.Cleanup(func() { _ = firstSource.Close(context.Background()) })

	if err := applyEcosystemCompute(srv, get, "key", graph, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyEcosystemCompute: %v", err)
	}
	if graph.source != firstSource {
		t.Error("ecosystem opened a second graph source instead of sharing graphReadRuntime")
	}
	if !strings.Contains(logs.String(), `"graph_ready":true`) || !strings.Contains(logs.String(), `"library":true`) {
		t.Errorf("logs = %s, want graph_ready=true and library=true", logs.String())
	}
	closers := b.closers()
	if len(closers) != 1 || closers[0].name != graphReadPoolCloser {
		t.Fatalf("closers = %+v, want exactly [%s] (zero PG pools)", closers, graphReadPoolCloser)
	}
}

// TestApplyEcosystemComputeWiresForEcosystemLaneAndNoFulltextGoroutine
// pins:
//  1. GraphDriven: false and isolated Getenv prevent fulltext.Start
//     from spawning any background Readiness.Watch goroutine or issuing
//     boot-time graph queries even when ESHU_INFRA_SEARCH_KEY_READ=1
//     and hostile semantic search env vars are set.
//  2. Serving GET /api/v0/ecosystem/overview records Neo4j read spans
//     named graphread.EcosystemSpanName (not impact's default).
//  3. An already-expired caller deadline answers core's fixed HTTP 500
//     (QueryRunner parent-first default) without opening a session.
func TestApplyEcosystemComputeWiresForEcosystemLaneAndNoFulltextGoroutine(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(ecosystemEnv(map[string]string{
		"ESHU_INFRA_SEARCH_KEY_READ":           "1",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER":  "bogus-invalid",
		"ESHU_SEMANTIC_PROVIDER_PROFILES_JSON": "not-json",
	}))
	fake := &fakeGraphFactory{rows: []map[string]any{{"c": int64(3)}}}
	graph, opens := findingsFakeGraphRuntime(b, get, fake)
	srv := api.NewServer("key")
	if err := applyEcosystemCompute(srv, get, "key", graph, discardLog()); err != nil {
		t.Fatalf("applyEcosystemCompute: %v", err)
	}
	if *opens != 1 {
		t.Fatalf("source opens = %d, want 1", *opens)
	}

	// Give any erroneously-spawned fulltext.Start goroutine time to fire
	// and assert zero sessions opened at boot (proves GraphDriven: false).
	time.Sleep(30 * time.Millisecond)
	if opened, _, _ := fake.counts(); opened != 0 {
		t.Fatalf("boot opened %d graph sessions, want 0 (GraphDriven must be false so fulltext.Start spawns no watch goroutine)", opened)
	}

	handler := srv.Handler(api.DefaultV0Sunset)
	spanRec := &storespans.RecordingStoreSpans{}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/ecosystem/overview", nil)
	req = req.WithContext(storespans.WithStoreSpanRecorder(req.Context(), spanRec))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v0/ecosystem/overview = %d %q, want 200", rec.Code, rec.Body.String())
	}
	spans := spanRec.Snapshot()
	if len(spans) != 4 {
		t.Fatalf("spans = %d (%+v), want 4 ecosystem spans", len(spans), spans)
	}
	for _, span := range spans {
		if span.System != storespans.StoreSystemNeo4j || span.Operation != storespans.StoreOpRead || span.Name != graphread.EcosystemSpanName {
			t.Errorf("span = %+v, want neo4j read named %q", span, graphread.EcosystemSpanName)
		}
	}

	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	expiredReq := httptest.NewRequest(http.MethodGet, "/api/v0/ecosystem/overview", nil).WithContext(expiredCtx)
	expiredReq.Header.Set("Authorization", "Bearer key")
	expiredRec := httptest.NewRecorder()
	handler.ServeHTTP(expiredRec, expiredReq)
	if expiredRec.Code != http.StatusInternalServerError || !strings.Contains(expiredRec.Body.String(), "ecosystem overview read failed") {
		t.Errorf("expired caller deadline = %d %q, want core fixed 500 (not 504)", expiredRec.Code, expiredRec.Body.String())
	}
	if opened, _, _ := fake.counts(); opened != 4 {
		t.Fatalf("sessions opened = %d, want 4 (expired deadline must not open a session)", opened)
	}
}

func TestBuildEcosystemMuxRequiresGraphAndShieldsEnv(t *testing.T) {
	t.Parallel()

	if _, err := buildEcosystemMuxForFlag(bootEnv(nil), "key", nil, nil, api.EcosystemComputeEnvVar); err == nil {
		t.Fatal("nil graph must be refused by buildEcosystemMuxForFlag")
	}
	if got := ecosystemGateGetenv()("ESHU_INFRA_SEARCH_KEY_READ"); got != "" {
		t.Errorf("ecosystemGateGetenv returned %q, want empty allowlist", got)
	}
}

func TestApplyWave5LanesRefusesEcosystemNonProductionProfile(t *testing.T) {
	t.Setenv(api.EcosystemComputeEnvVar, "1")
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")

	srv := newServer("key", discardLog())
	apiSrv := api.NewServer("key")
	b := &boot{api: apiSrv}
	err := srv.applyWave5Lanes(b, apiSrv, newGraphReadRuntime(b, func(string) string { return "" }))
	if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
		t.Fatalf("applyWave5Lanes(invalid profile) = %v, want refusal naming %s", err, g2PureQueryProfileEnv)
	}
}

// TestApplyEcosystemComputeWiresOptionalSummaryReader proves
// applyEcosystemComputeUnifiedWithSummaryReader logs summaries_ready=true
// when an already-probed summary DB is provided (reusing it with zero new
// pool closers) and serves GET /api/v0/ecosystem/dependency-graph with
// 200 OK over the wired coreserve mux.
func TestApplyEcosystemComputeWiresOptionalSummaryReader(t *testing.T) {
	t.Parallel()

	b := &boot{}
	get := bootEnv(ecosystemEnv(nil))
	fake := &fakeGraphFactory{rows: nil}
	graph, _ := findingsFakeGraphRuntime(b, get, fake)
	srv := api.NewServer("key")
	stubDB := statusFakePool(t, 2)
	var logs bytes.Buffer

	if err := applyEcosystemComputeUnifiedWithSummaryReader(srv, get, "key", graph, stubDB, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("applyEcosystemComputeUnifiedWithSummaryReader: %v", err)
	}
	if !strings.Contains(logs.String(), `"summaries_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":true`) {
		t.Fatalf("logs = %s, want summaries_ready=true and graph_ready=true", logs.String())
	}
	if closers := b.closers(); len(closers) != 1 || closers[0].name != graphReadPoolCloser {
		t.Fatalf("closers = %+v, want only [%s] (zero new PG pools opened)", closers, graphReadPoolCloser)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v0/ecosystem/dependency-graph?scope=all&include_summaries=false", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total_repos":0`) {
		t.Fatalf("GET /api/v0/ecosystem/dependency-graph = %d %q, want 200 empty graph", rec.Code, rec.Body.String())
	}
}
