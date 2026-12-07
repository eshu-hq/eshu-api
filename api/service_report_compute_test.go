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
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func serviceReportRefMux(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountServiceReportCompose(mux); err != nil {
		t.Fatalf("MountServiceReportCompose: %v", err)
	}
	return mux
}

func TestServiceReportComputeFlagParsing(t *testing.T) {
	t.Parallel()

	if ServiceReportComputeEnabled(nil) {
		t.Fatal("nil getenv should return false")
	}
	for _, v := range []string{"1", "true", "TRUE", "True", "  1 ", "  tRuE\t"} {
		if !ServiceReportComputeEnabled(func(string) string { return v }) {
			t.Fatalf("ServiceReportComputeEnabled(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "0", "false", "FALSE", "yes", "on", "2", "disabled"} {
		if ServiceReportComputeEnabled(func(string) string { return v }) {
			t.Fatalf("ServiceReportComputeEnabled(%q) = true, want false", v)
		}
	}
}

func TestZeroCore_ServiceReportComposeLocal(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/service/report/compose", Handler: "Server.serveServiceReportComposeLocal", Credential: "shared-key"},
	})
}

func TestServiceReport_LeafBLaneFileHygiene(t *testing.T) {
	t.Parallel()

	for _, file := range []string{"leafb_wave.go", "leafb_terminate.go"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		body := string(raw)
		for _, forbidden := range []string{
			"coreserve",
			"database/sql",
			"sql.DB",
			"sync.",
			"json.",
			"slog.",
		} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s contains %q: leafb lane files must remain untouched/store-free", file, forbidden)
			}
		}
	}
}

func TestServiceReportFlagOffByteIdenticalAndNeverCallsLibrary(t *testing.T) {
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

	bare := NewServer(skeletonTestKey).Handler("")
	withOff := NewServer(skeletonTestKey).
		WithServiceReportCompute(false).
		WithServiceReportLibrary(lib).
		Handler("")

	const body = `{"dossier":{"service":"checkout"}}`
	reqBare := g2AuthedReq(http.MethodPost, serviceReportComposePath, body)
	reqBare.Header.Set("X-Correlation-ID", "service-report-off")
	recBare := httptest.NewRecorder()
	bare.ServeHTTP(recBare, reqBare)

	reqOff := g2AuthedReq(http.MethodPost, serviceReportComposePath, body)
	reqOff.Header.Set("X-Correlation-ID", "service-report-off")
	recOff := httptest.NewRecorder()
	withOff.ServeHTTP(recOff, reqOff)

	if recOff.Code != recBare.Code || recOff.Body.String() != recBare.Body.String() {
		t.Fatalf("flag-off diverged:\ngot:  %d %s\nwant: %d %s",
			recOff.Code, recOff.Body.String(), recBare.Code, recBare.Body.String())
	}
	if libHits.Load() != 0 {
		t.Fatalf("libHits = %d when flag is OFF, want 0", libHits.Load())
	}
}

func TestServiceReportFlagOnSharedKeyZeroCoreAndForeignRelay(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	mux := serviceReportRefMux(t)

	var libHits atomic.Int32
	wrappedLib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		libHits.Add(1)
		mux.ServeHTTP(w, r)
	})

	tel := NewTelemetry(nil)
	h := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithServiceReportCompute(true).
		WithServiceReportLibrary(wrappedLib).
		Handler("")

	const body = `{"dossier":{"service":"checkout","summary":"Checkout service"}}`

	// 1. Shared-key request executes locally with zero core calls.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, g2AuthedReq(http.MethodPost, serviceReportComposePath, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("shared-key status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if core.calls.Load() != 0 || libHits.Load() != 1 {
		t.Fatalf("shared-key coreCalls=%d libHits=%d, want 0 and 1", core.calls.Load(), libHits.Load())
	}
	if got := tel.snapshot().authorizer["cli_support"]["allow"]; got != 1 {
		t.Fatalf("authorizer[cli_support][allow] = %d, want 1", got)
	}
	if !strings.Contains(tel.render(), `eshu_api_authorizer_total{family="cli_support",decision="allow"} 1`) {
		t.Fatalf("metrics missing cli_support allow authorizer count:\n%s", tel.render())
	}

	// 2. Foreign credentials keep relaying via leafbWaveGate without touching library.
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
	for _, tc := range foreignCases {
		req := g2UnauthedReq(http.MethodPost, serviceReportComposePath, body)
		req.Header.Set(tc.header, tc.value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("foreign %s status = %d, want fail-closed 401", tc.name, rec.Code)
		}
	}
	if core.calls.Load() != 0 || libHits.Load() != 1 {
		t.Fatalf("after foreign reject: coreCalls=%d (want 0), libHits=%d (want 1)", core.calls.Load(), libHits.Load())
	}

	// 3. Keyless, non-Bearer, junk cookie, and CSRF-only cookie fail closed at 401.
	rejected := []struct {
		name   string
		header string
		value  string
	}{
		{"keyless", "", ""},
		{"basic auth", "Authorization", "Basic dXNlcjpwYXNz"},
		{"junk cookie", "Cookie", "other_cookie=ignored"},
		{"csrf only cookie", "Cookie", "eshu_csrf=tok-123"},
	}
	coreBefore401 := core.calls.Load()
	for _, tc := range rejected {
		req := g2UnauthedReq(http.MethodPost, serviceReportComposePath, body)
		if tc.header != "" {
			req.Header.Set(tc.header, tc.value)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("rejected %s status = %d, want 401", tc.name, rec.Code)
		}
	}
	if core.calls.Load() != coreBefore401 || libHits.Load() != 1 {
		t.Fatalf("after 401s: coreCalls=%d (want %d), libHits=%d (want 1)",
			core.calls.Load(), coreBefore401, libHits.Load())
	}
}

func TestServiceReportFailClosed503And403Branches(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("library must not be called when fail-closed precondition fails")
	})

	// Wired standalone server without any core origin invokes library locally.
	var standaloneHits atomic.Int32
	standaloneSrv := NewServer(skeletonTestKey).
		WithServiceReportCompute(true).
		WithServiceReportLibrary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			standaloneHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
	recStandalone := httptest.NewRecorder()
	standaloneSrv.Handler("").ServeHTTP(recStandalone, g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`))
	if recStandalone.Code != http.StatusOK || standaloneHits.Load() != 1 {
		t.Fatalf("standalone status=%d hits=%d, want 200 and 1", recStandalone.Code, standaloneHits.Load())
	}

	// library == nil -> local 503 with outcomeLocal503 and no Retry-After.
	core := newCountingCore(t)
	tel := NewTelemetry(nil)
	nilLibSrv := NewServer(skeletonTestKey).
		WithTelemetry(tel).
		WithServiceReportCompute(true)
	recNilLib := httptest.NewRecorder()
	nilLibSrv.Handler("").ServeHTTP(recNilLib, g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`))
	if recNilLib.Code != http.StatusServiceUnavailable || recNilLib.Header().Get("Retry-After") != "" {
		t.Fatalf("lib=nil status=%d Retry-After=%q, want 503 empty Retry-After",
			recNilLib.Code, recNilLib.Header().Get("Retry-After"))
	}
	if !strings.Contains(recNilLib.Body.String(), `"backend_unavailable"`) {
		t.Fatalf("lib=nil body = %s, want backend_unavailable", recNilLib.Body.String())
	}
	metricsText := tel.render()
	if !strings.Contains(metricsText, `eshu_api_dispatch_total{family="cli_support",via="native",outcome="local_503"} 1`) {
		t.Fatalf("metrics missing local_503 dispatch:\n%s", metricsText)
	}
	if !strings.Contains(metricsText, `eshu_api_authorizer_total{family="cli_support",decision="allow"} 1`) {
		t.Fatalf("metrics missing cli_support allow authorizer count:\n%s", metricsText)
	}
	if core.calls.Load() != 0 {
		t.Fatalf("core calls = %d, want 0", core.calls.Load())
	}

	// Unreachable deny branch (allScopes=false) -> 403.
	denyTel := NewTelemetry(nil)
	denySrv := NewServer(skeletonTestKey).
		WithTelemetry(denyTel).
		WithServiceReportCompute(true).
		WithServiceReportLibrary(lib)
	recDeny := httptest.NewRecorder()
	denySrv.serveServiceReportComposeLocalAs(recDeny, g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`), false)
	if recDeny.Code != http.StatusForbidden {
		t.Fatalf("allScopes=false status = %d, want 403", recDeny.Code)
	}
	var errBody map[string]any
	if err := json.Unmarshal(recDeny.Body.Bytes(), &errBody); err != nil || errBody["message"] != leafbFamilyDenyMessage {
		t.Fatalf("403 body = %s, want leafbFamilyDenyMessage", recDeny.Body.String())
	}
	denyMetrics := denyTel.render()
	if !strings.Contains(denyMetrics, `eshu_api_authorizer_total{family="cli_support",decision="deny"} 1`) {
		t.Fatalf("deny metrics missing deny authorizer count:\n%s", denyMetrics)
	}
	if !strings.Contains(denyMetrics, `eshu_api_dispatch_total{family="cli_support",via="native",outcome="denied"} 1`) {
		t.Fatalf("deny metrics missing denied dispatch count:\n%s", denyMetrics)
	}
}

func TestServiceReportPathAndMethodConfinement(t *testing.T) {
	t.Parallel()

	core := newCountingCore(t)
	var libHits atomic.Int32
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	srv := NewServer(skeletonTestKey).
		WithServiceReportCompute(true).
		WithServiceReportLibrary(lib)
	h := srv.Handler("")

	// Trailing slash and subtree probes return 404 locally without hitting library or core.
	for _, p := range []string{serviceReportComposePath + "/", serviceReportComposePath + "/extra"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2AuthedReq(http.MethodPost, p, `{}`))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s status = %d, want 404", p, rec.Code)
		}
	}
	if libHits.Load() != 0 || core.calls.Load() != 0 {
		t.Fatalf("trailing/subtree hit library (%d) or core (%d)", libHits.Load(), core.calls.Load())
	}

	// Wrong method directly into local handler -> 404 without hitting library.
	recWrongMethod := httptest.NewRecorder()
	srv.serveServiceReportComposeLocal(recWrongMethod, g2AuthedReq(http.MethodGet, serviceReportComposePath, ""))
	if recWrongMethod.Code != http.StatusNotFound || libHits.Load() != 0 {
		t.Fatalf("direct GET status=%d libHits=%d, want 404 and 0", recWrongMethod.Code, libHits.Load())
	}

	// Wired HTTP mux: non-POST methods fail closed locally without touching library.
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodOptions} {
		before := core.calls.Load()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, g2AuthedReq(method, serviceReportComposePath, ""))
		if rec.Code != http.StatusServiceUnavailable || core.calls.Load() != before || libHits.Load() != 0 {
			t.Fatalf("wired %s %s status=%d coreDelta=%d libHits=%d, want 503/0/0",
				method, serviceReportComposePath, rec.Code, core.calls.Load()-before, libHits.Load())
		}
	}
}

func TestServiceReportLocalOutcomeMeasuresLatencyOn404AndNilLibrary(t *testing.T) {
	t.Parallel()

	_ = newCountingCore(t)
	srv := NewServer(skeletonTestKey).WithServiceReportCompute(true)

	rec404 := &dispatchRecord{via: viaNative}
	req404 := g2AuthedReq(http.MethodPost, serviceReportComposePath+"/extra", `{}`)
	req404 = req404.WithContext(context.WithValue(req404.Context(), dispatchRecordKey{}, rec404))
	w404 := httptest.NewRecorder()
	srv.serveServiceReportComposeLocal(w404, req404)
	if w404.Code != http.StatusNotFound || rec404.outcome != outcomeLocalOK || rec404.localLatency <= 0 {
		t.Fatalf("local 404 code=%d outcome=%q localLatency=%v, want 404/local_ok/>0",
			w404.Code, rec404.outcome, rec404.localLatency)
	}

	rec503 := &dispatchRecord{via: viaNative}
	req503 := g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`)
	req503 = req503.WithContext(context.WithValue(req503.Context(), dispatchRecordKey{}, rec503))
	w503 := httptest.NewRecorder()
	srv.serveServiceReportComposeLocal(w503, req503)
	if w503.Code != http.StatusServiceUnavailable || rec503.outcome != outcomeLocal503 || rec503.localLatency <= 0 {
		t.Fatalf("nil-lib 503 code=%d outcome=%q localLatency=%v, want 503/local_503/>0",
			w503.Code, rec503.outcome, rec503.localLatency)
	}
}

func TestServiceReportBoundedTimeoutAndPanicContainment(t *testing.T) {
	t.Parallel()

	t.Run("timeout writes retryable 503", func(t *testing.T) {
		t.Parallel()
		lib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})
		f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
			s.WithServiceReportCompute(true).
				WithServiceReportLibrary(lib).
				withG2LibraryBudget(15 * time.Millisecond)
		})
		rec := httptest.NewRecorder()
		f.srv.Handler("").ServeHTTP(rec, g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("timeout status=%d Retry-After=%q, want 503/1", rec.Code, rec.Header().Get("Retry-After"))
		}
		wantDispatch := `eshu_api_dispatch_total{family="cli_support",via="native",outcome="local_retryable_503"} 1`
		if !strings.Contains(f.tel.render(), wantDispatch) {
			t.Fatalf("metrics missing %q:\n%s", wantDispatch, f.tel.render())
		}
		ended := spans.Ended()
		if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
			t.Fatalf("timeout spans = %v, want 1 Unset span", ended)
		}
		assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, serviceReportComposePath)
		if f.core.calls.Load() != 0 {
			t.Fatalf("core calls = %d, want 0", f.core.calls.Load())
		}
	})

	t.Run("pre-write panic contained and metered", func(t *testing.T) {
		t.Parallel()
		const panicSecret = "secret-service-report-canary-442"
		lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(errors.New(panicSecret))
		})
		f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
			s.WithServiceReportCompute(true).WithServiceReportLibrary(lib)
		})
		rec := httptest.NewRecorder()
		f.srv.Handler("").ServeHTTP(rec, g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), panicSecret) {
			t.Fatalf("500 body leaked panic secret: %s", rec.Body.String())
		}
		assertLibraryPanicTelemetry(t, f, spans, serviceReportComposePath, "*errors.errorString", panicSecret)
		if f.core.calls.Load() != 0 {
			t.Fatalf("core calls = %d, want 0", f.core.calls.Load())
		}
	})

	t.Run("ErrAbortHandler passthrough silent", func(t *testing.T) {
		t.Parallel()
		lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		})
		var logs bytes.Buffer
		tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
		_ = newCountingCore(t)
		spans := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans), sdktrace.WithoutPanicRecording())
		t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

		h := NewServer(skeletonTestKey).
			WithTelemetry(tel).
			WithServiceReportCompute(true).
			WithServiceReportLibrary(lib).
			WithLibraryTracerProvider(tp).
			Handler("")

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			h.ServeHTTP(httptest.NewRecorder(), g2AuthedReq(http.MethodPost, serviceReportComposePath, `{}`))
		}()
		if recovered != http.ErrAbortHandler {
			t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
		}
		if strings.Contains(tel.render(), "eshu_api_library_panics_total{") {
			t.Fatalf("ErrAbortHandler incremented panic counter:\n%s", tel.render())
		}
		if strings.Contains(logs.String(), `"level":"ERROR"`) {
			t.Fatalf("ErrAbortHandler logged ERROR:\n%s", logs.String())
		}
		ended := spans.Ended()
		if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
			t.Fatalf("ended spans = %v, want 1 Unset span", ended)
		}
		assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, serviceReportComposePath)
	})
}
