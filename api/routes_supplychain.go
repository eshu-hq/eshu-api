// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Supply-chain security, DevSecOps posture, read-model, and security-triage
// route registration (formerly coreserve v0.9.14, v0.9.20 Wave 3/readmodel,
// and v0.9.22 security-triage route files).

type v0914ReadRoute struct {
	Method string
	Path   string
	Family string
}

const (
	securityFindingsSummaryPath = "/api/v0/security/findings/summary"
	securityCVECorrelationPath  = "/api/v0/security/cve/{cve_id}/correlation"
	securityPosturePath         = "/api/v0/security/posture"
	securityRemediationTopPath  = "/api/v0/security/remediation/top-actions"

	ssmHostInventorySummaryPath     = "/api/v0/cloud/ssm-host-inventory/summary"
	securityComputePostureSummary   = "/api/v0/security/compute-posture/summary"
	securityComputePosturePath      = "/api/v0/security/compute-posture"
	securityRemediationProgressPath = "/api/v0/security/remediation/progress"
	securityTrustedAdvisorSummary   = "/api/v0/security/trusted-advisor/checks/summary"
	securityTrustedAdvisorChecks    = "/api/v0/security/trusted-advisor/checks"
	securityTrustedAdvisorResources = "/api/v0/security/trusted-advisor/resources"

	supplyChainSBOMComponentsPath       = "/api/v0/supply-chain/sbom-components"
	supplyChainCodeScanningAlertsPath   = "/api/v0/supply-chain/code-scanning/alerts"
	supplyChainSecretScanningAlertsPath = "/api/v0/supply-chain/secret-scanning/alerts"
	cicdRunsPath                        = "/api/v0/ci-cd/runs"
	cicdDeploymentsPath                 = "/api/v0/ci-cd/deployments"

	securityFindingsCoveragePath   = "/api/v0/security/findings/coverage"
	securityCloudTrailActivityPath = "/api/v0/security/cloudtrail/activity"
)

var v0914ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsSummaryPath, Family: "security"},
	{Method: http.MethodGet, Path: securityCVECorrelationPath, Family: "security"},
	{Method: http.MethodGet, Path: securityPosturePath, Family: "security"},
	{Method: http.MethodGet, Path: securityRemediationTopPath, Family: "security"},
}

var v0920Wave3CloudRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: ssmHostInventorySummaryPath, Family: "cloud_inventory"},
}

var v0920Wave3SecurityRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityComputePostureSummary, Family: "security"},
	{Method: http.MethodGet, Path: securityComputePosturePath, Family: "security"},
	{Method: http.MethodGet, Path: securityRemediationProgressPath, Family: "security"},
	{Method: http.MethodGet, Path: securityTrustedAdvisorSummary, Family: "security"},
	{Method: http.MethodGet, Path: securityTrustedAdvisorChecks, Family: "security"},
	{Method: http.MethodGet, Path: securityTrustedAdvisorResources, Family: "security"},
}

var v0920SupplyChainReadModelRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: supplyChainSBOMComponentsPath, Family: "supply_chain"},
	{Method: http.MethodGet, Path: supplyChainCodeScanningAlertsPath, Family: "supply_chain"},
	{Method: http.MethodGet, Path: supplyChainSecretScanningAlertsPath, Family: "supply_chain"},
}

var v0920CICDReadModelRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: cicdRunsPath, Family: "cicd"},
	{Method: http.MethodGet, Path: cicdDeploymentsPath, Family: "cicd"},
}

var v0922SecurityTriageRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: securityFindingsCoveragePath, Family: "security"},
	{Method: http.MethodGet, Path: securityCloudTrailActivityPath, Family: "security"},
}

var v0922SecurityTriageReadSpecKeys = []string{
	securityFindingsCoveragePath,
	securityCloudTrailActivityPath,
}

// registerSupplyChainRoutes mounts the DevSecOps security, Wave 3 posture/SSM,
// SBOM/scanning/CI-CD read-model, and security-triage routes, each with its
// trailing-slash twin.
func (s *Server) registerSupplyChainRoutes(mux *http.ServeMux) {
	for _, entry := range v0914ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		var gated http.Handler
		if entry.Path == securityFindingsSummaryPath {
			gated = s.instrumented(viaNative, s.impactReadGate(s.v0914ReadTerminal(entry)))
		} else {
			gated = s.instrumented(viaNative, s.d6ReadGate(s.v0914ReadTerminal(entry)))
		}
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}

	ssmTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneCloudSSMHostInventory),
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	ssmGated := s.instrumented(viaNative, s.w8bNarrowReadGate(ssmTerminal))
	for _, entry := range v0920Wave3CloudRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, ssmGated)
		mux.Handle(pattern+"/", ssmGated)
	}

	secGated := s.instrumented(viaNative, s.d6ReadGate(http.HandlerFunc(s.serveSecuritySupplyChainLocal)))
	for _, entry := range v0920Wave3SecurityRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, secGated)
		mux.Handle(pattern+"/", secGated)
	}

	supplyGated := s.instrumented(viaNative, s.d6ReadGate(http.HandlerFunc(s.serveSupplyChainReadModelLocal)))
	for _, entry := range v0920SupplyChainReadModelRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, supplyGated)
		mux.Handle(pattern+"/", supplyGated)
	}

	cicdGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveCICDRouted)))
	for _, entry := range v0920CICDReadModelRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, cicdGated)
		mux.Handle(pattern+"/", cicdGated)
	}

	triageGated := s.instrumented(viaNative, s.impactReadGate(http.HandlerFunc(s.serveSecurityImpactDBLocal)))
	for _, entry := range v0922SecurityTriageRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, triageGated)
		mux.Handle(pattern+"/", triageGated)
	}
}

func (s *Server) v0914ReadTerminal(entry v0914ReadRoute) http.HandlerFunc {
	switch entry.Path {
	case securityFindingsSummaryPath:
		return s.serveSecurityFindingsSummaryLocal
	case securityCVECorrelationPath, securityPosturePath, securityRemediationTopPath:
		return s.serveSecuritySupplyChainLocal
	default:
		return s.serveD6Terminated
	}
}

func (s *Server) serveSecurityFindingsSummaryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, false)
}

func (s *Server) serveSecuritySupplyChainLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainLocalAs(w, r, true, true)
}

func (s *Server) serveSupplyChainReadModelLocal(w http.ResponseWriter, r *http.Request) {
	s.serveSupplyChainLocalAs(w, r, true, true)
}

func (s *Server) serveSecurityImpactDBLocal(w http.ResponseWriter, r *http.Request) {
	s.serveImpactLocalAs(w, r, true, true)
}
