// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

const (
	compextListPath = "/api/v0/component-extensions"
	compextDiagPath = "/api/v0/component-extensions/dev.eshu.collector.alpha/diagnostics"
)

// TestZeroCore_ComponentExtensionsClaim is the static AST zero-core
// proof for #210 and #211: Server.serveComponentExtensionsLocal reaches
// zero core sinks.
func TestZeroCore_ComponentExtensionsClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/component-extensions", Handler: "Server.serveComponentExtensionsLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/component-extensions/{component_id}/diagnostics", Handler: "Server.serveComponentExtensionsLocal", Credential: "shared-key"},
	})
}

func TestComponentExtensionsComputeFlagAndBudget(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]bool{
		"":       false,
		"0":      false,
		"false":  false,
		"yes":    false,
		"on":     false,
		"1":      true,
		"true":   true,
		"TRUE":   true,
		" True ": true,
		"\t1\n":  true,
	} {
		got := ComponentExtensionsComputeEnabled(func(k string) string {
			if k == ComponentExtensionsComputeEnvVar {
				return raw
			}
			return ""
		})
		if got != want {
			t.Errorf("ComponentExtensionsComputeEnabled(%q) = %v, want %v", raw, got, want)
		}
	}
	if ComponentExtensionsComputeEnabled(nil) {
		t.Error("ComponentExtensionsComputeEnabled(nil) = true in clean test env, want false")
	}
	if ComponentExtensionsRequestBudget != dispatchTimeout {
		t.Fatalf("ComponentExtensionsRequestBudget = %v, want dispatchTimeout %v", ComponentExtensionsRequestBudget, dispatchTimeout)
	}
	srv := NewServer("https://core.invalid:8443", skeletonTestKey)
	if got := srv.componentExtensionsRequestBudget(); got != ComponentExtensionsRequestBudget {
		t.Fatalf("default budget = %v, want %v", got, ComponentExtensionsRequestBudget)
	}
	srv.WithComponentExtensionsRequestBudget(25 * time.Millisecond)
	if got := srv.componentExtensionsRequestBudget(); got != 25*time.Millisecond {
		t.Fatalf("custom budget = %v, want 25ms", got)
	}
	srv.WithComponentExtensionsRequestBudget(0)
	if got := srv.componentExtensionsRequestBudget(); got != ComponentExtensionsRequestBudget {
		t.Fatalf("restored budget = %v, want %v", got, ComponentExtensionsRequestBudget)
	}
}

func TestComponentExtensionsFlagOffMatchesCoreAndNeverTouchesLibrary(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var libHits atomic.Int64
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		libHits.Add(1)
		w.WriteHeader(http.StatusTeapot)
	})
	h := NewServer(upstream.URL, skeletonTestKey).
		WithComponentExtensionsCompute(false).
		WithComponentExtensionsLibrary(lib).
		Handler(DefaultV0Sunset)

	targets := []string{
		compextListPath,
		compextListPath + "/",
		"/api/v1/component-extensions",
		compextDiagPath,
		compextDiagPath + "/",
		"/api/v1/component-extensions/dev.eshu.collector.alpha/diagnostics",
	}
	for _, target := range targets {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("OFF %s: got %d %q, want 200 core relay", target, rec.Code, rec.Body.String())
		}
	}
	if libHits.Load() != 0 || core.hits != len(targets) {
		t.Fatalf("OFF libHits=%d coreHits=%d, want 0 and %d", libHits.Load(), core.hits, len(targets))
	}
}

func TestComponentExtensionsAuthMatrixAndFailClosed(t *testing.T) {
	t.Parallel()

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	var localHits atomic.Int64
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		localHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"local":true}`)
	})
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithComponentExtensionsCompute(true).
		WithComponentExtensionsLibrary(lib)
	h := srv.Handler(DefaultV0Sunset)

	routes := []string{compextListPath, compextDiagPath}

	// 1. Keyless and junk cookie -> 401 locally, zero core/library hits.
	for _, target := range routes {
		for _, cookie := range []string{"", "junk=1"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if cookie != "" {
				req.Header.Set("Cookie", cookie)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s cookie=%q status = %d, want 401", target, cookie, rec.Code)
			}
		}
	}
	if localHits.Load() != 0 || core.hits != 0 {
		t.Fatalf("after unauth: localHits=%d coreHits=%d, want 0/0", localHits.Load(), core.hits)
	}

	// 2. Foreign Bearer and session cookies relay explicitly to core.
	for _, target := range routes {
		for _, hdr := range []struct{ k, v string }{
			{"Authorization", "Bearer sc_foreign_token"},
			{"Cookie", "eshu_session=sess-1"},
			{"Cookie", "__Host-eshu_session=sess-2"},
		} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Header.Set(hdr.k, hdr.v)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("%s %s relay = %d %q, want 200 relay", target, hdr.k, rec.Code, rec.Body.String())
			}
		}
	}
	if localHits.Load() != 0 || core.hits != 6 {
		t.Fatalf("after foreign relay: localHits=%d coreHits=%d, want 0/6", localHits.Load(), core.hits)
	}

	// 3. Shared key executes locally with zero additional core hits.
	for _, target := range routes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"local":true}` {
			t.Fatalf("%s shared key = %d %q, want local 200", target, rec.Code, rec.Body.String())
		}
	}
	if localHits.Load() != 2 || core.hits != 6 {
		t.Fatalf("after shared key: localHits=%d coreHits=%d, want 2/6", localHits.Load(), core.hits)
	}
	if got := tel.snapshot().authorizer["other"][decisionAllow]; got != 2 {
		t.Errorf("authorizer[other][allow] = %d, want 2", got)
	}

	// 4. Empty apiKey fails closed 401 with zero core/library hits.
	emptyKeyH := NewServer(upstream.URL, "").
		WithComponentExtensionsCompute(true).
		WithComponentExtensionsLibrary(lib).
		Handler(DefaultV0Sunset)
	rec := httptest.NewRecorder()
	emptyKeyH.ServeHTTP(rec, authedRequest(http.MethodGet, compextListPath))
	if rec.Code != http.StatusUnauthorized || localHits.Load() != 2 || core.hits != 6 {
		t.Fatalf("empty apiKey: code=%d local=%d core=%d, want 401/2/6", rec.Code, localHits.Load(), core.hits)
	}

	// 5. s.core == nil -> local 503 (no Retry-After), zero library hits.
	nilCoreH := NewServer("", skeletonTestKey).
		WithComponentExtensionsCompute(true).
		WithComponentExtensionsLibrary(lib).
		Handler(DefaultV0Sunset)
	rec = httptest.NewRecorder()
	nilCoreH.ServeHTTP(rec, authedRequest(http.MethodGet, compextListPath))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" || localHits.Load() != 2 {
		t.Fatalf("nil core: code=%d retry=%q local=%d", rec.Code, rec.Header().Get("Retry-After"), localHits.Load())
	}

	// 6. library == nil -> local 503 (no Retry-After), zero core hits.
	nilLibTel := NewTelemetry(nil)
	nilLibH := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(nilLibTel).
		WithComponentExtensionsCompute(true).
		Handler(DefaultV0Sunset)
	for _, target := range routes {
		rec = httptest.NewRecorder()
		nilLibH.ServeHTTP(rec, authedRequest(http.MethodGet, target))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("nil library %s: code=%d retry=%q", target, rec.Code, rec.Header().Get("Retry-After"))
		}
	}
	if core.hits != 6 || nilLibTel.snapshot().dispatches["other"][viaNative][outcomeLocal503] != 2 {
		t.Fatalf("nil library: core=%d local503=%d", core.hits, nilLibTel.snapshot().dispatches["other"][viaNative][outcomeLocal503])
	}

	// 7. allScopes == false -> 403 + authorizer deny telemetry, zero core/library hits.
	denyTel := NewTelemetry(nil)
	denySrv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(denyTel).
		WithComponentExtensionsCompute(true).
		WithComponentExtensionsLibrary(lib)
	rec = httptest.NewRecorder()
	denySrv.serveComponentExtensionsLocalAs(rec, authedRequest(http.MethodGet, compextDiagPath), false)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), compextFamilyDenyMessage) {
		t.Fatalf("deny branch: code=%d body=%s", rec.Code, rec.Body.String())
	}
	if localHits.Load() != 2 || core.hits != 6 || denyTel.snapshot().authorizer["other"][decisionDeny] != 1 {
		t.Fatalf("deny telemetry: local=%d core=%d deny=%d", localHits.Load(), core.hits, denyTel.snapshot().authorizer["other"][decisionDeny])
	}
}

func TestComponentExtensionsTimeoutAndDefaultTransportTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	orig := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = orig })

	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	upstream := newLingerServer(t, core.handler())
	defer upstream.Close()

	slowLib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	tel := NewTelemetry(nil)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithComponentExtensionsCompute(true).
		WithComponentExtensionsLibrary(slowLib).
		WithComponentExtensionsRequestBudget(15 * time.Millisecond)
	h := srv.Handler(DefaultV0Sunset)

	for _, accept := range []string{"", EnvelopeMIME} {
		req := authedRequest(http.MethodGet, compextListPath)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != componentExtensionsBudgetRetryAfter {
			t.Fatalf("timeout accept=%q: code=%d retry=%q", accept, rec.Code, rec.Header().Get("Retry-After"))
		}
		if !strings.Contains(rec.Body.String(), componentExtensionsBudgetMessage) {
			t.Fatalf("timeout body = %s, want budget message", rec.Body.String())
		}
	}
	if got := tel.snapshot().dispatches["other"][viaNative][outcomeLocalRetryable]; got != 2 {
		t.Errorf("local_retryable_503 = %d, want 2", got)
	}

	// Already-written response stays untouched after deadline expiry.
	writtenThenWait := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"partial":true}`)
		<-r.Context().Done()
	})
	srv.WithComponentExtensionsLibrary(writtenThenWait)
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, compextDiagPath))
	if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
		t.Fatalf("written-then-wait: code=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if core.hits != 0 || tripwire.calls.Load() != 0 {
		t.Fatalf("core=%d tripwire=%d, want 0/0", core.hits, tripwire.calls.Load())
	}
}

func TestComponentExtensionsPanicContainmentAndSpan(t *testing.T) {
	t.Parallel()
	const panicSecret = "secret-compext-panic-canary"
	const rawComponentID = "dev.eshu.canary.component.99a1"

	for _, tc := range []struct {
		name, reqPath, wantRoute string
	}{
		{"list", compextListPath, componentExtensionsListPath},
		{"list v1", "/api/v1/component-extensions", componentExtensionsListPath},
		{"diagnostics", "/api/v0/component-extensions/" + rawComponentID + "/diagnostics", componentExtensionsDiagnosticsPath},
		{"diagnostics v1", "/api/v1/component-extensions/" + rawComponentID + "/diagnostics", componentExtensionsDiagnosticsPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				panic(errors.New(panicSecret))
			})
			f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
				s.WithComponentExtensionsCompute(true).
					WithComponentExtensionsLibrary(lib)
			})
			rec := httptest.NewRecorder()
			f.srv.Handler(DefaultV0Sunset).ServeHTTP(rec, authedRequest(http.MethodGet, tc.reqPath))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), panicSecret) {
				t.Fatalf("500 body leaked panic secret: %s", rec.Body.String())
			}
			assertLibraryPanicTelemetry(t, f, spans, tc.wantRoute, "*errors.errorString", panicSecret)
			if strings.Contains(f.tel.render(), rawComponentID) || strings.Contains(f.logs.String(), rawComponentID) {
				t.Fatalf("raw component_id leaked into metrics or logs")
			}
			assertSpanNoSecretOrExceptionEvents(t, spans.Ended(), rawComponentID)
		})
	}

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
			WithComponentExtensionsCompute(true).
			WithComponentExtensionsLibrary(lib).
			WithLibraryTracerProvider(tp).
			Handler(DefaultV0Sunset)

		var recovered any
		func() {
			defer func() { recovered = recover() }()
			h.ServeHTTP(httptest.NewRecorder(), authedRequest(http.MethodGet, compextDiagPath))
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
		assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, componentExtensionsDiagnosticsPath)
	})
}
