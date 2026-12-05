// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// ManifestComputeEnabled reports whether ESHU_API_MANIFEST_COMPUTE is on.
func ManifestComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, ManifestComputeEnvVar)
}

// WithManifestCompute switches the manifest compute flag and returns s.
func (s *Server) WithManifestCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneManifest, on)
}

// WithManifestHandler attaches h for the manifest compute lane and returns s.
func (s *Server) WithManifestHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneManifest, h)
}

// WithManifestReady records readiness for the manifest compute lane and returns s.
func (s *Server) WithManifestReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneManifest, ready)
}

// RuntimeDeclarationsComputeEnabled reports whether ESHU_API_RUNTIME_DECLARATIONS_COMPUTE is on.
func RuntimeDeclarationsComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, RuntimeDeclarationsComputeEnvVar)
}

// WithRuntimeDeclarationsCompute switches the runtime-declarations compute flag and returns s.
func (s *Server) WithRuntimeDeclarationsCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneRuntimeDeclarations, on)
}

// WithRuntimeDeclarationsHandler attaches h for the runtime-declarations compute lane and returns s.
func (s *Server) WithRuntimeDeclarationsHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneRuntimeDeclarations, h)
}

// WithRuntimeDeclarationsReady records readiness for the runtime-declarations compute lane and returns s.
func (s *Server) WithRuntimeDeclarationsReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneRuntimeDeclarations, ready)
}

// KubernetesComputeEnabled reports whether ESHU_API_KUBERNETES_COMPUTE is on.
func KubernetesComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, KubernetesComputeEnvVar)
}

// WithKubernetesCompute switches the kubernetes compute flag and returns s.
func (s *Server) WithKubernetesCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneKubernetes, on)
}

// WithKubernetesHandler attaches h for the kubernetes compute lane and returns s.
func (s *Server) WithKubernetesHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneKubernetes, h)
}

// WithKubernetesReady records readiness for the kubernetes compute lane and returns s.
func (s *Server) WithKubernetesReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneKubernetes, ready)
}

// ObservabilityComputeEnabled reports whether ESHU_API_OBSERVABILITY_COMPUTE is on.
func ObservabilityComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, ObservabilityComputeEnvVar)
}

// WithObservabilityCompute switches the observability compute flag and returns s.
func (s *Server) WithObservabilityCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneObservability, on)
}

// WithObservabilityHandler attaches h for the observability compute lane and returns s.
func (s *Server) WithObservabilityHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneObservability, h)
}

// WithObservabilityReady records readiness for the observability compute lane and returns s.
func (s *Server) WithObservabilityReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneObservability, ready)
}

// IncidentComputeEnabled reports whether ESHU_API_INCIDENT_COMPUTE is on.
func IncidentComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, IncidentComputeEnvVar)
}

// WithIncidentCompute switches the incident compute flag and returns s.
func (s *Server) WithIncidentCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneIncident, on)
}

// WithIncidentHandler attaches h for the incident compute lane and returns s.
func (s *Server) WithIncidentHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneIncident, h)
}

// WithIncidentReady records readiness for the incident compute lane and returns s.
func (s *Server) WithIncidentReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneIncident, ready)
}

// MetricsComputeEnabled reports whether ESHU_API_METRICS_COMPUTE is on.
func MetricsComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, MetricsComputeEnvVar)
}

// WithMetricsCompute switches the metrics compute flag and returns s.
func (s *Server) WithMetricsCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneMetrics, on)
}

// WithMetricsHandler attaches h for the metrics compute lane and returns s.
func (s *Server) WithMetricsHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneMetrics, h)
}

// WithMetricsReady records readiness for the metrics compute lane and returns s.
func (s *Server) WithMetricsReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneMetrics, ready)
}

// InvestigationPacketRenderComputeEnabled reports whether ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE is on.
func InvestigationPacketRenderComputeEnabled(getenv func(string) string) bool {
	return codeFlowComputeEnabled(getenv, InvestigationPacketRenderComputeEnvVar)
}

// WithInvestigationPacketRenderCompute switches the investigation-packet-render compute flag and returns s.
func (s *Server) WithInvestigationPacketRenderCompute(on bool) *Server {
	return s.WithWaveCompute(WaveLaneInvestigationPacketRender, on)
}

// WithInvestigationPacketRenderHandler attaches h for the investigation-packet-render compute lane and returns s.
func (s *Server) WithInvestigationPacketRenderHandler(h http.Handler) *Server {
	return s.WithWaveComputeHandler(WaveLaneInvestigationPacketRender, h)
}

// WithInvestigationPacketRenderReady records readiness for the investigation-packet-render compute lane and returns s.
func (s *Server) WithInvestigationPacketRenderReady(ready bool) *Server {
	return s.WithWaveComputeReady(WaveLaneInvestigationPacketRender, ready)
}
