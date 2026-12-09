// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Live Kubernetes read routes mirrored at go/coreserve v0.9.14 (parent
// 5bbb7e7a89bd, Refs eshu-hq/eshu#12232, #12426): three GETs, family
// "kubernetes", mounted behind ESHU_API_KUBERNETES_COMPUTE
// (WaveLaneKubernetes) over the shared correlations library mux, the
// same lane and gate as GET /api/v0/kubernetes/correlations, with zero
// new environment flags or PostgreSQL pools:
//
//   - GET /api/v0/kubernetes/resources and
//     GET /api/v0/kubernetes/resources/summary read the
//     kubernetes_live_objects_current read model through the correlations
//     reader role; a repo_id filter also needs the graph binding.
//   - GET /api/v0/kubernetes/topology/{object_id} anchors on the live
//     read model and walks the materialized topology graph. object_id
//     carries slashes in its natural form, so callers URL-escape it into
//     one segment; the v1 alias keeps RawPath, and ServeMux matches on
//     the escaped path, so %2F stays inside the wildcard.
//
// The graph leg is optional on this lane: without the
// ESHU_API_GRAPH_READ_* opt-in the library mux builds graph-less, the
// Postgres-only reads serve, and topology plus repo_id-scoped reads answer
// the library's own 503 (cmd/eshu-api/correlations_boot.go).
//
// The v0.9.14 DevSecOps security reads live in their own table
// (api/coreserve_v0914_routes.go). Keeping these entries separate leaves
// that table and the frozen W8b-narrow, v0911, v0912, and v0913 tables
// untouched while participating in route_table.golden and spec_scope
// bijection proofs.

const (
	kubernetesResourcesPath        = "/api/v0/kubernetes/resources"
	kubernetesResourcesSummaryPath = "/api/v0/kubernetes/resources/summary"
	kubernetesTopologyPath         = "/api/v0/kubernetes/topology/{object_id}"
)

var v0914KubernetesReadRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: kubernetesResourcesPath, Family: "kubernetes"},
	{Method: http.MethodGet, Path: kubernetesResourcesSummaryPath, Family: "kubernetes"},
	{Method: http.MethodGet, Path: kubernetesTopologyPath, Family: "kubernetes"},
}

// registerV0914KubernetesReadRoutes mounts the v0.9.14 live Kubernetes
// read routes (each with its trailing-slash twin) ahead of the /api/
// catch-all fallback, behind the W8b-narrow gate the correlations route
// uses.
func (s *Server) registerV0914KubernetesReadRoutes(mux *http.ServeMux) {
	terminal := s.waveComputeSwitch(
		mustWaveComputeLaneIndex(WaveLaneKubernetes),
		s.serveW8bNarrowTerminated,
		authorizeW8bNarrowSharedKey,
		w8bNarrowFamilyDenyMessage,
	)
	gated := s.instrumented(viaNative, s.w8bNarrowReadGate(terminal))
	for _, entry := range v0914KubernetesReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
