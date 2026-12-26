// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package audit

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eshu-hq/eshu-sdk/wirecontract/httpwire"
)

func TestCorrelationIDDelegatesToHTTPWire(t *testing.T) {
	t.Parallel()

	t.Run("prefers trimmed X-Correlation-ID over X-Request-ID", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", nil)
		req.Header.Set("X-Correlation-ID", "  corr-from-primary  ")
		req.Header.Set("X-Request-ID", "req-secondary")

		got := CorrelationID(req)
		want := httpwire.CorrelationID(req)
		if got != "corr-from-primary" || got != want {
			t.Fatalf("CorrelationID() = %q, want %q (httpwire=%q)", got, "corr-from-primary", want)
		}
	})

	t.Run("falls back to trimmed X-Request-ID when X-Correlation-ID is blank", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", nil)
		req.Header.Set("X-Correlation-ID", "   ")
		req.Header.Set("X-Request-ID", "  req-only  ")

		got := CorrelationID(req)
		want := httpwire.CorrelationID(req)
		if got != "req-only" || got != want {
			t.Fatalf("CorrelationID() = %q, want %q (httpwire=%q)", got, "req-only", want)
		}
	})

	t.Run("generates 32-char hex id when headers absent", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/replay", nil)

		got := CorrelationID(req)
		if len(got) != 32 {
			t.Fatalf("generated CorrelationID() len = %d (%q), want 32", len(got), got)
		}
		if _, err := hex.DecodeString(got); err != nil {
			t.Fatalf("generated CorrelationID() %q is not valid hex: %v", got, err)
		}
	})

	t.Run("handles nil request without panicking", func(t *testing.T) {
		t.Parallel()
		got := CorrelationID(nil)
		if len(got) != 32 {
			t.Fatalf("CorrelationID(nil) len = %d (%q), want 32", len(got), got)
		}
		if _, err := hex.DecodeString(got); err != nil {
			t.Fatalf("CorrelationID(nil) %q is not valid hex: %v", got, err)
		}
	})
}
