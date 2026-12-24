// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package suppression

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Domain names the reducer domain for a work item.
type Domain string

// DomainSupplyChainImpact is the supply-chain impact reducer domain.
const DomainSupplyChainImpact Domain = "supply_chain_impact"

// ReducerIntent describes one shared-domain reducer work item.
type ReducerIntent struct {
	ScopeID      string
	GenerationID string
	Domain       Domain
	EntityKey    string
	Reason       string
	FactID       string
	SourceSystem string
	Payload      map[string]any
}

// ScopeGenerationKey returns the stable scope-generation identity for the intent.
func (i ReducerIntent) ScopeGenerationKey() string {
	return fmt.Sprintf("%s:%s", i.ScopeID, i.GenerationID)
}

// Fan-out stamp and payload constants.
const (
	FanOutStampCVEKey          = "cves"
	FanOutStampSentinel        = "*"
	FanOutStampFencingTokenKey = "fencing_token"
	FanOutOriginCVEIDCap       = 256

	PayloadKeyFanOutOrigin     = "fanout_origin"
	PayloadKeyFanOutRemaining  = "fanout_remaining"
	PayloadKeyFanOutOwed       = "fanout_owed"
	PayloadKeyStage2B1Backfill = "stage2b1_backfill"
)

// FanOutOutcome is what reopening one holder did.
type FanOutOutcome string

// Closed per-holder reopen outcomes.
const (
	FanOutReopened           FanOutOutcome = "reopened"
	FanOutReplayFlagged      FanOutOutcome = "replay_flagged"
	FanOutPendingNoop        FanOutOutcome = "pending_noop"
	FanOutEnqueued           FanOutOutcome = "enqueued"
	FanOutStampWidened       FanOutOutcome = "stamp_widened"
	FanOutShadowWouldSkip    FanOutOutcome = "shadow_would_skip"
	FanOutNoActiveGeneration FanOutOutcome = "no_active_generation"
	FanOutDeadLetterReopened FanOutOutcome = "dead_letter_reopened"
	FanOutDeadLetterSkipped  FanOutOutcome = "dead_letter_skipped"
)

// FanOutOrigin names the pass that caused a reopen.
type FanOutOrigin struct {
	SourceScopeID      string
	SourceGenerationID string
	SourceIntentID     string
	CVEIDs             []string
	FencingToken       int64
	Stage2B1Backfill   bool
}

// FanOutReopen is what reopening one holder did.
type FanOutReopen struct {
	Outcome           FanOutOutcome
	PriorFailureClass string
}

const supplyChainImpactDeadLetterUnclassified = "unclassified"

// SupplyChainImpactFanOut is the holder reopen contract.
type SupplyChainImpactFanOut interface {
	ReopenHolder(ctx context.Context, holderScopeID string, origin FanOutOrigin) (FanOutOutcome, error)
}

// CapFanOutStampCVEIDs sorts and de-duplicates ids for a stamp, replacing an
// over-cap set with the sentinel alone.
func CapFanOutStampCVEIDs(ids []string) []string {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		set[id] = struct{}{}
	}
	if len(set) > FanOutOriginCVEIDCap {
		return []string{FanOutStampSentinel}
	}
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// FanOutStampJSON marshals a canonical fanout_origin stamp payload.
func FanOutStampJSON(origin FanOutOrigin) ([]byte, error) {
	stamp := map[string]any{
		"scope_id":      origin.SourceScopeID,
		"generation_id": origin.SourceGenerationID,
		"intent_id":     origin.SourceIntentID,
	}
	if len(origin.CVEIDs) > 0 {
		stamp[FanOutStampCVEKey] = origin.CVEIDs
	}
	if origin.FencingToken > 0 {
		stamp[FanOutStampFencingTokenKey] = origin.FencingToken
	}
	return json.Marshal(stamp)
}

var nonCountingReducerRetryFailureClasses = []string{
	"advisory_group_winners_watermark_not_ready",
	"aws_cloud_runtime_drift_state_pending",
	"aws_cloud_runtime_drift_write_superseded",
	"aws_relationship_ec2_instance_nodes_not_ready",
	"aws_relationship_target_not_ready",
	"cloud_admission_not_ready",
	"completion_wake_lock_contention",
	"cross_repo_backward_evidence_not_ready",
	"cross_scope_producer_not_ready",
	"deployable_unit_correlation_resolution_not_ready",
	"dns_record_nodes_not_ready",
	"generation_activation_not_ready",
	"iam_can_perform_target_not_ready",
	"reducer_handler_abandoned_at_shutdown_bounded",
	"secrets_iam_endpoint_not_ready",
	"security_alert_reconciliation_impact_not_ready",
	"service_catalog_correlation_resolution_not_ready",
	"service_catalog_correlation_runtime_not_ready",
	"shared_edge_target_not_ready",
	"supply_chain_impact_catalog_asset_index_not_ready",
	"supply_chain_impact_fact_write_stopped",
	"supply_chain_impact_go_evidence_changed",
	"supply_chain_impact_sbom_attachment_not_ready",
	"supply_chain_impact_supports_not_ready",
	"supply_chain_impact_write_superseded",
	"value_flow_inputs_not_ready",
	"workload_materialization_deployment_source_target_not_ready",
	"workload_materialization_resolution_not_ready",
}

func reducerNonCountingFailureClassPredicateSQL(alias string) string {
	predicates := make([]string, 0, len(nonCountingReducerRetryFailureClasses))
	for _, class := range nonCountingReducerRetryFailureClasses {
		predicates = append(predicates, alias+".failure_class = '"+class+"'")
	}
	return "(" + strings.Join(predicates, " OR ") + ")"
}
