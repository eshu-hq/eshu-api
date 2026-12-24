// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Live Kubernetes, fleet observability, and incident/PagerDuty route
// registration (formerly coreserve v0.9.14 Kubernetes and v0.9.18 routes).

const (
	kubernetesResourcesPath        = "/api/v0/kubernetes/resources"
	kubernetesResourcesSummaryPath = "/api/v0/kubernetes/resources/summary"
	kubernetesTopologyPath         = "/api/v0/kubernetes/topology/{object_id}"

	observabilityDashboardsPath = "/api/v0/observability/dashboards"
	observabilityRulesPath      = "/api/v0/observability/rules"
	observabilitySignalsPath    = "/api/v0/observability/signals"
	incidentsListPath           = "/api/v0/incidents"
	incidentsServicesPath       = "/api/v0/incidents/services"
	incidentsEscalationPath     = "/api/v0/incidents/escalation-policies"
	incidentsOnCallPath         = "/api/v0/incidents/oncall"
)

var v0914KubernetesReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: kubernetesResourcesPath, Family: "kubernetes"},
	{Method: http.MethodGet, Path: kubernetesResourcesSummaryPath, Family: "kubernetes"},
	{Method: http.MethodGet, Path: kubernetesTopologyPath, Family: "kubernetes"},
}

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

// registerInfraRoutes mounts live Kubernetes, fleet observability, and
// incident/PagerDuty routes ahead of the /api/ catch-all fallback.
func (s *Server) registerInfraRoutes(mux *http.ServeMux) {
	k8sTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneKubernetes),
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	k8sGated := s.instrumented(viaNative, s.w8bNarrowReadGate(k8sTerminal))
	for _, entry := range v0914KubernetesReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, k8sGated)
		mux.Handle(pattern+"/", k8sGated)
	}

	obsTerminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneObservability),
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
