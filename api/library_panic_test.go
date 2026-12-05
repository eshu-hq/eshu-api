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
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-api/internal/otelsdk"
)

type libraryPanicFixture struct {
	srv  *Server
	tel  *Telemetry
	logs *bytes.Buffer
	core *countingCore
}

func newLibraryPanicFixture(t *testing.T, lib http.Handler, apply ...func(*Server)) (*libraryPanicFixture, *tracetest.SpanRecorder) {
	t.Helper()
	var logs bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
	core := newCountingCore(t)

	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans), sdktrace.WithoutPanicRecording())
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	srv := NewServer(core.srv.URL, skeletonTestKey).
		WithTelemetry(tel).
		WithSurfaceInventoryCompute(true).
		WithSurfaceInventoryLibrary(lib).
		WithVisualizationsCompute(true).
		WithVisualizationsLibrary(lib).
		WithLibraryTracerProvider(tp)
	for _, fn := range apply {
		fn(srv)
	}
	return &libraryPanicFixture{srv: srv, tel: tel, logs: &logs, core: core}, spans
}

func assertLibraryPanicTelemetry(t *testing.T, f *libraryPanicFixture, spans *tracetest.SpanRecorder, route, wantType, secret string) {
	t.Helper()

	rawLogs := f.logs.String()
	if strings.Contains(rawLogs, secret) {
		t.Fatalf("logs leaked panic text %q: %s", secret, rawLogs)
	}
	var errCount int
	var gotLog map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(rawLogs), "\n") {
		if raw == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(raw), &entry); err != nil {
			continue
		}
		if entry["level"] == "ERROR" {
			errCount++
			gotLog = entry
		}
	}
	if errCount != 1 {
		t.Fatalf("ERROR log count = %d, want 1; logs=%s", errCount, rawLogs)
	}
	if gotLog["route"] != route || gotLog["panic_type"] != wantType {
		t.Fatalf("panic log = %v, want route=%q panic_type=%q", gotLog, route, wantType)
	}
	stack, _ := gotLog["stack"].(string)
	if !strings.Contains(stack, ".go:") {
		t.Fatalf("panic log stack = %q, want file:line frames", stack)
	}

	ended := spans.Ended()
	if len(ended) != 1 {
		t.Fatalf("ended spans = %d, want 1", len(ended))
	}
	sp := ended[0]
	if sp.Name() != libraryLocalSpanName {
		t.Fatalf("span name = %q, want %q", sp.Name(), libraryLocalSpanName)
	}
	if sp.Status().Code != codes.Error {
		t.Fatalf("span status = %v, want Error", sp.Status().Code)
	}
	assertSpanHasAttr(t, sp, libraryRouteSpanAttribute, route)
	assertSpanHasAttr(t, sp, "eshu.panic.type", wantType)
	assertSpanNoSecretOrExceptionEvents(t, []sdktrace.ReadOnlySpan{sp}, secret)

	metricsText := f.tel.render()
	wantRow := `eshu_api_library_panics_total{route="` + route + `"} 1`
	if !strings.Contains(metricsText, wantRow) {
		t.Fatalf("metrics missing %q:\n%s", wantRow, metricsText)
	}
	if strings.Contains(metricsText, "eshu_api_content_library_panics_total{") {
		t.Fatalf("content panic counter polluted:\n%s", metricsText)
	}
}

func assertSpanHasAttr(t *testing.T, sp sdktrace.ReadOnlySpan, key, want string) {
	t.Helper()
	for _, attr := range sp.Attributes() {
		if string(attr.Key) == key {
			if attr.Value.AsString() != want {
				t.Fatalf("span attr %s = %q, want %q", key, attr.Value.AsString(), want)
			}
			return
		}
	}
	t.Fatalf("span missing attribute %s=%q in %v", key, want, sp.Attributes())
}

func assertSpanNoSecretOrExceptionEvents(t *testing.T, ended []sdktrace.ReadOnlySpan, secret string) {
	t.Helper()
	var spanText strings.Builder
	for _, s := range ended {
		spanText.WriteString(s.Status().Description)
		for _, e := range s.Events() {
			if e.Name == "exception" {
				t.Fatalf("span %q recorded unexpected exception event: %+v", s.Name(), e)
			}
			spanText.WriteString(e.Name)
			for _, a := range e.Attributes {
				spanText.WriteString(a.Value.String())
			}
		}
		for _, a := range s.Attributes() {
			spanText.WriteString(a.Value.String())
		}
	}
	if secret != "" && strings.Contains(spanText.String(), secret) {
		t.Fatalf("spans leaked panic text %q:\n%s", secret, spanText.String())
	}
}

func TestLibraryPanicBeforeWriteReturnsFixed500WithoutLeaking(t *testing.T) {
	t.Parallel()

	const panicSecret = "secret-library-canary-9a4f"
	cases := []struct {
		name     string
		panicVal any
		wantType string
		method   string
		path     string
	}{
		{
			name:     "surface inventory error panic",
			panicVal: errors.New(panicSecret),
			wantType: "*errors.errorString",
			method:   http.MethodGet,
			path:     g2SurfaceInventoryPath,
		},
		{
			name:     "visualizations string panic",
			panicVal: panicSecret,
			wantType: "string",
			method:   http.MethodPost,
			path:     g2VisualizationsDerivePath,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				panic(tc.panicVal)
			})
			f, spans := newLibraryPanicFixture(t, lib)
			h := f.srv.Handler("")

			req := g2AuthedReq(tc.method, tc.path, `{}`)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if strings.Contains(body, panicSecret) {
				t.Fatalf("500 response leaked panic value: %s", body)
			}
			var decoded struct {
				ErrorCode string `json:"error_code"`
				Message   string `json:"message"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil || decoded.ErrorCode != http.StatusText(http.StatusInternalServerError) || decoded.Message != libraryPanicMessage {
				t.Fatalf("body = %s (%v), want fixed 500 error envelope", body, err)
			}
			assertLibraryPanicTelemetry(t, f, spans, tc.path, tc.wantType, panicSecret)
			if f.core.calls.Load() != 0 {
				t.Fatalf("core calls = %d, want 0", f.core.calls.Load())
			}
		})
	}
}

func TestLibraryPanicAfterWriteAbortsHandlerAndRecordsTelemetry(t *testing.T) {
	t.Parallel()

	const panicSecret = "secret-postwrite-canary-33d1"
	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"partial":`))
		panic(errors.New(panicSecret))
	})
	f, spans := newLibraryPanicFixture(t, lib)
	h := f.srv.Handler("")

	req := g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, "")
	rec := httptest.NewRecorder()
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		h.ServeHTTP(rec, req)
	}()

	if recovered != http.ErrAbortHandler {
		t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
	}
	assertLibraryPanicTelemetry(t, f, spans, g2SurfaceInventoryPath, "*errors.errorString", panicSecret)
}

func TestLibraryPanicErrAbortHandlerPassthroughSilent(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	f, spans := newLibraryPanicFixture(t, lib)
	h := f.srv.Handler("")

	req := g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, "")
	rec := httptest.NewRecorder()
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		h.ServeHTTP(rec, req)
	}()

	if recovered != http.ErrAbortHandler {
		t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
	}
	metricsText := f.tel.render()
	if strings.Contains(metricsText, "eshu_api_library_panics_total{") {
		t.Fatalf("ErrAbortHandler passthrough incremented panic metric:\n%s", metricsText)
	}
	if strings.Contains(f.logs.String(), `"level":"ERROR"`) {
		t.Fatalf("ErrAbortHandler passthrough wrote ERROR log:\n%s", f.logs.String())
	}
	ended := spans.Ended()
	if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
		t.Fatalf("ended spans = %v, want 1 Unset span", ended)
	}
	assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, g2SurfaceInventoryPath)
	assertSpanNoSecretOrExceptionEvents(t, ended, "")
}

func TestLibraryBoundedTimeoutWritesRetryable503(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	f, spans := newLibraryPanicFixture(t, lib, func(s *Server) {
		s.withG2LibraryBudget(15 * time.Millisecond)
	})
	h := f.srv.Handler("")

	req := g2AuthedReq(http.MethodPost, g2VisualizationsDerivePath, `{}`)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q, want 1", rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), `"backend_unavailable"`) || !strings.Contains(rec.Body.String(), `"timeout"`) {
		t.Fatalf("body = %s, want backend_unavailable + timeout reason", rec.Body.String())
	}
	wantDispatch := `eshu_api_dispatch_total{family="other",via="native",outcome="local_retryable_503"} 1`
	if !strings.Contains(f.tel.render(), wantDispatch) {
		t.Fatalf("metrics missing %q:\n%s", wantDispatch, f.tel.render())
	}
	ended := spans.Ended()
	if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
		t.Fatalf("timeout spans = %v, want 1 Unset span carrying route", ended)
	}
	assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, g2VisualizationsDerivePath)
}

func TestLibraryHappyPathSpanAndClosedMetricsVocabulary(t *testing.T) {
	t.Parallel()

	lib := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	f, spans := newLibraryPanicFixture(t, lib)
	f.tel.observeLibraryPanic(context.Background(), "/api/v0/unlisted-route", "string", "fn file.go:1")
	h := f.srv.Handler("")

	req := g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	ended := spans.Ended()
	if len(ended) != 1 || ended[0].Status().Code != codes.Unset {
		t.Fatalf("happy spans = %v, want 1 Unset span", ended)
	}
	assertSpanHasAttr(t, ended[0], libraryRouteSpanAttribute, g2SurfaceInventoryPath)

	metricsText := f.tel.render()
	if strings.Contains(metricsText, "unlisted-route") {
		t.Fatalf("unclosed route leaked into metrics:\n%s", metricsText)
	}
}

func TestLibraryPanicChildSpanUnderOtelSDKRecordsZeroPanicValue(t *testing.T) {
	t.Parallel()

	for _, writeFirst := range []bool{false, true} {
		name := "pre-write"
		if writeFirst {
			name = "post-write"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const panicSecret = "secret-child-span-canary-5b2e"
			exp := tracetest.NewInMemoryExporter()
			p, err := otelsdk.New(context.Background(), otelsdk.Config{SpanExporter: exp})
			if err != nil {
				t.Fatalf("otelsdk.New: %v", err)
			}
			t.Cleanup(func() { _ = p.Shutdown(context.Background()) })

			var logs bytes.Buffer
			tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logs, nil)))
			core := newCountingCore(t)

			lib := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, child := p.TracerProvider().Tracer("child-lib").Start(r.Context(), "child-work")
				defer child.End(trace.WithStackTrace(true))
				if writeFirst {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"partial":`))
				}
				panic(errors.New("child panic: " + panicSecret))
			})

			h := NewServer(core.srv.URL, skeletonTestKey).
				WithTelemetry(tel).
				WithSurfaceInventoryCompute(true).
				WithSurfaceInventoryLibrary(lib).
				WithLibraryTracerProvider(p.TracerProvider()).
				Handler("")

			rec := httptest.NewRecorder()
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				h.ServeHTTP(rec, g2AuthedReq(http.MethodGet, g2SurfaceInventoryPath, ""))
			}()
			if writeFirst {
				if recovered != http.ErrAbortHandler {
					t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
				}
			} else if recovered != nil || rec.Code != http.StatusInternalServerError {
				t.Fatalf("recovered=%v status=%d, want nil and 500; body=%s", recovered, rec.Code, rec.Body.String())
			}
			if err := p.TracerProvider().ForceFlush(context.Background()); err != nil {
				t.Fatalf("ForceFlush: %v", err)
			}
			stubs := exp.GetSpans()
			if len(stubs) != 2 {
				t.Fatalf("exported spans = %d, want 2 (child + library.local)", len(stubs))
			}
			for _, stub := range stubs {
				if strings.Contains(stub.Status.Description, panicSecret) {
					t.Fatalf("span %q status leaked panic text: %s", stub.Name, stub.Status.Description)
				}
				for _, e := range stub.Events {
					if e.Name == "exception" {
						t.Fatalf("span %q recorded exception event under otelsdk.New: %+v", stub.Name, e)
					}
					if strings.Contains(e.Name, panicSecret) {
						t.Fatalf("span %q event name leaked panic text: %s", stub.Name, e.Name)
					}
					for _, a := range e.Attributes {
						if strings.Contains(a.Value.String(), panicSecret) {
							t.Fatalf("span %q event attr leaked panic text: %s", stub.Name, a.Value.String())
						}
					}
				}
				for _, a := range stub.Attributes {
					if strings.Contains(a.Value.String(), panicSecret) {
						t.Fatalf("span %q attr leaked panic text: %s", stub.Name, a.Value.String())
					}
				}
			}
		})
	}
}
