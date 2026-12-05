// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

const (
	// ServiceCatalogComputeEnvVar gates local compute on
	// GET /api/v0/service-catalog/correlations (#276). Default OFF.
	ServiceCatalogComputeEnvVar = "ESHU_API_SERVICE_CATALOG_COMPUTE"
	// ServiceCatalogRequestBudget bounds local compute execution on
	// GET /api/v0/service-catalog/correlations before answering a retryable 503.
	ServiceCatalogRequestBudget     = 30 * time.Second
	serviceCatalogCorrelationsPath  = "/api/v0/service-catalog/correlations"
	serviceCatalogCorrelationsRoute = http.MethodGet + " " + serviceCatalogCorrelationsPath
)

// ServiceCatalogComputeEnabled reports whether
// ESHU_API_SERVICE_CATALOG_COMPUTE requests local compute ("1" or
// "true", trimmed, case-insensitive). Default OFF.
func ServiceCatalogComputeEnabled(getenv func(string) string) bool {
	return parseW8bComputeFlag(getenv, ServiceCatalogComputeEnvVar)
}

// WithServiceCatalogCompute sets whether
// GET /api/v0/service-catalog/correlations routes to the local library
// instead of core.
func (s *Server) WithServiceCatalogCompute(enabled bool) *Server {
	s.serviceCatalogCompute = enabled
	return s
}

// WithServiceCatalogHandler sets the coreserve library handler for
// GET /api/v0/service-catalog/correlations when the compute flag is on.
func (s *Server) WithServiceCatalogHandler(h http.Handler) *Server {
	s.serviceCatalogHandler = h
	return s
}

// WithServiceCatalogDBReady sets whether the least-privilege service-catalog
// reader pool is ready. When false, flag-ON calls answer a permanent local
// 503 before touching the library handler.
func (s *Server) WithServiceCatalogDBReady(ready bool) *Server {
	s.serviceCatalogDBReady = ready
	return s
}

// WithServiceCatalogBudget overrides ServiceCatalogRequestBudget for
// testing timeout behavior deterministically. Non-positive restores default.
func (s *Server) WithServiceCatalogBudget(budget time.Duration) *Server {
	s.serviceCatalogBudget = budget
	return s
}

// serveServiceCatalogCorrelationsRouted returns two textually separate
// closures for OFF and ON so static zero-core analysis sees no core sink
// behind ON.
func (s *Server) serveServiceCatalogCorrelationsRouted() http.HandlerFunc {
	if s.serviceCatalogCompute {
		return s.serveServiceCatalogCorrelationsLocal
	}
	return s.serveW8bNarrowTerminated
}

func (s *Server) serveServiceCatalogCorrelationsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServiceCatalogCorrelationsLocalAs(w, r, true)
}

func (s *Server) serveServiceCatalogCorrelationsLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	budget := s.serviceCatalogBudget
	if budget <= 0 {
		budget = ServiceCatalogRequestBudget
	}
	s.serveW8bPGLocalAs(w, r, allScopes, w8bPGConfig{
		routePath:      serviceCatalogCorrelationsPath,
		method:         http.MethodGet,
		handler:        s.serviceCatalogHandler,
		dbReady:        s.serviceCatalogDBReady,
		budget:         budget,
		unreadyMessage: "service-catalog reader store is unconfigured",
	})
}
