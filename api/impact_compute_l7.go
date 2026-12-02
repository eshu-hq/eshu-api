// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Impact L7 dual-pin pair (epic #69, census
// docs/decisions/impact-census.md L7): #425
// trace-deployment-chain and #419 deployment-config-influence
// flip together, last, behind the same flag and selector as
// the pilot, L4, and L5 leaves (api/impact_compute.go). Both
// routes keep the pilot's two-branch shape — OFF is the
// untouched core forward, ON is serveImpactLocalAs over the
// library mux — and both are hybrid legs, so both ride the
// dbReady gate over the impact reader (internal/impactread,
// whose L7 grant rows cover the pair's fact-table, live/ECS,
// and TraceContext/Entity closure) beside the graphReady gate.
// The pair flips together because both ride the same
// DeploymentTraceContext backend (pin
// family_impact_trace_deployment.go): #425 additionally reads
// the live pod-template and ECS stores; #419 has no live/ECS
// leg. Scoped-token callers keep relaying through the wave
// gate, so cross-repo withholding stays core-judged on the
// relay in both flag states.

const (
	// impactTraceDeploymentChainPath is #425 (hybrid +
	// Entity dual-pin + live/ECS).
	impactTraceDeploymentChainPath = "/api/v0/impact/trace-deployment-chain"
	// impactDeploymentConfigInfluencePath is #419 (hybrid +
	// Entity dual-pin, no live/ECS).
	impactDeploymentConfigInfluencePath = "/api/v0/impact/deployment-config-influence"
)

// serveImpactTraceDeploymentChainRouted is the #425 flag switch.
func (s *Server) serveImpactTraceDeploymentChainRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactTraceDeploymentChainLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactTraceDeploymentChainLocal terminates one
// shared-key trace-deployment-chain POST locally with zero
// core contact, behind the dbReady gate.
func (s *Server) serveImpactTraceDeploymentChainLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}

// serveImpactDeploymentConfigInfluenceRouted is the #419 flag
// switch.
func (s *Server) serveImpactDeploymentConfigInfluenceRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactDeploymentConfigInfluenceLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

// serveImpactDeploymentConfigInfluenceLocal terminates one
// shared-key deployment-config-influence POST locally with
// zero core contact, behind the dbReady gate.
func (s *Server) serveImpactDeploymentConfigInfluenceLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}
