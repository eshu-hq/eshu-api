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

// Classes of the matrix. sensitiveClass is a first-party kind's class
// outside every table that matches the extension pattern: core bounds it
// to extension_defined when the instance is hosted and unknown when not.
const (
	sensitiveClass = "vendor.custom-fault"
	tableClass     = "permission_hidden"
	freeTextClass  = "HTTP 500 from https://x"
)

func acksFilter() apilibadmin.TerminalFailureAckListFilter {
	return apilibadmin.TerminalFailureAckListFilter{CollectorKind: " jira ", InstanceID: " i1 ", ScopeID: " s1 "}
}

// TestListTerminalFailureAcksInstanceRule pins decision 1 of the #321
// ruling record by record: a hosted-insensitive class is served with no
// instance read whatever the instance state; a sensitive class reads its
// instance and bounds by the projected flag (enabled, disabled, or
// deactivated never matter), reads plain for a missing or
// kind-mismatched row, and fails the whole read closed for a row that
// is not projection_current or carries a NULL hosted flag.
func TestListTerminalFailureAcksInstanceRule(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		class      string
		instances  [][]any
		want       string
		readsS3    bool
		notCurrent bool
	}{
		{"insensitive table class", tableClass, nil, tableClass, false, false},
		{"insensitive free text", freeTextClass, nil, "unknown", false, false},
		{"sensitive missing instance", sensitiveClass, nil, "unknown", true, false},
		{"sensitive kind mismatch", sensitiveClass, [][]any{ackInstanceRow("i1", "aws", true, true)}, "unknown", true, false},
		{"sensitive current hosted", sensitiveClass, [][]any{ackInstanceRow("i1", "jira", true, true)}, "extension_defined", true, false},
		{"sensitive current plain", sensitiveClass, [][]any{ackInstanceRow("i1", "jira", false, true)}, "unknown", true, false},
		{"sensitive not current", sensitiveClass, [][]any{ackInstanceRow("i1", "jira", true, false)}, "", true, true},
		{"sensitive current NULL", sensitiveClass, [][]any{ackInstanceRow("i1", "jira", true, nil)}, "", true, true},
		{"sensitive hosted NULL", sensitiveClass, [][]any{ackInstanceRow("i1", "jira", nil, true)}, "", true, true},
	} {
		pool := &acksFakePool{acks: [][]any{ackRow("jira", "i1", "s1", tc.class)}, instances: tc.instances}
		records, err := newStore(pool).ListTerminalFailureAcks(context.Background(), acksFilter())
		want := []string{terminalFailurePrimaryQuery, terminalFailureAckListQuery}
		if tc.readsS3 {
			want = append(want, ackInstanceProjectionQuery)
		}
		if !slices.Equal(pool.statements(), want) {
			t.Errorf("%s: statements = %q", tc.name, pool.statements())
		}
		if tc.notCurrent {
			var nc *AckInstanceProjectionNotCurrentError
			if !errors.Is(err, ErrAckInstanceProjectionNotCurrent) || !errors.As(err, &nc) || records != nil {
				t.Fatalf("%s: records %v err %v, want ErrAckInstanceProjectionNotCurrent and no page", tc.name, records, err)
			}
			if nc.ProjectionCollectorKind() != "jira" || nc.ProjectionInstanceID() != "i1" || !nc.TerminalFailureProjectionNotCurrent() {
				t.Errorf("%s: kind %q instance %q", tc.name, nc.ProjectionCollectorKind(), nc.ProjectionInstanceID())
			}
			var readErr *TerminalFailureReadError
			if !errors.As(err, &readErr) || readErr.Step != TerminalFailureStepAckInstances {
				t.Errorf("%s: err %#v, want the ack_instances_read step", tc.name, err)
			}
			continue
		}
		if err != nil || len(records) != 1 || records[0].FailureClass != tc.want {
			t.Errorf("%s: records %+v err %v, want class %q", tc.name, records, err, tc.want)
		}
	}
}

// TestListTerminalFailureAcksInstanceStateIrrelevant pins that a
// current row bounds by its flag whatever its enabled or deactivated
// state: S3 never reads either column, so the fake cannot even stage
// one, and an insensitive record on a not-current instance is served.
func TestListTerminalFailureAcksInstanceStateIrrelevant(t *testing.T) {
	t.Parallel()

	pool := &acksFakePool{
		acks: [][]any{
			ackRow("jira", "off", "s1", tableClass),
			ackRow("jira", "stale", "s2", freeTextClass),
			ackRow("jira", "gone", "s3", sensitiveClass),
		},
		instances: [][]any{ackInstanceRow("gone", "jira", true, true), ackInstanceRow("stale", "jira", nil, false)},
	}
	records, err := newStore(pool).ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range records {
		got = append(got, r.FailureClass)
	}
	if want := []string{tableClass, "unknown", "extension_defined"}; !slices.Equal(got, want) {
		t.Errorf("classes = %q, want %q", got, want)
	}
	if args := pool.argsOf(ackInstanceProjectionQuery); !reflect.DeepEqual(args, []any{[]string{"gone"}}) {
		t.Errorf("S3 args = %#v, want only the sensitive record's instance", args)
	}
}

// TestListTerminalFailureAcksInstanceIDs pins S3's argument: the sorted
// distinct instance ids of the sensitive records only, exact stored
// strings, one id for two records on one instance.
func TestListTerminalFailureAcksInstanceIDs(t *testing.T) {
	t.Parallel()

	pool := &acksFakePool{acks: [][]any{
		ackRow("jira", "zeta", "s1", sensitiveClass),
		ackRow("jira", "alpha", "s2", sensitiveClass),
		ackRow("jira", "zeta", "s3", sensitiveClass),
		ackRow("jira", "mid", "s4", tableClass),
		ackRow("jira", " pad ", "s5", sensitiveClass),
	}}
	if _, err := newStore(pool).ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{}); err != nil {
		t.Fatal(err)
	}
	if args := pool.argsOf(ackInstanceProjectionQuery); !reflect.DeepEqual(args, []any{[]string{" pad ", "alpha", "zeta"}}) {
		t.Errorf("S3 args = %#v", args)
	}
	if pool.state.maxOpen != 1 {
		t.Errorf("max open result sets = %d, want 1", pool.state.maxOpen)
	}
}

// TestListTerminalFailureAcksArgsAndRecords pins core's argument shape
// (trimmed selectors, limit default 100 and cap 500), the record field
// mapping in core column order, UTC timestamps, and the empty result
// that skips S3.
func TestListTerminalFailureAcksArgsAndRecords(t *testing.T) {
	t.Parallel()

	for limit, want := range map[int]int{0: 100, -3: 100, 1: 1, 500: 500, 501: 500} {
		pool := &acksFakePool{}
		filter := acksFilter()
		filter.Limit = limit
		records, err := newStore(pool).ListTerminalFailureAcks(context.Background(), filter)
		if err != nil || len(records) != 0 {
			t.Fatalf("limit %d: %v %v", limit, records, err)
		}
		if args := pool.argsOf(terminalFailureAckListQuery); !reflect.DeepEqual(args, []any{"jira", "i1", "s1", want}) {
			t.Errorf("limit %d: args = %#v", limit, args)
		}
		if !slices.Equal(pool.statements(), []string{terminalFailurePrimaryQuery, terminalFailureAckListQuery}) {
			t.Errorf("limit %d: statements = %q, want no instance read", limit, pool.statements())
		}
	}

	east := time.FixedZone("east", 3*3600)
	row := []any{"jira", "i1", "s1", tableClass, acksNow.In(east), "w1", "known outage", "shared_token", "", acksNow.Add(time.Minute).In(east)}
	records, err := newStore(&acksFakePool{acks: [][]any{row}}).ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := apilibadmin.TerminalFailureAckRecord{
		CollectorKind: "jira", InstanceID: "i1", ScopeID: "s1", FailureClass: tableClass,
		FailureAt: acksNow, WorkItemID: "w1", Reason: "known outage", ActorClass: "shared_token",
		AcknowledgedAt: acksNow.Add(time.Minute),
	}
	if len(records) != 1 || records[0] != want || records[0].FailureAt.Location() != time.UTC || records[0].AcknowledgedAt.Location() != time.UTC {
		t.Errorf("records = %+v, want %+v in UTC", records, want)
	}
}

// TestListTerminalFailureAcksPrimaryOnly pins the standby refusal: the
// probe answers ErrTerminalFailureReplica wrapped for primary_check, with
// the unconfigured marker, and no other statement runs.
func TestListTerminalFailureAcksPrimaryOnly(t *testing.T) {
	t.Parallel()

	pool := &acksFakePool{inRecov: true, acks: [][]any{ackRow("jira", "i1", "s1", tableClass)}}
	_, err := newStore(pool).ListTerminalFailureAcks(context.Background(), acksFilter())
	var unconfigured interface{ TerminalFailureUnconfigured() bool }
	if !errors.Is(err, ErrTerminalFailureReplica) || !errors.As(err, &unconfigured) || !unconfigured.TerminalFailureUnconfigured() {
		t.Fatalf("err = %v, want the unconfigured replica refusal", err)
	}
	var readErr *TerminalFailureReadError
	if !errors.As(err, &readErr) || readErr.Step != TerminalFailureStepPrimary {
		t.Errorf("err = %#v, want the primary_check step", err)
	}
	if !slices.Equal(pool.statements(), []string{terminalFailurePrimaryQuery}) {
		t.Errorf("statements = %q, want the probe only", pool.statements())
	}
}

// TestListTerminalFailureAcksErrors pins the typed error at each step:
// the step label and SQLSTATE, the cause kept for errors.Is (a canceled
// or expired context stays visible), and a nil store refused.
func TestListTerminalFailureAcksErrors(t *testing.T) {
	t.Parallel()

	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for column actor_id_hash"}
	sensitive := [][]any{ackRow("jira", "i1", "s1", sensitiveClass)}
	for _, tc := range []struct {
		name      string
		pool      *acksFakePool
		step, sql string
		cause     error
	}{
		{"probe", &acksFakePool{queryErr: map[string]error{terminalFailurePrimaryQuery: denied}}, TerminalFailureStepPrimary, "42501", denied},
		{"acks", &acksFakePool{queryErr: map[string]error{terminalFailureAckListQuery: denied}}, TerminalFailureStepAcks, "42501", denied},
		{"acks rows canceled", &acksFakePool{rowsErr: map[string]error{terminalFailureAckListQuery: context.Canceled}}, TerminalFailureStepAcks, "", context.Canceled},
		{"instances", &acksFakePool{acks: sensitive, queryErr: map[string]error{ackInstanceProjectionQuery: denied}}, TerminalFailureStepAckInstances, "42501", denied},
		{"instances rows deadline", &acksFakePool{acks: sensitive, rowsErr: map[string]error{ackInstanceProjectionQuery: context.DeadlineExceeded}}, TerminalFailureStepAckInstances, "", context.DeadlineExceeded},
	} {
		_, err := newStore(tc.pool).ListTerminalFailureAcks(context.Background(), acksFilter())
		var readErr *TerminalFailureReadError
		if !errors.As(err, &readErr) {
			t.Fatalf("%s: err = %v, want *TerminalFailureReadError", tc.name, err)
		}
		if readErr.TerminalFailureStep() != tc.step || readErr.SQLState() != tc.sql || !errors.Is(err, tc.cause) {
			t.Errorf("%s: step %q sqlstate %q cause %v, want %q %q %v", tc.name, readErr.Step, readErr.SQLState(), readErr.Err, tc.step, tc.sql, tc.cause)
		}
	}
	var nilStore *Store
	if _, err := nilStore.ListTerminalFailureAcks(context.Background(), acksFilter()); err == nil {
		t.Error("nil store: want an error")
	}
}

// TestListTerminalFailureAcksSpans pins one postgresql/read span per
// successful statement: two without an instance read, three with one,
// and none for a statement that failed.
func TestListTerminalFailureAcksSpans(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		pool  *acksFakePool
		want  []string
		fails bool
	}{
		{
			"insensitive", &acksFakePool{acks: [][]any{ackRow("jira", "i1", "s1", tableClass)}},
			[]string{"admin collector-acks primary-check", "admin collector-acks acks"},
			false,
		},
		{
			"sensitive", &acksFakePool{acks: [][]any{ackRow("jira", "i1", "s1", sensitiveClass)}},
			[]string{"admin collector-acks primary-check", "admin collector-acks acks", "admin collector-acks instances"},
			false,
		},
		{
			"failed instance read", &acksFakePool{acks: [][]any{ackRow("jira", "i1", "s1", sensitiveClass)}, queryErr: map[string]error{ackInstanceProjectionQuery: errors.New("boom")}},
			[]string{"admin collector-acks primary-check", "admin collector-acks acks"},
			true,
		},
	} {
		ctx, rec := withDeltaRecorder(context.Background())
		_, err := newStore(tc.pool).ListTerminalFailureAcks(ctx, acksFilter())
		if (err != nil) != tc.fails {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
		var names []string
		for _, span := range rec.Snapshot() {
			if span.System != storespans.StoreSystemPostgreSQL || span.Operation != storespans.StoreOpRead {
				t.Errorf("%s: span %+v is not postgresql/read", tc.name, span)
			}
			names = append(names, span.Name)
		}
		if !slices.Equal(names, tc.want) {
			t.Errorf("%s: spans = %q, want %q", tc.name, names, tc.want)
		}
	}
}

// TestAckReadErrorTextHasNoRowValues pins that neither the not-current
// refusal nor a step error renders a kind, instance, scope, reason,
// work item, or correlation id.
func TestAckReadErrorTextHasNoRowValues(t *testing.T) {
	t.Parallel()

	pool := &acksFakePool{
		acks:      [][]any{ackRow("jira", "instance-secret", "scope-secret", sensitiveClass)},
		instances: [][]any{ackInstanceRow("instance-secret", "jira", true, false)},
	}
	_, err := newStore(pool).ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{
		CollectorKind: "jira", InstanceID: "instance-secret", ScopeID: "scope-secret",
	})
	if err == nil {
		t.Fatal("want the not-current error")
	}
	for _, leak := range []string{"jira", "instance-secret", "scope-secret", "reason-", "w-scope", "corr-"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("error text %q quotes %q", err.Error(), leak)
		}
	}
}
