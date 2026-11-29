// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// bootActive is an ACTIVE-side source that is never read at boot.
type bootActive struct{}

func (bootActive) ReadDeltaUnionActive(context.Context, []string) (apilibadmin.DeltaUnionActiveSnapshot, error) {
	return apilibadmin.DeltaUnionActiveSnapshot{}, nil
}

// recordingEnv is a getenv over vars that records every key read.
type recordingEnv struct {
	mu   sync.Mutex
	vars map[string]string
	read []string
}

func (e *recordingEnv) get(key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.read = append(e.read, key)
	return e.vars[key]
}

// graphEnv is a complete, valid graph-read environment on the neo4j
// backend. The URI never resolves: Open does not dial.
func graphEnv(extra map[string]string) map[string]string {
	vars := map[string]string{
		api.DeltaUnionComputeEnvVar: "true",
		graphBackendEnvVar:          "neo4j",
		graphread.EnvURI:            "bolt://127.0.0.1:1",
		graphread.EnvUsername:       "reader",
		graphread.EnvPassword:       "pw",
		graphread.EnvDatabase:       "neo4j",
	}
	for k, v := range extra {
		vars[k] = v
	}
	return vars
}

// bootServe runs one shared-key completeness call through srv.
func bootServe(srv *api.Server) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyDeltaUnionComputeOffReadsNoGraphEnv pins the dark default:
// with the flag off nothing is wired and no ESHU_API_GRAPH_READ_*
// variable (nor the backend) is even read, so a mounted credential
// changes nothing. The test asserts boot returns no error and that the
// only environment key read is the flag; it sends no request.
func TestApplyDeltaUnionComputeOffReadsNoGraphEnv(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	env := &recordingEnv{vars: graphEnv(map[string]string{api.DeltaUnionComputeEnvVar: ""})}
	srv := api.NewServer(core.URL, "key")
	if runner, err := applyDeltaUnionCompute(srv, env.get, bootActive{}, 5, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil || runner != nil {
		t.Fatalf("OFF: runner = %v, err = %v, want no runner and no error", runner, err)
	}
	for _, key := range env.read {
		if key != api.DeltaUnionComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
}

// TestApplyDeltaUnionComputeRefusesInvalidGraphConfig pins that a live
// lane refuses to boot on any graph config error.
func TestApplyDeltaUnionComputeRefusesInvalidGraphConfig(t *testing.T) {
	t.Parallel()

	for name, extra := range map[string]map[string]string{
		"wrong backend":  {graphBackendEnvVar: "nornicdb"},
		"no database":    {graphread.EnvDatabase: ""},
		"system db":      {graphread.EnvDatabase: "system"},
		"oversized pool": {graphread.EnvMaxConns: "9"},
	} {
		srv := api.NewServer("http://core.invalid", "key")
		runner, err := applyDeltaUnionCompute(srv, bootEnv(graphEnv(extra)), bootActive{}, 5, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err == nil || runner != nil || strings.Contains(err.Error(), "pw") {
			t.Errorf("%s: err = %v, want a refusal without the password", name, err)
		}
	}
}

// TestApplyDeltaUnionComputeMissingHalfStaysUnconfigured pins the
// half-configured lane: ON with no graph opt-in or no admin reader
// boots, logs one error naming the missing half, and answers the core
// unconfigured 503 without forwarding.
func TestApplyDeltaUnionComputeMissingHalfStaysUnconfigured(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		vars    map[string]string
		active  apilibadmin.DeltaUnionActiveSource
		missing string
	}{
		{"no graph", map[string]string{api.DeltaUnionComputeEnvVar: "1"}, bootActive{}, graphread.EnvURI},
		{"no admin reader", graphEnv(nil), nil, "ESHU_API_ADMIN_READ_DSN"},
	} {
		core := screamingCore(t)
		var logs bytes.Buffer
		srv := api.NewServer(core.URL, "key")
		if runner, err := applyDeltaUnionCompute(srv, bootEnv(tc.vars), tc.active, 5, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil || runner != nil {
			t.Fatalf("%s: runner = %v, err = %v, want a boot with no runner opened", tc.name, runner, err)
		}
		if !strings.Contains(logs.String(), `"level":"ERROR"`) || !strings.Contains(logs.String(), tc.missing) {
			t.Errorf("%s: logs = %s, want one error naming %s", tc.name, logs.String(), tc.missing)
		}
		rec := bootServe(srv)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"status":"unavailable"`) {
			t.Errorf("%s: %d %s, want the unconfigured 503", tc.name, rec.Code, rec.Body.String())
		}
		core.Close()
	}
}

// TestApplyDeltaUnionComputeWiresStore pins the wired lane: both halves
// present opens the lazy runner (no dial) and the shared-key call runs
// the checker locally. With no active rows the check skips before any
// graph read, so the unreachable graph is never dialed and the call
// answers a 200 skipped report, never a core forward.
func TestApplyDeltaUnionComputeWiresStore(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	srv := api.NewServer(core.URL, "key")
	runner, err := applyDeltaUnionCompute(srv, bootEnv(graphEnv(nil)), bootActive{}, 5, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || runner == nil {
		t.Fatalf("runner = %v, err = %v, want the opened runner handed to the boot owner", runner, err)
	}
	t.Cleanup(func() { _ = runner.Close(context.Background()) })
	rec := bootServe(srv)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"skipped"`) {
		t.Errorf("wired = %d %s, want the local report (no active rows, no graph read)", rec.Code, rec.Body.String())
	}
}

// TestApplyDeltaUnionComputeRefusesSmallPools pins the admission
// arithmetic at boot: an admin pool not larger than the admission, or a
// graph cap that would admit a single check, refuses.
func TestApplyDeltaUnionComputeRefusesSmallPools(t *testing.T) {
	t.Parallel()

	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := applyDeltaUnionCompute(api.NewServer("http://c", "k"), bootEnv(graphEnv(nil)), bootActive{}, 2, discard); err == nil ||
		!strings.Contains(err.Error(), "admission") {
		t.Errorf("admin MaxConns 2: err = %v, want the admission refusal", err)
	}
	if _, err := applyDeltaUnionCompute(api.NewServer("http://c", "k"), bootEnv(graphEnv(map[string]string{graphread.EnvMaxConns: "1"})), bootActive{}, 5, discard); err == nil ||
		!strings.Contains(err.Error(), "admission") {
		t.Errorf("graph cap 1: err = %v, want the admission refusal", err)
	}
}

// TestApplyDeltaUnionComputeNilLogger keeps a nil logger safe.
func TestApplyDeltaUnionComputeNilLogger(t *testing.T) {
	t.Parallel()

	if runner, err := applyDeltaUnionCompute(api.NewServer("http://c", "k"), bootEnv(map[string]string{api.DeltaUnionComputeEnvVar: "1"}), nil, 0, nil); err != nil || runner != nil {
		t.Errorf("nil logger: runner = %v, err = %v", runner, err)
	}
}

// TestHandlerDeltaUnionOnWithoutReaderBoots pins the handler wiring:
// flag ON with neither half mounted still boots (the lane stays
// unconfigured), so a graph or reader gap never blocks the API.
func TestHandlerDeltaUnionOnWithoutReaderBoots(t *testing.T) {
	t.Setenv(api.DeltaUnionComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv(graphread.EnvURI, "")
	srv := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := testHandler(t, srv); err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
}
