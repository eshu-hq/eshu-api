// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"context"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	nvdBaselineControlActions = [...]string{
		NVDBaselineControlActionPaused,
		NVDBaselineControlActionResumed,
	}
	nvdBaselineTripTransitions = [...]string{
		NVDBaselineTripOpened,
		NVDBaselineTripPaged,
		NVDBaselineTripEligible,
		NVDBaselineTripClosed,
		NVDBaselineTripCloseRefused,
	}
)

// RecordAdminReplayLedgerOutcome records one admin replay-ledger claim outcome
// under the closed operation and outcome labels.
func (i *Instruments) RecordAdminReplayLedgerOutcome(ctx context.Context, operation, outcome string) {
	if i == nil || i.AdminReplayLedgerOutcomes == nil {
		return
	}
	i.AdminReplayLedgerOutcomes.Add(ctx, 1, metric.WithAttributes(
		AttrOperation(operation),
		AttrOutcome(outcome),
	))
}

// RecordAdminReplayLedgerStrandedInProgress records the opportunistic count of
// expired in_progress rows observed on a replay-ledger claim.
func (i *Instruments) RecordAdminReplayLedgerStrandedInProgress(ctx context.Context, count int64) {
	if i == nil || i.AdminReplayLedgerStrandedInProgress == nil {
		return
	}
	i.AdminReplayLedgerStrandedInProgress.Record(ctx, max(count, 0))
}

// RecordEcosystemDependencyGraph records one bounded ecosystem dependency graph
// read, folding unknown scope/outcome values to connected/error.
func (i *Instruments) RecordEcosystemDependencyGraph(ctx context.Context, scope, outcome string, duration time.Duration) {
	if i == nil {
		return
	}
	switch scope {
	case EcosystemDependencyGraphScopePlatform,
		EcosystemDependencyGraphScopeConnected,
		EcosystemDependencyGraphScopeAll:
	default:
		scope = EcosystemDependencyGraphScopeConnected
	}
	switch outcome {
	case EcosystemDependencyGraphOutcomeOK, EcosystemDependencyGraphOutcomeError:
	default:
		outcome = EcosystemDependencyGraphOutcomeError
	}
	if i.EcosystemDependencyGraphDuration != nil {
		i.EcosystemDependencyGraphDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
			attribute.String("scope", scope),
			attribute.String("outcome", outcome),
		))
	}
	if outcome == EcosystemDependencyGraphOutcomeError && i.EcosystemDependencyGraphErrors != nil {
		i.EcosystemDependencyGraphErrors.Add(ctx, 1, metric.WithAttributes(
			attribute.String("scope", scope),
		))
	}
}

// RecordGoFenceAdvisoryLockWait records how long a Go-modules fence waited for
// the exclusive go-evidence advisory lock and counts timeouts.
func (i *Instruments) RecordGoFenceAdvisoryLockWait(ctx context.Context, wait time.Duration, timedOut bool) {
	if i == nil {
		return
	}
	if i.GoFenceAdvisoryLockWait != nil {
		i.GoFenceAdvisoryLockWait.Record(ctx, wait.Seconds())
	}
	if timedOut && i.GoFenceAdvisoryLockTimeouts != nil {
		i.GoFenceAdvisoryLockTimeouts.Add(ctx, 1)
	}
}

// RecordNVDBaselinePaused records whether the operator pause control is active
// (1 while paused, 0 while running).
func (i *Instruments) RecordNVDBaselinePaused(ctx context.Context, paused bool) {
	if i == nil || i.NVDBaselinePaused == nil {
		return
	}
	var value int64
	if paused {
		value = 1
	}
	i.NVDBaselinePaused.Record(ctx, value)
}

// RecordNVDBaselineControlTransition counts one applied operator pause or
// resume transition, folding unknown actions to other.
func (i *Instruments) RecordNVDBaselineControlTransition(ctx context.Context, action string) {
	if i == nil || i.NVDBaselineControlTransitions == nil {
		return
	}
	if !slices.Contains(nvdBaselineControlActions[:], action) {
		action = NVDBaselineOutcomeOther
	}
	i.NVDBaselineControlTransitions.Add(ctx, 1, metric.WithAttributes(attribute.String("action", action)))
}

// RecordNVDBaselineTripTransition counts one NVD baseline trip-line transition,
// folding unknown transitions to other.
func (i *Instruments) RecordNVDBaselineTripTransition(ctx context.Context, transition string) {
	if i == nil || i.NVDBaselineTripTransitions == nil {
		return
	}
	if !slices.Contains(nvdBaselineTripTransitions[:], transition) {
		transition = NVDBaselineOutcomeOther
	}
	i.NVDBaselineTripTransitions.Add(ctx, 1, metric.WithAttributes(attribute.String("transition", transition)))
}

// RecordQueryReadCacheRequest records one query read-cache request outcome for
// a closed route family and outcome.
func (i *Instruments) RecordQueryReadCacheRequest(ctx context.Context, family, outcome string) {
	if i == nil || i.QueryReadCacheRequests == nil {
		return
	}
	i.QueryReadCacheRequests.Add(ctx, 1, metric.WithAttributes(
		AttrQueryReadCacheFamily(family),
		AttrOutcome(outcome),
	))
}

// RecordQueryReadCacheEviction records count evicted entries for a closed route
// family and reason. Non-positive counts are a no-op.
func (i *Instruments) RecordQueryReadCacheEviction(ctx context.Context, family, reason string, count int64) {
	if i == nil || i.QueryReadCacheEvictions == nil || count <= 0 {
		return
	}
	i.QueryReadCacheEvictions.Add(ctx, count, metric.WithAttributes(
		AttrQueryReadCacheFamily(family),
		AttrReason(reason),
	))
}

// RecordQueryReadCacheSize updates the query read-cache entry count and byte
// footprint gauges, clamping negative inputs to zero.
func (i *Instruments) RecordQueryReadCacheSize(ctx context.Context, entries, bytes int64) {
	if i == nil {
		return
	}
	if i.QueryReadCacheEntries != nil {
		i.QueryReadCacheEntries.Record(ctx, max(entries, 0))
	}
	if i.QueryReadCacheBytes != nil {
		i.QueryReadCacheBytes.Record(ctx, max(bytes, 0))
	}
}

// RecordServiceStorySectionWithheld increments ServiceStorySectionWithheld for
// a closed section family and closed reason.
func (i *Instruments) RecordServiceStorySectionWithheld(ctx context.Context, section, reason string) {
	if i == nil || i.ServiceStorySectionWithheld == nil {
		return
	}
	i.ServiceStorySectionWithheld.Add(ctx, 1, metric.WithAttributes(
		AttrOwnershipFamily(section),
		AttrReason(reason),
	))
}

// RecordSupplyChainImpactSupportsRead counts one supports table read by reader
// and closed outcome.
func (i *Instruments) RecordSupplyChainImpactSupportsRead(ctx context.Context, reader, outcome string) {
	if i == nil || i.SupplyChainImpactSupportsReads == nil {
		return
	}
	i.SupplyChainImpactSupportsReads.Add(ctx, 1, metric.WithAttributes(
		AttrSource(reader),
		AttrOutcome(outcome),
	))
}

// RecordReducerRequeue counts transitioned reducer requeue rows under one
// closed-vocabulary reason. Non-positive counts and nil instruments are no-ops.
func RecordReducerRequeue(ctx context.Context, inst *Instruments, reason RequeueReason, count int64) {
	if inst == nil || inst.ReducerRequeueTotal == nil || count <= 0 {
		return
	}
	inst.ReducerRequeueTotal.Add(ctx, count, metric.WithAttributes(AttrRequeueReason(reason)))
}

// RecordConfigStateDriftRepoReopenOutcome records one config_state_drift
// repository-reopen outcome under the bounded outcome label.
func RecordConfigStateDriftRepoReopenOutcome(ctx context.Context, inst *Instruments, outcome string) {
	if inst == nil || inst.ConfigStateDriftRepoReopenOutcomes == nil {
		return
	}
	inst.ConfigStateDriftRepoReopenOutcomes.Add(ctx, 1, metric.WithAttributes(AttrOutcome(outcome)))
}

// RecordInvariantViolation counts one failed runtime invariant assertion.
func RecordInvariantViolation(ctx context.Context, inst *Instruments, name string) {
	if inst == nil || inst.InvariantViolations == nil {
		return
	}
	inst.InvariantViolations.Add(ctx, 1, metric.WithAttributes(AttrInvariant(name)))
}

// InvariantReporter returns a violation callback for invariant reporting that
// counts every reported assertion name on inst.
func InvariantReporter(inst *Instruments) func(name string, attrs ...any) {
	return func(name string, _ ...any) {
		RecordInvariantViolation(context.Background(), inst, name)
	}
}
