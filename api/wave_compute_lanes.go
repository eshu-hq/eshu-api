// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

// Wave local compute seams (epic #69): 40 single-route compute lanes
// mounted behind the existing wave gates (g2, w8b-narrow, w8a, leafb,
// d4, drift, entity, packet). Each lane owns its own handler slot;
// leaves populate the handlers and boot wirers in parallel without
// touching api/server.go, api/router.go, or api/*_terminate.go.
//
// Every lane serves unconditionally on the local compute path behind
// its existing wave auth gate (401 on missing/bad credentials,
// shared-key AllScopes crosses into the local lane). Inside the local
// lane, an unwired or unready handler fails closed with the local
// backend_unavailable 503.

// WaveComputeRequestBudget bounds one local Wave compute call end to
// end, matching the 30 s dispatch bound and staying under the server
// write timeout.
const WaveComputeRequestBudget = 30 * time.Second

// waveComputeBudgetRetryAfter is the Retry-After carried on a local
// budget-expiry 503.
const waveComputeBudgetRetryAfter = "1"

// WaveComputeLane identifies one local compute lane.
type WaveComputeLane string

// Closed set of Wave compute lane identifiers.
const (
	WaveLaneManifest                          WaveComputeLane = "manifest"
	WaveLaneRuntimeDeclarations               WaveComputeLane = "runtime_declarations"
	WaveLaneKubernetes                        WaveComputeLane = "kubernetes"
	WaveLaneObservability                     WaveComputeLane = "observability"
	WaveLaneIncident                          WaveComputeLane = "incident"
	WaveLaneMetrics                           WaveComputeLane = "metrics"
	WaveLaneInvestigationPacketRender         WaveComputeLane = "investigation_packet_render"
	WaveLaneCloudInventory                    WaveComputeLane = "cloud_inventory"
	WaveLaneCloudResources                    WaveComputeLane = "cloud_resources"
	WaveLaneCloudSSMHostInventory             WaveComputeLane = "cloud_ssm_host_inventory"
	WaveLaneCloudRuntimeDrift                 WaveComputeLane = "cloud_runtime_drift"
	WaveLaneEvidenceAdmissionDecisions        WaveComputeLane = "evidence_admission_decisions"
	WaveLaneEvidenceBundle                    WaveComputeLane = "evidence_bundle"
	WaveLaneEvidenceRelationships             WaveComputeLane = "evidence_relationships"
	WaveLaneEvidenceCitations                 WaveComputeLane = "evidence_citations"
	WaveLaneInfraResourcesCount               WaveComputeLane = "infra_resources_count"
	WaveLaneInfraResourcesInventory           WaveComputeLane = "infra_resources_inventory"
	WaveLaneInfraRelationships                WaveComputeLane = "infra_relationships"
	WaveLaneInfraResourcesSearch              WaveComputeLane = "infra_resources_search"
	WaveLaneInvestigationsDeployableUnit      WaveComputeLane = "investigations_deployable_unit"
	WaveLaneInvestigationsDrift               WaveComputeLane = "investigations_drift"
	WaveLaneInvestigationsServices            WaveComputeLane = "investigations_services"
	WaveLaneInvestigationsSupplyChainImpact   WaveComputeLane = "investigations_supply_chain_impact"
	WaveLaneFactSchemaVersions                WaveComputeLane = "fact_schema_versions"
	WaveLaneFactSchemaVersionsKind            WaveComputeLane = "fact_schema_versions_kind"
	WaveLaneImages                            WaveComputeLane = "images"
	WaveLaneImagesTagHistory                  WaveComputeLane = "images_tag_history"
	WaveLaneInvestigationWorkflows            WaveComputeLane = "investigation_workflows"
	WaveLaneInvestigationWorkflowsResolve     WaveComputeLane = "investigation_workflows_resolve"
	WaveLaneQueryPlaybooks                    WaveComputeLane = "query_playbooks"
	WaveLaneQueryPlaybooksResolve             WaveComputeLane = "query_playbooks_resolve"
	WaveLaneRelationshipsCatalog              WaveComputeLane = "relationships_catalog"
	WaveLaneRelationshipsEdges                WaveComputeLane = "relationships_edges"
	WaveLaneReportBundleCapture               WaveComputeLane = "report_bundle_capture"
	WaveLaneReportBundleValidate              WaveComputeLane = "report_bundle_validate"
	WaveLaneSemanticCodeHints                 WaveComputeLane = "semantic_code_hints"
	WaveLaneSemanticDocumentationObservations WaveComputeLane = "semantic_documentation_observations"
	WaveLaneWorkloadsContext                  WaveComputeLane = "workloads_context"
	WaveLaneWorkloadsStory                    WaveComputeLane = "workloads_story"
	WaveLaneAnswerQualityScore                WaveComputeLane = "answer_quality_score"
	WaveLaneRulePacksList                     WaveComputeLane = "rule_packs_list"
	WaveLaneRulePacksDetail                   WaveComputeLane = "rule_packs_detail"
	WaveLaneRulePacksDiff                     WaveComputeLane = "rule_packs_diff"
)

type waveComputeLane struct {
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
// lanes on Server. The zero value keeps every lane unwired (local 503).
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

// WithWaveComputeHandler attaches h as lane's local http.Handler and
// returns s for chaining. Pass a nil interface, never a typed-nil
// handler; nil keeps the lane fail-closed 503.
func (s *Server) WithWaveComputeHandler(lane WaveComputeLane, h http.Handler) *Server {
	s.waveCompute.lanes[mustWaveComputeLaneIndex(lane)].handler = h
	return s
}

// WithWaveComputeReady records whether lane's backing dependencies are
// ready and returns s for chaining. False forces a lane to fail closed
// 503 even when a handler is attached.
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
