// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code scan, investigation, secrets, cypher, language-query, and search route
// registration (formerly the W6b, W6c, W6d, and W4 code waves, eshu#9669).

const (
	codeScanServeGated          = "gated"
	codeInvestigationServeGated = "gated"
	codeSecretsServeGated       = "gated"
	codeCypherServeGated        = "gated"
	codeLanguageServeGated      = "gated"
	codeSearchServeGated        = "gated"
)

type codeScanRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeScanWave = []codeScanRoute{
	{Method: "POST", Path: "/api/v0/code/complexity", Family: "code_scan", Serve: codeScanServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
	{Method: "POST", Path: "/api/v0/code/quality/inspect", Family: "code_scan", Serve: codeScanServeGated, Fragment: "go/internal/query/openapi/paths/code/quality.go"},
	{Method: "POST", Path: "/api/v0/code/imports/investigate", Family: "code_scan", Serve: codeScanServeGated, Fragment: "go/internal/query/openapi/paths/code/symbols.go"},
	{Method: "POST", Path: "/api/v0/code/bundles", Family: "code_scan", Serve: codeScanServeGated, Fragment: "go/internal/query/openapi/paths/code/graph.go"},
}

type codeInvestigationRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeInvestigationWave = []codeInvestigationRoute{
	{Method: "POST", Path: "/api/v0/code/structure/inventory", Family: "code_investigation", Serve: codeInvestigationServeGated, Fragment: "go/internal/query/openapi/paths/code/symbols.go"},
	{Method: "POST", Path: "/api/v0/code/topics/investigate", Family: "code_investigation", Serve: codeInvestigationServeGated, Fragment: "go/internal/query/openapi/paths/code/symbols.go"},
}

type codeSecretsRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeSecretsWave = []codeSecretsRoute{
	{Method: "POST", Path: "/api/v0/code/security/secrets/investigate", Family: "code_secrets", Serve: codeSecretsServeGated, Fragment: "go/internal/query/openapi/paths/code/security.go"},
}

type codeCypherRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeCypherWave = []codeCypherRoute{
	{Method: "POST", Path: "/api/v0/code/cypher", Family: "code_cypher", Serve: codeCypherServeGated, Fragment: "go/internal/query/openapi/paths/code/graph.go"},
	{Method: "POST", Path: "/api/v0/code/visualize", Family: "code_cypher", Serve: codeCypherServeGated, Fragment: "go/internal/query/openapi/paths/code/graph.go"},
}

type codeLanguageRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeLanguageWave = []codeLanguageRoute{
	{Method: "POST", Path: "/api/v0/code/language-query", Family: "code_language", Serve: codeLanguageServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
}

type codeSearchRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeSearchWave = []codeSearchRoute{
	{Method: "POST", Path: "/api/v0/code/search", Family: "code_search", Serve: codeSearchServeGated, Fragment: "go/internal/query/openapi/paths/code/routes.go"},
	{Method: "POST", Path: "/api/v0/code/symbols/search", Family: "code_search", Serve: codeSearchServeGated, Fragment: "go/internal/query/openapi/paths/code/symbols.go"},
}

// registerCodeAnalysisRoutes mounts code scan, investigation, secrets, cypher,
// language-query, and search routes, each with its trailing-slash twin.
func (s *Server) registerCodeAnalysisRoutes(mux *http.ServeMux) {
	for _, entry := range codeScanWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeScanReadGate(s.codeScanWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeInvestigationWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeInvestigationReadGate(s.codeInvestigationWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeSecretsWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeSecretsReadGate(http.HandlerFunc(s.serveCodeSecretsLocal)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeCypherWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeCypherReadGate(http.HandlerFunc(s.codeCypherWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeLanguageWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeLanguageReadGate(http.HandlerFunc(s.serveCodeLanguageQueryLocal)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range codeSearchWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeSearchReadGate(s.codeSearchWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) codeScanWaveTerminal(entry codeScanRoute) http.HandlerFunc {
	switch entry.Path {
	case codeBundlesPath:
		return s.serveCodeBundlesLocal
	case codeComplexityPath:
		return s.serveCodeComplexityLocal
	case codeQualityInspectPath:
		return s.serveCodeQualityInspectLocal
	case codeImportsInvestigatePath:
		return s.serveCodeImportsInvestigateLocal
	default:
		return http.NotFound
	}
}

func (s *Server) codeInvestigationWaveTerminal(entry codeInvestigationRoute) http.HandlerFunc {
	switch entry.Path {
	case codeTopicsInvestigatePath:
		return s.serveCodeTopicsInvestigateLocal
	case codeStructureInventoryPath:
		return s.serveCodeStructureInventoryLocal
	default:
		return http.NotFound
	}
}

func (s *Server) codeCypherWaveTerminal(entry codeCypherRoute) http.HandlerFunc {
	switch entry.Path {
	case codeCypherComputePath:
		return s.serveCodeCypherLocal
	case codeVisualizeComputePath:
		return s.serveCodeVisualizeLocal
	default:
		return http.NotFound
	}
}
