// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Catalog, CLI-support, ask, service-intelligence, and G2 read route
// registration (formerly the Leaf B and G2 waves, eshu#9669).

const (
	leafbServeGated  = "wave-gated"
	leafbServePublic = "wave-public"
	leafbServeLanded = "landed"
	leafbServeFamily = "wave-family"
)

// leafbRoute describes one core catalog/ask/cli-support/auth-read entry.
type leafbRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var leafbWave = []leafbRoute{
	{Method: "GET", Path: "/api/v0/openapi.json", Family: "api_router", Serve: leafbServePublic, Fragment: "paths/status/routes.go"},
	{Method: "GET", Path: "/health", Family: "api_router", Serve: leafbServeLanded, Fragment: "<mux-health>"},
	{Method: "GET", Path: "/api/v0/docs", Family: "api_router", Serve: leafbServePublic, Fragment: "<doc-ui>"},
	{Method: "GET", Path: "/api/v0/redoc", Family: "api_router", Serve: leafbServePublic, Fragment: "<doc-ui>"},
	{Method: "GET", Path: "/api/v0/capabilities", Family: "capabilities", Serve: leafbServeGated, Fragment: "paths/catalog/capabilities.go"},
	{Method: "POST", Path: "/api/v0/answer-quality/score", Family: "cli_support", Serve: leafbServeGated, Fragment: "paths/cli/score.go"},
	{Method: "POST", Path: "/api/v0/investigation/packet/render", Family: "cli_support", Serve: leafbServeGated, Fragment: "paths/cli/render.go"},
	{Method: "POST", Path: "/api/v0/report/bundle/capture", Family: "cli_support", Serve: leafbServeGated, Fragment: "paths/cli/capture.go"},
	{Method: "POST", Path: "/api/v0/report/bundle/validate", Family: "cli_support", Serve: leafbServeGated, Fragment: "paths/cli/validate.go"},
	{Method: "POST", Path: "/api/v0/service/report/compose", Family: "cli_support", Serve: leafbServeGated, Fragment: "paths/cli/compose.go"},
	{Method: "POST", Path: "/api/v0/ask", Family: "ask", Serve: leafbServeGated, Fragment: "paths/search/ask.go"},
	{Method: "GET", Path: "/api/v0/services/{service_name}/intelligence-report", Family: "service_intel", Serve: leafbServeGated, Fragment: "paths/service/intelligence_report.go"},
	{Method: "GET", Path: "/api/v0/auth/providers", Family: "auth_providers", Serve: leafbServePublic, Fragment: "paths/auth/routes.go"},
	{Method: "GET", Path: "/api/v0/auth/sign-in-policy", Family: "sign_in_policy", Serve: leafbServePublic, Fragment: "paths/auth/sign_in_policy.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/sign-in-policy", Family: "sign_in_policy", Serve: leafbServeFamily, Fragment: "paths/auth/sign_in_policy.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/provider-configs", Family: "provider_config", Serve: leafbServeGated, Fragment: "paths/auth/admin_provider_configs.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/provider-configs/{provider_config_id}", Family: "provider_config", Serve: leafbServeGated, Fragment: "paths/auth/admin_provider_configs.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/provider-configs/{provider_config_id}/revisions", Family: "provider_config", Serve: leafbServeGated, Fragment: "paths/auth/admin_provider_configs.go"},
}

const g2ServeGated = "gated"

const (
	g2CollectorExtractionReadinessPath    = "/api/v0/collector-extraction-readiness"
	g2CollectorExtractionReadinessFamPath = "/api/v0/collector-extraction-readiness/{family}"
	g2FactSchemaVersionsPath              = "/api/v0/fact-schema-versions"
	g2FactSchemaVersionKindPath           = "/api/v0/fact-schema-versions/{fact_kind}"
	g2SurfaceInventoryPath                = "/api/v0/surface-inventory"
	g2VisualizationsDerivePath            = "/api/v0/visualizations/derive"
	g2RepositoryManifestDependenciesPath  = "/api/v0/repository/manifest-dependencies"
	rulePacksListPath                     = "/api/v0/rule-packs"
	rulePacksDetailPath                   = "/api/v0/rule-packs/{name}"
	rulePacksDiffPath                     = "/api/v0/rule-packs/diff"
)

// g2Route describes one extraction-readiness, schema, surface-inventory,
// visualization, or manifest-dependencies read entry.
type g2Route struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var g2Wave = []g2Route{
	{Method: "GET", Path: g2CollectorExtractionReadinessPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/status/collector_extraction_readiness.go"},
	{Method: "GET", Path: g2CollectorExtractionReadinessFamPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/status/collector_extraction_readiness.go"},
	{Method: "GET", Path: g2FactSchemaVersionsPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/status/fact_schema_version.go"},
	{Method: "GET", Path: g2FactSchemaVersionKindPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/status/fact_schema_version.go"},
	{Method: "GET", Path: g2SurfaceInventoryPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/catalog/surface_inventory.go"},
	{Method: "POST", Path: g2VisualizationsDerivePath, Family: "other", Serve: g2ServeGated, Fragment: "paths/evidence/visualization_packets.go"},
	{Method: "GET", Path: g2RepositoryManifestDependenciesPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/repository/manifest_dependencies.go"},
}

var rulePacksWave = []g2Route{
	{Method: "GET", Path: rulePacksListPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/catalog/rule_packs.go"},
	{Method: "GET", Path: rulePacksDetailPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/catalog/rule_packs.go"},
	{Method: "POST", Path: rulePacksDiffPath, Family: "other", Serve: g2ServeGated, Fragment: "paths/catalog/rule_packs.go"},
}

// registerCatalogRoutes mounts the gated catalog, CLI-support, ask,
// provider-config read, and G2 read routes, each with its trailing-slash twin.
func (s *Server) registerCatalogRoutes(mux *http.ServeMux) {
	for _, entry := range leafbWave {
		if entry.Serve != leafbServeGated {
			continue
		}
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG6Seam(pattern, s.leafbWaveGate(http.HandlerFunc(s.leafbWaveTerminal(entry)))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range g2Wave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.g2ReadGate(http.HandlerFunc(s.g2WaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range rulePacksWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.g2ReadGate(http.HandlerFunc(s.waveComputeTerminal(
			entry.Method, entry.Path, s.serveG2Terminated, authorizeG2SharedKey, g2FamilyDenyMessage,
		))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
