// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// failuresNow is the injected store clock the window cutoffs derive
// from.
var failuresNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// instanceRow stages one instance-read record in column order: enabled,
// deactivated_at, extension_hosted, scan_interval_ns,
// projection_current. nil is SQL NULL.
func instanceRow(enabled bool, deactivatedAt, hosted, intervalNS, current any) []any {
	return []any{enabled, deactivatedAt, hosted, intervalNS, current}
}

// currentRow is an enabled, live, projected instance.
func currentRow(hosted bool, intervalNS int64) []any {
	return instanceRow(true, nil, hosted, intervalNS, true)
}

// listRow stages one list record in column order.
func listRow(scope, class, operation string, at time.Time, workItem string, ack bool, ackAt any) []any {
	return []any{scope, class, operation, at, workItem, ack, ackAt}
}

func failuresStore(pool *failuresFakePool) *Store {
	s := newStore(pool)
	s.now = func() time.Time { return failuresNow }
	return s
}

func listFilter(limit int, cursor string) apilibadmin.TerminalFailureListFilter {
	return apilibadmin.TerminalFailureListFilter{CollectorKind: " jira ", InstanceID: " inst-1 ", Limit: limit, Cursor: cursor}
}

// TestListTerminalFailuresInstanceMatrix pins the instance rules in core
// order: no row (unknown or kind-mismatched instance), a disabled or a
// deactivated row answer the empty page with no list read, even when
// not current; an enabled live row that is not current, or carries a
// NULL hosted flag, is a store error and never an empty page.
func TestListTerminalFailuresInstanceMatrix(t *testing.T) {
	t.Parallel()

	gone := failuresNow.Add(-time.Hour)
	for _, tc := range []struct {
		name       string
		instance   [][]any
		notCurrent bool
	}{
		{"no row", nil, false},
		{"disabled not current", [][]any{instanceRow(false, nil, nil, nil, false)}, false},
		{"deactivated not current", [][]any{instanceRow(true, gone, true, int64(0), nil)}, false},
		{"enabled not current", [][]any{instanceRow(true, nil, false, int64(0), false)}, true},
		{"enabled current flag NULL", [][]any{instanceRow(true, nil, false, int64(0), nil)}, true},
		{"enabled hosted NULL", [][]any{instanceRow(true, nil, nil, int64(0), true)}, true},
	} {
		pool := &failuresFakePool{instance: tc.instance}
		page, err := failuresStore(pool).ListTerminalFailures(context.Background(), listFilter(0, ""))
		wantStatements := []string{terminalFailurePrimaryQuery, collectorInstanceProjectionQuery}
		if !slices.Equal(pool.statements(), wantStatements) {
			t.Errorf("%s: statements = %q", tc.name, pool.statements())
		}
		if !reflect.DeepEqual(pool.argsOf(collectorInstanceProjectionQuery), []any{"inst-1", "jira"}) {
			t.Errorf("%s: instance args = %v, want the trimmed (instance_id, kind)", tc.name, pool.argsOf(collectorInstanceProjectionQuery))
		}
		if !tc.notCurrent {
			if err != nil || len(page.Items) != 0 || page.Truncated || page.NextCursor != "" {
				t.Errorf("%s: page %+v err %v, want the empty page", tc.name, page, err)
			}
			continue
		}
		if !errors.Is(err, ErrCollectorInstanceProjectionNotCurrent) {
			t.Fatalf("%s: err = %v, want ErrCollectorInstanceProjectionNotCurrent", tc.name, err)
		}
		var readErr *TerminalFailureReadError
		if !errors.As(err, &readErr) || readErr.TerminalFailureStep() != TerminalFailureStepInstance {
			t.Errorf("%s: err = %#v, want the instance_read step", tc.name, err)
		}
		var marker interface{ TerminalFailureProjectionNotCurrent() bool }
		if !errors.As(err, &marker) || !marker.TerminalFailureProjectionNotCurrent() {
			t.Errorf("%s: err carries no not-current marker", tc.name)
		}
	}
}

// TestListTerminalFailuresWindowAndArgs pins the list arguments: the
// trimmed kind and instance, the cutoff from the injected clock and the
// projected interval (NULL and non-positive use the floor, a huge one
// saturates), the raw cursor, and limit+1 with core's default and cap.
func TestListTerminalFailuresWindowAndArgs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		intervalNS any
		limit      int
		cursor     string
		wantCutoff time.Time
		wantLimit  int
	}{
		{"NULL interval, zero limit", nil, 0, "", failuresNow.Add(-30 * time.Minute), 101},
		{"negative interval, negative limit", int64(-5), -1, "", failuresNow.Add(-30 * time.Minute), 101},
		{"hour interval, over-cap limit", int64(time.Hour), 501, "", failuresNow.Add(-3 * time.Hour), 501},
		{"huge interval, small limit", int64(1 << 62), 7, " s1 ", failuresNow.Add(-time.Duration(1<<63 - 1)), 8},
	} {
		pool := &failuresFakePool{instance: [][]any{instanceRow(true, nil, false, tc.intervalNS, true)}}
		if _, err := failuresStore(pool).ListTerminalFailures(context.Background(), listFilter(tc.limit, tc.cursor)); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		args := pool.argsOf(terminalFailureListQuery)
		want := []any{"jira", "inst-1", tc.wantCutoff, tc.cursor, tc.wantLimit}
		if !reflect.DeepEqual(args, want) {
			t.Errorf("%s: list args = %v, want %v", tc.name, args, want)
		}
	}
}

// TestListTerminalFailuresPaging pins the scan loop: items bound through
// the mirrored class and operation rules with the instance's hosted
// flag, times in UTC, a scope's two items kept together at the page
// edge, the extra scope only proving truncation, and NextCursor set
// exactly when truncated.
func TestListTerminalFailuresPaging(t *testing.T) {
	t.Parallel()

	east := time.FixedZone("east", 5*3600)
	at := failuresNow.Add(-time.Minute).In(east)
	ackAt := failuresNow.Add(-30 * time.Second).In(east)
	rows := [][]any{
		listRow("s1", "permission_hidden", "fetch_page", at, "w1", false, nil),
		listRow("s1", "custom.class", "GET https://x", at, "w2", true, ackAt),
		listRow("s2", "Free text 403", "", at, "w3", false, nil),
	}

	pool := &failuresFakePool{instance: [][]any{currentRow(true, 0)}, list: rows}
	page, err := failuresStore(pool).ListTerminalFailures(context.Background(), listFilter(1, ""))
	if err != nil {
		t.Fatal(err)
	}
	want := apilibadmin.TerminalFailureListPage{
		Items: []apilibadmin.TerminalFailureListItem{
			{ScopeID: "s1", FailureClass: "permission_hidden", FailureOperation: "fetch_page", FailedAt: at.UTC(), WorkItemID: "w1"},
			{ScopeID: "s1", FailureClass: "extension_defined", FailureOperation: "unknown", FailedAt: at.UTC(), WorkItemID: "w2", Acknowledged: true, AcknowledgedAt: ackAt.UTC()},
		},
		Truncated:  true,
		NextCursor: "s1",
	}
	if !reflect.DeepEqual(page, want) {
		t.Errorf("page = %+v\nwant %+v", page, want)
	}
	for _, item := range page.Items {
		if item.FailedAt.Location() != time.UTC {
			t.Errorf("FailedAt %v is not UTC", item.FailedAt)
		}
	}

	pool = &failuresFakePool{instance: [][]any{currentRow(false, 0)}, list: rows}
	page, err = failuresStore(pool).ListTerminalFailures(context.Background(), listFilter(2, ""))
	if err != nil {
		t.Fatal(err)
	}
	if page.Truncated || page.NextCursor != "" || len(page.Items) != 3 {
		t.Errorf("untruncated page = %+v, want 3 items and no cursor", page)
	}
	if page.Items[1].FailureClass != "unknown" || page.Items[2].FailureClass != "unknown" {
		t.Errorf("first-party, not hosted: classes = %q %q, want unknown", page.Items[1].FailureClass, page.Items[2].FailureClass)
	}
	if pool.maxOpen != 1 {
		t.Errorf("max open result sets = %d, want 1", pool.maxOpen)
	}
}

// TestListTerminalFailuresPrimaryOnly pins the standby refusal: the
// probe answers ErrTerminalFailureReplica wrapped for primary_check and
// no instance or list read runs.
func TestListTerminalFailuresPrimaryOnly(t *testing.T) {
	t.Parallel()

	pool := &failuresFakePool{inRecov: true, instance: [][]any{currentRow(false, 0)}}
	_, err := failuresStore(pool).ListTerminalFailures(context.Background(), listFilter(0, ""))
	if !errors.Is(err, ErrTerminalFailureReplica) {
		t.Fatalf("err = %v, want ErrTerminalFailureReplica", err)
	}
	var unconfigured interface{ TerminalFailureUnconfigured() bool }
	if !errors.As(err, &unconfigured) || !unconfigured.TerminalFailureUnconfigured() {
		t.Error("replica refusal carries no unconfigured marker")
	}
	var readErr *TerminalFailureReadError
	if !errors.As(err, &readErr) || readErr.Step != TerminalFailureStepPrimary {
		t.Errorf("err = %#v, want the primary_check step", err)
	}
	if !slices.Equal(pool.statements(), []string{terminalFailurePrimaryQuery}) {
		t.Errorf("statements = %q, want the probe only", pool.statements())
	}
}

// TestListTerminalFailuresErrors pins the typed error at each step: the
// step label and the SQLSTATE, the cause kept for errors.Is, and an
// error text that never quotes a row value.
func TestListTerminalFailuresErrors(t *testing.T) {
	t.Parallel()

	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for column configuration"}
	for _, tc := range []struct {
		name      string
		pool      *failuresFakePool
		step, sql string
		cause     error
	}{
		{"probe", &failuresFakePool{queryErr: map[string]error{terminalFailurePrimaryQuery: denied}}, TerminalFailureStepPrimary, "42501", denied},
		{"instance", &failuresFakePool{queryErr: map[string]error{collectorInstanceProjectionQuery: denied}}, TerminalFailureStepInstance, "42501", denied},
		{"list", &failuresFakePool{instance: [][]any{currentRow(false, 0)}, queryErr: map[string]error{terminalFailureListQuery: denied}}, TerminalFailureStepList, "42501", denied},
		{"list rows canceled", &failuresFakePool{instance: [][]any{currentRow(false, 0)}, rowsErr: map[string]error{terminalFailureListQuery: context.Canceled}}, TerminalFailureStepList, "", context.Canceled},
		{"instance rows deadline", &failuresFakePool{rowsErr: map[string]error{collectorInstanceProjectionQuery: context.DeadlineExceeded}}, TerminalFailureStepInstance, "", context.DeadlineExceeded},
	} {
		_, err := failuresStore(tc.pool).ListTerminalFailures(context.Background(), listFilter(0, ""))
		var readErr *TerminalFailureReadError
		if !errors.As(err, &readErr) {
			t.Fatalf("%s: err = %v, want *TerminalFailureReadError", tc.name, err)
		}
		if readErr.TerminalFailureStep() != tc.step || readErr.SQLState() != tc.sql || !errors.Is(err, tc.cause) {
			t.Errorf("%s: step %q sqlstate %q cause %v, want %q %q %v", tc.name, readErr.Step, readErr.SQLState(), readErr.Err, tc.step, tc.sql, tc.cause)
		}
	}
}

// TestListTerminalFailuresRefusesBadInput pins the store-side guards:
// a nil store and a blank kind or instance refuse before any statement.
func TestListTerminalFailuresRefusesBadInput(t *testing.T) {
	t.Parallel()

	var nilStore *Store
	if _, err := nilStore.ListTerminalFailures(context.Background(), listFilter(0, "")); err == nil {
		t.Error("nil store: want an error")
	}
	pool := &failuresFakePool{}
	for _, filter := range []apilibadmin.TerminalFailureListFilter{
		{CollectorKind: " ", InstanceID: "i"}, {CollectorKind: "k", InstanceID: "\t"},
	} {
		if _, err := failuresStore(pool).ListTerminalFailures(context.Background(), filter); err == nil {
			t.Errorf("%+v: want an error", filter)
		}
	}
	if len(pool.statements()) != 0 {
		t.Errorf("statements = %q, want none", pool.statements())
	}
}

// TestListTerminalFailuresSpans pins one postgresql/read span per
// successful statement, and none for a statement that failed.
func TestListTerminalFailuresSpans(t *testing.T) {
	t.Parallel()

	ctx, rec := withDeltaRecorder(context.Background())
	pool := &failuresFakePool{instance: [][]any{currentRow(false, 0)}, list: [][]any{listRow("s1", "auth_denied", "x", failuresNow, "w1", false, nil)}}
	if _, err := failuresStore(pool).ListTerminalFailures(ctx, listFilter(0, "")); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, span := range rec.Snapshot() {
		if span.System != storespans.StoreSystemPostgreSQL || span.Operation != storespans.StoreOpRead {
			t.Errorf("span %+v is not postgresql/read", span)
		}
		names = append(names, span.Name)
	}
	want := []string{"admin collector-failures primary-check", "admin collector-failures instance", "admin collector-failures list"}
	if !slices.Equal(names, want) {
		t.Errorf("spans = %q, want %q", names, want)
	}

	ctx, rec = withDeltaRecorder(context.Background())
	pool = &failuresFakePool{instance: [][]any{currentRow(false, 0)}, queryErr: map[string]error{terminalFailureListQuery: errors.New("boom")}}
	if _, err := failuresStore(pool).ListTerminalFailures(ctx, listFilter(0, "")); err == nil {
		t.Fatal("want the list error")
	}
	if got := len(rec.Snapshot()); got != 2 {
		t.Errorf("spans after a failed list = %d, want 2", got)
	}
}

// TestTerminalFailureReadErrorTextHasNoRowValues pins that the typed
// error renders the step and SQLSTATE and never a kind, instance, or
// cursor value.
func TestTerminalFailureReadErrorTextHasNoRowValues(t *testing.T) {
	t.Parallel()

	pool := &failuresFakePool{instance: [][]any{instanceRow(true, nil, false, int64(0), false)}}
	_, err := failuresStore(pool).ListTerminalFailures(context.Background(), apilibadmin.TerminalFailureListFilter{
		CollectorKind: "kind-secret", InstanceID: "instance-secret", Cursor: "cursor-secret",
	})
	if err == nil {
		t.Fatal("want the not-current error")
	}
	for _, leak := range []string{"kind-secret", "instance-secret", "cursor-secret"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error text %q quotes %q", err.Error(), leak)
		}
	}
}
