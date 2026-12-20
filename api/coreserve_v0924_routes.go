// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Cloud read routes mirrored at go/coreserve v0.9.24 (parent
// 2d6bff996b37, eshu#13059, #13061, #13062): three read routes mounted
// behind existing compute lanes with zero new environment flags and
// zero new PostgreSQL pools:
//
//   - GET /api/v0/cloud/resource-types (#13059, family "infra"): the
//     supported cloud resource-type catalog merged with observed
//     active counts, riding ESHU_API_CLOUD_RESOURCES_COMPUTE
//     (WaveLaneCloudResources) over the shared dual-store cloud
//     library mux (cloudread + Neo4j), like the v0.9.11 DNS-records
//     and resources/summary routes. The Postgres leg joins
//     graph_node_owner to fact_records on domain_family='cloud_infra'
//     (resource_types_store.go, censused in internal/cloudread).
//   - GET /api/v0/cloud/resources/{id}/relationships (#13062, family
//     "infra"): bounded relationship traversal from one cloud
//     resource, on the same WaveLaneCloudResources dual-store mux.
//   - GET /api/v0/cloud/security-groups/rules (#13061, family
//     "security", never "cloud"): structured security-group rules from
//     materialized graph nodes via s.impactLibrary behind
//     ESHU_API_IMPACT_COMPUTE with needsDB=false (graph-only,
//     security.Handler on the impact lane, like the v0.9.14
//     findings/summary route).
//
// Keeping these entries in their own table preserves the frozen D4,
// v0911, and v0914-v0922 tables untouched while participating in
// route_table.golden and spec_scope bijection proofs.

const (
	cloudResourceTypesPath         = "/api/v0/cloud/resource-types"
	cloudResourceRelationshipsPath = "/api/v0/cloud/resources/{id}/relationships"
	cloudSecurityGroupRulesPath    = "/api/v0/cloud/security-groups/rules"
)

var v0924ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: cloudResourceTypesPath, Family: "infra"},
	{Method: http.MethodGet, Path: cloudResourceRelationshipsPath, Family: "infra"},
	{Method: http.MethodGet, Path: cloudSecurityGroupRulesPath, Family: "security"},
}

// v0924ReadSpecKeys claims the three GET paths for the D5
// reverse-wiring proof (api/d5_wiring_test.go).
var v0924ReadSpecKeys = []string{
	cloudResourceTypesPath,
	cloudResourceRelationshipsPath,
	cloudSecurityGroupRulesPath,
}

// registerV0924ReadRoutes mounts the v0.9.24 cloud read routes (each
// with its trailing-slash twin) ahead of the /api/ catch-all fallback:
// resource-types and relationships behind the cloud-resources wave
// gate, security-group rules behind impactReadGate.
func (s *Server) registerV0924ReadRoutes(mux *http.ServeMux) {
	for _, entry := range v0924ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		var gated http.Handler
		if entry.Path == cloudSecurityGroupRulesPath {
			gated = s.instrumented(viaNative, s.impactReadGate(s.v0924ReadTerminal(entry)))
		} else {
			gated = s.instrumented(viaNative, s.requireAuthGate(s.v0924ReadTerminal(entry)))
		}
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0924ReadTerminal(entry v0914ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case cloudResourceTypesPath, cloudResourceRelationshipsPath:
		return s.waveComputeSwitch(
			mustWaveComputeLaneIndex(WaveLaneCloudResources),
			s.serveD4Terminated,
			authorizeD4SharedKey,
			d4FamilyDenyMessage,
		)
	case cloudSecurityGroupRulesPath:
		return s.serveSecurityGroupRulesRouted
	default:
		return s.serveD4Terminated
	}
}

// serveSecurityGroupRulesRouted is the flag switch: OFF answers the
// impact terminated 503; ON serves the impact library graph-only
// (needsDB=false), matching the Neo4j-only security-group rules read.
func (s *Server) serveSecurityGroupRulesRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactLocalAs(w, r, true, false)
		return
	}
	s.serveImpactTerminated(w, r)
}
