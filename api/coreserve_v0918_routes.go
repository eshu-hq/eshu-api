// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Fleet observability and PagerDuty read routes mirrored at go/coreserve
// v0.9.18 (Refs eshu-hq/eshu#12237, #12238): seven GETs mounted behind
// existing compute flags with zero new environment flags and zero new
// PostgreSQL pools:
//
//   - GET /api/v0/observability/dashboards,
//     GET /api/v0/observability/rules, and
//     GET /api/v0/observability/signals (family "observability") mount
//     behind ESHU_API_OBSERVABILITY_COMPUTE (WaveLaneObservability) over
//     the shared correlations library mux (observability_assets_current
//     plus optional graphread QueryRunner for repo/workload/service bindings).
//   - GET /api/v0/incidents,
//     GET /api/v0/incidents/services,
//     GET /api/v0/incidents/escalation-policies, and
//     GET /api/v0/incidents/oncall (family "incidents") mount behind
//     ESHU_API_INCIDENT_COMPUTE (WaveLaneIncident) over the incident
//     library mux (incidents_current and pagerduty_entities_current plus
//     optional graphread QueryRunner for cross-domain enrichment).
//
// Keeping these entries in their own table leaves the frozen W8b-narrow
// and v0911..v0914 tables untouched while participating in
// route_table.golden and spec_scope bijection proofs.

const (
	observabilityDashboardsPath = "/api/v0/observability/dashboards"
	observabilityRulesPath      = "/api/v0/observability/rules"
	observabilitySignalsPath    = "/api/v0/observability/signals"
	incidentsListPath           = "/api/v0/incidents"
	incidentsServicesPath       = "/api/v0/incidents/services"
	incidentsEscalationPath     = "/api/v0/incidents/escalation-policies"
	incidentsOnCallPath         = "/api/v0/incidents/oncall"
)

var v0918ObservabilityReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: observabilityDashboardsPath, Family: "observability"},
	{Method: http.MethodGet, Path: observabilityRulesPath, Family: "observability"},
	{Method: http.MethodGet, Path: observabilitySignalsPath, Family: "observability"},
}

var v0918IncidentReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: incidentsListPath, Family: "incidents"},
	{Method: http.MethodGet, Path: incidentsServicesPath, Family: "incidents"},
	{Method: http.MethodGet, Path: incidentsEscalationPath, Family: "incidents"},
	{Method: http.MethodGet, Path: incidentsOnCallPath, Family: "incidents"},
}

// registerV0918ReadRoutes mounts the v0.9.18 fleet observability and
// incident/PagerDuty read routes (each with its trailing-slash twin)
// ahead of the /api/ catch-all fallback, behind the W8b-narrow gate
// used by the observability and incident lanes.
func (s *Server) registerV0918ReadRoutes(mux *http.ServeMux) {
	obsTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneObservability),
		s.serveW8bNarrowTerminated,
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	obsGated := s.instrumented(viaNative, s.w8bNarrowReadGate(obsTerminal))
	for _, entry := range v0918ObservabilityReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, obsGated)
		mux.Handle(pattern+"/", obsGated)
	}

	incTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneIncident),
		s.serveW8bNarrowTerminated,
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	incGated := s.instrumented(viaNative, s.w8bNarrowReadGate(incTerminal))
	for _, entry := range v0918IncidentReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, incGated)
		// Exact trailing-slash match avoids a Go 1.22+ ServeMux subtree
		// conflict with GET /api/v0/incidents/{incident_id}/context/.
		mux.Handle(pattern+"/{$}", incGated)
	}
}
