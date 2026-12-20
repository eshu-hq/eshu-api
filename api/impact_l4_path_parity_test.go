// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L4 path-probe pair parity (#422 explain-dependency-
// path, #427 trace-resource-to-code): same dual differential
// as api/impact_l4_parity_test.go. Both handlers resolve
// anchors through the PathProbe over the same GraphQuery
// (RunSingle no-row = nil, nil), so over the empty fake graph
// the valid bodies answer the handlers' real unresolved-anchor
// shapes (P1: #422 handler-404, #427 200) — parity asserts the
// bytes, and the mux-404 text distinguishes a handler verdict
// from an unmounted route. Scoped 404 shapes (ungranted
// endpoint) ride the scoped relay leg: core judges them in
// both flag states.

import (
	"net/http"
	"strings"
	"testing"
)

var l4ExplainCase = l4RouteCase{
	route:  "explain-dependency-path",
	path:   impactExplainDependencyPath,
	v1Path: "/api/v1/impact/explain-dependency-path",
	valid:  `{"source":"repo_a","target":"repo_b"}`,
	inputs: l4Inputs(impactExplainDependencyPath, "/api/v1/impact/explain-dependency-path",
		`{"source":"repo_a","target":"repo_b"}`, []l4ParityInput{
			{"identical endpoints", impactExplainDependencyPath, `{"source":"repo_a","target":"repo_a"}`, ""},
			{"missing target", impactExplainDependencyPath, `{"source":"repo_a"}`, ""},
			{"missing source", impactExplainDependencyPath, `{"target":"repo_b"}`, ""},
			{"empty source", impactExplainDependencyPath, `{"source":"","target":"repo_b"}`, ""},
		}),
}

var l4TraceResourceCase = l4RouteCase{
	route:  "trace-resource-to-code",
	path:   impactTraceResourceToCodePath,
	v1Path: "/api/v1/impact/trace-resource-to-code",
	valid:  `{"start":"res_1"}`,
	inputs: l4Inputs(impactTraceResourceToCodePath, "/api/v1/impact/trace-resource-to-code",
		`{"start":"res_1"}`, []l4ParityInput{
			{"missing start", impactTraceResourceToCodePath, `{"resource_id":"res_1"}`, ""},
			{"empty start", impactTraceResourceToCodePath, `{"start":""}`, ""},
		}),
}

func TestImpactL4ExplainDependencyPathParity(t *testing.T) {
	t.Parallel()
	runL4DualDifferential(t, l4ExplainCase)
	rec := serveL4Valid(t, l4ExplainCase)
	if strings.Contains(rec.Body.String(), "404 page not found") {
		t.Errorf("valid explain-dependency-path = mux 404, route not served locally")
	}
	t.Logf("valid explain-dependency-path (empty graph) = %d (handler unresolved-anchor shape)", rec.Code)
}

func TestImpactL4TraceResourceToCodeParity(t *testing.T) {
	t.Parallel()
	runL4DualDifferential(t, l4TraceResourceCase)
	rec := serveL4Valid(t, l4TraceResourceCase)
	if rec.Code != http.StatusOK {
		t.Errorf("valid trace-resource-to-code = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
}

func TestImpactL4PathForeignCredentialEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l4ExplainCase)
	runL4ScopedRelayEquality(t, l4TraceResourceCase)
}

// TestZeroCore_ImpactL4PathPairClaim is the static zero-core
// half for the path-probe pair.
func TestZeroCore_ImpactL4PathPairClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/explain-dependency-path", Handler: "Server.serveImpactExplainDependencyPathLocal", Credential: "shared-key"},
		{Pattern: "POST /api/v0/impact/trace-resource-to-code", Handler: "Server.serveImpactTraceResourceToCodeLocal", Credential: "shared-key"},
	})
}
