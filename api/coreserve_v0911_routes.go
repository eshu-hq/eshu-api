// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Epic #12229 and #12308 read routes mirrored at go/coreserve v0.9.11
// (parent fe7412f880ed): six read routes mounted behind existing
// compute lanes with zero new environment flags or PostgreSQL pools.
//
//   - GET /api/v0/repositories/{repo_id}/deployed-infrastructure
//     (#12222/#12368, trace_repo_to_infrastructure): rides
//     ESHU_API_REPOSITORIES_COMPUTE over s.repositoriesLibrary
//     (needsDB=true, graph + repositoriesread ContentReader).
//   - POST /api/v0/deployment-config/query (#12308,
//     listDeploymentConfigInventory): rides ESHU_API_REPOSITORIES_COMPUTE
//     over s.repositoriesLibrary (needsDB=true, needsGraph=true, graph +
//     repositoriesread pgdeployconfig / ContentReader).
//   - GET /api/v0/cloud/dns-records (#12224, list_dns_records) and
//     GET /api/v0/cloud/resources/summary (#12223/#12269): ride
//     ESHU_API_CLOUD_RESOURCES_COMPUTE (WaveLaneCloudResources) over
//     the shared dual-store cloud library mux (cloudread + Neo4j).
//   - GET /api/v0/terraform/providers and GET /api/v0/terraform/modules
//     (#12225/#12342, list_terraform_providers / list_terraform_modules):
//     ride ESHU_API_IAC_COMPUTE over s.findingsLibrary (needsDB=true,
//     needsGraph=false, findingsread Postgres catalog tables).
//
// Keeping these entries in their own table preserves the frozen D4,
// story, Wave 2, and W3 IaC wave tables untouched while participating
// in route_table.golden and spec_scope bijection proofs.

const (
	repositoriesDeployedInfraPath = "/api/v0/repositories/{repo_id}/deployed-infrastructure"
	deploymentConfigQueryPath     = "/api/v0/deployment-config/query"
	cloudDNSRecordsPath           = "/api/v0/cloud/dns-records"
	cloudResourcesSummaryPath     = "/api/v0/cloud/resources/summary"
	terraformProvidersPath        = "/api/v0/terraform/providers"
	terraformModulesPath          = "/api/v0/terraform/modules"
)

type v0911ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0911ReadRoutes = []v0911ReadRoute{
	{Method: http.MethodGet, Path: cloudDNSRecordsPath, Family: "infra"},
	{Method: http.MethodGet, Path: cloudResourcesSummaryPath, Family: "infra"},
	{Method: http.MethodPost, Path: deploymentConfigQueryPath, Family: "repositories"},
	{Method: http.MethodGet, Path: repositoriesDeployedInfraPath, Family: "repositories"},
	{Method: http.MethodGet, Path: terraformModulesPath, Family: "terraform"},
	{Method: http.MethodGet, Path: terraformProvidersPath, Family: "terraform"},
}

// registerV0911ReadRoutes mounts the epic #12229 read routes and #12308
// deployment-config query route (with trailing-slash twins) ahead of the
// /api/ catch-all fallback. The resources/summary slash twin is the one
// exception (the d4SlashSkip shape, api/d4_wave.go): at v0.9.24 the
// wildcard sibling GET /api/v0/cloud/resources/{id}/relationships
// (api/coreserve_v0924_routes.go) overlaps the summary slash subtree
// without subsuming it, which panics ServeMux registration. The summary
// slash spelling still terminates natively under the parent
// /cloud/resources/ list-subtree registration on the same cloud lane.
func (s *Server) registerV0911ReadRoutes(mux *http.ServeMux) {
	for _, entry := range v0911ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.requireAuthGate(s.v0911ReadTerminal(entry)))
		mux.Handle(pattern, gated)
		if entry.Path == cloudResourcesSummaryPath {
			continue
		}
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0911ReadTerminal(entry v0911ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case repositoriesDeployedInfraPath:
		return s.serveRepositoriesDeployedInfraRouted
	case deploymentConfigQueryPath:
		return s.serveRepositoriesDeploymentConfigRouted
	case cloudDNSRecordsPath, cloudResourcesSummaryPath:
		return s.waveComputeSwitch(
			mustWaveComputeLaneIndex(WaveLaneCloudResources),
			s.serveD4Terminated,
			authorizeD4SharedKey,
			d4FamilyDenyMessage,
		)
	case terraformProvidersPath, terraformModulesPath:
		return s.serveIaCTerraformCatalogRouted
	default:
		return s.serveD4Terminated
	}
}

func (s *Server) serveRepositoriesDeployedInfraRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesDeployedInfraLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

func (s *Server) serveRepositoriesDeployedInfraLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

func (s *Server) serveRepositoriesDeploymentConfigRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesDeploymentConfigLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

func (s *Server) serveRepositoriesDeploymentConfigLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

func (s *Server) serveIaCTerraformCatalogRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.IaC {
		s.serveIaCTerraformCatalogLocal(w, r)
		return
	}
	s.iacForward(w, r)
}

func (s *Server) serveIaCTerraformCatalogLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
