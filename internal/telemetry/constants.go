// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import "fmt"

// Metric dimension keys not yet hoisted into runtimecontract/telemetrycontract.
const (
	MetricDimensionCaller        = "caller"
	MetricDimensionCoverageState = "coverage_state"
	MetricDimensionInvariant     = "invariant"
	MetricDimensionMetadataPath  = "metadata_path"
	MetricDimensionModelKey      = "model_key"
	MetricDimensionResolvedBy    = "resolved_by"
	MetricDimensionSearchPath    = "search_path"
	MetricDimensionSourceSystem  = "source_system"

	SpanTerraformStateDiscoveryResolve = "tfstate.discovery.resolve"
	SpanQueryCodeDetectChanges         = "query.code.detect_changes"
	SpanQueryCodeRepoMap               = "query.code.repo_map"
)

// Closed admin replay-ledger operation and outcome labels.
const (
	AdminReplayLedgerOperationAcknowledge        = "acknowledge"
	AdminReplayLedgerOperationBackfill           = "backfill"
	AdminReplayLedgerOperationDeadLetter         = "dead_letter"
	AdminReplayLedgerOperationRecoverGenerations = "recover_generations"
	AdminReplayLedgerOperationReindex            = "reindex"
	AdminReplayLedgerOperationReopen             = "reopen"
	AdminReplayLedgerOperationReplay             = "replay"
	AdminReplayLedgerOperationSkip               = "skip"

	AdminReplayLedgerOutcomeClaimed          = "claimed"
	AdminReplayLedgerOutcomeDuplicate        = "duplicate"
	AdminReplayLedgerOutcomeExpiredReclaimed = "expired_reclaimed"
	AdminReplayLedgerOutcomeInProgress       = "in_progress"
	AdminReplayLedgerOutcomeKeyReuse         = "key_reuse"
)

// Closed config-artifact read, candidate, and shadow-compare labels.
const (
	ConfigArtifactCandidateOutcomeHydrated      = "hydrated"
	ConfigArtifactCandidateOutcomeListTruncated = "list_truncated"
	ConfigArtifactCandidateOutcomeUnhydrated    = "unhydrated"

	ConfigArtifactReadSourceStored = "stored"
	ConfigArtifactReadSourceLive   = "live"

	ConfigArtifactReadReasonTrusted        = "trusted"
	ConfigArtifactReadReasonMissing        = "missing"
	ConfigArtifactReadReasonStaleVersion   = "stale_version"
	ConfigArtifactReadReasonStaleExtractor = "stale_extractor"
	ConfigArtifactReadReasonFailed         = "failed"
	ConfigArtifactReadReasonModeLive       = "mode_live"
	ConfigArtifactReadReasonStoredError    = "stored_error"

	ConfigArtifactShadowCompareOutcomeMatch         = "match"
	ConfigArtifactShadowCompareOutcomeMismatch      = "mismatch"
	ConfigArtifactShadowCompareOutcomeStoredMissing = "stored_missing"
)

// ConfigArtifactShadowCompareOutcomes returns the closed shadow-compare outcome
// vocabulary in declaration order.
func ConfigArtifactShadowCompareOutcomes() []string {
	return []string{
		ConfigArtifactShadowCompareOutcomeMatch,
		ConfigArtifactShadowCompareOutcomeMismatch,
		ConfigArtifactShadowCompareOutcomeStoredMissing,
	}
}

// Closed config_state_drift repository-reopen outcome labels.
const (
	ConfigStateDriftRepoReopenOutcomeAmbiguousSkipped = "ambiguous_skipped"
	ConfigStateDriftRepoReopenOutcomeError            = "error"
	ConfigStateDriftRepoReopenOutcomeNoActiveTargets  = "no_active_targets"
	ConfigStateDriftRepoReopenOutcomeNonTFCleared     = "non_tf_cleared"
	ConfigStateDriftRepoReopenOutcomeNonTFSkip        = "non_tf_skip"
	ConfigStateDriftRepoReopenOutcomeReopened         = "reopened"
	ConfigStateDriftRepoReopenOutcomeSuperseded       = "superseded"
	ConfigStateDriftRepoReopenOutcomeUnchanged        = "unchanged"
	ConfigStateDriftRepoReopenOutcomeUnownedSkipped   = "unowned_skipped"
)

// Closed ecosystem dependency-graph scope and outcome labels.
const (
	EcosystemDependencyGraphScopePlatform  = "platform"
	EcosystemDependencyGraphScopeConnected = "connected"
	EcosystemDependencyGraphScopeAll       = "all"

	EcosystemDependencyGraphOutcomeOK    = "ok"
	EcosystemDependencyGraphOutcomeError = "error"
)

// Closed fan-out read kind labels.
const (
	FanOutReadKindHolders         = "holders"
	FanOutReadKindHoldersKeyRange = "holders_key_range"
)

// Closed NVD baseline control actions and trip transitions.
const (
	NVDBaselineOutcomeOther = "other"

	NVDBaselineControlActionPaused  = "paused"
	NVDBaselineControlActionResumed = "resumed"

	NVDBaselineTripOpened       = "opened"
	NVDBaselineTripPaged        = "paged"
	NVDBaselineTripEligible     = "eligible"
	NVDBaselineTripClosed       = "closed"
	NVDBaselineTripCloseRefused = "close_refused"
)

// Closed query read-cache route families, outcomes, and eviction reasons.
const (
	QueryReadCacheFamilySecurity       = "security"
	QueryReadCacheFamilyCloudResources = "cloud_resources"
	QueryReadCacheFamilySupplyChain    = "supply_chain"
	QueryReadCacheFamilyStatus         = "status"

	QueryReadCacheOutcomeHit         = "hit"
	QueryReadCacheOutcomeNotModified = "not_modified"
	QueryReadCacheOutcomeMiss        = "miss"
	QueryReadCacheOutcomeCoalesced   = "coalesced"
	QueryReadCacheOutcomeBypass      = "bypass"
	QueryReadCacheOutcomeCanceled    = "canceled"
	QueryReadCacheOutcomeError       = "error"

	QueryReadCacheEvictionExpired  = "expired"
	QueryReadCacheEvictionCapacity = "capacity"
	QueryReadCacheEvictionPurge    = "purge"
)

// RequeueReason is the closed vocabulary for reducer requeue telemetry.
type RequeueReason string

// Closed reducer requeue reasons.
const (
	RequeueReasonAdminReopen        RequeueReason = "admin_reopen"
	RequeueReasonAdminReplay        RequeueReason = "admin_replay"
	RequeueReasonCrossScopeReplay   RequeueReason = "cross_scope_replay"
	RequeueReasonFanoutHolder       RequeueReason = "fanout_holder"
	RequeueReasonRecoveryRedrive    RequeueReason = "recovery_redrive"
	RequeueReasonRetouchNewEvidence RequeueReason = "retouch_new_evidence"
)

// Validate reports whether r is one of the closed reducer requeue reasons.
func (r RequeueReason) Validate() error {
	switch r {
	case RequeueReasonAdminReopen,
		RequeueReasonAdminReplay,
		RequeueReasonCrossScopeReplay,
		RequeueReasonFanoutHolder,
		RequeueReasonRecoveryRedrive,
		RequeueReasonRetouchNewEvidence:
		return nil
	default:
		return fmt.Errorf("unknown requeue reason %q", string(r))
	}
}

// SQLLiteral returns the validated single-quoted SQL literal for r, panicking
// on any unknown value so call sites cannot inject arbitrary SQL.
func (r RequeueReason) SQLLiteral() string {
	if err := r.Validate(); err != nil {
		panic(err)
	}
	return "'" + string(r) + "'"
}

// Closed runtime-declaration query operation and outcome labels.
const (
	RuntimeDeclarationOperationList            = "list"
	RuntimeDeclarationOperationExcludedCount   = "excluded_count"
	RuntimeDeclarationOperationRepositoryNames = "repository_names"
	RuntimeDeclarationOperationContextSection  = "context_section"

	RuntimeDeclarationOutcomeOK    = "ok"
	RuntimeDeclarationOutcomeError = "error"
)

// Closed supply-chain impact supports read reader and outcome labels.
const (
	SupplyChainImpactSupportsReaderFanoutHolders         = "fanout_holders"
	SupplyChainImpactSupportsReaderFanoutHoldersKeyRange = "fanout_holders_key_range"
	SupplyChainImpactSupportsReaderFanoutHolderMass      = "fanout_holder_mass"
	SupplyChainImpactSupportsReaderFactWriteStop         = "fact_write_stop"

	SupplyChainImpactSupportsReadServed   = "served"
	SupplyChainImpactSupportsReadNotReady = "not_ready"
	SupplyChainImpactSupportsReadFailed   = "failed"
)
