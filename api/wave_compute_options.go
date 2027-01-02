// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// WithManifestHandler attaches h for the manifest compute lane and returns s.
func (s *Server) WithManifestHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneManifest, h)
}

// WithManifestReady records readiness for the manifest compute lane and returns s.
func (s *Server) WithManifestReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneManifest, ready)
}

// WithRuntimeDeclarationsHandler attaches h for the runtime-declarations compute lane and returns s.
func (s *Server) WithRuntimeDeclarationsHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneRuntimeDeclarations, h)
}

// WithRuntimeDeclarationsReady records readiness for the runtime-declarations compute lane and returns s.
func (s *Server) WithRuntimeDeclarationsReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneRuntimeDeclarations, ready)
}

// WithKubernetesHandler attaches h for the kubernetes compute lane and returns s.
func (s *Server) WithKubernetesHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneKubernetes, h)
}

// WithKubernetesReady records readiness for the kubernetes compute lane and returns s.
func (s *Server) WithKubernetesReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneKubernetes, ready)
}

// WithObservabilityHandler attaches h for the observability compute lane and returns s.
func (s *Server) WithObservabilityHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneObservability, h)
}

// WithObservabilityReady records readiness for the observability compute lane and returns s.
func (s *Server) WithObservabilityReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneObservability, ready)
}

// WithIncidentHandler attaches h for the incident compute lane and returns s.
func (s *Server) WithIncidentHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneIncident, h)
}

// WithIncidentReady records readiness for the incident compute lane and returns s.
func (s *Server) WithIncidentReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneIncident, ready)
}

// WithMetricsHandler attaches h for the metrics compute lane and returns s.
func (s *Server) WithMetricsHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneMetrics, h)
}

// WithMetricsReady records readiness for the metrics compute lane and returns s.
func (s *Server) WithMetricsReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneMetrics, ready)
}

// WithInvestigationPacketRenderHandler attaches h for the investigation-packet-render compute lane and returns s.
func (s *Server) WithInvestigationPacketRenderHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneInvestigationPacketRender, h)
}

// WithInvestigationPacketRenderReady records readiness for the investigation-packet-render compute lane and returns s.
func (s *Server) WithInvestigationPacketRenderReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneInvestigationPacketRender, ready)
}

// WithRulePacksListHandler attaches h for the rule-packs list compute lane and returns s.
func (s *Server) WithRulePacksListHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneRulePacksList, h)
}

// WithRulePacksListReady records readiness for the rule-packs list compute lane and returns s.
func (s *Server) WithRulePacksListReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneRulePacksList, ready)
}

// WithRulePacksDetailHandler attaches h for the rule-packs detail compute lane and returns s.
func (s *Server) WithRulePacksDetailHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneRulePacksDetail, h)
}

// WithRulePacksDetailReady records readiness for the rule-packs detail compute lane and returns s.
func (s *Server) WithRulePacksDetailReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneRulePacksDetail, ready)
}

// WithRulePacksDiffHandler attaches h for the rule-packs diff compute lane and returns s.
func (s *Server) WithRulePacksDiffHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneRulePacksDiff, h)
}

// WithRulePacksDiffReady records readiness for the rule-packs diff compute lane and returns s.
func (s *Server) WithRulePacksDiffReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneRulePacksDiff, ready)
}
