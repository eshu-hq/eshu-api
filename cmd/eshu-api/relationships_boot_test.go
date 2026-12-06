// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

const (
	relCatalogPath   = "/api/v0/relationships/catalog"
	relCatalogV1Path = "/api/v1/relationships/catalog"
	relEdgesPath     = "/api/v0/relationships/edges"
	relEdgesV1Path   = "/api/v1/relationships/edges"
)

type relBootGraphFake struct {
	mu     sync.Mutex
	stmts  []string
	runErr error
}

func (f *relBootGraphFake) NewReadSession(context.Context) graphread.Session {
	return &relBootFakeSession{f: f}
}

func (f *relBootGraphFake) Close(context.Context) error { return nil }

func (f *relBootGraphFake) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...)
}

type relBootFakeSession struct{ f *relBootGraphFake }

func (s *relBootFakeSession) Close(context.Context) error { return nil }

func (s *relBootFakeSession) Run(_ context.Context, cypher string, _ map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.stmts = append(s.f.stmts, cypher)
	err := s.f.runErr
	s.f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(cypher, "RETURN count(r) AS count"):
		return []map[string]any{{"count": int64(2)}}, nil
	case strings.Contains(cypher, "RETURN type(r) AS verb"):
		return []map[string]any{{"verb": "DEPENDS_ON", "source_tool": "terraform", "count": int64(2)}}, nil
	default:
		return []map[string]any{{
			"source_id": "wl:api", "source_name": "orders-api",
			"target_id": "wl:db", "target_name": "orders-db",
			"evidence": "boot-seeded", "source_tool": "terraform",
		}}, nil
	}
}

func relBootGraphRuntime(b *boot, get func(string) string, fake graphread.SessionFactory) (*graphReadRuntime, *int) {
	rt := newGraphReadRuntime(b, get)
	opens := 0
	rt.openSource = func(cfg graphread.Config) (*graphread.Source, error) {
		opens++
		return graphread.NewSource(fake, cfg)
	}
	return rt, &opens
}

func relBootWirers() map[api.WaveComputeLane]waveLaneWirer {
	return map[api.WaveComputeLane]waveLaneWirer{
		api.WaveLaneRelationshipsCatalog: wireRelationshipsCatalogCompute,
		api.WaveLaneRelationshipsEdges:   wireRelationshipsEdgesCompute,
	}
}

func relBootReq(target, body, auth string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req
}

func relAllOnEnv(extra map[string]string) map[string]string {
	vars := graphEnv(extra)
	delete(vars, api.DeltaUnionComputeEnvVar)
	vars[api.RelationshipsCatalogComputeEnvVar] = "1"
	vars[api.RelationshipsEdgesComputeEnvVar] = "true"
	return vars
}

func TestRelationshipsInitRegistersWaveLaneWirers(t *testing.T) {
	t.Parallel()
	for _, lane := range []api.WaveComputeLane{
		api.WaveLaneRelationshipsCatalog,
		api.WaveLaneRelationshipsEdges,
	} {
		if waveLaneWirers[lane] == nil {
			t.Fatalf("init() did not register wirer for %s", lane)
		}
	}
}

func TestRelationshipsBootOffReadsOnlyFlagsAndOpensNothing(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	vars := graphEnv(map[string]string{
		"ESHU_API_ADMIN_READ_DSN":  ":::bogus:::",
		"ESHU_API_STATUS_READ_DSN": ":::bogus:::",
	})
	delete(vars, api.DeltaUnionComputeEnvVar)
	env := &recordingEnv{vars: vars}
	b := &boot{}
	graph, opens := relBootGraphRuntime(b, env.get, &relBootGraphFake{})
	srv := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
		Boot: b, Server: srv, Getenv: env.get, APIKey: "key", Graph: graph,
	}); err != nil {
		t.Fatalf("applyWaveComputeLanes OFF = %v", err)
	}
	if *opens != 0 || graph.loadBuilt || len(b.pools) != 0 || len(b.wavePrimaryPools) != 0 {
		t.Fatalf("OFF touched stores: opens=%d loadBuilt=%v pools=%d wavePrimary=%d",
			*opens, graph.loadBuilt, len(b.pools), len(b.wavePrimaryPools))
	}
	for k := range env.keys() {
		if k == graphread.EnvURI || strings.HasSuffix(k, "_DSN") {
			t.Errorf("OFF read backend env %q", k)
		}
	}
	h := srv.Handler(api.DefaultV0Sunset)
	for _, tc := range []struct{ path, body string }{
		{relCatalogPath, `{}`},
		{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, relBootReq(tc.path, tc.body, "Bearer key"))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"relayed":true`) {
			t.Fatalf("OFF %s = %d %q, want 200 core forward", tc.path, rec.Code, rec.Body.String())
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("OFF core hits = %d, want 2", hits.Load())
	}
}

func TestRelationshipsBootFailClosedAndConfigRefusal(t *testing.T) {
	t.Parallel()

	t.Run("missing APIKey fails closed unwired without touching graph", func(t *testing.T) {
		t.Parallel()
		core := screamingCore(t)
		b := &boot{}
		get := bootEnv(relAllOnEnv(nil))
		graph, opens := relBootGraphRuntime(b, get, &relBootGraphFake{})
		log, buf := bootLog()
		srv := api.NewServer(core.URL, "")
		if err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
			Boot: b, Server: srv, Getenv: get, APIKey: "", Graph: graph, Log: log,
		}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if *opens != 0 || graph.loadBuilt || len(b.pools) != 0 {
			t.Fatalf("missing APIKey touched stores: opens=%d loadBuilt=%v pools=%d", *opens, graph.loadBuilt, len(b.pools))
		}
		if !strings.Contains(buf.String(), "enforcement source") {
			t.Errorf("logs = %s, want missing enforcement source error", buf.String())
		}
		h := srv.Handler(api.DefaultV0Sunset)
		for _, tc := range []struct{ path, body string }{
			{relCatalogPath, `{}`},
			{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
		} {
			for _, auth := range []string{"", "Bearer any-key"} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, relBootReq(tc.path, tc.body, auth))
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("%s auth=%q = %d, want 401", tc.path, auth, rec.Code)
				}
			}
		}
	})

	t.Run("missing graph runtime, unset URI, or nil opened source fails closed 503", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			nilGraph  bool
			nilSource bool
		}{
			{"unset_uri", false, false},
			{"nil_graph_runtime", true, false},
			{"nil_opened_source", false, true},
		} {
			core := screamingCore(t)
			vars := map[string]string{
				api.RelationshipsCatalogComputeEnvVar: "1",
				api.RelationshipsEdgesComputeEnvVar:   "1",
			}
			if tc.nilSource {
				vars = relAllOnEnv(nil)
			}
			get := bootEnv(vars)
			b := &boot{}
			var graph *graphReadRuntime
			if !tc.nilGraph {
				graph = newGraphReadRuntime(b, get)
				if tc.nilSource {
					graph.openSource = func(graphread.Config) (*graphread.Source, error) { return nil, nil }
				}
			}
			telBuilt := 0
			log, buf := bootLog()
			srv := api.NewServer(core.URL, "key")
			if err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
				Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, Log: log,
				buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
					telBuilt++
					return nil, errors.New("telemetry must not be built when graph is unconfigured")
				},
			}); err != nil {
				core.Close()
				t.Fatalf("%s: err = %v", tc.name, err)
			}
			if len(b.closers()) != 0 || b.waveTelemetry != nil || telBuilt != 0 {
				core.Close()
				t.Fatalf("%s: closers=%v waveTelemetry=%v telBuilt=%d, want zero closers and zero telemetry",
					tc.name, closerNames(b), b.waveTelemetry != nil, telBuilt)
			}
			h := srv.Handler(api.DefaultV0Sunset)
			for _, reqTC := range []struct{ path, body string }{
				{relCatalogPath, `{}`},
				{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, relBootReq(reqTC.path, reqTC.body, "Bearer key"))
				if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
					core.Close()
					t.Fatalf("%s %s: status=%d retry=%q body=%q, want local unconfigured 503 without Retry-After",
						tc.name, reqTC.path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
				}
			}
			core.Close()
			if !strings.Contains(buf.String(), graphread.EnvURI) {
				t.Errorf("%s: logs=%s, want missing %s", tc.name, buf.String(), graphread.EnvURI)
			}
		}
	})

	t.Run("invalid query profile, invalid graph URI, open error, and telemetry error refuse boot", func(t *testing.T) {
		t.Parallel()
		for _, lane := range []api.WaveComputeLane{api.WaveLaneRelationshipsCatalog, api.WaveLaneRelationshipsEdges} {
			env := bootEnv(map[string]string{
				api.WaveComputeEnvVar(lane): "1",
				g2PureQueryProfileEnv:       "local_lightweight",
			})
			srv := api.NewServer("http://core.invalid", "key")
			err := applyWaveComputeLanes(srv, relBootWirers(), waveLaneBootDeps{
				Boot: &boot{}, Server: srv, Getenv: env, APIKey: "key",
			})
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
				t.Fatalf("%s invalid profile err = %v, want %s refusal", lane, err, g2PureQueryProfileEnv)
			}
		}

		badGraphEnv := bootEnv(map[string]string{
			api.RelationshipsCatalogComputeEnvVar: "1",
			graphread.EnvURI:                      "http://bad-scheme:7687",
			graphBackendEnvVar:                    "neo4j",
		})
		b1 := &boot{}
		srv1 := api.NewServer("http://core.invalid", "key")
		if err := applyWaveComputeLanes(srv1, relBootWirers(), waveLaneBootDeps{
			Boot: b1, Server: srv1, Getenv: badGraphEnv, APIKey: "key", Graph: newGraphReadRuntime(b1, badGraphEnv),
		}); err == nil || !strings.Contains(err.Error(), api.RelationshipsCatalogComputeEnvVar) {
			t.Fatalf("bad graph URI err = %v, want refusal naming %s", err, api.RelationshipsCatalogComputeEnvVar)
		}

		b2 := &boot{}
		openEnv := bootEnv(relAllOnEnv(nil))
		openRT := newGraphReadRuntime(b2, openEnv)
		openRT.openSource = func(graphread.Config) (*graphread.Source, error) {
			return nil, errors.New("driver open boom")
		}
		srv2 := api.NewServer("http://core.invalid", "key")
		if err := applyWaveComputeLanes(srv2, relBootWirers(), waveLaneBootDeps{
			Boot: b2, Server: srv2, Getenv: openEnv, APIKey: "key", Graph: openRT,
		}); err == nil || !strings.Contains(err.Error(), "driver open boom") {
			t.Fatalf("graph open err = %v, want driver open error", err)
		}

		b3 := &boot{}
		t.Cleanup(func() { closePools(b3.closers(), poolCloseTimeout, nil) })
		telRT, _ := relBootGraphRuntime(b3, openEnv, &relBootGraphFake{})
		srv3 := api.NewServer("http://core.invalid", "key")
		errTel := errors.New("otel boom")
		if err := applyWaveComputeLanes(srv3, relBootWirers(), waveLaneBootDeps{
			Boot: b3, Server: srv3, Getenv: openEnv, APIKey: "key", Graph: telRT,
			buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) { return nil, errTel },
		}); !errors.Is(err, errTel) {
			t.Fatalf("telemetry err = %v, want %v", err, errTel)
		}
	})
}

func TestRelationshipsBootOnSharesGraphMuxZeroFulltextAndDirectV1(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()

	get := bootEnv(relAllOnEnv(nil))
	b := &boot{}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
	fake := &relBootGraphFake{}
	graph, opens := relBootGraphRuntime(b, get, fake)
	log, buf := bootLog()
	srv := api.NewServer(core.URL, "key")
	deps := waveLaneBootDeps{Boot: b, Server: srv, Getenv: get, APIKey: "key", Graph: graph, Log: log}
	if err := applyWaveComputeLanes(srv, relBootWirers(), deps); err != nil {
		t.Fatalf("applyWaveComputeLanes ON = %v", err)
	}
	if *opens != 1 || graph.source == nil {
		t.Fatalf("graph opens = %d, want 1 shared open", *opens)
	}
	if len(b.wavePrimaryPools) != 0 {
		t.Fatalf("wavePrimaryPools = %v, want empty (0 PG)", b.wavePrimaryPools)
	}
	if names := closerNames(b); len(names) != 2 || names[0] != otelProvidersCloser || names[1] != graphReadPoolCloser {
		t.Fatalf("closers = %v, want [%s %s]", names, otelProvidersCloser, graphReadPoolCloser)
	}
	if !strings.Contains(buf.String(), `"msg":"wave compute lane wired"`) {
		t.Errorf("logs = %s, want wired info log", buf.String())
	}

	// Prove GraphDriven=false: zero background SHOW INDEXES / fulltext readiness queries.
	time.Sleep(25 * time.Millisecond)
	if stmts := fake.snapshot(); len(stmts) != 0 {
		t.Fatalf("background watcher fired %d queries at boot (want 0 for GraphDriven=false): %v", len(stmts), stmts)
	}

	h := srv.Handler(api.DefaultV0Sunset)
	spanRec := &storespans.RecordingStoreSpans{}
	catReq := relBootReq(relCatalogPath, `{}`, "Bearer key")
	catReq = catReq.WithContext(storespans.WithStoreSpanRecorder(catReq.Context(), spanRec))
	catRec := httptest.NewRecorder()
	h.ServeHTTP(catRec, catReq)
	if catRec.Code != http.StatusOK || !strings.Contains(catRec.Body.String(), `"verb_count":21`) {
		t.Fatalf("catalog ON = %d %q, want 200 with verb_count=21", catRec.Code, catRec.Body.String())
	}
	spans := spanRec.Snapshot()
	if len(spans) < 23 {
		t.Fatalf("catalog Neo4j spans = %d, want >= 23", len(spans))
	}
	for _, sp := range spans {
		if sp.System != storespans.StoreSystemNeo4j || sp.Operation != storespans.StoreOpRead || sp.Name != "relationships graph read" {
			t.Errorf("catalog span = %+v, want neo4j read %q", sp, "relationships graph read")
		}
	}

	edgesSpanRec := &storespans.RecordingStoreSpans{}
	edgesReq := relBootReq(relEdgesPath, `{"verb":"DEPENDS_ON","source_tool":"terraform","limit":5}`, "Bearer key")
	edgesReq = edgesReq.WithContext(storespans.WithStoreSpanRecorder(edgesReq.Context(), edgesSpanRec))
	edgesRec := httptest.NewRecorder()
	h.ServeHTTP(edgesRec, edgesReq)
	if edgesRec.Code != http.StatusOK || !strings.Contains(edgesRec.Body.String(), `"orders-api"`) {
		t.Fatalf("edges ON = %d %q, want 200", edgesRec.Code, edgesRec.Body.String())
	}
	if es := edgesSpanRec.Snapshot(); len(es) != 1 || es[0].Name != "relationships graph read" {
		t.Fatalf("edges spans = %+v, want 1 span named %q", es, "relationships graph read")
	}

	for _, tc := range []struct {
		path, body string
		wantCode   int
		wantSub    string
	}{
		{relCatalogV1Path, `{}`, http.StatusOK, `"verb_count":21`},
		{relCatalogPath + "/", `{}`, http.StatusNotFound, ""},
		{relEdgesPath, `{"verb":"DEPENDS_ON","source_tool":"terraform","limit":5}`, http.StatusOK, `"orders-api"`},
		{relEdgesV1Path, `{"verb":"DEPENDS_ON"}`, http.StatusOK, `"orders-api"`},
		{relEdgesPath + "/", `{"verb":"DEPENDS_ON"}`, http.StatusNotFound, ""},
		{relEdgesPath, `{"verb":"UNKNOWN"}`, http.StatusBadRequest, "unknown relationship verb"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, relBootReq(tc.path, tc.body, "Bearer key"))
		if rec.Code != tc.wantCode || (tc.wantSub != "" && !strings.Contains(rec.Body.String(), tc.wantSub)) {
			t.Fatalf("%s = %d %q, want %d containing %q", tc.path, rec.Code, rec.Body.String(), tc.wantCode, tc.wantSub)
		}
	}

	for _, stmt := range fake.snapshot() {
		if strings.Contains(strings.ToUpper(stmt), "SHOW INDEXES") {
			t.Fatalf("unexpected SHOW INDEXES query (GraphDriven must be false): %s", stmt)
		}
	}

	// Direct lane handler invocation rewrites /api/v1/ (including RawPath) cleanly and shares cached mux.
	hCat, missing, err := wireRelationshipsCatalogCompute(deps)
	if err != nil || len(missing) != 0 || hCat == nil {
		t.Fatalf("direct wireRelationshipsCatalogCompute = (%v, %v, %v)", hCat, missing, err)
	}
	hEdges, missing, err := wireRelationshipsEdgesCompute(deps)
	if err != nil || len(missing) != 0 || hEdges == nil {
		t.Fatalf("direct wireRelationshipsEdgesCompute = (%v, %v, %v)", hEdges, missing, err)
	}
	if hCat != hEdges || cachedRelationshipsHandler(b) != hCat {
		t.Fatalf("handler identity mismatch: hCat=%p hEdges=%p cached=%p", hCat, hEdges, cachedRelationshipsHandler(b))
	}
	if cachedRelationshipsHandler(nil) != nil {
		t.Fatalf("cachedRelationshipsHandler(nil) != nil")
	}
	cacheRelationshipsHandler(nil, hCat)
	cacheRelationshipsHandler(b, nil)
	if cachedRelationshipsHandler(b) != hCat {
		t.Fatalf("nil cache guard clobbered cached handler")
	}
	v1Req := relBootReq(relCatalogV1Path, `{}`, "Bearer key")
	v1Req.URL.RawPath = relCatalogV1Path
	v1Rec := httptest.NewRecorder()
	hCat.ServeHTTP(v1Rec, v1Req)
	if v1Rec.Code != http.StatusOK || !strings.Contains(v1Rec.Body.String(), `"verb_count":21`) {
		t.Fatalf("direct v1 rewrite = %d %q, want 200", v1Rec.Code, v1Rec.Body.String())
	}

	// Verify parent-first caller-deadline policy + relationshipsBudgetWriter: expired deadline
	// returns 503 backend_unavailable + Retry-After: 1 (removing either breaks this).
	b2 := &boot{}
	t.Cleanup(func() { closePools(b2.closers(), poolCloseTimeout, nil) })
	g2, _ := relBootGraphRuntime(b2, get, &relBootGraphFake{runErr: context.DeadlineExceeded})
	srv2 := api.NewServer(core.URL, "key")
	if err := applyWaveComputeLanes(srv2, relBootWirers(), waveLaneBootDeps{
		Boot: b2, Server: srv2, Getenv: get, APIKey: "key", Graph: g2,
	}); err != nil {
		t.Fatalf("deadline setup err = %v", err)
	}
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	dlRec := httptest.NewRecorder()
	srv2.Handler(api.DefaultV0Sunset).ServeHTTP(dlRec, relBootReq(relCatalogPath, `{}`, "Bearer key").WithContext(expiredCtx))
	if dlRec.Code != http.StatusServiceUnavailable || dlRec.Header().Get("Retry-After") != "1" || !strings.Contains(dlRec.Body.String(), "backend_unavailable") {
		t.Fatalf("expired deadline = %d retry=%q %q, want 503 Retry-After=1 backend_unavailable", dlRec.Code, dlRec.Header().Get("Retry-After"), dlRec.Body.String())
	}
}

func TestRelationshipsBinaryBuildOutcome(t *testing.T) {
	t.Run("flag ON without graph URI builds and fails closed 503 locally", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		for _, lane := range api.WaveComputeLanes() {
			t.Setenv(api.WaveComputeEnvVar(lane), "")
		}
		t.Setenv(api.RelationshipsCatalogComputeEnvVar, "1")
		t.Setenv(api.RelationshipsEdgesComputeEnvVar, "1")
		t.Setenv(graphread.EnvURI, "")
		t.Setenv(g2PureQueryProfileEnv, "")
		h, err := testHandler(t, newServer(core.URL, "key", nil))
		if err != nil {
			t.Fatalf("build() = %v", err)
		}
		for _, tc := range []struct{ path, body string }{
			{relCatalogPath, `{}`},
			{relEdgesPath, `{"verb":"DEPENDS_ON"}`},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, relBootReq(tc.path, tc.body, "Bearer key"))
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
				t.Fatalf("build() ON %s = %d %q, want local 503", tc.path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("nil Getenv falls back to os.Getenv for profile refusal", func(t *testing.T) {
		t.Setenv(g2PureQueryProfileEnv, "local_lightweight")
		_, _, err := wireRelationshipsEdgesCompute(waveLaneBootDeps{APIKey: "key"})
		if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) {
			t.Fatalf("nil Getenv profile refusal = %v, want %s", err, g2PureQueryProfileEnv)
		}
	})
}
