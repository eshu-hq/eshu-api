// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"

	"go.opentelemetry.io/otel/trace"
)

type g2PureComputeHost struct {
	surfaceInventoryLibrary http.Handler
	visualizationsLibrary   http.Handler
	tracerProvider          trace.TracerProvider
	budget                  time.Duration
}

// WithSurfaceInventoryLibrary supplies the storeless compute handler
// for GET /api/v0/surface-inventory.
func (s *Server) WithSurfaceInventoryLibrary(h http.Handler) *Server {
	s.g2Compute.surfaceInventoryLibrary = h
	return s
}

// WithVisualizationsLibrary supplies the storeless compute handler
// for POST /api/v0/visualizations/derive.
func (s *Server) WithVisualizationsLibrary(h http.Handler) *Server {
	s.g2Compute.visualizationsLibrary = h
	return s
}

// WithLibraryTracerProvider overrides the global OTEL tracer provider
// used by the bounded storeless library runner.
func (s *Server) WithLibraryTracerProvider(tp trace.TracerProvider) *Server {
	s.g2Compute.tracerProvider = tp
	return s
}

func (s *Server) withG2LibraryBudget(d time.Duration) *Server {
	s.g2Compute.budget = d
	return s
}

// g2PureWaveTerminal returns the local handler for storeless G2 pure-compute
// legs (#312, #445), and returns nil for every other G2 row.
func (s *Server) g2PureWaveTerminal(entry g2Route) http.HandlerFunc {
	switch entry.Path {
	case g2SurfaceInventoryPath:
		return s.serveSurfaceInventoryLocal
	case g2VisualizationsDerivePath:
		return s.serveVisualizationsDeriveLocal
	default:
		return nil
	}
}

func (s *Server) serveSurfaceInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSurfaceInventoryLocalAs(w, r, true)
}

func (s *Server) serveSurfaceInventoryLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveG2LocalLibrary(w, r, allScopes, http.MethodGet, g2SurfaceInventoryPath, s.g2Compute.surfaceInventoryLibrary)
}

func (s *Server) serveVisualizationsDeriveLocal(w http.ResponseWriter, r *http.Request) {
	s.serveVisualizationsDeriveLocalAs(w, r, true)
}

func (s *Server) serveVisualizationsDeriveLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	s.serveG2LocalLibrary(w, r, allScopes, http.MethodPost, g2VisualizationsDerivePath, s.g2Compute.visualizationsLibrary)
}

func (s *Server) serveG2LocalLibrary(w http.ResponseWriter, r *http.Request, allScopes bool, method, route string, library http.Handler) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeG2SharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), g2FamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	switch {
	case r.Method != method || (r.URL.Path != route && r.URL.Path != route+"/"):
		http.NotFound(sw, r)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	case library == nil:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: local compute library is not configured for "+route)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	default:
		localReq := r.WithContext(s.withLegacySharedAuthContext(r.Context()))
		s.serveBoundedLibrary(w, localReq, route, library)
	}
}
