// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"context"
	"errors"
	"math"
	"runtime/debug"

	"go.opentelemetry.io/otel/metric"
)

// Instruments holds the slim OpenTelemetry metric instruments required by
// eshu-api's query, auth, ask, read-store, and admin-mutation packages.
type Instruments struct {
	AdminReplayLedgerOutcomes                     metric.Int64Counter
	AdminReplayLedgerStrandedInProgress           metric.Int64Gauge
	AdvisoryCatalogReadRoute                      metric.Int64Counter
	AuthBootstrapCredentialGeneratedTotal         metric.Int64Counter
	AuthBootstrapSeedTotal                        metric.Int64Counter
	AuthIdentityStoreUnavailable                  metric.Int64Counter
	AuthRequireSSOLoginGateTotal                  metric.Int64Counter
	AuthSecretOpenTotal                           metric.Int64Counter
	AuthSecretSealTotal                           metric.Int64Counter
	AuthSetupWizardTotal                          metric.Int64Counter
	AuthSignInPolicyGuardrailTotal                metric.Int64Counter
	CICDRunCorrelations                           metric.Int64Counter
	CanonicalWrites                               metric.Int64Counter
	ChangedSinceLedgerReads                       metric.Int64Counter
	CollectorTerminalFailureAcknowledgements      metric.Int64Counter
	ConfigArtifactCandidates                      metric.Int64Counter
	ConfigArtifactReads                           metric.Int64Counter
	ConfigArtifactShadowCompare                   metric.Int64Counter
	ConfigStateDriftRepoReopenOutcomes            metric.Int64Counter
	ConfigStateDriftRuntimeTriggerFailures        metric.Int64Counter
	ContentSearchNoProgress                       metric.Int64Counter
	ContentSearchScoped                           metric.Int64Counter
	ContentSearchScopedDuration                   metric.Float64Histogram
	ContentSearchStepCancel                       metric.Int64Counter
	ContentSearchTailCancel                       metric.Int64Counter
	ContentSearchUnscoped                         metric.Int64Counter
	ContentSearchUnscopedDuration                 metric.Float64Histogram
	ContentSearchUnscopedOverrun                  metric.Float64Histogram
	CorrelationDriftIntentsEnqueued               metric.Int64Counter
	CrossplaneRedrivePagesProcessed               metric.Int64Counter
	CrossplaneRedriveSweeps                       metric.Int64Counter
	CrossplaneRedriveTargetsEnqueued              metric.Int64Counter
	DependencyListDuration                        metric.Float64Histogram
	DependencyListErrors                          metric.Int64Counter
	DeploymentConfigQueryDuration                 metric.Float64Histogram
	DeploymentConfigQueryErrors                   metric.Int64Counter
	DerivedScopeCommitsRefused                    metric.Int64Counter
	DerivedScopesPurged                           metric.Int64Counter
	DocumentationClaimCandidates                  metric.Int64Counter
	DocumentationClaimsSuppressed                 metric.Int64Counter
	DocumentationDriftFindings                    metric.Int64Counter
	DocumentationDriftGenerationDuration          metric.Float64Histogram
	DocumentationEntityMentions                   metric.Int64Counter
	EcosystemDependencyGraphDuration              metric.Float64Histogram
	EcosystemDependencyGraphErrors                metric.Int64Counter
	EntityContextResolution                       metric.Int64Counter
	GoFenceAdvisoryLockTimeouts                   metric.Int64Counter
	GoFenceAdvisoryLockWait                       metric.Float64Histogram
	HardcodedSecretReads                          metric.Int64Counter
	IdentityCacheFlightWaiterTotal                metric.Int64Counter
	IdentityCacheHitTotal                         metric.Int64Counter
	IdentityCacheLoadRetryTotal                   metric.Int64Counter
	IdentityCacheMissTotal                        metric.Int64Counter
	IdentityCachePassthroughTotal                 metric.Int64Counter
	IdentityCacheProbeDuration                    metric.Float64Histogram
	IdentityCacheReloadDuration                   metric.Float64Histogram
	IdentityCacheReloadTotal                      metric.Int64Counter
	InfraInventoryReads                           metric.Int64Counter
	InfraSearchKeyIndexOnline                     metric.Int64Gauge
	InfraSearchKeyReady                           metric.Int64Gauge
	InfraSearchKeyUnkeyedNodes                    metric.Int64Gauge
	InfraSearchPath                               metric.Int64Counter
	InvariantViolations                           metric.Int64Counter
	KubernetesCorrelations                        metric.Int64Counter
	LanguageQueryMetadataRows                     metric.Int64Counter
	LiveActivityQueryDuration                     metric.Float64Histogram
	LiveActivityQueryErrors                       metric.Int64Counter
	ManifestDependencyListDuration                metric.Float64Histogram
	ManifestDependencyListErrors                  metric.Int64Counter
	NVDBaselineControlTransitions                 metric.Int64Counter
	NVDBaselinePaused                             metric.Int64Gauge
	NVDBaselineTripTransitions                    metric.Int64Counter
	Neo4jQueryDuration                            metric.Float64Histogram
	OIDCBearerValidationTotal                     metric.Int64Counter
	OIDCLoginThrottled                            metric.Int64Counter
	OperatorRepositoryRetirements                 metric.Int64Counter
	OperatorRepositoryRetirementsPurged           metric.Int64Counter
	PackageManifestDependencyReadDeltaUnion       metric.Int64Counter
	PackageManifestDependencyReadDuration         metric.Float64Histogram
	PackageManifestDependencyReadPages            metric.Int64Histogram
	PostgresQueryDuration                         metric.Float64Histogram
	ProjectorDeltaUnion                           metric.Int64Counter
	ProjectorDeltaUnionFacts                      metric.Int64Histogram
	QueryChangedSincePoisonedLinksDuration        metric.Float64Histogram
	QueryChangedSincePoisonedLinksErrors          metric.Int64Counter
	QueryImpactOwnershipCheckDuration             metric.Float64Histogram
	QueryImpactScopedPathsWithheld                metric.Int64Counter
	QueryInputInvalidFactsDuration                metric.Float64Histogram
	QueryInputInvalidFactsErrors                  metric.Int64Counter
	QueryK8sSelectCandidateScanTruncated          metric.Int64Counter
	QueryOCIRegistryTruthTruncated                metric.Int64Counter
	QueryReadCacheBytes                           metric.Int64Gauge
	QueryReadCacheEntries                         metric.Int64Gauge
	QueryReadCacheEvictions                       metric.Int64Counter
	QueryReadCacheRequests                        metric.Int64Counter
	QueryResourceToCodeTraversalDuration          metric.Float64Histogram
	QueryScopeGrantInlineCapped                   metric.Int64Counter
	QueryScopedGrantDenied                        metric.Int64Counter
	QuerySecurityAlertEmptyAnswers                metric.Int64Counter
	RecoveryDeltaActiveScopes                     metric.Int64Counter
	RecoveryScopesSkipped                         metric.Int64Counter
	ReducerRequeueTotal                           metric.Int64Counter
	RelationshipBreakdownInFlight                 metric.Int64UpDownCounter
	RelationshipBreakdownPermitWaitDuration       metric.Float64Histogram
	RelationshipBreakdownQueued                   metric.Int64UpDownCounter
	RepositoryFreshnessQueryDuration              metric.Float64Histogram
	RepositoryFreshnessQueryErrors                metric.Int64Counter
	RuntimeDeclarationQueryDuration               metric.Float64Histogram
	RuntimeDeclarationQueryExcluded               metric.Int64Counter
	ServiceCatalogCorrelations                    metric.Int64Counter
	ServiceCatalogRuntimeRetrigger                metric.Int64Counter
	ServiceStorySectionWithheld                   metric.Int64Counter
	StatusSnapshotReadDuration                    metric.Float64Histogram
	StatusSummaryReadAge                          metric.Float64Histogram
	StatusSummaryReads                            metric.Int64Counter
	StatusSummaryScrapes                          metric.Int64Counter
	SupersededGenerationFence                     metric.Int64Counter
	SupplyChainImpactActiveEvidenceBranchDuration metric.Float64Histogram
	SupplyChainImpactActiveEvidenceBranchRows     metric.Int64Counter
	SupplyChainImpactActiveEvidenceGuardRows      metric.Int64Counter
	SupplyChainImpactActiveEvidencePayloadBytes   metric.Int64Histogram
	SupplyChainImpactFanOut                       metric.Int64Counter
	SupplyChainImpactReadDuration                 metric.Float64Histogram
	SupplyChainImpactReadRoute                    metric.Int64Counter
	SupplyChainImpactSupportsReads                metric.Int64Counter
	TerraformBackendCanonicalReadDuration         metric.Float64Histogram
	TerraformCatalogQueryDuration                 metric.Float64Histogram
	TerraformStateTagCorrelations                 metric.Int64Counter
	WorkflowClaimQuotaExceeded                    metric.Int64Counter
	WorkflowClaimQuotaUnreadableFallback          metric.Int64Counter
	WorkflowUnclaimedRetired                      metric.Int64Counter
}

// NewInstruments registers eshu-api's slim Instruments set on meter.
func NewInstruments(meter metric.Meter) (*Instruments, error) {
	if meter == nil {
		return nil, errors.New("telemetry: meter is required")
	}
	inst := &Instruments{}
	if err := registerInt64Counters(meter, counterSpecs(inst)); err != nil {
		return nil, err
	}
	if err := registerInt64Gauges(meter, gaugeSpecs(inst)); err != nil {
		return nil, err
	}
	if err := registerInt64UpDowns(meter, upDownSpecs(inst)); err != nil {
		return nil, err
	}
	if err := registerFloat64Histograms(meter, float64HistSpecs(inst)); err != nil {
		return nil, err
	}
	if err := registerInt64Histograms(meter, int64HistSpecs(inst)); err != nil {
		return nil, err
	}
	return inst, nil
}

// RecordGOMEMLIMIT registers the eshu_dp_gomemlimit_bytes observable gauge on
// meter so Prometheus scrapes always declare an eshu_dp_ metric family. A nil
// meter is a no-op, matching upstream telemetry.RecordGOMEMLIMIT.
func RecordGOMEMLIMIT(meter metric.Meter) error {
	if meter == nil {
		return nil
	}
	_, err := meter.Int64ObservableGauge(
		"eshu_dp_gomemlimit_bytes",
		metric.WithDescription("Effective Go runtime memory limit (GOMEMLIMIT) in bytes; 0 when no limit is set"),
		metric.WithUnit("By"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			limit := debug.SetMemoryLimit(-1)
			if limit == math.MaxInt64 {
				limit = 0
			}
			o.Observe(limit)
			return nil
		}),
	)
	return err
}
