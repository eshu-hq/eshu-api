// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Entity, workload, service, narrow-correlation, and component-extension route
// registration (formerly the W5 entity, W8b-narrow, and Wave-1b compext waves).

const (
	entityServeGated     = "gated"
	entityServeRelayHold = "relay_hold"
	w8bNarrowServeGated  = "gated"
	compextServeGated    = "gated"
)

type entityRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var entityWave = []entityRoute{
	{Method: "POST", Path: "/api/v0/entities/resolve", Family: "entities", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/entities/{entity_id}/context", Family: "entities", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/workloads/{workload_id}/context", Family: "workloads", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/workloads/{workload_id}/story", Family: "workloads", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/services/{service_name}/context", Family: "service_intel", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/services/{service_name}/story", Family: "service_intel", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/story.go"},
	{Method: "GET", Path: "/api/v0/services/{service_name}/api-surface/endpoints", Family: "service_intel", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/services/{service_name}/downstream-consumers", Family: "service_intel", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
	{Method: "GET", Path: "/api/v0/investigations/services/{service_name}", Family: "service_intel", Serve: entityServeGated, Fragment: "go/internal/query/openapi/paths/search/entities.go"},
}

type w8bNarrowRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var w8bNarrowWave = []w8bNarrowRoute{
	{Method: "GET", Path: "/api/v0/kubernetes/correlations", Family: "kubernetes", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/infrastructure/kubernetes.go"},
	{Method: "GET", Path: "/api/v0/observability/coverage/correlations", Family: "observability", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/infrastructure/observability_coverage.go"},
	{Method: "GET", Path: "/api/v0/work-items/evidence", Family: "work_items", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/evidence/work_item.go"},
	{Method: "GET", Path: "/api/v0/semantic/code-hints", Family: "semantic", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/semantic_evidence.go"},
	{Method: "GET", Path: "/api/v0/semantic/documentation-observations", Family: "semantic", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/semantic_evidence.go"},
	{Method: "GET", Path: "/api/v0/dependencies", Family: "dependencies", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/repository/dependencies.go"},
	{Method: "GET", Path: "/api/v0/graph/entities", Family: "graph_entities", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/search/graph_entities.go"},
	{Method: "GET", Path: "/api/v0/images", Family: "images", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/supply/chain/images.go"},
	{Method: "GET", Path: "/api/v0/images/tag-history", Family: "images", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/supply/chain/tag_history.go"},
	{Method: "GET", Path: "/api/v0/incidents/{incident_id}/context", Family: "incidents", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/evidence/incident_context.go"},
	{Method: "POST", Path: "/api/v0/runtime-declarations/query", Family: "runtime_declarations", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/repository/runtime_declarations.go"},
	{Method: "GET", Path: "/api/v0/cloud/inventory", Family: "cloud_inventory", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/cloud/inventory.go"},
	{Method: "GET", Path: "/api/v0/cloud/ssm-host-inventory", Family: "cloud_inventory", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/cloud/ssm_host_inventory.go"},
	{Method: "GET", Path: "/api/v0/service-catalog/correlations", Family: "service_catalog", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/service/catalog.go"},
	{Method: "GET", Path: "/api/v0/codeowners/ownership", Family: "codeowners", Serve: w8bNarrowServeGated, Fragment: "go/internal/query/openapi/paths/code/owners.go"},
}

type compextRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var compextWave = []compextRoute{
	{Method: "GET", Path: "/api/v0/component-extensions", Family: "other", Serve: compextServeGated, Fragment: "go/internal/query/openapi/paths/catalog/component_extensions.go"},
	{Method: "GET", Path: "/api/v0/component-extensions/{component_id}/diagnostics", Family: "other", Serve: compextServeGated, Fragment: "go/internal/query/openapi/paths/catalog/component_extensions.go"},
}

// registerServiceRoutes mounts entity, workload, service, narrow-correlation,
// and component-extension routes, each with its trailing-slash twin.
func (s *Server) registerServiceRoutes(mux *http.ServeMux) {
	for _, entry := range entityWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.entityReadGate(http.HandlerFunc(s.entityWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range w8bNarrowWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.w8bNarrowReadGate(http.HandlerFunc(s.w8bNarrowWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range compextWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.compextReadGate(http.HandlerFunc(s.compextWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
