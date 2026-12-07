// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestZeroCore_CensusRelayPathFailsWithChain is the census positive
// control: a handler reaching forwardToCore in a synthetic package MUST
// report a non-empty chain naming the route entry and forwardToCore.
func TestZeroCore_CensusRelayPathFailsWithChain(t *testing.T) {
	t.Parallel()

	index := zeroCoreSyntheticIndex(t, `package api
type synthServer struct{}
func (s *synthServer) legacyDispatch() { forwardToCore() }
func forwardToCore() {}
`)
	chain := walkZeroCoreIndex(index, "synthServer.legacyDispatch", index["synthServer.legacyDispatch"])
	if len(chain) == 0 {
		t.Fatal("walkZeroCoreIndex = empty, want a core-path chain")
	}
	joined := strings.Join(chain, " -> ")
	if !strings.Contains(joined, "forwardToCore") || !strings.Contains(joined, "synthServer.legacyDispatch") {
		t.Fatalf("chain = %q, want synthServer.legacyDispatch -> forwardToCore", joined)
	}
}

// TestZeroCore_CensusFetchCorePathFails pins the fetch*Core sink class:
// a synthetic fetchGitHubCore call MUST be flagged by the call-graph walk.
func TestZeroCore_CensusFetchCorePathFails(t *testing.T) {
	t.Parallel()

	index := zeroCoreSyntheticIndex(t, `package api
import "net/http"
type synthServer struct{ httpClient *http.Client }
func (s *synthServer) fetchGitHubCore() { _, _ = s.httpClient.Do(nil) }
`)
	chain := walkZeroCoreIndex(index, "synthServer.fetchGitHubCore", index["synthServer.fetchGitHubCore"])
	if len(chain) == 0 {
		t.Fatal("walkZeroCoreIndex = empty, want a core-path chain")
	}
	joined := strings.Join(chain, " -> ")
	if !strings.Contains(joined, "fetchGitHubCore") {
		t.Fatalf("chain = %q, want it to name fetchGitHubCore", joined)
	}
}

// TestZeroCore_WholePackageHasZeroCorePaths verifies P8 zero-relay
// across every non-test declaration in package api (including
// Server.dispatch, Server.ready, and all route terminals).
func TestZeroCore_WholePackageHasZeroCorePaths(t *testing.T) {
	t.Parallel()

	_, caller, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate package dir: runtime.Caller failed")
	}
	index, err := zeroCoreFuncIndex(filepath.Dir(caller), false)
	if err != nil {
		t.Fatalf("zeroCoreFuncIndex: %v", err)
	}
	for name, decls := range index {
		if chain := walkZeroCoreIndex(index, name, decls); len(chain) != 0 {
			t.Errorf("%s reached core sink %q", name, strings.Join(chain, " -> "))
		}
	}
}

// TestZeroCore_CensusLocalHandlerPasses pins the pass leg:
// Server.health writes compiled constants and never touches a core
// sink, so the walk must report no path.
func TestZeroCore_CensusLocalHandlerPasses(t *testing.T) {
	t.Parallel()

	chain, err := findZeroCorePath(RouteClaim{
		Pattern:    "GET /health",
		Handler:    "Server.health",
		Credential: "none",
	}, false)
	if err != nil {
		t.Fatalf("findZeroCorePath error = %v, want nil", err)
	}
	if len(chain) != 0 {
		t.Fatalf("chain = %q, want empty for a pure-local handler", strings.Join(chain, " -> "))
	}
}

// TestZeroCore_CensusUnresolvableHandlerFailsClosed pins the
// fail-closed contract: an unknown handler name is an error, never a
// silent pass. A census that skipped what it could not resolve could
// certify a route it never examined.
func TestZeroCore_CensusUnresolvableHandlerFailsClosed(t *testing.T) {
	t.Parallel()

	chain, err := findZeroCorePath(RouteClaim{
		Pattern:    "GET /api/v0/does-not-exist",
		Handler:    "Server.noSuchHandlerZeroCore",
		Credential: "shared-key",
	}, false)
	if err == nil {
		t.Fatalf("findZeroCorePath chain = %q, want an unresolvable-handler error", strings.Join(chain, " -> "))
	}
}

// TestZeroCore_AssertNoCorePathPassThrough pins pure-local handlers.
func TestZeroCore_AssertNoCorePathPassThrough(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /health", Handler: "Server.health", Credential: "none"},
		{Pattern: "POST /api/v0/service/report/compose", Handler: "Server.serveServiceReportComposeLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/collector-extraction-readiness", Handler: "Server.serveCollectorExtractionReadinessListLocal", Credential: "shared-key"},
		{Pattern: "GET /api/v0/collector-extraction-readiness/{family}", Handler: "Server.serveCollectorExtractionReadinessFamilyLocal", Credential: "shared-key"},
	})
}

// TestZeroCore_AWSRuntimeDriftClaim pins POST /api/v0/aws/runtime-drift/findings (#369).
func TestZeroCore_AWSRuntimeDriftClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/aws/runtime-drift/findings", Handler: "Server.serveAWSRuntimeDriftFindingsLocal", Credential: "shared-key"},
	})
}
