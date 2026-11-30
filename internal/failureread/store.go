// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// primaryQuery is the host's per-request standby check.
const primaryQuery = `SELECT pg_is_in_recovery()`

// coreNotCurrentText is the fixed text of core's
// ErrCollectorInstanceProjectionNotCurrent
// (go/internal/storage/postgres/collector_terminal_failure_projected.go at
// the pinned parent). coreserve v0.3.0 exports neither the sentinel nor
// the type, so the refusal is recognized by this text on any chain node.
// TestListTerminalFailuresNotCurrentFromCore drives the real reader and
// fails if core changes it.
const coreNotCurrentText = "collector instance projection is not current"

// Span name prefixes, one per lane.
const (
	failuresSpanPrefix = "admin collector-failures "
	acksSpanPrefix     = "admin collector-acks "
)

// Store is the host adapter around core's collector-failure reader: the
// per-request standby check, the error shaping the api lanes read, and the
// store spans. It satisfies apilibadmin.TerminalFailureReadStore, so it
// cannot acknowledge.
type Store struct {
	db     *sql.DB
	reader apilibadmin.TerminalFailureReadStore
}

// Compile-time proof the adapter satisfies the read port.
var _ apilibadmin.TerminalFailureReadStore = (*Store)(nil)

// NewStore returns the adapter over db (the reader pool) and reader (core's
// reader over the same pool). It returns nil when either is nil, so the
// boot can never attach a store that cannot read.
func NewStore(db *sql.DB, reader apilibadmin.TerminalFailureReadStore) *Store {
	if db == nil || reader == nil {
		return nil
	}
	return &Store{db: db, reader: reader}
}

// errUnconfigured is the refusal of a nil or zero Store.
var errUnconfigured = errors.New("failureread: store is not configured")

// ListTerminalFailures runs the standby check, then core's per-instance
// discovery read.
func (s *Store) ListTerminalFailures(ctx context.Context, filter apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	if s == nil || s.db == nil || s.reader == nil {
		return apilibadmin.TerminalFailureListPage{}, errUnconfigured
	}
	if err := s.requirePrimary(ctx, failuresSpanPrefix); err != nil {
		return apilibadmin.TerminalFailureListPage{}, err
	}
	page, err := s.reader.ListTerminalFailures(ctx, filter)
	if err != nil {
		return apilibadmin.TerminalFailureListPage{}, storeError(err,
			strings.TrimSpace(filter.CollectorKind), strings.TrimSpace(filter.InstanceID))
	}
	recordSpan(ctx, failuresSpanPrefix+"read")
	return page, nil
}

// ListTerminalFailureAcks runs the standby check, then core's
// acknowledgement read.
func (s *Store) ListTerminalFailureAcks(ctx context.Context, filter apilibadmin.TerminalFailureAckListFilter) ([]apilibadmin.TerminalFailureAckRecord, error) {
	if s == nil || s.db == nil || s.reader == nil {
		return nil, errUnconfigured
	}
	if err := s.requirePrimary(ctx, acksSpanPrefix); err != nil {
		return nil, err
	}
	records, err := s.reader.ListTerminalFailureAcks(ctx, filter)
	if err != nil {
		return nil, storeError(err, strings.TrimSpace(filter.CollectorKind), strings.TrimSpace(filter.InstanceID))
	}
	recordSpan(ctx, acksSpanPrefix+"read")
	return records, nil
}

// requirePrimary refuses a hot standby before core's reader runs. The rows
// close before the reader takes a connection.
func (s *Store) requirePrimary(ctx context.Context, spanPrefix string) error {
	rows, err := s.db.QueryContext(ctx, primaryQuery)
	if err != nil {
		return primaryError(err)
	}
	defer func() { _ = rows.Close() }()
	inRecovery := false
	if rows.Next() {
		if err := rows.Scan(&inRecovery); err != nil {
			return primaryError(err)
		}
	}
	if err := rows.Err(); err != nil {
		return primaryError(err)
	}
	recordSpan(ctx, spanPrefix+"primary-check")
	if inRecovery {
		return readError(StepPrimary, ErrReplica)
	}
	return nil
}

// primaryError shapes a failed standby check. The connect-time pin's
// standby refusal is the same verdict as an in-recovery answer.
func primaryError(err error) error {
	if errors.Is(err, adminwrite.ErrNotPrimary) {
		return readError(StepPrimary, ErrReplica)
	}
	return readError(StepPrimary, err)
}

// storeError shapes a failed core read: a standby reached through the pin
// is ErrReplica, core's projection refusal is ProjectionNotCurrentError
// naming the request's selectors, and everything else is the store step
// with its SQLSTATE.
func storeError(err error, kind, instanceID string) error {
	switch {
	case errors.Is(err, adminwrite.ErrNotPrimary):
		return readError(StepPrimary, ErrReplica)
	case isCoreNotCurrent(err):
		return readError(StepStore, &ProjectionNotCurrentError{Kind: kind, InstanceID: instanceID, Err: err})
	default:
		return readError(StepStore, err)
	}
}

// isCoreNotCurrent reports whether any node of err's chain is core's
// projection refusal.
func isCoreNotCurrent(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if e.Error() == coreNotCurrentText {
			return true
		}
	}
	return false
}

// recordSpan records one postgresql/read store span.
func recordSpan(ctx context.Context, name string) {
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      name,
	})
}
