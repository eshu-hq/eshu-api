// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Impact, security-findings, posture, and cloud security-group route
// registration (formerly W5 impact and coreserve v0.9.12, v0.9.13,
// v0.9.22 posture, and v0.9.24 route files).

const (
	impactServeGated     = "gated"
	impactServeRelayHold = "relay_hold"
)

type impactRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var impactWave = []impactRoute{
	{Method: "POST", Path: "/api/v0/impact/trace-deployment-chain", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/routes.go"},
	{Method: "POST", Path: "/api/v0/impact/blast-radius", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/routes.go"},
	{Method: "POST", Path: "/api/v0/impact/change-surface", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/routes.go"},
	{Method: "POST", Path: "/api/v0/impact/change-surface/investigate", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/routes.go"},
	{Method: "POST", Path: "/api/v0/impact/contracts", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/contract.go"},
	{Method: "POST", Path: "/api/v0/impact/deployment-config-influence", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/deployment_config_influence.go"},
	{Method: "POST", Path: "/api/v0/impact/trace-exposure-path", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/exposure.go"},
	{Method: "POST", Path: "/api/v0/impact/pre-change", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
	{Method: "POST", Path: "/api/v0/impact/developer-change-plan", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
	{Method: "POST", Path: "/api/v0/impact/entity-map", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
	{Method: "POST", Path: "/api/v0/impact/resource-investigation", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
	{Method: "POST", Path: "/api/v0/impact/trace-resource-to-code", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
	{Method: "POST", Path: "/api/v0/impact/explain-dependency-path", Family: "impact", Serve: impactServeGated, Fragment: "go/internal/query/openapi/paths/impact/rest.go"},
}

const (
	securityToxicCombinationsPath = "/api/v0/security/toxic-combinations"
	impactHostBlastRadiusPath     = "/api/v0/impact/host-blast-radius"
	securityFindingsPath          = "/api/v0/security/findings"

	replatformingPosturePath        = "/api/v0/replatforming/posture"
	replatformingRogueResourcesPath = "/api/v0/replatforming/rogue-resources"
	securityNetworkGroupsPath       = "/api/v0/security/network/security-groups"
	securityRemediationResources    = "/api/v0/security/remediation/resources"
	securityEdgeCloudflarePath      = "/api/v0/security/edge/cloudflare"

	cloudResourceTypesPath         = "/api/v0/cloud/resource-types"
	cloudResourceRelationshipsPath = "/api/v0/cloud/resources/{id}/relationships"
	cloudSecurityGroupRulesPath    = "/api/v0/cloud/security-groups/rules"
)

type v0912ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0912ReadRoutes = []v0912ReadRoute{
	{Method: http.MethodPost, Path: impactHostBlastRadiusPath, Family: "impact"},
	{Method: http.MethodGet, Path: securityToxicCombinationsPath, Family: "security"},
}

type v0913ReadRoute struct {
	Method string
	Path   string
	Family string
}

var v0913ReadRoutes = []v0913ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsPath, Family: "security"},
}

var v0922ReplatformingPostureRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: replatformingPosturePath, Family: "iac"},
	{Method: http.MethodGet, Path: replatformingRogueResourcesPath, Family: "iac"},
}

// v0922SecurityPostureRoutes are the graph-only security posture reads
// served by the impact lane. GET /api/v0/security/edge/cloudflare was
// implemented in internal/query/security but never mounted here, so it
// fell through to the /api/ catch-all 503 (eshu-hq/eshu-api#929).
var v0922SecurityPostureRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityNetworkGroupsPath, Family: "security"},
	{Method: http.MethodGet, Path: securityRemediationResources, Family: "security"},
	{Method: http.MethodGet, Path: securityEdgeCloudflarePath, Family: "security"},
}

var v0922PostureReadSpecKeys = []string{
	replatformingPosturePath,
	replatformingRogueResourcesPath,
	securityNetworkGroupsPath,
	securityRemediationResources,
	securityEdgeCloudflarePath,
}

var v0924ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: cloudResourceTypesPath, Family: "infra"},
	{Method: http.MethodGet, Path: cloudResourceRelationshipsPath, Family: "infra"},
	{Method: http.MethodGet, Path: cloudSecurityGroupRulesPath, Family: "security"},
}

var v0924ReadSpecKeys = []string{
	cloudResourceTypesPath,
	cloudResourceRelationshipsPath,
	cloudSecurityGroupRulesPath,
}

// registerImpactRoutes mounts impact, security findings, replatforming and
// network posture, and cloud resource-type/relationship/security-group routes,
// each with its trailing-slash twin.
func (s *Server) registerImpactRoutes(mux *http.ServeMux) {
	for _, entry := range impactWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.impactReadGate(http.HandlerFunc(s.impactWaveTerminal(entry))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range v0912ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.impactReadGate(s.v0912ReadTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range v0913ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.impactReadGate(s.v0913ReadTerminal(entry)))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}

	replatGated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.serveReplatformingPostureLocal)))
	for _, entry := range v0922ReplatformingPostureRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, replatGated)
		mux.Handle(pattern+"/", replatGated)
	}
	secGated := s.instrumented(viaNative, s.impactReadGate(http.HandlerFunc(s.serveSecurityFindingsSummaryLocal)))
	for _, entry := range v0922SecurityPostureRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, secGated)
		mux.Handle(pattern+"/", secGated)
	}

	for _, entry := range v0924ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		var gated http.Handler
		if entry.Path == cloudSecurityGroupRulesPath {
			gated = s.instrumented(viaNative, s.impactReadGate(s.v0924ReadTerminal(entry)))
		} else {
			gated = s.instrumented(viaNative, s.requireAuthGate(s.v0924ReadTerminal(entry)))
		}
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}

func (s *Server) v0912ReadTerminal(entry v0912ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityToxicCombinationsPath:
		return s.serveSecurityToxicCombinationsLocal
	case impactHostBlastRadiusPath:
		return s.serveImpactHostBlastRadiusLocal
	default:
		return s.serveImpactTerminated
	}
}

func (s *Server) serveSecurityToxicCombinationsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) serveImpactHostBlastRadiusLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) v0913ReadTerminal(entry v0913ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityFindingsPath:
		return s.serveSecurityFindingsLocal
	default:
		return s.serveImpactTerminated
	}
}

func (s *Server) serveSecurityFindingsLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) serveReplatformingPostureLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, false, true)
}

func (s *Server) v0924ReadTerminal(entry v0914ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case cloudResourceTypesPath, cloudResourceRelationshipsPath:
		return s.waveComputeSwitch(
			mustWaveComputeLaneIndex(WaveLaneCloudResources),
			authorizeD4SharedKey,
			d4FamilyDenyMessage,
		)
	case cloudSecurityGroupRulesPath:
		return s.serveSecurityGroupRulesLocal
	default:
		return s.serveD4Terminated
	}
}

func (s *Server) serveSecurityGroupRulesLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}
