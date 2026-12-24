// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	lockstore "github.com/eshu-hq/eshu-api/internal/pgstore/lock"
	"github.com/eshu-hq/eshu-api/internal/recovery"
)

const (
	payloadKeyFanOutOrigin    = "fanout_origin"
	payloadKeyFanOutOwed      = "fanout_owed"
	payloadKeyFanOutRemaining = "fanout_remaining"
	payloadKeyStage2B1        = "stage2b1_backfill"
	fanOutStampCVEKey         = "cves"
	fanOutStampFencingKey     = "fencing_token"
	fanOutStampSentinel       = "*"
)

const (
	reopenHolderMatchedStatuses = `('succeeded', 'claimed', 'running', 'pending', 'retrying', 'dead_letter')`
	reopenHolderDeadLetter      = `(work.status = 'dead_letter' AND NOT (COALESCE(work.failure_class, '') = ANY($4::text[])))`
	reopenHolderToPending       = `(work.status = 'succeeded' OR ` + reopenHolderDeadLetter + `)`
	reopenHolderSetsFlag        = `(work.status IN ('claimed', 'running') AND NOT work.cross_scope_replay_required)`
	reopenHolderStampSQL        = `work.payload->'` + payloadKeyFanOutOrigin + `'`
)

var nonCountingReducerRetryFailureClasses = []string{
	"kubernetes_correlation_nodes_not_ready",
	"kubernetes_topology_nodes_not_ready",
	"gcp_relationship_nodes_not_ready",
	"ec2_instance_identity_nodes_not_ready",
	"aws_cloud_image_nodes_not_ready",
	"cloud_resource_ownership_nodes_not_ready",
	"terraform_state_cloud_nodes_not_ready",
	"aws_relationship_nodes_not_ready",
	"azure_relationship_nodes_not_ready",
	"iam_can_assume_nodes_not_ready",
	"iam_can_perform_nodes_not_ready",
	"iam_escalation_nodes_not_ready",
	"iam_instance_profile_role_nodes_not_ready",
	"observability_coverage_nodes_not_ready",
	"rds_posture_nodes_not_ready",
	"security_group_reachability_nodes_not_ready",
	"workload_cloud_relationship_nodes_not_ready",
	"ec2_block_device_kms_posture_nodes_not_ready",
	"ec2_internet_exposure_nodes_not_ready",
	"ec2_uses_profile_nodes_not_ready",
	"s3_external_principal_grant_nodes_not_ready",
	"s3_internet_exposure_nodes_not_ready",
	"s3_logs_to_nodes_not_ready",
	"deployable_unit_correlation_canonical_nodes_not_ready",
	"advisory_group_winners_watermark_not_ready",
	"supply_chain_impact_supports_not_ready",
	"supply_chain_impact_catalog_asset_index_not_ready",
	"supply_chain_impact_go_evidence_changed",
	"aws_cloud_runtime_drift_write_superseded",
	"aws_cloud_runtime_drift_state_pending",
	"completion_wake_lock_contention",
	"supply_chain_impact_fact_write_stopped",
	"supply_chain_impact_write_superseded",
	"reducer_handler_abandoned_at_shutdown_bounded",
	"cross_scope_producer_not_ready",
	"cloud_admission_not_ready",
	"value_flow_inputs_not_ready",
	"workload_cloud_relationship_instances_not_ready",
	"iam_can_perform_target_not_ready",
	"aws_relationship_target_not_ready",
	"dns_record_nodes_not_ready",
	"secrets_iam_endpoint_not_ready",
	"aws_relationship_ec2_instance_nodes_not_ready",
	"cross_repo_backward_evidence_not_ready",
	"deployable_unit_correlation_resolution_not_ready",
	"workload_materialization_resolution_not_ready",
	"service_catalog_correlation_resolution_not_ready",
	"generation_activation_not_ready",
	"workload_materialization_deployment_source_target_not_ready",
	"shared_edge_target_not_ready",
	"service_catalog_correlation_runtime_not_ready",
	"security_alert_reconciliation_impact_not_ready",
	"supply_chain_impact_sbom_attachment_not_ready",
}

func nonCountingFailureClassPredicateSQL(alias string) string {
	predicates := make([]string, 0, len(nonCountingReducerRetryFailureClasses))
	for _, class := range nonCountingReducerRetryFailureClasses {
		predicates = append(predicates, alias+".failure_class = '"+class+"'")
	}
	return "(" + strings.Join(predicates, " OR ") + ")"
}

func holderStampAbsentSQL(stamp string) string {
	return `(jsonb_typeof(` + stamp + `) IS DISTINCT FROM 'object')`
}

func holderStampUnboundedSQL(stamp string) string {
	cves := stamp + `->'` + fanOutStampCVEKey + `'`
	return `(CASE
            WHEN ` + holderStampAbsentSQL(stamp) + ` THEN TRUE
            WHEN jsonb_typeof(` + cves + `) IS DISTINCT FROM 'array' THEN TRUE
            WHEN jsonb_array_length(` + cves + `) = 0 THEN TRUE
            ELSE ` + cves + ` @> '["` + fanOutStampSentinel + `"]'::jsonb
        END)`
}

func holderStampCoversSQL(stamp, cvesArg, boundedArg string) string {
	cves := stamp + `->'` + fanOutStampCVEKey + `'`
	return `COALESCE(` + holderStampUnboundedSQL(stamp) + `
            OR (` + boundedArg + ` AND ` + cves + ` @> ` + cvesArg + `), FALSE)`
}

func holderQueuedRowCoversSQL(cvesArg, boundedArg string) string {
	return `COALESCE(work.status IN ('pending', 'retrying') AND (
            (work.payload->'` + payloadKeyFanOutOwed + `' = 'true'::jsonb) IS TRUE
         OR work.attempt_count + CASE WHEN work.status = 'retrying' AND ` +
		nonCountingFailureClassPredicateSQL("work") + ` THEN 0 ELSE 1 END > 1
         OR ` + holderStampCoversSQL(reopenHolderStampSQL, cvesArg, boundedArg) + `
        ), FALSE)`
}

var (
	reopenHolderWidenQueued  = `(work.status IN ('pending', 'retrying') AND NOT ` + holderQueuedRowCoversSQL("$5::jsonb", "$6::boolean") + `)`
	reopenHolderWidenFlagged = `(work.status IN ('claimed', 'running') AND work.cross_scope_replay_required AND NOT ` +
		holderStampCoversSQL(reopenHolderStampSQL, "$5::jsonb", "$6::boolean") + `)`
)

var reopenSupplyChainImpactHolderSQL = `
WITH target AS MATERIALIZED (
    SELECT work.work_item_id,
           work.status AS prior_status,
           work.cross_scope_replay_required AS prior_flag,
           COALESCE(work.failure_class, '') AS prior_failure_class,
           work.generation_id AS item_generation,
           work.payload AS item_payload
    FROM fact_work_items AS work
    JOIN ingestion_scopes AS scope
      ON scope.scope_id = work.scope_id
     AND scope.active_generation_id = work.generation_id
    WHERE work.scope_id = $1
      AND work.stage = 'reducer'
      AND work.domain = 'supply_chain_impact'
      AND work.status IN ` + reopenHolderMatchedStatuses + `
    ORDER BY work.work_item_id COLLATE "C"
    FOR NO KEY UPDATE OF work
), moved AS (
    UPDATE fact_work_items AS work
    SET status = CASE WHEN ` + reopenHolderToPending + ` THEN 'pending' ELSE work.status END,
        attempt_count = CASE WHEN ` + reopenHolderToPending + ` THEN 0 ELSE work.attempt_count END,
        replay_attempt_baseline = CASE WHEN ` + reopenHolderToPending + ` THEN 0 ELSE work.replay_attempt_baseline END,
        container_image_identity_v2_authorized_status = CASE
            WHEN work.status = 'succeeded' AND work.container_image_identity_v2_required THEN 'pending'
            WHEN ` + reopenHolderDeadLetter + ` THEN
                CASE WHEN work.container_image_identity_v2_required THEN 'pending' ELSE '' END
            ELSE work.container_image_identity_v2_authorized_status
        END,
        container_image_identity_v3_authorized_status = CASE
            WHEN work.status = 'succeeded' AND work.container_image_identity_v3_required THEN 'pending'
            WHEN ` + reopenHolderDeadLetter + ` THEN
                CASE WHEN work.container_image_identity_v3_required THEN 'pending' ELSE '' END
            ELSE work.container_image_identity_v3_authorized_status
        END,
        lease_owner = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.lease_owner END,
        claim_until = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.claim_until END,
        visible_at = CASE WHEN ` + reopenHolderToPending + ` THEN $2 ELSE work.visible_at END,
        next_attempt_at = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.next_attempt_at END,
        updated_at = CASE
            WHEN ` + reopenHolderToPending + ` OR ` + reopenHolderSetsFlag + ` THEN $2
            ELSE work.updated_at
        END,
        reopened_at = CASE WHEN ` + reopenHolderToPending + ` THEN $2 ELSE work.reopened_at END,
        last_requeue_reason = CASE
            WHEN ` + reopenHolderToPending + ` THEN 'fanout_holder'
            WHEN ` + reopenHolderSetsFlag + ` THEN 'fanout_holder'
            ELSE work.last_requeue_reason
        END,
        cross_scope_replay_required = CASE
            WHEN work.status IN ('claimed', 'running') THEN TRUE
            WHEN ` + reopenHolderDeadLetter + ` THEN FALSE
            ELSE work.cross_scope_replay_required
        END,
        failure_class = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.failure_class END,
        failure_message = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.failure_message END,
        failure_details = CASE WHEN ` + reopenHolderToPending + ` THEN NULL ELSE work.failure_details END,
        payload = (CASE
            WHEN ` + reopenHolderDeadLetter + ` THEN work.payload - '` + payloadKeyFanOutOrigin + `'
            WHEN work.status = 'succeeded' THEN jsonb_set(work.payload, '{` + payloadKeyFanOutOrigin + `}', $3::jsonb, TRUE)
            WHEN NOT (` + reopenHolderSetsFlag + ` OR ` + reopenHolderWidenQueued + ` OR ` + reopenHolderWidenFlagged + `) THEN work.payload
            ELSE jsonb_set(work.payload, '{` + payloadKeyFanOutOrigin + `}', $3::jsonb, TRUE)
        END)
    FROM target
    WHERE work.work_item_id = target.work_item_id
      AND (` + reopenHolderToPending + `
           OR ` + reopenHolderSetsFlag + `
           OR ` + reopenHolderWidenQueued + `
           OR ` + reopenHolderWidenFlagged + `)
    RETURNING work.work_item_id
)
SELECT target.prior_status
FROM target
LEFT JOIN moved ON moved.work_item_id = target.work_item_id
ORDER BY target.work_item_id COLLATE "C"
`

const activeGenerationForHolderSQL = `
SELECT COALESCE(active_generation_id, '') FROM ingestion_scopes WHERE scope_id = $1
`

const enqueueMissingHolderSQL = `WITH ordered_scopes AS MATERIALIZED (
    SELECT s.scope_id FROM unnest($9::text[]) AS s(scope_id) ORDER BY s.scope_id COLLATE "C"
),
enqueue_scope_fence AS MATERIALIZED (
    SELECT pg_advisory_xact_lock_shared(hashtext('` + lockstore.ReducerWorkItemScopeFenceLockNamespace + `'), hashtext(ordered_scopes.scope_id))
    FROM ordered_scopes
)
INSERT INTO fact_work_items (
    work_item_id, scope_id, generation_id, stage, domain, status,
    conflict_domain, conflict_key,
    attempt_count, lease_owner, claim_until, visible_at, last_attempt_at,
    next_attempt_at, failure_class, failure_message, failure_details,
    payload, created_at, updated_at
)
SELECT v.*
FROM (VALUES ($1::text, $2::text, $3::text, 'reducer'::text, $4::text, 'pending'::text, $5::text, $6::text, 0::integer, NULL::text, NULL::timestamptz, $7::timestamptz, NULL::timestamptz, NULL::timestamptz, NULL::text, NULL::text, NULL::text, $8::jsonb, $7::timestamptz, $7::timestamptz)) AS v(
    work_item_id, scope_id, generation_id, stage, domain, status,
    conflict_domain, conflict_key,
    attempt_count, lease_owner, claim_until, visible_at, last_attempt_at,
    next_attempt_at, failure_class, failure_message, failure_details,
    payload, created_at, updated_at
)
WHERE (SELECT count(*) FROM enqueue_scope_fence) >= 0
ON CONFLICT (work_item_id) DO NOTHING
`

// ReopenSupplyChainImpactHolderInTransaction reopens one holder scope's
// supply_chain_impact work on the caller's transaction, stamped with the
// retracted Go-reachability generation (#10055, #11357).
func ReopenSupplyChainImpactHolderInTransaction(
	ctx context.Context,
	tx db.ExecQueryer,
	holderScopeID, sourceScopeID, sourceGenerationID string,
	now time.Time,
) error {
	if tx == nil {
		return errors.New("supply chain impact holder reopen database is required")
	}
	stampObj := map[string]any{
		"scope_id":      sourceScopeID,
		"generation_id": sourceGenerationID,
		"intent_id":     "",
	}
	stampJSON, err := json.Marshal(stampObj)
	if err != nil {
		return fmt.Errorf("marshal supply chain impact fan-out stamp: %w", err)
	}
	rows, err := tx.QueryContext(ctx, reopenSupplyChainImpactHolderSQL,
		holderScopeID, now, string(stampJSON), recovery.UnsafeReplayFailureClasses(), "[]", false)
	if err != nil {
		return fmt.Errorf("reopen supply chain impact holder: %w", err)
	}
	matched := 0
	for rows.Next() {
		var priorStatus string
		if err := rows.Scan(&priorStatus); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan supply chain impact holder reopen: %w", err)
		}
		matched++
	}
	closeErr := rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate supply chain impact holder reopen: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close supply chain impact holder reopen: %w", closeErr)
	}
	if matched > 0 {
		return nil
	}
	return enqueueMissingSupplyChainImpactHolder(ctx, tx, holderScopeID, sourceScopeID, stampObj, now)
}

func enqueueMissingSupplyChainImpactHolder(
	ctx context.Context,
	tx db.ExecQueryer,
	holderScopeID, sourceScopeID string,
	stampObj map[string]any,
	now time.Time,
) error {
	rows, err := tx.QueryContext(ctx, activeGenerationForHolderSQL, holderScopeID)
	if err != nil {
		return fmt.Errorf("read supply chain impact holder generation: %w", err)
	}
	var generationID string
	if rows.Next() {
		if err := rows.Scan(&generationID); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan supply chain impact holder generation: %w", err)
		}
	}
	closeErr := rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate supply chain impact holder generation: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close supply chain impact holder generation: %w", closeErr)
	}
	if strings.TrimSpace(generationID) == "" {
		return nil
	}
	entityKey := "supply_chain_impact:" + holderScopeID
	payload := map[string]any{
		payloadKeyFanOutOrigin: stampObj,
		"entity_key":           entityKey,
		"reason":               "supply chain impact holder re-derivation after " + sourceScopeID + " changed a finding",
		"fact_id":              "",
		"source_system":        "reducer",
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal supply chain impact holder payload: %w", err)
	}
	workItemID := supplyChainImpactWorkItemID(holderScopeID, generationID, entityKey)
	if _, err := tx.ExecContext(
		ctx,
		enqueueMissingHolderSQL,
		workItemID,
		holderScopeID,
		generationID,
		"supply_chain_impact",
		"scope",
		strings.TrimSpace(holderScopeID),
		now,
		string(payloadJSON),
		lockstore.SortedUniqueScopeIDs([]string{holderScopeID}),
	); err != nil {
		return fmt.Errorf("enqueue supply chain impact holder: %w", err)
	}
	return nil
}

func supplyChainImpactWorkItemID(scopeID, generationID, entityKey string) string {
	parts := []string{scopeID, generationID, "supply_chain_impact", entityKey}
	sanitized := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		part = strings.ReplaceAll(part, ":", "_")
		part = strings.ReplaceAll(part, "/", "_")
		sanitized = append(sanitized, part)
	}
	hash := sha256.New()
	var frame [8]byte
	for _, part := range parts {
		binary.BigEndian.PutUint64(frame[:], uint64(len(part)))
		_, _ = hash.Write(frame[:])
		_, _ = hash.Write([]byte(part))
	}
	return "reducer_" + strings.Join(sanitized, "_") + "_" + hex.EncodeToString(hash.Sum(nil))[:16]
}
