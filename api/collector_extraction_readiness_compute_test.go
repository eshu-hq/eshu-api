// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func readinessRefMux(t *testing.T) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func TestCollectorExtractionReadinessFlagParsing(t *testing.T) {
	t.Parallel()

	if CollectorExtractionReadinessComputeEnabled(nil) {
		t.Fatal("nil getenv should return false")
	}
	for _, v := range []string{"1", "true", "TRUE", "True", "  1 ", "  tRuE\t"} {
		if !CollectorExtractionReadinessComputeEnabled(func(string) string { return v }) {
			t.Fatalf("CollectorExtractionReadinessComputeEnabled(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "0", "false", "FALSE", "yes", "on", "2", "disabled"} {
		if CollectorExtractionReadinessComputeEnabled(func(string) string { return v }) {
			t.Fatalf("CollectorExtractionReadinessComputeEnabled(%q) = true, want false", v)
		}
	}
}

func TestZeroCore_CollectorExtractionReadinessLocal(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/collector-extraction-readiness", Handler: "Server.serveCollectorExtractionReadinessListLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/collector-extraction-readiness/{family}", Handler: "Server.serveCollectorExtractionReadinessFamilyLocal", Credential: "shared-key"},
	})
}

func TestCollectorExtractionReadinessFlagOffByteIdenticalAndNeverCallsLibrary(t *testing.T) {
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
		WithCollectorExtractionReadinessCompute(false).
		WithCollectorExtractionReadinessLibrary(lib).
		Handler("")

	for _, path := range []string{
		g2CollectorExtractionReadinessPath + "?limit=3",
		g2CollectorExtractionReadinessPath + "/git",
	} {
		recBare := httptest.NewRecorder()
		bare.ServeHTTP(recBare, g2AuthedReq(http.MethodGet, path, ""))

		recOff := httptest.NewRecorder()
		withOff.ServeHTTP(recOff, g2AuthedReq(http.MethodGet, path, ""))

		if recOff.Code != recBare.Code || recOff.Body.String() != recBare.Body.String() {
			t.Fatalf("%s flag-off diverged:\ngot:  %d %s\nwant: %d %s",
				path, recOff.Code, recOff.Body.String(), recBare.Code, recBare.Body.String())
		}
	}
	if libHits.Load() != 0 {
		t.Fatalf("libHits = %d when flag is OFF, want 0", libHits.Load())
	}
}

func TestCollectorExtractionReadinessAuthMatrix(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	mux := readinessRefMux(t)

	var libHits atomic.Int32
	wrappedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libHits.Add(1)
		mux.ServeHTTP(w, r)
	})

	tel := NewTelemetry(nil)
	h := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(wrappedLib).
		Handler("")

	routes := []string{
		g2CollectorExtractionReadinessPath,
		g2CollectorExtractionReadinessPath + "/git",
	}

	// 1. Shared-key requests execute locally with zero core calls.
	for _, p := range routes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2AuthedReq(http.MethodGet, p, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("shared-key %s status = %d, body = %s", p, rec.Code, rec.Body.String())
		}
	}
	if core.calls.Load() != 0 || libHits.Load() != 2 {
		t.Fatalf("shared-key coreCalls=%d libHits=%d, want 0 and 2", core.calls.Load(), libHits.Load())
	}
	if got := tel.snapshot().authorizer["other"]["allow"]; got != 2 {
		t.Fatalf("authorizer[other][allow] = %d, want 2", got)
	}

	// 2. Foreign credentials relay via g2ReadGate without touching the library.
	foreignCases := []struct {
		name, header, value string
	}{
		{"scoped bearer", "Authorization", "Bearer scoped_tok_abc"},
		{"OIDC JWT", "Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ1In0.sig"},
		{"eshu_session cookie", "Cookie", "eshu_session=sess-123"},
		{"__Host-eshu_session cookie", "Cookie", "__Host-eshu_session=host-sess-123"},
	}
	wantCore := int64(0)
	for _, tc := range foreignCases {
		for _, p := range routes {
			req := g2UnauthedReq(http.MethodGet, p, "")
			req.Header.Set(tc.header, tc.value)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantCore++
			if rec.Code != http.StatusTeapot {
				t.Fatalf("foreign %s %s status = %d, want 418", tc.name, p, rec.Code)
			}
		}
	}
	if core.calls.Load() != wantCore || libHits.Load() != 2 {
		t.Fatalf("after foreign relay: coreCalls=%d (want %d), libHits=%d (want 2)", core.calls.Load(), wantCore, libHits.Load())
	}

	// 3. Keyless, non-Bearer, junk cookie, and empty apiKey fail closed at 401.
	rejected := []struct {
		name, header, value string
	}{
		{"keyless", "", ""},
		{"basic auth", "Authorization", "Basic dXNlcjpwYXNz"},
		{"junk cookie", "Cookie", "other_cookie=ignored"},
	}
	for _, tc := range rejected {
		for _, p := range routes {
			req := g2UnauthedReq(http.MethodGet, p, "")
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("rejected %s %s status = %d, want 401", tc.name, p, rec.Code)
			}
		}
	}
	if core.calls.Load() != wantCore || libHits.Load() != 2 {
		t.Fatalf("after 401s: coreCalls=%d (want %d), libHits=%d (want 2)", core.calls.Load(), wantCore, libHits.Load())
	}

	// Empty apiKey fails closed at 401 with zero core and zero library calls.
	emptyKeyH := NewServer(core.srv.URL, "").
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(wrappedLib).
		Handler("")
	for _, p := range routes {
		rec := httptest.NewRecorder()
		emptyKeyH.ServeHTTP(rec, g2AuthedReq(http.MethodGet, p, ""))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("empty apiKey %s status = %d, want 401", p, rec.Code)
		}
	}
	if core.calls.Load() != wantCore || libHits.Load() != 2 {
		t.Fatalf("after empty apiKey: coreCalls=%d (want %d), libHits=%d (want 2)", core.calls.Load(), wantCore, libHits.Load())
	}
}

func TestCollectorExtractionReadinessFailClosed503And403(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("library must not be called when fail-closed precondition fails")
	})

	routes := []string{
		g2CollectorExtractionReadinessPath,
		g2CollectorExtractionReadinessPath + "/git",
	}

	// s.core == nil -> permanent local 503 without Retry-After.
	nilCoreH := NewServer("", skeletonTestKey).
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(lib).
		Handler("")
	for _, p := range routes {
		rec := httptest.NewRecorder()
		nilCoreH.ServeHTTP(rec, g2AuthedReq(http.MethodGet, p, ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("core=nil %s status=%d Retry-After=%q, want 503 empty Retry-After", p, rec.Code, rec.Header().Get("Retry-After"))
		}
	}

	// library == nil -> permanent local 503 with outcomeLocal503 and no Retry-After.
	core := newCountingCore(t)
	tel := NewTelemetry(nil)
	nilLibH := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithCollectorExtractionReadinessCompute(true).
		Handler("")
	for _, p := range routes {
		rec := httptest.NewRecorder()
		nilLibH.ServeHTTP(rec, g2AuthedReq(http.MethodGet, p, ""))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("lib=nil %s status=%d Retry-After=%q, want 503 empty Retry-After", p, rec.Code, rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), `"backend_unavailable"`) {
			t.Fatalf("lib=nil %s body = %s, want backend_unavailable", p, rec.Body.String())
		}
	}
	metricsText := tel.render()
	if !strings.Contains(metricsText, `eshu_api_dispatch_total{family="other",via="native",outcome="local_503"} 2`) {
		t.Fatalf("metrics missing 2 local_503 dispatches:\n%s", metricsText)
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}

	// allScopes == false -> 403 with g2FamilyDenyMessage.
	denyTel := NewTelemetry(nil)
	denySrv := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(denyTel).
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(lib)
	for _, tc := range []struct {
		route string
		path  string
	}{
		{g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessPath},
		{g2CollectorExtractionReadinessFamPath, g2CollectorExtractionReadinessPath + "/git"},
	} {
		rec := httptest.NewRecorder()
		denySrv.serveCollectorExtractionReadinessLocalAs(rec, g2AuthedReq(http.MethodGet, tc.path, ""), false, tc.route)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("allScopes=false %s status = %d, want 403", tc.route, rec.Code)
		}
		var errBody map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["message"] != g2FamilyDenyMessage {
			t.Fatalf("403 body = %s, want g2FamilyDenyMessage", rec.Body.String())
		}
	}
	denyMetrics := denyTel.render()
	if !strings.Contains(denyMetrics, `eshu_api_authorizer_total{family="other",decision="deny"} 2`) ||
		!strings.Contains(denyMetrics, `eshu_api_dispatch_total{family="other",via="native",outcome="denied"} 2`) {
		t.Fatalf("deny metrics missing expected rows:\n%s", denyMetrics)
	}
}

func TestCollectorExtractionReadinessPathAndMethodConfinement(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	var seen []string
	lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.EscapedPath())
		if r.URL.Path == g2CollectorExtractionReadinessPath+"/" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	srv := NewServer(core.srv.URL, skeletonTestKey).
		WithCollectorExtractionReadinessCompute(true).
		WithCollectorExtractionReadinessLibrary(lib)
	h := srv.Handler("")

	// Multi-segment and trailing-slash probes on #207 reject locally with 404 (0 library, 0 core).
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, p := range []string{
			g2CollectorExtractionReadinessPath + "/git/extra",
			g2CollectorExtractionReadinessPath + "/git/a/b",
			g2CollectorExtractionReadinessPath + "/git/",
			"/api/v1/collector-extraction-readiness/git/extra",
			"/api/v1/collector-extraction-readiness/git/",
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, g2AuthedReq(method, p, ""))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s status = %d, want 404", method, p, rec.Code)
			}
		}
	}
	if len(seen) != 0 || core.calls.Load() != 0 {
		t.Fatalf("multi-segment/trailing-slash hit library (%v) or core (%d)", seen, core.calls.Load())
	}

	// Direct calls with wrong methods, mismatched paths, or unknown route -> 404 with 0 library hits.
	for _, tc := range []struct {
		method, path, route string
	}{
		{http.MethodPost, g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessPath},
		{http.MethodDelete, g2CollectorExtractionReadinessPath + "/git", g2CollectorExtractionReadinessFamPath},
		{http.MethodGet, g2CollectorExtractionReadinessPath + "/git", g2CollectorExtractionReadinessPath},
		{http.MethodGet, g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessFamPath},
		{http.MethodGet, g2CollectorExtractionReadinessPath + "/", g2CollectorExtractionReadinessFamPath},
		{http.MethodGet, g2CollectorExtractionReadinessPath, "/api/v0/unknown-route"},
	} {
		rec := httptest.NewRecorder()
		srv.serveCollectorExtractionReadinessLocal(rec, g2AuthedReq(tc.method, tc.path, ""), tc.route)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("direct %s %s (route=%s) status = %d, want 404", tc.method, tc.path, tc.route, rec.Code)
		}
	}
	if len(seen) != 0 {
		t.Fatalf("direct rejected calls hit library: %v", seen)
	}

	// Wired HTTP mux: non-GET/HEAD methods fall through to generic /api/ relay (0 library hits).
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodOptions} {
		for _, p := range []string{g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessPath + "/git"} {
			before := core.calls.Load()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, g2AuthedReq(method, p, ""))
			if core.calls.Load() != before+1 || len(seen) != 0 {
				t.Fatalf("wired %s %s coreDelta=%d seen=%v, want 1 and []", method, p, core.calls.Load()-before, seen)
			}
		}
	}

	// Local 404 and nil-library 503 record localLatency > 0.
	nilLibSrv := NewServer(core.srv.URL, skeletonTestKey).WithCollectorExtractionReadinessCompute(true)
	rec404 := &dispatchRecord{via: viaNative}
	req404 := g2AuthedReq(http.MethodGet, g2CollectorExtractionReadinessPath+"/git/extra", "")
	req404 = req404.WithContext(context.WithValue(req404.Context(), dispatchRecordKey{}, rec404))
	w404 := httptest.NewRecorder()
	nilLibSrv.serveCollectorExtractionReadinessFamilyLocal(w404, req404)
	if w404.Code != http.StatusNotFound || rec404.outcome != outcomeLocalOK || rec404.localLatency <= 0 {
		t.Fatalf("local 404 code=%d outcome=%q localLatency=%v", w404.Code, rec404.outcome, rec404.localLatency)
	}

	rec503 := &dispatchRecord{via: viaNative}
	req503 := g2AuthedReq(http.MethodGet, g2CollectorExtractionReadinessPath, "")
	req503 = req503.WithContext(context.WithValue(req503.Context(), dispatchRecordKey{}, rec503))
	w503 := httptest.NewRecorder()
	nilLibSrv.serveCollectorExtractionReadinessListLocal(w503, req503)
	if w503.Code != http.StatusServiceUnavailable || rec503.outcome != outcomeLocal503 || rec503.localLatency <= 0 {
		t.Fatalf("nil-lib 503 code=%d outcome=%q localLatency=%v", w503.Code, rec503.outcome, rec503.localLatency)
	}
}

func TestCollectorExtractionReadinessTimeoutAndPanicContainment(t *testing.T) {
	t.Parallel()

	t.Run("timeout writes retryable 503 with closed span route", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, reqPath, wantRoute string
		}{
			{"list", g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessPath},
			{"family", g2CollectorExtractionReadinessPath + "/secret-family-canary", g2CollectorExtractionReadinessFamPath},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				lib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
				})
				f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
					s.WithCollectorExtractionReadinessCompute(true).
						WithCollectorExtractionReadinessLibrary(lib).
						withG2LibraryBudget(15 * time.Millisecond)
				})
				rec := httptest.NewRecorder()
				f.srv.Handler("").ServeHTTP(rec, g2AuthedReq(http.MethodGet, tc.reqPath, ""))
				if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
					t.Fatalf("timeout status=%d Retry-After=%q, want 503/1", rec.Code, rec.Header().Get("Retry-After"))
				}
				ended := spans.Ended()
				if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
					t.Fatalf("timeout spans = %v, want 1 Unset span", ended)
				}
				assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, tc.wantRoute)
				if f.core.calls.Load() != 0 {
					t.Fatalf("core calls = %d, want 0", f.core.calls.Load())
				}
			})
		}
	})

	t.Run("pre-write panic uses closed route and never leaks raw family", func(t *testing.T) {
		t.Parallel()
		const panicSecret = "secret-readiness-panic-canary"
		const rawFamilyCanary = "canary-raw-family-77f1"
		for _, tc := range []struct {
			name, reqPath, wantRoute string
		}{
			{"list", g2CollectorExtractionReadinessPath, g2CollectorExtractionReadinessPath},
			{"family", g2CollectorExtractionReadinessPath + "/" + rawFamilyCanary, g2CollectorExtractionReadinessFamPath},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					panic(errors.New(panicSecret))
				})
				f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
					s.WithCollectorExtractionReadinessCompute(true).
						WithCollectorExtractionReadinessLibrary(lib)
				})
				rec := httptest.NewRecorder()
				f.srv.Handler("").ServeHTTP(rec, g2AuthedReq(http.MethodGet, tc.reqPath, ""))
				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), panicSecret) {
					t.Fatalf("500 body leaked panic secret: %s", rec.Body.String())
				}
				assertLibraryPanicTelemetry(t, f, spans, tc.wantRoute, "*errors.errorString", panicSecret)
				if strings.Contains(f.tel.render(), rawFamilyCanary) || strings.Contains(f.logs.String(), rawFamilyCanary) {
					t.Fatalf("raw family leaked into metrics or logs")
				}
				assertSpanNoSecretOrExceptionEvents(t, spans.Ended(), rawFamilyCanary)
			})
		}
	})

	t.Run("ErrAbortHandler passthrough silent", func(t *testing.T) {
		t.Parallel()
		lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		})
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		core := newCountingCore(t)
		spans := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans), sdktrace.WithoutPanicRecording())
		t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

		h := NewServer(core.srv.URL, skeletonTestKey).
			WithTelemetry(tel).
			WithCollectorExtractionReadinessCompute(true).
			WithCollectorExtractionReadinessLibrary(lib).
			WithLibraryTracerProvider(tp).
			Handler("")

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			h.ServeHTTP(httptest.NewRecorder(), g2AuthedReq(http.MethodGet, g2CollectorExtractionReadinessPath+"/git", ""))
		}()
		if recovered != http.ErrAbortHandler {
			t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
		}
		if strings.Contains(tel.render(), "eshu_api_library_panics_total{") || strings.Contains(logs.String(), `"level":"ERROR"`) {
			t.Fatalf("ErrAbortHandler recorded panic telemetry")
		}
		ended := spans.Ended()
		if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
			t.Fatalf("ended spans = %v, want 1 Unset span", ended)
		}
		assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, g2CollectorExtractionReadinessFamPath)
	})
}
