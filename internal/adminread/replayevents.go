// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Replay-events reader (satellite eshu-hq/eshu-api#332, the fifth D3
// store-backed promotion). ListReplayEvents serves the bounded
// replay-event audit read over the same SELECT-only contract as the
// work-items lane: one bounded SELECT over fact_replay_events,
// issuing no writes, no DDL, and no lock or advisory calls. The
// serving pods authenticate as the SELECT-only role (see package
// doc): the reader grant for this lane is SELECT on
// fact_replay_events.

// ListReplayEvents serves the bounded replay-event audit read: the
// same SELECT, filters, bound, and ordering the core reader
// applies, returned as apilib rows.
func (s *Store) ListReplayEvents(ctx context.Context, f apilibadmin.ReplayEventFilter) ([]apilibadmin.ReplayEvent, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("adminread: store is not configured")
	}
	query, args := buildListReplayEventsQuery(f)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("adminread: list replay events: %w", err)
	}
	defer rows.Close()
	items, err := scanReplayEvents(rows)
	if err != nil {
		return nil, err
	}
	// The P-READ span evidence (satellite eshu-hq/eshu-api#332, the
	// #335 lesson carried over): one finished postgresql/read span
	// per successful reader query, recorded through the request
	// context. Outside an instrumented chain the emit is a no-op, so
	// the serving path stays safe with no recorder attached.
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin replay-events list",
	})
	return items, nil
}

// replayEventRows is the minimal row cursor ListReplayEvents scans:
// real pgx rows satisfy it, and tests drive scanReplayEvents
// without a live database through it.
type replayEventRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// buildListReplayEventsQuery renders the bounded replay-event
// reader SELECT: the core column set in core order over
// fact_replay_events, optional equality filters, and the
// created_at DESC + replay_event_id DESC page with a LIMIT bind
// marker. An absent limit defaults to 100; selectors trim, like the
// apilib handler already does for its own fields.
func buildListReplayEventsQuery(f apilibadmin.ReplayEventFilter) (string, []any) {
	var builder strings.Builder
	builder.WriteString(`
SELECT
    replay_event_id,
    work_item_id,
    scope_id,
    generation_id,
    failure_class,
    operator_note,
    created_at,
    replay_attempt_baseline,
    prior_admission_wait_attempts
FROM fact_replay_events
WHERE 1=1
`)
	args := make([]any, 0, 4)
	if value := strings.TrimSpace(f.ScopeID); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND scope_id = $%d\n", len(args))
	}
	if value := strings.TrimSpace(f.WorkItemID); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND work_item_id = $%d\n", len(args))
	}
	if value := strings.TrimSpace(f.FailureClass); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND failure_class = $%d\n", len(args))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)
	_, _ = fmt.Fprintf(&builder, " ORDER BY created_at DESC, replay_event_id DESC LIMIT $%d", len(args))
	return builder.String(), args
}

// scanReplayEvents folds queried rows into apilib rows: nullable
// columns stay nil when NULL.
func scanReplayEvents(rows replayEventRows) ([]apilibadmin.ReplayEvent, error) {
	var items []apilibadmin.ReplayEvent
	for rows.Next() {
		var item apilibadmin.ReplayEvent
		var failureClass sql.NullString
		var operatorNote sql.NullString
		var baseline, priorAdmissionWaits sql.NullInt64
		if err := rows.Scan(
			&item.ReplayEventID,
			&item.WorkItemID,
			&item.ScopeID,
			&item.GenerationID,
			&failureClass,
			&operatorNote,
			&item.CreatedAt,
			&baseline,
			&priorAdmissionWaits,
		); err != nil {
			return nil, fmt.Errorf("adminread: scan replay event: %w", err)
		}
		if failureClass.Valid {
			item.FailureClass = &failureClass.String
		}
		if operatorNote.Valid {
			item.OperatorNote = &operatorNote.String
		}
		if baseline.Valid {
			item.ReplayAttemptBaseline = &baseline.Int64
		}
		if priorAdmissionWaits.Valid {
			item.PriorAdmissionWaitAttempts = &priorAdmissionWaits.Int64
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("adminread: list replay events: %w", err)
	}
	return items, nil
}

// The reader store satisfies the pinned replay-events port.
var _ apilibadmin.ReplayEventStore = (*Store)(nil)
