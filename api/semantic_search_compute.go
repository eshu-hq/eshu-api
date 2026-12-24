// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	semanticSearchPath             = "/api/v0/search/semantic"
	semanticSearchRequestBudget    = 30 * time.Second
	semanticSearchBudgetRetryAfter = "1"
	semanticSearchBudgetMessage    = "eshu-api: the semantic search compute library did not answer within the request budget; retry"
)

// semanticSearchComputeHost stores local compute state for #441 on Server.
type semanticSearchComputeHost struct {
	library                 http.Handler
	dbReady                 bool
	providerProfilesBlocked bool
	requestBudget           time.Duration
}

func (h semanticSearchComputeHost) budget() time.Duration {
	if h.requestBudget > 0 {
		return h.requestBudget
	}
	return semanticSearchRequestBudget
}

// WithSemanticSearchLibrary attaches the pinned coreserve mux used to serve
// POST /api/v0/search/semantic locally.
func (s *Server) WithSemanticSearchLibrary(h http.Handler) *Server {
	s.semanticSearch.library = h
	return s
}

// WithSemanticSearchDBReady records whether searchread passed its connect and
// schema probe at boot. When false, local requests answer local 503 instead of
// entering coreserve with a missing DB.
func (s *Server) WithSemanticSearchDBReady(ready bool) *Server {
	s.semanticSearch.dbReady = ready
	return s
}

// WithSemanticSearchProviderProfilesBlocked marks the lane blocked when
// ESHU_SEMANTIC_PROVIDER_PROFILES_JSON is non-empty without a local embedder,
// answering a uniform local 503 across every request mode.
func (s *Server) WithSemanticSearchProviderProfilesBlocked(blocked bool) *Server {
	s.semanticSearch.providerProfilesBlocked = blocked
	return s
}

// WithSemanticSearchRequestBudget overrides the 30s local handler deadline in
// tests; zero or negative restores SemanticSearchRequestBudget.
func (s *Server) WithSemanticSearchRequestBudget(d time.Duration) *Server {
	s.semanticSearch.requestBudget = d
	return s
}

// semanticSearchTerminal returns the local compute handler for #441.
func (s *Server) semanticSearchTerminal() http.HandlerFunc {
	return s.serveSemanticSearchLocal
}

func (s *Server) serveSemanticSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSemanticSearchLocalAs(w, r, true)
}

func (s *Server) serveSemanticSearchLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeW8aSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), w8aFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	switch {
	case !semanticSearchLibraryRequest(r):
		http.NotFound(sw, r)
	case s.semanticSearch.providerProfilesBlocked:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: semantic search compute is not configured: governed semantic provider profiles are not served locally")
	case s.semanticSearch.library == nil || !s.semanticSearch.dbReady:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: semantic search local compute is not configured")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), s.semanticSearch.budget())
		defer cancel()
		s.callLocalWithPanicRecovery(sw, r, &sw.status, func() {
			s.semanticSearch.library.ServeHTTP(sw, r.WithContext(s.withLegacySharedAuthContext(ctx)))
		})
		if sw.status == 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			sw.Header().Set("Retry-After", semanticSearchBudgetRetryAfter)
			writeBackendUnavailable(sw, r, semanticSearchBudgetMessage, reasonTimeout)
		}
	}
	s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
}

func semanticSearchLibraryRequest(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	return r.URL.Path == semanticSearchPath || r.URL.Path == semanticSearchPath+"/"
}
