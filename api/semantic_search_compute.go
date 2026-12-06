// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// SemanticSearchComputeEnvVar enables flag-gated local compute for #441
// (POST /api/v0/search/semantic) on the W8a wave gate.
const SemanticSearchComputeEnvVar = "ESHU_API_SEMANTIC_SEARCH_COMPUTE"

const (
	semanticSearchPath              = "/api/v0/search/semantic"
	semanticSearchRequestBudget     = 30 * time.Second
	semanticSearchBudgetRetryAfter  = "1"
	semanticSearchBudgetMessage     = "eshu-api: the semantic search compute library did not answer within the request budget; retry"
	semanticSearchOriginDownMessage = "eshu-api: core origin is not configured; no core routes are served"
)

// semanticSearchComputeHost stores flag-gated #441 state on Server. The zero
// value keeps POST /api/v0/search/semantic forwarding via serveW8aTerminated.
type semanticSearchComputeHost struct {
	on                      bool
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

// SemanticSearchComputeEnabled reports whether SemanticSearchComputeEnvVar
// is "1" or "true" (trimmed, ASCII case-insensitive).
func SemanticSearchComputeEnabled(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	v := strings.TrimSpace(getenv(SemanticSearchComputeEnvVar))
	return v == "1" || strings.EqualFold(v, "true")
}

// WithSemanticSearchCompute enables or disables local compute for #441.
func (s *Server) WithSemanticSearchCompute(on bool) *Server {
	s.semanticSearch.on = on
	return s
}

// WithSemanticSearchLibrary attaches the pinned coreserve mux used to serve
// POST /api/v0/search/semantic locally when enabled.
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

// semanticSearchTerminal picks the W8a terminal closure at mux construction
// time so the OFF and ON closures remain statically disjoint for ZeroCore census.
func (s *Server) semanticSearchTerminal() http.HandlerFunc {
	if s.semanticSearch.on {
		return s.serveSemanticSearchLocal
	}
	return s.serveW8aTerminated
}

func (s *Server) serveSemanticSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSemanticSearchLocalAs(w, r, true)
}

func (s *Server) serveSemanticSearchLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode, semanticSearchOriginDownMessage)
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeW8aSharedKey(allScopes) {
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
			s.semanticSearch.library.ServeHTTP(sw, r.WithContext(coreserve.ContextWithSharedAuthContext(ctx)))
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
