// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// G1 #195 boot wiring: the flag-ON setup-state lane echoes the
// deployment bootstrap mode (ESHU_AUTH_BOOTSTRAP_MODE) instead of
// the core fetch. The variable is read ONLY under the G1-G7 compute
// flag: flag ON with a bogus value refuses the boot, flag OFF with
// a bogus value boots the legacy lane unchanged, and flag ON with a
// valid value boots and serves the fail-closed lane. No
// t.Parallel: process env is mutated directly.

// TestHandlerSetupStateBootstrapModeBogusFailsBootWhenOn pins the
// fail-closed wiring: with the flag ON, an invalid bootstrap mode
// refuses the boot instead of serving the lane with an unread mode.
func TestHandlerSetupStateBootstrapModeBogusFailsBootWhenOn(t *testing.T) {
	t.Setenv(api.BootstrapModeEnvVar, "bogus")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err == nil {
		t.Fatal("build() with bogus bootstrap mode = nil, want a boot refusal")
	}
}

// TestHandlerSetupStateBootstrapModeValidFlowsWhenOn pins the wired
// boot: with the flag ON and a valid mode, the boot succeeds and
// the lane serves fail-closed (no store DSN here, so the local 503
// with zero core contact) — never a fallback to the screaming
// core.
func TestHandlerSetupStateBootstrapModeValidFlowsWhenOn(t *testing.T) {
	t.Setenv(api.BootstrapModeEnvVar, "sso-only")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_AUTH_SECRET_ENC_KEY", testDEK(t))

	srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() with ON flag and valid bootstrap mode = %v, want no error", err)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("flag-ON without store setup-state = %d, want fail-closed 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "backend_unavailable") {
		t.Fatalf("flag-ON body = %q, want backend_unavailable", rec.Body.String())
	}
}
