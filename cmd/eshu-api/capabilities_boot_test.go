// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

func bootServeCapabilities(srv *api.Server, key, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "capabilities-boot-parity")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCapabilitiesComputeOffReadsOnlyFlag pins the dark default:
// flag OFF reads ONLY ESHU_API_CAPABILITIES_COMPUTE, touches no stores
// or scoped-token registry, attaches no library, and keeps the core
// forward byte-identical.
func TestApplyCapabilitiesComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{
		api.CapabilitiesComputeEnvVar: "",
		scopedTokensFileEnv:           "/nonexistent/scoped-tokens.json",
		"ESHU_API_ADMIN_READ_DSN":     ":::bogus:::",
		"ESHU_API_GRAPH_READ_URI":     ":::bogus:::",
	}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCapabilitiesCompute(srv, env.get, "key", nil, discardLog()); err != nil {
		t.Fatalf("OFF: err = %v, want nil", err)
	}
	for _, key := range env.read {
		if key != api.CapabilitiesComputeEnvVar {
			t.Errorf("OFF read %q; only %s may be read", key, api.CapabilitiesComputeEnvVar)
		}
	}
	rec := bootServeCapabilities(srv, "key", "/api/v0/capabilities", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
		t.Errorf("OFF serve = %d %q with %d core hits, want relayed core answer",
			rec.Code, rec.Body.String(), hits.Load())
	}
}

// TestApplyCapabilitiesComputeOnWiresLibraryZeroStores pins flag ON:
// wires the real store-free production-profile coreserve mux with zero
// PG/Neo4j calls, ignores unrelated/bogus env vars (Getenv: nil),
// serves locally with zero core hits, and matches the standalone
// coreserve mux byte for byte.
func TestApplyCapabilitiesComputeOnWiresLibraryZeroStores(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	vars := map[string]string{
		api.CapabilitiesComputeEnvVar:         "true",
		"ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER": "bogus-should-not-be-read",
		"ESHU_STATUS_SUMMARY_STALE_AFTER":     "not-a-duration",
		"ESHU_API_GRAPH_READ_URI":             ":::bogus:::",
		"ESHU_API_STATUS_READ_DSN":            ":::bogus:::",
	}
	srv := api.NewServer(core.URL, "key")
	if err := applyCapabilitiesCompute(srv, bootEnv(vars), "key", nil, discardLog()); err != nil {
		t.Fatalf("ON: err = %v, want nil (unrelated env must never fail mux build)", err)
	}

	standalone, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        nil,
		Graph:                     nil,
		Getenv:                    nil,
		GovernanceAudit:           nil,
		Profile:                   coreserve.QueryProfile("production"),
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
	})
	if err != nil {
		t.Fatalf("standalone NewCoreServeMux: %v", err)
	}

	seamSkip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	for _, in := range []struct{ name, target, accept string }{
		{"plain", "/api/v0/capabilities", ""},
		{"envelope", "/api/v0/capabilities", api.EnvelopeMIME},
		{"full authz", "/api/v0/capabilities?view=full&include_authorization=true&limit=500", ""},
		{"invalid 400", "/api/v0/capabilities?limit=0", ""},
		{"trailing slash", "/api/v0/capabilities/", ""},
	} {
		got := bootServeCapabilities(srv, "key", in.target, in.accept)
		want := bootScannerIdentical(standalone, "key", in.target, in.accept)
		assertBootScannerParity(t, in.name, got, want, seamSkip)
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplyCapabilitiesComputeOnWithoutEnforcementStaysUnmounted pins
// the dev-mode guard: ON with no shared key and no scoped-token file
// logs one error naming the missing enforcement source, leaves the
// lane unmounted, and preserves the gate's 401.
func TestApplyCapabilitiesComputeOnWithoutEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("http://core.invalid", "")
	env := bootEnv(map[string]string{api.CapabilitiesComputeEnvVar: "1"})
	if err := applyCapabilitiesCompute(srv, env, "", nil, log); err != nil {
		t.Fatalf("ON unmounted: err = %v, want nil", err)
	}
	if !strings.Contains(logBuf.String(), "unconfigured") || !strings.Contains(logBuf.String(), "enforcement") {
		t.Errorf("log = %q, want one error naming the missing enforcement source", logBuf.String())
	}
	for _, key := range []string{"", "anything"} {
		if rec := bootServeCapabilities(srv, key, "/api/v0/capabilities", ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want 401", key, rec.Code)
		}
	}
}

// TestApplyCapabilitiesComputeRefusesBrokenScopedRegistry pins that a
// configured-but-broken scoped-token registry refuses the boot under
// ESHU_API_CAPABILITIES_COMPUTE.
func TestApplyCapabilitiesComputeRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	env := bootEnv(map[string]string{
		api.CapabilitiesComputeEnvVar: "1",
		scopedTokensFileEnv:           "/nonexistent/scoped-tokens.json",
	})
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCapabilitiesCompute(srv, env, "key", nil, discardLog())
	if err == nil {
		t.Fatal("applyCapabilitiesCompute = nil, want boot refusal on broken scoped registry")
	}
	if !strings.Contains(err.Error(), api.CapabilitiesComputeEnvVar) {
		t.Errorf("err = %v, want error naming %s", err, api.CapabilitiesComputeEnvVar)
	}
	if mux, libErr := buildCapabilitiesLibrary(env, "key", discardLog()); libErr == nil || mux != nil {
		t.Errorf("buildCapabilitiesLibrary = (%v, %v), want (nil, error)", mux, libErr)
	}
}

// TestBootCapabilitiesComputeOnOpensZeroPools drives server.build()
// with ESHU_API_CAPABILITIES_COMPUTE=1 and proves zero PG/Neo4j pools
// open while GET /api/v0/capabilities answers 200 locally with zero
// core calls.
func TestBootCapabilitiesComputeOnOpensZeroPools(t *testing.T) {
	core, hits := countingCore(t)
	t.Setenv(api.CapabilitiesComputeEnvVar, "1")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")

	b, err := newServer(core.URL, "key", discardLog()).build()
	if err != nil {
		t.Fatalf("build() = %v, want nil", err)
	}
	if len(b.pools) != 0 {
		t.Errorf("opened pools = %d, want 0 (capabilities has zero PG/Neo4j cost)", len(b.pools))
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v0/capabilities", nil)
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"capabilities"`) {
		t.Fatalf("boot serve = %d %.120q, want 200 capabilities payload", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}
