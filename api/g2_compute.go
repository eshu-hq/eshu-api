// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"go.opentelemetry.io/otel/trace"
)

const (
	// SurfaceInventoryComputeEnvVar enables the storeless local compute
	// lane for GET /api/v0/surface-inventory (#312). Default is off.
	SurfaceInventoryComputeEnvVar = "ESHU_API_SURFACE_INVENTORY_COMPUTE"

	// VisualizationsComputeEnvVar enables the storeless local compute
	// lane for POST /api/v0/visualizations/derive (#445). Default is off.
	VisualizationsComputeEnvVar = "ESHU_API_VISUALIZATIONS_COMPUTE"
)

// SurfaceInventoryComputeEnabled reports whether ESHU_API_SURFACE_INVENTORY_COMPUTE
// is enabled ("1" or "true", trimmed, case-insensitive). Default is off.
func SurfaceInventoryComputeEnabled(getenv func(string) string) bool {
	return g2ComputeFlagEnabled(getenv, SurfaceInventoryComputeEnvVar)
}

// VisualizationsComputeEnabled reports whether ESHU_API_VISUALIZATIONS_COMPUTE
// is enabled ("1" or "true", trimmed, case-insensitive). Default is off.
func VisualizationsComputeEnabled(getenv func(string) string) bool {
	return g2ComputeFlagEnabled(getenv, VisualizationsComputeEnvVar)
}

func g2ComputeFlagEnabled(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		return false
	}
	val := strings.TrimSpace(strings.ToLower(getenv(envVar)))
	return val == "1" || val == "true"
}

type g2PureComputeHost struct {
	surfaceInventory        bool
	surfaceInventoryLibrary http.Handler
	visualizations          bool
	visualizationsLibrary   http.Handler
	tracerProvider          trace.TracerProvider
	budget                  time.Duration
}

// WithSurfaceInventoryCompute toggles the local storeless lane for
// GET /api/v0/surface-inventory (#312).
func (s *Server) WithSurfaceInventoryCompute(on bool) *Server {
	s.g2Compute.surfaceInventory = on
	return s
}

// WithSurfaceInventoryLibrary supplies the storeless compute handler
// for GET /api/v0/surface-inventory when the feature flag is enabled.
func (s *Server) WithSurfaceInventoryLibrary(h http.Handler) *Server {
	s.g2Compute.surfaceInventoryLibrary = h
	return s
}

// WithVisualizationsCompute toggles the local storeless lane for
// POST /api/v0/visualizations/derive (#445).
func (s *Server) WithVisualizationsCompute(on bool) *Server {
	s.g2Compute.visualizations = on
	return s
}

// WithVisualizationsLibrary supplies the storeless compute handler
// for POST /api/v0/visualizations/derive when the feature flag is enabled.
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

// g2PureWaveTerminal returns the routed handler for storeless G2 pure-compute
// legs (#312, #445) while keeping flag-off paths byte-identical to
// g2TerminatedHandler, and returns nil for every other G2 row.
func (s *Server) g2PureWaveTerminal(entry g2Route) http.HandlerFunc {
	switch entry.Path {
	case g2SurfaceInventoryPath:
		return s.serveSurfaceInventoryRouted
	case g2VisualizationsDerivePath:
		return s.serveVisualizationsDeriveRouted
	default:
		return nil
	}
}

func (s *Server) serveSurfaceInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.g2Compute.surfaceInventory {
		s.serveSurfaceInventoryLocal(w, r)
		return
	}
	s.serveG2TerminatedAs(w, r, true)
}

func (s *Server) serveVisualizationsDeriveRouted(w http.ResponseWriter, r *http.Request) {
	if s.g2Compute.visualizations {
		s.serveVisualizationsDeriveLocal(w, r)
		return
	}
	s.serveG2TerminatedAs(w, r, true)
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
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeG2SharedKey(allScopes) {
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
		localReq := r.WithContext(coreserve.ContextWithSharedAuthContext(r.Context()))
		s.serveBoundedLibrary(w, localReq, route, library)
	}
}
