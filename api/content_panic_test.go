// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// contentPanicCanary is a panic value carrying a request-body value: no
// signal may echo it.
const contentPanicCanary = "canary-body-value-7f3a"

// contentPanicLibrary panics with value, after writing headers when
// writeFirst is set.
type contentPanicLibrary struct {
	value      any
	writeFirst bool
}

func (l contentPanicLibrary) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	if l.writeFirst {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"partial":`))
	}
	panic(l.value)
}

// contentPanicFixture is the content fixture with a panicking library
// and a recording tracer.
func contentPanicFixture(t *testing.T, lib http.Handler) (*contentComputeFixture, *tracetest.SpanRecorder) {
	t.Helper()
	f := newContentComputeFixture(t, contentFixtureOptions{coreUnreachable: true})
	f.srv.WithContentLibrary(lib)
	spans := tracetest.NewSpanRecorder()
	f.srv.contentCompute.tracerProvider = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	return f, spans
}

// assertContentPanicSignals checks exactly one error log, one error
// span, and one counter row labeled by route alone, none echoing the
// panic value, and the log carrying the Go type and stack frames.
func assertContentPanicSignals(t *testing.T, f *contentComputeFixture, spans *tracetest.SpanRecorder, route contentComputeRoute, wantType string) {
	t.Helper()
	var errorLines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(f.logs.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if rec["level"] == "ERROR" {
			errorLines = append(errorLines, rec)
		}
	}
	if len(errorLines) != 1 {
		t.Fatalf("error log lines = %d, want exactly 1:\n%s", len(errorLines), f.logs.String())
	}
	line := errorLines[0]
	if line["route"] != route.path || line["panic_type"] != wantType {
		t.Fatalf("panic log = %v, want route %s and panic_type %s", line, route.path, wantType)
	}
	if stack, _ := line["stack"].(string); !strings.Contains(stack, "contentPanicLibrary.ServeHTTP") {
		t.Fatalf("panic log stack = %q, want the panicking frame", stack)
	}
	ended := spans.Ended()
	if len(ended) != 1 || ended[0].Name() != contentLocalSpanName || ended[0].Status().Code != codes.Error {
		t.Fatalf("spans = %d (first %+v), want one %s span with status error", len(ended), ended, contentLocalSpanName)
	}
	if want := `eshu_api_content_library_panics_total{route="` + route.path + `"} 1`; !strings.Contains(f.tel.render(), want) {
		t.Fatalf("metrics lack %s\n%s", want, f.tel.render())
	}
	var spanText strings.Builder
	for _, s := range ended {
		spanText.WriteString(s.Status().Description)
		for _, e := range s.Events() {
			spanText.WriteString(e.Name)
			for _, a := range e.Attributes {
				spanText.WriteString(a.Value.String())
			}
		}
		for _, a := range s.Attributes() {
			spanText.WriteString(a.Value.String())
		}
	}
	for name, text := range map[string]string{"logs": f.logs.String(), "spans": spanText.String(), "metrics": f.tel.render()} {
		if strings.Contains(text, contentPanicCanary) {
			t.Fatalf("%s echo the panic value:\n%s", name, text)
		}
	}
}

// TestContentLocalContainsLibraryPanicBeforeWrite pins the unwritten
// branch for every route: a library panic answers 500 in the standard
// envelope with the one fixed message, and files one log, one span
// error, and one counter row.
func TestContentLocalContainsLibraryPanicBeforeWrite(t *testing.T) {
	t.Parallel()

	for _, route := range contentComputeRoutes {
		f, spans := contentPanicFixture(t, contentPanicLibrary{value: errors.New(contentPanicCanary)})
		rec := httptest.NewRecorder()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s: status = %d, want 500", route.path, rec.Code)
		}
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.ErrorCode != http.StatusText(http.StatusInternalServerError) || body.Message != contentLibraryPanicMessage {
			t.Fatalf("%s: body = %q (%v), want the fixed 500 envelope", route.path, rec.Body.String(), err)
		}
		if strings.Contains(rec.Body.String(), contentPanicCanary) {
			t.Fatalf("%s: body echoes the panic value", route.path)
		}
		assertContentPanicSignals(t, f, spans, route, "*errors.errorString")
		if f.core.hits != 0 {
			t.Fatalf("%s: core hits = %d, want 0", route.path, f.core.hits)
		}
	}
}

// TestContentLocalAbortsOnLibraryPanicAfterWrite pins the written
// branch: the status line is already out, so the lane re-panics
// http.ErrAbortHandler (net/http aborts the connection silently) after
// filing the same three signals.
func TestContentLocalAbortsOnLibraryPanicAfterWrite(t *testing.T) {
	t.Parallel()

	route := contentRouteAt(t, contentFilesReadPath)
	f, spans := contentPanicFixture(t, contentPanicLibrary{value: contentPanicCanary, writeFirst: true})
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Fatalf("recovered %v, want http.ErrAbortHandler", v)
			}
		}()
		f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
	}()
	assertContentPanicSignals(t, f, spans, route, "string")
}

// TestContentLocalPassesAbortHandlerThrough pins the sentinel: a library
// that aborts on purpose keeps its abort, and files no panic signal.
func TestContentLocalPassesAbortHandlerThrough(t *testing.T) {
	t.Parallel()

	route := contentRouteAt(t, contentFilesReadPath)
	f, spans := contentPanicFixture(t, contentPanicLibrary{value: http.ErrAbortHandler})
	func() {
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Fatalf("recovered %v, want http.ErrAbortHandler", v)
			}
		}()
		f.srv.serveContentLocalAs(httptest.NewRecorder(), contentAuthedPost(route.path, `{}`, "application/json"), true, route)
	}()
	if strings.Contains(f.tel.render(), "eshu_api_content_library_panics_total{") || strings.Contains(f.logs.String(), `"level":"ERROR"`) {
		t.Fatalf("an intended abort filed panic signals:\n%s\n%s", f.tel.render(), f.logs.String())
	}
	if ended := spans.Ended(); len(ended) != 1 || ended[0].Status().Code == codes.Error {
		t.Fatalf("spans = %+v, want one span without error status", ended)
	}
}

// TestContentLocalSpanWrapsEveryLibraryCall pins the span on the happy
// path: one unset-status span per library call, carrying the route.
func TestContentLocalSpanWrapsEveryLibraryCall(t *testing.T) {
	t.Parallel()

	route := contentRouteAt(t, contentEntitiesReadPath)
	f, spans := contentPanicFixture(t, &contentLibraryRecorder{body: `{"from":"library"}`})
	rec := httptest.NewRecorder()
	f.srv.serveContentLocalAs(rec, contentAuthedPost(route.path, `{}`, "application/json"), true, route)
	ended := spans.Ended()
	if rec.Code != http.StatusOK || len(ended) != 1 || ended[0].Status().Code != codes.Unset {
		t.Fatalf("status %d, spans %+v: want 200 and one unset span", rec.Code, ended)
	}
	found := false
	for _, a := range ended[0].Attributes() {
		if string(a.Key) == contentRouteSpanAttribute && a.Value.AsString() == route.path {
			found = true
		}
	}
	if !found {
		t.Fatalf("span attributes = %v, want %s=%s", ended[0].Attributes(), contentRouteSpanAttribute, route.path)
	}
}
