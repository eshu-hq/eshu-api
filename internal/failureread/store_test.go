// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Column lists of the scripted answers, in core's scan order.
var (
	primaryCols      = []string{"pg_is_in_recovery"}
	instanceCols     = []string{"enabled", "deactivated_at", "extension_hosted", "scan_interval_ns", "projection_current"}
	listCols         = []string{"scope_id", "class", "operation", "updated_at", "work_item_id", "acknowledged", "acknowledged_at"}
	acksCols         = []string{"collector_kind", "collector_instance_id", "scope_id", "failure_class", "failure_at", "work_item_id", "reason", "actor_class", "correlation_id", "acknowledged_at"}
	ackInstancesCols = []string{"instance_id", "collector_kind", "extension_hosted", "projection_current"}
)

var (
	failedAt = time.Date(2026, 11, 29, 1, 2, 3, 0, time.UTC)
	ackedAt  = failedAt.Add(time.Minute)
)

func primaryAnswer(inRecovery bool) fakeAnswer {
	return fakeAnswer{cols: primaryCols, rows: [][]driver.Value{{inRecovery}}}
}

// currentInstance is an enabled, live, projected, plain instance.
func currentInstance(current any) fakeAnswer {
	return fakeAnswer{cols: instanceCols, rows: [][]driver.Value{{true, nil, false, int64(15 * time.Minute), current}}}
}

func listAnswer() fakeAnswer {
	return fakeAnswer{cols: listCols, rows: [][]driver.Value{
		{"s1", "permission_hidden", "fetch_page", failedAt, "w1", false, nil},
		{"s1", "deleted", "GET /x", failedAt, "w2", true, ackedAt},
		{"s2", "archived", "fetch_page", failedAt, "w3", false, nil},
	}}
}

// ackRow is one acknowledgement row with class.
func ackRow(instance, class string) []driver.Value {
	return []driver.Value{"jira", instance, "s1", class, failedAt, "w1", "known", "shared_token", "", ackedAt}
}

// newReaderStore builds the production pair over f: core's real reader
// and the host adapter.
func newReaderStore(t *testing.T, f *fakeDB) *Store {
	t.Helper()
	db := f.sqlDB(t)
	s := NewStore(db, AdaptCoreReader(coreserve.NewCollectorFailureReader(db)))
	if s == nil {
		t.Fatal("NewStore returned nil over a db and a reader")
	}
	return s
}

func failuresFilter() apilibadmin.TerminalFailureListFilter {
	return apilibadmin.TerminalFailureListFilter{CollectorKind: " jira ", InstanceID: " inst-1 ", Limit: 1}
}

func withSpans(t *testing.T) (context.Context, *storespans.RecordingStoreSpans) {
	t.Helper()
	rec := &storespans.RecordingStoreSpans{}
	return storespans.WithStoreSpanRecorder(context.Background(), rec), rec
}

func spanNames(rec *storespans.RecordingStoreSpans) string {
	var out string
	for i, s := range rec.Snapshot() {
		if s.System != storespans.StoreSystemPostgreSQL || s.Operation != storespans.StoreOpRead {
			return fmt.Sprintf("bad span %+v", s)
		}
		if i > 0 {
			out += ","
		}
		out += s.Name
	}
	return out
}

func TestListTerminalFailuresServesCorePage(t *testing.T) {
	f := &fakeDB{answer: script(map[string]fakeAnswer{
		stmtPrimary: primaryAnswer(false), stmtInstance: currentInstance(true), stmtList: listAnswer(),
	})}
	ctx, rec := withSpans(t)
	page, err := newReaderStore(t, f).ListTerminalFailures(ctx, failuresFilter())
	if err != nil {
		t.Fatalf("ListTerminalFailures: %v", err)
	}
	if !page.Truncated || page.NextCursor != "s1" || len(page.Items) != 2 {
		t.Fatalf("page = %+v, want s1's two items, truncated at limit 1", page)
	}
	if page.Items[1].FailureClass != "deleted" || page.Items[1].FailureOperation != "unknown" || !page.Items[1].Acknowledged {
		t.Fatalf("item = %+v, want core's bounded class and operation", page.Items[1])
	}
	if got := statementsOf(f.log()); got != "primary,instance,list" {
		t.Fatalf("statements = %s, want primary,instance,list", got)
	}
	if f.open != 1 {
		t.Fatalf("rows open at once = %d, want 1 (one connection per request)", f.open)
	}
	if got := spanNames(rec); got != "admin collector-failures primary-check,admin collector-failures read" {
		t.Fatalf("spans = %s", got)
	}
}

func TestListTerminalFailureAcksServesCoreRecords(t *testing.T) {
	f := &fakeDB{answer: script(map[string]fakeAnswer{
		stmtPrimary: primaryAnswer(false),
		stmtAcks:    {cols: acksCols, rows: [][]driver.Value{ackRow("inst-1", "permission_hidden"), ackRow("inst-2", "HTTP 500 from x")}},
	})}
	ctx, rec := withSpans(t)
	records, err := newReaderStore(t, f).ListTerminalFailureAcks(ctx, apilibadmin.TerminalFailureAckListFilter{})
	if err != nil {
		t.Fatalf("ListTerminalFailureAcks: %v", err)
	}
	if len(records) != 2 || records[0].FailureClass != "permission_hidden" || records[1].FailureClass != "unknown" {
		t.Fatalf("records = %+v, want core's bounded classes", records)
	}
	if got := statementsOf(f.log()); got != "primary,acks" {
		t.Fatalf("statements = %s, want primary,acks (no record is hosted-sensitive)", got)
	}
	if got := spanNames(rec); got != "admin collector-acks primary-check,admin collector-acks read" {
		t.Fatalf("spans = %s", got)
	}
}

// requireReplica checks err is the standby refusal at the primary step.
func requireReplica(t *testing.T, err error) {
	t.Helper()
	var unconfigured interface{ TerminalFailureUnconfigured() bool }
	var step *ReadError
	if !errors.Is(err, ErrReplica) || !errors.As(err, &unconfigured) || !unconfigured.TerminalFailureUnconfigured() ||
		!errors.As(err, &step) || step.TerminalFailureStep() != StepPrimary {
		t.Fatalf("err = %v, want ErrReplica at %s", err, StepPrimary)
	}
}

func TestReadsRefuseAStandby(t *testing.T) {
	f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: primaryAnswer(true)})}
	s := newReaderStore(t, f)
	_, err := s.ListTerminalFailures(context.Background(), failuresFilter())
	requireReplica(t, err)
	_, err = s.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	requireReplica(t, err)
	if got := statementsOf(f.log()); got != "primary,primary" {
		t.Fatalf("statements = %s, want only the two primary checks", got)
	}
}

func TestReadsMapTheNotPrimaryPinToReplica(t *testing.T) {
	f := &fakeDB{connectErr: fmt.Errorf("connect: %w", pgpools.ErrNotPrimary)}
	s := newReaderStore(t, f)
	_, err := s.ListTerminalFailures(context.Background(), failuresFilter())
	requireReplica(t, err)
	_, err = s.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	requireReplica(t, err)
}

// requireNotCurrent checks err is the projection refusal at the store step
// naming kind and instance.
func requireNotCurrent(t *testing.T, err error, kind, instance string) {
	t.Helper()
	var nc interface {
		TerminalFailureProjectionNotCurrent() bool
		ProjectionCollectorKind() string
		ProjectionInstanceID() string
	}
	var step *ReadError
	if !errors.As(err, &nc) || !nc.TerminalFailureProjectionNotCurrent() || !errors.As(err, &step) || step.TerminalFailureStep() != StepStore {
		t.Fatalf("err = %v, want the projection refusal at %s: core's refusal text may have changed", err, StepStore)
	}
	if nc.ProjectionCollectorKind() != kind || nc.ProjectionInstanceID() != instance {
		t.Fatalf("refused %q %q, want %q %q", nc.ProjectionCollectorKind(), nc.ProjectionInstanceID(), kind, instance)
	}
	if step.SQLState() != "" {
		t.Fatalf("sqlstate = %q, want none", step.SQLState())
	}
}

func TestListTerminalFailuresNotCurrentFromCore(t *testing.T) {
	for name, current := range map[string]any{"false": false, "null": nil} {
		f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: primaryAnswer(false), stmtInstance: currentInstance(current)})}
		_, err := newReaderStore(t, f).ListTerminalFailures(context.Background(), failuresFilter())
		t.Run(name, func(t *testing.T) { requireNotCurrent(t, err, "jira", "inst-1") })
	}
}

func TestListTerminalFailureAcksNotCurrentFromCore(t *testing.T) {
	answers := map[string]fakeAnswer{
		stmtPrimary:      primaryAnswer(false),
		stmtAcks:         {cols: acksCols, rows: [][]driver.Value{ackRow("inst-1", "my.ext")}},
		stmtAckInstances: {cols: ackInstancesCols, rows: [][]driver.Value{{"inst-1", "jira", false, false}}},
	}
	// "my.ext" is extension-shaped, so the record is hosted-sensitive and
	// core reads its instance.
	f := &fakeDB{answer: script(answers)}
	_, err := newReaderStore(t, f).ListTerminalFailureAcks(context.Background(),
		apilibadmin.TerminalFailureAckListFilter{CollectorKind: " jira ", InstanceID: "inst-1 "})
	requireNotCurrent(t, err, "jira", "inst-1")
	if got := statementsOf(f.log()); got != "primary,acks,ack_instances" {
		t.Fatalf("statements = %s", got)
	}
	f = &fakeDB{answer: script(answers)}
	_, err = newReaderStore(t, f).ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	requireNotCurrent(t, err, "", "")
}

func TestReadsCarryTheSQLStateAtTheFailedStep(t *testing.T) {
	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for table collector_instances"}
	for name, tc := range map[string]struct {
		answers map[string]fakeAnswer
		step    string
	}{
		"primary":      {map[string]fakeAnswer{stmtPrimary: {err: denied}}, StepPrimary},
		"core reader":  {map[string]fakeAnswer{stmtPrimary: primaryAnswer(false), stmtInstance: {err: denied}}, StepStore},
		"core list":    {map[string]fakeAnswer{stmtPrimary: primaryAnswer(false), stmtInstance: currentInstance(true), stmtList: {err: denied}}, StepStore},
		"acks primary": {map[string]fakeAnswer{stmtPrimary: {err: denied}}, StepPrimary},
	} {
		t.Run(name, func(t *testing.T) {
			s := newReaderStore(t, &fakeDB{answer: script(tc.answers)})
			var err error
			if name == "acks primary" {
				_, err = s.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
			} else {
				_, err = s.ListTerminalFailures(context.Background(), failuresFilter())
			}
			var step *ReadError
			if !errors.As(err, &step) || step.TerminalFailureStep() != tc.step || step.SQLState() != "42501" {
				t.Fatalf("err = %v, want 42501 at %s", err, tc.step)
			}
			if !errors.Is(err, denied) {
				t.Fatalf("err = %v, want the cause behind Unwrap", err)
			}
		})
	}
	s := newReaderStore(t, &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: primaryAnswer(false), stmtAcks: {err: denied}})})
	_, err := s.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{})
	var step *ReadError
	if !errors.As(err, &step) || step.TerminalFailureStep() != StepStore || step.SQLState() != "42501" {
		t.Fatalf("acks err = %v, want 42501 at %s", err, StepStore)
	}
}

func TestReadsKeepContextErrorsVisible(t *testing.T) {
	for name, want := range map[string]error{"canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		t.Run(name, func(t *testing.T) {
			for _, stmt := range []string{stmtPrimary, stmtInstance} {
				f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: primaryAnswer(false), stmt: {err: want}})}
				s := newReaderStore(t, f)
				if _, err := s.ListTerminalFailures(context.Background(), failuresFilter()); !errors.Is(err, want) {
					t.Fatalf("%s: err = %v, want %v visible", stmt, err, want)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			s := newReaderStore(t, &fakeDB{answer: script(nil)})
			if _, err := s.ListTerminalFailureAcks(ctx, apilibadmin.TerminalFailureAckListFilter{}); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled acks err = %v", err)
			}
		})
	}
}

func TestPrimaryCheckWithoutARowPasses(t *testing.T) {
	f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: {cols: primaryCols}})}
	if _, err := newReaderStore(t, f).ListTerminalFailures(context.Background(), failuresFilter()); err != nil {
		t.Fatalf("err = %v, want the empty page", err)
	}
}

func TestPrimaryCheckRowsFailure(t *testing.T) {
	broken := errors.New("stream broke")
	f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: {cols: primaryCols, nextErr: broken}})}
	_, err := newReaderStore(t, f).ListTerminalFailures(context.Background(), failuresFilter())
	var step *ReadError
	if !errors.As(err, &step) || step.TerminalFailureStep() != StepPrimary || !errors.Is(err, broken) {
		t.Fatalf("err = %v, want the rows error at the primary step", err)
	}
}

// TestCoreReadReachingAStandbyIsReplica pins the pin refusal on core's
// own connection: the check passed on the first connection, the reader's
// fresh connection hit a standby.
func TestCoreReadReachingAStandbyIsReplica(t *testing.T) {
	f := &fakeDB{
		answer:     script(map[string]fakeAnswer{stmtPrimary: primaryAnswer(false)}),
		connectErr: fmt.Errorf("pin: %w", pgpools.ErrNotPrimary), connectFrom: 2,
	}
	db := f.sqlDB(t)
	db.SetMaxIdleConns(0)
	_, err := NewStore(db, AdaptCoreReader(coreserve.NewCollectorFailureReader(db))).ListTerminalFailures(context.Background(), failuresFilter())
	requireReplica(t, err)
	if got := statementsOf(f.log()); got != "primary" {
		t.Fatalf("statements = %s, want only the primary check", got)
	}
}

func TestPrimaryCheckScanFailure(t *testing.T) {
	f := &fakeDB{answer: script(map[string]fakeAnswer{stmtPrimary: {cols: primaryCols, rows: [][]driver.Value{{"not-a-bool"}}}})}
	_, err := newReaderStore(t, f).ListTerminalFailures(context.Background(), failuresFilter())
	var step *ReadError
	if !errors.As(err, &step) || step.TerminalFailureStep() != StepPrimary || step.SQLState() != "" {
		t.Fatalf("err = %v, want a primary-step scan failure", err)
	}
}

func TestNilStoresRefuse(t *testing.T) {
	db := (&fakeDB{answer: script(nil)}).sqlDB(t)
	if NewStore(nil, AdaptCoreReader(coreserve.NewCollectorFailureReader(db))) != nil || NewStore(db, nil) != nil {
		t.Fatal("NewStore must return nil without a db or a reader")
	}
	for name, s := range map[string]*Store{"nil": nil, "zero": {}} {
		if _, err := s.ListTerminalFailures(context.Background(), failuresFilter()); err == nil {
			t.Errorf("%s store listed failures", name)
		}
		if _, err := s.ListTerminalFailureAcks(context.Background(), apilibadmin.TerminalFailureAckListFilter{}); err == nil {
			t.Errorf("%s store listed acknowledgements", name)
		}
	}
}

func TestErrorTexts(t *testing.T) {
	cause := errors.New("cause")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&ReadError{Step: StepStore, SQLStateCode: "42501", Err: cause}, "failureread: collector failure read store (sqlstate 42501): cause"},
		{&ReadError{Step: StepPrimary, Err: cause}, "failureread: collector failure read primary_check: cause"},
		{ErrReplica, "failureread: collector failure reads require the primary; the reader DSN targets a hot standby"},
		{&ProjectionNotCurrentError{Kind: "jira", InstanceID: "x", Err: cause}, "failureread: collector instance projection is not current"},
	} {
		if got := tc.err.Error(); got != tc.want {
			t.Errorf("Error() = %q, want %q", got, tc.want)
		}
	}
	nc := &ProjectionNotCurrentError{Err: cause}
	if !errors.Is(nc, cause) {
		t.Fatal("ProjectionNotCurrentError must unwrap its cause")
	}
}
