// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmutstore

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/pgutil"
	queuestore "github.com/eshu-hq/eshu-api/internal/pgstore/queue"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// SQLDB and SQLTx re-export the shared pgutil adapters for callers constructing
// stores over *sql.DB / *sql.Tx.
type (
	SQLDB = pgutil.SQLDB
	SQLTx = pgutil.SQLTx
)

// PriorFailureWorkSQL folds a work row's existing failure evidence under
// `prior_failure` when an admin skip rewrites failure_details.
const PriorFailureWorkSQL = `(CASE
        WHEN work.status IN ('failed', 'dead_letter')
          OR NULLIF(BTRIM(COALESCE(work.failure_class, '')), '') IS NOT NULL
          OR NULLIF(BTRIM(COALESCE(work.failure_message, '')), '') IS NOT NULL
          OR NULLIF(BTRIM(COALESCE(work.failure_details, '')), '') IS NOT NULL
        THEN jsonb_build_object('prior_failure', jsonb_build_object(
            'status', work.status,
            'failure_class', work.failure_class,
            'failure_message', work.failure_message,
            'failure_details', work.failure_details,
            'updated_at', work.updated_at
        ))
        ELSE '{}'::jsonb
    END)`

// ReopenSucceededReducerSetClause is the SET list every succeeded-to-pending
// reducer reopen shares: status, attempt_count, identity authorization
// statuses, lease columns, visible_at, failure evidence, updated_at,
// reopened_at, and the requeue reason.
func ReopenSucceededReducerSetClause(reason telemetry.RequeueReason) string {
	return `status = 'pending',
    attempt_count = 0,
    replay_attempt_baseline = 0,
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
    updated_at = $1,
    reopened_at = $1,
    ` + queuestore.RequeueReasonSetAssignment(reason.SQLLiteral()) + `,
    failure_class = NULL,
    failure_message = NULL,
    failure_details = NULL`
}

// supersededProjectorGenerationFence matches a projector row whose scope
// generation is superseded (#7130).
const supersededProjectorGenerationFence = `(stage = 'projector' AND EXISTS (
          SELECT 1 FROM scope_generations AS fenced_generation
          WHERE fenced_generation.generation_id = fact_work_items.generation_id
            AND fenced_generation.status = 'superseded'))`

const priorFailureWorkSQL = PriorFailureWorkSQL

const workflowTerminalFailureResolvedBy = `s.collector_kind = t.collector_kind
                AND s.collector_instance_id = t.collector_instance_id
                AND s.scope_id = t.scope_id
                AND s.status = 'completed'
                AND s.updated_at > t.updated_at`

const workflowTerminalFailureAckCovers = `k.collector_kind = t.collector_kind
                AND k.collector_instance_id = t.collector_instance_id
                AND k.scope_id = t.scope_id
                AND (
                    t.updated_at <= k.failure_at
                    OR (
                        t.last_failure_class IS NOT DISTINCT FROM NULLIF(k.failure_class, '')
                        AND NOT EXISTS (
                            SELECT 1
                            FROM workflow_work_items AS c
                            WHERE c.collector_kind = t.collector_kind
                              AND c.collector_instance_id = t.collector_instance_id
                              AND c.scope_id = t.scope_id
                              AND c.status = 'completed'
                              AND k.failure_at < c.updated_at
                              AND c.updated_at < t.updated_at
                        )
                    )
                )`

func recordSupersededGenerationFence(
	ctx context.Context,
	instruments *telemetry.Instruments,
	failureClass string,
	count int,
) {
	if instruments == nil || instruments.SupersededGenerationFence == nil || count <= 0 {
		return
	}
	instruments.SupersededGenerationFence.Add(context.WithoutCancel(ctx), int64(count),
		metric.WithAttributes(telemetry.AttrFailureClass(failureClass)))
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func queryTerminalMatchCount(
	ctx context.Context,
	database db.ExecQueryer,
	op string,
	query string,
	args ...any,
) (int64, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	defer func() { _ = rows.Close() }()
	var matched int64
	if rows.Next() {
		if err := rows.Scan(&matched); err != nil {
			return 0, fmt.Errorf("%s: scan match count: %w", op, err)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("%s: iterate match count: %w", op, err)
	}
	return matched, nil
}
