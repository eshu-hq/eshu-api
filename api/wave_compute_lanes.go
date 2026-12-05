// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

// Wave 2 flag-gated local compute seams (epic #69): seven single-route
// compute lanes mounted behind the existing wave gates (g2, w8b-narrow,
// w8a, leafb). Each lane owns its own env flag (default OFF) and its
// own handler slot; Wave 2 leaves populate the handlers and boot wirers
// in parallel without touching api/server.go, api/router.go, or
// api/*_terminate.go.
//
// Flag OFF (default) keeps every route on its untouched wave forward.
// Flag ON keeps the existing wave auth gate intact (401 on missing/bad
// credentials, explicit relay on foreign bearer or session cookies,
// shared-key AllScopes crosses into the local lane). Inside the local
// lane, an unwired or unready handler fails closed with the local
// backend_unavailable 503 (never falling back to core relay).

// Binding environment flags for the seven Wave 2 compute seams. Each
// defaults OFF; only "1" or "true" (trimmed, case-insensitive) arms its
// route.
const (
	// ManifestComputeEnvVar gates GET /api/v0/repository/manifest-dependencies (#268).
	ManifestComputeEnvVar = "ESHU_API_MANIFEST_COMPUTE"
	// RuntimeDeclarationsComputeEnvVar gates POST /api/v0/runtime-declarations/query (#440).
	RuntimeDeclarationsComputeEnvVar = "ESHU_API_RUNTIME_DECLARATIONS_COMPUTE"
	// KubernetesComputeEnvVar gates GET /api/v0/kubernetes/correlations (#244).
	KubernetesComputeEnvVar = "ESHU_API_KUBERNETES_COMPUTE"
	// ObservabilityComputeEnvVar gates GET /api/v0/observability/coverage/correlations (#246).
	ObservabilityComputeEnvVar = "ESHU_API_OBSERVABILITY_COMPUTE"
	// IncidentComputeEnvVar gates GET /api/v0/incidents/{incident_id}/context (#233).
	IncidentComputeEnvVar = "ESHU_API_INCIDENT_COMPUTE"
	// MetricsComputeEnvVar gates GET /api/v0/metrics/timeseries (#245).
	MetricsComputeEnvVar = "ESHU_API_METRICS_COMPUTE"
	// InvestigationPacketRenderComputeEnvVar gates POST /api/v0/investigation/packet/render (#431).
	InvestigationPacketRenderComputeEnvVar = "ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE"
)

// WaveComputeRequestBudget bounds one local Wave 2 compute call end to
// end, matching the 30 s relay dispatch bound and staying under the
// server write timeout.
const WaveComputeRequestBudget = 30 * time.Second

// waveComputeBudgetRetryAfter is the Retry-After carried on a local
// budget-expiry 503.
const waveComputeBudgetRetryAfter = "1"

// WaveComputeLane identifies one Wave 2 flag-gated local compute lane.
type WaveComputeLane string

// Closed set of Wave 2 compute lane identifiers.
const (
	WaveLaneManifest                  WaveComputeLane = "manifest"
	WaveLaneRuntimeDeclarations       WaveComputeLane = "runtime_declarations"
	WaveLaneKubernetes                WaveComputeLane = "kubernetes"
	WaveLaneObservability             WaveComputeLane = "observability"
	WaveLaneIncident                  WaveComputeLane = "incident"
	WaveLaneMetrics                   WaveComputeLane = "metrics"
	WaveLaneInvestigationPacketRender WaveComputeLane = "investigation_packet_render"
)

type waveComputeSpec struct {
	lane                WaveComputeLane
	envVar              string
	method              string
	path                string
	unconfiguredMessage string
	budgetMessage       string
}

var waveComputeTable = [...]waveComputeSpec{
	{
		lane:                WaveLaneManifest,
		envVar:              ManifestComputeEnvVar,
		method:              http.MethodGet,
		path:                g2RepositoryManifestDependenciesPath,
		unconfiguredMessage: "eshu-api: manifest compute is not configured",
		budgetMessage:       "eshu-api: the manifest compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneRuntimeDeclarations,
		envVar:              RuntimeDeclarationsComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/runtime-declarations/query",
		unconfiguredMessage: "eshu-api: runtime declarations compute is not configured",
		budgetMessage:       "eshu-api: the runtime declarations compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneKubernetes,
		envVar:              KubernetesComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/kubernetes/correlations",
		unconfiguredMessage: "eshu-api: kubernetes compute is not configured",
		budgetMessage:       "eshu-api: the kubernetes compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneObservability,
		envVar:              ObservabilityComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/observability/coverage/correlations",
		unconfiguredMessage: "eshu-api: observability compute is not configured",
		budgetMessage:       "eshu-api: the observability compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneIncident,
		envVar:              IncidentComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/incidents/{incident_id}/context",
		unconfiguredMessage: "eshu-api: incident compute is not configured",
		budgetMessage:       "eshu-api: the incident compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneMetrics,
		envVar:              MetricsComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/metrics/timeseries",
		unconfiguredMessage: "eshu-api: metrics compute is not configured",
		budgetMessage:       "eshu-api: the metrics compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationPacketRender,
		envVar:              InvestigationPacketRenderComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/investigation/packet/render",
		unconfiguredMessage: "eshu-api: investigation packet render compute is not configured",
		budgetMessage:       "eshu-api: the investigation packet render compute library did not answer within the request budget; retry",
	},
}

type waveComputeLane struct {
	on      bool
	handler http.Handler
	// unready stays false by default so wiring a non-nil handler alone is
	// sufficient for serving, while WithWaveComputeReady(lane, false) forces
	// a wired handler to fail closed 503 regardless of setter call order.
	unready bool
	budget  time.Duration
}

func (l waveComputeLane) requestBudget() time.Duration {
	if l.budget > 0 {
		return l.budget
	}
	return WaveComputeRequestBudget
}

// waveComputeHost stores the boot-wired state for all Wave 2 compute
// lanes on Server. The zero value keeps every lane OFF and unwired.
type waveComputeHost struct {
	lanes [len(waveComputeTable)]waveComputeLane
}

// WaveComputeLanes returns the closed list of Wave 2 compute lanes in
// table order.
func WaveComputeLanes() []WaveComputeLane {
	out := make([]WaveComputeLane, len(waveComputeTable))
	for i, spec := range waveComputeTable {
		out[i] = spec.lane
	}
	return out
}

// WaveComputeEnvVar returns the environment variable name for lane, or ""
// for a lane outside the closed table.
func WaveComputeEnvVar(lane WaveComputeLane) string {
	i, ok := waveComputeLaneIndex(lane)
	if !ok {
		return ""
	}
	return waveComputeTable[i].envVar
}

// WaveComputeEnabled reports whether lane's flag is switched on ("1" or
// "true", trimmed, case-insensitive). A nil getenv reads os.Getenv.
func WaveComputeEnabled(lane WaveComputeLane, getenv func(string) string) bool {
	flag := WaveComputeEnvVar(lane)
	if flag == "" {
		return false
	}
	return codeFlowComputeEnabled(getenv, flag)
}

func waveComputeLaneIndex(lane WaveComputeLane) (int, bool) {
	for i, spec := range waveComputeTable {
		if spec.lane == lane {
			return i, true
		}
	}
	return 0, false
}

func mustWaveComputeLaneIndex(lane WaveComputeLane) int {
	i, ok := waveComputeLaneIndex(lane)
	if !ok {
		panic("eshu-api: unknown wave compute lane " + string(lane))
	}
	return i
}

func waveComputeRouteIndex(method, path string) (int, bool) {
	for i, spec := range waveComputeTable {
		if spec.method == method && spec.path == path {
			return i, true
		}
	}
	return 0, false
}

// WithWaveCompute switches lane's compute flag on s and returns s for
// chaining. Panics on a lane outside WaveComputeLanes.
func (s *Server) WithWaveCompute(lane WaveComputeLane, on bool) *Server {
	s.waveCompute.lanes[mustWaveComputeLaneIndex(lane)].on = on
	return s
}

// WithWaveComputeHandler attaches h as lane's local http.Handler and
// returns s for chaining. Pass a nil interface, never a typed-nil
// handler; nil keeps the lane fail-closed 503 when enabled.
func (s *Server) WithWaveComputeHandler(lane WaveComputeLane, h http.Handler) *Server {
	s.waveCompute.lanes[mustWaveComputeLaneIndex(lane)].handler = h
	return s
}

// WithWaveComputeReady records whether lane's backing dependencies are
// ready and returns s for chaining. False forces a flag-ON lane to fail
// closed 503 even when a handler is attached.
func (s *Server) WithWaveComputeReady(lane WaveComputeLane, ready bool) *Server {
	s.waveCompute.lanes[mustWaveComputeLaneIndex(lane)].unready = !ready
	return s
}

// WithWaveComputeRequestBudget overrides lane's local request budget and
// returns s for chaining. Non-positive values restore WaveComputeRequestBudget.
func (s *Server) WithWaveComputeRequestBudget(lane WaveComputeLane, d time.Duration) *Server {
	s.waveCompute.lanes[mustWaveComputeLaneIndex(lane)].budget = d
	return s
}
