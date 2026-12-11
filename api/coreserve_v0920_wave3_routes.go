// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Wave 3 DevSecOps cloud posture, remediation progress, Trusted Advisor, and
// SSM host inventory summary routes mirrored at go/coreserve v0.9.20
// (parent 764a2ee1976d, Refs eshu-hq/eshu#12453, #12458, #12514): seven GETs
// mounted behind existing compute flags with zero new environment flags and
// zero new PostgreSQL pools:
//
//   - GET /api/v0/cloud/ssm-host-inventory/summary (family "cloud_inventory"):
//     summarizes fleet SSM host platforms and OS end-of-life status behind
//     ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE (WaveLaneCloudSSMHostInventory)
//     over the shared cloudread + graphread mux (zero new PG grants).
//   - GET /api/v0/security/compute-posture/summary,
//     GET /api/v0/security/compute-posture,
//     GET /api/v0/security/remediation/progress,
//     GET /api/v0/security/trusted-advisor/checks/summary,
//     GET /api/v0/security/trusted-advisor/checks, and
//     GET /api/v0/security/trusted-advisor/resources (family "security"):
//     serve migration-482 Postgres read models behind
//     ESHU_API_SUPPLY_CHAIN_COMPUTE on s.supplyChainLibrary behind d6ReadGate.
//
// Keeping these entries in their own tables leaves frozen wave tables and
// v0911..v0919 tables untouched while participating in route_table.golden and
// spec_scope bijection proofs.

const (
	ssmHostInventorySummaryPath     = "/api/v0/cloud/ssm-host-inventory/summary"
	securityComputePostureSummary   = "/api/v0/security/compute-posture/summary"
	securityComputePosturePath      = "/api/v0/security/compute-posture"
	securityRemediationProgressPath = "/api/v0/security/remediation/progress"
	securityTrustedAdvisorSummary   = "/api/v0/security/trusted-advisor/checks/summary"
	securityTrustedAdvisorChecks    = "/api/v0/security/trusted-advisor/checks"
	securityTrustedAdvisorResources = "/api/v0/security/trusted-advisor/resources"
)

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

// registerV0920Wave3Routes mounts the Wave 3 SSM host inventory summary route
// (behind WaveLaneCloudSSMHostInventory / w8bNarrowReadGate) and the six
// cloud-posture / remediation-progress / Trusted Advisor routes (behind
// ESHU_API_SUPPLY_CHAIN_COMPUTE / d6ReadGate), each with its trailing-slash
// twin ahead of the /api/ catch-all fallback.
func (s *Server) registerV0920Wave3Routes(mux *http.ServeMux) {
	ssmTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneCloudSSMHostInventory),
		s.serveW8bNarrowTerminated,
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	ssmGated := s.instrumented(viaNative, s.w8bNarrowReadGate(ssmTerminal))
	for _, entry := range v0920Wave3CloudRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, ssmGated)
		mux.Handle(pattern+"/", ssmGated)
	}

	secGated := s.instrumented(viaNative, s.d6ReadGate(http.HandlerFunc(s.serveSecuritySupplyChainRouted)))
	for _, entry := range v0920Wave3SecurityRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, secGated)
		mux.Handle(pattern+"/", secGated)
	}
}
