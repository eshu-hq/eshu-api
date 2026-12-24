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

// TestBuildListChangedSincePoisonedLinksQueryPinsCoreColumns pins the
// reader SELECT against the core changed-since link read: the same
// columns in the same order, the same poisoned-or-retrying
// predicate, the same scope/cursor selectors, the same
// scope-authorizing access clause, the same default limit, and the
// core-exact scope_id ASC page.
func TestBuildListChangedSincePoisonedLinksQueryPinsCoreColumns(t *testing.T) {
	t.Parallel()

	query, args := buildListChangedSincePoisonedLinksQuery(apilibadmin.ChangedSincePoisonedLinkFilter{
		Status:  "poisoned",
		ScopeID: " scope-1 ",
		Cursor:  " scope-0 ",
		Limit:   7,
	})

	for _, column := range []string{
		"scope_id", "poisoned_activation_seq", "attempt_activation_seq",
		"attempt_count", "next_attempt_at", "last_failure_class",
		"poisoned_at", "updated_at",
	} {
		if !strings.Contains(query, column) {
			t.Errorf("query lacks column %s:\n%s", column, query)
		}
	}
	for _, fragment := range []string{
		"FROM changed_since_scope_cursor AS cursor",
		"JOIN ingestion_scopes AS scope ON scope.scope_id = cursor.scope_id",
		"WHERE (cursor.poisoned_activation_seq IS NOT NULL OR cursor.attempt_count > 0)",
		"AND cursor.poisoned_activation_seq IS NOT NULL",
		"AND cursor.scope_id = $1",
		"AND cursor.scope_id > $2",
		"ORDER BY cursor.scope_id ASC LIMIT $3",
	} {
		if !strings.Contains(query, fragment) {
			t.Errorf("query lacks fragment %q:\n%s", fragment, query)
		}
	}
	if len(args) != 3 {
		t.Fatalf("args = %v, want 3 bound values", args)
	}
	if args[0] != "scope-1" || args[1] != "scope-0" || args[2] != 7 {
		t.Errorf("args = %v, want the trimmed scope plus cursor plus limit 7", args)
	}
}

// TestBuildListChangedSincePoisonedLinksQueryDefaults pins the
// unset legs: blank selectors bind no predicate (the builder trims,
// like core, so blanks stay absent), an absent limit defaults to
// 100, and empty grants read unscoped (no access clause), like
// core.
func TestBuildListChangedSincePoisonedLinksQueryDefaults(t *testing.T) {
	t.Parallel()

	query, args := buildListChangedSincePoisonedLinksQuery(apilibadmin.ChangedSincePoisonedLinkFilter{})
	if strings.Contains(query, "AND cursor.scope_id =") || strings.Contains(query, "AND cursor.scope_id >") {
		t.Errorf("bare query binds a scope/cursor predicate:\n%s", query)
	}
	if strings.Contains(query, "poisoned_activation_seq IS NULL") {
		t.Errorf("bare query binds a status predicate:\n%s", query)
	}
	if strings.Contains(query, "scope_kind") {
		t.Errorf("bare query binds the access clause:\n%s", query)
	}
	if !strings.Contains(query, "ORDER BY cursor.scope_id ASC LIMIT $1") {
		t.Errorf("bare query lacks the default-limit bind:\n%s", query)
	}
	if len(args) != 1 {
		t.Fatalf("args = %v, want 1 bound value", args)
	}
	if args[0] != 100 {
		t.Errorf("args = %v, want [100]", args)
	}
}

// TestBuildListChangedSincePoisonedLinksQueryRetrying pins the
// retrying status predicate: a NULL poisoned marker with a counted
// failure pending, core-exact.
func TestBuildListChangedSincePoisonedLinksQueryRetrying(t *testing.T) {
	t.Parallel()

	query, _ := buildListChangedSincePoisonedLinksQuery(apilibadmin.ChangedSincePoisonedLinkFilter{
		Status: " retrying ",
		Limit:  10,
	})
	if !strings.Contains(query, "AND cursor.poisoned_activation_seq IS NULL AND cursor.attempt_count > 0") {
		t.Errorf("query lacks the retrying predicate:\n%s", query)
	}
}

// TestBuildListChangedSincePoisonedLinksQueryGrants pins the scoped
// access clause: granted repositories and scopes bind through the
// ingestion_scopes join, mirroring the core authorization.
func TestBuildListChangedSincePoisonedLinksQueryGrants(t *testing.T) {
	t.Parallel()

	query, args := buildListChangedSincePoisonedLinksQuery(apilibadmin.ChangedSincePoisonedLinkFilter{
		AllowedRepositoryIDs: []string{"repo-1"},
		AllowedScopeIDs:      []string{"scope-9"},
		Limit:                10,
	})
	if !strings.Contains(query, "((scope.scope_kind = 'repository' AND scope.source_key = ANY($1)) OR cursor.scope_id = ANY($2))") {
		t.Errorf("query lacks the scoped access clause:\n%s", query)
	}
	if len(args) != 3 {
		t.Fatalf("args = %v, want 3 bound values", args)
	}
	if args[2] != 10 {
		t.Errorf("args = %v, want the caller limit last", args)
	}
}

// stubPoisonedLinkRows drives scanChangedSincePoisonedLinks without
// a live database: one row per programmed record, scanned in the
// SELECT column order.
type stubPoisonedLinkRows struct {
	records [][]any
	pos     int
	err     error
	closed  bool
}

func (r *stubPoisonedLinkRows) Next() bool { return r.pos < len(r.records) }

func (r *stubPoisonedLinkRows) Scan(dest ...any) error {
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
		case *int:
			*slot = value.(int)
		case *time.Time:
			*slot = value.(time.Time)
		case *sql.NullInt64:
			*slot = value.(sql.NullInt64)
		case *sql.NullTime:
			*slot = value.(sql.NullTime)
		case *sql.NullString:
			*slot = value.(sql.NullString)
		default:
			return context.Canceled
		}
	}
	return nil
}

func (r *stubPoisonedLinkRows) Err() error { return r.err }

func (r *stubPoisonedLinkRows) Close() { r.closed = true }

// The pgx.Rows remainder: the scan only drives Next/Scan/Err/Close,
// so the rest stay inert.
func (r *stubPoisonedLinkRows) CommandTag() pgconn.CommandTag { return pgconn.CommandTag{} }

func (r *stubPoisonedLinkRows) FieldDescriptions() []pgconn.FieldDescription { return nil }

func (r *stubPoisonedLinkRows) Values() ([]any, error) { return nil, nil }

func (r *stubPoisonedLinkRows) RawValues() [][]byte { return nil }

func (r *stubPoisonedLinkRows) Conn() *pgx.Conn { return nil }

func (r *stubPoisonedLinkRows) TypeMap() *pgtype.Map { return nil }

// TestScanChangedSincePoisonedLinksDerivesStatus pins the scan
// against the core fold: a set poisoned marker derives status
// poisoned with the poisoned activation, otherwise the row derives
// retrying with the backing-off activation; NULL failure
// class/timestamps stay nil, and updated_at maps to the instant.
func TestScanChangedSincePoisonedLinksDerivesStatus(t *testing.T) {
	t.Parallel()

	updated := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	next := time.Date(2026, 3, 4, 5, 16, 7, 0, time.UTC)
	poisonedAt := time.Date(2026, 3, 4, 5, 26, 7, 0, time.UTC)
	rows := &stubPoisonedLinkRows{records: [][]any{
		{
			"scope-1",
			sql.NullInt64{Int64: 41, Valid: true},
			sql.NullInt64{Int64: 41, Valid: true},
			3,
			sql.NullTime{Time: next, Valid: true},
			sql.NullString{String: "link_timeout", Valid: true},
			sql.NullTime{Time: poisonedAt, Valid: true},
			updated,
		},
		{
			"scope-2",
			sql.NullInt64{},
			sql.NullInt64{Int64: 9, Valid: true},
			1,
			sql.NullTime{},
			sql.NullString{},
			sql.NullTime{},
			updated,
		},
	}}

	items, err := scanChangedSincePoisonedLinks(rows)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	rows.Close()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0]
	if first.ScopeID != "scope-1" || first.Status != "poisoned" || first.ActivationSeq != 41 {
		t.Errorf("first row identity = %+v, want scope-1/poisoned/41", first)
	}
	if first.AttemptCount != 3 {
		t.Errorf("first attempt_count = %d, want 3", first.AttemptCount)
	}
	if first.LastFailureClass == nil || *first.LastFailureClass != "link_timeout" {
		t.Errorf("first failure class = %+v, want link_timeout", first.LastFailureClass)
	}
	if first.NextAttemptAt == nil || !first.NextAttemptAt.Equal(next) {
		t.Errorf("first next_attempt_at = %+v, want %v", first.NextAttemptAt, next)
	}
	if first.PoisonedAt == nil || !first.PoisonedAt.Equal(poisonedAt) {
		t.Errorf("first poisoned_at = %+v, want %v", first.PoisonedAt, poisonedAt)
	}
	if !first.UpdatedAt.Equal(updated) {
		t.Errorf("first updated_at = %v, want %v", first.UpdatedAt, updated)
	}
	second := items[1]
	if second.Status != "retrying" || second.ActivationSeq != 9 {
		t.Errorf("second row identity = %+v, want retrying/9", second)
	}
	if second.LastFailureClass != nil || second.NextAttemptAt != nil || second.PoisonedAt != nil {
		t.Errorf("second row keeps NULLs as values: %+v", second)
	}
	if !rows.closed {
		t.Error("cursor left open after the scan")
	}

	ragged := &stubPoisonedLinkRows{records: [][]any{{"only-one-column"}}}
	if _, err := scanChangedSincePoisonedLinks(ragged); err == nil {
		t.Error("ragged row: want a scan failure, got nil")
	}
	failing := &stubPoisonedLinkRows{err: context.DeadlineExceeded}
	if _, err := scanChangedSincePoisonedLinks(failing); err == nil {
		t.Error("cursor error: want the failure, got nil")
	}
}

// stubPoisonedLinkPool binds canned cursor rows or a canned query
// error behind the adminread Pool seam: ListChangedSincePoisonedLinks
// success and query-failure legs without a live database.
type stubPoisonedLinkPool struct {
	rows   pgx.Rows
	err    error
	closed bool
}

func (p *stubPoisonedLinkPool) Query(context.Context, string, ...any) (Rows, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.rows, nil
}

func (p *stubPoisonedLinkPool) Close() { p.closed = true }

// TestListChangedSincePoisonedLinksThroughPool pins the store read
// path: success folds rows and releases the cursor, a query failure
// surfaces, and a nil or pool-less store fails closed.
func TestListChangedSincePoisonedLinksThroughPool(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	updated := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	rows := &stubPoisonedLinkRows{records: [][]any{
		{
			"scope-1",
			sql.NullInt64{Int64: 41, Valid: true},
			sql.NullInt64{Int64: 41, Valid: true},
			3,
			sql.NullTime{},
			sql.NullString{String: "link_timeout", Valid: true},
			sql.NullTime{},
			updated,
		},
	}}
	store := newStore(&stubPoisonedLinkPool{rows: rows})
	items, err := store.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{
		ScopeID: "scope-1",
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].ScopeID != "scope-1" || items[0].Status != "poisoned" {
		t.Fatalf("items = %+v, want the one poisoned row", items)
	}
	if !rows.closed {
		t.Error("cursor left open after the read")
	}

	failing := newStore(&stubPoisonedLinkPool{err: context.DeadlineExceeded})
	if _, err := failing.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{}); err == nil {
		t.Error("query failure: want the error, got nil")
	}

	var nilStore *Store
	if _, err := nilStore.ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{}); err == nil {
		t.Error("nil store: want a not-configured error, got nil")
	}
	if _, err := (&Store{}).ListChangedSincePoisonedLinks(ctx, apilibadmin.ChangedSincePoisonedLinkFilter{}); err == nil {
		t.Error("closed store: want a not-configured error, got nil")
	}
}
