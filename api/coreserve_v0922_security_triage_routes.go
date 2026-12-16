// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 2 security triage routes mirrored at go/coreserve v0.9.22 (parent
// 41a6b4128aeb, eshu#12851 and eshu#12858): two Postgres-backed security reads
// mounted behind ESHU_API_IMPACT_COMPUTE with zero new environment flags and
// zero new PostgreSQL pools:
//
//   - GET /api/v0/security/findings/coverage (family "security"): active-
//     generation AWS scanner coverage matrix over ingestion_scopes and
//     fact_records (security.Handler.FindingsCoverage).
//   - GET /api/v0/security/cloudtrail/activity (family "security"): bounded
//     active-generation finding-anchored CloudTrail activity summaries over
//     ingestion_scopes and fact_records (security.Handler.CloudTrailActivity).
//
// Both serve on s.impactLibrary behind ESHU_API_IMPACT_COMPUTE and
// impactReadGate with needsDB=true, matching the widened impact reader census
// (internal/impactread, unioning coreserve.SecurityFindingsCoverageReadGrants).
const (
	securityFindingsCoveragePath   = "/api/v0/security/findings/coverage"
	securityCloudTrailActivityPath = "/api/v0/security/cloudtrail/activity"
)

var v0922SecurityTriageRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsCoveragePath, Family: "security"},
	{Method: http.MethodGet, Path: securityCloudTrailActivityPath, Family: "security"},
}

// v0922SecurityTriageReadSpecKeys claims the two GET paths for the D5
// reverse-wiring proof (api/d5_wiring_test.go).
var v0922SecurityTriageReadSpecKeys = []string{
	securityFindingsCoveragePath,
	securityCloudTrailActivityPath,
}

// registerV0922SecurityTriageRoutes mounts the Wave 2 security findings
// coverage and CloudTrail activity routes, each with its trailing-slash twin,
// ahead of the /api/ catch-all fallback.
func (s *Server) registerV0922SecurityTriageRoutes(mux *http.ServeMux) {
	secGated := s.instrumented(viaNative, s.impactReadGate(http.HandlerFunc(s.serveSecurityImpactDBRouted)))
	for _, entry := range v0922SecurityTriageRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, secGated)
		mux.Handle(pattern+"/", secGated)
	}
}

// serveSecurityImpactDBRouted is the flag switch: OFF answers the impact
// terminated 503; ON serves the impact library requiring both graph and the
// impact PostgreSQL reader pool (needsDB=true).
func (s *Server) serveSecurityImpactDBRouted(w http.ResponseWriter, r *http.Request) {
	if s.impactCompute {
		s.serveImpactLocalAs(w, r, true, true)
		return
	}
	s.serveImpactTerminated(w, r)
}
