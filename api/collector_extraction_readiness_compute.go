// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	// CollectorExtractionReadinessComputeEnvVar enables the storeless local
	// compute lane for GET /api/v0/collector-extraction-readiness (#206) and
	// GET /api/v0/collector-extraction-readiness/{family} (#207). Default is off.
	CollectorExtractionReadinessComputeEnvVar = "ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE"
)

// CollectorExtractionReadinessComputeEnabled reports whether
// ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE is enabled ("1" or "true",
// trimmed, case-insensitive). Default is off.
func CollectorExtractionReadinessComputeEnabled(getenv func(string) string) bool {
	return g2ComputeFlagEnabled(getenv, CollectorExtractionReadinessComputeEnvVar)
}

type collectorExtractionReadinessComputeHost struct {
	enabled bool
	library http.Handler
}

// WithCollectorExtractionReadinessCompute toggles the storeless local compute
// lane for GET /api/v0/collector-extraction-readiness (#206) and
// GET /api/v0/collector-extraction-readiness/{family} (#207).
func (s *Server) WithCollectorExtractionReadinessCompute(on bool) *Server {
	s.collectorExtractionReadiness.enabled = on
	return s
}

// WithCollectorExtractionReadinessLibrary supplies the storeless compute
// handler for the collector-extraction-readiness routes when the feature flag
// is enabled.
func (s *Server) WithCollectorExtractionReadinessLibrary(h http.Handler) *Server {
	s.collectorExtractionReadiness.library = h
	return s
}

// collectorExtractionReadinessWaveTerminal returns the routed handler for the
// storeless collector-extraction-readiness legs (#206, #207) while keeping
// flag-off paths byte-identical to g2TerminatedHandler, and returns nil for
// every other G2 row.
func (s *Server) collectorExtractionReadinessWaveTerminal(entry g2Route) http.HandlerFunc {
	switch entry.Path {
	case g2CollectorExtractionReadinessPath:
		return s.serveCollectorExtractionReadinessListRouted
	case g2CollectorExtractionReadinessFamPath:
		return s.serveCollectorExtractionReadinessFamilyRouted
	default:
		return nil
	}
}

// serveCollectorExtractionReadinessListRouted is the flag switch behind
// g2ReadGate for #206: OFF runs serveG2TerminatedAs byte-for-byte; ON runs the
// storeless local lane. Kept textually separate from the local handler so the
// zero-core census certifies the local closure core-free.
func (s *Server) serveCollectorExtractionReadinessListRouted(w http.ResponseWriter, r *http.Request) {
	if s.collectorExtractionReadiness.enabled {
		s.serveCollectorExtractionReadinessListLocal(w, r)
		return
	}
	s.serveG2TerminatedAs(w, r, true)
}

// serveCollectorExtractionReadinessFamilyRouted is the flag switch behind
// g2ReadGate for #207: OFF runs serveG2TerminatedAs byte-for-byte; ON runs the
// storeless local lane. Kept textually separate from the local handler so the
// zero-core census certifies the local closure core-free.
func (s *Server) serveCollectorExtractionReadinessFamilyRouted(w http.ResponseWriter, r *http.Request) {
	if s.collectorExtractionReadiness.enabled {
		s.serveCollectorExtractionReadinessFamilyLocal(w, r)
		return
	}
	s.serveG2TerminatedAs(w, r, true)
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
	case !collectorExtractionReadinessMethodAllowed(r.Method) || !collectorExtractionReadinessPathMatches(r, route):
		http.NotFound(sw, r)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	case s.collectorExtractionReadiness.library == nil:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: local compute library is not configured for "+route)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	default:
		localReq := r.WithContext(coreserve.ContextWithSharedAuthContext(r.Context()))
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
