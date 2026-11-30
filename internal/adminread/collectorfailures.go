// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/storespans"
	"github.com/eshu-hq/eshu-api/internal/terminalfailure"
)

// Collector terminal-failure discovery reader (satellite
// eshu-hq/eshu-api#322). Differential oracle, not wired, removed in the
// follow-up: since #322 PR 1 the lane serves through core's reader
// (internal/failureread, coreserve.NewCollectorFailureReader), and
// TestCollectorFailureReaderLive compares the two byte for byte. ListTerminalFailures satisfies the pinned apilib
// CollectorFailureStore port behind the flag-gated collector-failures
// query lane. It follows core TerminalFailureAckStore.ListTerminalFailures
// at eshu 826eb8b9d2
// (go/internal/storage/postgres/collector_terminal_failure_list.go) with
// one change of input: core reads the instance's interval and hosted flag
// from collector_instances.configuration, which this role is never
// granted, so the reader takes them from the typed #11715 projection
// (migration 367) through core's documented reference instance read
// (go/internal/storage/postgres/terminal-failure-acknowledgement.md,
// "Satellite reader without configuration").
//
// Statements, in order, each read and closed before the next, so one
// request never holds two pool connections:
//
//  1. SELECT pg_is_in_recovery() (satellite only): a hot standby answers
//     ErrTerminalFailureReplica, which the route serves as the permanent
//     not-configured 503. Core reads this route through its writer
//     store, and acknowledge-then-list is a read-your-writes flow.
//  2. collectorInstanceProjectionQuery, byte-identical to the core doc
//     (instance_id is unique, so it equals core's loop match). No row,
//     enabled false, or a non-NULL deactivated_at returns the empty page;
//     an enabled live row whose projection_current is not TRUE, or whose
//     extension_hosted is NULL, returns
//     ErrCollectorInstanceProjectionNotCurrent: never a default interval,
//     never an empty page.
//  3. terminalFailureListQuery, byte-identical to core, with core's scan
//     loop, truncation, and NextCursor.
//
// SQL text, limits, and the grant manifest are derived from the pinned
// copies in contracts/upstream (collectorfailures_upstream_test.go); the
// class and operation bounding and the window come from
// internal/terminalfailure. Raw last_failure_class and
// last_failure_operation values leave the store only through those
// bounding functions. Errors wrap in *TerminalFailureReadError with a
// closed step label and the SQLSTATE; Unwrap keeps context errors
// visible. One postgresql/read store span is recorded per successful
// statement.

// Default and maximum scope counts of ListTerminalFailures (core
// collector_terminal_failure_list.go).
const (
	defaultTerminalFailureListLimit = 100
	maxTerminalFailureListLimit     = 500
)

// terminalFailurePrimaryQuery is the satellite-only primary probe.
const terminalFailurePrimaryQuery = `SELECT pg_is_in_recovery()`

// collectorInstanceProjectionQuery is core's reference instance read
// over the typed projection columns.
const collectorInstanceProjectionQuery = `SELECT enabled, deactivated_at, extension_hosted, scan_interval_ns, projection_current
FROM collector_instances
WHERE instance_id = $1 AND collector_kind = $2`

// terminalFailureListQuery is core's per-scope list of the unresolved
// terminal failures of one instance inside its window ($3 is the
// cutoff), paged by scope id ($4 cursor, $5 scope limit + 1).
const terminalFailureListQuery = `
WITH cand AS MATERIALIZED (
    SELECT
        t.scope_id,
        t.last_failure_class,
        t.last_failure_operation,
        t.updated_at,
        t.work_item_id,
        k.acknowledged_at IS NOT NULL AS acknowledged,
        k.acknowledged_at
    FROM workflow_work_items AS t
    LEFT JOIN LATERAL (
        SELECT k.acknowledged_at
        FROM collector_terminal_failure_acknowledgements AS k
        WHERE ` + workflowTerminalFailureAckCovers + `
        LIMIT 1
    ) AS k ON TRUE
    WHERE t.collector_kind = $1
      AND t.collector_instance_id = $2
      AND t.status = 'failed_terminal'
      AND t.updated_at >= $3
      AND t.scope_id > $4
      AND NOT EXISTS (
          SELECT 1
          FROM workflow_work_items AS s
          WHERE ` + workflowTerminalFailureResolvedBy + `
            AND s.updated_at >= $3
      )
), page AS (
    SELECT DISTINCT scope_id FROM cand ORDER BY scope_id LIMIT $5
)
SELECT DISTINCT ON (c.scope_id, c.acknowledged)
    c.scope_id,
    COALESCE(c.last_failure_class, ''),
    COALESCE(c.last_failure_operation, ''),
    c.updated_at,
    c.work_item_id,
    c.acknowledged,
    c.acknowledged_at
FROM cand AS c
WHERE c.scope_id IN (SELECT scope_id FROM page)
ORDER BY c.scope_id ASC, c.acknowledged ASC, c.updated_at DESC, c.work_item_id ASC
`

// workflowTerminalFailureResolvedBy is core's one definition of "a later
// completed work item of the same target resolved row t".
const workflowTerminalFailureResolvedBy = `s.collector_kind = t.collector_kind
                AND s.collector_instance_id = t.collector_instance_id
                AND s.scope_id = t.scope_id
                AND s.status = 'completed'
                AND s.updated_at > t.updated_at`

// workflowTerminalFailureAckCovers is core's one definition of "an
// acknowledgement k covers failed_terminal row t".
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

// CollectorFailuresGrants is the column-level grant manifest of the
// collector-failures lane, exactly core's (terminal-failure-
// acknowledgement.md). Nothing else on these tables is granted:
// configuration, the projection digest and version, last_failure_message,
// last_failure_status_code, and the acknowledgement reason and actor
// columns all fail with 42501 under the role.
var CollectorFailuresGrants = []string{
	"GRANT SELECT (instance_id, collector_kind, enabled, deactivated_at, extension_hosted, scan_interval_ns, projection_current) ON collector_instances TO eshu_api_admin_read",
	"GRANT SELECT (work_item_id, collector_kind, collector_instance_id, scope_id, status, updated_at, last_failure_class, last_failure_operation) ON workflow_work_items TO eshu_api_admin_read",
	"GRANT SELECT (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, acknowledged_at) ON collector_terminal_failure_acknowledgements TO eshu_api_admin_read",
}

// Closed step labels carried on TerminalFailureReadError. They name the
// statement that failed and are the only detail the route logs beside
// the SQLSTATE.
const (
	// TerminalFailureStepPrimary is the pg_is_in_recovery probe.
	TerminalFailureStepPrimary = "primary_check"
	// TerminalFailureStepInstance is the projected instance read.
	TerminalFailureStepInstance = "instance_read"
	// TerminalFailureStepList is the failure list read.
	TerminalFailureStepList = "list_read"
)

// TerminalFailureReadError is a failed collector-failures read: the
// closed step label, the SQLSTATE when the server sent one, and the
// cause. Unwrap returns the cause, so context.Canceled and
// context.DeadlineExceeded stay visible to the route's 499 and fixed-500
// mapping.
type TerminalFailureReadError struct {
	// Step is one of the TerminalFailureStep* labels.
	Step string
	// SQLStateCode is the five-character SQLSTATE, empty when the
	// failure was not a server error.
	SQLStateCode string
	// Err is the cause.
	Err error
}

// Error renders the step, the SQLSTATE, and the cause. It never quotes
// a request value.
func (e *TerminalFailureReadError) Error() string {
	if e.SQLStateCode != "" {
		return fmt.Sprintf("adminread: collector failures %s (sqlstate %s): %v", e.Step, e.SQLStateCode, e.Err)
	}
	return fmt.Sprintf("adminread: collector failures %s: %v", e.Step, e.Err)
}

// Unwrap returns the cause.
func (e *TerminalFailureReadError) Unwrap() error { return e.Err }

// TerminalFailureStep returns the closed step label. The api package
// reads it through a structural interface, so it never imports this
// package or pgx.
func (e *TerminalFailureReadError) TerminalFailureStep() string { return e.Step }

// SQLState returns the SQLSTATE, empty when none was sent.
func (e *TerminalFailureReadError) SQLState() string { return e.SQLStateCode }

// terminalFailureReplicaError is the primary-only refusal.
type terminalFailureReplicaError struct{}

func (terminalFailureReplicaError) Error() string {
	return "adminread: collector failures require the primary; the reader DSN targets a hot standby"
}

// TerminalFailureUnconfigured reports that the lane cannot serve on this
// instance: the route answers the permanent not-configured 503.
func (terminalFailureReplicaError) TerminalFailureUnconfigured() bool { return true }

// projectionNotCurrentError is the fail-closed refusal of an enabled
// instance whose typed projection is not current.
type projectionNotCurrentError struct{}

func (projectionNotCurrentError) Error() string {
	return "adminread: collector instance projection is not current; refusing to size the window"
}

// TerminalFailureProjectionNotCurrent marks the refusal for the route's
// closed result label.
func (projectionNotCurrentError) TerminalFailureProjectionNotCurrent() bool { return true }

var (
	// ErrTerminalFailureReplica reports a read refused because the reader
	// DSN targets a hot standby (wrapped for the primary_check step).
	ErrTerminalFailureReplica error = terminalFailureReplicaError{}
	// ErrCollectorInstanceProjectionNotCurrent reports an enabled, live
	// instance whose projection is not current or whose hosted flag is
	// NULL (wrapped for the instance_read step).
	ErrCollectorInstanceProjectionNotCurrent error = projectionNotCurrentError{}
)

// Compile-time proof the store satisfies the pinned discovery port.
var _ apilibadmin.CollectorFailureStore = (*Store)(nil)

// terminalFailureStepError wraps err for step with its SQLSTATE.
func terminalFailureStepError(step string, err error) error {
	readErr := &TerminalFailureReadError{Step: step, Err: err}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		readErr.SQLStateCode = pgErr.Code
	}
	return readErr
}

// recordFailuresSpan records one postgresql/read span for a statement.
func recordFailuresSpan(ctx context.Context, name string) {
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin collector-failures " + name,
	})
}

// clock returns the store's now: the injected clock, or the wall clock.
// Core sizes the window from its process clock the same way.
func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now().UTC()
}

// projectedInstance is one instance row of the projection read.
type projectedInstance struct {
	enabled       bool
	deactivatedAt *time.Time
	hosted        *bool
	intervalNS    *int64
	current       *bool
}

// ListTerminalFailures returns one page of the unresolved terminal
// failures of one collector instance, per scope, with whether an
// operator acknowledged each; see the file comment for the flow.
func (s *Store) ListTerminalFailures(ctx context.Context, filter apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	if s == nil || s.pool == nil {
		return apilibadmin.TerminalFailureListPage{}, errors.New("adminread: store is not configured")
	}
	kind := strings.TrimSpace(filter.CollectorKind)
	instanceID := strings.TrimSpace(filter.InstanceID)
	if kind == "" || instanceID == "" {
		return apilibadmin.TerminalFailureListPage{}, errors.New("adminread: collector kind and instance id are required")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultTerminalFailureListLimit
	}
	limit = min(limit, maxTerminalFailureListLimit)

	if err := s.requireTerminalFailurePrimary(ctx); err != nil {
		return apilibadmin.TerminalFailureListPage{}, err
	}
	instance, found, err := s.readProjectedInstance(ctx, instanceID, kind)
	if err != nil {
		return apilibadmin.TerminalFailureListPage{}, err
	}
	if !found || !instance.enabled || instance.deactivatedAt != nil {
		return apilibadmin.TerminalFailureListPage{}, nil
	}
	if instance.current == nil || !*instance.current || instance.hosted == nil {
		return apilibadmin.TerminalFailureListPage{}, terminalFailureStepError(TerminalFailureStepInstance, ErrCollectorInstanceProjectionNotCurrent)
	}
	var scanInterval time.Duration
	if instance.intervalNS != nil {
		scanInterval = time.Duration(*instance.intervalNS)
	}
	cutoff := terminalfailure.Cutoff(s.clock(), scanInterval)
	return s.readTerminalFailurePage(ctx, kind, instanceID, cutoff, filter.Cursor, limit, *instance.hosted)
}

// requireTerminalFailurePrimary refuses a hot standby before any read.
func (s *Store) requireTerminalFailurePrimary(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, terminalFailurePrimaryQuery)
	if err != nil {
		return terminalFailureStepError(TerminalFailureStepPrimary, err)
	}
	defer rows.Close()
	inRecovery := false
	if rows.Next() {
		if err := rows.Scan(&inRecovery); err != nil {
			return terminalFailureStepError(TerminalFailureStepPrimary, err)
		}
	}
	if err := rows.Err(); err != nil {
		return terminalFailureStepError(TerminalFailureStepPrimary, err)
	}
	recordFailuresSpan(ctx, "primary-check")
	if inRecovery {
		return terminalFailureStepError(TerminalFailureStepPrimary, ErrTerminalFailureReplica)
	}
	return nil
}

// readProjectedInstance runs the reference instance read; found is false
// when no row matches the instance id and kind.
func (s *Store) readProjectedInstance(ctx context.Context, instanceID, kind string) (projectedInstance, bool, error) {
	rows, err := s.pool.Query(ctx, collectorInstanceProjectionQuery, instanceID, kind)
	if err != nil {
		return projectedInstance{}, false, terminalFailureStepError(TerminalFailureStepInstance, err)
	}
	defer rows.Close()
	var (
		instance projectedInstance
		found    bool
	)
	if rows.Next() {
		if err := rows.Scan(&instance.enabled, &instance.deactivatedAt, &instance.hosted,
			&instance.intervalNS, &instance.current); err != nil {
			return projectedInstance{}, false, terminalFailureStepError(TerminalFailureStepInstance, err)
		}
		found = true
	}
	if err := rows.Err(); err != nil {
		return projectedInstance{}, false, terminalFailureStepError(TerminalFailureStepInstance, err)
	}
	recordFailuresSpan(ctx, "instance")
	return instance, found, nil
}

// readTerminalFailurePage runs the list and applies core's scan loop:
// the extra scope only proves truncation, and NextCursor is set exactly
// when the page is truncated.
func (s *Store) readTerminalFailurePage(ctx context.Context, kind, instanceID string, cutoff time.Time, cursor string, limit int, hosted bool) (apilibadmin.TerminalFailureListPage, error) {
	rows, err := s.pool.Query(ctx, terminalFailureListQuery, kind, instanceID, cutoff, cursor, limit+1)
	if err != nil {
		return apilibadmin.TerminalFailureListPage{}, terminalFailureStepError(TerminalFailureStepList, err)
	}
	defer rows.Close()

	var page apilibadmin.TerminalFailureListPage
	lastScope, scopes := "", 0
	for rows.Next() {
		var (
			item           apilibadmin.TerminalFailureListItem
			rawClass       string
			operation      string
			acknowledgedAt *time.Time
		)
		if err := rows.Scan(&item.ScopeID, &rawClass, &operation, &item.FailedAt, &item.WorkItemID,
			&item.Acknowledged, &acknowledgedAt); err != nil {
			return apilibadmin.TerminalFailureListPage{}, terminalFailureStepError(TerminalFailureStepList, err)
		}
		if item.ScopeID != lastScope {
			scopes++
			lastScope = item.ScopeID
		}
		if scopes > limit {
			page.Truncated = true
			continue
		}
		item.FailureClass = terminalfailure.BoundedFailureClassForInstance(kind, rawClass, hosted)
		item.FailureOperation = terminalfailure.BoundedFailureOperation(operation)
		item.FailedAt = item.FailedAt.UTC()
		if acknowledgedAt != nil {
			item.AcknowledgedAt = acknowledgedAt.UTC()
		}
		page.Items = append(page.Items, item)
		page.NextCursor = item.ScopeID
	}
	if err := rows.Err(); err != nil {
		return apilibadmin.TerminalFailureListPage{}, terminalFailureStepError(TerminalFailureStepList, err)
	}
	recordFailuresSpan(ctx, "list")
	if !page.Truncated {
		page.NextCursor = ""
	}
	return page, nil
}
