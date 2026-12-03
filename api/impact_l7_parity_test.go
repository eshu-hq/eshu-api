// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Impact L7 dual-pin differential parity (epic #69, census
// docs/decisions/impact-census.md L7): each flipped route's
// flag-ON answer must be byte-identical to the pinned
// coreserve library mux standalone and to the flag-OFF answer
// relayed from a core origin running that same mux, over the
// census valid bodies ({service_name} for both), the #425
// selection surface (evidence_detail/sections, direct_only,
// include_related_module_usage, max_depth) and the #419
// selector surface (workload_id, environment, limit),
// handler-invalid bodies, both Accept shapes, the trailing-
// slash spelling, and the v1 alias. The muxes run over an
// empty fake graph and a dead DB, so the handlers' store
// failure shapes answer byte for byte; shaped data parity is
// L8 live proof. Scoped cross-repo withholding shapes are
// proven by ON-relay vs OFF-relay equality: scoped callers
// relay core-judged in both flag states, so grant filtering
// (empty-grant, ungranted-repo 404, cross-repo suppression)
// stays core's bytes, never a local re-implementation.

import (
	"net/http"
	"testing"
)

var l7TraceDeploymentChainCase = l4RouteCase{
	route:  "trace-deployment-chain",
	path:   impactTraceDeploymentChainPath,
	v1Path: "/api/v1/impact/trace-deployment-chain",
	valid:  `{"service_name":"payments"}`,
	inputs: l4Inputs(impactTraceDeploymentChainPath, "/api/v1/impact/trace-deployment-chain",
		`{"service_name":"payments"}`, []l4ParityInput{
			{"workload handle", impactTraceDeploymentChainPath, `{"service_name":"workload:api-svc"}`, ""},
			{"direct only", impactTraceDeploymentChainPath, `{"service_name":"payments","direct_only":true}`, ""},
			{"related module usage", impactTraceDeploymentChainPath, `{"service_name":"payments","include_related_module_usage":true}`, ""},
			{"max depth", impactTraceDeploymentChainPath, `{"service_name":"payments","direct_only":false,"max_depth":25}`, ""},
			{"selection summary", impactTraceDeploymentChainPath, `{"service_name":"payments","evidence_detail":"summary"}`, ""},
			{"selection sections", impactTraceDeploymentChainPath, `{"service_name":"payments","sections":["deployment_sources","live_runtime"]}`, ""},
			{"selection invalid detail", impactTraceDeploymentChainPath, `{"service_name":"payments","evidence_detail":"banana"}`, ""},
			{"selection unknown section", impactTraceDeploymentChainPath, `{"service_name":"payments","sections":["banana"]}`, ""},
			{"missing service", impactTraceDeploymentChainPath, `{"direct_only":true}`, ""},
		}),
}

func TestImpactL7TraceDeploymentChainParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l7TraceDeploymentChainCase, true)
}

func TestImpactL7TraceDeploymentChainScopedRelayEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l7TraceDeploymentChainCase)
}

// TestZeroCore_ImpactL7TraceDeploymentChainClaim is the
// static zero-core half for #425.
func TestZeroCore_ImpactL7TraceDeploymentChainClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/trace-deployment-chain", Handler: "Server.serveImpactTraceDeploymentChainLocal", Credential: "shared-key"},
	})
}

var l7DeploymentConfigInfluenceCase = l4RouteCase{
	route:  "deployment-config-influence",
	path:   impactDeploymentConfigInfluencePath,
	v1Path: "/api/v1/impact/deployment-config-influence",
	valid:  `{"service_name":"payments"}`,
	inputs: l4Inputs(impactDeploymentConfigInfluencePath, "/api/v1/impact/deployment-config-influence",
		`{"service_name":"payments"}`, []l4ParityInput{
			{"workload handle", impactDeploymentConfigInfluencePath, `{"service_name":"workload:api-svc"}`, ""},
			{"workload id selector", impactDeploymentConfigInfluencePath, `{"workload_id":"wl_1"}`, ""},
			{"environment filter", impactDeploymentConfigInfluencePath, `{"service_name":"payments","environment":"prod"}`, ""},
			{"limit", impactDeploymentConfigInfluencePath, `{"service_name":"payments","limit":5}`, ""},
			{"missing selector", impactDeploymentConfigInfluencePath, `{"environment":"prod"}`, ""},
		}),
}

func TestImpactL7DeploymentConfigInfluenceParity(t *testing.T) {
	t.Parallel()
	runQuartetDualDifferential(t, l7DeploymentConfigInfluenceCase, true)
}

func TestImpactL7DeploymentConfigInfluenceScopedRelayEquality(t *testing.T) {
	t.Parallel()
	runL4ScopedRelayEquality(t, l7DeploymentConfigInfluenceCase)
}

// TestZeroCore_ImpactL7DeploymentConfigInfluenceClaim is the
// static zero-core half for #419.
func TestZeroCore_ImpactL7DeploymentConfigInfluenceClaim(t *testing.T) {
	t.Parallel()

	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "POST /api/v0/impact/deployment-config-influence", Handler: "Server.serveImpactDeploymentConfigInfluenceLocal", Credential: "shared-key"},
	})
}

// TestImpactL7DeadDBShapes proves both routes answer through
// the local lane (never a mux 404, never core) over the dead
// DB: the workload selector reaches the empty fake graph
// first and the handlers render their not-found/failure
// verdicts locally.
func TestImpactL7DeadDBShapes(t *testing.T) {
	t.Parallel()
	_, handler, core, counter := impactQuartetServer(t,
		impactBlastMux(t, deadImpactDB(t), testQueryRunner(t, &fakeGraphSessions{})))
	for _, tc := range []struct{ route, path string }{
		{"trace-deployment-chain", impactTraceDeploymentChainPath},
		{"deployment-config-influence", impactDeploymentConfigInfluencePath},
	} {
		rec := serveBlastIdentical(handler, tc.path, `{"service_name":"payments"}`, "")
		if rec.Code == http.StatusNotFound {
			t.Errorf("%s = 404 %q, want the handler verdict locally", tc.route, rec.Body.String())
		}
		if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound && rec.Code < 500 {
			t.Errorf("%s = %d %q, want the handler's empty-graph verdict", tc.route, rec.Code, rec.Body.String())
		}
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
	counter.AssertZero(t, "impact l7 dead-DB shapes")
}
