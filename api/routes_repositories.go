// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repository, catalog, CI/CD, documentation, package-registry, evidence,
// story, impact-packet, compare, and working-context route registration
// (formerly D4, W5 story/packet, gap-04 compare, and v0.9.20 working-context).

const (
	d4ServeGated      = "gated"
	storyServeGated   = "gated"
	packetServeGated  = "gated"
	compareServeGated = "gated"
)

// d4SlashSkip holds literal paths whose trailing-slash subtree would conflict
// with a wildcard sibling in Go 1.22+ ServeMux. Their slash spellings still
// resolve natively under the parent list-subtree registration.
var d4SlashSkip = map[string]bool{
	"GET /api/v0/documentation/findings/count":     true,
	"GET /api/v0/documentation/findings/inventory": true,
	"GET /api/v0/repositories/by-language":         true,
	"GET /api/v0/repositories/language-inventory":  true,
}

type d4Route struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var d4Wave = []d4Route{
	{Method: "GET", Path: "/api/v0/catalog", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/ci-cd/run-correlations", Family: "cicd", Serve: d4ServeGated, Fragment: "paths/cicd/routes.go"},
	{Method: "GET", Path: "/api/v0/ci-cd/run-correlations/count", Family: "cicd", Serve: d4ServeGated, Fragment: "paths/cicd/run_correlation_aggregate.go"},
	{Method: "GET", Path: "/api/v0/ci-cd/run-correlations/inventory", Family: "cicd", Serve: d4ServeGated, Fragment: "paths/cicd/run_correlation_aggregate.go"},
	{Method: "GET", Path: "/api/v0/cloud/resources", Family: "infra", Serve: d4ServeGated, Fragment: "paths/cloud/routes.go"},
	{Method: "GET", Path: "/api/v0/documentation/evidence-packets/{packet_id}/freshness", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation.go"},
	{Method: "GET", Path: "/api/v0/documentation/facts", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation.go"},
	{Method: "GET", Path: "/api/v0/documentation/findings", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation.go"},
	{Method: "GET", Path: "/api/v0/documentation/findings/count", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation_finding_aggregate.go"},
	{Method: "GET", Path: "/api/v0/documentation/findings/inventory", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation_finding_aggregate.go"},
	{Method: "GET", Path: "/api/v0/documentation/findings/{finding_id}/evidence-packet", Family: "documentation", Serve: d4ServeGated, Fragment: "paths/evidence/documentation.go"},
	{Method: "GET", Path: "/api/v0/ecosystem/overview", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/routes.go"},
	{Method: "GET", Path: "/api/v0/evidence/admission-decisions", Family: "evidence", Serve: d4ServeGated, Fragment: "paths/evidence/routes.go"},
	{Method: "GET", Path: "/api/v0/evidence/bundle", Family: "evidence", Serve: d4ServeGated, Fragment: "paths/evidence/bundle.go"},
	{Method: "GET", Path: "/api/v0/evidence/relationships/{resolved_id}", Family: "evidence", Serve: d4ServeGated, Fragment: "paths/evidence/routes.go"},
	{Method: "GET", Path: "/api/v0/infra/resources/count", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/resource_aggregate.go"},
	{Method: "GET", Path: "/api/v0/infra/resources/inventory", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/resource_aggregate.go"},
	{Method: "GET", Path: "/api/v0/investigation-workflows", Family: "investigation_workflows", Serve: d4ServeGated, Fragment: "paths/evidence/investigation_workflows.go"},
	{Method: "GET", Path: "/api/v0/investigations/deployable-unit/packet", Family: "evidence", Serve: d4ServeGated, Fragment: "paths/evidence/investigations.go"},
	{Method: "GET", Path: "/api/v0/package-registry/correlations", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry.go"},
	{Method: "GET", Path: "/api/v0/package-registry/dependencies", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry.go"},
	{Method: "GET", Path: "/api/v0/package-registry/dependency-chains", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry.go"},
	{Method: "GET", Path: "/api/v0/package-registry/packages", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry.go"},
	{Method: "GET", Path: "/api/v0/package-registry/packages/count", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry_aggregate.go"},
	{Method: "GET", Path: "/api/v0/package-registry/packages/inventory", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry_aggregate.go"},
	{Method: "GET", Path: "/api/v0/package-registry/versions", Family: "package_registry", Serve: d4ServeGated, Fragment: "paths/repository/package_registry.go"},
	{Method: "GET", Path: "/api/v0/query-playbooks", Family: "playbooks", Serve: d4ServeGated, Fragment: "paths/catalog/playbooks.go"},
	{Method: "GET", Path: "/api/v0/repositories", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/by-language", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/by-language/count", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/language-inventory", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/branches", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/branches.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/content", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/context", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/coverage", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/stats_and_coverage.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/freshness", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/freshness.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/stats", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/stats_and_coverage.go"},
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/tree", Family: "repositories", Serve: d4ServeGated, Fragment: "paths/repository/routes.go"},
	{Method: "POST", Path: "/api/v0/ecosystem/graph-summary", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/routes.go"},
	{Method: "POST", Path: "/api/v0/evidence/citations", Family: "evidence", Serve: d4ServeGated, Fragment: "paths/evidence/routes.go"},
	{Method: "POST", Path: "/api/v0/infra/relationships", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/routes.go"},
	{Method: "POST", Path: "/api/v0/infra/resources/search", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/routes.go"},
	{Method: "POST", Path: "/api/v0/investigation-workflows/resolve", Family: "investigation_workflows", Serve: d4ServeGated, Fragment: "paths/evidence/investigation_workflows.go"},
	{Method: "POST", Path: "/api/v0/query-playbooks/resolve", Family: "playbooks", Serve: d4ServeGated, Fragment: "paths/catalog/playbooks.go"},
	{Method: "POST", Path: "/api/v0/relationships/catalog", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/relationships.go"},
	{Method: "POST", Path: "/api/v0/relationships/edges", Family: "infra", Serve: d4ServeGated, Fragment: "paths/infrastructure/relationships.go"},
}

type storyRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var storyWave = []storyRoute{
	{Method: "GET", Path: "/api/v0/repositories/{repo_id}/story", Family: "repositories", Serve: storyServeGated, Fragment: "go/internal/query/openapi/paths/repository/routes.go"},
}

type packetRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var packetWave = []packetRoute{
	{Method: "GET", Path: "/api/v0/investigations/supply-chain/impact/packet", Family: "supply_chain", Serve: packetServeGated, Fragment: "go/internal/query/openapi/paths/evidence/investigations.go"},
}

type compareRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var compareWave = []compareRoute{
	{Method: "POST", Path: "/api/v0/compare/environments", Family: "compare", Serve: compareServeGated, Fragment: "go/internal/query/openapi/paths/status/compare.go"},
}

const repositoriesWorkingContextPath = "/api/v0/repositories/{repo_id}/working-context"

var v0920WorkingContextRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: repositoriesWorkingContextPath, Family: "repositories"},
}

// registerRepositoryRoutes mounts the core repository, catalog, documentation,
// package-registry, evidence, story, impact-packet, compare, and
// working-context routes.
func (s *Server) registerRepositoryRoutes(mux *http.ServeMux) {
	for _, entry := range d4Wave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.d4ReadGate(s.d4FamilyTerminal(entry)))
		mux.Handle(pattern, gated)
		if !d4SlashSkip[pattern] {
			mux.Handle(pattern+"/", gated)
		}
	}
	for _, entry := range storyWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.storyReadGate(http.HandlerFunc(s.serveRepositoriesStoryLocal)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range packetWave {
		pattern := entry.Method + " " + entry.Path
		terminal := s.waveComputeTerminal(entry.Method, entry.Path, http.NotFound,
			authorizePacketSharedKey, packetFamilyDenyMessage)
		gated := s.instrumented(viaNative, s.packetReadGate(http.HandlerFunc(terminal)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range compareWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.compareReadGate(s.compareWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	wcGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveRepositoriesWorkingContextLocal)))
	for _, entry := range v0920WorkingContextRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, wcGated)
		mux.Handle(pattern+"/", wcGated)
	}
}

func (s *Server) compareWaveTerminal(entry compareRoute) http.HandlerFunc {
	if entry.Path == compareEnvironmentsPath {
		return s.serveCompareEnvironmentsRouted
	}
	return http.NotFound
}

// serveRepositoriesWorkingContextLocal serves GET
// /api/v0/repositories/{repo_id}/working-context locally over the shared
// repositories library mux with needsDB=false (graph-only).
func (s *Server) serveRepositoriesWorkingContextLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, false)
}
