// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	// ServiceReportComputeEnvVar enables the storeless local compute lane
	// for POST /api/v0/service/report/compose (#442). Default is off.
	ServiceReportComputeEnvVar = "ESHU_API_SERVICE_REPORT_COMPUTE"

	// serviceReportComposePath is the frozen Leaf B wave path for #442.
	serviceReportComposePath = "/api/v0/service/report/compose"
)

// ServiceReportComputeEnabled reports whether ESHU_API_SERVICE_REPORT_COMPUTE
// is enabled ("1" or "true", trimmed, case-insensitive). Default is off.
func ServiceReportComputeEnabled(getenv func(string) string) bool {
	return g2ComputeFlagEnabled(getenv, ServiceReportComputeEnvVar)
}

type serviceReportComputeHost struct {
	enabled bool
	library http.Handler
}

// WithServiceReportCompute toggles the storeless local compute lane for
// POST /api/v0/service/report/compose (#442).
func (s *Server) WithServiceReportCompute(on bool) *Server {
	s.serviceReport.enabled = on
	return s
}

// WithServiceReportLibrary supplies the storeless compute handler for
// POST /api/v0/service/report/compose when the feature flag is enabled.
func (s *Server) WithServiceReportLibrary(h http.Handler) *Server {
	s.serviceReport.library = h
	return s
}

// serveServiceReportComposeRouted is the flag switch behind leafbWaveGate:
// OFF runs serveLeafBTerminated byte-for-byte; ON runs the storeless local
// lane. Kept textually separate so the zero-core census certifies
// Server.serveServiceReportComposeLocal core-free.
func (s *Server) serveServiceReportComposeRouted(w http.ResponseWriter, r *http.Request) {
	if s.serviceReport.enabled {
		s.serveServiceReportComposeLocal(w, r)
		return
	}
	s.serveLeafBTerminated(w, r)
}

func (s *Server) serveServiceReportComposeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveServiceReportComposeLocalAs(w, r, true)
}

func (s *Server) serveServiceReportComposeLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	start := time.Now()
	if s.core == nil {
		s.dispatchOutcome(r, viaNative, outcomeLocal503, 0, false)
		writeError(w, r, http.StatusServiceUnavailable, backendUnavailableCode,
			"eshu-api: core origin is not configured; no core routes are served")
		return
	}
	family := classifyFamily(r.URL.Path)
	if !authorizeLeafBSharedKey(allScopes) {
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
		localReq := r.WithContext(coreserve.ContextWithSharedAuthContext(r.Context()))
		s.serveBoundedLibrary(w, localReq, serviceReportComposePath, s.serviceReport.library)
	}
}
