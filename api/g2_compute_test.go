// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

func TestG2ComputeFlagParsing(t *testing.T) {
	t.Parallel()

	if SurfaceInventoryComputeEnabled(nil) || VisualizationsComputeEnabled(nil) {
		t.Fatal("nil getenv should return false for both flags")
	}
	truthy := []string{"1", "true", "TRUE", "True", "  1 ", "  tRuE\t"}
	falsy := []string{"", "0", "false", "FALSE", "yes", "on", "2", "disabled"}

	for _, v := range truthy {
		getenv := func(string) string { return v }
		if !SurfaceInventoryComputeEnabled(getenv) {
			t.Fatalf("SurfaceInventoryComputeEnabled(%q) = false, want true", v)
		}
		if !VisualizationsComputeEnabled(getenv) {
			t.Fatalf("VisualizationsComputeEnabled(%q) = false, want true", v)
		}
	}
	for _, v := range falsy {
		getenv := func(string) string { return v }
		if SurfaceInventoryComputeEnabled(getenv) {
			t.Fatalf("SurfaceInventoryComputeEnabled(%q) = true, want false", v)
		}
		if VisualizationsComputeEnabled(getenv) {
			t.Fatalf("VisualizationsComputeEnabled(%q) = true, want false", v)
		}
	}
}

func TestZeroCore_G2PureLocalHandlers(t *testing.T) {
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/surface-inventory", Handler: "Server.serveSurfaceInventoryLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/visualizations/derive", Handler: "Server.serveVisualizationsDeriveLocal", Credential: "shared-key"},
	})
}

func TestG2PureFlagsOffByteIdenticalAndNeverCallLibrary(t *testing.T) {
	t.Parallel()

	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"core_echo":"` + r.URL.Path + `"}`))
	}))
	t.Cleanup(core.Close)

	var libHits atomic.Int32
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	})

	bare := NewServer(core.URL, skeletonTestKey).Handler("")
	withOff := NewServer(core.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(false).
		WithSurfaceInventoryLibrary(lib).
		WithVisualizationsCompute(false).
		WithVisualizationsLibrary(lib).
		Handler("")

	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, g2SurfaceInventoryPath + "?limit=5", ""},
		{http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`},
	} {
		recBare := httptest.NewRecorder()
		bare.ServeHTTP(recBare, g2AuthedReq(tc.method, tc.path, tc.body))

		recOff := httptest.NewRecorder()
		withOff.ServeHTTP(recOff, g2AuthedReq(tc.method, tc.path, tc.body))

		if recOff.Code != recBare.Code || recOff.Body.String() != recBare.Body.String() {
			t.Fatalf("%s %s flag-off diverged:\ngot:  %d %s\nwant: %d %s",
				tc.method, tc.path, recOff.Code, recOff.Body.String(), recBare.Code, recBare.Body.String())
		}
	}
	if libHits.Load() != 0 {
		t.Fatalf("libHits = %d when flags are OFF, want 0", libHits.Load())
	}
}

func TestG2PureFlagsOnSharedKeyZeroCoreAndForeignRelay(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}

	var libHits atomic.Int32
	wrappedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libHits.Add(1)
		mux.ServeHTTP(w, r)
	})

	tel := NewTelemetry(nil)
	srv := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(wrappedLib).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(wrappedLib)
	h := srv.Handler("")

	// 1. Shared-key requests execute locally with zero core calls.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, ""))
	if rec1.Code != http.StatusOK {
		t.Fatalf("surface shared-key status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`))
	if rec2.Code != http.StatusOK {
		t.Fatalf("viz shared-key status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	if core.calls.Load() != 0 || libHits.Load() != 2 {
		t.Fatalf("shared-key coreCalls=%d libHits=%d, want 0 and 2", core.calls.Load(), libHits.Load())
	}
	if got := tel.snapshot().authorizer["other"]["allow"]; got != 2 {
		t.Fatalf("authorizer[other][allow] = %d, want 2", got)
	}
	if !strings.Contains(tel.render(), `eshu_api_authorizer_total{family="other",decision="allow"} 2`) {
		t.Fatalf("metrics missing allow authorizer count:\n%s", tel.render())
	}

	// 2. Foreign credentials keep relaying via g2ReadGate without touching the library.
	foreignCases := []struct {
		name   string
		header string
		value  string
	}{
		{"scoped bearer", "Authorization", "Bearer scoped_tok_abc"},
		{"OIDC JWT", "Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1In0.sig"},
		{"eshu_session cookie", "Cookie", "eshu_session=sess-123"},
		{"__Host-eshu_session cookie", "Cookie", "__Host-eshu_session=host-sess-123"},
	}
	wantCore := int64(0)
	for _, tc := range foreignCases {
		for _, path := range []struct {
			method string
			url    string
			body   string
		}{
			{http.MethodGet, g2SurfaceInventoryPath, ""},
			{http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`},
		} {
			req := g2UnauthedReq(path.method, path.url, path.body)
			req.Header.Set(tc.header, tc.value)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantCore++
			if rec.Code != http.StatusTeapot {
				t.Fatalf("%s %s (%s) status = %d, want 418 from relay core", path.method, path.url, tc.name, rec.Code)
			}
		}
	}
	if core.calls.Load() != wantCore || libHits.Load() != 2 {
		t.Fatalf("after foreign relay: coreCalls=%d (want %d), libHits=%d (want 2)", core.calls.Load(), wantCore, libHits.Load())
	}

	// 3. Keyless, non-Bearer, and junk cookie fail closed locally at 401 with zero core/library hits.
	rejected := []struct {
		name   string
		header string
		value  string
	}{
		{"keyless", "", ""},
		{"basic auth", "Authorization", "Basic dXNlcjpwYXNz"},
		{"junk cookie", "Cookie", "other_cookie=ignored"},
	}
	for _, tc := range rejected {
		for _, methodPath := range [][3]string{
			{http.MethodGet, g2SurfaceInventoryPath, ""},
			{http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`},
		} {
			req := g2UnauthedReq(methodPath[0], methodPath[1], methodPath[2])
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s (%s) status = %d, want 401", methodPath[0], methodPath[1], tc.name, rec.Code)
			}
		}
	}
	if core.calls.Load() != wantCore || libHits.Load() != 2 {
		t.Fatalf("after 401s: coreCalls=%d (want %d), libHits=%d (want 2)", core.calls.Load(), wantCore, libHits.Load())
	}
}

func TestG2PureLocalFailClosed503And403Branches(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("library must not be called when fail-closed precondition fails")
	})

	// s.core == nil -> permanent local 503 without Retry-After.
	nilCoreSrv := NewServer("", skeletonTestKey).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(lib).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(lib)
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, g2SurfaceInventoryPath, ""},
		{http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`},
	} {
		rec := httptest.NewRecorder()
		nilCoreSrv.Handler("").ServeHTTP(rec, g2AuthedReq(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("core=nil %s %s status=%d Retry-After=%q, want 503 empty Retry-After", tc.method, tc.path, rec.Code, rec.Header().Get("Retry-After"))
		}
	}

	// library == nil -> local 503 with outcomeLocal503 and no Retry-After.
	core := newCountingCore(t)
	tel := NewTelemetry(nil)
	nilLibSrv := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithSurfaceInventoryCompute(true).
		WithVisualizationsCompute(true)
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, g2SurfaceInventoryPath, ""},
		{http.MethodPost, g2VisualizationsDerivePath, `{"view":"service_story"}`},
	} {
		rec := httptest.NewRecorder()
		nilLibSrv.Handler("").ServeHTTP(rec, g2AuthedReq(tc.method, tc.path, tc.body))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("lib=nil %s %s status=%d Retry-After=%q, want 503 empty Retry-After", tc.method, tc.path, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	metricsText := tel.render()
	if !strings.Contains(metricsText, `eshu_api_dispatch_total{family="other",via="native",outcome="local_503"} 2`) {
		t.Fatalf("metrics missing 2 local_503 dispatches:\n%s", metricsText)
	}
	if got := tel.snapshot().authorizer["other"]["allow"]; got != 2 {
		t.Fatalf("nil-lib authorizer[other][allow] = %d, want 2", got)
	}
	if !strings.Contains(metricsText, `eshu_api_authorizer_total{family="other",decision="allow"} 2`) {
		t.Fatalf("nil-lib metrics missing allow authorizer count:\n%s", metricsText)
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}

	// Unreachable deny branch (allScopes=false) -> 403.
	denyTel := NewTelemetry(nil)
	denySrv := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(denyTel).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(lib).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(lib)
	for _, fn := range []struct {
		name string
		call func(http.ResponseWriter, *http.Request)
		req  *http.Request
	}{
		{"surface", func(w http.ResponseWriter, r *http.Request) { denySrv.serveSurfaceInventoryLocalAs(w, r, false) }, g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, "")},
		{"viz", func(w http.ResponseWriter, r *http.Request) {
			denySrv.serveVisualizationsDeriveLocalAs(w, r, false)
		}, g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath, `{}`)},
	} {
		rec := httptest.NewRecorder()
		fn.call(rec, fn.req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s allScopes=false status = %d, want 403", fn.name, rec.Code)
		}
		var errBody map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["message"] != g2FamilyDenyMessage {
			t.Fatalf("%s 403 body = %s, want g2FamilyDenyMessage", fn.name, rec.Body.String())
		}
	}
	if got := denyTel.snapshot().authorizer["other"]["deny"]; got != 2 {
		t.Fatalf("deny authorizer[other][deny] = %d, want 2", got)
	}
	denyMetrics := denyTel.render()
	if !strings.Contains(denyMetrics, `eshu_api_authorizer_total{family="other",decision="deny"} 2`) {
		t.Fatalf("deny metrics missing deny authorizer count:\n%s", denyMetrics)
	}
	if !strings.Contains(denyMetrics, `eshu_api_dispatch_total{family="other",via="native",outcome="denied"} 2`) {
		t.Fatalf("deny metrics missing denied dispatch count:\n%s", denyMetrics)
	}
}

func TestG2PurePathAndMethodConfinement(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	var seen []string
	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	srv := NewServer(core.srv.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(lib).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(lib)
	h := srv.Handler("")

	// Subtree probes -> 404 without touching library or core.
	for _, req := range []*http.Request{
		g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath+"/extra", ""),
		g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath+"/extra", `{}`),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("subtree %s status = %d, want 404", req.URL.Path, rec.Code)
		}
	}
	if len(seen) != 0 || core.calls.Load() != 0 {
		t.Fatalf("subtree hit library or core: seen=%v core=%d", seen, core.calls.Load())
	}

	// Wrong methods directly into local handlers -> 404 without hitting library.
	for _, fn := range []struct {
		call func(http.ResponseWriter, *http.Request)
		req  *http.Request
	}{
		{srv.serveSurfaceInventoryLocal, g2AuthedReq(http.MethodPost, g2SurfaceInventoryPath, `{}`)},
		{srv.serveVisualizationsDeriveLocal, g2AuthedReq(http.MethodGet, g2VisualizationsDerivePath, "")},
	} {
		rec := httptest.NewRecorder()
		fn.call(rec, fn.req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("wrong method %s %s status = %d, want 404", fn.req.Method, fn.req.URL.Path, rec.Code)
		}
	}
	if len(seen) != 0 {
		t.Fatalf("wrong method hit library: %v", seen)
	}

	// Wired HTTP mux: HEAD on surface-inventory matches Go's GET pattern and
	// is rejected 404 locally with zero library and zero core hits.
	recHead := httptest.NewRecorder()
	h.ServeHTTP(recHead, g2AuthedReq(http.MethodHead, g2SurfaceInventoryPath, ""))
	if recHead.Code != http.StatusNotFound || len(seen) != 0 || core.calls.Load() != 0 {
		t.Fatalf("HEAD surface-inventory code=%d seen=%v core=%d, want 404/[]/0",
			recHead.Code, seen, core.calls.Load())
	}

	// Wired HTTP mux: non-registered methods fall through to the generic /api/
	// relay (contacting core, never invoking the local library).
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, g2SurfaceInventoryPath, `{}`},
		{http.MethodPut, g2SurfaceInventoryPath, `{}`},
		{http.MethodOptions, g2SurfaceInventoryPath, ""},
		{http.MethodGet, g2VisualizationsDerivePath, ""},
		{http.MethodHead, g2VisualizationsDerivePath, ""},
		{http.MethodPut, g2VisualizationsDerivePath, `{}`},
		{http.MethodOptions, g2VisualizationsDerivePath, ""},
	} {
		before := core.calls.Load()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2AuthedReq(tc.method, tc.path, tc.body))
		if core.calls.Load() != before+1 || len(seen) != 0 {
			t.Fatalf("wired %s %s coreDelta=%d seen=%v, want relay hit (1) and 0 library hits",
				tc.method, tc.path, core.calls.Load()-before, seen)
		}
	}

	// Trailing slash "/" passes path guard so library decides (returning 404).
	coreBeforeSlash := core.calls.Load()
	for _, req := range []*http.Request{
		g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath+"/", ""),
		g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath+"/", `{}`),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("trailing slash %s status = %d, want 404", req.URL.Path, rec.Code)
		}
	}
	if len(seen) != 2 || core.calls.Load() != coreBeforeSlash {
		t.Fatalf("trailing slash seen=%v coreDelta=%d, want 2 library hits and 0 new core hits",
			seen, core.calls.Load()-coreBeforeSlash)
	}
}

func TestG2PureLocalOutcomeMeasuresLatencyOn404AndNilLibrary(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	srv := NewServer(core.srv.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(true).
		WithVisualizationsCompute(true)

	// Local 404 (wrong path/method) records localLatency > 0 and outcomeLocalOK.
	rec404 := &dispatchRecord{via: viaNative}
	req404 := g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath+"/extra", "")
	req404 = req404.WithContext(context.WithValue(req404.Context(), dispatchRecordKey{}, rec404))
	w404 := httptest.NewRecorder()
	srv.serveSurfaceInventoryLocal(w404, req404)
	if w404.Code != http.StatusNotFound || rec404.outcome != outcomeLocalOK || rec404.localLatency <= 0 {
		t.Fatalf("local 404 code=%d outcome=%q localLatency=%v, want 404/local_ok/>0",
			w404.Code, rec404.outcome, rec404.localLatency)
	}

	// Nil library 503 records localLatency > 0 and outcomeLocal503.
	rec503 := &dispatchRecord{via: viaNative}
	req503 := g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath, `{}`)
	req503 = req503.WithContext(context.WithValue(req503.Context(), dispatchRecordKey{}, rec503))
	w503 := httptest.NewRecorder()
	srv.serveVisualizationsDeriveLocal(w503, req503)
	if w503.Code != http.StatusServiceUnavailable || rec503.outcome != outcomeLocal503 || rec503.localLatency <= 0 {
		t.Fatalf("nil-lib 503 code=%d outcome=%q localLatency=%v, want 503/local_503/>0",
			w503.Code, rec503.outcome, rec503.localLatency)
	}
}

func TestG2WaveTerminalPreservesPureAndWaveComputeLanes(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	pureLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"lane":"pure","path":"` + r.URL.Path + `"}`))
	})
	manifestLib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"lane":"wave_manifest"}`))
	})
	h := NewServer(core.srv.URL, skeletonTestKey).
		WithSurfaceInventoryCompute(true).WithSurfaceInventoryLibrary(pureLib).
		WithVisualizationsCompute(true).WithVisualizationsLibrary(pureLib).
		WithManifestCompute(true).WithManifestHandler(manifestLib).
		Handler("")

	for _, tc := range []struct {
		method, path, body, wantSub string
		wantStatus                  int
		wantCoreDelta               int64
	}{
		{http.MethodGet, g2SurfaceInventoryPath, "", `"lane":"pure"`, http.StatusOK, 0},
		{http.MethodPost, g2VisualizationsDerivePath, `{}`, `"lane":"pure"`, http.StatusOK, 0},
		{http.MethodGet, g2RepositoryManifestDependenciesPath, "", `"lane":"wave_manifest"`, http.StatusOK, 0},
		{http.MethodGet, g2CollectorExtractionReadinessPath, "", "", http.StatusTeapot, 1},
		{http.MethodGet, g2FactSchemaVersionsPath, "", "", http.StatusTeapot, 1},
	} {
		before := core.calls.Load()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2AuthedReq(tc.method, tc.path, tc.body))
		if rec.Code != tc.wantStatus || core.calls.Load()-before != tc.wantCoreDelta ||
			(tc.wantSub != "" && !strings.Contains(rec.Body.String(), tc.wantSub)) {
			t.Fatalf("%s %s = %d %q coreDelta=%d, want %d %q coreDelta=%d",
				tc.method, tc.path, rec.Code, rec.Body.String(), core.calls.Load()-before,
				tc.wantStatus, tc.wantSub, tc.wantCoreDelta)
		}
	}
}
