// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"os"
	"strings"
	"time"
)

// Wave flag-gated local compute seams (epic #69): 40 single-route
// compute lanes mounted behind the existing wave gates (g2, w8b-narrow,
// w8a, leafb, d4, drift, entity, packet). Each lane owns its own env
// flag (default OFF) and its own handler slot; leaves populate the
// handlers and boot wirers in parallel without touching api/server.go,
// api/router.go, or api/*_terminate.go.
//
// Flag OFF (default) keeps every route on its untouched wave forward.
// Flag ON keeps the existing wave auth gate intact (401 on missing/bad
// credentials, explicit relay on foreign bearer or session cookies,
// shared-key AllScopes crosses into the local lane). Inside the local
// lane, an unwired or unready handler fails closed with the local
// backend_unavailable 503 (never falling back to core relay).

// Binding environment flags for the 40 Wave compute seams. Each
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
	// CloudInventoryComputeEnvVar gates GET /api/v0/cloud/inventory (#202).
	CloudInventoryComputeEnvVar = "ESHU_API_CLOUD_INVENTORY_COMPUTE"
	// CloudResourcesComputeEnvVar gates GET /api/v0/cloud/resources (#203).
	CloudResourcesComputeEnvVar = "ESHU_API_CLOUD_RESOURCES_COMPUTE"
	// CloudSSMHostInventoryComputeEnvVar gates GET /api/v0/cloud/ssm-host-inventory (#204).
	CloudSSMHostInventoryComputeEnvVar = "ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE"
	// CloudRuntimeDriftComputeEnvVar gates POST /api/v0/cloud/runtime-drift/findings (#370).
	CloudRuntimeDriftComputeEnvVar = "ESHU_API_CLOUD_RUNTIME_DRIFT_COMPUTE"
	// EvidenceAdmissionDecisionsComputeEnvVar gates GET /api/v0/evidence/admission-decisions (#221).
	EvidenceAdmissionDecisionsComputeEnvVar = "ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE"
	// EvidenceBundleComputeEnvVar gates GET /api/v0/evidence/bundle (#222).
	EvidenceBundleComputeEnvVar = "ESHU_API_EVIDENCE_BUNDLE_COMPUTE"
	// EvidenceRelationshipsComputeEnvVar gates GET /api/v0/evidence/relationships/{resolved_id} (#223).
	EvidenceRelationshipsComputeEnvVar = "ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE"
	// EvidenceCitationsComputeEnvVar gates POST /api/v0/evidence/citations (#409).
	EvidenceCitationsComputeEnvVar = "ESHU_API_EVIDENCE_CITATIONS_COMPUTE"
	// InfraResourcesCountComputeEnvVar gates GET /api/v0/infra/resources/count (#235).
	InfraResourcesCountComputeEnvVar = "ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE"
	// InfraResourcesInventoryComputeEnvVar gates GET /api/v0/infra/resources/inventory (#236).
	InfraResourcesInventoryComputeEnvVar = "ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE"
	// InfraRelationshipsComputeEnvVar gates POST /api/v0/infra/relationships (#428).
	InfraRelationshipsComputeEnvVar = "ESHU_API_INFRA_RELATIONSHIPS_COMPUTE"
	// InfraResourcesSearchComputeEnvVar gates POST /api/v0/infra/resources/search (#429).
	InfraResourcesSearchComputeEnvVar = "ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE"
	// InvestigationsDeployableUnitComputeEnvVar gates GET /api/v0/investigations/deployable-unit/packet (#240).
	InvestigationsDeployableUnitComputeEnvVar = "ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE"
	// InvestigationsDriftComputeEnvVar gates GET /api/v0/investigations/drift/packet (#241).
	InvestigationsDriftComputeEnvVar = "ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE"
	// InvestigationsServicesComputeEnvVar gates GET /api/v0/investigations/services/{service_name} (#242).
	InvestigationsServicesComputeEnvVar = "ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE"
	// InvestigationsSupplyChainImpactComputeEnvVar gates GET /api/v0/investigations/supply-chain/impact/packet (#243).
	InvestigationsSupplyChainImpactComputeEnvVar = "ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE"
	// FactSchemaVersionsComputeEnvVar gates GET /api/v0/fact-schema-versions.
	FactSchemaVersionsComputeEnvVar = "ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE"
	// FactSchemaVersionsKindComputeEnvVar gates GET /api/v0/fact-schema-versions/{fact_kind}.
	FactSchemaVersionsKindComputeEnvVar = "ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE"
	// ImagesComputeEnvVar gates GET /api/v0/images.
	ImagesComputeEnvVar = "ESHU_API_IMAGES_COMPUTE"
	// ImagesTagHistoryComputeEnvVar gates GET /api/v0/images/tag-history.
	ImagesTagHistoryComputeEnvVar = "ESHU_API_IMAGES_TAG_HISTORY_COMPUTE"
	// InvestigationWorkflowsComputeEnvVar gates GET /api/v0/investigation-workflows.
	InvestigationWorkflowsComputeEnvVar = "ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE"
	// InvestigationWorkflowsResolveComputeEnvVar gates POST /api/v0/investigation-workflows/resolve.
	InvestigationWorkflowsResolveComputeEnvVar = "ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE"
	// QueryPlaybooksComputeEnvVar gates GET /api/v0/query-playbooks.
	QueryPlaybooksComputeEnvVar = "ESHU_API_QUERY_PLAYBOOKS_COMPUTE"
	// QueryPlaybooksResolveComputeEnvVar gates POST /api/v0/query-playbooks/resolve.
	QueryPlaybooksResolveComputeEnvVar = "ESHU_API_QUERY_PLAYBOOKS_RESOLVE_COMPUTE"
	// RelationshipsCatalogComputeEnvVar gates POST /api/v0/relationships/catalog.
	RelationshipsCatalogComputeEnvVar = "ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE"
	// RelationshipsEdgesComputeEnvVar gates POST /api/v0/relationships/edges.
	RelationshipsEdgesComputeEnvVar = "ESHU_API_RELATIONSHIPS_EDGES_COMPUTE"
	// ReportBundleCaptureComputeEnvVar gates POST /api/v0/report/bundle/capture.
	ReportBundleCaptureComputeEnvVar = "ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE"
	// ReportBundleValidateComputeEnvVar gates POST /api/v0/report/bundle/validate.
	ReportBundleValidateComputeEnvVar = "ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE"
	// SemanticCodeHintsComputeEnvVar gates GET /api/v0/semantic/code-hints.
	SemanticCodeHintsComputeEnvVar = "ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE"
	// SemanticDocumentationObservationsComputeEnvVar gates GET /api/v0/semantic/documentation-observations.
	SemanticDocumentationObservationsComputeEnvVar = "ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE"
	// WorkloadsContextComputeEnvVar gates GET /api/v0/workloads/{workload_id}/context.
	WorkloadsContextComputeEnvVar = "ESHU_API_WORKLOADS_CONTEXT_COMPUTE"
	// WorkloadsStoryComputeEnvVar gates GET /api/v0/workloads/{workload_id}/story.
	WorkloadsStoryComputeEnvVar = "ESHU_API_WORKLOADS_STORY_COMPUTE"
	// AnswerQualityScoreComputeEnvVar gates POST /api/v0/answer-quality/score (#337).
	AnswerQualityScoreComputeEnvVar = "ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE"
)

// WaveComputeRequestBudget bounds one local Wave compute call end to
// end, matching the 30 s relay dispatch bound and staying under the
// server write timeout.
const WaveComputeRequestBudget = 30 * time.Second

// waveComputeBudgetRetryAfter is the Retry-After carried on a local
// budget-expiry 503.
const waveComputeBudgetRetryAfter = "1"

// WaveComputeLane identifies one flag-gated local compute lane.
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
)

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

// codeFlowComputeEnabled parses one wave compute flag: "1" or "true"
// (trimmed, case-insensitive) is on; anything else is off.
// Temporary helper retained for wave_compute_lanes.go / wave_compute_options.go
// until Phase 2e removes wave compute flags.
func codeFlowComputeEnabled(getenv func(string) string, envVar string) bool {
	if getenv == nil {
		getenv = os.Getenv
	}
	switch strings.ToLower(strings.TrimSpace(getenv(envVar))) {
	case "1", "true":
		return true
	default:
		return false
	}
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
