// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

type w8bPGLanes struct {
	workItemEvidenceCompute bool
	workItemEvidenceHandler http.Handler
	workItemEvidenceDBReady bool
	workItemEvidenceBudget  time.Duration
	serviceCatalogCompute   bool
	serviceCatalogHandler   http.Handler
	serviceCatalogDBReady   bool
	serviceCatalogBudget    time.Duration
}

type w8bPGConfig struct {
	routePath      string
	method         string
	handler        http.Handler
	dbReady        bool
	budget         time.Duration
	unreadyMessage string
}

func parseW8bComputeFlag(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	v := strings.ToLower(strings.TrimSpace(getenv(envVar)))
	return v == "1" || v == "true"
}

func (s *Server) serveW8bPGLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, cfg w8bPGConfig) {
	if s.coreMissingForLocal() {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeBackendUnavailable(w, r, "upstream core is unconfigured", reasonUnconfigured)
		return
	}
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeW8bNarrowSharedKey(allScopes) {
		if s.telemetry != nil {
			s.telemetry.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), w8bNarrowFamilyDenyMessage)
		return
	}
	if s.telemetry != nil {
		s.telemetry.observeAuthorizer(family, decisionAllow)
	}
	methodAllowed := r.Method == cfg.method || (cfg.method == http.MethodGet && r.Method == http.MethodHead)
	if !methodAllowed || (r.URL.Path != cfg.routePath && r.URL.Path != cfg.routePath+"/") {
		sw := supplyChainStatusWriter{ResponseWriter: w}
		start := time.Now()
		http.NotFound(&sw, r)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
		return
	}
	if !cfg.dbReady || cfg.handler == nil {
		sw := supplyChainStatusWriter{ResponseWriter: w}
		start := time.Now()
		writeBackendUnavailable(&sw, r, cfg.unreadyMessage, reasonUnconfigured)
		s.fileSupplyChainOutcome(r, &sw, time.Since(start))
		return
	}
	s.serveW8bPGHandler(w, r, cfg.handler, cfg.budget)
}

func (s *Server) serveW8bPGHandler(w http.ResponseWriter, r *http.Request, handler http.Handler, budget time.Duration) {
	sw := &supplyChainStatusWriter{ResponseWriter: w}
	start := time.Now()
	if budget <= 0 {
		budget = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget)
	defer cancel()
	s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
		handler.ServeHTTP(sw, r.WithContext(ctx))
	})
	if sw.status == 0 {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			sw.Header().Set("Retry-After", "1")
			writeBackendUnavailable(sw, r, "request exceeded compute budget", reasonTimeout)
		case errors.Is(ctx.Err(), context.Canceled):
			writeBackendUnavailable(sw, r, "request canceled", reasonOther)
		}
	}
	s.fileSupplyChainOutcome(r, sw, time.Since(start))
}
