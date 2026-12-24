// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Admin read route registration (formerly promoted admin anchors in
// router_admin.go plus the D3 and D3-trio waves, eshu#9669).

const d3ServeGated = "gated"

// d3Route describes one admin/identity/audit read route.
type d3Route struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var d3Wave = []d3Route{
	{Method: "GET", Path: "/api/v0/auth/admin/api-tokens", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/idp-group-mappings", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/idp-providers", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/role-assignments", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/roles", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/local/invitations", Family: "admin_identity", Serve: d3ServeGated, Fragment: "paths/auth/routes.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/audit/events", Family: "governance_audit", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "GET", Path: "/api/v0/auth/admin/audit/summary", Family: "governance_audit", Serve: d3ServeGated, Fragment: "paths/auth/admin_reads.go"},
	{Method: "POST", Path: "/api/v0/admin/collector-failures/acknowledgements/query", Family: "terminal_failure", Serve: d3ServeGated, Fragment: "paths/status/collector_terminal_failure_acknowledgement.go"},
	{Method: "POST", Path: "/api/v0/admin/collector-failures/query", Family: "terminal_failure", Serve: d3ServeGated, Fragment: "paths/status/collector_terminal_failure_acknowledgement.go"},
}

// d3TrioRoute describes the delta-union completeness admin read route.
type d3TrioRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var d3TrioWave = []d3TrioRoute{
	{Method: "GET", Path: "/api/v0/admin/delta-union/completeness", Family: "admin", Serve: d3ServeGated, Fragment: "paths/status/delta_union_completeness.go"},
}

// registerAdminReadRoutes mounts the promoted admin anchors ahead of the
// admin/identity/audit and delta-union read routes, each with its
// trailing-slash twin.
func (s *Server) registerAdminReadRoutes(mux *http.ServeMux) {
	s.registerAdminTuningReport(mux)
	s.registerAdminWorkItemsQuery(mux)
	s.registerAdminDeadLettersQuery(mux)
	s.registerAdminDecisionsQuery(mux)
	s.registerAdminInputInvalidFactsQuery(mux)
	s.registerAdminPoisonedLinksQuery(mux)
	s.registerAdminReplayEventsQuery(mux)
	s.registerAdminReindexProgress(mux)

	for _, entry := range d3Wave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.authG3Seam(pattern, s.d3ReadGate(s.d3WaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range d3TrioWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.d3ReadGate(s.d3TrioTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) d3WaveTerminal(entry d3Route) http.HandlerFunc {
	if entry.Path == adminCollectorFailuresQueryPath {
		return s.serveAdminCollectorFailuresLocal
	}
	if entry.Path == adminCollectorAcksQueryPath {
		return s.serveAdminCollectorAcksLocal
	}
	return s.serveD3Terminated
}
