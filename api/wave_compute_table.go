// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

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
	{
		lane:                WaveLaneCloudInventory,
		envVar:              CloudInventoryComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/inventory",
		unconfiguredMessage: "eshu-api: cloud inventory compute is not configured",
		budgetMessage:       "eshu-api: the cloud inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudResources,
		envVar:              CloudResourcesComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/resources",
		unconfiguredMessage: "eshu-api: cloud resources compute is not configured",
		budgetMessage:       "eshu-api: the cloud resources compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudSSMHostInventory,
		envVar:              CloudSSMHostInventoryComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/cloud/ssm-host-inventory",
		unconfiguredMessage: "eshu-api: cloud ssm host inventory compute is not configured",
		budgetMessage:       "eshu-api: the cloud ssm host inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneCloudRuntimeDrift,
		envVar:              CloudRuntimeDriftComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/cloud/runtime-drift/findings",
		unconfiguredMessage: "eshu-api: cloud runtime drift compute is not configured",
		budgetMessage:       "eshu-api: the cloud runtime drift compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceAdmissionDecisions,
		envVar:              EvidenceAdmissionDecisionsComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/admission-decisions",
		unconfiguredMessage: "eshu-api: evidence admission decisions compute is not configured",
		budgetMessage:       "eshu-api: the evidence admission decisions compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceBundle,
		envVar:              EvidenceBundleComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/bundle",
		unconfiguredMessage: "eshu-api: evidence bundle compute is not configured",
		budgetMessage:       "eshu-api: the evidence bundle compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceRelationships,
		envVar:              EvidenceRelationshipsComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/evidence/relationships/{resolved_id}",
		unconfiguredMessage: "eshu-api: evidence relationships compute is not configured",
		budgetMessage:       "eshu-api: the evidence relationships compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneEvidenceCitations,
		envVar:              EvidenceCitationsComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/evidence/citations",
		unconfiguredMessage: "eshu-api: evidence citations compute is not configured",
		budgetMessage:       "eshu-api: the evidence citations compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesCount,
		envVar:              InfraResourcesCountComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/infra/resources/count",
		unconfiguredMessage: "eshu-api: infra resources count compute is not configured",
		budgetMessage:       "eshu-api: the infra resources count compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesInventory,
		envVar:              InfraResourcesInventoryComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/infra/resources/inventory",
		unconfiguredMessage: "eshu-api: infra resources inventory compute is not configured",
		budgetMessage:       "eshu-api: the infra resources inventory compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraRelationships,
		envVar:              InfraRelationshipsComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/infra/relationships",
		unconfiguredMessage: "eshu-api: infra relationships compute is not configured",
		budgetMessage:       "eshu-api: the infra relationships compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInfraResourcesSearch,
		envVar:              InfraResourcesSearchComputeEnvVar,
		method:              http.MethodPost,
		path:                "/api/v0/infra/resources/search",
		unconfiguredMessage: "eshu-api: infra resources search compute is not configured",
		budgetMessage:       "eshu-api: the infra resources search compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsDeployableUnit,
		envVar:              InvestigationsDeployableUnitComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/deployable-unit/packet",
		unconfiguredMessage: "eshu-api: investigations deployable unit compute is not configured",
		budgetMessage:       "eshu-api: the investigations deployable unit compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsDrift,
		envVar:              InvestigationsDriftComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/drift/packet",
		unconfiguredMessage: "eshu-api: investigations drift compute is not configured",
		budgetMessage:       "eshu-api: the investigations drift compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsServices,
		envVar:              InvestigationsServicesComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/services/{service_name}",
		unconfiguredMessage: "eshu-api: investigations services compute is not configured",
		budgetMessage:       "eshu-api: the investigations services compute library did not answer within the request budget; retry",
	},
	{
		lane:                WaveLaneInvestigationsSupplyChainImpact,
		envVar:              InvestigationsSupplyChainImpactComputeEnvVar,
		method:              http.MethodGet,
		path:                "/api/v0/investigations/supply-chain/impact/packet",
		unconfiguredMessage: "eshu-api: investigations supply chain impact compute is not configured",
		budgetMessage:       "eshu-api: the investigations supply chain impact compute library did not answer within the request budget; retry",
	},
}
