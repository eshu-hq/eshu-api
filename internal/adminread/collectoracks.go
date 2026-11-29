// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"slices"
	"strings"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/storespans"
	"github.com/eshu-hq/eshu-api/internal/terminalfailure"
)

// Collector terminal-failure acknowledgements reader (satellite
// eshu-hq/eshu-api#321). Differential oracle, not wired, removed in the
// follow-up: since #322 PR 1 the lane serves through core's reader
// (internal/failureread, coreserve.NewCollectorFailureReader), and
// TestCollectorFailureReaderLive compares the two byte for byte. ListTerminalFailureAcks satisfies the pinned
// apilib TerminalFailureAckReader port behind the flag-gated
// acknowledgements query lane. It follows core
// TerminalFailureAckStore.ListTerminalFailureAcks at eshu 826eb8b9d2
// (go/internal/storage/postgres/collector_terminal_failure_ack.go) with
// one change of input: core bounds each record's class with the hosted
// flag it derives from collector_instances.configuration, which this
// role is never granted, so the reader takes the flag from the typed
// #11715 projection (migration 367), and only for the records whose
// bounded class depends on it.
//
// Statements, in order, each read and closed before the next, so one
// request never holds two pool connections:
//
//  1. SELECT pg_is_in_recovery() (satellite only): a hot standby answers
//     ErrTerminalFailureReplica, which the route serves as the permanent
//     not-configured 503. Core reads this route through its writer
//     store, and acknowledge-then-list is a read-your-writes flow.
//  2. terminalFailureAckListQuery, byte-identical to core, with core's
//     trimmed selectors and limits.
//  3. ackInstanceProjectionQuery (satellite-authored), only when a
//     record is hosted-sensitive: its plain and hosted bounded classes
//     differ. It reads the sorted distinct instance ids of those records
//     by primary key.
//
// The instance rule, per sensitive record and keyed on the exact stored
// (collector_kind, instance_id) as core's map is: no row, or a row of
// another kind, bounds plain (core's map miss); a projection_current row
// with a non-NULL extension_hosted bounds by that flag, whatever its
// enabled or deactivated state (core reads every instance row); any
// other row fails the whole read with ErrAckInstanceProjectionNotCurrent,
// never a default flag, a dropped record, or a partial page. A
// hosted-insensitive record is served whatever its instance state,
// because its class is the same for either flag value.
//
// SQL text, limits, and the grant manifest are derived from the pinned
// copy in contracts/upstream (collectoracks_upstream_test.go); the class
// bounding comes from internal/terminalfailure. reason, actor_class,
// correlation_id, scope_id, work_item_id, and the raw class leave the
// store only in the records (the raw class only through the bounding
// function); no error text quotes a row value. One postgresql/read store
// span is recorded per successful statement.

// Default and maximum row counts of ListTerminalFailureAcks (core
// collector_terminal_failure_ack.go).
const (
	defaultTerminalFailureAckListLimit = 100
	maxTerminalFailureAckListLimit     = 500
)

// terminalFailureAckListQuery is core's acknowledgement list.
const terminalFailureAckListQuery = `
SELECT
    collector_kind, collector_instance_id, scope_id, failure_class, failure_at,
    work_item_id, reason, actor_class, COALESCE(correlation_id, ''), acknowledged_at
FROM collector_terminal_failure_acknowledgements
WHERE ($1 = '' OR collector_kind = $1)
  AND ($2 = '' OR collector_instance_id = $2)
  AND ($3 = '' OR scope_id = $3)
ORDER BY acknowledged_at DESC, collector_kind ASC, collector_instance_id ASC, scope_id ASC
LIMIT $4
`

// ackInstanceProjectionQuery is the satellite's targeted instance read:
// primary-key lookups of the projection columns, never configuration.
const ackInstanceProjectionQuery = `SELECT instance_id, collector_kind, extension_hosted, projection_current
FROM collector_instances
WHERE instance_id = ANY($1::text[])`

// CollectorAcksGrants is the column-level grant manifest of the
// acknowledgements lane: core's ten-column select list, and the four
// projection columns S3 reads. actor_id_hash, configuration, the
// projection digest and version, enabled, deactivated_at, and
// scan_interval_ns are not granted by this manifest.
var CollectorAcksGrants = []string{
	"GRANT SELECT (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, work_item_id, reason, actor_class, correlation_id, acknowledged_at) ON collector_terminal_failure_acknowledgements TO eshu_api_admin_read",
	"GRANT SELECT (instance_id, collector_kind, extension_hosted, projection_current) ON collector_instances TO eshu_api_admin_read",
}

// Closed step labels of the acknowledgements read, carried on
// TerminalFailureReadError beside TerminalFailureStepPrimary.
const (
	// TerminalFailureStepAcks is the acknowledgement list read.
	TerminalFailureStepAcks = "acks_read"
	// TerminalFailureStepAckInstances is the targeted instance read and
	// the not-current refusal it can produce.
	TerminalFailureStepAckInstances = "ack_instances_read"
)

// ErrAckInstanceProjectionNotCurrent reports a hosted-sensitive
// acknowledgement whose instance row exists but is not
// projection_current, or carries a NULL hosted flag. Match it with
// errors.Is; read the instance with errors.As on
// *AckInstanceProjectionNotCurrentError.
var ErrAckInstanceProjectionNotCurrent = errors.New("adminread: an acknowledged collector instance projection is not current; refusing to bound its failure class")

// AckInstanceProjectionNotCurrentError is the fail-closed refusal of
// one acknowledgement read. Kind and InstanceID name the first refused
// instance in record order; they come from the instance row, so they
// are proven to exist, and the error text never quotes them.
type AckInstanceProjectionNotCurrentError struct {
	// Kind is the stored collector_kind of the refused instance.
	Kind string
	// InstanceID is the stored instance_id of the refused instance.
	InstanceID string
}

// Error returns the fixed refusal text.
func (e *AckInstanceProjectionNotCurrentError) Error() string {
	return ErrAckInstanceProjectionNotCurrent.Error()
}

// Is matches ErrAckInstanceProjectionNotCurrent.
func (e *AckInstanceProjectionNotCurrentError) Is(target error) bool {
	return target == ErrAckInstanceProjectionNotCurrent
}

// TerminalFailureProjectionNotCurrent marks the refusal for the route's
// closed result label.
func (e *AckInstanceProjectionNotCurrentError) TerminalFailureProjectionNotCurrent() bool {
	return true
}

// ProjectionCollectorKind returns the refused instance's kind.
func (e *AckInstanceProjectionNotCurrentError) ProjectionCollectorKind() string { return e.Kind }

// ProjectionInstanceID returns the refused instance's id.
func (e *AckInstanceProjectionNotCurrentError) ProjectionInstanceID() string { return e.InstanceID }

// Compile-time proof the store satisfies the pinned acknowledgement
// read port.
var _ apilibadmin.TerminalFailureAckReader = (*Store)(nil)

// recordAcksSpan records one postgresql/read span for a statement.
func recordAcksSpan(ctx context.Context, name string) {
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin collector-acks " + name,
	})
}

// ackInstance is one row of the targeted instance read.
type ackInstance struct {
	kind    string
	hosted  *bool
	current *bool
}

// ListTerminalFailureAcks returns stored acknowledgements, newest first,
// with bounded classes; see the file comment for the flow.
func (s *Store) ListTerminalFailureAcks(ctx context.Context, filter apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	if s == nil || s.pool == nil {
		return nil, errors.New("adminread: store is not configured")
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultTerminalFailureAckListLimit
	}
	limit = min(limit, maxTerminalFailureAckListLimit)

	if err := s.requireAcksPrimary(ctx); err != nil {
		return nil, err
	}
	records, rawClasses, err := s.readAckRecords(ctx, strings.TrimSpace(filter.CollectorKind),
		strings.TrimSpace(filter.InstanceID), strings.TrimSpace(filter.ScopeID), limit)
	if err != nil {
		return nil, err
	}
	var sensitive []int
	for i := range records {
		plain := terminalfailure.BoundedFailureClassForInstance(records[i].CollectorKind, rawClasses[i], false)
		hosted := terminalfailure.BoundedFailureClassForInstance(records[i].CollectorKind, rawClasses[i], true)
		records[i].FailureClass = plain
		if plain != hosted {
			sensitive = append(sensitive, i)
		}
	}
	if len(sensitive) == 0 {
		return records, nil
	}
	ids := make([]string, 0, len(sensitive))
	for _, i := range sensitive {
		ids = append(ids, records[i].InstanceID)
	}
	slices.Sort(ids)
	instances, err := s.readAckInstances(ctx, slices.Compact(ids))
	if err != nil {
		return nil, err
	}
	for _, i := range sensitive {
		instance, ok := instances[records[i].InstanceID]
		if !ok || instance.kind != records[i].CollectorKind {
			continue // core's map miss: the plain class already set
		}
		if instance.current == nil || !*instance.current || instance.hosted == nil {
			return nil, terminalFailureStepError(TerminalFailureStepAckInstances, &AckInstanceProjectionNotCurrentError{
				Kind: records[i].CollectorKind, InstanceID: records[i].InstanceID,
			})
		}
		records[i].FailureClass = terminalfailure.BoundedFailureClassForInstance(records[i].CollectorKind, rawClasses[i], *instance.hosted)
	}
	return records, nil
}

// requireAcksPrimary refuses a hot standby before any read.
func (s *Store) requireAcksPrimary(ctx context.Context) error {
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
	recordAcksSpan(ctx, "primary-check")
	if inRecovery {
		return terminalFailureStepError(TerminalFailureStepPrimary, ErrTerminalFailureReplica)
	}
	return nil
}

// readAckRecords runs core's list and returns the records with
// FailureClass unset plus the raw persisted classes, index for index,
// as core's scan does. Rows are closed before the caller's next read.
func (s *Store) readAckRecords(ctx context.Context, kind, instanceID, scopeID string, limit int) ([]apilibadmin.TerminalFailureAckRecord, []string, error) {
	rows, err := s.pool.Query(ctx, terminalFailureAckListQuery, kind, instanceID, scopeID, limit)
	if err != nil {
		return nil, nil, terminalFailureStepError(TerminalFailureStepAcks, err)
	}
	defer rows.Close()
	var (
		records    []apilibadmin.TerminalFailureAckRecord
		rawClasses []string
	)
	for rows.Next() {
		var (
			record   apilibadmin.TerminalFailureAckRecord
			rawClass string
		)
		if err := rows.Scan(&record.CollectorKind, &record.InstanceID, &record.ScopeID, &rawClass, &record.FailureAt,
			&record.WorkItemID, &record.Reason, &record.ActorClass, &record.CorrelationID, &record.AcknowledgedAt); err != nil {
			return nil, nil, terminalFailureStepError(TerminalFailureStepAcks, err)
		}
		record.FailureAt = record.FailureAt.UTC()
		record.AcknowledgedAt = record.AcknowledgedAt.UTC()
		records = append(records, record)
		rawClasses = append(rawClasses, rawClass)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, terminalFailureStepError(TerminalFailureStepAcks, err)
	}
	recordAcksSpan(ctx, "acks")
	return records, rawClasses, nil
}

// readAckInstances runs the targeted instance read for ids, keyed by
// instance_id (the table's primary key, so at most one row each).
func (s *Store) readAckInstances(ctx context.Context, ids []string) (map[string]ackInstance, error) {
	rows, err := s.pool.Query(ctx, ackInstanceProjectionQuery, ids)
	if err != nil {
		return nil, terminalFailureStepError(TerminalFailureStepAckInstances, err)
	}
	defer rows.Close()
	out := make(map[string]ackInstance, len(ids))
	for rows.Next() {
		var (
			id       string
			instance ackInstance
		)
		if err := rows.Scan(&id, &instance.kind, &instance.hosted, &instance.current); err != nil {
			return nil, terminalFailureStepError(TerminalFailureStepAckInstances, err)
		}
		out[id] = instance
	}
	if err := rows.Err(); err != nil {
		return nil, terminalFailureStepError(TerminalFailureStepAckInstances, err)
	}
	recordAcksSpan(ctx, "instances")
	return out, nil
}
