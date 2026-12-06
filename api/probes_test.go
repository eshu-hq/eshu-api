// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLocalReadyCheckFailureLogsPoolDetailAndKeepsClosedBody pins that a
// localReadyCheck failure on /readyz logs the pool-specific error for operators
// while keeping the public HTTP probe body on the closed reason vocabulary.
func TestLocalReadyCheckFailureLogsPoolDetailAndKeepsClosedBody(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	srv := NewServer("", "shared-key").
		WithUnifiedAuth(true).
		WithTelemetry(nil).
		WithLocalReadyCheck(func(context.Context) error {
			return errors.New("auth pool session not ready: role password rejected")
		})
	rec := httptest.NewRecorder()
	srv.Handler(DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "auth pool session") {
		t.Fatalf("public /readyz body leaked raw pool error: %s", body)
	}
	if !strings.Contains(body, `"reason":"other"`) {
		t.Fatalf("public /readyz body = %s, want closed reason vocabulary", body)
	}
	logged := buf.String()
	if !strings.Contains(logged, "eshu-api local readiness check failed") || !strings.Contains(logged, "auth pool session not ready: role password rejected") {
		t.Fatalf("operator log = %q, want pool-specific readiness failure detail", logged)
	}
}
