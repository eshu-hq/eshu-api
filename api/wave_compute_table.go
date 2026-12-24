// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

const answerQualityScorePath = "/api/v0/answer-quality/score"

type waveComputeSpec struct {
	lane                WaveComputeLane
	method              string
	path                string
	unconfiguredMessage string
	budgetMessage       string
	containPanic        bool
}

var waveComputeTable = [...]waveComputeSpec{
	{
		lane:                WaveLaneManifest,
		method:              http.MethodGet,
		path:                g2RepositoryManifestDependenciesPath,
		unconfiguredMessage: "eshu-api: manifest compute is not configured",
		budgetMessage:       "eshu-api: the manifest compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneRuntimeDeclarations,
		method:              http.MethodPost,
		path:                "/api/v0/runtime-declarations/query",
		unconfiguredMessage: "eshu-api: runtime declarations compute is not configured",
		budgetMessage:       "eshu-api: the runtime declarations compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneKubernetes,
		method:              http.MethodGet,
		path:                "/api/v0/kubernetes/correlations",
		unconfiguredMessage: "eshu-api: kubernetes compute is not configured",
		budgetMessage:       "eshu-api: the kubernetes compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneObservability,
		method:              http.MethodGet,
		path:                "/api/v0/observability/coverage/correlations",
		unconfiguredMessage: "eshu-api: observability compute is not configured",
		budgetMessage:       "eshu-api: the observability compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneIncident,
		method:              http.MethodGet,
		path:                "/api/v0/incidents/{incident_id}/context",
		unconfiguredMessage: "eshu-api: incident compute is not configured",
		budgetMessage:       "eshu-api: the incident compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneMetrics,
		method:              http.MethodGet,
		path:                "/api/v0/metrics/timeseries",
		unconfiguredMessage: "eshu-api: metrics compute is not configured",
		budgetMessage:       "eshu-api: the metrics compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationPacketRender,
		method:              http.MethodPost,
		path:                "/api/v0/investigation/packet/render",
		unconfiguredMessage: "eshu-api: investigation packet render compute is not configured",
		budgetMessage:       "eshu-api: the investigation packet render compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudInventory,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/inventory",
		unconfiguredMessage: "eshu-api: cloud inventory compute is not configured",
		budgetMessage:       "eshu-api: the cloud inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudResources,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/resources",
		unconfiguredMessage: "eshu-api: cloud resources compute is not configured",
		budgetMessage:       "eshu-api: the cloud resources compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudSSMHostInventory,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/ssm-host-inventory",
		unconfiguredMessage: "eshu-api: cloud ssm host inventory compute is not configured",
		budgetMessage:       "eshu-api: the cloud ssm host inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudRuntimeDrift,
		method:              http.MethodPost,
		path:                "/api/v0/cloud/runtime-drift/findings",
		unconfiguredMessage: "eshu-api: cloud runtime drift compute is not configured",
		budgetMessage:       "eshu-api: the cloud runtime drift compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceAdmissionDecisions,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/admission-decisions",
		unconfiguredMessage: "eshu-api: evidence admission decisions compute is not configured",
		budgetMessage:       "eshu-api: the evidence admission decisions compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceBundle,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/bundle",
		unconfiguredMessage: "eshu-api: evidence bundle compute is not configured",
		budgetMessage:       "eshu-api: the evidence bundle compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceRelationships,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/relationships/{resolved_id}",
		unconfiguredMessage: "eshu-api: evidence relationships compute is not configured",
		budgetMessage:       "eshu-api: the evidence relationships compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceCitations,
		method:              http.MethodPost,
		path:                "/api/v0/evidence/citations",
		unconfiguredMessage: "eshu-api: evidence citations compute is not configured",
		budgetMessage:       "eshu-api: the evidence citations compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesCount,
		method:              http.MethodGet,
		path:                "/api/v0/infra/resources/count",
		unconfiguredMessage: "eshu-api: infra resources count compute is not configured",
		budgetMessage:       "eshu-api: the infra resources count compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesInventory,
		method:              http.MethodGet,
		path:                "/api/v0/infra/resources/inventory",
		unconfiguredMessage: "eshu-api: infra resources inventory compute is not configured",
		budgetMessage:       "eshu-api: the infra resources inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraRelationships,
		method:              http.MethodPost,
		path:                "/api/v0/infra/relationships",
		unconfiguredMessage: "eshu-api: infra relationships compute is not configured",
		budgetMessage:       "eshu-api: the infra relationships compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesSearch,
		method:              http.MethodPost,
		path:                "/api/v0/infra/resources/search",
		unconfiguredMessage: "eshu-api: infra resources search compute is not configured",
		budgetMessage:       "eshu-api: the infra resources search compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsDeployableUnit,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/deployable-unit/packet",
		unconfiguredMessage: "eshu-api: investigations deployable unit compute is not configured",
		budgetMessage:       "eshu-api: the investigations deployable unit compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsDrift,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/drift/packet",
		unconfiguredMessage: "eshu-api: investigations drift compute is not configured",
		budgetMessage:       "eshu-api: the investigations drift compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsServices,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/services/{service_name}",
		unconfiguredMessage: "eshu-api: investigations services compute is not configured",
		budgetMessage:       "eshu-api: the investigations services compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsSupplyChainImpact,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/supply-chain/impact/packet",
		unconfiguredMessage: "eshu-api: investigations supply chain impact compute is not configured",
		budgetMessage:       "eshu-api: the investigations supply chain impact compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneFactSchemaVersions,
		method:              http.MethodGet,
		path:                g2FactSchemaVersionsPath,
		unconfiguredMessage: "eshu-api: fact schema versions compute is not configured",
		budgetMessage:       "eshu-api: the fact schema versions compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneFactSchemaVersionsKind,
		method:              http.MethodGet,
		path:                g2FactSchemaVersionKindPath,
		unconfiguredMessage: "eshu-api: fact schema versions kind compute is not configured",
		budgetMessage:       "eshu-api: the fact schema versions kind compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneImages,
		method:              http.MethodGet,
		path:                "/api/v0/images",
		unconfiguredMessage: "eshu-api: images compute is not configured",
		budgetMessage:       "eshu-api: the images compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneImagesTagHistory,
		method:              http.MethodGet,
		path:                "/api/v0/images/tag-history",
		unconfiguredMessage: "eshu-api: images tag history compute is not configured",
		budgetMessage:       "eshu-api: the images tag history compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationWorkflows,
		method:              http.MethodGet,
		path:                "/api/v0/investigation-workflows",
		unconfiguredMessage: "eshu-api: investigation workflows compute is not configured",
		budgetMessage:       "eshu-api: the investigation workflows compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationWorkflowsResolve,
		method:              http.MethodPost,
		path:                "/api/v0/investigation-workflows/resolve",
		unconfiguredMessage: "eshu-api: investigation workflows resolve compute is not configured",
		budgetMessage:       "eshu-api: the investigation workflows resolve compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneQueryPlaybooks,
		method:              http.MethodGet,
		path:                "/api/v0/query-playbooks",
		unconfiguredMessage: "eshu-api: query playbooks compute is not configured",
		budgetMessage:       "eshu-api: the query playbooks compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneQueryPlaybooksResolve,
		method:              http.MethodPost,
		path:                "/api/v0/query-playbooks/resolve",
		unconfiguredMessage: "eshu-api: query playbooks resolve compute is not configured",
		budgetMessage:       "eshu-api: the query playbooks resolve compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneRelationshipsCatalog,
		method:              http.MethodPost,
		path:                "/api/v0/relationships/catalog",
		unconfiguredMessage: "eshu-api: relationships catalog compute is not configured",
		budgetMessage:       "eshu-api: the relationships catalog compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneRelationshipsEdges,
		method:              http.MethodPost,
		path:                "/api/v0/relationships/edges",
		unconfiguredMessage: "eshu-api: relationships edges compute is not configured",
		budgetMessage:       "eshu-api: the relationships edges compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneReportBundleCapture,
		method:              http.MethodPost,
		path:                "/api/v0/report/bundle/capture",
		unconfiguredMessage: "eshu-api: report bundle capture compute is not configured",
		budgetMessage:       "eshu-api: the report bundle capture compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneReportBundleValidate,
		method:              http.MethodPost,
		path:                "/api/v0/report/bundle/validate",
		unconfiguredMessage: "eshu-api: report bundle validate compute is not configured",
		budgetMessage:       "eshu-api: the report bundle validate compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneSemanticCodeHints,
		method:              http.MethodGet,
		path:                "/api/v0/semantic/code-hints",
		unconfiguredMessage: "eshu-api: semantic code hints compute is not configured",
		budgetMessage:       "eshu-api: the semantic code hints compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneSemanticDocumentationObservations,
		method:              http.MethodGet,
		path:                "/api/v0/semantic/documentation-observations",
		unconfiguredMessage: "eshu-api: semantic documentation observations compute is not configured",
		budgetMessage:       "eshu-api: the semantic documentation observations compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneWorkloadsContext,
		method:              http.MethodGet,
		path:                "/api/v0/workloads/{workload_id}/context",
		unconfiguredMessage: "eshu-api: workloads context compute is not configured",
		budgetMessage:       "eshu-api: the workloads context compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneWorkloadsStory,
		method:              http.MethodGet,
		path:                "/api/v0/workloads/{workload_id}/story",
		unconfiguredMessage: "eshu-api: workloads story compute is not configured",
		budgetMessage:       "eshu-api: the workloads story compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneAnswerQualityScore,
		method:              http.MethodPost,
		path:                answerQualityScorePath,
		unconfiguredMessage: "eshu-api: answer quality score compute is not configured",
		budgetMessage:       "eshu-api: the answer quality score compute library did not answer within the request budget; retry",
		containPanic:        true,
	},
}
