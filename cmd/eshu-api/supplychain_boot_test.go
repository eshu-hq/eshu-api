// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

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
