// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

// Work-items lane (satellite eshu-hq/eshu-api#335): the bounded admin
// inspection read behind apilibadmin.WorkItemStore. Pure move out of
// adminread.go so each lane owns its own file (the other lanes live in
// deadletters.go, decisions.go, inputinvalid.go, poisonedlinks.go,
// replayevents.go, and reindexprogress.go); the package doc stays in
// adminread.go.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// ListWorkItems serves the bounded admin inspection read: the same
// SELECT, filters, default limit, ordering, and failure-details fold
// the core reader applies, returned as apilib rows.
func (s *Store) ListWorkItems(ctx context.Context, f apilibadmin.WorkItemFilter) ([]apilibadmin.WorkItem, error) {
	if s == nil || s.pool == nil {
		return nil, fmt.Errorf("adminread: store is not configured")
	}
	query, args := buildListWorkItemsQuery(f)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("adminread: list work items: %w", err)
	}
	defer rows.Close()
	items, err := scanWorkItems(rows)
	if err != nil {
		return nil, err
	}
	// The P-READ span evidence (satellite eshu-hq/eshu-api#335): one
	// finished postgresql/read span per successful reader query,
	// recorded through the request context. Outside an instrumented
	// chain the emit is a no-op, so the serving path stays safe with
	// no recorder attached.
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin work-items list",
	})
	return items, nil
}

// workItemRows is the minimal row cursor ListWorkItems scans: real
// pgx rows satisfy it, and tests drive scanWorkItems without a live
// database through it.
type workItemRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

// buildListWorkItemsQuery renders the bounded reader SELECT: the
// core column set in core order, optional equality/ANY filters, and
// the updated_at DESC + work_item_id ASC page with a LIMIT bind
// marker. An absent limit defaults to 100; selectors trim, like
// the apilib handler already does for its own fields.
func buildListWorkItemsQuery(f apilibadmin.WorkItemFilter) (string, []any) {
	var builder strings.Builder
	builder.WriteString(`
SELECT
    work_item_id,
    scope_id,
    generation_id,
    stage,
    domain,
    status,
    attempt_count,
    replay_attempt_baseline,
    lease_owner,
    failure_class,
    failure_message,
    created_at,
    updated_at,
    visible_at,
    failure_details
FROM fact_work_items
WHERE 1=1
`)
	args := make([]any, 0, 5)
	if len(f.Statuses) > 0 {
		args = append(args, f.Statuses)
		_, _ = fmt.Fprintf(&builder, " AND status = ANY($%d)\n", len(args))
	}
	if value := strings.TrimSpace(f.ScopeID); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND scope_id = $%d\n", len(args))
	}
	if value := strings.TrimSpace(f.Stage); value != "" {
		args = append(args, value)
		_, _ = fmt.Fprintf(&builder, " AND stage = $%d\n", len(args))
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
	_, _ = fmt.Fprintf(&builder, " ORDER BY updated_at DESC, work_item_id ASC LIMIT $%d", len(args))
	return builder.String(), args
}

// scanWorkItems folds queried rows into apilib rows: nullable
// columns stay nil when NULL, and failure_details unfolds into
// OperatorNote/PriorFailure through applyWorkItemDetails.
func scanWorkItems(rows workItemRows) ([]apilibadmin.WorkItem, error) {
	var items []apilibadmin.WorkItem
	for rows.Next() {
		var item apilibadmin.WorkItem
		var leaseOwner sql.NullString
		var failureClass sql.NullString
		var failureMessage sql.NullString
		var visibleAt sql.NullTime
		var failureDetails sql.NullString
		if err := rows.Scan(
			&item.WorkItemID,
			&item.ScopeID,
			&item.GenerationID,
			&item.Stage,
			&item.Domain,
			&item.Status,
			&item.AttemptCount,
			&item.ReplayAttemptBaseline,
			&leaseOwner,
			&failureClass,
			&failureMessage,
			&item.CreatedAt,
			&item.UpdatedAt,
			&visibleAt,
			&failureDetails,
		); err != nil {
			return nil, fmt.Errorf("adminread: scan work item: %w", err)
		}
		applyWorkItemDetails(&item, failureDetails)
		if leaseOwner.Valid {
			item.LeaseOwner = &leaseOwner.String
		}
		if failureClass.Valid {
			item.FailureClass = &failureClass.String
		}
		if failureMessage.Valid {
			item.FailureMessage = &failureMessage.String
		}
		if visibleAt.Valid {
			item.VisibleAt = &visibleAt.Time
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("adminread: list work items: %w", err)
	}
	return items, nil
}

// workItemDetailsFold is the part of failure_details the admin
// listing reads: the operator note an admin dead-letter or skip
// stored and the prior_failure a supersede, a stale-scope reclaim or
// an operator note kept. Mirrors the core fold field for field.
type workItemDetailsFold struct {
	PriorFailure *struct {
		Status         string `json:"status"`
		FailureClass   string `json:"failure_class"`
		FailureMessage string `json:"failure_message"`
		UpdatedAt      string `json:"updated_at"`
	} `json:"prior_failure"`
}

// workItemNoteFold decodes on its own so a malformed prior_failure
// cannot discard a valid operator_note, and a malformed
// operator_note cannot discard a valid prior_failure.
type workItemNoteFold struct {
	OperatorNote *string `json:"operator_note"`
}

// applyWorkItemDetails fills item.OperatorNote and item.PriorFailure
// from a row's failure_details. failure_details is free text or
// JSON, so anything that is not a JSON object leaves both nil and is
// not an error: a non-JSON row must never fail the listing.
func applyWorkItemDetails(item *apilibadmin.WorkItem, details sql.NullString) {
	text := strings.TrimSpace(details.String)
	if !details.Valid || text == "" || text[0] != '{' {
		return
	}
	var note workItemNoteFold
	if err := json.Unmarshal([]byte(text), &note); err == nil {
		item.OperatorNote = note.OperatorNote
	}
	var parsed workItemDetailsFold
	if err := json.Unmarshal([]byte(text), &parsed); err != nil || parsed.PriorFailure == nil {
		return
	}
	prior := apilibadmin.PriorFailure{
		Status:         strings.TrimSpace(parsed.PriorFailure.Status),
		FailureClass:   strings.TrimSpace(parsed.PriorFailure.FailureClass),
		FailureMessage: strings.TrimSpace(parsed.PriorFailure.FailureMessage),
		UpdatedAt:      strings.TrimSpace(parsed.PriorFailure.UpdatedAt),
	}
	if prior == (apilibadmin.PriorFailure{}) {
		return
	}
	if at, err := time.Parse(time.RFC3339Nano, prior.UpdatedAt); err == nil {
		prior.UpdatedAt = at.UTC().Format(time.RFC3339)
	}
	item.PriorFailure = &prior
}
