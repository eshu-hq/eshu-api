// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Replatforming posture and Wave 2 security posture routes mirrored at
// go/coreserve v0.9.22 (parent 527a1f832f68): four graph-only GETs mounted
// behind existing compute flags with zero new environment flags and zero
// new PostgreSQL pools. The two replatforming reads arrived upstream in
// eshu-hq/eshu#12834; the two security reads were already served by the
// pinned library's security.Handler and answered the /api/ catch-all 503
// here until this table mounted them.
//
//   - GET /api/v0/replatforming/posture and
//     GET /api/v0/replatforming/rogue-resources (family "iac"): aggregate
//     IaC coverage and the unmanaged CloudResource page, read from Neo4j
//     only (iac.Handler.Graph). They serve on s.findingsLibrary behind
//     ESHU_API_IAC_COMPUTE and w8aReadGate with needsDB=false and
//     needsGraph=true: the IaC flag already opens the findings lane's
//     graph (findingsNeedsGraph), whereas the ESHU_API_REPLATFORMING_COMPUTE
//     mux is PG-only and has no graph to answer them.
//   - GET /api/v0/security/network/security-groups and
//     GET /api/v0/security/remediation/resources (family "security"):
//     security-group posture and per-resource remediation rollups, read
//     from Neo4j only (security.Handler.Neo4j). They serve on
//     s.impactLibrary behind ESHU_API_IMPACT_COMPUTE and impactReadGate
//     with needsDB=false, matching GET /api/v0/security/findings/summary.
//
// Keeping these entries in their own tables leaves the frozen wave
// tables and the v0911..v0922 Goal 5 tables untouched while
// participating in route_table.golden, d5_wiring_test, and spec_scope
// bijection proofs.

const (
	replatformingPosturePath        = "/api/v0/replatforming/posture"
	replatformingRogueResourcesPath = "/api/v0/replatforming/rogue-resources"
	securityNetworkGroupsPath       = "/api/v0/security/network/security-groups"
	securityRemediationResources    = "/api/v0/security/remediation/resources"
)

var v0922ReplatformingPostureRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: replatformingPosturePath, Family: "iac"},
	{Method: http.MethodGet, Path: replatformingRogueResourcesPath, Family: "iac"},
}

var v0922SecurityPostureRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityNetworkGroupsPath, Family: "security"},
	{Method: http.MethodGet, Path: securityRemediationResources, Family: "security"},
}

// v0922PostureReadSpecKeys claims the four GET paths for the D5
// reverse-wiring proof (api/d5_wiring_test.go).
var v0922PostureReadSpecKeys = []string{
	replatformingPosturePath,
	replatformingRogueResourcesPath,
	securityNetworkGroupsPath,
	securityRemediationResources,
}

// registerV0922PostureRoutes mounts the replatforming posture and Wave 2
// security posture routes, each with its trailing-slash twin, ahead of
// the /api/ catch-all fallback.
func (s *Server) registerV0922PostureRoutes(mux *http.ServeMux) {
	replatGated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.serveReplatformingPostureRouted)))
	for _, entry := range v0922ReplatformingPostureRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, replatGated)
		mux.Handle(pattern+"/", replatGated)
	}
	secGated := s.instrumented(viaNative, s.impactReadGate(http.HandlerFunc(s.serveSecurityFindingsSummaryRouted)))
	for _, entry := range v0922SecurityPostureRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, secGated)
		mux.Handle(pattern+"/", secGated)
	}
}

// serveReplatformingPostureRouted is the flag switch: OFF answers the
// W8a terminated 503; ON serves the findings library graph-only.
func (s *Server) serveReplatformingPostureRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.IaC {
		s.serveReplatformingPostureLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

func (s *Server) serveReplatformingPostureLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, false, true)
}
