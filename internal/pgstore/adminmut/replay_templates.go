// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	queuestore "github.com/eshu-hq/eshu-api/internal/pgstore/queue"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

const replaySkippedProjectorCTE = `SELECT COUNT(*) AS n FROM fact_work_items
    WHERE status IN ('dead_letter', 'failed')
      %s
      AND ` + supersededProjectorGenerationFence

const replaySkippedNoneCTE = `SELECT 0::bigint AS n`

var replayFailedWorkItemsTemplate = `
WITH skipped AS (
    %[2]s
), locked AS (
    SELECT work_item_id
    FROM fact_work_items
    WHERE status IN ('dead_letter', 'failed')
      %[1]s
    ORDER BY work_item_id COLLATE "C"
    FOR NO KEY UPDATE
), replayed AS (
    UPDATE fact_work_items
    SET status = 'pending',
        attempt_count = GREATEST(attempt_count, 1),
        container_image_identity_v2_authorized_status = CASE
            WHEN container_image_identity_v2_required THEN 'pending'
            ELSE ''
        END,
        container_image_identity_v3_authorized_status = CASE
            WHEN container_image_identity_v3_required THEN 'pending'
            ELSE ''
        END,
        lease_owner = NULL,
        claim_until = NULL,
        visible_at = $1,
        next_attempt_at = NULL,
        failure_class = NULL,
        failure_message = NULL,
        failure_details = NULL,
        updated_at = $1,
        reopened_at = $1,
        last_requeue_reason = ` + queuestore.RequeueReasonStageGatedValue(
	telemetry.RequeueReasonRecoveryRedrive.SQLLiteral(), "") + `,
        ` + queuestore.ReplayRetryAllowanceAssignments + `
    WHERE work_item_id = ANY(ARRAY(SELECT work_item_id FROM locked))
      AND status IN ('dead_letter', 'failed')
    RETURNING work_item_id
)
SELECT replayed.work_item_id, skipped.n
FROM skipped
LEFT JOIN replayed ON true
ORDER BY replayed.work_item_id
`

var replayFailedWorkItemsBoundedTemplate = `
WITH skipped AS (
    %[2]s
), candidates AS MATERIALIZED (
    SELECT work_item_id FROM fact_work_items
    WHERE status IN ('dead_letter', 'failed')
      %[1]s
    ORDER BY work_item_id
    LIMIT $2
    FOR UPDATE SKIP LOCKED
), replayed AS (
    UPDATE fact_work_items
    SET status = 'pending',
        attempt_count = GREATEST(attempt_count, 1),
        container_image_identity_v2_authorized_status = CASE
            WHEN container_image_identity_v2_required THEN 'pending'
            ELSE ''
        END,
        container_image_identity_v3_authorized_status = CASE
            WHEN container_image_identity_v3_required THEN 'pending'
            ELSE ''
        END,
        lease_owner = NULL,
        claim_until = NULL,
        visible_at = $1,
        next_attempt_at = NULL,
        failure_class = NULL,
        failure_message = NULL,
        failure_details = NULL,
        updated_at = $1,
        reopened_at = $1,
        last_requeue_reason = ` + queuestore.RequeueReasonStageGatedValue(
	telemetry.RequeueReasonRecoveryRedrive.SQLLiteral(), "") + `,
        ` + queuestore.ReplayRetryAllowanceAssignments + `
    WHERE work_item_id IN (SELECT work_item_id FROM candidates)
    RETURNING work_item_id
)
SELECT replayed.work_item_id, skipped.n
FROM skipped
LEFT JOIN replayed ON true
ORDER BY replayed.work_item_id
`
