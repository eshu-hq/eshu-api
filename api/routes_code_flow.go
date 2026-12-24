// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Code-flow route registration (formerly the W6a wave, eshu#9669).

const codeFlowServeGated = "gated"

type codeFlowRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var codeFlowWave = []codeFlowRoute{
	{Method: "POST", Path: "/api/v0/code/flow/cfg-summary", Family: "code_flow", Serve: codeFlowServeGated, Fragment: "go/internal/query/openapi/paths/code/flow.go"},
	{Method: "POST", Path: "/api/v0/code/flow/pdg-summary", Family: "code_flow", Serve: codeFlowServeGated, Fragment: "go/internal/query/openapi/paths/code/flow.go"},
	{Method: "POST", Path: "/api/v0/code/flow/reaching-def", Family: "code_flow", Serve: codeFlowServeGated, Fragment: "go/internal/query/openapi/paths/code/flow.go"},
	{Method: "POST", Path: "/api/v0/code/flow/taint-path", Family: "code_flow", Serve: codeFlowServeGated, Fragment: "go/internal/query/openapi/paths/code/flow.go"},
}

// registerCodeFlowRoutes mounts the four code-flow POST routes, each with its
// trailing-slash twin.
func (s *Server) registerCodeFlowRoutes(mux *http.ServeMux) {
	for _, entry := range codeFlowWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.codeFlowReadGate(s.codeFlowWaveTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) codeFlowWaveTerminal(entry codeFlowRoute) http.HandlerFunc {
	switch entry.Path {
	case codeFlowCfgSummaryPath:
		return s.serveCodeFlowCfgSummaryLocal
	case codeFlowPdgSummaryPath:
		return s.serveCodeFlowPdgSummaryLocal
	case codeFlowReachingDefPath:
		return s.serveCodeFlowReachingDefLocal
	case codeFlowTaintPathPath:
		return s.serveCodeFlowTaintPathLocal
	default:
		return http.NotFound
	}
}
