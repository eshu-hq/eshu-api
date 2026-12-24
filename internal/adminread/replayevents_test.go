// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// TestBuildListReplayEventsQueryPinsCoreColumns pins the reader
// SELECT against the core replay-event audit read: the same columns
// in the same order, the same equality filters, the same default
// limit, the created_at DESC + replay_event_id DESC ordering, and
// one bind marker per bound selector.
func TestBuildListReplayEventsQueryPinsCoreColumns(t *testing.T) {
	t.Parallel()

	query, args := buildListReplayEventsQuery(apilibadmin.ReplayEventFilter{
		ScopeID:      " s1 ",
		WorkItemID:   " w1 ",
		FailureClass: " fc ",
		Limit:        7,
	})

	for _, column := range []string{
		"replay_event_id", "work_item_id", "scope_id", "generation_id",
		"failure_class", "operator_note", "created_at",
		"replay_attempt_baseline", "prior_admission_wait_attempts",
	} {
		if !strings.Contains(query, column) {
			t.Errorf("query lacks column %s:\n%s", column, query)
		}
	}
	if !strings.Contains(query, "FROM fact_replay_events") {
		t.Errorf("query lacks the audit table:\n%s", query)
	}
	for _, clause := range []string{
		"scope_id = $1", "work_item_id = $2", "failure_class = $3",
		"ORDER BY created_at DESC, replay_event_id DESC LIMIT $4",
	} {
		if !strings.Contains(query, clause) {
			t.Errorf("query lacks clause %q:\n%s", clause, query)
		}
	}
	if len(args) != 4 {
		t.Fatalf("args = %v, want 4 bound values", args)
	}
	if args[0] != "s1" || args[1] != "w1" || args[2] != "fc" || args[3] != 7 {
		t.Errorf("args = %v, want trimmed selectors with limit 7", args)
	}

	bare, bareArgs := buildListReplayEventsQuery(apilibadmin.ReplayEventFilter{})
	if !strings.Contains(bare, "LIMIT $1") {
		t.Errorf("bare query lacks the LIMIT bind marker:\n%s", bare)
	}
	if len(bareArgs) != 1 || bareArgs[0] != 100 {
		t.Errorf("bare args = %v, want the default limit 100", bareArgs)
	}
	for _, fragment := range []string{"scope_id = $", "work_item_id = $", "failure_class = $"} {
		if strings.Contains(strings.SplitN(bare, "ORDER BY", 2)[0], fragment) {
			t.Errorf("bare query carries a selector clause %q:\n%s", fragment, bare)
		}
	}
}

// stubReplayEventRows drives scanReplayEvents without a live
// database: one row per programmed record, scanned in the SELECT
// column order.
type stubReplayEventRows struct {
	records [][]any
	pos     int
	err     error
	closed  bool
}

func (r *stubReplayEventRows) Next() bool { return r.pos < len(r.records) }

func (r *stubReplayEventRows) Scan(dest ...any) error {
	if r.pos >= len(r.records) {
		return context.Canceled
	}
	record := r.records[r.pos]
	r.pos++
	if len(dest) != len(record) {
		return context.Canceled
	}
	for i, value := range record {
		switch slot := dest[i].(type) {
		case *string:
			*slot = value.(string)
		case *time.Time:
			*slot = value.(time.Time)
		case *sql.NullString:
			*slot = value.(sql.NullString)
		case *sql.NullInt64:
			*slot = value.(sql.NullInt64)
		default:
			return context.Canceled
		}
	}
	return nil
}

func (r *stubReplayEventRows) Err() error { return r.err }

func (r *stubReplayEventRows) Close() { r.closed = true }

// The pgx.Rows remainder: the scan only drives Next/Scan/Err/Close,
// so the rest stay inert.
func (r *stubReplayEventRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *stubReplayEventRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *stubReplayEventRows) Values() ([]any, error) { return nil, nil }

func (r *stubReplayEventRows) RawValues() [][]byte { return nil }

func (r *stubReplayEventRows) Conn() *pgx.Conn { return nil }

func (r *stubReplayEventRows) TypeMap() *pgtype.Map { return nil }

// TestScanReplayEventsFoldsNullables pins the scan against the core
// fold: nullable columns stay nil when NULL and present values map
// through, including the replay baseline pair.
func TestScanReplayEventsFoldsNullables(t *testing.T) {
	t.Parallel()

	created := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	rows := &stubReplayEventRows{records: [][]any{
		{
			"e1", "w1", "s1", "g1",
			sql.NullString{String: "build_failed", Valid: true},
			sql.NullString{String: "operator redo", Valid: true},
			created,
			sql.NullInt64{Int64: 4, Valid: true},
			sql.NullInt64{Int64: 2, Valid: true},
		},
		{
			"e2", "w2", "s1", "g1",
			sql.NullString{Valid: false},
			sql.NullString{Valid: false},
			created,
			sql.NullInt64{Valid: false},
			sql.NullInt64{Valid: false},
		},
	}}

	items, err := scanReplayEvents(rows)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	rows.Close()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0]
	if first.ReplayEventID != "e1" || first.WorkItemID != "w1" || first.ScopeID != "s1" {
		t.Errorf("first row identity = %+v, want e1/w1/s1", first)
	}
	if first.FailureClass == nil || *first.FailureClass != "build_failed" {
		t.Errorf("first failure_class = %v, want build_failed", first.FailureClass)
	}
	if first.OperatorNote == nil || *first.OperatorNote != "operator redo" {
		t.Errorf("first operator_note = %v, want operator redo", first.OperatorNote)
	}
	if first.ReplayAttemptBaseline == nil || *first.ReplayAttemptBaseline != 4 {
		t.Errorf("first baseline = %v, want 4", first.ReplayAttemptBaseline)
	}
	if first.PriorAdmissionWaitAttempts == nil || *first.PriorAdmissionWaitAttempts != 2 {
		t.Errorf("first prior waits = %v, want 2", first.PriorAdmissionWaitAttempts)
	}
	second := items[1]
	if second.FailureClass != nil || second.OperatorNote != nil ||
		second.ReplayAttemptBaseline != nil || second.PriorAdmissionWaitAttempts != nil {
		t.Errorf("second row keeps nil pointers: %+v", second)
	}
}

// TestScanReplayEventsRowsError pins the cursor-error leg: a failing
// cursor surfaces instead of silent partial rows.
func TestScanReplayEventsRowsError(t *testing.T) {
	t.Parallel()

	rows := &stubReplayEventRows{err: context.DeadlineExceeded}
	if _, err := scanReplayEvents(rows); err == nil {
		t.Error("cursor error: want the failure, got nil")
	}
	ragged := &stubReplayEventRows{records: [][]any{{"only-one-column"}}}
	if _, err := scanReplayEvents(ragged); err == nil {
		t.Error("ragged row: want a scan failure, got nil")
	}
}

// TestListReplayEventsThroughPool pins the store read path: success
// folds rows and releases the cursor, a query failure surfaces, and
// an unconfigured store refuses.
func TestListReplayEventsThroughPool(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	created := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	rows := &stubReplayEventRows{records: [][]any{
		{
			"e1", "w1", "s1", "g1",
			sql.NullString{Valid: false},
			sql.NullString{Valid: false},
			created,
			sql.NullInt64{Valid: false},
			sql.NullInt64{Valid: false},
		},
	}}
	store := newStore(&stubReplayEventsPool{rows: rows})
	items, err := store.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{Limit: 3})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].ReplayEventID != "e1" {
		t.Fatalf("items = %+v, want the one row", items)
	}
	if !rows.closed {
		t.Error("cursor left open after the read")
	}

	failing := newStore(&stubReplayEventsPool{err: context.DeadlineExceeded})
	if _, err := failing.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{}); err == nil {
		t.Error("query failure: want the error, got nil")
	}

	var nilStore *Store
	if _, err := nilStore.ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{}); err == nil {
		t.Error("nil store: want a not-configured error, got nil")
	}
	if _, err := (&Store{}).ListReplayEvents(ctx, apilibadmin.ReplayEventFilter{}); err == nil {
		t.Error("closed store: want a not-configured error, got nil")
	}
}

// stubReplayEventsPool binds canned replay-event rows (or a canned
// query error) behind the store pool seam.
type stubReplayEventsPool struct {
	rows   *stubReplayEventRows
	err    error
	closed bool
}

func (p *stubReplayEventsPool) Query(context.Context, string, ...any) (Rows, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func (p *stubReplayEventsPool) Close() { p.closed = true }
