// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
)

// callLocalWithPanicRecovery runs fn inside a deferred recover for
// non-content local compute lanes (eshu-hq/eshu-api#702).
//
//   - A panic with http.ErrAbortHandler is an intentional net/http abort
//     and passes through unchanged with no panic log.
//   - Any other panic logs the closed family, Go panic type, and
//     function/file:line stack frames without ever formatting the panic
//     value (which may echo request bodies or secrets).
//   - When response headers have not yet been committed (writtenStatus ==
//     nil || *writtenStatus == 0), it writes the standard 500 JSON error
//     envelope through w and returns true so the lane's outcome filer
//     records outcome="local_error" instead of dropping the connection.
//   - When response headers were already committed (*writtenStatus != 0),
//     it re-panics http.ErrAbortHandler so net/http aborts the truncated
//     response cleanly without logging the raw panic value.
func (s *Server) callLocalWithPanicRecovery(w http.ResponseWriter, r *http.Request, writtenStatus *int, fn func()) (recovered bool) {
	defer s.recoverLocalPanic(w, r, writtenStatus, &recovered)
	fn()
	return false
}

func (s *Server) recoverLocalPanic(w http.ResponseWriter, r *http.Request, writtenStatus *int, recovered *bool) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(http.ErrAbortHandler)
	}
	panicType := fmt.Sprintf("%T", v)
	stack := contentPanicFrames()
	if s.telemetry != nil {
		s.telemetry.logLocalPanic(r.Context(), classifyFamily(r.URL.Path), panicType, stack)
	}
	if writtenStatus != nil && *writtenStatus != 0 {
		panic(http.ErrAbortHandler)
	}
	writeError(w, r, http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError), libraryPanicMessage)
	*recovered = true
}

func (t *Telemetry) logLocalPanic(ctx context.Context, family, panicType, stack string) {
	if t == nil || t.logger == nil {
		return
	}
	t.logger.LogAttrs(ctx, slog.LevelError, "local compute library panicked; contained",
		slog.String("family", family),
		slog.String("panic_type", panicType),
		slog.String("stack", stack),
	)
}
