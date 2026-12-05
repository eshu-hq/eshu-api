// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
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
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}

	// Unreachable deny branch (allScopes=false) -> 403.
	denySrv := NewServer(core.srv.URL, skeletonTestKey).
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

	// Trailing slash "/" passes path guard so library decides (returning 404).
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
	if len(seen) != 2 || core.calls.Load() != 0 {
		t.Fatalf("trailing slash seen=%v core=%d, want 2 library hits and 0 core hits", seen, core.calls.Load())
	}
}
