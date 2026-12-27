// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code graph, dead-code, divergence, and relationship route registration
// (formerly the G-a, dead-code, divergence, and G-b waves, eshu#9669).

const (
	codeGraphServeGated      = "gated"
	deadCodeServeGated       = "gated"
	codeDivergenceServeGated = "gated"
	relationshipServeGated   = "gated"
)

type codeGraphRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeGraphWave = []codeGraphRoute{
	{Method: "POST", Path: "/api/v0/code/call-chain", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
	{Method: "POST", Path: "/api/v0/code/call-chain/compare", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
	{Method: "POST", Path: "/api/v0/code/call-graph/metrics", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "go/internal/query/openapi/paths/code/symbols.go"},
	{Method: "POST", Path: "/api/v0/code/routes/callers", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "go/internal/query/openapi/paths/code/route_to_caller.go"},
}

var codeGraphHostedWave = []codeGraphRoute{
	{Method: "POST", Path: "/api/v0/code/detect-changes", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "openapi/paths/code/codegraph.go"},
	{Method: "POST", Path: "/api/v0/code/repo-map", Family: "code_graph", Serve: codeGraphServeGated, Fragment: "openapi/paths/code/codegraph.go"},
}

type deadCodeRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var deadCodeWave = []deadCodeRoute{
	{Method: "POST", Path: "/api/v0/code/dead-code", Family: "code_dead_code", Serve: deadCodeServeGated, Fragment: "go/internal/query/openapi/paths/code/dead/scan.go"},
	{Method: "POST", Path: "/api/v0/code/dead-code/cross-repo", Family: "code_dead_code", Serve: deadCodeServeGated, Fragment: "go/internal/query/openapi/paths/code/dead/cross_repo.go"},
	{Method: "POST", Path: "/api/v0/code/dead-code/investigate", Family: "code_dead_code", Serve: deadCodeServeGated, Fragment: "go/internal/query/openapi/paths/code/dead/investigation.go"},
}

type codeDivergenceRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeDivergenceWave = []codeDivergenceRoute{
	{Method: "POST", Path: "/api/v0/code/divergence/findings", Family: "code_divergence", Serve: codeDivergenceServeGated, Fragment: "go/internal/query/openapi/paths/code/divergence.go"},
	{Method: "POST", Path: "/api/v0/code/divergence/investigate", Family: "code_divergence", Serve: codeDivergenceServeGated, Fragment: "go/internal/query/openapi/paths/code/divergence.go"},
	{Method: "POST", Path: "/api/v0/code/divergence/report", Family: "code_divergence", Serve: codeDivergenceServeGated, Fragment: "go/internal/query/openapi/paths/code/divergence.go"},
}

type relationshipRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var relationshipWave = []relationshipRoute{
	{Method: "POST", Path: "/api/v0/code/relationships", Family: "code_relationships", Serve: relationshipServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
	{Method: "POST", Path: "/api/v0/code/relationships/story", Family: "code_relationships", Serve: relationshipServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
}

// registerCodeRoutes mounts code-graph, dead-code, code-divergence, and
// code-relationship routes, each with its trailing-slash twin.
func (s *Server) registerCodeRoutes(mux *http.ServeMux) {
	for _, entry := range codeGraphWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeGraphReadGate(s.codeGraphWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeGraphHostedWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeGraphReadGate(s.codeGraphHostedWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range deadCodeWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.deadCodeReadGate(s.deadCodeWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeDivergenceWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeDivergenceReadGate(s.codeDivergenceWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range relationshipWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.relationshipReadGate(s.relationshipWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) codeGraphWaveTerminal(entry codeGraphRoute) http.HandlerFunc {
	switch entry.Path {
	case codeCallChainPath:
		return s.serveCodeCallChainLocal
	case codeCallGraphMetricsPath:
		return s.serveCodeCallGraphMetricsLocal
	case codeCallChainComparePath:
		return s.serveCodeCallChainCompareLocal
	case codeRouteCallersPath:
		return s.serveCodeRouteCallersLocal
	default:
		return http.NotFound
	}
}

func (s *Server) codeGraphHostedWaveTerminal(entry codeGraphRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDetectChangesPath:
		return s.serveCodeDetectChangesLocal
	case codeRepoMapPath:
		return s.serveCodeRepoMapLocal
	default:
		return http.NotFound
	}
}

func (s *Server) deadCodeWaveTerminal(entry deadCodeRoute) http.HandlerFunc {
	switch entry.Path {
	case deadCodeComputePath:
		return s.serveDeadCodeLocal
	case deadCodeCrossRepoComputePath:
		return s.serveDeadCodeCrossRepoLocal
	case deadCodeInvestigateComputePath:
		return s.serveDeadCodeInvestigateLocal
	default:
		return http.NotFound
	}
}

func (s *Server) codeDivergenceWaveTerminal(entry codeDivergenceRoute) http.HandlerFunc {
	switch entry.Path {
	case codeDivergenceReportLanePath:
		return s.serveCodeDivergenceReportLocal
	case codeDivergenceFindingsLanePath:
		return s.serveCodeDivergenceFindingsLocal
	case codeDivergenceInvestigateLanePath:
		return s.serveCodeDivergenceInvestigateLocal
	default:
		return s.serveCodeDivergenceTerminated
	}
}

func (s *Server) relationshipWaveTerminal(entry relationshipRoute) http.HandlerFunc {
	switch entry.Path {
	case codeRelationshipsPath:
		return s.serveCodeRelationshipsLocal
	case codeRelationshipStoryPath:
		return s.serveCodeRelationshipStoryLocal
	default:
		return http.NotFound
	}
}
