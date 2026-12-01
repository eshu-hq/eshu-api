// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// countingCore is a core origin that counts every hit, so the ON
// lane's zero-core-contact claim is observable at boot level.
func countingCore(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, `{"relayed":true}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// bootServeScanner runs one shared-key scanner-contract call
// through srv.
func bootServeScanner(srv *api.Server, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v0/supply-chain/vulnerability-scanner/contract", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

func discardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// TestApplySupplyChainComputeOffReadsOnlyFlag pins the dark
// default: with the flag off nothing is wired and no variable but
// the flag is read, so the route keeps its core forward.
func TestApplySupplyChainComputeOffReadsOnlyFlag(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	env := &recordingEnv{vars: map[string]string{api.SupplyChainComputeEnvVar: ""}}
	srv := api.NewServer(core.URL, "key")
	if err := applySupplyChainCompute(srv, env.get, "key", discardLog()); err != nil {
		t.Fatalf("OFF: err = %v, want nil", err)
	}
	for _, key := range env.read {
		if key != api.SupplyChainComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeScanner(srv, "key")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits.Load() != 1 {
		t.Errorf("OFF serve = %d %q with %d core hits, want the relayed core answer", rec.Code, rec.Body.String(), hits.Load())
	}
}

// TestApplySupplyChainComputeOnServesContractLocally pins the wired
// lane end to end at boot: the real library mux answers the static
// contract with zero core-origin calls.
func TestApplySupplyChainComputeOnServesContractLocally(t *testing.T) {
	t.Parallel()

	core, hits := countingCore(t)
	srv := api.NewServer(core.URL, "key")
	env := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "true"})
	if err := applySupplyChainCompute(srv, env, "key", discardLog()); err != nil {
		t.Fatalf("ON: err = %v, want nil", err)
	}
	rec := bootServeScanner(srv, "key")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "eshu.vulnerability_scanner_read_contract.v1") {
		t.Fatalf("ON serve = %d %.120q, want the local v1 scanner contract", rec.Code, rec.Body.String())
	}
	if hits.Load() != 0 {
		t.Errorf("core hits = %d, want 0", hits.Load())
	}
}

// TestApplySupplyChainComputeOnWithoutEnforcementStaysUnmounted
// pins the dev-mode guard: ON with no shared key and no scoped-token
// file must not attach a library mux (empty CoreServeDeps answer
// anonymously); one error line names the missing enforcement source
// and never logs a value.
func TestApplySupplyChainComputeOnWithoutEnforcementStaysUnmounted(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv := api.NewServer("http://core.invalid", "")
	env := bootEnv(map[string]string{api.SupplyChainComputeEnvVar: "1"})
	if err := applySupplyChainCompute(srv, env, "", log); err != nil {
		t.Fatalf("ON unmounted: err = %v, want nil (the lane answers its 503)", err)
	}
	if !strings.Contains(logBuf.String(), "unconfigured") || !strings.Contains(logBuf.String(), "enforcement") {
		t.Errorf("log = %q, want one line naming the missing enforcement source", logBuf.String())
	}
	// The gate still fails closed on the empty key: credential-less
	// and bearer callers alike get the dest 401, never a local 200.
	for _, key := range []string{"", "anything"} {
		if rec := bootServeScanner(srv, key); rec.Code != http.StatusUnauthorized {
			t.Errorf("key %q: status = %d, want the dest 401", key, rec.Code)
		}
	}
}

// bootScannerIdentical issues one shared-key scanner-contract GET
// with a pinned correlation ID, so any correlation-carrying error
// body is byte-comparable across the serving paths.
func bootScannerIdentical(handler http.Handler, key, target, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "boot-parity")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// assertBootScannerParity fails t unless got and want agree on
// status, body, and every header but the dest-stack extras named by
// skip (the api parity suite binds those by wrapping its reference
// in the same production stack).
func assertBootScannerParity(t *testing.T, name string, got, want *httptest.ResponseRecorder, skip map[string]bool) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  %q\nwant %q", name, got.Body.String(), want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || skip[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

// TestBuildSupplyChainLibraryMatchesMinimalDepsByteForByte pins that
// the boot-built mux (scoped-token resolver plus governance posture
// from env) answers the contract byte-identically to the
// minimal-deps standalone mux, with governance env unset and set —
// and that the dest seam serving the boot-built mux answers those
// same bytes with zero core-origin calls. The shipped api parity
// suites compare one library instance to itself; this test binds the
// boot output to the seam it wires.
func TestBuildSupplyChainLibraryMatchesMinimalDepsByteForByte(t *testing.T) {
	t.Parallel()

	inputs := []struct{ name, target, accept string }{
		{"plain", "/api/v0/supply-chain/vulnerability-scanner/contract", ""},
		{"envelope", "/api/v0/supply-chain/vulnerability-scanner/contract", api.EnvelopeMIME},
		{"route filtered", "/api/v0/supply-chain/vulnerability-scanner/contract?route=impact_findings", ""},
		{"route invalid", "/api/v0/supply-chain/vulnerability-scanner/contract?route=whole_graph", ""},
		{"trailing slash", "/api/v0/supply-chain/vulnerability-scanner/contract/", ""},
	}
	for _, gov := range []struct {
		name string
		vars map[string]string
	}{
		{"governance unset", nil},
		{"governance set", map[string]string{"ESHU_GOVERNANCE_MODE": "hosted_single_tenant"}},
	} {
		vars := map[string]string{api.SupplyChainComputeEnvVar: "true"}
		for k, v := range gov.vars {
			vars[k] = v
		}
		bootMux, err := buildSupplyChainLibrary(bootEnv(vars), "key", discardLog())
		if err != nil || bootMux == nil {
			t.Fatalf("%s: buildSupplyChainLibrary() = %v, %v, want a mux", gov.name, bootMux, err)
		}
		minimalMux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
			APIKey:                    "key",
			AuthEnforcementConfigured: true,
		})
		if err != nil {
			t.Fatalf("%s: minimal NewCoreServeMux: %v", gov.name, err)
		}
		for _, in := range inputs {
			got := bootScannerIdentical(bootMux, "key", in.target, in.accept)
			want := bootScannerIdentical(minimalMux, "key", in.target, in.accept)
			assertBootScannerParity(t, gov.name+" "+in.name, got, want, nil)
		}

		// The seam leg: the boot output wired through
		// applySupplyChainCompute answers the same status, body,
		// and library headers through the dest Handler with zero
		// core-origin calls. The dest stack adds its shared
		// Deprecation/Sunset/correlation headers on top (bound by
		// the api parity suite), so only those are skipped here.
		core, hits := countingCore(t)
		srv := api.NewServer(core.URL, "key")
		if err := applySupplyChainCompute(srv, bootEnv(vars), "key", discardLog()); err != nil {
			t.Fatalf("%s: applySupplyChainCompute: %v", gov.name, err)
		}
		handler := srv.Handler(api.V0SunsetFromEnv(bootEnv(nil)))
		seamSkip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
		for _, in := range inputs {
			got := bootScannerIdentical(handler, "key", in.target, in.accept)
			want := bootScannerIdentical(bootMux, "key", in.target, in.accept)
			assertBootScannerParity(t, gov.name+" seam "+in.name, got, want, seamSkip)
		}
		if hits.Load() != 0 {
			t.Errorf("%s: core hits = %d, want 0", gov.name, hits.Load())
		}
	}
}

// TestBuildSupplyChainLibraryRefusesBrokenScopedRegistry pins that
// a configured-but-broken scoped-token registry refuses the boot
// instead of silently downgrading enforcement (the library
// builder's contract).
func TestBuildSupplyChainLibraryRefusesBrokenScopedRegistry(t *testing.T) {
	t.Parallel()

	env := bootEnv(map[string]string{scopedTokensFileEnv: "/nonexistent/scoped-tokens.json"})
	mux, err := buildSupplyChainLibrary(env, "key", discardLog())
	if err == nil || mux != nil {
		t.Fatalf("mux = %v, err = %v, want a refusal with no mux", mux, err)
	}
	if strings.Contains(err.Error(), "key") && !strings.Contains(err.Error(), "scoped") {
		t.Errorf("err = %v, want it to name the scoped-token chain", err)
	}
}
