// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Cloud runtime-drift, DNS, resource-summary, deployment-config, and
// Terraform catalog route registration (formerly Wave-4 drift and
// coreserve v0.9.11 route files).

const driftServeGated = "gated"

type driftRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var driftWave = []driftRoute{
	{Method: "POST", Path: "/api/v0/cloud/runtime-drift/findings", Family: "iac", Serve: driftServeGated, Fragment: "go/internal/query/openapi/paths/cloud/runtime_drift.go"},
	{Method: "GET", Path: "/api/v0/investigations/drift/packet", Family: "evidence", Serve: driftServeGated, Fragment: "go/internal/query/openapi/paths/evidence/investigations.go"},
}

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

// registerCloudRoutes mounts cloud runtime-drift, cloud DNS/summary,
// deployed-infrastructure, deployment-config query, and Terraform catalog
// routes. The resources/summary route omits its trailing-slash twin to avoid
// a ServeMux conflict with /api/v0/cloud/resources/{id}/relationships.
func (s *Server) registerCloudRoutes(mux *http.ServeMux) {
	for _, entry := range driftWave {
		pattern := entry.Method + " " + entry.Path
		terminal := s.waveComputeTerminal(entry.Method, entry.Path, http.NotFound,
			authorizeDriftSharedKey, driftFamilyDenyMessage)
		gated := s.instrumented(viaNative, s.driftReadGate(http.HandlerFunc(terminal)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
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
		return s.serveRepositoriesDeployedInfraLocal
	case deploymentConfigQueryPath:
		return s.serveRepositoriesDeploymentConfigLocal
	case cloudDNSRecordsPath, cloudResourcesSummaryPath:
		return s.waveComputeSwitch(
			mustWaveComputeLaneIndex(WaveLaneCloudResources),
			authorizeD4SharedKey,
			d4FamilyDenyMessage,
		)
	case terraformProvidersPath, terraformModulesPath:
		return s.serveIaCTerraformCatalogLocal
	default:
		return s.serveD4Terminated
	}
}

func (s *Server) serveRepositoriesDeployedInfraLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

func (s *Server) serveRepositoriesDeploymentConfigLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

func (s *Server) serveIaCTerraformCatalogLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}
