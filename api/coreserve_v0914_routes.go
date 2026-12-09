// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2A DevSecOps read routes mirrored at go/coreserve v0.9.14
// (parent 5bbb7e7a89bd, Refs eshu-hq/eshu#12415, #12417, #12418,
// eshu-hq/eshu-api#840): four security read routes mounted behind
// existing compute flags with zero new environment flags and zero new
// PostgreSQL pools:
//
//   - GET /api/v0/security/findings/summary (family "security"):
//     aggregates materialized CloudSecurityFinding nodes in Neo4j via
//     s.impactLibrary behind ESHU_API_IMPACT_COMPUTE with needsDB=false
//     (graph-only), matching GET /api/v0/security/findings.
//   - GET /api/v0/security/cve/{cve_id}/correlation (family "security"):
//     correlates one CVE across Postgres supply-chain stores and Neo4j
//     CloudSecurityFinding/ToxicCombinationFinding nodes via
//     s.supplyChainLibrary behind ESHU_API_SUPPLY_CHAIN_COMPUTE.
//   - GET /api/v0/security/posture (family "security"):
//     summarizes composite DevSecOps security posture across Postgres
//     supply-chain, hardcoded-secrets, and collector-readiness stores
//     plus Neo4j cloud findings/toxic hosts via s.supplyChainLibrary
//     behind ESHU_API_SUPPLY_CHAIN_COMPUTE.
//   - GET /api/v0/security/remediation/top-actions (family "security"):
//     ranks cross-domain remediation actions across Postgres impact
//     findings and hardcoded secrets plus Neo4j cloud findings/toxic
//     hosts via s.supplyChainLibrary behind ESHU_API_SUPPLY_CHAIN_COMPUTE.
//
// Keeping these entries in their own table preserves the frozen W5
// impactWave, D6 d6Wave, v0911ReadRoutes, v0912ReadRoutes, and
// v0913ReadRoutes tables untouched while participating in
// route_table.golden and spec_scope bijection proofs.

const (
	securityFindingsSummaryPath = "/api/v0/security/findings/summary"
	securityCVECorrelationPath  = "/api/v0/security/cve/{cve_id}/correlation"
	securityPosturePath         = "/api/v0/security/posture"
	securityRemediationTopPath  = "/api/v0/security/remediation/top-actions"
)

type v0914ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0914ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsSummaryPath, Family: "security"},
	{Method: http.MethodGet, Path: securityCVECorrelationPath, Family: "security"},
	{Method: http.MethodGet, Path: securityPosturePath, Family: "security"},
	{Method: http.MethodGet, Path: securityRemediationTopPath, Family: "security"},
}

// registerV0914ReadRoutes mounts the #12417/#12418 DevSecOps security
// read routes (each with its trailing-slash twin) ahead of the /api/
// catch-all fallback: findings/summary behind impactReadGate, and the
// three dual-store routes behind d6ReadGate.
func (s *Server) registerV0914ReadRoutes(mux *http.ServeMux) {
	for _, entry := range v0914ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		var gated http.Handler
		if entry.Path == securityFindingsSummaryPath {
			gated = s.instrumented(viaNative, s.impactReadGate(s.v0914ReadTerminal(entry)))
		} else {
			gated = s.instrumented(viaNative, s.d6ReadGate(s.v0914ReadTerminal(entry)))
		}
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0914ReadTerminal(entry v0914ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityFindingsSummaryPath:
		return s.serveSecurityFindingsSummaryRouted
	case securityCVECorrelationPath, securityPosturePath, securityRemediationTopPath:
		return s.serveSecuritySupplyChainRouted
	default:
		return s.serveD6Terminated
	}
}

func (s *Server) serveSecurityFindingsSummaryRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveSecurityFindingsSummaryLocal(w, r)
		return
	}
	s.serveImpactTerminated(w, r)
}

func (s *Server) serveSecurityFindingsSummaryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) serveSecuritySupplyChainRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSecuritySupplyChainLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

func (s *Server) serveSecuritySupplyChainLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainLocalAs(w, r, true, true)
}
