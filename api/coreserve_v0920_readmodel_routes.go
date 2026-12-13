// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Migration 497 current-state read-model routes mirrored at go/coreserve
// v0.9.20 (parent 0b4b268b930b, Refs eshu-hq/eshu#12257, #12258, #12259):
// five bounded GETs mounted behind the existing supply-chain and CI/CD
// compute flags with zero new environment flags and zero new PostgreSQL
// pools:
//
//   - GET /api/v0/supply-chain/sbom-components,
//     GET /api/v0/supply-chain/code-scanning/alerts, and
//     GET /api/v0/supply-chain/secret-scanning/alerts (family
//     "supply_chain"): keyset pages over sbom_components_current and
//     security_scanning_alerts_current, served by coreserve's
//     supply/readmodel handler on s.supplyChainLibrary behind
//     ESHU_API_SUPPLY_CHAIN_COMPUTE and d6ReadGate. The store is
//     PostgreSQL-backed, so the lane answers its local 503 until the
//     boot reports the supplyread reader pool ready. Secret scanning
//     rows are metadata only (metadata_only: true): the table holds no
//     raw secret, snippet, SARIF message, or comment column.
//   - GET /api/v0/ci-cd/runs and GET /api/v0/ci-cd/deployments (family
//     "cicd"): keyset pages over cicd_runs_current and
//     cicd_deployments_current, served by coreserve's cicd handler on
//     s.cicd.library behind ESHU_API_CICD_COMPUTE and d4ReadGate, with
//     the same not-ready local 503 as the run-correlation routes.
//
// Keeping these entries in their own tables leaves the frozen D4 and D6
// wave tables untouched while participating in route_table.golden and
// spec_scope bijection proofs.

const (
	supplyChainSBOMComponentsPath       = "/api/v0/supply-chain/sbom-components"
	supplyChainCodeScanningAlertsPath   = "/api/v0/supply-chain/code-scanning/alerts"
	supplyChainSecretScanningAlertsPath = "/api/v0/supply-chain/secret-scanning/alerts"
	cicdRunsPath                        = "/api/v0/ci-cd/runs"
	cicdDeploymentsPath                 = "/api/v0/ci-cd/deployments"
)

var v0920SupplyChainReadModelRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: supplyChainSBOMComponentsPath, Family: "supply_chain"},
	{Method: http.MethodGet, Path: supplyChainCodeScanningAlertsPath, Family: "supply_chain"},
	{Method: http.MethodGet, Path: supplyChainSecretScanningAlertsPath, Family: "supply_chain"},
}

var v0920CICDReadModelRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: cicdRunsPath, Family: "cicd"},
	{Method: http.MethodGet, Path: cicdDeploymentsPath, Family: "cicd"},
}

// registerV0920ReadModelRoutes mounts the three supply-chain read-model
// routes (ESHU_API_SUPPLY_CHAIN_COMPUTE / d6ReadGate) and the two CI/CD
// read-model routes (ESHU_API_CICD_COMPUTE / d4ReadGate), each with its
// trailing-slash twin, ahead of the /api/ catch-all fallback.
func (s *Server) registerV0920ReadModelRoutes(mux *http.ServeMux) {
	supplyGated := s.instrumented(viaNative, s.d6ReadGate(http.HandlerFunc(s.serveSupplyChainReadModelRouted)))
	for _, entry := range v0920SupplyChainReadModelRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, supplyGated)
		mux.Handle(pattern+"/", supplyGated)
	}
	cicdGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveCICDRouted)))
	for _, entry := range v0920CICDReadModelRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, cicdGated)
		mux.Handle(pattern+"/", cicdGated)
	}
}

// serveSupplyChainReadModelRouted is the flag switch for the three
// store-backed read-model routes: OFF serves the terminated reader; ON
// serves the local lane behind the store-ready gate.
func (s *Server) serveSupplyChainReadModelRouted(w http.ResponseWriter, r *http.Request) {
	if s.supplyChainCompute {
		s.serveSupplyChainReadModelLocal(w, r)
		return
	}
	s.serveD6Terminated(w, r)
}

// serveSupplyChainReadModelLocal terminates one shared-key read-model GET
// locally with zero core contact.
func (s *Server) serveSupplyChainReadModelLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainLocalAs(w, r, true, true)
}
