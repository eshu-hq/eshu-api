// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"io"
	"log/slog"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"
	"go.opentelemetry.io/otel/attribute"
)

// Shared bootstrap and logging types re-exported from runtimecontract.
type (
	Bootstrap    = telemetrycontract.Bootstrap
	TraceHandler = telemetrycontract.TraceHandler
)

// NewBootstrap constructs the stable telemetry bootstrap configuration.
func NewBootstrap(serviceName string) (Bootstrap, error) {
	return telemetrycontract.NewBootstrap(serviceName)
}

// NewLogger creates a structured JSON logger with canonical service attributes.
func NewLogger(b Bootstrap, component, runtimeRole string) *slog.Logger {
	return telemetrycontract.NewLogger(b, component, runtimeRole)
}

// NewLoggerWithWriter creates a structured JSON logger writing to writer.
func NewLoggerWithWriter(b Bootstrap, component, runtimeRole string, writer io.Writer) *slog.Logger {
	return telemetrycontract.NewLoggerWithWriter(b, component, runtimeRole, writer)
}

// EventAttr returns an event_name slog attribute.
func EventAttr(name string) slog.Attr { return telemetrycontract.EventAttr(name) }

// FailureClassAttr returns a failure_class slog attribute.
func FailureClassAttr(class string) slog.Attr { return telemetrycontract.FailureClassAttr(class) }

// PhaseAttr returns a phase slog attribute.
func PhaseAttr(phase string) slog.Attr { return telemetrycontract.PhaseAttr(phase) }

// AttrStage returns a bounded pipeline stage attribute.
func AttrStage(v string) attribute.KeyValue { return telemetrycontract.AttrStage(v) }

// AttrLanguage returns a bounded language attribute.
func AttrLanguage(v string) attribute.KeyValue { return telemetrycontract.AttrLanguage(v) }

// AttrSourceTool returns a bounded source_tool attribute.
func AttrSourceTool(v string) attribute.KeyValue { return telemetrycontract.AttrSourceTool(v) }

// Re-exported namespace, phase, log-key, dimension, span, and event constants
// from github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract.
const (
	DefaultServiceNamespace  = telemetrycontract.DefaultServiceNamespace
	DefaultSignalName        = telemetrycontract.DefaultSignalName
	InstrumentationScopeName = telemetrycontract.InstrumentationScopeName

	EventAuthIdentityStoreUnavailable = telemetrycontract.EventAuthIdentityStoreUnavailable
	EventPostgresDeadClientBound      = telemetrycontract.EventPostgresDeadClientBound
	EventPostgresStoreError           = telemetrycontract.EventPostgresStoreError

	LogKeyCollectorKind                 = telemetrycontract.LogKeyCollectorKind
	LogKeyDomain                        = telemetrycontract.LogKeyDomain
	LogKeyFailureClass                  = telemetrycontract.LogKeyFailureClass
	LogKeyGenerationID                  = telemetrycontract.LogKeyGenerationID
	LogKeyGraphReadError                = telemetrycontract.LogKeyGraphReadError
	LogKeyGraphReadQueryName            = telemetrycontract.LogKeyGraphReadQueryName
	LogKeyGraphReadStatementFingerprint = telemetrycontract.LogKeyGraphReadStatementFingerprint
	LogKeyGraphReadStatementHead        = telemetrycontract.LogKeyGraphReadStatementHead
	LogKeyOutcome                       = telemetrycontract.LogKeyOutcome
	LogKeyPartitionKey                  = telemetrycontract.LogKeyPartitionKey
	LogKeyPipelinePhase                 = telemetrycontract.LogKeyPipelinePhase
	LogKeyPostgresStoreError            = telemetrycontract.LogKeyPostgresStoreError
	LogKeyPostgresStoreOperation        = telemetrycontract.LogKeyPostgresStoreOperation
	LogKeyPostgresStoreSQLState         = telemetrycontract.LogKeyPostgresStoreSQLState
	LogKeyPostgresStoreStatementHead    = telemetrycontract.LogKeyPostgresStoreStatementHead
	LogKeyQuotaCollectorKind            = telemetrycontract.LogKeyQuotaCollectorKind
	LogKeyQuotaKind                     = telemetrycontract.LogKeyQuotaKind
	LogKeyQuotaLimit                    = telemetrycontract.LogKeyQuotaLimit
	LogKeyRequestID                     = telemetrycontract.LogKeyRequestID
	LogKeyResourceFingerprint           = telemetrycontract.LogKeyResourceFingerprint
	LogKeyResourceIdentityKind          = telemetrycontract.LogKeyResourceIdentityKind
	LogKeyResourceType                  = telemetrycontract.LogKeyResourceType
	LogKeyScopeID                       = telemetrycontract.LogKeyScopeID
	LogKeyScopeKind                     = telemetrycontract.LogKeyScopeKind
	LogKeySourceSystem                  = telemetrycontract.LogKeySourceSystem

	MetricDimensionAction              = telemetrycontract.MetricDimensionAction
	MetricDimensionBranch              = telemetrycontract.MetricDimensionBranch
	MetricDimensionCollectorInstanceID = telemetrycontract.MetricDimensionCollectorInstanceID
	MetricDimensionCollectorKind       = telemetrycontract.MetricDimensionCollectorKind
	MetricDimensionDecision            = telemetrycontract.MetricDimensionDecision
	MetricDimensionDomain              = telemetrycontract.MetricDimensionDomain
	MetricDimensionEventKind           = telemetrycontract.MetricDimensionEventKind
	MetricDimensionFailureClass        = telemetrycontract.MetricDimensionFailureClass
	MetricDimensionKind                = telemetrycontract.MetricDimensionKind
	MetricDimensionNodeLabel           = telemetrycontract.MetricDimensionNodeLabel
	MetricDimensionOperation           = telemetrycontract.MetricDimensionOperation
	MetricDimensionOutcome             = telemetrycontract.MetricDimensionOutcome
	MetricDimensionOwnershipFamily     = telemetrycontract.MetricDimensionOwnershipFamily
	MetricDimensionPack                = telemetrycontract.MetricDimensionPack
	MetricDimensionPatternClass        = telemetrycontract.MetricDimensionPatternClass
	MetricDimensionProvider            = telemetrycontract.MetricDimensionProvider
	MetricDimensionQuotaKind           = telemetrycontract.MetricDimensionQuotaKind
	MetricDimensionRead                = telemetrycontract.MetricDimensionRead
	MetricDimensionReason              = telemetrycontract.MetricDimensionReason
	MetricDimensionResult              = telemetrycontract.MetricDimensionResult
	MetricDimensionRoute               = telemetrycontract.MetricDimensionRoute
	MetricDimensionScopeClass          = telemetrycontract.MetricDimensionScopeClass
	MetricDimensionSource              = telemetrycontract.MetricDimensionSource
	MetricDimensionStatus              = telemetrycontract.MetricDimensionStatus
	MetricDimensionStatusClass         = telemetrycontract.MetricDimensionStatusClass
	MetricDimensionTable               = telemetrycontract.MetricDimensionTable

	PhaseEmission   = telemetrycontract.PhaseEmission
	PhaseParsing    = telemetrycontract.PhaseParsing
	PhaseProjection = telemetrycontract.PhaseProjection
	PhaseQuery      = telemetrycontract.PhaseQuery
	PhaseReduction  = telemetrycontract.PhaseReduction

	QuotaKindGenerationsPerHour = telemetrycontract.QuotaKindGenerationsPerHour

	ServiceChangedSinceGrantRefusalEmptyGrant = telemetrycontract.ServiceChangedSinceGrantRefusalEmptyGrant
	ServiceChangedSinceGrantRefusalNotGranted = telemetrycontract.ServiceChangedSinceGrantRefusalNotGranted

	SpanAttrChangedSinceChangedCount                   = telemetrycontract.SpanAttrChangedSinceChangedCount
	SpanAttrChangedSinceCurrentGenerationID            = telemetrycontract.SpanAttrChangedSinceCurrentGenerationID
	SpanAttrChangedSinceScopeID                        = telemetrycontract.SpanAttrChangedSinceScopeID
	SpanAttrChangedSinceSinceGenerationID              = telemetrycontract.SpanAttrChangedSinceSinceGenerationID
	SpanAttrChangedSinceUnavailable                    = telemetrycontract.SpanAttrChangedSinceUnavailable
	SpanAttrChangedSinceUnavailableReason              = telemetrycontract.SpanAttrChangedSinceUnavailableReason
	SpanAttrGenerationLifecycleActiveCount             = telemetrycontract.SpanAttrGenerationLifecycleActiveCount
	SpanAttrGenerationLifecycleFailureCount            = telemetrycontract.SpanAttrGenerationLifecycleFailureCount
	SpanAttrGenerationLifecycleResultCount             = telemetrycontract.SpanAttrGenerationLifecycleResultCount
	SpanAttrGenerationLifecycleTruncated               = telemetrycontract.SpanAttrGenerationLifecycleTruncated
	SpanAttrGraphReadAttempts                          = telemetrycontract.SpanAttrGraphReadAttempts
	SpanAttrGraphReadConfiguredDeadlineMS              = telemetrycontract.SpanAttrGraphReadConfiguredDeadlineMS
	SpanAttrGraphReadOutcome                           = telemetrycontract.SpanAttrGraphReadOutcome
	SpanAttrGraphReadQueryName                         = telemetrycontract.SpanAttrGraphReadQueryName
	SpanAttrGraphReadStatementFingerprint              = telemetrycontract.SpanAttrGraphReadStatementFingerprint
	SpanAttrServiceChangedSinceAmbiguousScopeCount     = telemetrycontract.SpanAttrServiceChangedSinceAmbiguousScopeCount
	SpanAttrServiceChangedSinceChangedCount            = telemetrycontract.SpanAttrServiceChangedSinceChangedCount
	SpanAttrServiceChangedSinceCurrentGenerationID     = telemetrycontract.SpanAttrServiceChangedSinceCurrentGenerationID
	SpanAttrServiceChangedSinceGrantRefused            = telemetrycontract.SpanAttrServiceChangedSinceGrantRefused
	SpanAttrServiceChangedSinceGrantRefusedReason      = telemetrycontract.SpanAttrServiceChangedSinceGrantRefusedReason
	SpanAttrServiceChangedSinceServiceID               = telemetrycontract.SpanAttrServiceChangedSinceServiceID
	SpanAttrServiceChangedSinceSinceGenerationID       = telemetrycontract.SpanAttrServiceChangedSinceSinceGenerationID
	SpanAttrServiceChangedSinceUnattributed            = telemetrycontract.SpanAttrServiceChangedSinceUnattributed
	SpanAttrServiceChangedSinceUnavailable             = telemetrycontract.SpanAttrServiceChangedSinceUnavailable
	SpanAttrVulnerabilitySuppressionMutationOutcome    = telemetrycontract.SpanAttrVulnerabilitySuppressionMutationOutcome
	SpanAttrWorkItemEvidenceMetadataWarningCount       = telemetrycontract.SpanAttrWorkItemEvidenceMetadataWarningCount
	SpanAttrWorkItemEvidenceMissingCount               = telemetrycontract.SpanAttrWorkItemEvidenceMissingCount
	SpanAttrWorkItemEvidencePermissionHiddenCount      = telemetrycontract.SpanAttrWorkItemEvidencePermissionHiddenCount
	SpanAttrWorkItemEvidenceQueryCount                 = telemetrycontract.SpanAttrWorkItemEvidenceQueryCount
	SpanAttrWorkItemEvidenceRejectedUnsafePayloadCount = telemetrycontract.SpanAttrWorkItemEvidenceRejectedUnsafePayloadCount
	SpanAttrWorkItemEvidenceResultCount                = telemetrycontract.SpanAttrWorkItemEvidenceResultCount
	SpanAttrWorkItemEvidenceStaleCount                 = telemetrycontract.SpanAttrWorkItemEvidenceStaleCount
	SpanAttrWorkItemEvidenceTruncated                  = telemetrycontract.SpanAttrWorkItemEvidenceTruncated
	SpanAttrWorkItemEvidenceUnsupportedLinkTypeCount   = telemetrycontract.SpanAttrWorkItemEvidenceUnsupportedLinkTypeCount

	SpanPostgresExec                                = telemetrycontract.SpanPostgresExec
	SpanQueryAWSRuntimeDriftFindings                = telemetrycontract.SpanQueryAWSRuntimeDriftFindings
	SpanQueryAdmissionDecisions                     = telemetrycontract.SpanQueryAdmissionDecisions
	SpanQueryAdvisoryCatalog                        = telemetrycontract.SpanQueryAdvisoryCatalog
	SpanQueryAdvisoryEvidence                       = telemetrycontract.SpanQueryAdvisoryEvidence
	SpanQueryCICDDeploymentsList                    = telemetrycontract.SpanQueryCICDDeploymentsList
	SpanQueryCICDRunCorrelationAggregate            = telemetrycontract.SpanQueryCICDRunCorrelationAggregate
	SpanQueryCICDRunCorrelations                    = telemetrycontract.SpanQueryCICDRunCorrelations
	SpanQueryCICDRunsList                           = telemetrycontract.SpanQueryCICDRunsList
	SpanQueryCallGraphMetrics                       = telemetrycontract.SpanQueryCallGraphMetrics
	SpanQueryChangeSurfaceInvestigation             = telemetrycontract.SpanQueryChangeSurfaceInvestigation
	SpanQueryCloudDNSRecords                        = telemetrycontract.SpanQueryCloudDNSRecords
	SpanQueryCloudInventoryReadback                 = telemetrycontract.SpanQueryCloudInventoryReadback
	SpanQueryCloudResourceList                      = telemetrycontract.SpanQueryCloudResourceList
	SpanQueryCloudRuntimeDriftFindings              = telemetrycontract.SpanQueryCloudRuntimeDriftFindings
	SpanQueryCodeDivergence                         = telemetrycontract.SpanQueryCodeDivergence
	SpanQueryCodeScanningAlertsList                 = telemetrycontract.SpanQueryCodeScanningAlertsList
	SpanQueryCodeStructuralInventory                = telemetrycontract.SpanQueryCodeStructuralInventory
	SpanQueryCodeTopicInvestigation                 = telemetrycontract.SpanQueryCodeTopicInvestigation
	SpanQueryCodeTopicPartition                     = telemetrycontract.SpanQueryCodeTopicPartition
	SpanQueryCodeownersOwnership                    = telemetrycontract.SpanQueryCodeownersOwnership
	SpanQueryContainerImageIdentities               = telemetrycontract.SpanQueryContainerImageIdentities
	SpanQueryContainerImageIdentityAggregate        = telemetrycontract.SpanQueryContainerImageIdentityAggregate
	SpanQueryContainerImageList                     = telemetrycontract.SpanQueryContainerImageList
	SpanQueryContainerImageTagHistory               = telemetrycontract.SpanQueryContainerImageTagHistory
	SpanQueryDeadCodeInvestigation                  = telemetrycontract.SpanQueryDeadCodeInvestigation
	SpanQueryDeadIaC                                = telemetrycontract.SpanQueryDeadIaC
	SpanQueryDependencies                           = telemetrycontract.SpanQueryDependencies
	SpanQueryDeploymentConfig                       = telemetrycontract.SpanQueryDeploymentConfig
	SpanQueryDocumentationAggregate                 = telemetrycontract.SpanQueryDocumentationAggregate
	SpanQueryDocumentationEvidencePacket            = telemetrycontract.SpanQueryDocumentationEvidencePacket
	SpanQueryDocumentationFacts                     = telemetrycontract.SpanQueryDocumentationFacts
	SpanQueryDocumentationFindings                  = telemetrycontract.SpanQueryDocumentationFindings
	SpanQueryDocumentationPacketFreshness           = telemetrycontract.SpanQueryDocumentationPacketFreshness
	SpanQueryDocumentationSearch                    = telemetrycontract.SpanQueryDocumentationSearch
	SpanQueryEcosystemDependencyGraph               = telemetrycontract.SpanQueryEcosystemDependencyGraph
	SpanQueryEntityMap                              = telemetrycontract.SpanQueryEntityMap
	SpanQueryEvidenceCitationPacket                 = telemetrycontract.SpanQueryEvidenceCitationPacket
	SpanQueryFreshnessChangedSince                  = telemetrycontract.SpanQueryFreshnessChangedSince
	SpanQueryFreshnessGenerationLifecycle           = telemetrycontract.SpanQueryFreshnessGenerationLifecycle
	SpanQueryFreshnessServiceChangedSince           = telemetrycontract.SpanQueryFreshnessServiceChangedSince
	SpanQueryGraphEntityInventory                   = telemetrycontract.SpanQueryGraphEntityInventory
	SpanQueryGraphSummaryPacket                     = telemetrycontract.SpanQueryGraphSummaryPacket
	SpanQueryHardcodedSecretInvestigation           = telemetrycontract.SpanQueryHardcodedSecretInvestigation
	SpanQueryHostBlastRadius                        = telemetrycontract.SpanQueryHostBlastRadius
	SpanQueryHybridRerank                           = telemetrycontract.SpanQueryHybridRerank
	SpanQueryIaCManagementExplanation               = telemetrycontract.SpanQueryIaCManagementExplanation
	SpanQueryIaCManagementStatus                    = telemetrycontract.SpanQueryIaCManagementStatus
	SpanQueryIaCResources                           = telemetrycontract.SpanQueryIaCResources
	SpanQueryIaCTerraformImportPlan                 = telemetrycontract.SpanQueryIaCTerraformImportPlan
	SpanQueryIaCUnmanagedResources                  = telemetrycontract.SpanQueryIaCUnmanagedResources
	SpanQueryImportDependencyInvestigation          = telemetrycontract.SpanQueryImportDependencyInvestigation
	SpanQueryIncidentContext                        = telemetrycontract.SpanQueryIncidentContext
	SpanQueryIncidentList                           = telemetrycontract.SpanQueryIncidentList
	SpanQueryInfraRelationships                     = telemetrycontract.SpanQueryInfraRelationships
	SpanQueryInfraResourceAggregate                 = telemetrycontract.SpanQueryInfraResourceAggregate
	SpanQueryInfraResourceSearch                    = telemetrycontract.SpanQueryInfraResourceSearch
	SpanQueryKubernetesCorrelations                 = telemetrycontract.SpanQueryKubernetesCorrelations
	SpanQueryKubernetesResourceSummary              = telemetrycontract.SpanQueryKubernetesResourceSummary
	SpanQueryKubernetesResources                    = telemetrycontract.SpanQueryKubernetesResources
	SpanQueryKubernetesTopology                     = telemetrycontract.SpanQueryKubernetesTopology
	SpanQueryLanguageQuery                          = telemetrycontract.SpanQueryLanguageQuery
	SpanQueryManifestDependencies                   = telemetrycontract.SpanQueryManifestDependencies
	SpanQueryObservabilityCoverageCorrelations      = telemetrycontract.SpanQueryObservabilityCoverageCorrelations
	SpanQueryObservabilityDashboardsList            = telemetrycontract.SpanQueryObservabilityDashboardsList
	SpanQueryObservabilityRulesList                 = telemetrycontract.SpanQueryObservabilityRulesList
	SpanQueryObservabilitySignalsList               = telemetrycontract.SpanQueryObservabilitySignalsList
	SpanQueryOwnershipResolve                       = telemetrycontract.SpanQueryOwnershipResolve
	SpanQueryPackageRegistryAggregate               = telemetrycontract.SpanQueryPackageRegistryAggregate
	SpanQueryPackageRegistryCorrelations            = telemetrycontract.SpanQueryPackageRegistryCorrelations
	SpanQueryPackageRegistryDependencies            = telemetrycontract.SpanQueryPackageRegistryDependencies
	SpanQueryPackageRegistryDependencyChains        = telemetrycontract.SpanQueryPackageRegistryDependencyChains
	SpanQueryPackageRegistryPackages                = telemetrycontract.SpanQueryPackageRegistryPackages
	SpanQueryPackageRegistryVersions                = telemetrycontract.SpanQueryPackageRegistryVersions
	SpanQueryPagerDutyEscalationPoliciesList        = telemetrycontract.SpanQueryPagerDutyEscalationPoliciesList
	SpanQueryPagerDutyOnCallRead                    = telemetrycontract.SpanQueryPagerDutyOnCallRead
	SpanQueryPagerDutyServicesList                  = telemetrycontract.SpanQueryPagerDutyServicesList
	SpanQueryReadCache                              = telemetrycontract.SpanQueryReadCache
	SpanQueryRelationshipEvidence                   = telemetrycontract.SpanQueryRelationshipEvidence
	SpanQueryReplatformingOwnership                 = telemetrycontract.SpanQueryReplatformingOwnership
	SpanQueryReplatformingPlan                      = telemetrycontract.SpanQueryReplatformingPlan
	SpanQueryReplatformingPosture                   = telemetrycontract.SpanQueryReplatformingPosture
	SpanQueryReplatformingRogueResources            = telemetrycontract.SpanQueryReplatformingRogueResources
	SpanQueryReplatformingRollups                   = telemetrycontract.SpanQueryReplatformingRollups
	SpanQueryReplatformingSelectors                 = telemetrycontract.SpanQueryReplatformingSelectors
	SpanQueryRepositoryDeployedInfrastructure       = telemetrycontract.SpanQueryRepositoryDeployedInfrastructure
	SpanQueryRepositoryWorkingContext               = telemetrycontract.SpanQueryRepositoryWorkingContext
	SpanQueryResourceInvestigation                  = telemetrycontract.SpanQueryResourceInvestigation
	SpanQueryResourceToCodeTraversal                = telemetrycontract.SpanQueryResourceToCodeTraversal
	SpanQueryRuntimeDeclarations                    = telemetrycontract.SpanQueryRuntimeDeclarations
	SpanQuerySBOMAttestationAttachmentAggregate     = telemetrycontract.SpanQuerySBOMAttestationAttachmentAggregate
	SpanQuerySBOMAttestationAttachments             = telemetrycontract.SpanQuerySBOMAttestationAttachments
	SpanQuerySBOMComponentsList                     = telemetrycontract.SpanQuerySBOMComponentsList
	SpanQuerySSMHostInventoryReadback               = telemetrycontract.SpanQuerySSMHostInventoryReadback
	SpanQuerySSMHostInventorySummary                = telemetrycontract.SpanQuerySSMHostInventorySummary
	SpanQuerySecretScanningAlertsList               = telemetrycontract.SpanQuerySecretScanningAlertsList
	SpanQuerySecretsIAMIdentityTrustChains          = telemetrycontract.SpanQuerySecretsIAMIdentityTrustChains
	SpanQuerySecretsIAMPostureGaps                  = telemetrycontract.SpanQuerySecretsIAMPostureGaps
	SpanQuerySecretsIAMPostureSummary               = telemetrycontract.SpanQuerySecretsIAMPostureSummary
	SpanQuerySecretsIAMPrivilegePostureObservations = telemetrycontract.SpanQuerySecretsIAMPrivilegePostureObservations
	SpanQuerySecretsIAMSecretAccessPaths            = telemetrycontract.SpanQuerySecretsIAMSecretAccessPaths
	SpanQuerySecurityAlertReconciliationAggregate   = telemetrycontract.SpanQuerySecurityAlertReconciliationAggregate
	SpanQuerySecurityCVECorrelation                 = telemetrycontract.SpanQuerySecurityCVECorrelation
	SpanQuerySecurityComputePostureList             = telemetrycontract.SpanQuerySecurityComputePostureList
	SpanQuerySecurityComputePostureSummary          = telemetrycontract.SpanQuerySecurityComputePostureSummary
	SpanQuerySecurityEdgeCloudflare                 = telemetrycontract.SpanQuerySecurityEdgeCloudflare
	SpanQuerySecurityFindings                       = telemetrycontract.SpanQuerySecurityFindings
	SpanQuerySecurityFindingsCoverage               = telemetrycontract.SpanQuerySecurityFindingsCoverage
	SpanQuerySecurityFindingsSummary                = telemetrycontract.SpanQuerySecurityFindingsSummary
	SpanQuerySecurityGroups                         = telemetrycontract.SpanQuerySecurityGroups
	SpanQuerySecurityPosture                        = telemetrycontract.SpanQuerySecurityPosture
	SpanQuerySecurityRemediationProgress            = telemetrycontract.SpanQuerySecurityRemediationProgress
	SpanQuerySecurityRemediationResources           = telemetrycontract.SpanQuerySecurityRemediationResources
	SpanQuerySecurityRemediationTopActions          = telemetrycontract.SpanQuerySecurityRemediationTopActions
	SpanQuerySecurityTrustedAdvisorChecks           = telemetrycontract.SpanQuerySecurityTrustedAdvisorChecks
	SpanQuerySecurityTrustedAdvisorResources        = telemetrycontract.SpanQuerySecurityTrustedAdvisorResources
	SpanQuerySecurityTrustedAdvisorSummary          = telemetrycontract.SpanQuerySecurityTrustedAdvisorSummary
	SpanQuerySemanticEvidence                       = telemetrycontract.SpanQuerySemanticEvidence
	SpanQuerySemanticSearch                         = telemetrycontract.SpanQuerySemanticSearch
	SpanQuerySemanticSearchPersistedIndex           = telemetrycontract.SpanQuerySemanticSearchPersistedIndex
	SpanQuerySemanticSearchVectorReady              = telemetrycontract.SpanQuerySemanticSearchVectorReady
	SpanQueryServiceCatalogCorrelations             = telemetrycontract.SpanQueryServiceCatalogCorrelations
	SpanQuerySupplyChainImpactAggregate             = telemetrycontract.SpanQuerySupplyChainImpactAggregate
	SpanQuerySupplyChainImpactExplanation           = telemetrycontract.SpanQuerySupplyChainImpactExplanation
	SpanQuerySupplyChainImpactFindings              = telemetrycontract.SpanQuerySupplyChainImpactFindings
	SpanQuerySupplyChainSecurityAlerts              = telemetrycontract.SpanQuerySupplyChainSecurityAlerts
	SpanQueryTerraformConfigStateDriftFindings      = telemetrycontract.SpanQueryTerraformConfigStateDriftFindings
	SpanQueryTerraformModules                       = telemetrycontract.SpanQueryTerraformModules
	SpanQueryTerraformProviders                     = telemetrycontract.SpanQueryTerraformProviders
	SpanQueryToxicCombinations                      = telemetrycontract.SpanQueryToxicCombinations
	SpanQueryVaultInventory                         = telemetrycontract.SpanQueryVaultInventory
	SpanQueryVulnerabilitySuppressionMutation       = telemetrycontract.SpanQueryVulnerabilitySuppressionMutation
	SpanQueryWorkItemDetail                         = telemetrycontract.SpanQueryWorkItemDetail
	SpanQueryWorkItemEvidence                       = telemetrycontract.SpanQueryWorkItemEvidence
	SpanQueryWorkItemsList                          = telemetrycontract.SpanQueryWorkItemsList

	SpanReducerAWSRuntimeDriftEvidenceLoad        = telemetrycontract.SpanReducerAWSRuntimeDriftEvidenceLoad
	SpanReducerCodeDriftedEvidenceLoad            = telemetrycontract.SpanReducerCodeDriftedEvidenceLoad
	SpanReducerMultiCloudRuntimeDriftEvidenceLoad = telemetrycontract.SpanReducerMultiCloudRuntimeDriftEvidenceLoad

	VulnerabilitySuppressionMutationOutcomeCreated    = telemetrycontract.VulnerabilitySuppressionMutationOutcomeCreated
	VulnerabilitySuppressionMutationOutcomeRejected   = telemetrycontract.VulnerabilitySuppressionMutationOutcomeRejected
	VulnerabilitySuppressionMutationOutcomeStoreError = telemetrycontract.VulnerabilitySuppressionMutationOutcomeStoreError
	VulnerabilitySuppressionMutationOutcomeUnchanged  = telemetrycontract.VulnerabilitySuppressionMutationOutcomeUnchanged

	WorkflowStatsAnalyzeSiteEnqueue = telemetrycontract.WorkflowStatsAnalyzeSiteEnqueue
	WorkflowStatsAnalyzeSiteGuarded = telemetrycontract.WorkflowStatsAnalyzeSiteGuarded
)
