// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"time"
)

type collectorExtractionReadinessComputeHost struct {
	library http.Handler
}

// WithCollectorExtractionReadinessLibrary supplies the storeless compute
// handler for the collector-extraction-readiness routes.
func (s *Server) WithCollectorExtractionReadinessLibrary(h http.Handler) *Server {
	s.collectorExtractionReadiness.library = h
	return s
}

// collectorExtractionReadinessWaveTerminal returns the local handler for the
// storeless collector-extraction-readiness legs (#206, #207), and returns nil
// for every other G2 row.
func (s *Server) collectorExtractionReadinessWaveTerminal(entry g2Route) http.HandlerFunc {
	switch entry.Path {
	case g2CollectorExtractionReadinessPath:
		return s.serveCollectorExtractionReadinessListLocal
	case g2CollectorExtractionReadinessFamPath:
		return s.serveCollectorExtractionReadinessFamilyLocal
	default:
		return nil
	}
}

func (s *Server) serveCollectorExtractionReadinessListLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCollectorExtractionReadinessLocal(w, r, g2CollectorExtractionReadinessPath)
}

func (s *Server) serveCollectorExtractionReadinessFamilyLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCollectorExtractionReadinessLocal(w, r, g2CollectorExtractionReadinessFamPath)
}

func (s *Server) serveCollectorExtractionReadinessLocal(w http.ResponseWriter, r *http.Request, route string) {
	s.serveCollectorExtractionReadinessLocalAs(w, r, true, route)
}

func (s *Server) serveCollectorExtractionReadinessLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool, route string) {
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
	case !collectorExtractionReadinessMethodAllowed(r.Method) || !collectorExtractionReadinessPathMatches(r, route):
		http.NotFound(sw, r)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	case s.collectorExtractionReadiness.library == nil:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: local compute library is not configured for "+route)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	default:
		localReq := r.WithContext(s.withLegacySharedAuthContext(r.Context()))
		s.serveBoundedLibrary(w, localReq, route, s.collectorExtractionReadiness.library)
	}
}

func collectorExtractionReadinessMethodAllowed(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

func collectorExtractionReadinessPathMatches(r *http.Request, route string) bool {
	escaped := r.URL.EscapedPath()
	switch route {
	case g2CollectorExtractionReadinessPath:
		return escaped == g2CollectorExtractionReadinessPath || escaped == g2CollectorExtractionReadinessPath+"/"
	case g2CollectorExtractionReadinessFamPath:
		const prefix = g2CollectorExtractionReadinessPath + "/"
		if !strings.HasPrefix(escaped, prefix) {
			return false
		}
		seg := escaped[len(prefix):]
		return seg != "" && !strings.Contains(seg, "/")
	default:
		return false
	}
}
