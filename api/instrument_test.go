// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// deadlineRecordingWriter is a minimal http.ResponseWriter implementing
// http.Flusher and SetWriteDeadline(time.Time) error so unit tests can
// verify http.NewResponseController traversal through statusWriter and
// askStatusWriter.
type deadlineRecordingWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
	flushes   int
}

func (w *deadlineRecordingWriter) SetWriteDeadline(d time.Time) error {
	w.deadlines = append(w.deadlines, d)
	return nil
}

func (w *deadlineRecordingWriter) Flush() {
	w.flushes++
	w.ResponseRecorder.Flush()
}

// TestStatusWriterResponseControllerUnwrapAndFlush verifies that
// statusWriter.Unwrap allows http.NewResponseController to traverse
// instrumented middleware for SetWriteDeadline and Flush.
func TestStatusWriterResponseControllerUnwrapAndFlush(t *testing.T) {
	t.Parallel()

	srv := NewServer("http://core.invalid", skeletonTestKey).WithTelemetry(NewTelemetry(nil))
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Time{}); err != nil {
			t.Errorf("SetWriteDeadline(zero) through statusWriter: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		if err := rc.SetWriteDeadline(deadline); err != nil {
			t.Errorf("SetWriteDeadline(future) through statusWriter: %v", err)
		}
		if err := rc.Flush(); err != nil {
			t.Errorf("Flush through statusWriter: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	dw := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}
	req := authedRequest(http.MethodPost, "/api/v0/ask")
	srv.instrumented(viaNative, inner).ServeHTTP(dw, req)

	if dw.Code != http.StatusOK || dw.Body.String() != "ok" {
		t.Fatalf("got %d %q, want 200 ok", dw.Code, dw.Body.String())
	}
	if len(dw.deadlines) != 2 || !dw.deadlines[0].IsZero() || dw.deadlines[1].IsZero() {
		t.Errorf("deadlines = %v, want [zero, non-zero]", dw.deadlines)
	}
	if dw.flushes != 1 {
		t.Errorf("flushes = %d, want 1", dw.flushes)
	}
}
