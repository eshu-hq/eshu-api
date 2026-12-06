// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// libraryLocalSpanName names the OTEL span wrapping every storeless
// local compute library dispatch.
const libraryLocalSpanName = "eshu-api.library.local"

// libraryRouteSpanAttribute carries the closed-table route path on the
// storeless local compute span.
const libraryRouteSpanAttribute = "eshu.library.route"

// libraryPanicMessage is the fixed 500 envelope message returned when
// a storeless compute library panics before writing response headers.
const libraryPanicMessage = "eshu-api: the local compute library failed to answer"

// libraryTimeoutMessage is the retryable 503 message returned when a
// storeless compute library exceeds its bounded dispatch budget.
const libraryTimeoutMessage = "eshu-api: local compute deadline exceeded"

// libraryPanicRoutes bounds the Prometheus `route` label set for
// eshu_api_library_panics_total to the storeless local compute routes.
var libraryPanicRoutes = []string{
	g2SurfaceInventoryPath,
	g2VisualizationsDerivePath,
	g2CollectorExtractionReadinessPath,
	g2CollectorExtractionReadinessFamPath,
	serviceReportComposePath,
	componentExtensionsListPath,
	componentExtensionsDiagnosticsPath,
	answerQualityScorePath,
}

func (s *Server) libraryTracer() trace.Tracer {
	if s.g2Compute.tracerProvider != nil {
		return s.g2Compute.tracerProvider.Tracer(contentTracerName)
	}
	return otel.Tracer(contentTracerName)
}

// serveBoundedLibrary executes a storeless compute library under a
// bounded timeout, an OTEL span carrying the closed-table route, and
// panic containment, then files the native dispatch outcome.
func (s *Server) serveBoundedLibrary(w http.ResponseWriter, r *http.Request, route string, library http.Handler) {
	start := time.Now()
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	budget := s.g2Compute.budget
	if budget <= 0 {
		budget = dispatchTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()

	s.callLibraryWithPanicContainment(ctx, sw, r, route, library)
	if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		sw.Header().Set("Retry-After", "1")
		writeBackendUnavailable(sw, r, libraryTimeoutMessage, reasonTimeout)
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

func (s *Server) callLibraryWithPanicContainment(ctx context.Context, sw *codeFlowLocalStatusWriter, r *http.Request, route string, library http.Handler) {
	ctx, span := s.libraryTracer().Start(ctx, libraryLocalSpanName,
		trace.WithAttributes(attribute.String(libraryRouteSpanAttribute, route)))
	defer span.End()
	defer s.containLibraryPanic(sw, r, route, span)

	library.ServeHTTP(sw, r.WithContext(ctx))
}

func (s *Server) containLibraryPanic(sw *codeFlowLocalStatusWriter, r *http.Request, route string, span trace.Span) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		span.End()
		panic(http.ErrAbortHandler)
	}
	panicType := fmt.Sprintf("%T", v)
	stack := contentPanicFrames()
	span.SetStatus(codes.Error, "library panic")
	span.SetAttributes(attribute.String("eshu.panic.type", panicType))
	s.telemetry.observeLibraryPanic(r.Context(), route, panicType, stack)
	if sw.status == 0 {
		writeError(sw, r, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError), libraryPanicMessage)
		return
	}
	span.End()
	panic(http.ErrAbortHandler)
}

func (t *Telemetry) observeLibraryPanic(ctx context.Context, route, panicType, stack string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.libraryPanics == nil {
		t.libraryPanics = make(map[string]uint64)
	}
	t.libraryPanics[route]++
	t.mu.Unlock()
	if t.logger == nil {
		return
	}
	t.logger.LogAttrs(ctx, slog.LevelError, "local compute library panicked; contained",
		slog.String("route", route),
		slog.String("panic_type", panicType),
		slog.String("stack", stack),
	)
}

func (s telemetrySnapshot) libraryPanicRows() []string {
	var rows []string
	for _, route := range libraryPanicRoutes {
		if count, ok := s.libraryPanics[route]; ok {
			rows = append(rows, fmt.Sprintf(`eshu_api_library_panics_total{route="%s"} %d`, route, count))
		}
	}
	return rows
}
