// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

const (
	// ServiceCatalogRequestBudget bounds local compute execution on
	// GET /api/v0/service-catalog/correlations before answering a retryable 503.
	ServiceCatalogRequestBudget     = 30 * time.Second
	serviceCatalogCorrelationsPath  = "/api/v0/service-catalog/correlations"
	serviceCatalogCorrelationsRoute = http.MethodGet + " " + serviceCatalogCorrelationsPath
)

// WithServiceCatalogHandler sets the coreserve library handler for
// GET /api/v0/service-catalog/correlations.
func (s *Server) WithServiceCatalogHandler(h http.Handler) *Server {
	s.serviceCatalogHandler = h
	return s
}

// WithServiceCatalogDBReady sets whether the least-privilege service-catalog
// reader pool is ready. When false, calls answer a permanent local 503
// before touching the library handler.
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

// serveServiceCatalogCorrelationsRouted returns the local compute handler
// for GET /api/v0/service-catalog/correlations.
func (s *Server) serveServiceCatalogCorrelationsRouted() http.HandlerFunc {
	return s.serveServiceCatalogCorrelationsLocal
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
