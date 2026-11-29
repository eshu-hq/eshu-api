// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// bootSealStore is the minimal store behind the boot-wiring proof:
// it satisfies coreserve.AuthProviderStore and the SetupNeeded port
// the flag-ON setup-state lane asserts, so the only way the 200 body
// can carry the deployment mode is through applyAuthCompute.
type bootSealStore struct{}

func (bootSealStore) ListLoginProviders(_ context.Context, _ string) ([]coreserve.AuthProviderItem, error) {
	return []coreserve.AuthProviderItem{}, nil
}

func (bootSealStore) SetupNeeded(_ context.Context) (bool, error) { return true, nil }

// bootEnv returns a getenv over a fixed map.
func bootEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// serveBootSetupState wires a server through applyAuthCompute with
// the given env and fetches the public setup-state read.
func serveBootSetupState(t *testing.T, core *httptest.Server, vars map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	srv := api.NewServer(core.URL, "key").WithAuthProviderStore(bootSealStore{})
	lib, err := applyAuthCompute(srv, bootEnv(vars), "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("applyAuthCompute() = %v, want no error", err)
	}
	shutdownLibraryAuth(t, lib)
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(bootEnv(nil))).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "/api/v0/auth/setup-state", nil))
	return rec
}

// TestApplyAuthComputeEchoesBootstrapModeWhenOn pins the boot wiring
// end to end: flag ON plus a deployment mode reaches the served 200
// body. Dropping the WithBootstrapMode call leaves the echo empty
// and fails this test.
func TestApplyAuthComputeEchoesBootstrapModeWhenOn(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	rec := serveBootSetupState(t, core, map[string]string{
		"ESHU_API_AUTH_COMPUTE":    "1",
		api.BootstrapModeEnvVar:    "sso-only",
		"ESHU_AUTH_SECRET_ENC_KEY": testDEK(t),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("flag-ON setup-state = %d, want 200 from the wired store", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"bootstrap_mode":"sso-only"`) {
		t.Fatalf("flag-ON body = %q, want the sso-only mode echo", rec.Body.String())
	}
}

// TestApplyAuthComputeLeavesLaneDarkWhenOff pins the dark default:
// flag OFF never reads the mode variable (bogus here), never
// switches the lane on, and the route keeps core-fetching: the stub
// core's legacy body wins over the wired store's needs_setup=true.
func TestApplyAuthComputeLeavesLaneDarkWhenOff(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"needs_setup":false,"bootstrap_mode":"generated"}`)
	}))
	defer core.Close()
	rec := serveBootSetupState(t, core, map[string]string{
		api.BootstrapModeEnvVar: "bogus",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("flag-OFF setup-state = %d, want the legacy 200 from the stub core", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"needs_setup":false`) {
		t.Fatalf("flag-OFF body = %q, want the core-fetched needs_setup=false, not the store lane", rec.Body.String())
	}
}

// TestApplyAuthComputeRefusesBogusModeWhenOn pins the fail-closed
// leg at the helper: flag ON with an invalid mode returns the error
// that refuses the boot.
func TestApplyAuthComputeRefusesBogusModeWhenOn(t *testing.T) {
	srv := api.NewServer("https://core:8443", "key")
	_, err := applyAuthCompute(srv, bootEnv(map[string]string{
		"ESHU_API_AUTH_COMPUTE": "1",
		api.BootstrapModeEnvVar: "bogus",
	}), "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("applyAuthCompute() with bogus mode and flag ON = nil, want an error")
	}
}
