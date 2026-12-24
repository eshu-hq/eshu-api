// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

const (
	// serviceReportComposePath is the frozen Leaf B wave path for #442.
	serviceReportComposePath = "/api/v0/service/report/compose"
)

type serviceReportComputeHost struct {
	library http.Handler
}

// WithServiceReportLibrary supplies the storeless compute handler for
// POST /api/v0/service/report/compose.
func (s *Server) WithServiceReportLibrary(h http.Handler) *Server {
	s.serviceReport.library = h
	return s
}

// serveServiceReportComposeRouted routes POST /api/v0/service/report/compose
// directly to the storeless local lane.
func (s *Server) serveServiceReportComposeRouted(w http.ResponseWriter, r *http.Request) {
	s.serveServiceReportComposeLocal(w, r)
}

func (s *Server) serveServiceReportComposeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServiceReportComposeLocalAs(w, r, true)
}

func (s *Server) serveServiceReportComposeLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	family := classifyFamily(r.URL.Path)
	if !s.unifiedAuth && !authorizeLeafBSharedKey(allScopes) {
		if tel := s.telemetry; tel != nil {
			tel.observeAuthorizer(family, decisionDeny)
		}
		s.dispatchOutcome(r, viaNative, outcomeDenied, 0, false)
		writeError(w, r, http.StatusForbidden, http.StatusText(http.StatusForbidden), leafbFamilyDenyMessage)
		return
	}
	if tel := s.telemetry; tel != nil {
		tel.observeAuthorizer(family, decisionAllow)
	}
	sw := &codeFlowLocalStatusWriter{ResponseWriter: w}
	switch {
	case r.Method != http.MethodPost || r.URL.Path != serviceReportComposePath:
		// Exact match against coreserve.MountServiceReportCompose
		// ("POST /api/v0/service/report/compose"): trailing slash and
		// subtree probes return standard net/http 404 parity.
		http.NotFound(sw, r)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	case s.serviceReport.library == nil:
		writeError(sw, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: local compute library is not configured for "+serviceReportComposePath)
		s.fileCodeFlowLocalOutcome(r, sw, time.Since(start))
	default:
		localReq := r.WithContext(s.withLegacySharedAuthContext(r.Context()))
		s.serveBoundedLibrary(w, localReq, serviceReportComposePath, s.serviceReport.library)
	}
}
