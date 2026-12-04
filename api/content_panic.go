// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Content library panic containment (binding arbiter addendum on
// eshu-hq/eshu-api#69, content PR-1). The pinned library can panic on
// some inputs (files/lines with 1 <= end_line <= start_line-2 inside
// the file is known); core-api's net/http would abort that connection.
// The local lane contains every library panic in one place, for all
// seven operations:
//
//   - nothing written yet: 500 in the standard error envelope with one
//     fixed message that names no store, input, or panic text;
//   - headers already written: re-panic http.ErrAbortHandler, so
//     net/http aborts the connection without its own panic log;
//   - either way, exactly one error log (route, panic Go type, stack
//     frames as function file:line only), one span error, and one
//     eshu_api_content_library_panics_total row labeled by route alone.
//
// The panic value is never formatted: it can echo request-body values.
// A library that panics with http.ErrAbortHandler aborts on purpose;
// that sentinel passes through unchanged and files no panic signal.

// contentLibraryPanicMessage is the one fixed 500 message.
const contentLibraryPanicMessage = "eshu-api: the content compute library failed to answer"

// contentLocalSpanName names the span around every local library call.
const contentLocalSpanName = "eshu-api.content.local"

// contentRouteSpanAttribute carries the route path (closed table) on
// the span.
const contentRouteSpanAttribute = "eshu.content.route"

// contentTracerName is the instrumentation scope of the content lane.
const contentTracerName = "github.com/eshu-hq/eshu-api/api"

// contentPanicStackDepth bounds the frames the panic log carries.
const contentPanicStackDepth = 32

// tracer returns the content lane tracer: the host override (tests)
// or the otel global, read at call time so installGlobals applies.
func (h *contentComputeHost) tracer() trace.Tracer {
	if h.tracerProvider != nil {
		return h.tracerProvider.Tracer(contentTracerName)
	}
	return otel.Tracer(contentTracerName)
}

// serveContentLibrary runs the library for route under ctx inside the
// content span and the panic containment.
func (s *Server) serveContentLibrary(ctx context.Context, sw *codeFlowLocalStatusWriter, r *http.Request, route contentComputeRoute) {
	ctx, span := s.contentCompute.tracer().Start(ctx, contentLocalSpanName,
		trace.WithAttributes(attribute.String(contentRouteSpanAttribute, route.path)))
	defer span.End()
	defer s.containContentPanic(sw, r, route, span)
	s.contentCompute.library.ServeHTTP(sw, r.WithContext(ctx))
}

// containContentPanic is deferred directly by serveContentLibrary, so
// its recover sees the library's panic.
func (s *Server) containContentPanic(sw *codeFlowLocalStatusWriter, r *http.Request, route contentComputeRoute, span trace.Span) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(http.ErrAbortHandler)
	}
	panicType := fmt.Sprintf("%T", v)
	span.SetStatus(codes.Error, "content library panic")
	span.SetAttributes(attribute.String("eshu.panic.type", panicType))
	if tel := s.telemetry; tel != nil {
		tel.observeContentPanic(r.Context(), route.path, panicType, contentPanicFrames())
	}
	if sw.status != 0 {
		panic(http.ErrAbortHandler)
	}
	writeError(sw, r, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError), contentLibraryPanicMessage)
}

// contentPanicFrames renders the panicking goroutine's frames as
// "function file:line" lines: no arguments, no panic value.
func contentPanicFrames() string {
	pcs := make([]uintptr, contentPanicStackDepth)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		b.WriteString(f.Function)
		b.WriteByte(' ')
		b.WriteString(f.File)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(f.Line))
		b.WriteByte('\n')
		if !more {
			break
		}
	}
	return b.String()
}

// observeContentPanic files one contained library panic: the counter
// row by route and one error log line.
func (t *Telemetry) observeContentPanic(ctx context.Context, route, panicType, stack string) {
	t.mu.Lock()
	if t.contentPanics == nil {
		t.contentPanics = make(map[string]uint64)
	}
	t.contentPanics[route]++
	t.mu.Unlock()
	if t.logger == nil {
		return
	}
	t.logger.LogAttrs(ctx, slog.LevelError, "content compute library panicked; contained",
		slog.String("route", route),
		slog.String("panic_type", panicType),
		slog.String("stack", stack),
	)
}

// contentPanicRows renders the counter rows in table order.
func (s telemetrySnapshot) contentPanicRows() []string {
	var rows []string
	for _, r := range contentComputeRoutes {
		if count, ok := s.contentPanics[r.path]; ok {
			rows = append(rows, fmt.Sprintf(`eshu_api_content_library_panics_total{route="%s"} %d`, r.path, count))
		}
	}
	return rows
}
