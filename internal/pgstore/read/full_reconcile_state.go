// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgread

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// FullReconcileStateReader provides read-only reconciliation-sweep state lookups.
type FullReconcileStateReader struct {
	database db.Queryer
}

// NewFullReconcileStateReader constructs a FullReconcileStateReader over q.
func NewFullReconcileStateReader(q db.Queryer) FullReconcileStateReader {
	return FullReconcileStateReader{database: q}
}

const fullReconcileStateQuery = `
SELECT
    projected_full.last_projected_full_at,
    COALESCE(projected_full.source_commit_sha, '') AS last_projected_full_commit_sha,
    projected_full.last_stored_full_at,
    projected_full.reconcile_requested_at,
    projected_full.reconcile_projected_at,
    projected_full.reconcile_dead_lettered_at,
    latest.ingested_at               AS latest_full_at,
    latest.status                    AS latest_full_status,
    latest.activated_at IS NOT NULL  AS latest_full_projected,
    COALESCE(latest.source_commit_sha, '') AS latest_full_source_commit_sha,
    COALESCE(latest.work_live, false) AS latest_full_work_live,
    COALESCE(active.generation_id, '') AS active_generation_id,
    COALESCE(active.is_delta, false) AS active_is_delta,
    COALESCE(active.source_commit_sha, '') AS active_commit_sha,
    COALESCE(active.payload ->> 'preparse_identity', '') AS active_preparse_identity,
    COALESCE((active.payload ->> 'preparse_skips')::int, 0) AS active_preparse_skips,
    COALESCE(active.payload ->> 'stream_dropped_paths', '[]') AS active_stream_dropped_paths,
    COALESCE((active.payload ->> 'stream_dropped_truncated')::boolean, false) AS active_stream_dropped_truncated
FROM (SELECT 1) AS one
LEFT JOIN LATERAL (
    SELECT GREATEST(projected.ingested_at, reconcile.projected_at) AS last_projected_full_at,
           projected.ingested_at     AS last_stored_full_at,
           projected.source_commit_sha,
           reconcile.requested_at    AS reconcile_requested_at,
           reconcile.projected_at    AS reconcile_projected_at,
           reconcile.dead_lettered_at AS reconcile_dead_lettered_at
    FROM scope_generations AS projected
    CROSS JOIN LATERAL (
        SELECT
            CASE WHEN projected.status = 'active'
                 THEN (projected.payload ->> 'reconcile_requested_at')::timestamptz END AS requested_at,
            CASE WHEN projected.status = 'active'
                 THEN (projected.payload ->> 'reconcile_projected_at')::timestamptz END AS projected_at,
            CASE WHEN projected.status = 'active'
                 THEN (projected.payload ->> 'reconcile_dead_lettered_at')::timestamptz END AS dead_lettered_at
    ) AS reconcile
    WHERE projected.scope_id = $1
      AND projected.is_delta = false
      AND projected.activated_at IS NOT NULL
      AND projected.status IN ('active', 'completed', 'superseded')
    ORDER BY projected.ingested_at DESC, projected.generation_id DESC
    LIMIT 1
) AS projected_full ON true
LEFT JOIN LATERAL (
    SELECT newest.ingested_at, newest.status, newest.activated_at, newest.source_commit_sha,
           EXISTS (
               SELECT 1
               FROM fact_work_items AS work
               WHERE work.work_item_id = 'projector_' || $1 || '_' || newest.generation_id
                 AND work.status IN ('pending', 'retrying', 'claimed', 'running')
           ) AS work_live
    FROM (
        SELECT attempt.generation_id, attempt.ingested_at, attempt.status,
               attempt.activated_at, attempt.source_commit_sha
        FROM scope_generations AS attempt
        WHERE attempt.scope_id = $1
          AND attempt.is_delta = false
        ORDER BY attempt.ingested_at DESC, attempt.generation_id DESC
        LIMIT 1
    ) AS newest
) AS latest ON true
LEFT JOIN LATERAL (
    SELECT pointed.generation_id, pointed.is_delta, pointed.source_commit_sha, pointed.payload
    FROM ingestion_scopes AS pointer
    JOIN scope_generations AS pointed
      ON pointed.generation_id = pointer.active_generation_id
     AND pointed.scope_id = pointer.scope_id
    WHERE pointer.scope_id = $1
      AND pointed.status = 'active'
) AS active ON true
`

// FullReconcileState returns the reconciliation-sweep view of scopeID's full
// generations: the newest activated full generation and the newest full
// generation of any status. A scope with no full generation returns a zero
// state (both Has flags false), which the sweep treats as never reconciled. A
// blank scopeID returns a zero state without querying.
func (s FullReconcileStateReader) FullReconcileState(ctx context.Context, scopeID string) (scope.FullReconcileState, error) {
	if s.database == nil || strings.TrimSpace(scopeID) == "" {
		return scope.FullReconcileState{}, nil
	}

	rows, err := s.database.QueryContext(ctx, fullReconcileStateQuery, scopeID)
	if err != nil {
		return scope.FullReconcileState{}, err
	}
	defer func() { _ = rows.Close() }()

	if !rows.Next() {
		return scope.FullReconcileState{}, rows.Err()
	}

	var (
		lastProjectedFullAt     sql.NullTime
		lastProjectedFullCommit string
		lastStoredFullAt        sql.NullTime
		reconcileRequestedAt    sql.NullTime
		reconcileProjectedAt    sql.NullTime
		reconcileDeadLetteredAt sql.NullTime
		latestFullAt            sql.NullTime
		latestFullStatus        sql.NullString
		latestFullProjected     bool
		latestFullCommit        string
		latestFullWorkLive      bool
		activeStreamDropped     string
		active                  scope.FullReconcileState
	)
	if err := rows.Scan(
		&lastProjectedFullAt, &lastProjectedFullCommit, &lastStoredFullAt, &reconcileRequestedAt, &reconcileProjectedAt, &reconcileDeadLetteredAt,
		&latestFullAt, &latestFullStatus, &latestFullProjected, &latestFullCommit, &latestFullWorkLive,
		&active.ActiveGenerationID, &active.ActiveIsDelta, &active.ActiveCommitSHA,
		&active.ActivePreparseIdentity, &active.ActivePreparseSkips, &activeStreamDropped,
		&active.ActiveStreamDroppedTruncated,
	); err != nil {
		return scope.FullReconcileState{}, err
	}
	if err := rows.Err(); err != nil {
		return scope.FullReconcileState{}, err
	}

	state := scope.FullReconcileState{
		HasProjectedFull: lastProjectedFullAt.Valid,
		HasLatestFull:    latestFullAt.Valid,
	}
	if lastProjectedFullAt.Valid {
		state.LastProjectedFullAt = lastProjectedFullAt.Time.UTC()
		state.LastProjectedFullCommitSHA = strings.TrimSpace(lastProjectedFullCommit)
	}
	if lastStoredFullAt.Valid {
		state.LastStoredFullAt = lastStoredFullAt.Time.UTC()
	}
	if reconcileRequestedAt.Valid {
		state.ReconcileRequestedAt = reconcileRequestedAt.Time.UTC()
	}
	if reconcileProjectedAt.Valid {
		state.ReconcileProjectedAt = reconcileProjectedAt.Time.UTC()
	}
	if reconcileDeadLetteredAt.Valid {
		state.ReconcileDeadLetteredAt = reconcileDeadLetteredAt.Time.UTC()
	}
	if latestFullAt.Valid {
		state.LatestFullAt = latestFullAt.Time.UTC()
		state.LatestFullStatus = scope.GenerationStatus(latestFullStatus.String)
		state.LatestFullProjected = latestFullProjected
		state.LatestFullSourceCommitSHA = strings.TrimSpace(latestFullCommit)
		state.LatestFullWorkLive = latestFullWorkLive
	}
	state.ActiveGenerationID = strings.TrimSpace(active.ActiveGenerationID)
	state.ActiveIsDelta = active.ActiveIsDelta
	state.ActiveCommitSHA = strings.TrimSpace(active.ActiveCommitSHA)
	state.ActivePreparseIdentity = strings.TrimSpace(active.ActivePreparseIdentity)
	state.ActivePreparseSkips = active.ActivePreparseSkips
	// A malformed stream_dropped_paths payload degrades to no recorded drops
	// rather than failing the sweep's state read; the snapshot then follows
	// the normal identity rules.
	var dropped []string
	if err := json.Unmarshal([]byte(activeStreamDropped), &dropped); err == nil {
		state.ActiveStreamDroppedPaths = scope.NormalizeStreamDroppedPaths(dropped)
	}
	return state, nil
}
